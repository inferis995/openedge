package knx

import (
	"net"
	"reflect"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func TestGroupAddress(t *testing.T) {
	for s, want := range map[string]GroupAddress{"1/2/3": 0x0A03, "0/4/1": 0x0401, "31/7/255": 0xFFFF, "1/515": 0x0A03, "2563": 0x0A03} {
		g, err := ParseGroupAddress(s)
		if err != nil || g != want {
			t.Errorf("%s: %04x %v", s, uint16(g), err)
		}
	}
	if s := GroupAddress(0x0A03).String(); s != "1/2/3" {
		t.Error(s)
	}
	for _, bad := range []string{"32/0/0", "1/8/0", "1/2/256", "a/b/c", "", "1/2/3/4", "0/0/0", "+1/2/3", "1/2048", "65536"} {
		if _, err := ParseGroupAddress(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	a, err := ParseIndividualAddress("1.1.250")
	if err != nil || a != 0x11FA || a.String() != "1.1.250" {
		t.Errorf("individual %04x %v", uint16(a), err)
	}
	for _, bad := range []string{"16.1.1", "1.16.1", "1.1.256", "1.1", "1.1.1.1", ""} {
		if _, err := ParseIndividualAddress(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPointRef(t *testing.T) {
	r, err := ParsePointRef("1/4/1:1.001>1/4/0")
	if err != nil || r.Status.String() != "1/4/1" || r.Write.String() != "1/4/0" || r.DPT != (DPT{1, 1}) || r.String() != "1/4/1:1.001>1/4/0" {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = ParsePointRef(" 1/2/3 : DPST-9-1 ")
	if err != nil || r.Write != r.Status || r.String() != "1/2/3:9.001" {
		t.Errorf("%+v %v", r, err)
	}
	for _, bad := range []string{"1/2/3", "1/2/3:", "1/2/3:26.001", "1/2/3:9.001>x", "1/2/3:9.001>", "1/2/3:9.x"} {
		if _, err := ParsePointRef(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestCheckAddress(t *testing.T) {
	for _, c := range []struct{ address, dataType, want string }{
		{"1/2/3:1.001", "BOOL", ""}, {"1/2/3:1.001", "INT", "BOOL"}, {"1/2/3:9.001", "REAL", ""}, {"1/2/3:9.001", "LREAL", ""},
		{"1/2/3:9.001", "INT", "REAL"}, {"1/2/3:5.001", "REAL", ""}, {"1/2/3:5.001", "INT", "REAL"},
		{"1/2/3:5.010", "INT", ""}, {"1/2/3:5.010", "BOOL", "0 to 255"}, {"1/2/3:7.001", "UINT", ""}, {"1/2/3:7.001", "INT", "0 to 65535"},
		{"1/2/3:12.001", "DINT", "0 to 4294967295"}, {"1/2/3:12.001", "UDINT", ""}, {"1/2/3:13.010", "DINT", ""}, {"1/2/3:13.010", "UDINT", "-2147483648"},
		{"1/2/3:16.000", "STRING", ""}, {"1/2/3:16.000", "REAL", "STRING"}, {"1/2/3:29.010", "LINT", ""}, {"1/2/3:29.010", "DINT", "goes from"},
		{"1/2/3", "REAL", "datapoint type"},
	} {
		dt, _ := models.ParseDataType(c.dataType)
		err := CheckAddress(c.address, dt)
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s as %s: %v, want %q", c.address, c.dataType, err, c.want)
		}
	}
}

func TestGatewayConfig(t *testing.T) {
	standard := func(address string) GatewayConfig {
		return GatewayConfig{ReadOnStart: true, Monitor: true,
			Config: Config{Address: address, Individual: 0xFFFA, Multicast: "224.0.23.12:3671", Telegrams: 20}}
	}
	form := standard("192.168.1.10:3672")
	form.RouteBack, form.Telegrams, form.ReadOnStart, form.WritesEnabled, form.Monitor = true, 10, false, true, false
	routing := standard("")
	routing.Routing, routing.Individual, routing.Multicast, routing.Local = true, 0x11C8, "239.0.0.1:3671", net.IP{10, 0, 0, 2}
	for _, c := range []struct {
		in   map[string]interface{}
		want GatewayConfig
	}{
		{map[string]interface{}{"host": "192.168.1.10"}, standard("192.168.1.10:3671")},
		{map[string]interface{}{"mode": "tunnel", "host": "192.168.1.10", "port": 3672.0, "local_ip": "", "route_back": true,
			"telegrams_per_s": 10.0, "read_on_start": false, "writes_enabled": true, "monitor": false, "stale_after_s": 60.0}, form},
		{map[string]interface{}{"mode": "routing", "individual_address": "1.1.200", "local_ip": "10.0.0.2", "multicast_group": "239.0.0.1"}, routing},
	} {
		if got, err := ParseGatewayConfig(c.in); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v\n got %+v %v\nwant %+v", c.in, got, err, c.want)
		}
	}
	for _, bad := range []map[string]interface{}{
		{}, {"host": "1.2.3.4", "mode": "usb"}, {"host": "1.2.3.4", "port": 70000.0}, {"host": "1.2.3.4:3671"},
		{"mode": "routing", "multicast_group": "10.0.0.1"}, {"host": "1.2.3.4", "telegrams_per_s": 500.0}, {"host": "1.2.3.4", "telegrams_per_s": "NaN"},
		{"mode": "routing", "individual_address": "16.1.1"}, {"host": "1.2.3.4", "writes_enabled": "yes please"}, {"host": "1.2.3.4", "local_ip": "eth0"},
	} {
		if _, err := ParseGatewayConfig(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
