package calc

import (
	"math"

	"github.com/ralph/industrial-edge-middleware/internal/history"
)

// The window functions, over (from, to].
//
// A value holds until the next one (sample and hold): that is how the
// historian stores a tag (on change, past a deadband), so a steady value
// between two samples is the first of them, not a line drawn between the two.
// Samples of bad quality open a gap: nothing is known until the next good
// one, and it counts in no sum and no average. A result is uncertain when any
// part of its window is not known or doubtful, and bad when nothing is.

// Figures is what a tag did over a window: all that the window functions
// need, whatever the number of samples it comes from.
type Figures struct {
	// Span is the length of the window, Known how much of it the tag had a
	// value for, in ms.
	Span, Known int64

	min, max    float64
	first, last float64
	area        float64 // value × ms
	up          float64 // how much a counter advanced
	sum         float64 // of the samples in the window, for one of no length
	n           int     // samples in the window
	some        bool    // there is a value
	doubtful    bool    // of a sample that is uncertain, or the latest is bad
}

func usable(x *Sample) bool {
	return x.Q < Bad && !math.IsNaN(x.V) && !math.IsInf(x.V, 0)
}

// Measure works out the figures of (from, to] from its samples, ascending
// and led by the one held at from when there is one. top is the largest value
// a counter can show, 0 when it is not known.
func Measure(s []Sample, from, to int64, top float64) Figures {
	f := Figures{Span: to - from}
	for i := range s {
		x := &s[i]
		if !usable(x) {
			f.doubtful = f.doubtful || i == len(s)-1
			continue
		}
		end := to
		if i+1 < len(s) {
			end = min(to, s[i+1].Ts)
		}
		if d := end - max(from, x.Ts); d > 0 {
			f.Known += d
			f.area += x.V * float64(d)
		}
		f.see(x.V, top)
		if x.Ts > from {
			f.sum, f.n = f.sum+x.V, f.n+1
		}
		f.doubtful = f.doubtful || x.Q != Good
	}
	return f
}

func (f *Figures) see(v, top float64) {
	if !f.some {
		f.min, f.max, f.first, f.last, f.some = v, v, v, v, true
		return
	}
	f.min, f.max = min(f.min, v), max(f.max, v)
	f.up += history.Advance(f.last, v, top)
	f.last = v
}

// join adds the figures of the stretch of time that follows.
func (f *Figures) join(o *Figures, top float64) {
	f.Span, f.Known = f.Span+o.Span, f.Known+o.Known
	f.area, f.sum, f.n = f.area+o.area, f.sum+o.sum, f.n+o.n
	f.doubtful = f.doubtful || o.doubtful
	if !o.some {
		return
	}
	if !f.some {
		f.min, f.max, f.first, f.up, f.some = o.min, o.max, o.first, o.up, true
	} else {
		f.min, f.max = min(f.min, o.min), max(f.max, o.max)
		// The same value, unless a gap came between the two.
		f.up += history.Advance(f.last, o.first, top) + o.up
	}
	f.last = o.last
}

func (f *Figures) quality() int {
	if f.doubtful || f.Known < f.Span {
		return Uncertain
	}
	return Good
}

// Avg is the average weighted by time.
func (f *Figures) Avg() (float64, int, bool) {
	switch {
	case f.Known > 0:
		return f.area / float64(f.Known), f.quality(), true
	case f.n > 0: // samples at the very end: they held for no time
		return f.sum / float64(f.n), f.quality(), true
	}
	return 0, Bad, false
}

// Integral is value × hours: the energy in kWh of a power in kW, the volume
// in m³ of a flow in m³/h.
func (f *Figures) Integral() (float64, int, bool) {
	return f.figure(f.area / 3.6e6)
}

// Min is the smallest value the tag held.
func (f *Figures) Min() (float64, int, bool) { return f.figure(f.min) }

// Max is the largest value the tag held.
func (f *Figures) Max() (float64, int, bool) { return f.figure(f.max) }

// Delta is the latest value less the one held when the window opened (the
// first in it, when the tag has none that old).
func (f *Figures) Delta() (float64, int, bool) { return f.figure(f.last - f.first) }

// Counter is how much a counter (an energy meter's register, a piece
// counter) advanced, across rollovers and resets (history.Advance).
func (f *Figures) Counter() (float64, int, bool) { return f.figure(f.up) }

func (f *Figures) figure(v float64) (float64, int, bool) {
	if !f.some {
		return 0, Bad, false
	}
	return v, f.quality(), true
}

// The same from the samples of a window.

// WindowAvg is Figures.Avg.
func WindowAvg(s []Sample, from, to int64) (float64, int, bool) {
	f := Measure(s, from, to, 0)
	return f.Avg()
}

// WindowIntegral is Figures.Integral.
func WindowIntegral(s []Sample, from, to int64) (float64, int, bool) {
	f := Measure(s, from, to, 0)
	return f.Integral()
}

// WindowMin is Figures.Min.
func WindowMin(s []Sample, from, to int64) (float64, int, bool) {
	f := Measure(s, from, to, 0)
	return f.Min()
}

// WindowMax is Figures.Max.
func WindowMax(s []Sample, from, to int64) (float64, int, bool) {
	f := Measure(s, from, to, 0)
	return f.Max()
}

// WindowDelta is Figures.Delta.
func WindowDelta(s []Sample, from, to int64) (float64, int, bool) {
	f := Measure(s, from, to, 0)
	return f.Delta()
}

// WindowCounterDelta is Figures.Counter; top, when given, is the counter's
// largest value (65535 for a 16-bit register, 999999 for a six-digit meter).
func WindowCounterDelta(s []Sample, from, to int64, top float64) (float64, int, bool) {
	f := Measure(s, from, to, top)
	return f.Counter()
}
