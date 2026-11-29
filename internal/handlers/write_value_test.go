package handlers

import "testing"

// A scaled integer tag gets the nearest whole raw value; other types keep
// what the conversion gave.
func TestRoundScaledInteger(t *testing.T) {
	if got := roundScaledInteger(13824.3, "INT"); got != 13824.0 {
		t.Errorf("INT: %v", got)
	}
	if got := roundScaledInteger(13824.6, "DINT"); got != 13825.0 {
		t.Errorf("DINT: %v", got)
	}
	if got := roundScaledInteger(13824.3, "REAL"); got != 13824.3 {
		t.Errorf("REAL rounded: %v", got)
	}
	if got := roundScaledInteger(true, "INT"); got != true {
		t.Errorf("bool: %v", got)
	}
}
