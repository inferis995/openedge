package automation

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Date is a day on a wall calendar, with no time and no zone: the unit a
// program is written in. Arithmetic on it goes through time.Date in UTC, so
// a day is always a day (never 23 or 25 hours).
type Date struct {
	Y int
	M time.Month
	D int
}

// ParseDate reads YYYY-MM-DD.
func ParseDate(s string) (Date, error) {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(s))
	if err != nil {
		return Date{}, fmt.Errorf("%q is not a date (YYYY-MM-DD)", s)
	}
	return Date{t.Year(), t.Month(), t.Day()}, nil
}

// DateOf is the local date of t.
func DateOf(t time.Time) Date { return Date{t.Year(), t.Month(), t.Day()} }

// AddDays is the date n days later (earlier when n < 0).
func (d Date) AddDays(n int) Date {
	return DateOf(time.Date(d.Y, d.M, d.D+n, 12, 0, 0, 0, time.UTC))
}

// Weekday is the day of the week, Monday 0 … Sunday 6 (the order of a
// program's week, as in BACnet).
func (d Date) Weekday() int {
	return (int(time.Date(d.Y, d.M, d.D, 12, 0, 0, 0, time.UTC).Weekday()) + 6) % 7
}

func (d Date) key() int { return d.Y*10000 + int(d.M)*100 + d.D }

// Before reports whether d is before o.
func (d Date) Before(o Date) bool { return d.key() < o.key() }

// After reports whether d is after o.
func (d Date) After(o Date) bool { return d.key() > o.key() }

func (d Date) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.Y, int(d.M), d.D) }

// parseClock reads HH:MM or HH:MM:SS into seconds after midnight.
func parseClock(s string) (int, error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, fmt.Errorf("%q is not a time of day (HH:MM)", s)
	}
	limits := []int{23, 59, 59}
	sec := 0
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > limits[i] || len(p) != 2 {
			return 0, fmt.Errorf("%q is not a time of day (HH:MM)", s)
		}
		sec += n * []int{3600, 60, 1}[i]
	}
	return sec, nil
}

// clockString is HH:MM, or HH:MM:SS when there are seconds.
func clockString(sec int) string {
	if sec%60 != 0 {
		return fmt.Sprintf("%02d:%02d:%02d", sec/3600, sec/60%60, sec%60)
	}
	return fmt.Sprintf("%02d:%02d", sec/3600, sec/60%60)
}

// parseMonthDay reads MM-DD into month*100+day.
func parseMonthDay(s string) (int, error) {
	t, err := time.Parse("01-02", strings.TrimSpace(s))
	if err != nil {
		// 02-29 does not parse without a year: accept it explicitly.
		if strings.TrimSpace(s) == "02-29" {
			return 229, nil
		}
		return 0, fmt.Errorf("%q is not a day of the year (MM-DD)", s)
	}
	return int(t.Month())*100 + t.Day(), nil
}

// WallTime is the instant a local date and time of day happen in loc,
// built with time.Date for that very day, never by adding hours to
// another instant, so it is right across a change of daylight saving
// time:
//
//   - a time the clocks skip (02:30 on the spring change in Europe) happens
//     at the change itself, the first instant whose wall clock is past it;
//   - a time the clocks show twice (02:30 on the autumn change) happens the
//     first time.
func WallTime(loc *time.Location, d Date, sec int) time.Time {
	h, m, s := sec/3600, sec/60%60, sec%60
	t := time.Date(d.Y, d.M, d.D, h, m, s, 0, loc)
	switch wall := wallKey(t); {
	case wall == wallKeyOf(d, sec):
		// It exists: take the first of two, if the wall clock shows it twice.
		start, _ := t.ZoneBounds()
		if start.IsZero() {
			return t
		}
		_, cur := t.Zone()
		_, prev := start.Add(-time.Nanosecond).Zone()
		if prev > cur {
			if alt := t.Add(time.Duration(cur-prev) * time.Second); alt.Before(start) && wallKey(alt) == wall {
				return alt
			}
		}
		return t
	case wall > wallKeyOf(d, sec):
		// Normalized forward past a gap: the gap ends where t's offset starts.
		start, _ := t.ZoneBounds()
		if !start.IsZero() {
			return start
		}
		return t
	default:
		// Normalized backward before a gap: the gap starts where t's offset ends.
		_, end := t.ZoneBounds()
		if !end.IsZero() {
			return end
		}
		return t
	}
}

func wallKeyOf(d Date, sec int) int64 { return int64(d.key())*100000 + int64(sec) }

func wallKey(t time.Time) int64 {
	return wallKeyOf(DateOf(t), t.Hour()*3600+t.Minute()*60+t.Second())
}
