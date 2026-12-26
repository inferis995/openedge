package enip

import (
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func TestParseGatewayConfig(t *testing.T) {
	c, err := ParseGatewayConfig(map[string]interface{}{"host": "10.0.0.5"})
	if err != nil || c.Address() != "10.0.0.5:44818" || string(c.route) != "\x01\x00" || c.WritesEnabled {
		t.Errorf("the usual configuration: %+v %v", c, err)
	}
	for _, tt := range []struct {
		set   map[string]interface{}
		route string
	}{
		{map[string]interface{}{"slot": 3.0}, "\x01\x03"},
		{map[string]interface{}{"slot": "3"}, "\x01\x03"},
		{map[string]interface{}{"path": ""}, ""},
		{map[string]interface{}{"path": "1, 2"}, "\x01\x02"},
		{map[string]interface{}{"path": "1,4,2,192.168.1.9,1,0"}, "\x01\x04\x12\x0B192.168.1.9\x00\x01\x00"},
	} {
		tt.set["host"] = "plc"
		if c, err := ParseGatewayConfig(tt.set); err != nil || string(c.route) != tt.route {
			t.Errorf("%v: % X %v, want % X", tt.set, c.route, err, tt.route)
		}
	}
	for key, values := range map[string][]interface{}{
		"host": {"", nil, "http://plc", 5.0}, "port": {0.0, 70000.0, "x"}, "slot": {-1.0, 32.0, 1.5}, "timeout_ms": {10.0, 1e6},
		"path": {"1", "1,0,2", "x,0", "1,plc", 1.0}, "writes_enabled": {"maybe", 1.0},
	} {
		for _, v := range values {
			m := map[string]interface{}{"host": "plc", key: v}
			if _, err := ParseGatewayConfig(m); err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("%s = %v: %v", key, v, err)
			}
		}
	}
}

func TestCheckAddress(t *testing.T) {
	good := map[string][]string{
		"REAL": {"Speed", "Program:Main.Speed", "Recipe.Steps[3].Temp", "Matrix[1,2]", "Local:1:I.Ch0Data", "Speed:REAL", "Count:DINT",
			"@100/1/3:REAL"},
		"BOOL":   {"Run", "Status.5", "Flags[37]", "Run:BOOL", "Status.5:DINT", "Program:Main.Motor.Running"},
		"INT":    {"Small:SINT", "Small:USINT", "@1/1/1:INT", "@0x0F/1/0x0A:BYTE"},
		"LINT":   {"Total:LINT", "Total:UDINT"},
		"STRING": {"Name", "Name:STRING", "@1/1/7:SHORT_STRING", "@1/1/7:SSTRING"},
	}
	bad := map[string][]string{
		"REAL": {"", "1Speed", "Speed.", "Speed[", "Speed[x]", "Speed[1,2,3,4]", "Mot or", "Name:STRING", "Status.5", "@1/1", "@1/1/x", "@70000/1/1",
			"Run:BOOL", "Speed:FLOAT"},
		"BOOL": {"Status.64", "Status.5:REAL", "Status.9:SINT", "Count:DINT"},
		"INT":  {"Count:DINT", "Count:UINT", "Speed:REAL"},
	}
	for name, addresses := range good {
		dt, _ := models.ParseDataType(name)
		for _, a := range addresses {
			if err := CheckAddress(a, dt); err != nil {
				t.Errorf("%s %q: %v", name, a, err)
			}
		}
	}
	for name, addresses := range bad {
		dt, _ := models.ParseDataType(name)
		for _, a := range addresses {
			if err := CheckAddress(a, dt); err == nil {
				t.Errorf("%s %q was accepted", name, a)
			}
		}
	}
	for _, code := range []string{"Speed", "Status.5", "Matrix[1,2].X:SINT", "Program:Main.Count", "@1/1/7:SHORT_STRING"} {
		if r, err := ParsePointRef(code); err != nil || r.Code() != code {
			t.Errorf("%q is written %q (%v)", code, r.Code(), err)
		}
	}
}

func TestPaths(t *testing.T) {
	r, _ := ParsePointRef("Prova.Steps[3,300,70000]")
	want := "\x91\x05Prova\x00\x91\x05Steps\x00\x28\x03\x29\x00\x2C\x01\x2A\x00\x70\x11\x01\x00"
	if got := string(symbolPath(r.Segments)); got != want {
		t.Errorf("% X, want % X", got, want)
	}
	if got := string(attributePath(0x300, 1, 7)); got != "\x21\x00\x00\x03\x24\x01\x30\x07" {
		t.Errorf("% X", got)
	}
}
