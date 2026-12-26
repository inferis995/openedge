package main

import (
	"sync"

	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// liveClocks has the tags whose live readings are older than what is shown of
// them.
type liveClocks struct {
	mu    sync.Mutex
	paces map[int]*uns.Pace
}

var clocks liveClocks

// wentBack says that a live reading older than the one shown is not late, but
// of a device whose clock has gone back: a battery that ran out, a time set by
// hand. Such readings go on as fast as time does, and none between them is on
// time. The live value would otherwise stand still until that clock is past
// where it was, which can take years. Times are epoch ms.
func (l *liveClocks) wentBack(tag int, arrived, taken, shown int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if taken >= shown || arrived-taken <= uns.ClockAhead.Milliseconds() {
		delete(l.paces, tag)
		return false
	}
	p := l.paces[tag]
	if p == nil {
		if l.paces == nil {
			l.paces = map[int]*uns.Pace{}
		}
		p = &uns.Pace{}
		l.paces[tag] = p
	}
	isLog, sure := p.Next(arrived, taken, true)
	return sure && !isLog
}
