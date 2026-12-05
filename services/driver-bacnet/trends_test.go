package main

import (
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func record(at time.Time, kind string, v interface{}) bacnet.LogRecord {
	at = at.In(time.Local)
	return bacnet.LogRecord{
		Date: bacnet.Date{Year: at.Year(), Month: int(at.Month()), Day: at.Day(), Weekday: 1},
		Time: bacnet.Time{Hour: at.Hour(), Minute: at.Minute(), Second: at.Second()},
		Kind: kind, Value: v,
	}
}

// Only the hole: readings strictly between the last value stored and the
// moment the device answered, once each, in the tag's units.
func TestHistoryRows(t *testing.T) {
	from := time.Now().Truncate(time.Second).Add(-10 * time.Minute)
	until := from.Add(5 * time.Minute)
	recs := []bacnet.LogRecord{
		record(from, "real", float32(1)),                     // the value already stored
		record(from.Add(time.Minute), "real", float32(21.5)), // in the hole
		record(from.Add(time.Minute), "real", float32(21.5)), // the same stamp again
		record(from.Add(2*time.Minute), "status", nil),       // the log's own state
		record(from.Add(3*time.Minute), "real", float32(22)), // in the hole
		record(from.Add(4*time.Minute), "null", nil),         // no reading
		record(until, "real", float32(23)),                   // the polling has it
		record(until.Add(time.Minute), "real", float32(24)),  // after
	}
	tag := &models.Tag{ID: 1, DataType: "float", ScalingEnabled: true, ScalingRawMin: 0, ScalingRawMax: 100, ScalingEuMin: 0, ScalingEuMax: 10}
	times, values := historyRows(recs, tag, from, until)
	if len(times) != 2 || !times[0].Equal(from.Add(time.Minute)) || !times[1].Equal(from.Add(3*time.Minute)) {
		t.Fatalf("times %v", times)
	}
	if values[0] != 2.15 || values[1] != 2.2 {
		t.Errorf("values %v, want scaled 2.15 and 2.2", values)
	}
	bin := &models.Tag{ID: 2, DataType: "bool"}
	_, values = historyRows([]bacnet.LogRecord{record(from.Add(time.Minute), "boolean", true),
		record(from.Add(2*time.Minute), "enumerated", bacnet.Enumerated(0))}, bin, from, until)
	if len(values) != 2 || values[0] != 1 || values[1] != 0 {
		t.Errorf("binary values %v", values)
	}
}
