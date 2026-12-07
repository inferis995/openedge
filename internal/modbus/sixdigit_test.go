package modbus

import "testing"

func TestSixDigitAddresses(t *testing.T) {
	for _, c := range []struct {
		in   string
		zero bool
		typ  string
		off  uint16
		bad  bool
	}{
		{"440000", true, "holding", 40000, false},
		{"440001", false, "holding", 40000, false},
		{"465535", true, "holding", 65535, false},
		{"340070", true, "input", 40070, false},
		{"400000", false, "", 0, true},
		{"465537", false, "", 0, true},
	} {
		a, err := ParseAddress(c.in, c.zero)
		if c.bad {
			if err == nil {
				t.Errorf("%s accepted", c.in)
			}
			continue
		}
		if err != nil || a.Type != c.typ || a.Offset != c.off {
			t.Errorf("%s (zero %v): %+v %v", c.in, c.zero, a, err)
		}
	}
}
