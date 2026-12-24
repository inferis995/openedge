package models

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

// ValidHistorizeMode reports a known mode.
func ValidHistorizeMode(s string) bool {
	return s == HistorizeOnChange || s == HistorizeAll || s == HistorizeInterval
}

// ValidTrendLine reports a known way to draw a trend (tags.trend_line).
func ValidTrendLine(s string) bool { return s == "auto" || s == "linear" || s == "step" }
