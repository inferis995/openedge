package automation

import (
	"strings"
	"testing"
	"time"
)

func rome(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func utc(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func ev(at string, v interface{}) Event { return Event{Time: at, Value: v} }

// office: Monday to Friday 07:00 comfort 21, 19:00 economy 16; nothing at
// the weekend.
func office(t *testing.T) *Program {
	t.Helper()
	p := &Program{ValueType: TypeNumber}
	for d := 0; d < 5; d++ {
		p.Weekly[d] = []Event{ev("19:00", 16.0), ev("07:00", 21.0)} // out of order on purpose
	}
	if err := p.Validate(nil); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWallTimeAcrossDST(t *testing.T) {
	loc := rome(t)
	cases := []struct {
		name string
		d    Date
		sec  int
		want string
	}{
		{"winter", Date{2026, time.January, 12}, 7 * 3600, "2026-01-12T06:00:00Z"},
		{"summer", Date{2026, time.June, 1}, 7 * 3600, "2026-06-01T05:00:00Z"},
		{"midnight", Date{2026, time.March, 29}, 0, "2026-03-28T23:00:00Z"},
		// 29 March 2026: 02:00 CET becomes 03:00 CEST. 02:30 does not
		// exist: it happens at the change, 03:00 CEST.
		{"spring gap", Date{2026, time.March, 29}, 2*3600 + 30*60, "2026-03-29T01:00:00Z"},
		{"spring 02:00", Date{2026, time.March, 29}, 2 * 3600, "2026-03-29T01:00:00Z"},
		{"spring after", Date{2026, time.March, 29}, 7 * 3600, "2026-03-29T05:00:00Z"},
		// 25 October 2026: 03:00 CEST becomes 02:00 CET. 02:30 happens
		// twice: the first time.
		{"autumn twice", Date{2026, time.October, 25}, 2*3600 + 30*60, "2026-10-25T00:30:00Z"},
		{"autumn before", Date{2026, time.October, 25}, 1*3600 + 30*60, "2026-10-24T23:30:00Z"},
		{"autumn after", Date{2026, time.October, 25}, 7 * 3600, "2026-10-25T06:00:00Z"},
	}
	for _, c := range cases {
		if got := WallTime(loc, c.d, c.sec).UTC().Format(time.RFC3339); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestValueNowAndNextOnTheWeek(t *testing.T) {
	loc := rome(t)
	p := office(t)
	if p.Weekly[0][0].Time != "07:00" {
		t.Fatalf("events not sorted: %v", p.Weekly[0])
	}
	// Wednesday 14 January 2026, 10:00 local.
	s := p.ValueAt(utc("2026-01-14T09:00:00Z"), loc, nil)
	if !s.InForce || s.Value != 21.0 || s.Since.UTC().Format(time.RFC3339) != "2026-01-14T06:00:00Z" {
		t.Errorf("Wednesday 10:00: %+v", s)
	}
	// Saturday: Friday's 19:00 holds across the weekend.
	s = p.ValueAt(utc("2026-01-17T11:00:00Z"), loc, nil)
	if s.Value != 16.0 || s.Since.UTC().Format(time.RFC3339) != "2026-01-16T18:00:00Z" {
		t.Errorf("Saturday: %+v", s)
	}
	// From Friday evening the next event is Monday 07:00.
	n := p.Next(utc("2026-01-16T19:00:00Z"), loc, nil)
	if n == nil || n.At.UTC().Format(time.RFC3339) != "2026-01-19T06:00:00Z" || n.Value != 21.0 || n.Source != SourceWeekly {
		t.Errorf("next after Friday: %+v", n)
	}
	// Exactly at an event, the event's value is in force and the next is the following one.
	at := utc("2026-01-14T06:00:00Z")
	if s := p.ValueAt(at, loc, nil); s.Value != 21.0 {
		t.Errorf("at 07:00: %+v", s)
	}
	if s := p.ValueAt(at.Add(-time.Second), loc, nil); s.Value != 16.0 {
		t.Errorf("at 06:59:59: %+v", s)
	}
	if n := p.Next(at, loc, nil); n == nil || n.At.UTC().Format(time.RFC3339) != "2026-01-14T18:00:00Z" {
		t.Errorf("next at 07:00: %+v", n)
	}
	// No event at all yet: in force, no value.
	empty := &Program{ValueType: TypeNumber}
	if s := empty.ValueAt(at, loc, nil); !s.InForce || s.Value != nil {
		t.Errorf("empty program: %+v", s)
	}
	if n := empty.Next(at, loc, nil); n != nil {
		t.Errorf("empty program next: %+v", n)
	}
}

func TestDSTSpringForward(t *testing.T) {
	loc := rome(t)
	p := &Program{ValueType: TypeNumber}
	// Sunday 29 March 2026 (weekday 6): 02:30 inside the skipped hour, 07:00 after it.
	p.Weekly[6] = []Event{ev("02:30", 1.0), ev("07:00", 2.0)}
	if err := p.Validate(nil); err != nil {
		t.Fatal(err)
	}
	trs := p.Transitions(utc("2026-03-28T12:00:00Z"), utc("2026-03-29T12:00:00Z"), loc, nil)
	if len(trs) != 2 {
		t.Fatalf("transitions: %+v", trs)
	}
	if got := trs[0].At.UTC().Format(time.RFC3339); got != "2026-03-29T01:00:00Z" {
		t.Errorf("02:30 on the spring change at %s, want the change itself", got)
	}
	// 07:00 CEST is 05:00 UTC; the Sunday before it was 06:00 UTC: adding
	// 24 hours to it would be wrong by one hour.
	if got := trs[1].At.UTC().Format(time.RFC3339); got != "2026-03-29T05:00:00Z" {
		t.Errorf("07:00 after the change at %s", got)
	}
	prev := p.Transitions(utc("2026-03-21T12:00:00Z"), utc("2026-03-22T12:00:00Z"), loc, nil)
	if len(prev) != 2 || prev[1].At.UTC().Format(time.RFC3339) != "2026-03-22T06:00:00Z" {
		t.Errorf("the Sunday before: %+v", prev)
	}
	// Two events inside the gap land on the same instant; the later wins.
	q := &Program{ValueType: TypeNumber}
	q.Weekly[6] = []Event{ev("02:15", 1.0), ev("02:45", 2.0)}
	if err := q.Validate(nil); err != nil {
		t.Fatal(err)
	}
	if s := q.ValueAt(utc("2026-03-29T01:00:00Z"), loc, nil); s.Value != 2.0 {
		t.Errorf("two events in the gap: %+v", s)
	}
}

func TestDSTFallBack(t *testing.T) {
	loc := rome(t)
	p := &Program{ValueType: TypeNumber}
	// Sunday 25 October 2026.
	p.Weekly[6] = []Event{ev("02:30", 1.0), ev("07:00", 2.0)}
	if err := p.Validate(nil); err != nil {
		t.Fatal(err)
	}
	trs := p.Transitions(utc("2026-10-24T12:00:00Z"), utc("2026-10-25T12:00:00Z"), loc, nil)
	if len(trs) != 2 {
		t.Fatalf("02:30 must fire once on the autumn change: %+v", trs)
	}
	if got := trs[0].At.UTC().Format(time.RFC3339); got != "2026-10-25T00:30:00Z" {
		t.Errorf("02:30 at %s, want the first of the two", got)
	}
	if got := trs[1].At.UTC().Format(time.RFC3339); got != "2026-10-25T06:00:00Z" {
		t.Errorf("07:00 at %s", got)
	}
	// The day is 25 hours long: the value at 23:59 is still the day's.
	if s := p.ValueAt(utc("2026-10-25T22:59:00Z"), loc, nil); s.Value != 2.0 {
		t.Errorf("end of the long day: %+v", s)
	}
}

func TestMidnightEventsAndDefault(t *testing.T) {
	loc := rome(t)
	p := &Program{ValueType: TypeBool}
	p.Weekly[0] = []Event{ev("00:00", true)} // Monday 00:00 on
	p.Weekly[4] = []Event{ev("23:59", false)}
	if err := p.Validate(nil); err != nil {
		t.Fatal(err)
	}
	monday := utc("2026-01-11T23:00:00Z") // Monday 12 January 00:00 local
	if s := p.ValueAt(monday, loc, nil); s.Value != true {
		t.Errorf("at Monday 00:00: %+v", s)
	}
	if s := p.ValueAt(monday.Add(-time.Second), loc, nil); s.Value != false {
		t.Errorf("Sunday 23:59:59: %+v", s)
	}
	if n := p.Next(monday.Add(-time.Second), loc, nil); n == nil || !n.At.Equal(monday) {
		t.Errorf("next before Monday: %+v", n)
	}

	// With a default each day starts from it, unless it has an event at 00:00.
	d := &Program{ValueType: TypeNumber, Default: 16.0}
	for i := 0; i < 7; i++ {
		d.Weekly[i] = []Event{ev("08:00", 21.0), ev("18:00", 16.0)}
	}
	d.Weekly[5] = []Event{ev("08:00", 21.0)} // Saturday: no evening event
	if err := d.Validate(nil); err != nil {
		t.Fatal(err)
	}
	// Sunday 18 January 2026 03:00: back to the default at midnight.
	s := d.ValueAt(utc("2026-01-18T02:00:00Z"), loc, nil)
	if s.Value != 16.0 || s.Source != SourceDefault {
		t.Errorf("Sunday night: %+v", s)
	}
	// Across a week the default shows only where it changes something
	// (after Saturday's 21), not every midnight.
	trs := d.Transitions(utc("2026-01-12T00:00:00Z"), utc("2026-01-19T00:00:00Z"), loc, nil)
	defaults := 0
	for _, tr := range trs {
		if tr.Source == SourceDefault {
			defaults++
			if tr.Day != "2026-01-18" {
				t.Errorf("default on %s", tr.Day)
			}
		}
	}
	if defaults != 1 || len(trs) != 14 {
		t.Errorf("%d transitions, %d defaults: %+v", len(trs), defaults, trs)
	}
}

func TestExceptionsOverrideTheWeek(t *testing.T) {
	loc := rome(t)
	holidays := &Calendar{ID: 7, Name: "Festività", Entries: Presets()[0].Entries}
	if err := holidays.Validate(); err != nil {
		t.Fatal(err)
	}
	cals := Calendars{7: holidays}
	p := office(t)
	p.Exceptions = []Exception{
		// Christmas closure, Mon–Fri 08:00 → 18 only.
		{Name: "Chiusura natalizia", Date: "2026-12-21", To: "2027-01-06", Priority: 10, Events: []Event{ev("08:00", 18.0)}},
		// The holidays: no events at all, priority over the closure.
		{Name: "Festivi", CalendarID: 7, Priority: 5},
		// One-off: a Saturday open day.
		{Name: "Open day", Date: "2026-05-16", Events: []Event{ev("09:00", 20.0), ev("13:00", 16.0)}},
	}
	if err := p.Validate(func(id int) bool { return id == 7 }); err != nil {
		t.Fatal(err)
	}
	// Tuesday 22 December: the closure.
	evs, src := p.DayEvents(Date{2026, time.December, 22}, cals)
	if src != "exception:Chiusura natalizia" || len(evs) != 1 {
		t.Errorf("22 December: %s %v", src, evs)
	}
	// Friday 25 December: a holiday in the closure; the holiday's priority wins.
	evs, src = p.DayEvents(Date{2026, time.December, 25}, cals)
	if src != "exception:Festivi" || len(evs) != 0 {
		t.Errorf("Christmas: %s %v", src, evs)
	}
	// On Christmas noon the value is the 08:00 of the 24th (closure), held.
	if s := p.ValueAt(utc("2026-12-25T11:00:00Z"), loc, cals); s.Value != 18.0 {
		t.Errorf("Christmas noon: %+v", s)
	}
	// Easter Monday 2027 (29 March) from the preset; a weekday otherwise.
	if _, src = p.DayEvents(Date{2027, time.March, 29}, cals); src != "exception:Festivi" {
		t.Errorf("Easter Monday 2027: %s", src)
	}
	if _, src = p.DayEvents(Date{2027, time.March, 30}, cals); src != SourceWeekly {
		t.Errorf("the Tuesday after: %s", src)
	}
	// A Saturday with a one-off exception.
	n := p.Next(utc("2026-05-16T05:00:00Z"), loc, cals)
	if n == nil || n.Value != 20.0 || n.At.UTC().Format(time.RFC3339) != "2026-05-16T07:00:00Z" || n.Source != "exception:Open day" {
		t.Errorf("open day: %+v", n)
	}
	// Equal priorities: the first listed wins.
	p.Exceptions = []Exception{
		{Name: "A", Date: "2026-06-10", Priority: 8, Events: []Event{ev("10:00", 1.0)}},
		{Name: "B", Date: "2026-06-01", To: "2026-06-30", Priority: 8, Events: []Event{ev("10:00", 2.0)}},
	}
	if err := p.Validate(nil); err != nil {
		t.Fatal(err)
	}
	if _, src = p.DayEvents(Date{2026, time.June, 10}, nil); src != "exception:A" {
		t.Errorf("tie: %s", src)
	}
	// A calendar that is not loaded holds no day.
	p.Exceptions = []Exception{{Name: "X", CalendarID: 99, Priority: 1}}
	if _, src = p.DayEvents(Date{2026, time.December, 25}, cals); src != SourceWeekly {
		t.Errorf("unknown calendar: %s", src)
	}
}

func TestEffectiveDates(t *testing.T) {
	loc := rome(t)
	p := office(t)
	p.From, p.To = "2026-02-02", "2026-02-06" // one week, Monday to Friday
	if err := p.Validate(nil); err != nil {
		t.Fatal(err)
	}
	if s := p.ValueAt(utc("2026-01-30T10:00:00Z"), loc, nil); s.InForce || s.Value != nil {
		t.Errorf("before: %+v", s)
	}
	// Monday 2 February 06:00: in force, but no event yet in its dates.
	if s := p.ValueAt(utc("2026-02-02T05:00:00Z"), loc, nil); !s.InForce || s.Value != nil {
		t.Errorf("first morning: %+v", s)
	}
	if n := p.Next(utc("2026-01-20T10:00:00Z"), loc, nil); n == nil || n.Day != "2026-02-02" || n.Value != 21.0 {
		t.Errorf("next before the start: %+v", n)
	}
	if n := p.Next(utc("2026-02-06T19:00:00Z"), loc, nil); n != nil {
		t.Errorf("next after the end: %+v", n)
	}
	if s := p.ValueAt(utc("2026-02-07T10:00:00Z"), loc, nil); s.InForce {
		t.Errorf("after: %+v", s)
	}
}

func TestTransitionsCatchUpOverDays(t *testing.T) {
	loc := rome(t)
	p := office(t)
	// From Friday 12:00 to Tuesday 12:00: Fri 19, Mon 07, Mon 19, Tue 07.
	trs := p.Transitions(utc("2026-01-16T11:00:00Z"), utc("2026-01-20T11:00:00Z"), loc, nil)
	if len(trs) != 4 || trs[3].Value != 21.0 || trs[3].Day != "2026-01-20" {
		t.Errorf("%+v", trs)
	}
	// The window is (from, to]: an event at from is not repeated.
	trs = p.Transitions(utc("2026-01-14T06:00:00Z"), utc("2026-01-14T18:00:00Z"), loc, nil)
	if len(trs) != 1 || trs[0].Value != 16.0 {
		t.Errorf("(from, to]: %+v", trs)
	}
}

func TestValidation(t *testing.T) {
	bad := []struct {
		p    Program
		want string
	}{
		{Program{ValueType: "shade"}, "value_type"},
		{Program{ValueType: TypeNumber, Weekly: [7][]Event{{ev("7:00", 1.0)}}}, "time of day"},
		{Program{ValueType: TypeNumber, Weekly: [7][]Event{{ev("24:00", 1.0)}}}, "time of day"},
		{Program{ValueType: TypeNumber, Weekly: [7][]Event{{ev("07:00", 1.0), ev("07:00", 2.0)}}}, "two events"},
		{Program{ValueType: TypeNumber, Weekly: [7][]Event{{ev("07:00", "warm")}}}, "not a number"},
		{Program{ValueType: TypeBool, Weekly: [7][]Event{{ev("07:00", 2.0)}}}, "true or false"},
		{Program{ValueType: TypeEnum, Options: []EnumOption{{1, "a"}}}, "2 to 64"},
		{Program{ValueType: TypeEnum, Options: []EnumOption{{1, "comfort"}, {2, "eco"}}, Weekly: [7][]Event{{ev("07:00", 3.0)}}}, "enum"},
		{Program{ValueType: TypeText, Weekly: [7][]Event{{ev("07:00", 3.0)}}}, "not a text"},
		{Program{ValueType: TypeNumber, Exceptions: []Exception{{Name: "x"}}}, "calendar"},
		{Program{ValueType: TypeNumber, Exceptions: []Exception{{Date: "2026-02-01", To: "2026-01-01"}}}, "ends before"},
		{Program{ValueType: TypeNumber, Exceptions: []Exception{{CalendarID: 3}}}, "not a calendar of this organization"},
		{Program{ValueType: TypeNumber, Exceptions: []Exception{{Date: "2026-02-01", Priority: 17}}}, "priority"},
		{Program{ValueType: TypeNumber, From: "2026-03-01", To: "2026-02-01"}, "end before"},
		{Program{ValueType: TypeNumber, Default: true}, "default value"},
	}
	for i := range bad {
		err := bad[i].p.Validate(func(int) bool { return false })
		if err == nil || !IsValidation(err) || !strings.Contains(err.Error(), bad[i].want) {
			t.Errorf("case %d: %v, want %q", i, err, bad[i].want)
		}
	}
	ok := Program{ValueType: TypeBool, Weekly: [7][]Event{{ev("07:00", 1.0), ev("08:00:30", 0.0)}}}
	if err := ok.Validate(nil); err != nil {
		t.Fatal(err)
	}
	if ok.Weekly[0][0].Value != true || ok.Weekly[0][1].Time != "08:00:30" || ok.Exceptions == nil {
		t.Errorf("canonical form: %+v", ok)
	}
}

func TestCalendarEntries(t *testing.T) {
	c := &Calendar{Name: "x", Entries: []CalendarEntry{
		{Kind: "yearly", Date: "12-24", To: "01-06", Name: "Natale"},
		{Kind: "range", Date: "2026-08-10", To: "2026-08-21", Name: "Ferie"},
		{Kind: "date", Date: "2026-06-29", Name: "Patrono"},
		{Kind: "easter", Offset: -2, Name: "Venerdì santo"},
		{Kind: "yearly", Date: "02-29"},
	}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, d := range []Date{{2026, 12, 31}, {2027, 1, 6}, {2026, 12, 24}, {2026, 8, 10}, {2026, 8, 21}, {2026, 6, 29}, {2026, 4, 3}, {2028, 2, 29}} {
		if ok, _ := c.Matches(d); !ok {
			t.Errorf("%s not held", d)
		}
	}
	for _, d := range []Date{{2027, 1, 7}, {2026, 12, 23}, {2026, 8, 22}, {2027, 6, 29}, {2026, 4, 5}, {2026, 3, 1}} {
		if ok, _ := c.Matches(d); ok {
			t.Errorf("%s held", d)
		}
	}
	it := &Calendar{Name: "it", Entries: Presets()[0].Entries}
	days := it.Days(2026)
	if len(days) != 12 {
		t.Errorf("Italian holidays 2026: %d %v", len(days), days)
	}
	for _, want := range []string{"2026-04-05", "2026-04-06", "2026-06-02", "2026-12-26"} {
		found := false
		for _, d := range days {
			found = found || d.Date == want
		}
		if !found {
			t.Errorf("%s missing", want)
		}
	}
	for _, e := range []CalendarEntry{{Kind: "weekly"}, {Kind: "date", Date: "2026-13-01"}, {Kind: "range", Date: "2026-02-01", To: "2026-01-01"},
		{Kind: "yearly", Date: "13-01"}, {Kind: "easter", Offset: 200}} {
		bad := &Calendar{Name: "b", Entries: []CalendarEntry{e}}
		if err := bad.Validate(); err == nil {
			t.Errorf("%+v accepted", e)
		}
	}
}
