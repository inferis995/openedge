package main

import (
	"fmt"
	"testing"
	"time"
)

// The readings of a device whose clock has gone back are shown; the late ones
// and those of a log are not. Every step is a reading: seconds since the first
// one, and how old it says it is.
func TestAClockThatWentBack(t *testing.T) {
	const minute, day = 60, 86_400
	for _, c := range []struct {
		what  string
		steps [][2]int64
		shown string // of each step, whether its value takes the place of the live one
	}{
		{"on time", [][2]int64{{0, 0}, {1, 0}, {20, 1}, {40, 0}}, "yyyy"},
		{"years behind, every five seconds", [][2]int64{{0, 0}, {5, 4000 * day}, {10, 4000 * day}, {15, 4000 * day}, {20, 4000 * day}, {21, 4000 * day}}, "ynnyyy"},
		{"a day behind, every eight hours, and set again", [][2]int64{{0, 0}, {day / 3, day}, {2 * day / 3, day + 3}, {day, day + 5}, {day + 60, 0}, {day + 120, 0}}, "ynyyyy"},
		{"late ones among those on time", [][2]int64{{0, 0}, {10, 600}, {20, 0}, {30, 600}, {40, 0}, {50, 600}, {60, 0}}, "ynynyny"},
		{"a log of last month, one a minute", [][2]int64{{0, 0}, {1, 30 * day}, {2, 30*day - minute}, {3, 30*day - 2*minute}, {15, 30*day - 14*minute}}, "ynnnn"},
		{"a log, then the clock it was kept with", [][2]int64{{0, 0}, {1, 30 * day}, {2, 20 * day}, {3, 10 * day}, {8, 10 * day}, {14, 10 * day}, {20, 10 * day}}, "ynnnnyy"},
		{"the same reading again and again", [][2]int64{{0, 0}, {60, 660}, {120, 720}, {180, 780}}, "ynnn"},
		{"a few minutes behind", [][2]int64{{0, 0}, {60, 200}, {120, 200}, {180, 200}, {220, 200}}, "ynnny"},
	} {
		var l liveClocks
		got, live := "", int64(0)
		start := time.Now().UnixMilli()
		for _, s := range c.steps {
			arrived := start + s[0]*1000
			taken := arrived - s[1]*1000
			if l.wentBack(1, arrived, taken, live) {
				taken = arrived
			}
			if taken < live {
				got += "n"
				continue
			}
			got, live = got+"y", taken
		}
		if got != c.shown {
			t.Errorf("%s: %s, not %s", c.what, got, c.shown)
		}
	}
}

func TestALiveValueFollowsAClockThatWentBack(t *testing.T) {
	m, rc := newMemoryRedis(t)
	kept := owners
	owners = nil
	t.Cleanup(func() { owners, clocks = kept, liveClocks{} })
	now := time.Now().UnixMilli()
	reset := time.Date(2012, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	m.keys["realtime:1"] = fmt.Sprintf(`{"tag_id":1,"v":5,"ts":%d,"q":0}`, now-60_000)
	clocks.wentBack(1, now-30_000, reset, now-60_000)

	message := fmt.Appendf(nil, `{"tag_id":1,"v":7,"ts":%d,"q":0}`, reset+30_000)
	handleDataUpdate("uns/1/s/a/l/m/t", message, true, rc)
	if v := readLive(rc, "realtime:1"); v.Value != 5.0 {
		t.Errorf("a message the broker had kept: %+v", v)
	}
	handleDataUpdate("uns/1/s/a/l/m/t", message, false, rc)
	if v := readLive(rc, "realtime:1"); v.Value != 7.0 || v.Timestamp < now {
		t.Errorf("a new reading: %+v", v)
	}

	m.mu.Lock()
	m.keys["realtime:1"] = fmt.Sprintf(`{"tag_id":1,"v":5,"ts":%d,"q":0}`, now+3_600_000)
	m.mu.Unlock()
	handleDataUpdate("uns/1/s/a/l/m/t", fmt.Appendf(nil, `{"tag_id":1,"v":8,"ts":%d,"q":0}`, now), false, rc)
	if v := readLive(rc, "realtime:1"); v.Value != 8.0 {
		t.Errorf("after one kept with a time an hour ahead: %+v", v)
	}
}
