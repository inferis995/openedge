package main

import (
	"hash/fnv"
)

// realtimeShards handles live values on several goroutines, one tag always
// on the same one, so its values keep their order. The broker hands them
// over one at a time, and each costs a few Redis round trips.
type realtimeShards struct {
	chans []chan func()
}

func newRealtimeShards(n, queue int) *realtimeShards {
	s := &realtimeShards{chans: make([]chan func(), n)}
	for i := range s.chans {
		s.chans[i] = make(chan func(), queue)
		go func(ch chan func()) {
			for f := range ch {
				f()
			}
		}(s.chans[i])
	}
	return s
}

func (s *realtimeShards) run(key string, f func()) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	s.chans[h.Sum32()%uint32(len(s.chans))] <- f
}
