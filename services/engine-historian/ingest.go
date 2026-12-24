package main

import (
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"time"
)

// This file holds the parts of the broker-to-database path that are pure
// decisions rather than I/O, so they can be exercised without a broker, a
// Redis and a Postgres. They were previously inline in handleDataMessage and
// handleSparkplugMessage — in two copies that had already diverged. (Reading
// the topic is internal/topics' job: ParseUNS.)

// historianFloat converts a value of any shape a driver may publish into the
// float64 column tag_history stores.
//
// The second return is what matters. Falling through with 0 — as both handlers
// once did — writes a GOOD-quality 0.0 that an operator cannot tell apart from
// a real zero reading: 0 bar, 0 °C, valve shut. A value that is not a number
// is not history; it is dropped and logged instead.
//
// NaN and the infinities are refused for a different reason. tag_history.value
// is FLOAT8, which accepts them happily, so there is no error to notice; but
// Postgres sorts NaN above every other value, so a single NaN makes AVG, MIN
// and MAX over its whole window return NaN. One corrupt register from a PLC
// would poison every aggregate of the period, not one point of it.
func historianFloat(v interface{}) (float64, bool) {
	f, ok := historianNumber(v)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func historianNumber(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case nil:
		return 0, false
	case bool:
		if n {
			return 1, true
		}
		return 0, true
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	default:
		f, err := strconv.ParseFloat(fmt.Sprintf("%v", n), 64)
		return f, err == nil
	}
}

// noReading: nothing was measured. A driver that has no value publishes null, a
// transmitter in fault often NaN; the number may be missing, the fact is not.
func noReading(v interface{}) bool {
	f, ok := historianNumber(v)
	return v == nil || ok && (math.IsNaN(f) || math.IsInf(f, 0))
}

// maxAhead is how far ahead of this server a sample's time may be
// (HISTORIAN_MAX_FUTURE_SECONDS): clocks differ by seconds, and a clock that
// is wrong is wrong by hours or years.
var maxAhead = 60 * time.Second

// sampleTimestamp picks the first usable timestamp from the candidates a
// payload offers, in order of preference, and falls back to now.
//
// "Usable" means strictly positive. Zero and negative both land the row before
// 1970, where it is invisible on every trend and is swept by the retention
// worker on its next pass — the sample is accepted, written, and gone. The
// Sparkplug path only rejected zero, so a negative timestamp went through.
func sampleTimestamp(now func() time.Time, candidates ...int64) int64 {
	for _, ts := range candidates {
		if ts > 0 {
			return ts
		}
	}
	return now().UnixMilli()
}

// sampleTime is when a sample was taken: the first usable of the times its
// message has, or when it arrived. A time in the future is a wrong clock: the
// value is worth keeping, its time is not, and would make every right sample
// after it look late.
func (s *HistorianService) sampleTime(t *TagInfo, arrived int64, candidates ...int64) int64 {
	if arrived <= 0 {
		arrived = time.Now().UnixMilli()
	}
	ts := sampleTimestamp(func() time.Time { return time.UnixMilli(arrived) }, candidates...)
	if !fromTheFuture(ts, time.UnixMilli(arrived)) {
		return ts
	}
	if s.history != nil {
		s.history.health.future.Add(1)
	}
	s.clockMu.Lock()
	defer s.clockMu.Unlock()
	if now := time.Now(); now.Sub(s.clockLog[t.GatewayID]) >= time.Hour {
		if s.clockLog == nil {
			s.clockLog = map[int]time.Time{}
		}
		s.clockLog[t.GatewayID] = now
		log.Printf("[HISTORIAN] gateway %d: tag %d (%s) has a sample of %s, in the future: stored at the server's time. The clock of the device, or its time zone here, is wrong",
			t.GatewayID, t.ID, t.Alias, time.UnixMilli(ts).UTC().Format(time.RFC3339))
	}
	return arrived
}
