// Package airport is the Aeroporti pack (docs/modules/AIRPORT.md): the flight plan
// from the AODB, the gates' HVAC driven by it, the use of preconditioned air
// (PCA) and 400 Hz ground power (GPU) per flight and airline, AGL and BHS
// states as alarms, and the airport's KPIs.
//
// This file is the arithmetic of time: when a gate is occupied, from its
// flights. Every time is an instant (UTC inside); the AODB's local times
// are read in the airport's zone when imported, so a flight across a change
// of the clocks lasts what it lasts.
package airport

import (
	"sort"
	"strings"
	"time"
)

// Directions of a flight.
const (
	Arrival   = "A"
	Departure = "D"
)

// Flight is one movement at a gate.
type Flight struct {
	ID           int64      `json:"id"`
	Flight       string     `json:"flight"`
	Direction    string     `json:"direction"`
	SchedDate    string     `json:"sched_date"`
	Airline      string     `json:"airline"`
	Gate         string     `json:"gate"`
	Stand        string     `json:"stand"`
	AircraftType string     `json:"aircraft_type"`
	Scheduled    time.Time  `json:"scheduled"`
	Estimated    *time.Time `json:"estimated,omitempty"`
	Actual       *time.Time `json:"actual,omitempty"`
	Passengers   *int       `json:"passengers,omitempty"`
	Status       string     `json:"status"`
	Source       string     `json:"source"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// Best is the flight's best known time at the gate: actual, else
// estimated, else scheduled (on-block for an arrival, off-block for a
// departure).
func (f *Flight) Best() time.Time {
	if f.Actual != nil {
		return *f.Actual
	}
	if f.Estimated != nil {
		return *f.Estimated
	}
	return f.Scheduled
}

// Cancelled says whether the AODB cancelled the flight.
func (f *Flight) Cancelled() bool {
	s := strings.ToUpper(strings.TrimSpace(f.Status))
	return s == "CNL" || s == "CX" || s == "X" || s == "CANCELLED" || s == "CANCELED" || s == "CANCELLATO"
}

// Params are how long before and after its flights a gate is conditioned.
type Params struct {
	// Lead: the HVAC starts this long before the gate is needed.
	Lead time.Duration `json:"lead"`
	// Lag: it stops this long after the gate is free.
	Lag time.Duration `json:"lag"`
	// ArrivalDwell: how long an arrival keeps the gate when no departure
	// follows (deplaning).
	ArrivalDwell time.Duration `json:"arrival_dwell"`
	// Boarding: how long before a departure the gate is in use.
	Boarding time.Duration `json:"boarding"`
	// MergeGap: two windows closer than this become one (switching off
	// for a short gap costs more than it saves).
	MergeGap time.Duration `json:"merge_gap"`
}

// Window is a stretch of time a gate must be conditioned in, and the
// flights that call for it.
type Window struct {
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Flights []int64   `json:"flights"`
}

// Contains says whether t is in the window.
func (w *Window) Contains(t time.Time) bool { return !t.Before(w.Start) && t.Before(w.End) }

// Occupied is when a flight occupies its gate (without the HVAC's lead and
// lag): an arrival from on-block for the dwell, a departure from the start
// of boarding to off-block.
func Occupied(f *Flight, p Params) (time.Time, time.Time) {
	t := f.Best()
	if f.Direction == Arrival {
		return t, t.Add(p.ArrivalDwell)
	}
	return t.Add(-p.Boarding), t
}

// FlightWindow is the window a flight calls for: its occupation, started
// Lead earlier and ended Lag later.
func FlightWindow(f *Flight, p Params) Window {
	a, b := Occupied(f, p)
	return Window{Start: a.Add(-p.Lead), End: b.Add(p.Lag), Flights: []int64{f.ID}}
}

// Windows are a gate's windows from its flights, merged where they overlap
// or are closer than MergeGap. Cancelled flights call for nothing.
func Windows(flights []Flight, p Params) []Window {
	var ws []Window
	for i := range flights {
		if flights[i].Cancelled() {
			continue
		}
		ws = append(ws, FlightWindow(&flights[i], p))
	}
	sort.Slice(ws, func(i, j int) bool { return ws[i].Start.Before(ws[j].Start) })
	var out []Window
	for _, w := range ws {
		if n := len(out); n > 0 && !w.Start.After(out[n-1].End.Add(p.MergeGap)) {
			if w.End.After(out[n-1].End) {
				out[n-1].End = w.End
			}
			out[n-1].Flights = append(out[n-1].Flights, w.Flights...)
			continue
		}
		out = append(out, w)
	}
	return out
}

// Due is the window a gate is in at now, if any.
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

// Overlap is how much of [from, to) the windows cover.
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

// FixedSchedule is the timetable a gate's HVAC would keep without the
// flights: every day from Start to End, local time ("05:00", "23:00"; an End
// before the Start runs past midnight).
type FixedSchedule struct {
	Start string `json:"start"`
	End   string `json:"end"`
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
	lf := from.In(loc).AddDate(0, 0, -1)
	var out []Window
	for d := time.Date(lf.Year(), lf.Month(), lf.Day(), 0, 0, 0, 0, loc); d.Before(to); d = time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, loc) {
		a := time.Date(d.Year(), d.Month(), d.Day(), sh, sm, 0, 0, loc)
		ed := d.Day()
		if eh*60+em <= sh*60+sm {
			ed++
		}
		b := time.Date(d.Year(), d.Month(), ed, eh, em, 0, 0, loc)
		if b.After(from) && a.Before(to) {
			out = append(out, Window{Start: a, End: b})
		}
	}
	return out
}

// Savings compares a gate's HVAC run by the flights with the fixed
// schedule over a period.
type Savings struct {
	FlightHours float64 `json:"flight_hours"`
	FixedHours  float64 `json:"fixed_hours"`
	SavedHours  float64 `json:"saved_hours"`
	SavedKWh    float64 `json:"saved_kwh"`
	SavedCost   float64 `json:"saved_cost"`
	SavedPct    float64 `json:"saved_pct"`
}

// SavingsOf works out the saving of running hours (the flight-driven ones)
// against the fixed schedule, at kw and price per kWh.
func SavingsOf(running []Window, fixed FixedSchedule, from, to time.Time, loc *time.Location, kw, price float64) Savings {
	fh := Overlap(running, from, to).Hours()
	xh := Overlap(fixed.Windows(from, to, loc), from, to).Hours()
	s := Savings{FlightHours: r3(fh), FixedHours: r3(xh), SavedHours: r3(xh - fh)}
	s.SavedKWh = r3((xh - fh) * kw)
	s.SavedCost = r2((xh - fh) * kw * price)
	if xh > 0 {
		s.SavedPct = r2(100 * (xh - fh) / xh)
	}
	return s
}

// Action is a command sent to a gate's HVAC: on or off, at a time.
type Action struct {
	On bool
	At time.Time
}

// RunWindows turns a gate's commands into the windows the HVAC ran in
// (until the end of the period when the last command was on).
func RunWindows(actions []Action, to time.Time) []Window {
	sort.SliceStable(actions, func(i, j int) bool { return actions[i].At.Before(actions[j].At) })
	var out []Window
	var start *time.Time
	for _, a := range actions {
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
