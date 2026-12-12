package automation

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// A time program: what value a point should have at what time of the
// week, the days that are different, and when it applies. Everything in
// this file is pure — no database, no clock — so that "the value now" and
// "the next event" are exactly what the tests say.
//
// Semantics:
//
//   - A day runs the events of the exception with the highest priority
//     (lowest number, 1…16 as in BACnet; on a tie the first listed) whose
//     days hold it, otherwise the events of its weekday. An exception
//     replaces the whole day: an exception with no events is a day with no
//     changes.
//   - An event's value holds until the next event, across midnight and
//     across days with no events. With a default value, each day starts
//     from it at 00:00 instead (the BACnet Schedule_Default), unless the
//     day has an event at 00:00.
//   - Outside the effective dates the program is not in force: no value,
//     no events.
//   - Times are wall-clock times of the program's zone; each is turned into
//     an instant with time.Date for its own day (WallTime), so the changes of
//     daylight saving time move nothing.

// Value types of a program.
const (
	TypeNumber = "number"
	TypeBool   = "bool"
	TypeEnum   = "enum"
	TypeText   = "text"
)

// Limits.
const (
	MaxEventsPerDay = 48
	MaxExceptions   = 100
	MaxTextLen      = 256
	// lookback is how far back "the value now" looks for the last event.
	lookback = 400
)

// ErrValidation marks an error in what the caller sent.
var ErrValidation = errors.New("invalid")

type validationError struct{ msg string }

func (e *validationError) Error() string { return e.msg }
func (e *validationError) Unwrap() error { return ErrValidation }

func validation(format string, a ...interface{}) error {
	return &validationError{fmt.Sprintf(format, a...)}
}

// IsValidation reports whether err is about what the caller sent.
func IsValidation(err error) bool { return errors.Is(err, ErrValidation) }

// Event is a time of day and the value from then on.
type Event struct {
	Time  string      `json:"time"`
	Value interface{} `json:"value"`
}

// Exception is a set of days that run their own events instead of the
// week's: the days of a calendar, or one day or a range of days.
type Exception struct {
	Name       string  `json:"name"`
	CalendarID int     `json:"calendar_id,omitempty"`
	Date       string  `json:"date,omitempty"`
	To         string  `json:"to,omitempty"`
	Priority   int     `json:"priority"`
	Events     []Event `json:"events"`
}

// EnumOption names one value of an enum program.
type EnumOption struct {
	Value float64 `json:"value"`
	Label string  `json:"label"`
}

// Program is a week of events, its exceptions and its effective dates.
type Program struct {
	ValueType  string       `json:"value_type"`
	Options    []EnumOption `json:"options,omitempty"`
	Weekly     [7][]Event   `json:"weekly"`
	Exceptions []Exception  `json:"exceptions"`
	Default    interface{}  `json:"default_value,omitempty"`
	From       string       `json:"effective_from,omitempty"`
	To         string       `json:"effective_to,omitempty"`
}

// Transition is a change the program makes: at an instant, a value.
type Transition struct {
	At     time.Time   `json:"at"`
	Value  interface{} `json:"value"`
	Source string      `json:"source"`
	Day    string      `json:"day"`
}

// Sources of a transition.
const (
	SourceWeekly    = "weekly"
	SourceDefault   = "default"
	SourceException = "exception"
)

// State is the program at an instant: whether it is in force, the value it
// gives and since when.
type State struct {
	InForce bool        `json:"in_force"`
	Value   interface{} `json:"value"`
	Since   *time.Time  `json:"since,omitempty"`
	Source  string      `json:"source,omitempty"`
}

// ---- validation -------------------------------------------------------------

// Validate checks the program and puts it in canonical form: events sorted
// by time, values of the program's type. calendarOK says whether a
// calendar id is one of the organization's (nil: not checked).
func (p *Program) Validate(calendarOK func(int) bool) error {
	if err := p.validateType(); err != nil {
		return err
	}
	for d := range p.Weekly {
		evs, err := p.normalizeEvents(p.Weekly[d])
		if err != nil {
			return validation("%s: %v", weekdayNames[d], err)
		}
		p.Weekly[d] = evs
	}
	if len(p.Exceptions) > MaxExceptions {
		return validation("at most %d exceptions", MaxExceptions)
	}
	if p.Exceptions == nil {
		p.Exceptions = []Exception{}
	}
	for i := range p.Exceptions {
		if err := p.validateException(&p.Exceptions[i], calendarOK); err != nil {
			return validation("exception %d: %v", i+1, err)
		}
	}
	if p.Default != nil {
		v, err := p.CheckValue(p.Default)
		if err != nil {
			return validation("default value: %v", err)
		}
		p.Default = v
	}
	return p.validateDates()
}

