package mes

import (
	"sync"
	"testing"
	"time"
)

// A burst of readings of one counter: only the latest is applied, nothing
// waits behind the others; a reading that comes while its tag is applied
// is applied after, never beside it.
func TestCounterQueueKeepsTheLatestPerTag(t *testing.T) {
	q := newCounterQueue()
	for v := 1; v <= 1000; v++ {
		q.push(valueMsg{tag: 7, value: float64(v), ok: true})
	}
	q.push(valueMsg{tag: 8, value: 5, ok: true})
	m, ok := q.pop()
	if !ok || m.tag != 7 || m.value != 1000 {
		t.Fatalf("first: %+v %v", m, ok)
	}
	// Tag 7 is being applied: a new reading of it waits for done.
	q.push(valueMsg{tag: 7, value: 1001, ok: true})
	m, _ = q.pop()
	if m.tag != 8 {
		t.Fatalf("second: %+v (tag 7 given out while in flight)", m)
	}
	got := make(chan valueMsg, 1)
	go func() { m, _ := q.pop(); got <- m }()
	select {
	case m := <-got:
		t.Fatalf("given out while its tag is in flight: %+v", m)
	case <-time.After(50 * time.Millisecond):
	}
	q.done(7)
	if m := <-got; m.tag != 7 || m.value != 1001 {
		t.Fatalf("after done: %+v", m)
	}
}

func TestCounterQueueClose(t *testing.T) {
	q := newCounterQueue()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, ok := q.pop(); ok {
			t.Error("a closed queue gave a reading")
		}
	}()
	time.Sleep(20 * time.Millisecond)
	q.close()
	wg.Wait()
}
