package reports

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Calendar divides time into bands: the Italian electricity tariff bands
// F1/F2/F3, peak and off-peak hours, production and cleaning windows. It is
// a list of rules over weekday and wall-clock time, a band for everything no
// rule covers, and holidays.
//
// The rules are in local wall-clock time and are applied day by day in the
// report's zone, so a band "08:00–19:00" is eleven hours on every day of the
// year, including the two days whose length is not 24 hours.
type Calendar struct {
	Bands []Band     `json:"bands"`
	Rules []BandRule `json:"rules"`
	// DefaultBand is the band of every minute no rule covers.
	DefaultBand string `json:"default_band"`
	// HolidayBand, when set, is the band of the whole of a holiday. When it
	// is empty, a holiday follows the rules of the weekday HolidayAs
	// (1 = Monday … 7 = Sunday; 7 when unset).
	HolidayBand string   `json:"holiday_band,omitempty"`
	HolidayAs   int      `json:"holiday_as,omitempty"`
	Holidays    Holidays `json:"holidays"`
}

// Band is one of the calendar's bands.
type Band struct {
	Key   string `json:"key"`
	Name  string `json:"name,omitempty"`
	Color string `json:"color,omitempty"`
}

// BandRule puts the minutes [From, To) of the given weekdays (1 = Monday …
// 7 = Sunday; all when empty) and months (1–12; all when empty) in a band.
// The first rule that covers a minute wins. To may be "24:00".
type BandRule struct {
	Days   []int  `json:"days,omitempty"`
	Months []int  `json:"months,omitempty"`
	From   string `json:"from"`
	To     string `json:"to"`
	Band   string `json:"band"`
}

// Holidays are the days that are not working days: fixed dates every year
// (MM-DD), single dates (YYYY-MM-DD), and the two movable feasts most
// European calendars need.
type Holidays struct {
	Fixed        []string `json:"fixed,omitempty"`
	Dates        []string `json:"dates,omitempty"`
	Easter       bool     `json:"easter,omitempty"`
	EasterMonday bool     `json:"easter_monday,omitempty"`
}

// Interval is a stretch of time in one band.
type Interval struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
	Band string    `json:"band,omitempty"`
}

// Presets are calendars OpenEdge ships; a template names one with
// "calendar": "<key>", or an organization copies one and changes it.
var Presets = map[string]PresetCalendar{
	"it-arera-f123": {
		Name: "Fasce orarie ARERA F1/F2/F3 (Italia)",
		Calendar: Calendar{
			Bands: []Band{
				{Key: "F1", Name: "F1 – punta", Color: "#dc2626"},
				{Key: "F2", Name: "F2 – intermedia", Color: "#f59e0b"},
				{Key: "F3", Name: "F3 – fuori punta", Color: "#16a34a"},
			},
			Rules: []BandRule{
				{Days: []int{1, 2, 3, 4, 5}, From: "08:00", To: "19:00", Band: "F1"},
				{Days: []int{1, 2, 3, 4, 5}, From: "07:00", To: "08:00", Band: "F2"},
				{Days: []int{1, 2, 3, 4, 5}, From: "19:00", To: "23:00", Band: "F2"},
				{Days: []int{6}, From: "07:00", To: "23:00", Band: "F2"},
			},
			DefaultBand: "F3",
			HolidayBand: "F3",
			Holidays: Holidays{
				Fixed:        []string{"01-01", "01-06", "04-25", "05-01", "06-02", "08-15", "11-01", "12-08", "12-25", "12-26"},
				EasterMonday: true,
			},
		},
	},
	"peak-offpeak": {
		Name: "Peak / off-peak (Mon–Fri 08–20)",
		Calendar: Calendar{
			Bands:       []Band{{Key: "peak", Name: "Peak"}, {Key: "offpeak", Name: "Off-peak"}},
			Rules:       []BandRule{{Days: []int{1, 2, 3, 4, 5}, From: "08:00", To: "20:00", Band: "peak"}},
			DefaultBand: "offpeak",
		},
	},
}

// PresetCalendar is a shipped calendar with its name.
type PresetCalendar struct {
	Name     string   `json:"name"`
	Calendar Calendar `json:"calendar"`
}

