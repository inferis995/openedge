package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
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
// is no value: usable (storepolicy.go) makes a bad reading of it.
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
