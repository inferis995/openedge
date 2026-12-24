package main

import (
	"log"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// What core-api keeps retained on the broker must be there again after the
// broker lost it: a new volume after a disaster, the standby's own broker
// after a failover, or a crash between two of its saves (Mosquitto writes its
// retained messages to disk every half hour). Two halves:
//
//   - the metadata, a hundred thousand documents in a large plant, is compared
//     with what the broker sends back at every connection (namespaceCheck),
//     and only what is missing is published again;
//   - the documents that follow the plant's state (machine states, OEE, orders,
//     batches, faults, energy) are few and only core-api knows them: the last
//     one of each topic is kept here and sent at every connection
//     (keptPublisher). One that could not be sent while the broker was away
//     goes out the same way.

// keptPublisher publishes on the namespace and remembers the last retained
// document of each topic.
type keptPublisher struct {
	c unsConn

	mu   sync.Mutex
	kept map[string]string
}

// unsConn is what a keptPublisher publishes with: internal/mqtt's client.
type unsConn interface {
	PublishQuiet(topic string, payload interface{}, qos byte, retained bool) error
	PublishBatch(msgs []mqtt.Message) (int, error)
	IsConnected() bool
}

func newKeptPublisher(c unsConn) *keptPublisher {
	return &keptPublisher{c: c, kept: map[string]string{}}
}

// PublishWithQoS publishes without a log line per message: the machines'
// state, order, OEE and events change many times a second in a large plant
// (two hundred machines counting pieces), and a line each was most of the
// log and a share of the CPU.
func (k *keptPublisher) PublishWithQoS(topic string, payload interface{}, qos byte, retained bool) error {
	if doc, ok := payload.(string); ok && retained {
		k.mu.Lock()
		if doc == "" {
			delete(k.kept, topic)
		} else {
			k.kept[topic] = doc
		}
		k.mu.Unlock()
	}
	return k.c.PublishQuiet(topic, payload, qos, retained)
}

// resend publishes every kept document again.
func (k *keptPublisher) resend() {
	sent := map[string]string{}
	// More than one round when a document changed while it was being sent:
	// the newer one may have gone out before the older.
	for round := 0; round < 5; round++ {
		var msgs []mqtt.Message
		k.mu.Lock()
		for t, doc := range k.kept {
			if s, ok := sent[t]; !ok || s != doc {
				msgs = append(msgs, mqtt.Message{Topic: t, Payload: []byte(doc), QoS: uns.ValueQoS, Retained: true})
				sent[t] = doc
			}
		}
		k.mu.Unlock()
		if len(msgs) == 0 {
			return
		}
		if n, err := k.c.PublishBatch(msgs); err != nil {
			// The next connection sends them again.
			log.Printf("[UNS] publishing the machines' state again: %d of %d, %v", n, len(msgs), err)
			return
		}
	}
}

// syncPublisher is what the Syncer publishes with: the plain connection, but
// a topic it clears is no longer kept — it names nothing any more.
type syncPublisher struct {
	*mqtt.Client
	kept *keptPublisher
}

func (s syncPublisher) PublishBatch(msgs []mqtt.Message) (int, error) {
	s.kept.mu.Lock()
	for i := range msgs {
		if len(msgs[i].Payload) == 0 {
			delete(s.kept.kept, msgs[i].Topic)
		}
	}
	s.kept.mu.Unlock()
	return s.Client.PublishBatch(msgs)
}

// namespaceCheck collects the metadata the broker sends after a connection.
type namespaceCheck struct {
	mu      sync.Mutex
	run     int // the check in progress; a newer one takes over
	docs    map[string]string
	lastMsg time.Time
}

// onMessage sees every message of the namespace.
func (n *namespaceCheck) onMessage(a *topics.Address, topic string, payload []byte, retained bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.docs == nil {
		return
	}
	if retained {
		n.lastMsg = time.Now()
	}
	// Live ones too: a pass of the Syncer may publish while this collects.
	if a.Kind == topics.KindMeasureMeta || a.Kind == topics.KindMachineMeta {
		n.docs[topic] = uns.Digest(payload)
	}
}

// start begins a check: before the connection's first message.
func (n *namespaceCheck) start() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.run++
	n.docs = map[string]string{}
	n.lastMsg = time.Now()
}

// collect waits until the broker has sent nothing retained for quiet, at most
// for limit, and returns the metadata it sent. nil when the connection did
// not last.
func (n *namespaceCheck) collect(up func() bool, quiet, limit time.Duration) map[string]string {
	n.mu.Lock()
	run := n.run
	n.lastMsg = time.Now()
	n.mu.Unlock()

	deadline := time.Now().Add(limit)
	for {
		time.Sleep(quiet / 10)
		n.mu.Lock()
		if n.run != run || n.docs == nil {
			n.mu.Unlock()
			return nil
		}
		if !up() {
			n.docs = nil
			n.mu.Unlock()
			return nil
		}
		if time.Since(n.lastMsg) >= quiet || time.Now().After(deadline) {
			docs := n.docs
			n.docs = nil
			n.mu.Unlock()
			return docs
		}
		n.mu.Unlock()
	}
}

// namespaceCheckNow is core-api's one check.
var namespaceCheckNow namespaceCheck

// checkNamespace runs after every connection: it tells the Syncer what the
// broker holds, and the Syncer publishes the rest.
func checkNamespace(c *mqtt.Client, syncer *uns.Syncer) {
	subscribed := func() bool {
		if !c.IsConnected() {
			return false
		}
		for _, f := range c.Unsubscribed() {
			if f == topics.UNSFilter {
				return false // it sends nothing: not the same as having nothing
			}
		}
		return true
	}
	if docs := namespaceCheckNow.collect(subscribed, 3*time.Second, time.Minute); docs != nil {
		syncer.Held(docs)
	}
}
