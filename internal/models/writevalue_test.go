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

func TestSameValue(t *testing.T) {
	same := []struct {
		w, r interface{}
		typ  string
	}{
		{true, true, "BOOL"}, {1.0, true, "BOOL"}, {false, uint16(0), "BOOL"},
		{42.0, int16(42), "INT"}, {-70000.0, int32(-70000), "DINT"},
		{3.25, float32(3.25), "REAL"}, {0.1, float32(0.1), "REAL"}, {7.75, 7.75, "REAL"},
	}
	for _, c := range same {
		if !SameValue(c.w, c.r, c.typ) {
			t.Errorf("%v vs %v (%s) differ", c.w, c.r, c.typ)
		}
	}
	diff := []struct {
		w, r interface{}
		typ  string
	}{
		{true, false, "BOOL"}, {42.0, int16(41), "INT"}, {3.25, float32(3.5), "REAL"}, {1.0, nil, "INT"},
	}
	for _, c := range diff {
		if SameValue(c.w, c.r, c.typ) {
			t.Errorf("%v vs %v (%s) equal", c.w, c.r, c.typ)
		}
	}
}
