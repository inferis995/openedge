package bacnet

import (
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func TestCheckAddress(t *testing.T) {
	for _, c := range []struct{ address, dataType, want string }{
		{"1001/AI:1", "REAL", ""},
		{"1001/AI:1", "INT", ""},
		{"1001/AI:1", "BOOL", "analog-input is a number, not a BOOL: make the tag a REAL"},
		{"1001/AI:1", "STRING", "make the tag a REAL"},
		{"BV:1", "BOOL", ""},
		{"BV:1", "DINT", ""},
		{"BV:1", "REAL", "on or off, not a REAL: make the tag a BOOL"},
		{"1001/MSV:1", "DINT", ""},
		{"1001/MSV:1", "BOOL", "the number of a state"},
		{"1001/ACC:1", "UDINT", ""},
		{"1001/ACC:1", "ULINT", ""},
		{"1001/LAV:1", "LREAL", ""},
		{"1001/CSV:1", "STRING", ""},
		{"1001/CSV:1", "REAL", "is a text"},
		{"1001/AI:1/present-value[1]", "REAL", "write it without [1]"},
		{"1001/AV:1/high-limit", "REAL", ""},
		{"1001/AI:1/object-name", "STRING", ""},
		{"1001/AI:1/object-name", "REAL", "object-name is a text: make the tag a STRING"},
		{"1001/AI:1/status-flags", "STRING", ""},
		{"1001/AI:1/out-of-service", "BOOL", ""},
		{"1001/AI:1/out-of-service", "REAL", "make the tag a BOOL"},
		{"1001/AV:1/priority-array[8]", "REAL", ""},
		{"1001/AV:1/priority-array", "REAL", "name one of its elements, as priority-array[1]"},
		{"1001/MSV:1/state-text[2]", "STRING", ""},
		{"1001/MSV:1/state-text[0]", "DINT", ""},
		{"1001/MSV:1/state-text[0]", "STRING", "how many elements"},
		{"1001/200:1/600", "REAL", ""}, // proprietary
		{"1001/AI", "REAL", "write it as device/type:instance, for example 1001/AI:3"},
		{"1001/AI:4194303", "REAL", "0 to 4194302"},
	} {
		dt, ok := models.ParseDataType(c.dataType)
		if !ok {
			t.Fatal(c.dataType)
		}
		err := CheckAddress(c.address, dt)
		if (c.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s as %s: %v, want %q", c.address, c.dataType, err, c.want)
		}
	}
	// The type proposed for an object is one its address takes.
	for object := range uint16(64) {
		dt, _ := models.ParseDataType(DataTypeFor(object))
		if err := (PointRef{Object: ObjectID{object, 1}, Property: PropPresentValue}).Check(dt); err != nil {
			t.Errorf("%s: %v", ObjectTypeName(object), err)
		}
	}
}

func TestPlain(t *testing.T) {
	for _, c := range []struct{ in, want interface{} }{
		{Enumerated(1), uint64(1)},
		{float32(18.3), float32(18.3)},
		{"Comfort", "Comfort"},
		{nil, nil},
		{BitString{true, false, true}, "101"},
		{ObjectID{ObjectAnalogInput, 3}, "AI:3"},
		{Date{Year: 2026, Month: 7, Day: 3, Weekday: 5}, "2026-07-03"},
		{Time{Hour: 7, Minute: 5, Second: 255}, "07:05:*"},
		{[]byte{0x0a, 0xff}, "0aff"},
	} {
		if got, err := Plain(c.in); err != nil || got != c.want {
			t.Errorf("%v: %v (%T), %v", c.in, got, got, err)
		}
	}
	if _, err := Plain([]interface{}{1.0, 2.0}); err == nil || !strings.Contains(err.Error(), "a list of 2 values") {
		t.Errorf("a list: %v", err)
	}
	if f := StatusFlagsOf(BitString{false, true, false, true}); f != (StatusFlags{Fault: true, OutOfService: true}) {
		t.Errorf("%+v", f)
	}
	if f := StatusFlagsOf(nil); f != (StatusFlags{}) {
		t.Errorf("no flags: %+v", f)
	}
}

//nolint:gocyclo // one configuration after the other
func TestParseGatewayConfig(t *testing.T) {
	c, err := ParseGatewayConfig(map[string]interface{}{})
	if err != nil || c.LocalAddr != ":47808" || c.DefaultDevice != NoDevice || c.COV || c.WritesEnabled || c.WritePriority != 10 ||
		!c.Alarms || c.AlarmPoll != 30*time.Second || !c.AlarmAutoTags || !c.TrendRecovery || c.TrendRecoveryMax != 72*time.Hour {
		t.Errorf("defaults %+v %v", c, err)
	}
	// As the gateway's form sends it, texts and numbers.
	c, err = ParseGatewayConfig(map[string]interface{}{
		"network_mode": "host", "local_ip": "10.1.0.9", "local_port": 47809.0, "bbmd_address": "10.1.0.1", "bbmd_ttl_s": 300.0,
		"device_instance": "1001", "host": "10.2.0.4",
		"device_addresses":  map[string]interface{}{"2002": "10.2.0.5:47808@5:0a"},
		"discovery_targets": "10.3.0.7, 10.3.0.8:47900",
		"cov_enabled":       true, "cov_lifetime_s": 120.0, "timeout_ms": "1500", "retries": 0.0,
		"writes_enabled": "true", "write_priority": 14.0, "alarms_enabled": false, "alarm_poll_s": 0.0, "alarm_auto_tags": false,
		"trend_recovery": false, "trend_recovery_h": 24.0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.LocalAddr != "10.1.0.9:47809" || c.BBMD != "10.1.0.1" || c.BBMDTTL != 5*time.Minute || c.DefaultDevice != 1001 || !c.COV ||
		c.COVLifetime != 2*time.Minute || c.Timeout != 1500*time.Millisecond || c.Retries != 0 || !c.WritesEnabled || c.WritePriority != 14 ||
		c.Alarms || c.AlarmPoll != 0 || c.AlarmAutoTags || c.TrendRecovery || c.TrendRecoveryMax != 24*time.Hour {
		t.Errorf("%+v", c)
	}
	if a := c.Static[2002]; a.String() != "10.2.0.5:47808@5:0a" {
		t.Errorf("device 2002 is at %s", a)
	}
	if a := c.Static[1001]; a.String() != "10.2.0.4:47808" {
		t.Errorf("the gateway's host is at %s", a)
	}
	// The two targets, then the two devices.
	if len(c.Targets) != 4 || c.Targets[1].IP.Port != 47900 || c.Targets[3].Net != 5 {
		t.Errorf("targets %v", c.Targets)
	}
	if c, err = ParseGatewayConfig(map[string]interface{}{"device_addresses": []interface{}{"7=10.0.0.7"}}); err != nil || c.Static[7].IP.Port != 47808 {
		t.Errorf("addresses as a list %+v %v", c.Static, err)
	}
	for _, bad := range []struct {
		key   string
		value interface{}
		want  string
	}{
		{"local_port", 70000.0, "local_port must be a whole number from 1 to 65535, not 70000"},
		{"local_ip", "eth0", "local_ip must be an IPv4 address of this machine"},
		{"device_instance", -1.0, "device_instance must be"},
		{"device_instance", 4194303.0, "from 0 to 4194302"},
		{"device_addresses", "1001", "for example 1001=10.0.0.5"},
		{"device_addresses", map[string]interface{}{"x": "10.0.0.1"}, "not the number of a device"},
		{"device_addresses", "5=10.0.0.1@9:zz", "device 5: the BACnet address"},
		{"discovery_targets", "10.0.0.1@70000:01", "a number from 1 to 65534"},
		{"bbmd_address", "not a host:x", "bbmd_address must be an IP address"},
		{"bbmd_ttl_s", 5.0, "from 30 to 65535"},
		{"timeout_ms", 50.0, "timeout_ms"},
		{"retries", 99.0, "retries"},
		{"cov_lifetime_s", 10.0, "cov_lifetime_s"},
		{"cov_enabled", "perhaps", "cov_enabled must be true or false"},
		{"write_priority", 7.0, "belong to life safety"},
		{"write_priority", 17.0, "from 8 to 16"},
		{"alarm_poll_s", 2.0, "at least 5, or 0"},
		{"trend_recovery_h", 169.0, "from 1 to 168"},
		{"host", "10.0.0.5", "device_instance must say which"},
	} {
		if _, err := ParseGatewayConfig(map[string]interface{}{bad.key: bad.value}); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("%s %v: %v, want %q", bad.key, bad.value, err, bad.want)
		}
	}
}

// A tag's unit is at most 32 characters.
func TestUnitSymbols(t *testing.T) {
	for u, name := range unitNames {
		if s := UnitSymbol(u); len(s) > 32 {
			t.Errorf("%s needs a symbol: %q is too long", name, s)
		}
	}
	if s := UnitSymbol(95); s != "" {
		t.Errorf("no-units: %q", s)
	}
}
