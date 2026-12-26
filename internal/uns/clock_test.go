package uns

import (
	"testing"
	"time"
)

func TestReadingTime(t *testing.T) {
	now := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	taken := now.Add(-3 * time.Hour)
	ms := taken.UnixMilli()
	year := 365 * 24 * time.Hour
	for _, c := range []struct {
		what  string
		kept  time.Duration
		times []int64
		want  time.Time
		own   bool
	}{
		{"its own time", year, []int64{ms, 5}, taken, true},
		{"none", year, []int64{0, 0}, now, true},
		{"nothing at all", year, nil, now, true},
		{"the metric has none, the message does", year, []int64{0, ms}, taken, true},
		{"seconds", year, []int64{taken.Unix()}, taken, true},
		{"microseconds", year, []int64{taken.UnixMicro()}, taken, true},
		{"nanoseconds", year, []int64{taken.UnixNano()}, taken, true},
		{"a clock a little ahead", year, []int64{now.Add(time.Minute).UnixMilli()}, now.Add(time.Minute), true},
		{"next year", year, []int64{now.Add(year).UnixMilli()}, now, false},
		{"next year, but the message is right", year, []int64{now.Add(year).UnixMilli(), ms}, taken, true},
		{"before what is kept", year, []int64{now.Add(-year - time.Hour).UnixMilli()}, now, false},
		{"old, and kept for ever", 0, []int64{now.Add(-10 * year).UnixMilli()}, now.Add(-10 * year), true},
		{"a clock that was never set", 0, []int64{12345}, now, false},
		{"a clock three days after its battery ran out", 0, []int64{time.Date(2000, 1, 3, 9, 0, 0, 0, time.UTC).UnixMilli()}, now, false},
		{"negative", year, []int64{-1}, now, false},
		{"the largest number there is", year, []int64{1<<63 - 1}, now, false},
	} {
		got, own := ReadingTime(now, c.kept, c.times...)
		if got != c.want.UnixMilli() || own != c.own {
			t.Errorf("%s: %v (own %v), wanted %v (%v)", c.what, time.UnixMilli(got).UTC(), own, c.want, c.own)
		}
	}
}
