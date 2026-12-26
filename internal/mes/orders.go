// Package mes is OpenEdge's MES-lite (docs/modules/MES.md): production orders,
// downtime, statistical process control, lot genealogy and the ERP
// connectors, on top of the plant model, the OEE engine, the shifts and the
// ISA-18.2 alarms that are already there.
//
// The pure parts (the order state machine, the counter accounting, the
// downtime detector, the Pareto, the genealogy walk) have no database and are
// unit tested; Store holds the queries; Runtime is the live part core-api
// runs (counters, detection, automatic SPC samples, the namespace).
package mes

import (
	"errors"
	"fmt"
	"math"
)

// Order states, after ISA-95 Part 3 (job order dispatch status). A released
// order may run; a running one may pause and resume; completed means the
// machine finished it, closed that its quantities are final (what an ERP
// confirmation reports).
const (
	StatusPlanned   = "planned"
	StatusReleased  = "released"
	StatusRunning   = "running"
	StatusPaused    = "paused"
	StatusCompleted = "completed"
	StatusClosed    = "closed"
	// StatusCancelled is an order that is not made (any more): what it made is
	// kept, it holds no machine and no ERP hears of it.
	StatusCancelled = "cancelled"
)

// Statuses in lifecycle order.
var Statuses = []string{StatusPlanned, StatusReleased, StatusRunning, StatusPaused, StatusCompleted, StatusClosed, StatusCancelled}

// Order actions.
const (
	ActionRelease  = "release"
	ActionStart    = "start"
	ActionPause    = "pause"
	ActionResume   = "resume"
	ActionComplete = "complete"
	ActionClose    = "close"
	// ActionReopen takes a completed order back to paused (quantities to fix),
	// a cancelled one to where it was: planned if it never started.
	ActionReopen = "reopen"
	ActionCancel = "cancel" // with a reason
)

var transitions = map[string]map[string]string{
	ActionRelease:  {StatusPlanned: StatusReleased},
	ActionStart:    {StatusPlanned: StatusRunning, StatusReleased: StatusRunning},
	ActionPause:    {StatusRunning: StatusPaused},
	ActionResume:   {StatusPaused: StatusRunning},
	ActionComplete: {StatusRunning: StatusCompleted, StatusPaused: StatusCompleted},
	ActionClose:    {StatusCompleted: StatusClosed},
	ActionReopen:   {StatusCompleted: StatusPaused, StatusCancelled: StatusPaused},
	ActionCancel: {StatusPlanned: StatusCancelled, StatusReleased: StatusCancelled, StatusRunning: StatusCancelled,
		StatusPaused: StatusCancelled},
}

// ErrTransition is an action the order's state does not allow.
var ErrTransition = errors.New("transition not allowed")

// Transition returns the state an action leads to from a state.
func Transition(from, action string) (string, error) {
	t, ok := transitions[action]
	if !ok {
		return "", fmt.Errorf("unknown action %q (release, start, pause, resume, complete, close, reopen, cancel)", action)
	}
	to, ok := t[from]
	if !ok {
		return "", fmt.Errorf("%w: %s from %s", ErrTransition, action, from)
	}
	return to, nil
}

// Counting reports whether an order in this state reads its counters: only
// while it runs. A paused order's machine may be producing scrap during a
// changeover that belongs to no order.
func Counting(status string) bool { return status == StatusRunning }

// Active reports whether an order is the one on its machine (running or
// paused): at most one per machine.
func Active(status string) bool { return status == StatusRunning || status == StatusPaused }

// CounterDelta is how much a cumulative counter advanced from last to cur.
//
// A counter that went down was reset (a PLC restart, an operator zeroing
// it) or wrapped around: with max > 0 (the counter's largest value, 65535 for
// a 16-bit register) a drop of more than half the range is a rollover and
// counts what was left to max plus cur; any other drop is a reset, and what
// the counter shows now was produced since. A first reading (last NaN)
// counts nothing: it is where the order starts.
func CounterDelta(last, cur, max float64) (delta float64, reset bool) {
	if math.IsNaN(last) || math.IsNaN(cur) || math.IsInf(cur, 0) {
		return 0, false
	}
	if cur >= last {
		return cur - last, false
	}
	if max > 0 && last <= max && last-cur > max/2 {
		return (max - last) + cur + 1, false
	}
	if cur < 0 {
		return 0, true
	}
	return cur, true
}