func (p *Program) validateType() error {
	p.ValueType = strings.ToLower(strings.TrimSpace(p.ValueType))
	switch p.ValueType {
	case TypeNumber, TypeBool, TypeText:
		p.Options = nil
	case TypeEnum:
		if len(p.Options) < 2 || len(p.Options) > 64 {
			return validation("an enum program names 2 to 64 values (options)")
		}
		seen := map[float64]bool{}
		for i := range p.Options {
			o := &p.Options[i]
			o.Label = strings.TrimSpace(o.Label)
			if seen[o.Value] || o.Label == "" || math.IsNaN(o.Value) || math.IsInf(o.Value, 0) {
				return validation("enum option %d: a distinct number and a label", i+1)
			}
			seen[o.Value] = true
		}
	default:
		return validation("value_type must be number, bool, enum or text")
	}
	return nil
}

func (p *Program) validateDates() error {
	var from Date
	if p.From != "" {
		d, err := ParseDate(p.From)
		if err != nil {
			return validation("effective_from: %v", err)
		}
		from = d
	}
	if p.To != "" {
		to, err := ParseDate(p.To)
		if err != nil {
			return validation("effective_to: %v", err)
		}
		if p.From != "" && to.Before(from) {
			return validation("the effective dates end before they start")
		}
	}
	return nil
}

var weekdayNames = [7]string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

func (p *Program) validateException(ex *Exception, calendarOK func(int) bool) error {
	ex.Name = strings.TrimSpace(ex.Name)
	if len(ex.Name) > 120 {
		return fmt.Errorf("the name is longer than 120 characters")
	}
	if ex.Priority == 0 {
		ex.Priority = 16
	}
	if ex.Priority < 1 || ex.Priority > 16 {
		return fmt.Errorf("priority is 1 (highest) to 16")
	}
	switch {
	case ex.CalendarID > 0:
		ex.Date, ex.To = "", ""
		if calendarOK != nil && !calendarOK(ex.CalendarID) {
			return fmt.Errorf("calendar %d is not a calendar of this organization", ex.CalendarID)
		}
	case ex.Date != "":
		from, err := ParseDate(ex.Date)
		if err != nil {
			return err
		}
		if ex.To != "" {
			to, err := ParseDate(ex.To)
			if err != nil {
				return err
			}
			if to.Before(from) {
				return fmt.Errorf("the range ends before it starts")
			}
		}
	default:
		return fmt.Errorf("an exception names a calendar (calendar_id) or a date")
	}
	evs, err := p.normalizeEvents(ex.Events)
	if err != nil {
		return err
	}
	ex.Events = evs
	return nil
}

func (p *Program) normalizeEvents(in []Event) ([]Event, error) {
	if len(in) > MaxEventsPerDay {
		return nil, fmt.Errorf("at most %d events a day", MaxEventsPerDay)
	}
	out := make([]Event, 0, len(in))
	seen := map[int]bool{}
	for _, e := range in {
		sec, err := parseClock(e.Time)
		if err != nil {
			return nil, err
		}
		if seen[sec] {
			return nil, fmt.Errorf("two events at %s", clockString(sec))
		}
		seen[sec] = true
		v, err := p.CheckValue(e.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", clockString(sec), err)
		}
		out = append(out, Event{Time: clockString(sec), Value: v})
	}
	sort.SliceStable(out, func(i, j int) bool { return mustClock(out[i].Time) < mustClock(out[j].Time) })
	return out, nil
}

// CheckValue checks a value against the program's type and returns it in
// canonical form (float64, bool or string).
func (p *Program) CheckValue(v interface{}) (interface{}, error) {
	switch p.ValueType {
	case TypeBool:
		switch x := v.(type) {
		case bool:
			return x, nil
		case float64:
			if x == 0 || x == 1 {
				return x == 1, nil
			}
		case int:
			if x == 0 || x == 1 {
				return x == 1, nil
			}
		}
		return nil, fmt.Errorf("%v is not true or false", v)
	case TypeNumber, TypeEnum:
		var f float64
		switch x := v.(type) {
		case float64:
			f = x
		case int:
			f = float64(x)
		default:
			return nil, fmt.Errorf("%v is not a number", v)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("%v is not a number", v)
		}
		if p.ValueType == TypeEnum {
			for _, o := range p.Options {
				if o.Value == f {
					return f, nil
				}
			}
			return nil, fmt.Errorf("%v is not one of the enum's values", v)
		}
		return f, nil
	case TypeText:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%v is not a text", v)
		}
		if len(s) > MaxTextLen {
			return nil, fmt.Errorf("a text value is at most %d characters", MaxTextLen)
		}
		return s, nil
	}
	return nil, fmt.Errorf("unknown value type %q", p.ValueType)
}

func mustClock(s string) int {
	sec, _ := parseClock(s)
	return sec
}

// ---- evaluation ---------------------------------------------------------------

// inForce reports whether day d is within the effective dates.
func (p *Program) inForce(d Date) bool {
	if p.From != "" {
		if from, err := ParseDate(p.From); err == nil && d.Before(from) {
			return false
		}
	}
	if p.To != "" {
		if to, err := ParseDate(p.To); err == nil && d.After(to) {
			return false
		}
	}
	return true
}

