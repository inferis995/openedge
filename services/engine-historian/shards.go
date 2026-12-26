package main

import (
	"hash/fnv"
	"sync"
)

// shardPool runs work on n goroutines, the work of one key always on the
// same one: a tag's values are handled in the order they came, different
// tags in parallel. The broker delivers messages one at a time; a value
// costs a few Redis round trips and a lookup, so handled one at a time the
// history topped out near two thousand values a second.
type shardPool struct {
	chans []chan func()
	wg    sync.WaitGroup
}

func newShardPool(n, queue int) *shardPool {
	p := &shardPool{chans: make([]chan func(), n)}
	for i := range p.chans {
		p.chans[i] = make(chan func(), queue)
		p.wg.Add(1)
		go func(ch chan func()) {
			defer p.wg.Done()
			for f := range ch {
				f()
			}
		}(p.chans[i])
	}
	return p
}

// run queues f on key's goroutine (waiting when its queue is full: the
// broker then holds the messages).
func (p *shardPool) run(key string, f func()) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	p.chans[h.Sum32()%uint32(len(p.chans))] <- f
}

// close finishes what is queued.
func (p *shardPool) close() {
	for _, ch := range p.chans {
		close(ch)
	}
	p.wg.Wait()
}

// queued is how much work is waiting, and how much can.
func (p *shardPool) queued() (length, capacity int) {
	for _, ch := range p.chans {
		length, capacity = length+len(ch), capacity+cap(ch)
	}
	return length, capacity
}