// CounterState is where a cumulative counter stands between two readings.
//
// A counter that goes down may have been reset, may have wrapped around, or
// may be a reading gone wrong: a link that drops for a moment reads zero, then
// the counter as it was. Taken at its word, the glitch would count everything
// the counter shows a second time. So a drop is only suspect until a later
// reading says what it was: back at the last value or above it, nothing
// happened; advanced from the lower value, the counter did start again.
type CounterState struct {
	// Last is the last value counted, NaN before the first.
	Last float64
	// Suspect is the lower value read since, nil for none.
	Suspect *float64
	// Before is, when the counting stopped or started on a drop nothing had
	// confirmed, the value ahead of it (nil: no such drop): the counter back
	// there was only misread.
	Before *float64
}

// Next is the state after a reading, what it counts, and whether it
// confirmed a reset.
func (c CounterState) Next(cur, max float64) (next CounterState, delta float64, reset bool) {
	switch {
	case math.IsNaN(cur) || math.IsInf(cur, 0):
		return c, 0, false
	case c.Before != nil && cur >= *c.Before:
		return CounterState{Last: cur}, 0, false
	case math.IsNaN(c.Last), cur == c.Last:
		next = CounterState{Last: cur}
		if c.Before != nil && dropped(*c.Before, cur) {
			next.Before = c.Before
		}
		return next, 0, false
	case cur > c.Last:
		return CounterState{Last: cur}, cur - c.Last, false
	case c.Suspect == nil || cur <= *c.Suspect:
		return CounterState{Last: c.Last, Suspect: &cur, Before: c.Before}, 0, false
	}
	low := *c.Suspect
	delta, reset = counterDrop(c.Last, low, max)
	return CounterState{Last: cur}, delta + math.Max(0, cur-math.Max(0, low)), reset
}

// Settle decides a drop nothing confirmed, because the counting ends: with
// the counter's value now when there is one, as a restart otherwise (a
// rollover only from the top of the range: the machine that stops with the
// order may have been switched off). The value it dropped from is kept, for
// a counting that starts again.
func (c CounterState) Settle(now *float64, max float64) (next CounterState, delta float64, reset bool) {
	if c.Suspect == nil {
		return c, 0, false
	}
	next = c
	if now != nil {
		next, delta, reset = c.Next(*now, max)
	}
	if next.Suspect != nil {
		last, low := next.Last, *next.Suspect
		if low <= 0 || last < 0.9*max {
			max = 0
		}
		delta, reset = counterDrop(last, low, max)
		next = CounterState{Last: low}
		if dropped(last, low) {
			next.Before = &last
		}
	}
	return next, delta, reset
}

// dropped tells a counter that started again from one corrected on the
// machine: nobody starts again from a tenth below.
func dropped(last, low float64) bool { return last-low > last/10 }

// counterDrop is what a counter gone from last down to low counted. A drop
// that is a value corrected on the machine made nothing; any other is
// CounterDelta's.
func counterDrop(last, low, max float64) (delta float64, reset bool) {
	if !dropped(last, low) {
		return 0, false
	}
	return CounterDelta(last, low, max)
}

// Quantities are an order's produced pieces.
type Quantities struct {
	Good  float64 `json:"good"`
	Scrap float64 `json:"scrap"`
	Total float64 `json:"total"`
}

// FromCounters derives good, scrap and total from the counter roles an order
// has: any two of them give the third; a total alone counts as good.
func FromCounters(good, total, scrap *float64) Quantities {
	var q Quantities
	switch {
	case good != nil && scrap != nil:
		q.Good, q.Scrap = *good, *scrap
	case good != nil && total != nil:
		q.Good, q.Scrap = *good, math.Max(0, *total-*good)
	case total != nil && scrap != nil:
		q.Good, q.Scrap = math.Max(0, *total-*scrap), *scrap
	case good != nil:
		q.Good = *good
	case total != nil:
		q.Good = *total
	case scrap != nil:
		q.Scrap = *scrap
	}
	q.Total = q.Good + q.Scrap
	return q
}

