package scheduling

import (
	"sort"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/intervals"
)

// Calendar is the time a resource can work: disjoint spans in time order,
// with the working seconds before each span summed up, so that "when does
// W seconds of work started at s end" and "when must it start to end at e"
// are two binary searches, not a walk over the shifts.
//
// The spans come from the shifts (on the clock of the machine's site),
// less the holidays, the maintenance windows, the planner's blocks and the
// CMMS work orders: intervals.Complement of their union.
type Calendar struct {
	spans []intervals.Span
	cum   []int64 // cum[i] = working seconds in spans[0..i)
}

// NewCalendar makes a calendar of the working spans given (they may
// overlap and come in any order: their union is taken).
func NewCalendar(spans []intervals.Span) *Calendar {
	u := intervals.Union(spans)
	c := &Calendar{spans: make([]intervals.Span, len(u)), cum: make([]int64, len(u)+1)}
	copy(c.spans, u)
	for i, s := range c.spans {
		c.cum[i+1] = c.cum[i] + int64(s.Duration()/time.Second)
	}
	return c
}

// AlwaysOpen is a calendar that works around the clock over [from, to).
func AlwaysOpen(from, to time.Time) *Calendar {
	return NewCalendar([]intervals.Span{{From: from, To: to}})
}

// Spans are the working spans, in time order.
func (c *Calendar) Spans() []intervals.Span { return c.spans }

// End is the end of the last working span (zero time when none).
func (c *Calendar) End() time.Time {
	if len(c.spans) == 0 {
		return time.Time{}
	}
	return c.spans[len(c.spans)-1].To
}

// Working reports whether the resource works at t.
func (c *Calendar) Working(t time.Time) bool {
	i := c.find(t)
	return i < len(c.spans) && !t.Before(c.spans[i].From)
}

// find is the first span that ends after t.
func (c *Calendar) find(t time.Time) int {
	return sort.Search(len(c.spans), func(i int) bool { return c.spans[i].To.After(t) })
}

// NextWorking is the first working instant at or after t; ok is false when
// the calendar has none left.
func (c *Calendar) NextWorking(t time.Time) (time.Time, bool) {
	i := c.find(t)
	if i >= len(c.spans) {
		return time.Time{}, false
	}
	if t.Before(c.spans[i].From) {
		return c.spans[i].From, true
	}
	return t, true
}

// PrevWorking is the latest instant at or before t that ends working time
// (t itself inside a span or at its end; else the end of the span before).
func (c *Calendar) PrevWorking(t time.Time) (time.Time, bool) {
	// The last span that starts before t.
	i := sort.Search(len(c.spans), func(i int) bool { return !c.spans[i].From.Before(t) }) - 1
	if i < 0 {
		return time.Time{}, false
	}
	if c.spans[i].To.Before(t) {
		return c.spans[i].To, true
	}
	return t, true
}

// position is the working seconds before t.
func (c *Calendar) position(t time.Time) float64 {
	i := c.find(t)
	if i >= len(c.spans) {
		return float64(c.cum[len(c.spans)])
	}
	p := float64(c.cum[i])
	if t.After(c.spans[i].From) {
		p += t.Sub(c.spans[i].From).Seconds()
	}
	return p
}

// at is the instant where the working seconds before it reach p (the end
// of a span rather than the start of the next one when p falls exactly
// between them); ok is false past the calendar's end.
func (c *Calendar) at(p float64) (time.Time, bool) {
	n := len(c.spans)
	if n == 0 || p > float64(c.cum[n])+1e-6 {
		return time.Time{}, false
	}
	if p <= 0 {
		return c.spans[0].From, true
	}
	// The first span whose end position reaches p.
	i := sort.Search(n, func(i int) bool { return float64(c.cum[i+1]) >= p-1e-9 })
	if i >= n {
		i = n - 1
	}
	off := p - float64(c.cum[i])
	return c.spans[i].From.Add(time.Duration(off * float64(time.Second))), true
}

// AddWork is when work of the given seconds, started at start, ends: the
// time off between the spans is skipped (work resumes at the next shift).
// The start is moved to the next working instant. ok is false when the
// calendar ends first.
func (c *Calendar) AddWork(start time.Time, seconds float64) (s, end time.Time, ok bool) {
	s, ok = c.NextWorking(start)
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	if seconds <= 0 {
		return s, s, true
	}
	end, ok = c.at(c.position(s) + seconds)
	return s, end, ok
}

// SubWork is when work of the given seconds must start to end at end
// (moved back to the end of working time). ok is false when the calendar
// starts too late.
func (c *Calendar) SubWork(end time.Time, seconds float64) (start, e time.Time, ok bool) {
	e, ok = c.PrevWorking(end)
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	if seconds <= 0 {
		return e, e, true
	}
	p := c.position(e) - seconds
	if p < -1e-6 {
		return time.Time{}, time.Time{}, false
	}
	// The start sits at the beginning of working time, not at the end of
	// the span before.
	if start, ok = c.at(p); ok {
		start, ok = c.NextWorking(start)
	}
	return start, e, ok
}

// WorkBetween is the working seconds in [from, to).
func (c *Calendar) WorkBetween(from, to time.Time) float64 {
	if !to.After(from) {
		return 0
	}
	return c.position(to) - c.position(from)
}
