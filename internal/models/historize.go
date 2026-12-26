package models

import (
	"encoding/json"
	"math"
)

// How a tag's readings are stored (tags.historize_mode).
const (
	// HistorizeOnChange stores a reading that differs from the last one
	// stored by more than the deadband, and one now and then in between.
	HistorizeOnChange = "change"
	// HistorizeAll stores every reading that arrives.
	HistorizeAll = "all"
	// HistorizeInterval stores one reading each interval.
	HistorizeInterval = "interval"
)

const (
	// DefaultHistorizeMaxIntervalS is the longest time between two stored
	// readings of a tag that goes on arriving unchanged, when neither the tag
	// nor the installation says otherwise. The calculations do not need it (a
	// value holds until the next one): it bounds what is lost if the last
	// reading before a stop never arrived, and tells a steady value from a
	// source that went silent.
	DefaultHistorizeMaxIntervalS = 600

	MaxHistorizeMinIntervalMs = 86_400_000
	MaxHistorizeMaxIntervalS  = 31_536_000
)

// Historizing is how one tag's readings are stored.
type Historizing struct {
	Mode          string  // HistorizeOnChange when empty
	Deadband      float64 // in the tag's unit
	MinIntervalMs int     // never more often than this; 0: no limit
	MaxIntervalS  int     // at least this often while readings arrive; 0: on change only, below 0: the installation's setting
}

// ValidHistorizeMode reports a known mode.
func ValidHistorizeMode(s string) bool {
	return s == HistorizeOnChange || s == HistorizeAll || s == HistorizeInterval
}

// How a trend is drawn between two readings (tags.trend_line).
const (
	TrendLineAuto   = "auto" // by the type of the value
	TrendLineLinear = "linear"
	TrendLineStep   = "step"
)

// ValidTrendLine reports a known way to draw a trend.
func ValidTrendLine(s string) bool {
	return s == TrendLineAuto || s == TrendLineLinear || s == TrendLineStep
}

// OptionalInt is a number in a request that may be left out (Set is false),
// or given as null.
type OptionalInt struct {
	Set   bool
	Value *int
}

// UnmarshalJSON is only called for what is in the request.
func (o *OptionalInt) UnmarshalJSON(b []byte) error {
	o.Set = true
	return json.Unmarshal(b, &o.Value)
}

// MarshalJSON writes null for what was left out.
func (o OptionalInt) MarshalJSON() ([]byte, error) { return json.Marshal(o.Value) }

// CheckHistorizing refuses the storage settings the database would refuse,
// saying why; nil is a setting that was not given.
func CheckHistorizing(mode *string, deadband *float64, minIntervalMs, maxIntervalS *int, trendLine *string) error {
	switch {
	case mode != nil && !ValidHistorizeMode(*mode):
		return BadField("historize_mode", FieldBadChoice, "the storage mode must be change, all or interval")
	case deadband != nil && (*deadband < 0 || math.IsNaN(*deadband) || math.IsInf(*deadband, 0)):
		return BadField("historize_deadband", FieldNegative, "the deadband must be 0 or more")
	case minIntervalMs != nil && (*minIntervalMs < 0 || *minIntervalMs > MaxHistorizeMinIntervalMs):
		return OutOfRange("historize_min_interval_ms", 0, MaxHistorizeMinIntervalMs, "the shortest interval must be between 0 and 86400000 ms (a day)")
	case maxIntervalS != nil && (*maxIntervalS < 0 || *maxIntervalS > MaxHistorizeMaxIntervalS):
		return OutOfRange("historize_max_interval_s", 0, MaxHistorizeMaxIntervalS, "the longest interval must be null, or between 0 and 31536000 s (a year)")
	case trendLine != nil && !ValidTrendLine(*trendLine):
		return BadField("trend_line", FieldBadChoice, "trend_line must be auto, linear or step")
	}
	return nil
}

// ErrIntervalWithoutLength is for a tag stored at an interval that has none.
var ErrIntervalWithoutLength = BadField("historize_min_interval_ms", FieldRequired, "storing at an interval needs the interval: the shortest time between two readings")