// parseClock reads "HH:MM" as minutes after midnight; "24:00" is 1440.
func parseClock(s string) (int, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, fmt.Errorf("%q is not HH:MM", s)
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || m < 0 || m > 59 || h > 24 || (h == 24 && m != 0) {
		return 0, fmt.Errorf("%q is not a time of day", s)
	}
	return h*60 + m, nil
}

// Validate checks the calendar.
func (c *Calendar) Validate() error {
	if len(c.Bands) == 0 {
		return fmt.Errorf("a calendar needs at least one band")
	}
	if len(c.Bands) > 12 {
		return fmt.Errorf("a calendar has at most 12 bands")
	}
	if len(c.Rules) > 200 {
		return fmt.Errorf("a calendar has at most 200 rules")
	}
	keys := map[string]bool{}
	for _, b := range c.Bands {
		k := strings.TrimSpace(b.Key)
		if k == "" || len(k) > 32 {
			return fmt.Errorf("a band key must be 1 to 32 characters")
		}
		if keys[k] {
			return fmt.Errorf("band %q is defined twice", k)
		}
		keys[k] = true
	}
	if !keys[c.DefaultBand] {
		return fmt.Errorf("default_band %q is not one of the bands", c.DefaultBand)
	}
	if c.HolidayBand != "" && !keys[c.HolidayBand] {
		return fmt.Errorf("holiday_band %q is not one of the bands", c.HolidayBand)
	}
	if c.HolidayAs < 0 || c.HolidayAs > 7 {
		return fmt.Errorf("holiday_as must be a weekday from 1 (Monday) to 7 (Sunday)")
	}
	for i := range c.Rules {
		if err := c.Rules[i].validate(i+1, keys); err != nil {
			return err
		}
	}
	for _, f := range c.Holidays.Fixed {
		if _, err := time.Parse("01-02", f); err != nil {
			return fmt.Errorf("holiday %q is not MM-DD", f)
		}
	}
	for _, d := range c.Holidays.Dates {
		if _, err := time.Parse("2006-01-02", d); err != nil {
			return fmt.Errorf("holiday %q is not YYYY-MM-DD", d)
		}
	}
	return nil
}

func (r *BandRule) validate(n int, keys map[string]bool) error {
	if !keys[r.Band] {
		return fmt.Errorf("rule %d: band %q is not one of the bands", n, r.Band)
	}
	from, err := parseClock(r.From)
	if err != nil {
		return fmt.Errorf("rule %d: from: %w", n, err)
	}
	to, err := parseClock(r.To)
	if err != nil {
		return fmt.Errorf("rule %d: to: %w", n, err)
	}
	if from >= to {
		return fmt.Errorf("rule %d: from must be before to (a rule across midnight is two rules)", n)
	}
	for _, d := range r.Days {
		if d < 1 || d > 7 {
			return fmt.Errorf("rule %d: days are 1 (Monday) to 7 (Sunday)", n)
		}
	}
	for _, m := range r.Months {
		if m < 1 || m > 12 {
			return fmt.Errorf("rule %d: months are 1 to 12", n)
		}
	}
	return nil
}

// BandKeys lists the band keys in the calendar's order.
func (c *Calendar) BandKeys() []string {
	out := make([]string, len(c.Bands))
	for i, b := range c.Bands {
		out[i] = b.Key
	}
	return out
}

// BandName is the display name of a band, its key when it has none.
func (c *Calendar) BandName(key string) string {
	for _, b := range c.Bands {
		if b.Key == key && b.Name != "" {
			return b.Name
		}
	}
	return key
}

// IsHoliday reports whether the local date y-m-d is a holiday.
func (c *Calendar) IsHoliday(y int, m time.Month, d int) bool {
	md := fmt.Sprintf("%02d-%02d", int(m), d)
	for _, f := range c.Holidays.Fixed {
		if f == md {
			return true
		}
	}
	ymd := fmt.Sprintf("%04d-%s", y, md)
	for _, f := range c.Holidays.Dates {
		if f == ymd {
			return true
		}
	}
	if c.Holidays.Easter || c.Holidays.EasterMonday {
		em, ed := Easter(y)
		e := time.Date(y, em, ed, 0, 0, 0, 0, time.UTC)
		if c.Holidays.Easter && e.Month() == m && e.Day() == d {
			return true
		}
		mon := e.AddDate(0, 0, 1)
		if c.Holidays.EasterMonday && mon.Month() == m && mon.Day() == d {
			return true
		}
	}
	return false
}

