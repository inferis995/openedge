package reports

import (
	"testing"
	"time"
)

func arera(t *testing.T) *Calendar {
	t.Helper()
	c := Presets["it-arera-f123"].Calendar
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	return &c
}

func bandHours(iv []Interval) map[string]float64 {
	out := map[string]float64{}
	for _, i := range iv {
		out[i.Band] += i.To.Sub(i.From).Hours()
	}
	return out
}

func dayHours(t *testing.T, c *Calendar, loc *time.Location, y int, m time.Month, d int) map[string]float64 {
	t.Helper()
	from := time.Date(y, m, d, 0, 0, 0, 0, loc)
	to := time.Date(y, m, d+1, 0, 0, 0, 0, loc)
	iv := c.Split(from, to, loc)
	// Covered exactly once, in order.
	prev := from
	for _, i := range iv {
		if !i.From.Equal(prev) || !i.From.Before(i.To) {
			t.Fatalf("%d-%d-%d: interval %v after %v", y, m, d, i, prev)
		}
		prev = i.To
	}
	if !prev.Equal(to) {
		t.Fatalf("%d-%d-%d: covered up to %v, not %v", y, m, d, prev, to)
	}
	return bandHours(iv)
}

func TestAreraBands(t *testing.T) {
	loc := rome(t)
	c := arera(t)
	cases := []struct {
		name       string
		y          int
		m          time.Month
		d          int
		f1, f2, f3 float64
	}{
		{"working Monday", 2026, 11, 30, 11, 5, 8},
		{"Saturday", 2026, 12, 5, 0, 16, 8},
		{"Sunday", 2026, 12, 6, 0, 0, 24},
		{"Immacolata on a Tuesday", 2026, 12, 8, 0, 0, 24},
		{"Easter Monday 2026", 2026, 4, 6, 0, 0, 24},
		{"Tuesday after Easter", 2026, 4, 7, 11, 5, 8},
		{"spring change (Sunday, 23 h)", 2026, 3, 29, 0, 0, 23},
		{"autumn change (Sunday, 25 h)", 2026, 10, 25, 0, 0, 25},
		{"Santo Stefano on a Saturday", 2026, 12, 26, 0, 0, 24},
	}
	for _, cs := range cases {
		h := dayHours(t, c, loc, cs.y, cs.m, cs.d)
		if h["F1"] != cs.f1 || h["F2"] != cs.f2 || h["F3"] != cs.f3 {
			t.Errorf("%s: F1 %v F2 %v F3 %v, want %v %v %v", cs.name, h["F1"], h["F2"], h["F3"], cs.f1, cs.f2, cs.f3)
		}
	}
}

func TestAreraMonthTotals(t *testing.T) {
	loc := rome(t)
	c := arera(t)
	// December 2026: 21 working days (8 and 25 are holidays on weekdays),
	// 4 Saturdays of which the 26th is a holiday, so 3 count as Saturdays.
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	to := time.Date(2027, 1, 1, 0, 0, 0, 0, loc)
	h := bandHours(c.Split(from, to, loc))
	if h["F1"] != 21*11 || h["F2"] != 21*5+3*16 || h["F1"]+h["F2"]+h["F3"] != 31*24 {
		t.Errorf("December 2026: %v", h)
	}
	// March 2026 is 743 hours long; the missing hour is in F3 (Sunday).
	from = time.Date(2026, 3, 1, 0, 0, 0, 0, loc)
	to = time.Date(2026, 4, 1, 0, 0, 0, 0, loc)
	h = bandHours(c.Split(from, to, loc))
	if total := h["F1"] + h["F2"] + h["F3"]; total != 743 {
		t.Errorf("March 2026: %v hours", total)
	}
}

func TestBandAcrossTheMissingHour(t *testing.T) {
	loc := rome(t)
	c := &Calendar{
		Bands:       []Band{{Key: "night"}, {Key: "day"}},
		Rules:       []BandRule{{From: "01:00", To: "04:00", Band: "night"}, {From: "02:30", To: "03:30", Band: "day"}},
		DefaultBand: "day",
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	h := dayHours(t, c, loc, 2026, 3, 29)
	if h["night"] != 2 || h["day"] != 21 {
		t.Errorf("spring day: %v", h)
	}
	h = dayHours(t, c, loc, 2026, 10, 25)
	if h["night"] != 4 || h["day"] != 21 {
		t.Errorf("autumn day: %v", h)
	}
}

func TestPartialRangeAndHolidaysAs(t *testing.T) {
	loc := rome(t)
	c := &Calendar{
		Bands:       []Band{{Key: "work"}, {Key: "off"}},
		Rules:       []BandRule{{Days: []int{1, 2, 3, 4, 5, 6}, From: "06:00", To: "22:00", Band: "work"}},
		DefaultBand: "off",
		HolidayAs:   7,
		Holidays:    Holidays{Dates: []string{"2026-12-07"}},
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	// From Monday 7 Dec (a holiday: Sunday rules) 12:00 to Tuesday 08:00.
	from := time.Date(2026, 12, 7, 12, 0, 0, 0, loc)
	to := time.Date(2026, 12, 8, 8, 0, 0, 0, loc)
	h := bandHours(c.Split(from, to, loc))
	if h["off"] != 18 || h["work"] != 2 {
		t.Errorf("partial range: %v", h)
	}
}

func TestCalendarValidate(t *testing.T) {
	bad := []Calendar{
		{},
		{Bands: []Band{{Key: "a"}}, DefaultBand: "b"},
		{Bands: []Band{{Key: "a"}, {Key: "a"}}, DefaultBand: "a"},
		{Bands: []Band{{Key: "a"}}, DefaultBand: "a", Rules: []BandRule{{From: "10:00", To: "09:00", Band: "a"}}},
		{Bands: []Band{{Key: "a"}}, DefaultBand: "a", Rules: []BandRule{{From: "10:00", To: "25:00", Band: "a"}}},
		{Bands: []Band{{Key: "a"}}, DefaultBand: "a", Rules: []BandRule{{From: "10:00", To: "11:00", Band: "x"}}},
		{Bands: []Band{{Key: "a"}}, DefaultBand: "a", Rules: []BandRule{{Days: []int{8}, From: "10:00", To: "11:00", Band: "a"}}},
		{Bands: []Band{{Key: "a"}}, DefaultBand: "a", Holidays: Holidays{Fixed: []string{"13-01"}}},
	}
	for i, c := range bad {
		if err := c.Validate(); err == nil {
			t.Errorf("calendar %d accepted", i)
		}
	}
}

func TestEaster(t *testing.T) {
	for y, want := range map[int]string{2024: "03-31", 2025: "04-20", 2026: "04-05", 2027: "03-28", 2038: "04-25"} {
		m, d := Easter(y)
		if got := time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Format("01-02"); got != want {
			t.Errorf("Easter %d: %s, want %s", y, got, want)
		}
	}
}
