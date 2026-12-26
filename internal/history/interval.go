package history

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Interval is the length of the stretches a calculation is made over: a
// duration ("15m"), or days, weeks, months and years of the calendar, which
// have the length the plant's own time zone gives them (a day of 23 or 25
// hours when the clocks change).
type Interval struct {
	d    time.Duration
	unit byte // 'd', 'w', 'M', 'y', or 0 for a duration
	n    int
}

// MaxIntervals bounds what one query calculates for a tag.
const MaxIntervals = 100_000

// ErrTooManyIntervals: a shorter window or a longer interval is needed.
var ErrTooManyIntervals = fmt.Errorf("more than %d intervals: ask for a shorter window or a longer interval", MaxIntervals)

const day = 24 * time.Hour

// ParseInterval reads "30s", "15m", "1h", "1d", "1w", "1mo" (or "1M"), "1y".
func ParseInterval(s string) (Interval, error) {
	s = strings.TrimSpace(s)
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	n, err := strconv.Atoi(s[:i])
	if err != nil || n <= 0 || n > 100_000 {
		return Interval{}, badInterval(s)
	}
	switch s[i:] {
	case "ms":
		return Every(time.Duration(n) * time.Millisecond), nil
	case "s":
		return Every(time.Duration(n) * time.Second), nil
	case "m", "min":
		return Every(time.Duration(n) * time.Minute), nil
	case "h":
		return Every(time.Duration(n) * time.Hour), nil
	case "d":
		return Interval{unit: 'd', n: n}, nil
	case "w":
		return Interval{unit: 'w', n: n}, nil
	case "M", "mo":
		return Interval{unit: 'M', n: n}, nil
	case "y":
		return Interval{unit: 'y', n: n}, nil
	}
	return Interval{}, badInterval(s)
}

func badInterval(s string) error {
	return fmt.Errorf("invalid interval %q: use a number and s, m, h, d, w, mo or y (15m, 1h, 1d, 1mo)", s)
}

// Every is an interval of fixed length; whole days are days of the calendar.
func Every(d time.Duration) Interval {
	if d >= day && d%day == 0 {
		return Interval{unit: 'd', n: int(d / day)}
	}
	return Interval{d: d}
}

// IsZero: not given.
func (iv Interval) IsZero() bool { return iv.d == 0 && iv.unit == 0 }

func (iv Interval) String() string {
	switch {
	case iv.IsZero():
		return ""
	case iv.unit == 'M':
		return strconv.Itoa(iv.n) + "mo"
	case iv.unit != 0:
		return strconv.Itoa(iv.n) + string(iv.unit)
	case iv.d%time.Hour == 0:
		return strconv.Itoa(int(iv.d/time.Hour)) + "h"
	case iv.d%time.Minute == 0:
		return strconv.Itoa(int(iv.d/time.Minute)) + "m"
	case iv.d%time.Second == 0:
		return strconv.Itoa(int(iv.d/time.Second)) + "s"
	}
	return strconv.Itoa(int(iv.d/time.Millisecond)) + "ms"
}

// Approx is about how long the interval is.
func (iv Interval) Approx() time.Duration {
	switch iv.unit {
	case 'd':
		return time.Duration(iv.n) * day
	case 'w':
		return time.Duration(iv.n) * 7 * day
	case 'M':
		return time.Duration(iv.n) * 30 * day
	case 'y':
		return time.Duration(iv.n) * 365 * day
	}
	return iv.d
}

// Bounds cuts [start, end] into intervals at readable instants of loc: a
// quarter of an hour begins at :00, :15, :30 and :45, a day at midnight, a
// week on Monday, a month on the first. The first and the last interval are
// shorter when the window begins or ends inside one.
func (iv Interval) Bounds(start, end time.Time, loc *time.Location) ([]int64, error) {
	if !end.After(start) {
		return nil, errors.New("the end must be after the start")
	}
	if iv.IsZero() {
		return nil, errors.New("no interval")
	}
	if end.Sub(start)/max(iv.Approx(), 1) > MaxIntervals+1 {
		return nil, ErrTooManyIntervals
	}
	lo, hi := start.UnixMilli(), end.UnixMilli()
	out := []int64{lo}
	for t := iv.next(start.In(loc)); t.UnixMilli() < hi; t = iv.next(t) {
		if ms := t.UnixMilli(); ms > out[len(out)-1] {
			out = append(out, ms)
		}
		if len(out) > MaxIntervals {
			return nil, ErrTooManyIntervals
		}
	}
	return append(out, hi), nil
}

// next is the first boundary after t.
func (iv Interval) next(t time.Time) time.Time {
	y, m, d := t.Date()
	loc := t.Location()
	switch iv.unit {
	case 'd': // counted from a fixed Monday, so that 2 days are the same 2 days whatever the window
		days := int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix()/86400) + 3
		return time.Date(y, m, d+iv.n-days%iv.n, 0, 0, 0, 0, loc)
	case 'w':
		days := int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix()/86400) + 3
		return time.Date(y, m, d+7*iv.n-days%(7*iv.n), 0, 0, 0, 0, loc)
	case 'M':
		months := y*12 + int(m) - 1
		return time.Date(y, m+time.Month(iv.n-months%iv.n), 1, 0, 0, 0, 0, loc)
	case 'y':
		return time.Date(y+iv.n-y%iv.n, 1, 1, 0, 0, 0, 0, loc)
	}
	if day%iv.d != 0 {
		ms, step := t.UnixMilli(), max(iv.d.Milliseconds(), 1)
		return time.UnixMilli(ms - ms%step + step).In(loc)
	}
	midnight := time.Date(y, m, d, 0, 0, 0, 0, loc)
	at := midnight.Add(t.Sub(midnight).Truncate(iv.d) + iv.d)
	if tomorrow := time.Date(y, m, d+1, 0, 0, 0, 0, loc); at.After(tomorrow) {
		return tomorrow
	}
	return at
}

// niceIntervals are the lengths a chart may get: readable ones.
var niceIntervals = []time.Duration{
	100 * time.Millisecond, 200 * time.Millisecond, 500 * time.Millisecond,
	time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second,
	time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute,
	time.Hour, 2 * time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour,
	day, 2 * day, 7 * day, 14 * day,
}

// Nice is the smallest readable interval that cuts [start, end] into at most
// about points of them.
func Nice(start, end time.Time, points int) Interval {
	want := end.Sub(start) / time.Duration(max(points, 1))
	for _, d := range niceIntervals {
		if d >= want {
			return Every(d)
		}
	}
	return Interval{unit: 'M', n: max(1, int(want/(30*day)))}
}
