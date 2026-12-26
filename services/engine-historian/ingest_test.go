package main

import (
	"math"
	"testing"
)

// ---------------------------------------------------------------------------
// Value conversion
// ---------------------------------------------------------------------------

// The important half of historianFloat is the refusal. A value that cannot be
// read as a number must not become 0.0 with GOOD quality: on a trend that is a
// pressure of zero, a temperature of zero, a closed valve — a reading an
// operator has no way to recognize as fabricated.
func TestANonNumericValueIsRefusedRatherThanTurnedIntoZero(t *testing.T) {
	for _, v := range []interface{}{
		nil,
		"RUNNING",
		"",
		"  ",
		struct{ A int }{1},
		[]int{1, 2},
		map[string]int{"a": 1},
	} {
		if got, ok := historianFloat(v); ok {
			t.Errorf("historianFloat(%#v) returned %v, ok — a fabricated reading "+
				"would be written with GOOD quality", v, got)
		}
	}
}

// Every numeric shape a driver or a Sparkplug decoder can hand over. A kind
// missing from this switch does not fail loudly: it falls to the string
// fallback, and before that it fell through as zero.
func TestEveryNumericKindConverts(t *testing.T) {
	cases := []struct {
		in   interface{}
		want float64
	}{
		{float64(20.5), 20.5},
		{float32(1.5), 1.5},
		{int(7), 7},
		{int8(7), 7},
		{int16(7), 7},
		{int32(7), 7},
		{int64(7), 7},
		{uint(7), 7},
		{uint8(7), 7},
		{uint16(7), 7},
		{uint32(7), 7},
		{uint64(7), 7},
		{"20.5", 20.5},
		{" 20.5 ", 20.5},
		{"-3", -3},
	}
	for _, c := range cases {
		got, ok := historianFloat(c.in)
		if !ok {
			t.Errorf("historianFloat(%#v) refused a number", c.in)
			continue
		}
		if got != c.want {
			t.Errorf("historianFloat(%#v) = %v, want %v", c.in, got, c.want)
		}
	}
}

// A digital tag has to land on exactly 1 and 0 or a chart cannot draw it as a
// state, and an alarm threshold of 0.5 stops working.
func TestABooleanBecomesOneOrZero(t *testing.T) {
	if got, ok := historianFloat(true); !ok || got != 1 {
		t.Errorf("historianFloat(true) = %v, %v; want 1, true", got, ok)
	}
	if got, ok := historianFloat(false); !ok || got != 0 {
		t.Errorf("historianFloat(false) = %v, %v; want 0, true", got, ok)
	}
}

// NaN and the infinities parse as numbers, and FLOAT8 stores them without
// complaint — which is exactly why they have to be stopped here. Postgres
// sorts NaN above every other value, so one corrupt float register turns AVG,
// MIN and MAX over its entire window into NaN. The chart for that period does
// not show a bad point; it shows nothing at all, and no error is raised
// anywhere along the way.
func TestNaNAndInfinityAreRefused(t *testing.T) {
	for _, v := range []interface{}{
		math.NaN(), math.Inf(1), math.Inf(-1), float32(math.Inf(1)),
		"NaN", "Inf", "+Inf", "-Inf", "infinity",
	} {
		if got, ok := historianFloat(v); ok {
			t.Errorf("historianFloat(%#v) returned %v, ok — every aggregate over "+
				"the window containing it becomes NaN", v, got)
		}
	}
}