func (ex *Exception) holds(d Date, cals Calendars) bool {
	if ex.CalendarID > 0 {
		c := cals[ex.CalendarID]
		if c == nil {
			return false
		}
		ok, _ := c.Matches(d)
		return ok
	}
	from, err := ParseDate(ex.Date)
	if err != nil {
		return false
	}
	to := from
	if ex.To != "" {
		if to, err = ParseDate(ex.To); err != nil {
			return false
		}
	}
	return !d.Before(from) && !d.After(to)
}

// DayEvents are the events day d runs and where they come from ("weekly",
// or "exception:<name>"). An exception wins over the week; of several,
// the lowest priority number, then the first listed.
func (p *Program) DayEvents(d Date, cals Calendars) ([]Event, string) {
	best := -1
	for i := range p.Exceptions {
		ex := &p.Exceptions[i]
		if !ex.holds(d, cals) {
			continue
		}
		if best < 0 || ex.Priority < p.Exceptions[best].Priority {
			best = i
		}
	}
	if best >= 0 {
		ex := &p.Exceptions[best]
		name := ex.Name
		if name == "" {
			name = fmt.Sprintf("#%d", best+1)
		}
		return ex.Events, SourceException + ":" + name
	}
	return p.Weekly[d.Weekday()], SourceWeekly
}

// dayTransitions are day d's transitions in time order (none outside the
// effective dates), the default at 00:00 first when there is one and the
// day has no event at 00:00.
func (p *Program) dayTransitions(d Date, loc *time.Location, cals Calendars) []Transition {
	if !p.inForce(d) {
		return nil
	}
	evs, src := p.DayEvents(d, cals)
	out := make([]Transition, 0, len(evs)+1)
	day := d.String()
	if p.Default != nil && (len(evs) == 0 || mustClock(evs[0].Time) != 0) {
		out = append(out, Transition{At: WallTime(loc, d, 0), Value: p.Default, Source: SourceDefault, Day: day})
	}
	for _, e := range evs {
		at := WallTime(loc, d, mustClock(e.Time))
		// Two times inside a skipped hour land on the same instant: kept
		// in their order, the later one wins.
		if n := len(out); n > 0 && at.Before(out[n-1].At) {
			at = out[n-1].At
		}
		out = append(out, Transition{At: at, Value: e.Value, Source: src, Day: day})
	}
	return out
}

// ValueAt is the program's state at t.
func (p *Program) ValueAt(t time.Time, loc *time.Location, cals Calendars) State {
	d := DateOf(t.In(loc))
	if !p.inForce(d) {
		return State{}
	}
	for back := 0; back < lookback; back++ {
		day := d.AddDays(-back)
		if !p.inForce(day) {
			break
		}
		trs := p.dayTransitions(day, loc, cals)
		for i := len(trs) - 1; i >= 0; i-- {
			if !trs[i].At.After(t) {
				at := trs[i].At
				return State{InForce: true, Value: trs[i].Value, Since: &at, Source: trs[i].Source}
			}
		}
	}
	return State{InForce: true}
}

// Transitions are the transitions in (from, to], in time order. A default
// at 00:00 that changes nothing (the value before is the same) is left
// out: it would only write again what is there.
func (p *Program) Transitions(from, to time.Time, loc *time.Location, cals Calendars) []Transition {
	if !to.After(from) {
		return nil
	}
	prev := p.ValueAt(from, loc, cals).Value
	var out []Transition
	last := DateOf(to.In(loc))
	for d := DateOf(from.In(loc)); !d.After(last); d = d.AddDays(1) {
		for _, tr := range p.dayTransitions(d, loc, cals) {
			if !tr.At.After(from) || tr.At.After(to) {
				continue
			}
			if tr.Source == SourceDefault && SameValue(tr.Value, prev) {
				continue
			}
			out = append(out, tr)
			prev = tr.Value
		}
	}
	return out
}

// Next is the first transition after t (nil when there is none within the
// next 400 days or the effective dates end first).
func (p *Program) Next(t time.Time, loc *time.Location, cals Calendars) *Transition {
	prev := p.ValueAt(t, loc, cals).Value
	d := DateOf(t.In(loc))
	for i := 0; i < lookback; i++ {
		day := d.AddDays(i)
		if p.To != "" {
			if end, err := ParseDate(p.To); err == nil && day.After(end) {
				return nil
			}
		}
		for _, tr := range p.dayTransitions(day, loc, cals) {
			if !tr.At.After(t) {
				continue
			}
			if tr.Source == SourceDefault && SameValue(tr.Value, prev) {
				continue
			}
			x := tr
			return &x
		}
	}
	return nil
}

// SameValue compares two scalar values (float64, bool, string; a number and
// a bool compare as 1/0).
func SameValue(a, b interface{}) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	fa, oka := asFloat(a)
	fb, okb := asFloat(b)
	if oka && okb {
		return fa == fb
	}
	return a == b
}

func asFloat(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// Truthy is a program value read as on/off (a scene driven by a schedule).
func Truthy(v interface{}) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	}
	return false
}
