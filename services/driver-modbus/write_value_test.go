package main

import "testing"

// Values a cast would turn into something else are refused before the
// write; a null no longer switches a coil off.
func TestNormalizeModbusValue(t *testing.T) {
	ok := []struct {
		v   interface{}
		typ string
	}{
		{true, "BOOL"}, {0.0, "BOOL"}, {-32768.0, "INT"}, {65535.0, "UINT"}, {"12", "UINT"},
		{-2147483648.0, "DINT"}, {1.5, "REAL"},
	}
	for _, c := range ok {
		if _, err := normalizeModbusValue(c.v, c.typ); err != nil {
			t.Errorf("%v as %s: %v", c.v, c.typ, err)
		}
	}
	bad := []struct {
		v   interface{}
		typ string
	}{
		{nil, "BOOL"}, {2.0, "BOOL"}, {40000.0, "INT"}, {-1.0, "UINT"}, {70000.0, "UINT"},
		{3.7, "UINT"}, {3e9, "DINT"}, {"x", "REAL"},
	}
	for _, c := range bad {
		if _, err := normalizeModbusValue(c.v, c.typ); err == nil {
			t.Errorf("%v as %s was accepted", c.v, c.typ)
		}
	}
}