// OrderOEE is an order's OEE over the time it was running, in the ISO
// 22400 terms the OEE engine uses.
type OrderOEE struct {
	// PlannedSeconds: the time the order was running (start to completion,
	// pauses left out) less the planned downtime in it.
	PlannedSeconds float64 `json:"planned_seconds"`
	// DowntimeSeconds: unplanned downtime in that time.
	DowntimeSeconds float64 `json:"downtime_seconds"`
	RunSeconds      float64 `json:"run_seconds"`
	Availability    float64 `json:"availability"`
	// Performance is nil without an ideal cycle time.
	Performance *float64 `json:"performance,omitempty"`
	Quality     *float64 `json:"quality,omitempty"`
	OEE         *float64 `json:"oee,omitempty"`
}

// ComputeOrderOEE works out an order's OEE: availability = run time over
// planned time, performance = ideal cycle × total pieces over run time,
// quality = good over total. Percentages, each capped at 100.
func ComputeOrderOEE(activeSeconds, plannedDowntime, unplannedDowntime, idealCycle float64, q Quantities) OrderOEE {
	ideal := 0.0
	if idealCycle > 0 {
		ideal = idealCycle * q.Total
	}
	return ComputeOEEIdeal(activeSeconds, plannedDowntime, unplannedDowntime, ideal, q)
}

// ComputeOEEIdeal is ComputeOrderOEE with the ideal time of the pieces
// made given whole (a routing's: each operation's run time per unit times
// its pieces); performance is nil without one.
func ComputeOEEIdeal(activeSeconds, plannedDowntime, unplannedDowntime, idealSeconds float64, q Quantities) OrderOEE {
	o := OrderOEE{}
	o.PlannedSeconds = math.Max(0, activeSeconds-plannedDowntime)
	o.DowntimeSeconds = math.Min(o.PlannedSeconds, math.Max(0, unplannedDowntime))
	o.RunSeconds = o.PlannedSeconds - o.DowntimeSeconds
	o.Availability = 100
	if o.PlannedSeconds > 0 {
		o.Availability = 100 * o.RunSeconds / o.PlannedSeconds
	}
	a := o.Availability / 100
	if idealSeconds > 0 && o.RunSeconds > 0 {
		p := math.Min(100, 100*idealSeconds/o.RunSeconds)
		o.Performance = &p
	}
	if q.Total > 0 {
		v := 100 * q.Good / q.Total
		o.Quality = &v
	}
	if o.Performance != nil && o.Quality != nil {
		v := a * (*o.Performance / 100) * (*o.Quality / 100) * 100
		o.OEE = &v
	}
	return o
}

// Interval is a stretch of time in Unix seconds.
type Interval struct{ From, To float64 }

// Overlap is the length of a ∩ b.
func Overlap(a, b Interval) float64 {
	lo, hi := math.Max(a.From, b.From), math.Min(a.To, b.To)
	if hi <= lo {
		return 0
	}
	return hi - lo
}

// ActiveIntervals are the stretches an order ran, from its status events in
// time order: from each move to running to the next move away from it. An
// order still running is open up to now.
func ActiveIntervals(events []StatusChange, now float64) []Interval {
	var out []Interval
	start := math.NaN()
	for _, e := range events {
		if e.To == StatusRunning && math.IsNaN(start) {
			start = e.At
		} else if e.To != StatusRunning && !math.IsNaN(start) {
			out = append(out, Interval{From: start, To: e.At})
			start = math.NaN()
		}
	}
	if !math.IsNaN(start) && now > start {
		out = append(out, Interval{From: start, To: now})
	}
	return out
}

// StatusChange is an order moving to a state at a time (Unix seconds).
type StatusChange struct {
	To string
	At float64
}
