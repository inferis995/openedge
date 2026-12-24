package main

import (
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func TestAMeasurementIsCountedOnce(t *testing.T) {
	var r readings
	for i, c := range []struct {
		ts       int64
		v        interface{}
		q        int
		retained bool
		again    bool
	}{
		{1000, 10.1, 0, true, false}, // the kept value at the start
		{2000, 10.4, 0, false, false},
		{2000, 10.4, 0, true, true},   // the kept values read again
		{2000, 10.4, 0, false, true},  // delivered twice
		{2000, 10.9, 0, false, false}, // two measurements in a millisecond
		{3000, 10.9, 0, false, false}, // the same value, measured again
		{2500, 10.8, 0, true, true},   // a kept value older than the last
		{2500, 10.8, 0, false, false}, // sent late by the device: a measurement
		{4000, 10.9, 0, true, false},  // what arrived while core-api was away
		{4000, 10.9, 1, false, false}, // no longer good
		{0, 1.0, 0, false, false},     // without a time there is no telling
		{0, 1.0, 0, false, false},
	} {
		if got := r.again(&models.TagPayload{TagID: 7, Value: c.v, Quality: c.q, Timestamp: c.ts}, c.retained); got != c.again {
			t.Errorf("%d: %+v: again = %v", i, c, got)
		}
	}
	if r.again(&models.TagPayload{TagID: 8, Value: 1.0, Timestamp: 1}, true) {
		t.Error("another tag's reading")
	}
}
