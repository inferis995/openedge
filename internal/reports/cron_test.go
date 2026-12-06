package reports

import (
	"testing"
	"time"
)

func TestCronNext(t *testing.T) {
	loc := rome(t)
	cases := []struct {
		expr  string
		after time.Time
		want  string
	}{
		{"0 6 * * *", time.Date(2026, 12, 6, 5, 0, 0, 0, loc), "2026-12-06 06:00 CET"},
		{"0 6 * * *", time.Date(2026, 12, 6, 6, 0, 0, 0, loc), "2026-12-07 06:00 CET"},
		{"@daily", time.Date(2026, 12, 31, 23, 59, 0, 0, loc), "2027-01-01 00:00 CET"},
		{"*/15 * * * *", time.Date(2026, 12, 6, 10, 7, 30, 0, loc), "2026-12-06 10:15 CET"},
		{"0 7 1 * *", time.Date(2026, 12, 6, 0, 0, 0, 0, loc), "2027-01-01 07:00 CET"},
		{"0 8 * * 1-5", time.Date(2026, 12, 5, 9, 0, 0, 0, loc), "2026-12-07 08:00 CET"},
		{"0 8 * * 7", time.Date(2026, 12, 5, 9, 0, 0, 0, loc), "2026-12-06 08:00 CET"},
		// Both day fields restricted: either matches (the 1st or a Monday).
		{"0 0 1 * 1", time.Date(2026, 12, 1, 1, 0, 0, 0, loc), "2026-12-07 00:00 CET"},
		// 06:00 local the morning after the spring change is 04:00 UTC.
		{"0 6 * * *", time.Date(2026, 3, 29, 1, 0, 0, 0, loc), "2026-03-29 06:00 CEST"},
		// 02:30 does not exist on 29 March 2026: skipped that day.
		{"30 2 * * *", time.Date(2026, 3, 28, 3, 0, 0, 0, loc), "2026-03-30 02:30 CEST"},
		{"0 0 29 2 *", time.Date(2026, 3, 1, 0, 0, 0, 0, loc), "2028-02-29 00:00 CET"},
	}
	for _, c := range cases {
		cr, err := ParseCron(c.expr)
		if err != nil {
			t.Fatalf("%s: %v", c.expr, err)
		}
		got := cr.Next(c.after, loc).Format("2006-01-02 15:04 MST")
		if got != c.want {
			t.Errorf("%s after %s: %s, want %s", c.expr, c.after, got, c.want)
		}
	}
}

func TestCronAutumnHourRunsOnce(t *testing.T) {
	loc := rome(t)
	cr, err := ParseCron("30 2 * * *")
	if err != nil {
		t.Fatal(err)
	}
	first := cr.Next(time.Date(2026, 10, 25, 0, 0, 0, 0, loc), loc)
	if first.Format("15:04 MST") != "02:30 CEST" {
		t.Fatalf("first run %s", first)
	}
	second := cr.Next(first, loc)
	if second.Format("2006-01-02 15:04 MST") != "2026-10-26 02:30 CET" {
		t.Errorf("after the first 02:30 the next run is %s, want the next day", second)
	}
	// Every-minute schedules keep going through the repeated hour.
	every, _ := ParseCron("* * * * *")
	t0 := time.Date(2026, 10, 25, 2, 59, 0, 0, loc) // the first 02:59 (CEST)
	n := every.Next(t0, loc)
	if !n.After(t0) || n.Sub(t0) > time.Hour+time.Minute {
		t.Errorf("every minute after %s: %s", t0, n)
	}
}

func TestCronParseErrors(t *testing.T) {
	for _, e := range []string{"", "* * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "* * * * 8", "*/0 * * * *", "a * * * *", "5-1 * * * *"} {
		if _, err := ParseCron(e); err == nil {
			t.Errorf("%q accepted", e)
		}
	}
}
