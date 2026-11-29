package models

import "testing"

func TestNormalizeWriteValue(t *testing.T) {
	ok := []struct {
		v    interface{}
		typ  string
		want interface{}
	}{
		{true, "BOOL", true}, {0.0, "BOOL", false}, {1.0, "BOOL", true}, {"false", "BOOL", false},
		{42.0, "INT", 42.0}, {-32768.0, "INT", -32768.0}, {"12", "INT", 12.0},
		{2147483647.0, "DINT", 2147483647.0},
		{3.7, "REAL", 3.7}, {"1.5", "REAL", 1.5},
		{12.0, "STRING", "12"},
	}
	for _, c := range ok {
		got, err := NormalizeWriteValue(c.v, c.typ)
		if err != nil || got != c.want {
			t.Errorf("%v as %s = %v, %v; want %v", c.v, c.typ, got, err, c.want)
		}
	}
	bad := []struct {
		v   interface{}
		typ string
	}{
		{nil, "BOOL"}, {nil, "REAL"},
		{2.0, "BOOL"}, {"maybe", "BOOL"},
		{40000.0, "INT"}, {3.7, "INT"}, {"abc", "INT"},
		{3e9, "DINT"}, {1e40, "REAL"},
	}
	for _, c := range bad {
		if _, err := NormalizeWriteValue(c.v, c.typ); err == nil {
			t.Errorf("%v as %s was accepted", c.v, c.typ)
		}
	}
}

func TestDriverWrites(t *testing.T) {
	for _, d := range []string{"S7", "MODBUS_TCP", "MQTT", "OPC_UA", "opc_ua"} {
		if !DriverWrites(d) {
			t.Errorf("%s should write", d)
		}
	}
	for _, d := range []string{"LORAWAN", "REDIS", ""} {
		if DriverWrites(d) {
			t.Errorf("%s does not write", d)
		}
	}
}
