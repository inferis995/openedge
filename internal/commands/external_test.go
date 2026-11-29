package commands

import "testing"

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
