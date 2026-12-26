package main

import (
	"container/list"
	"context"
	"sync"
)

// maxQueued is how many bytes of messages can wait to be read.
const maxQueued = 8 << 20

// message is one received from the source broker, or something to do in the
// same order.
type message struct {
	do func()

	topic   string
	payload []byte
	// retained: the broker kept it from before the subscription.
	retained bool
	// connection is the number of the connection it came on, and resumed says
	// that the broker had kept the session of the one before.
	connection int
	resumed    bool
	// ack tells the broker that the message has been read; nil for a QoS 0 one.
	// The broker keeps the others, and sends them again on the next connection.
	ack     func()
	dropped bool
}

func (m *message) size() int { return len(m.topic) + len(m.payload) + 128 }

// queue is between the connection, that must never wait, and the reading of
// the messages, that waits for the platform's broker. When the messages come
// faster than they are read, a topic loses its oldest ones: the last value of
// each topic always gets through.
type queue struct {
	mu      sync.Mutex
	order   *list.List                 // of *message, the oldest first
	waiting map[string][]*list.Element // by topic, those not dropped
	bytes   int
	dropped int64
	ready   chan struct{}
}

func newQueue() *queue {
	return &queue{order: list.New(), waiting: map[string][]*list.Element{}, ready: make(chan struct{}, 1)}
}

// put adds a message, and says how many were dropped for it.
func (q *queue) put(m *message) (dropped int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	e := q.order.PushBack(m)
	if m.do == nil {
		q.waiting[m.topic] = append(q.waiting[m.topic], e)
		q.bytes += m.size()
	}
	for q.bytes > maxQueued && len(q.waiting[m.topic]) > 1 {
		oldest := q.waiting[m.topic][0]
		q.waiting[m.topic] = q.waiting[m.topic][1:]
		old := oldest.Value.(*message)
		q.bytes -= old.size()
		if old.ack == nil {
			q.order.Remove(oldest)
		} else {
			// It stays in its place to be acknowledged in its turn, as MQTT
			// wants.
			old.payload, old.dropped = nil, true
		}
		dropped++
	}
	q.dropped += int64(dropped)
	select {
	case q.ready <- struct{}{}:
	default:
	}
	return dropped
}

// next waits for a message; nil when ctx ends.
func (q *queue) next(ctx context.Context) *message {
	for ctx.Err() == nil {
		if m := q.take(); m != nil {
			return m
		}
		select {
		case <-ctx.Done():
		case <-q.ready:
		}
	}
	return nil
}

func (q *queue) take() *message {
	q.mu.Lock()
	defer q.mu.Unlock()
	first := q.order.Front()
	if first == nil {
		return nil
	}
	m := q.order.Remove(first).(*message)
	if m.do == nil && !m.dropped {
		q.bytes -= m.size()
		if rest := q.waiting[m.topic][1:]; len(rest) > 0 {
			q.waiting[m.topic] = rest
		} else {
			delete(q.waiting, m.topic)
		}
	}
	return m
}

// lost is how many messages were dropped.
func (q *queue) lost() int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.dropped
}
