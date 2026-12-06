package reports

import (
	"testing"
	"time"
)

func rome(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		t.Skip("no tzdata for Europe/Rome")
	}
	return loc
}

func TestPeriodDayAcrossDST(t *testing.T) {
	loc := rome(t)
	cases := []struct {
		now   time.Time
		hours float64
		day   string
	}{
		// The day after the spring change: yesterday had 23 hours.
		{time.Date(2026, 3, 30, 6, 0, 0, 0, loc), 23, "2026-03-29"},
		// The day after the autumn change: yesterday had 25 hours.
		{time.Date(2026, 10, 26, 6, 0, 0, 0, loc), 25, "2026-10-25"},
		{time.Date(2026, 7, 1, 0, 0, 0, 0, loc), 24, "2026-06-30"},
	}
	for _, c := range cases {
		from, to, err := PeriodSpec{Kind: PeriodDay, Offset: -1}.Resolve(c.now, loc)
		if err != nil {
			t.Fatal(err)
		}
		if got := to.Sub(from).Hours(); got != c.hours {
			t.Errorf("%s: %v hours, want %v", c.day, got, c.hours)
		}
		if from.Format("2006-01-02") != c.day || from.Hour() != 0 || to.Hour() != 0 {
			t.Errorf("%s: got %s – %s", c.day, from, to)
		}
	}
}

func TestPeriodMonthEnds(t *testing.T) {
	loc := rome(t)
	cases := []struct {
		now        time.Time
		offset     int
		from, to   string
		wantHours  float64
		monthLabel string
	}{
		// From the 31st, "last month" is February, not 3 March.
		{time.Date(2026, 3, 31, 12, 0, 0, 0, loc), -1, "2026-02-01", "2026-03-01", 28 * 24, "febbraio 2026"},
		// January's previous month is December of the year before.
		{time.Date(2026, 1, 15, 0, 0, 0, 0, loc), -1, "2025-12-01", "2026-01-01", 31 * 24, "dicembre 2025"},
		// Leap February.
		{time.Date(2028, 3, 1, 0, 0, 0, 0, loc), -1, "2028-02-01", "2028-03-01", 29 * 24, "febbraio 2028"},
		// March has 743 hours in Rome, October 745.
		{time.Date(2026, 4, 2, 0, 0, 0, 0, loc), -1, "2026-03-01", "2026-04-01", 743, "marzo 2026"},
		{time.Date(2026, 11, 2, 0, 0, 0, 0, loc), -1, "2026-10-01", "2026-11-01", 745, "ottobre 2026"},
		{time.Date(2026, 12, 6, 10, 0, 0, 0, loc), 0, "2026-12-01", "2027-01-01", 31 * 24, "dicembre 2026"},
	}
	for _, c := range cases {
		from, to, err := PeriodSpec{Kind: PeriodMonth, Offset: c.offset}.Resolve(c.now, loc)
		if err != nil {
			t.Fatal(err)
		}
		if from.Format("2006-01-02") != c.from || to.Format("2006-01-02") != c.to {
			t.Errorf("%s offset %d: %s – %s, want %s – %s", c.now, c.offset, from, to, c.from, c.to)
		}
		if h := to.Sub(from).Hours(); h != c.wantHours {
			t.Errorf("%s: %v hours, want %v", c.from, h, c.wantHours)
		}
		if l := PeriodLabel(PeriodMonth, from, to, "it"); l != c.monthLabel {
			t.Errorf("label %q, want %q", l, c.monthLabel)
		}
	}
}

func TestPeriodWeekStartsMonday(t *testing.T) {
	loc := rome(t)
	// Sunday 6 December 2026: the current week began on Monday 30 November.
	now := time.Date(2026, 12, 6, 23, 0, 0, 0, loc)
	from, to, _ := PeriodSpec{Kind: PeriodWeek}.Resolve(now, loc)
	if from.Format("2006-01-02 Mon") != "2026-11-30 Mon" || to.Format("2006-01-02") != "2026-12-07" {
		t.Errorf("current week %s – %s", from, to)
	}
	from, to, _ = PeriodSpec{Kind: PeriodWeek, Offset: -1}.Resolve(now, loc)
	if from.Format("2006-01-02") != "2026-11-23" || to.Format("2006-01-02") != "2026-11-30" {
		t.Errorf("last week %s – %s", from, to)
	}
	// The week of the autumn change has 169 hours.
	from, to, _ = PeriodSpec{Kind: PeriodWeek}.Resolve(time.Date(2026, 10, 22, 0, 0, 0, 0, loc), loc)
	if h := to.Sub(from).Hours(); h != 169 {
		t.Errorf("week with the autumn change: %v hours", h)
	}
}

func TestPeriodCustom(t *testing.T) {
	loc := rome(t)
	from, to, err := PeriodSpec{Kind: PeriodCustom, From: "2026-03-23", To: "2026-03-30"}.Resolve(time.Now(), loc)
	if err != nil {
		t.Fatal(err)
	}
	if from.Hour() != 0 || from.Location() != loc || to.Sub(from).Hours() != 7*24-1 {
		t.Errorf("custom %s – %s", from, to)
	}
	if _, _, err := (PeriodSpec{Kind: PeriodCustom, From: "2026-03-08", To: "2026-03-01"}).Resolve(time.Now(), loc); err == nil {
		t.Error("a period ending before it starts was accepted")
	}
	if _, _, err := (PeriodSpec{Kind: PeriodCustom, From: "2020-01-01", To: "2026-01-01"}).Resolve(time.Now(), loc); err == nil {
		t.Error("a six-year period was accepted")
	}
	if err := (PeriodSpec{Kind: "year"}).Validate(); err == nil {
		t.Error("unknown kind accepted")
	}
	if err := (PeriodSpec{Kind: PeriodDay, Offset: 3}).Validate(); err == nil {
		t.Error("a future period accepted")
	}
}
