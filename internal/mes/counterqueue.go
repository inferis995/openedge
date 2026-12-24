package mes

import (
	"context"
	"sync"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
)

// counterWorkers is how many counters are applied at once. Each reading is
// a transaction holding the order's or the operation's row; two hundred
// machines with three counters each are six hundred readings a second,
// more than one goroutine applies while the database serves the users too.
const counterWorkers = 4

// counterQueue holds the readings of counter tags waiting to be applied:
// the latest one per tag only. A counter is cumulative, so a newer reading
// carries everything an older one would have — keeping the latest instead
// of queueing each loses no piece and cannot fall behind, where a full
// queue dropped readings and, at the end of a burst, the last ones for
// good. A tag is applied by one worker at a time, in the order it read
// them (an older value after a newer one would look like a reset).
type counterQueue struct {
	mu       sync.Mutex
	cond     *sync.Cond
	pending  map[int]valueMsg
	queued   map[int]bool
	inflight map[int]bool
	order    []int
	closed   bool
}

func newCounterQueue() *counterQueue {
	q := &counterQueue{pending: map[int]valueMsg{}, queued: map[int]bool{}, inflight: map[int]bool{}}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// push keeps m as its tag's latest reading.
func (q *counterQueue) push(m valueMsg) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending[m.tag] = m
	if !q.queued[m.tag] && !q.inflight[m.tag] {
		q.queued[m.tag] = true
		q.order = append(q.order, m.tag)
		q.cond.Signal()
	}
}

// pop waits for a tag with a reading no worker is applying, and takes it;
// ok false once the queue is closed.
func (q *counterQueue) pop() (valueMsg, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.order) == 0 && !q.closed {
		q.cond.Wait()
	}
	if q.closed {
		return valueMsg{}, false
	}
	tag := q.order[0]
	q.order = q.order[1:]
	q.queued[tag] = false
	q.inflight[tag] = true
	m := q.pending[tag]
	delete(q.pending, tag)
	return m, true
}

// done says a worker applied its reading of tag; one that came meanwhile
// is queued.
func (q *counterQueue) done(tag int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.inflight, tag)
	if _, ok := q.pending[tag]; ok && !q.queued[tag] {
		q.queued[tag] = true
		q.order = append(q.order, tag)
		q.cond.Signal()
	}
}

func (q *counterQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.cond.Broadcast()
}

// counterWorker applies the counters' readings until ctx ends.
func (r *Runtime) counterWorker(ctx context.Context) {
	for {
		m, ok := r.counterQ.pop()
		if !ok || ctx.Err() != nil {
			return
		}
		// A tag left in flight would never be counted again.
		bg.Guard("production counters", func() { r.applyCounters(ctx, m) })
		r.counterQ.done(m.tag)
	}
}
