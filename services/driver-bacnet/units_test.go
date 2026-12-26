package main

import (
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func deviceTime(at time.Time) (bacnet.Date, bacnet.Time) {
	return bacnet.Date{Year: at.Year(), Month: int(at.Month()), Day: at.Day(), Weekday: 1}, bacnet.Time{Hour: at.Hour(), Minute: at.Minute(), Second: at.Second()}
}

// Only the hole: the readings strictly between the last value stored and the
// moment the device answered, once each, in the tag's units.
func TestHistoryRows(t *testing.T) {
	zone := time.FixedZone("", 5*3600+1800)
	from := time.Now().Truncate(time.Second).Add(-10 * time.Minute)
	until := from.Add(5 * time.Minute)
	record := func(minute float64, kind string, v interface{}, flags ...bool) bacnet.LogRecord {
		r := bacnet.LogRecord{Kind: kind, Value: v, StatusFlags: flags}
		r.Date, r.Time = deviceTime(from.Add(time.Duration(minute * float64(time.Minute))).In(zone))
		return r
	}
	scaled := &models.Tag{DataType: "REAL", ScalingEnabled: true, ScalingRawMax: 100, ScalingEuMax: 10}
	times, values := historyRows([]bacnet.LogRecord{
		record(0, "real", float32(1)), // stored already
		record(1, "real", float32(21.5)),
		record(1, "real", float32(21.5)),                            // the same again
		record(2, "status", nil),                                    // of the log itself
		record(2.5, "real", float32(99), false, true, false, false), // in fault
		record(3, "real", float32(22)),
		record(4, "null", nil),
		record(5, "real", float32(23)), // read by now
	}, scaled, from, until, zone)
	if len(times) != 2 || !times[0].Equal(from.Add(time.Minute)) || !times[1].Equal(from.Add(3*time.Minute)) || values[0] != 2.15 || values[1] != 2.2 {
		t.Errorf("%v %v", times, values)
	}
	_, values = historyRows([]bacnet.LogRecord{record(1, "boolean", true), record(2, "enumerated", bacnet.Enumerated(0))},
		&models.Tag{DataType: "BOOL"}, from, until, zone)
	if len(values) != 2 || values[0] != 1 || values[1] != 0 {
		t.Errorf("%v", values)
	}
}

// A device's clock is of the zone it shows, give or take its error.
func TestZone(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct{ ahead, want time.Duration }{
		{9 * time.Hour, 9 * time.Hour}, {9*time.Hour + 4*time.Minute, 9 * time.Hour}, {-5*time.Hour - 30*time.Second, -5 * time.Hour},
		{5*time.Hour + 45*time.Minute, 5*time.Hour + 45*time.Minute}, {400 * time.Hour, 0}, // a clock nobody set
	} {
		day, clock := deviceTime(now.Add(c.ahead))
		if _, offset := now.In(zoneOf(day, clock, now)).Zone(); time.Duration(offset)*time.Second != c.want {
			t.Errorf("a clock %s ahead: %d", c.ahead, offset)
		}
	}
	if zoneOf(nil, nil, now) != time.Local {
		t.Error("no clock")
	}
}

func TestSeverity(t *testing.T) {
	for p, want := range map[uint32]string{0: "critical", 63: "critical", 64: "warning", 127: "warning", 128: "info", 255: "info"} {
		if got := severityFor(p); got != want {
			t.Errorf("priority %d: %s, want %s", p, got, want)
		}
	}
}