// Easter is the date of Western (Gregorian) Easter Sunday in year y: the
// anonymous Gregorian algorithm (Meeus/Jones/Butcher).
func Easter(y int) (time.Month, int) {
	a := y % 19
	b := y / 100
	c := y % 100
	d := b / 4
	e := b % 4
	f := (b + 8) / 25
	g := (b - f + 1) / 3
	h := (19*a + b - d - g + 15) % 30
	i := c / 4
	k := c % 4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	month := (h + l - 7*m + 114) / 31
	day := (h+l-7*m+114)%31 + 1
	return time.Month(month), day
}

func containsInt(list []int, v int) bool {
	if len(list) == 0 {
		return true
	}
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Split cuts [from, to) into intervals, each in one band, in order, with
// adjacent intervals of the same band merged. A nil calendar gives the whole
// range as one interval with no band.
func (c *Calendar) Split(from, to time.Time, loc *time.Location) []Interval {
	if !from.Before(to) {
		return nil
	}
	if c == nil {
		return []Interval{{From: from, To: to}}
	}
	if loc == nil {
		loc = time.UTC
	}
	var out []Interval
	add := func(a, b time.Time, band string) {
		if a.Before(from) {
			a = from
		}
		if b.After(to) {
			b = to
		}
		if !a.Before(b) {
			return
		}
		if n := len(out); n > 0 && out[n-1].Band == band && out[n-1].To.Equal(a) {
			out[n-1].To = b
			return
		}
		out = append(out, Interval{From: a, To: b, Band: band})
	}
	lf := from.In(loc)
	y, m, d := lf.Date()
	for day := time.Date(y, m, d, 0, 0, 0, 0, loc); day.Before(to); {
		dy, dm, dd := day.Date()
		next := time.Date(dy, dm, dd+1, 0, 0, 0, 0, loc)
		c.splitDay(dy, dm, dd, day, next, loc, add)
		day = next
	}
	return out
}

// splitDay walks one local day. The cut points are the edges of every rule
// that applies to the day; between two cut points exactly one band holds,
// so each stretch is classified once, by its start.
func (c *Calendar) splitDay(y int, m time.Month, d int, start, end time.Time, loc *time.Location, add func(a, b time.Time, band string)) {
	wd := int(start.Weekday())
	if wd == 0 {
		wd = 7
	}
	if c.IsHoliday(y, m, d) {
		if c.HolidayBand != "" {
			add(start, end, c.HolidayBand)
			return
		}
		wd = c.HolidayAs
		if wd == 0 {
			wd = 7
		}
	}
	type span struct {
		from, to int
		band     string
	}
	var rules []span
	cuts := map[int]bool{0: true, 1440: true}
	for _, r := range c.Rules {
		if !containsInt(r.Days, wd) || !containsInt(r.Months, int(m)) {
			continue
		}
		f, err1 := parseClock(r.From)
		t, err2 := parseClock(r.To)
		if err1 != nil || err2 != nil || f >= t {
			continue
		}
		rules = append(rules, span{f, t, r.Band})
		cuts[f], cuts[t] = true, true
	}
	marks := make([]int, 0, len(cuts))
	for k := range cuts {
		marks = append(marks, k)
	}
	sort.Ints(marks)
	instant := func(min int) time.Time {
		if min >= 1440 {
			return end
		}
		return time.Date(y, m, d, min/60, min%60, 0, 0, loc)
	}
	prev := start
	for i := 0; i+1 < len(marks); i++ {
		a, b := marks[i], marks[i+1]
		band := c.DefaultBand
		for _, r := range rules {
			if r.from <= a && b <= r.to {
				band = r.band
				break
			}
		}
		// A wall-clock time inside the spring-forward gap does not exist and
		// time.Date moves it forward: keep the cut points in order so the
		// day is still covered exactly once.
		tb := instant(b)
		if tb.Before(prev) {
			tb = prev
		}
		add(prev, tb, band)
		prev = tb
	}
}

// Duration sums the length of the intervals in band ("" = all).
func Duration(iv []Interval, band string) time.Duration {
	var d time.Duration
	for _, i := range iv {
		if band == "" || i.Band == band {
			d += i.To.Sub(i.From)
		}
	}
	return d
}
