// Package resources is the module "Risorse e prenotazioni"
// (docs/modules/RESOURCES.md): the things a site books — a meeting room, a
// loading bay, a hotel room, a laboratory, a berth, a gate — made
// ready before each booking and shut down after it, the services used
// meanwhile charged to the booking's customer, and their figures. Nothing in
// it belongs to one trade: what a resource is, what its services are called
// and where the bookings come from is configuration.
//
// Who is in a space, as the sensors see it, is the module occupancy
// (docs/modules/OCCUPANCY.md); here a resource is what was booked.
//
// This file is the arithmetic of time: when a resource is taken, from its
// bookings, and when it must run. Every time is an instant (UTC inside);
// local times are read in the organization's zone when they come in, so a
// booking across a change of the clocks lasts what it lasts.
package resources

import (
	"slices"
	"sort"
	"strings"
	"time"
)

// Booking is one use of a resource.
type Booking struct {
	ID int64 `json:"id"`
	// ExternalID names the booking where it comes from: the same one again
	// updates it.
	ExternalID string `json:"external_id"`
	Title      string `json:"title"`
	// Resource is the code of the resource booked ("" not given yet); a
	// booking may come before its resource is configured.
	Resource string `json:"resource"`
	// Customer is who pays for the services used ("" nobody).
	Customer  string `json:"customer"`
	People    *int   `json:"people,omitempty"`
	Status    string `json:"status"`
	Cancelled bool   `json:"cancelled"`
	// Planned, estimated and actual times; at least one planned, estimated
	// or actual time is there.
	Start          *time.Time `json:"start,omitempty"`
	End            *time.Time `json:"end,omitempty"`
	EstimatedStart *time.Time `json:"estimated_start,omitempty"`
	EstimatedEnd   *time.Time `json:"estimated_end,omitempty"`
	ActualStart    *time.Time `json:"actual_start,omitempty"`
	ActualEnd      *time.Time `json:"actual_end,omitempty"`
	// From and To are when it takes the resource (Occupied), stored with it.
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Source    string    `json:"source"`
	UpdatedAt time.Time `json:"updated_at"`
}

// first is the first time known.
func first(ts ...*time.Time) *time.Time {
	for _, t := range ts {
		if t != nil {
			return t
		}
	}
	return nil
}

// planned is how long the booking was to last: its planned times apart, def
// when it does not have both.
func (b *Booking) planned(def time.Duration) time.Duration {
	if b.Start != nil && b.End != nil && b.End.After(*b.Start) {
		return b.End.Sub(*b.Start)
	}
	return def
}

// Occupied is when the booking takes its resource: from its best known start
// (actual, else estimated, else planned) to its best known end. A start
// later than planned moves an end nobody has updated by as much; a booking
// with one time alone lasts def. The end is always after the start (zero
// times: it carries none).
func (b *Booking) Occupied(def time.Duration) (from, to time.Time) {
	last := b.planned(def)
	start := first(b.ActualStart, b.EstimatedStart, b.Start)
	end := first(b.ActualEnd, b.EstimatedEnd)
	if end == nil && b.End != nil {
		e := *b.End
		if start != nil && b.Start != nil && start.After(*b.Start) {
			e = e.Add(start.Sub(*b.Start))
		}
		end = &e
	}
	switch {
	case start == nil && end == nil:
		return time.Time{}, time.Time{}
	case start == nil:
		return end.Add(-last), *end
	case end == nil:
		return *start, start.Add(last)
	case end.After(*start):
		return *start, *end
	case b.ActualEnd != nil:
		// It ended before it was to start: it was there earlier.
		return end.Add(-last), *end
	default:
		// The end known is stale, the start has passed it.
		return *start, start.Add(last)
	}
}

// Params are how long before and after its bookings a resource runs.
type Params struct {
	// Lead: it starts this long before a booking.
	Lead time.Duration `json:"lead"`
	// Lag: it stops this long after.
	Lag time.Duration `json:"lag"`
	// MergeGap: two windows this close or closer are one (switching off for
	// a short gap costs more than it saves).
	MergeGap time.Duration `json:"merge_gap"`
}

// Window is a stretch of time a resource must run in, and the bookings that
// call for it.
type Window struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Bookings []int64   `json:"bookings"`
}

// Contains says whether t is in the window.
func (w *Window) Contains(t time.Time) bool { return !t.Before(w.Start) && t.Before(w.End) }

// Windows are a resource's windows from its bookings, each started Lead
// earlier and ended Lag later, merged where they overlap or are MergeGap
// apart or less. Cancelled bookings call for nothing.
func Windows(bookings []Booking, p Params) []Window {
	var ws []Window
	for i := range bookings {
		b := &bookings[i]
		if b.Cancelled || !b.To.After(b.From) {
			continue
		}
		ws = append(ws, Window{Start: b.From.Add(-p.Lead), End: b.To.Add(p.Lag), Bookings: []int64{b.ID}})
	}
	sort.SliceStable(ws, func(i, j int) bool { return ws[i].Start.Before(ws[j].Start) })
	var out []Window
	for _, w := range ws {
		if n := len(out); n > 0 && !w.Start.After(out[n-1].End.Add(p.MergeGap)) {
			if w.End.After(out[n-1].End) {
				out[n-1].End = w.End
			}
			out[n-1].Bookings = append(out[n-1].Bookings, w.Bookings...)
			continue
		}
		out = append(out, w)
	}
	return out
}

