package history

import (
	"fmt"
	"strings"
	"time"
)

// ParseTime reads an instant as people and programs write it:
//
//	2026-12-24T18:00:00Z, 2026-12-24T18:00:00.250+01:00   an exact instant
//	2026-12-24, 2026-12-24T18:00, 2026-12-24 18:00:00     in the zone loc
//	now, now-8h, -8h, now-1mo                             from now, back
//	today, yesterday, today-7d                            from a midnight
func ParseTime(s string, now time.Time, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	for _, f := range []string{"2006-01-02", "2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(f, s, loc); err == nil {
			return t, nil
		}
	}
	now = now.In(loc)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	from, back := now, ""
	switch low := strings.ToLower(s); {
	case strings.HasPrefix(low, "now"):
		back = s[len("now"):]
	case strings.HasPrefix(low, "today"):
		from, back = midnight, s[len("today"):]
	case strings.HasPrefix(low, "yesterday"):
		from, back = midnight.AddDate(0, 0, -1), s[len("yesterday"):]
	case strings.HasPrefix(low, "-"):
		back = s
	default:
		return time.Time{}, badTime(s)
	}
	back = strings.TrimSpace(back)
	if back == "" {
		return from, nil
	}
	forward := back[0] == '+'
	if !forward && back[0] != '-' {
		return time.Time{}, badTime(s)
	}
	iv, err := ParseInterval(strings.TrimSpace(back[1:]))
	if err != nil {
		return time.Time{}, badTime(s)
	}
	return iv.Shift(from, forward), nil
}

func badTime(s string) error {
	return fmt.Errorf("%q is not a time: use 2026-12-24T18:00:00+01:00, 2026-12-24 18:00, now, now-8h, today or yesterday", s)
}

// Shift moves t by one interval: calendar units keep the time of day, across
// a change of the clocks too.
func (iv Interval) Shift(t time.Time, forward bool) time.Time {
	n := iv.n
	if iv.unit == 0 {
		if !forward {
			return t.Add(-iv.d)
		}
		return t.Add(iv.d)
	}
	if !forward {
		n = -n
	}
	switch iv.unit {
	case 'd':
		return t.AddDate(0, 0, n)
	case 'w':
		return t.AddDate(0, 0, 7*n)
	case 'M':
		return t.AddDate(0, n, 0)
	default:
		return t.AddDate(n, 0, 0)
	}
}
