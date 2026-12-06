package reports

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Cron is a parsed five-field cron expression — minute, hour, day of month,
// month, day of week — evaluated in a time zone. It accepts *, lists, ranges
// and steps (*/15, 1-5, 8-18/2, 1,15), day-of-week 0–7 (0 and 7 are Sunday)
// and the macros @hourly, @daily, @weekly (Monday 00:00), @monthly and
// @yearly. As in classic cron, when both day fields are restricted a day
// matching either one matches.
//
// Times are wall-clock times in the schedule's zone: "0 6 * * *" is six in
// the morning all year round. A time that does not exist (inside the
// spring-forward gap) is skipped that day; a time that occurs twice (the
// autumn hour) runs once.
type Cron struct {
	expr                       string
	minute, hour, dom, mon, dw [61]bool
	domStar, dowStar           bool
}

var cronMacros = map[string]string{
	"@hourly":   "0 * * * *",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@weekly":   "0 0 * * 1",
	"@monthly":  "0 0 1 * *",
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
}

// ParseCron parses a cron expression.
func ParseCron(expr string) (*Cron, error) {
	e := strings.TrimSpace(expr)
	if m, ok := cronMacros[strings.ToLower(e)]; ok {
		e = m
	}
	f := strings.Fields(e)
	if len(f) != 5 {
		return nil, fmt.Errorf("cron %q: want 5 fields (minute hour day-of-month month day-of-week)", expr)
	}
	c := &Cron{expr: strings.TrimSpace(expr)}
	specs := []struct {
		field    string
		set      *[61]bool
		min, max int
		name     string
	}{
		{f[0], &c.minute, 0, 59, "minute"},
		{f[1], &c.hour, 0, 23, "hour"},
		{f[2], &c.dom, 1, 31, "day of month"},
		{f[3], &c.mon, 1, 12, "month"},
		{f[4], &c.dw, 0, 7, "day of week"},
	}
	for _, s := range specs {
		if err := parseCronField(s.field, s.set, s.min, s.max); err != nil {
			return nil, fmt.Errorf("cron %q: %s: %w", expr, s.name, err)
		}
	}
	if c.dw[7] {
		c.dw[0] = true
	}
	c.domStar = f[2] == "*" || f[2] == "?"
	c.dowStar = f[4] == "*" || f[4] == "?"
	return c, nil
}

func parseCronField(field string, set *[61]bool, min, max int) error {
	for _, part := range strings.Split(field, ",") {
		step := 1
		if i := strings.Index(part, "/"); i >= 0 {
			s, err := strconv.Atoi(part[i+1:])
			if err != nil || s <= 0 {
				return fmt.Errorf("bad step in %q", part)
			}
			step = s
			part = part[:i]
		}
		lo, hi := min, max
		switch {
		case part == "*" || part == "?":
		case strings.Contains(part, "-"):
			ab := strings.SplitN(part, "-", 2)
			a, err1 := strconv.Atoi(ab[0])
			b, err2 := strconv.Atoi(ab[1])
			if err1 != nil || err2 != nil {
				return fmt.Errorf("bad range %q", part)
			}
			lo, hi = a, b
		default:
			a, err := strconv.Atoi(part)
			if err != nil {
				return fmt.Errorf("bad value %q", part)
			}
			lo, hi = a, a
			if step > 1 {
				hi = max
			}
		}
		if lo < min || hi > max || lo > hi {
			return fmt.Errorf("%d-%d is outside %d-%d", lo, hi, min, max)
		}
		for v := lo; v <= hi; v += step {
			set[v] = true
		}
	}
	return nil
}

// String is the expression as written.
func (c *Cron) String() string { return c.expr }

func (c *Cron) dayMatches(t time.Time) bool {
	dom := c.dom[t.Day()]
	dow := c.dw[int(t.Weekday())]
	switch {
	case c.domStar && c.dowStar:
		return true
	case c.domStar:
		return dow
	case c.dowStar:
		return dom
	}
	return dom || dow
}

// Next is the first time strictly after `after` that matches, in loc. The
// zero time when none comes within five years (a 30 February).
//
// The search moves forward in absolute time and never backwards: each jump
// (to the next month, day, hour or minute in local time) is taken only when
// it lands after the current candidate, so the hour that repeats in autumn
// cannot send it round in a loop.
func (c *Cron) Next(after time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	t := after.In(loc).Truncate(time.Minute).Add(time.Minute)
	limit := after.Add(5 * 366 * 24 * time.Hour)
	forward := func(cand time.Time) time.Time {
		// A wall-clock time in the repeated autumn hour exists twice and
		// time.Date may give either: take the first one still ahead.
		if p := cand.Add(-time.Hour).In(loc); p.After(t) && p.Hour() == cand.Hour() && p.Minute() == cand.Minute() {
			cand = p
		}
		if cand.After(t) {
			return cand
		}
		return t.Add(time.Minute)
	}
	for t.Before(limit) {
		y, mo, d := t.Date()
		h, mi := t.Hour(), t.Minute()
		switch {
		case !c.mon[int(mo)]:
			t = forward(time.Date(y, mo+1, 1, 0, 0, 0, 0, loc))
		case !c.dayMatches(t):
			t = forward(time.Date(y, mo, d+1, 0, 0, 0, 0, loc))
		case !c.hour[h]:
			t = forward(time.Date(y, mo, d, h+1, 0, 0, 0, loc))
		case !c.minute[mi]:
			t = forward(time.Date(y, mo, d, h, mi+1, 0, 0, loc))
		default:
			// The second pass through the autumn hour shows the same wall
			// clock as an hour earlier: that time already ran.
			if p := t.Add(-time.Hour); p.Hour() == h && p.Minute() == mi && p.Day() == d {
				t = t.Add(time.Minute)
				continue
			}
			return t
		}
		t = t.In(loc)
	}
	return time.Time{}
}
