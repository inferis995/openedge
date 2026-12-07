package handlers

import (
	"errors"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func TestTelecontrolGatewayConfigsAreChecked(t *testing.T) {
	if err := validateDriverConfig("IEC_104", models.ConnectionConfig{"host": "10.0.0.5", "common_address": 3.0}); err != nil {
		t.Fatalf("a good IEC 104 config: %v", err)
	}
	if err := validateDriverConfig("IEC_104", models.ConnectionConfig{"common_address": 3.0}); err == nil {
		t.Fatal("an IEC 104 gateway without its station was accepted")
	}
	if err := validateDriverConfig("DNP3", models.ConnectionConfig{"host": "10.0.0.6", "outstation_address": 10.0}); err != nil {
		t.Fatalf("a good DNP3 config: %v", err)
	}
	if err := validateDriverConfig("DNP3", models.ConnectionConfig{"host": "h", "master_address": 1.0, "outstation_address": 1.0}); err == nil {
		t.Fatal("a DNP3 master and outstation with one address were accepted")
	}
}

func TestTelecontrolCommandsNeedWritesEnabled(t *testing.T) {
	off := []byte(`{"host":"10.0.0.5"}`)
	on := []byte(`{"host":"10.0.0.5","writes_enabled":true}`)
	for _, c := range []struct {
		name string
		fn   func([]byte, string) error
		raw  []byte
		code string
		ok   bool
	}{
		{"104 off", iec104PointCommandable, off, "1/5001:sc", false},
		{"104 on", iec104PointCommandable, on, "1/5001:sc", true},
		{"104 status with its command", iec104PointCommandable, on, "1/1001:dp>5002", true},
		{"104 integrated total", iec104PointCommandable, on, "1/3001:it", false},
		{"104 bad code", iec104PointCommandable, on, "5001", false},
		{"dnp3 off", dnp3PointCommandable, off, "10/0", false},
		{"dnp3 CROB", dnp3PointCommandable, on, "10/0", true},
		{"dnp3 analog output", dnp3PointCommandable, on, "40/1:float", true},
		{"dnp3 input with an output", dnp3PointCommandable, on, "1/0>12/0", true},
		{"dnp3 plain input", dnp3PointCommandable, on, "30/0", false},
	} {
		err := c.fn(c.raw, c.code)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
		if err != nil && !errors.Is(err, ErrDriverCannotWrite) {
			t.Errorf("%s: %v is not ErrDriverCannotWrite (core-api answers 409 for it)", c.name, err)
		}
	}
}

func TestTelecontrolKeys(t *testing.T) {
	for _, c := range []struct{ dt, code, key string }{
		{"IEC_104", "1/1001:sp", "1/1001"}, {"IEC_104", "1/1001:dp>5001", "1/1001"},
		{"DNP3", "30/5", "30/5"}, {"DNP3", "1/0:trip_close>12/0", "1/0"}, {"DNP3", "12/3", "12/3"},
	} {
		if got := telecontrolKey(c.dt, c.code); got != c.key {
			t.Errorf("%s %s: %s", c.dt, c.code, got)
		}
	}
	if got := netExpression([]int{3, 4}, []int{7}); got != "t3 + t4 - t7" {
		t.Errorf("net expression %q", got)
	}
}
