package commands

import (
	"fmt"
	"testing"
)

func TestLegacyIssuedAt(t *testing.T) {
	cases := map[string]int64{
		`{"value":1,"issued_at":1764000000000}`: 1764000000000,
		`{"value":1,"timestamp":1764000000}`:    1764000000000, // seconds
		`{"v":1,"ts":1764000000123}`:            1764000000123,
		`{"value":1}`:                           0,
		`42`:                                    0, // a bare value
		`true`:                                  0,
	}
	for payload, want := range cases {
		if got := LegacyIssuedAt([]byte(payload)); got != want {
			t.Errorf("%s: %d, want %d", payload, got, want)
		}
	}
	if Millis(0) != 0 || Millis(-5) != 0 {
		t.Error("Millis of nothing")
	}
}

func TestReadBackResult(t *testing.T) {
	if ok, msg, rb := ReadBackResult(42.0, int16(42), nil, "INT"); !ok || rb != int16(42) || msg != "written and read back" {
		t.Errorf("same: %v %q %v", ok, msg, rb)
	}
	if ok, _, rb := ReadBackResult(42.0, int16(40), nil, "INT"); ok || rb != int16(40) {
		t.Errorf("clamped by the PLC: %v %v", ok, rb)
	}
	if ok, _, rb := ReadBackResult(true, nil, errTest, "BOOL"); !ok || rb != nil {
		t.Errorf("unreadable: %v %v", ok, rb)
	}
}

var errTest = fmt.Errorf("timeout")
