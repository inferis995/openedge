package main

import (
	"fmt"
	"strings"
	"testing"
)

// A flood on one topic costs that topic its oldest messages, and no other; and
// the broker is answered in the order it sent them.
func TestQueueDropsTheOldestOfATopic(t *testing.T) {
	q := newQueue()
	var answered []string
	put := func(topic, payload string, size int) int {
		m := &message{topic: topic, payload: []byte(payload + strings.Repeat(" ", size))}
		m.ack = func() { answered = append(answered, payload) }
		return q.put(m)
	}
	put("quiet", "q0", 0)
	put("flood", "f0", 0)
	const size = maxQueued / 4
	dropped := 0
	for i := 1; i <= 6; i++ {
		dropped += put("flood", fmt.Sprintf("f%d", i), size)
	}
	q.put(&message{do: func() { answered = append(answered, "done") }})
	if dropped != 4 || q.lost() != 4 {
		t.Errorf("%d dropped, %d in all; want 4", dropped, q.lost())
	}
	var read []string
	for m := q.take(); m != nil; m = q.take() {
		switch {
		case m.do != nil:
			m.do()
			continue
		case !m.dropped:
			read = append(read, strings.TrimSpace(string(m.payload)))
		}
		m.ack()
	}
	if got := strings.Join(read, " "); got != "q0 f4 f5 f6" {
		t.Errorf("read %s", got)
	}
	if got := strings.Join(answered, " "); got != "q0 f0 f1 f2 f3 f4 f5 f6 done" {
		t.Errorf("answered %s", got)
	}
	if q.bytes != 0 || len(q.waiting) != 0 {
		t.Errorf("the empty queue holds %d bytes of %d topics", q.bytes, len(q.waiting))
	}
}
