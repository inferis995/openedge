package main

import (
	"reflect"
	"strconv"
	"testing"
	"time"
)

// What the history has of a sample that is not a plain good value: one nobody
// could read, one the device doubts, one from a clock that is wrong, one of a
// Sparkplug device of somebody else.

// feed is a tag and the rows its samples made.
type feed struct {
	s    *HistorianService
	b    *baselines
	tag  *TagInfo
	rows []historyRow
}

func newFeed(s *HistorianService, deadband float64) *feed {
	return &feed{s: s, b: &s.base, tag: &TagInfo{ID: 42, GatewayID: 7, Alias: "level", Historize: true, HistorizeDeadband: deadband}}
}

func (f *feed) sample(v interface{}, ts int64, q int) {
	if r, ok := f.s.row(f.b, f.s.cache, f.tag, v, ts, q, "mqtt"); ok {
		f.rows = append(f.rows, r)
	}
}

// got is the rows as "value source", "-" for a gap.
func (f *feed) got() []string { return described(f.rows) }

func described(rows []historyRow) []string {
	out := []string{}
	for _, r := range rows {
		v := "-"
		if r.value.Valid {
			v = strconv.FormatFloat(r.value.Float64, 'g', -1, 64)
		}
		out = append(out, v+" "+r.source)
	}
	return out
}

func wantRows(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(got, append([]string{}, want...)) {
		t.Errorf("%s: %q, want %q", what, got, want)
	}
}

// A clock years ahead: the value is kept at the time it arrived, counted, and
// what comes after it is not "older".
func TestASampleFromTheFuture(t *testing.T) {
	s := historian(t, nil)
	s.history = testWriter(nil, nil)
	f := newFeed(s, 0)
	arrived := time.Now().UnixMilli()
	for _, c := range []struct {
		name      string
		ts, want  int64
		isCounted int64
	}{
		{"in the past", arrived - 5000, arrived - 5000, 0},
		{"thirty seconds ahead", arrived + 30_000, arrived + 30_000, 0},
		{"two hours ahead", arrived + 7200_000, arrived, 1},
		{"years ahead", arrived + 10*365*86400_000, arrived, 1},
		{"no time", 0, arrived, 0},
	} {
		before := s.history.health.future.Load()
		if got := s.sampleTime(f.tag, arrived, c.ts); got != c.want {
			t.Errorf("%s: stored at %+d ms from its arrival, want %+d", c.name, got-arrived, c.want-arrived)
		}
		if n := s.history.health.future.Load() - before; n != c.isCounted {
			t.Errorf("%s: counted %d times", c.name, n)
		}
	}

	f.sample(20.0, s.sampleTime(f.tag, arrived, arrived+7200_000), 0)
	f.sample(20.0, arrived+1000, 0) // unchanged, not a late one to keep whatever it says
	f.sample(21.0, arrived+2000, 0)
	wantRows(t, "after a wrong clock", f.got(), "20 mqtt", "21 mqtt")
}

// An installation that already has a last value from the future, in Redis,
// goes on from the present.
func TestALastValueFromTheFutureIsForgotten(t *testing.T) {
	k, v := previously(42, 20.0, 0)
	last, lv := lastStored(42, -24*365*time.Hour)
	f := newFeed(historian(t, map[string]string{k: v, last: lv}), 0)
	now := time.Now().UnixMilli()
	f.sample(20.0, now, 0)
	f.sample(20.0, now+1000, 0)
	f.sample(20.0, now+2000, 0)
	wantRows(t, "unchanged values", f.got(), "20 mqtt")
}
