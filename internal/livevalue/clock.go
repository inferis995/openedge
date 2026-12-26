package livevalue

import "github.com/ralph/industrial-edge-middleware/internal/uns"

// wentBack says that a live reading older than the one shown is not late, but
// of a device whose clock has gone back: a battery that ran out, a time set by
// hand. Such readings go on as fast as time does, and none between them is on
// time. The current value would otherwise stand still until that clock is past
// where it was, which can take years. Times are epoch ms.
func (t *state) wentBack(arrived, taken int64) bool {
	if taken >= t.at || arrived-taken <= uns.ClockAhead.Milliseconds() {
		t.pace = nil
		return false
	}
	if t.pace == nil {
		t.pace = &uns.Pace{}
	}
	isLog, sure := t.pace.Next(arrived, taken, true)
	return sure && !isLog
}
