package scaling

import "github.com/ralph/industrial-edge-middleware/internal/models"

// FromTag builds a tag's conversion from its row.
//
// It exists so the mapping is written once. Every way of getting it wrong is
// quiet: forget Enabled and the tag stays in raw counts; forget Clamp and a
// transmitter reading slightly out of range produces an out-of-range
// engineering value. None of those raise anything: they produce a number that
// looks like a reading.
func FromTag(t *models.Tag) Config {
	return Config{
		Enabled:   t.ScalingEnabled,
		Mode:      Mode(t.ScalingMode),
		RawMin:    t.ScalingRawMin,
		RawMax:    t.ScalingRawMax,
		EuMin:     t.ScalingEuMin,
		EuMax:     t.ScalingEuMax,
		Clamp:     t.ScalingClamp,
		Cutoff:    t.ScalingCutoff,
		Table:     t.ScalingTable,
		FaultLow:  t.RawFaultLow,
		FaultHigh: t.RawFaultHigh,
		Invert:    t.Invert,
		WriteMin:  t.WriteMin,
		WriteMax:  t.WriteMax,
	}
}
