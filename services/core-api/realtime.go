package main

import (
	"hash/fnv"
	"log"
	"sync/atomic"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/telemetry"
)

// Work that arrives over MQTT is not done where it arrives. The MQTT library
// hands messages over one at a time and reads nothing else until the handler
// returns: a handler that waits — for the database, or for the broker to
// acknowledge a message of its own, which cannot be read either — stops every
// other subscription for as long, the alarms with it. Each kind of message
// has its queue and its workers instead.

// realtimeShards handles messages on several goroutines, one key (a tag, an
// alarm rule) always on the same one, so what belongs to it keeps its order.
type realtimeShards struct {
	name    string
	chans   []chan func()
	dropped atomic.Uint64
}

func newRealtimeShards(name string, n, queue int) *realtimeShards {
	s := &realtimeShards{name: name, chans: make([]chan func(), n)}
	for i := range s.chans {
		ch := make(chan func(), queue)
		s.chans[i] = ch
		go func() {
			for f := range ch {
				bg.Guard(name+" worker", f)
			}
		}()
	}
	return s
}

func (s *realtimeShards) shard(key string) chan func() {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return s.chans[h.Sum32()%uint32(len(s.chans))]
}

// run queues f and waits for room: for what must not be lost.
func (s *realtimeShards) run(key string, f func()) { s.shard(key) <- f }

// offer queues f unless its queue is full, and counts what it drops: for
// live values, which are worth less than the alarms and commands that would
// wait behind them. (Their history is the historian's, on a connection of its
// own.)
func (s *realtimeShards) offer(key string, f func()) bool {
	select {
	case s.shard(key) <- f:
		return true
	default:
		s.dropped.Add(1)
		telemetry.LiveValuesDropped.Inc()
		return false
	}
}

// watchDrops reports drops in the log and, once they have stopped, calls
// recovered: a tag whose last change was dropped would otherwise show the
// value before it until it changes again.
func (s *realtimeShards) watchDrops(every time.Duration, stop <-chan struct{}, recovered func()) {
	t := time.NewTicker(every)
	defer t.Stop()
	var last uint64
	stale := false
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		n := s.dropped.Load()
		if n != last {
			log.Printf("[%s] too many values to keep up with: %d dropped in the last %s (Redis slow?)", s.name, n-last, every)
			last, stale = n, true
			continue
		}
		if stale {
			stale = false
			recovered()
		}
	}
}
