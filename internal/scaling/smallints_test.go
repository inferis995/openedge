package scaling

import "testing"

// The Modbus driver reads an INT register as an int16: it was returned
// unscaled, so a SunSpec frequency of 5001 with factor 0.01 stayed 5001.
func TestSmallIntegersAreScaled(t *testing.T) {
	cfg := Config{Enabled: true, RawMin: 0, RawMax: 1, EuMin: 0, EuMax: 0.01}
	for _, raw := range []interface{}{int16(5001), uint16(5001)} {
		got, ok := Apply(raw, cfg).(float64)
		if !ok || got < 50.0099 || got > 50.0101 {
			t.Errorf("%T 5001 scaled to %v", raw, Apply(raw, cfg))
		}
	}
	if got := Apply(int8(-5), Config{Enabled: true, RawMax: 1, EuMax: 10}); got != float64(-50) {
		t.Errorf("int8: %v", got)
	}
	if got := Apply(uint8(7), Config{Enabled: true, RawMax: 1, EuMax: 2}); got != float64(14) {
		t.Errorf("uint8: %v", got)
	}
}