// Due is the window a resource is in at now, if any.
func Due(ws []Window, now time.Time) *Window {
	for i := range ws {
		if ws[i].Contains(now) {
			return &ws[i]
		}
	}
	return nil
}

// Next is the next window to start after now, if any.
func Next(ws []Window, now time.Time) *Window {
	for i := range ws {
		if ws[i].Start.After(now) {
			return &ws[i]
		}
	}
	return nil
}

// Overlap is how much of [from, to) the windows, which do not overlap each
// other, cover.
func Overlap(ws []Window, from, to time.Time) time.Duration {
	var d time.Duration
	for _, w := range ws {
		a, b := w.Start, w.End
		if a.Before(from) {
			a = from
		}
		if b.After(to) {
			b = to
		}
		if b.After(a) {
			d += b.Sub(a)
		}
	}
	return d
}

// Intersect is the stretches of time in both lists of windows (each list in
// time order and without overlaps).
func Intersect(a, b []Window) []Window {
	var out []Window
	for i, j := 0, 0; i < len(a) && j < len(b); {
		s, e := a[i].Start, a[i].End
		if b[j].Start.After(s) {
			s = b[j].Start
		}
		if b[j].End.Before(e) {
			e = b[j].End
		}
		if e.After(s) {
			out = append(out, Window{Start: s, End: e})
		}
		if a[i].End.Before(b[j].End) {
			i++
		} else {
			j++
		}
	}
	return out
}

// FixedSchedule is the timetable a resource would keep without its
// bookings: from Start to End, local time ("05:00", "23:00"; an End before
// the Start runs past midnight), on its Days (0 Sunday to 6 Saturday; none:
// every day).
type FixedSchedule struct {
	Start string `json:"start"`
	End   string `json:"end"`
	Days  []int  `json:"days"`
}

func clock(s string) (int, int, bool) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, 0, false
	}
	return t.Hour(), t.Minute(), true
}

// Valid says whether both times read.
func (s FixedSchedule) Valid() bool {
	_, _, a := clock(s.Start)
	_, _, b := clock(s.End)
	return a && b
}

// Windows are the fixed schedule's windows over [from, to) in loc: local
// wall-clock times, so a day the clocks change keeps its timetable and is
// an hour shorter or longer when it runs across the change.
func (s FixedSchedule) Windows(from, to time.Time, loc *time.Location) []Window {
	sh, sm, ok1 := clock(s.Start)
	eh, em, ok2 := clock(s.End)
	if !ok1 || !ok2 || loc == nil {
		return nil
	}
	lf := from.In(loc)
	var out []Window
	// The days are counted at noon UTC: some zones have no midnight on the
	// day their clocks change.
	for d := time.Date(lf.Year(), lf.Month(), lf.Day()-1, 12, 0, 0, 0, time.UTC); ; d = d.AddDate(0, 0, 1) {
		a := time.Date(d.Year(), d.Month(), d.Day(), sh, sm, 0, 0, loc)
		if !a.Before(to) {
			return out
		}
		if len(s.Days) > 0 && !slices.Contains(s.Days, int(d.Weekday())) {
			continue
		}
		ed := d.Day()
		if eh*60+em <= sh*60+sm {
			ed++
		}
		if b := time.Date(d.Year(), d.Month(), ed, eh, em, 0, 0, loc); b.After(from) {
			out = append(out, Window{Start: a, End: b})
		}
	}
}

// Savings compares a resource run by its bookings with its fixed schedule
// over a period.
type Savings struct {
	RunHours   float64 `json:"run_hours"`
	FixedHours float64 `json:"fixed_hours"`
	SavedHours float64 `json:"saved_hours"`
	SavedKWh   float64 `json:"saved_kwh"`
	SavedCost  float64 `json:"saved_cost"`
	SavedPct   float64 `json:"saved_pct"`
}

// SavingsOf works out the saving of the hours run against the fixed
// schedule, at kw and price per kWh.
func SavingsOf(running []Window, fixed FixedSchedule, from, to time.Time, loc *time.Location, kw, price float64) Savings {
	rh := Overlap(running, from, to).Hours()
	xh := Overlap(fixed.Windows(from, to, loc), from, to).Hours()
	s := Savings{RunHours: r3(rh), FixedHours: r3(xh), SavedHours: r3(xh - rh)}
	s.SavedKWh = r3((xh - rh) * kw)
	s.SavedCost = r2((xh - rh) * kw * price)
	if xh > 0 {
		s.SavedPct = r2(100 * (xh - rh) / xh)
	}
	return s
}

// Command is what a resource was told, on or off, at a time.
type Command struct {
	On bool
	At time.Time
}

// RunWindows turns a resource's commands into the windows it ran in (until
// the end of the period when the last command was on).
func RunWindows(commands []Command, to time.Time) []Window {
	sort.SliceStable(commands, func(i, j int) bool { return commands[i].At.Before(commands[j].At) })
	var out []Window
	var start *time.Time
	for _, a := range commands {
		switch {
		case a.On && start == nil:
			t := a.At
			start = &t
		case !a.On && start != nil:
			out = append(out, Window{Start: *start, End: a.At})
			start = nil
		}
	}
	if start != nil && to.After(*start) {
		out = append(out, Window{Start: *start, End: to})
	}
	return out
}

func r2(v float64) float64 { return float64(int64(v*100+sign(v)*0.5)) / 100 }
func r3(v float64) float64 { return float64(int64(v*1000+sign(v)*0.5)) / 1000 }

func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}
