package snmp

import (
	"errors"
	"math"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/gosnmp/gosnmp"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

//nolint:gocyclo // one setting after the other
func TestParseGatewayConfig(t *testing.T) {
	c, err := ParseGatewayConfig(map[string]interface{}{"host": "10.0.0.5"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Address() != "10.0.0.5:161" || c.Version != gosnmp.Version2c || c.Community != "public" || c.WriteCommunity != "public" ||
		c.TrapPort != 0 || c.TrapCommunity != "public" || len(c.TrapRules) != len(standardTrapRules) || c.TrapSources[0] != "10.0.0.5" {
		t.Errorf("defaults: %+v", c)
	}
	c, err = ParseGatewayConfig(map[string]interface{}{"host": "ups1", "version": float64(3), "username": "ops",
		"auth_protocol": "sha-256", "auth_passphrase": "authpass1", "priv_protocol": "AES", "priv_passphrase": "privpass1",
		"trap_port": float64(1162), "trap_sources": "10.1.0.0/16, ups2", "trap_alarms": []interface{}{map[string]interface{}{
			"name": "door", "raise": "1.3.6.1.4.1.9.0.1", "clear": "1.3.6.1.4.1.9.0.2", "severity": "critical"}}})
	if err != nil {
		t.Fatal(err)
	}
	if c.SecurityLevel != gosnmp.AuthPriv || c.AuthProtocol != gosnmp.SHA256 || c.PrivProtocol != gosnmp.AES || c.TrapPort != 1162 ||
		c.TrapCommunity != "" || len(c.TrapSources) != 2 || c.TrapRules[0].Name != "door" || c.TrapRules[0].Raise != ".1.3.6.1.4.1.9.0.1" {
		t.Errorf("v3: %+v", c)
	}
	rule := func(m map[string]interface{}) map[string]interface{} {
		return map[string]interface{}{"trap_alarms": []interface{}{m}}
	}
	v3 := func(more ...string) map[string]interface{} {
		m := map[string]interface{}{"version": "3", "username": "u"}
		for i := 0; i < len(more); i += 2 {
			m[more[i]] = more[i+1]
		}
		return m
	}
	for _, bad := range []struct {
		says     string
		settings map[string]interface{}
	}{
		{"host", map[string]interface{}{"host": ""}},
		{"version is 1, 2c or 3", map[string]interface{}{"version": "4"}},
		{"username", map[string]interface{}{"version": "3"}},
		{"auth_passphrase has at least 8", v3("auth_passphrase", "short")},
		{"auth_protocol", v3("auth_protocol", "SHA3", "auth_passphrase", "longenough")},
		{"priv_protocol", v3("priv_protocol", "3DES")},
		{"security_level", v3("security_level", "high")},
		{"priv_passphrase", v3("security_level", "authPriv", "auth_passphrase", "longenough")},
		{"1162", map[string]interface{}{"trap_port": float64(162)}},
		{"trap_sources", map[string]interface{}{"trap_sources": []interface{}{"10.0.0.0/40"}}},
		{"raise", rule(map[string]interface{}{"name": "x", "raise": "nope"})},
		{"raise", rule(map[string]interface{}{"name": "x"})},
		{"one word", rule(map[string]interface{}{"name": "door open", "raise": "1.3.6"})},
		{"severity", rule(map[string]interface{}{"name": "x", "raise": "1.3.6", "severity": "high"})},
		{"instance_from", rule(map[string]interface{}{"name": "x", "raise": "1.3.6", "instance_from": "oid"})},
		{"max_oids", map[string]interface{}{"max_oids": float64(0)}},
	} {
		if bad.settings["host"] == nil {
			bad.settings["host"] = "10.0.0.5"
		}
		if _, err := ParseGatewayConfig(bad.settings); err == nil || !strings.Contains(err.Error(), bad.says) {
			t.Errorf("%v: %v; the message must say %q", bad.settings, err, bad.says)
		}
	}
}

func dataType(t *testing.T, name string) models.DataType {
	t.Helper()
	dt, ok := models.ParseDataType(name)
	if !ok {
		t.Fatal(name)
	}
	return dt
}

func TestCheckAddress(t *testing.T) {
	for _, good := range []struct{ address, dataType, code string }{
		{"1.3.6.1.2.1.33.1.2.5.0*0.1", "REAL", "1.3.6.1.2.1.33.1.2.5.0*0.1"},
		{" .1.3.6.1.4.1.318.1.1.4.4.2.1.3.1 :uint", "DINT", "1.3.6.1.4.1.318.1.1.4.4.2.1.3.1:uint"},
		{"1.3.6.1.2.1.2.2.1.8.2", "BOOL", "1.3.6.1.2.1.2.2.1.8.2"},
		{"1.3.6.1.4.1.9.1.0:bool01", "BOOL", "1.3.6.1.4.1.9.1.0:bool01"},
		{"1.3.6.1.4.1.9.4294967295", "STRING", "1.3.6.1.4.1.9.4294967295"},
		{"trap:linkDown/3", "BOOL", "trap:linkDown/3"},
	} {
		if err := CheckAddress(good.address, dataType(t, good.dataType)); err != nil {
			t.Errorf("%s as %s: %v", good.address, good.dataType, err)
		}
		if r, _ := ParsePointRef(good.address); r.Code() != good.code {
			t.Errorf("%s is written back as %s", good.address, r.Code())
		}
	}
	for _, bad := range []struct{ address, dataType, says string }{
		{"", "REAL", "write the OID"},
		{"sysUpTime", "REAL", "write the OID"},
		{"1", "REAL", "not an OID"},
		{"1.3.6..1", "REAL", "not an OID"},
		{"4.1.2", "REAL", "not an OID"},
		{"1.40.1", "REAL", "not an OID"},
		{"1.3.6.1.4294967296", "REAL", "not an OID"},
		{"1.3.6.1.4.1.9.1.0*0", "REAL", "not a factor"},
		{"1.3.6.1.4.1.9.1.0:float", "REAL", ":int, :uint"},
		{"1.3.6.1.2.1.1.3", "REAL", "add .0"},
		{"1.3.6.1.2.1.2.2.1.10", "UDINT", "add the row"},
		{"1.3.6.1.4.1.9.1.0*0.1", "BOOL", "no factor"},
		{"1.3.6.1.4.1.9.1.0:int", "BOOL", ":bool01"},
		{"1.3.6.1.4.1.9.1.0:bool01", "DINT", "a BOOL"},
		{"1.3.6.1.4.1.9.1.0:int", "STRING", "STRING"},
		{"trap:", "BOOL", "trap:rule"},
		{"trap:linkDown/3", "DINT", "a BOOL"},
	} {
		if err := CheckAddress(bad.address, dataType(t, bad.dataType)); err == nil || !strings.Contains(err.Error(), bad.says) {
			t.Errorf("%q as %s: %v; the message must say %q", bad.address, bad.dataType, err, bad.says)
		}
	}
}

// What a tag is, as the runtime takes it (models.Coerce), for each type of
// object.
func TestValue(t *testing.T) {
	text := func(s string) interface{} { return []byte(s) }
	for _, c := range []struct {
		pdu      gosnmp.Asn1BER
		value    interface{}
		factor   float64
		dataType string
		want     interface{}
	}{
		{gosnmp.Integer, -40, 1, "INT", int64(-40)},
		{gosnmp.Integer, 2304, 0.1, "REAL", 230.4},
		{gosnmp.Integer, 2304, 0.1, "STRING", "230.4"},
		{gosnmp.Integer, 230, 10, "DINT", int64(2300)},
		{gosnmp.Counter32, uint(math.MaxUint32), 1, "UDINT", int64(math.MaxUint32)},
		{gosnmp.Counter64, uint64(math.MaxUint64 - 1), 1, "ULINT", uint64(math.MaxUint64 - 1)},
		{gosnmp.Counter64, uint64(9007199254740993), 1, "LINT", int64(9007199254740993)},
		{gosnmp.Counter64, uint64(9007199254740993), 1, "STRING", "9007199254740993"},
		{gosnmp.Counter64, uint64(9007199254740993), 8, "ULINT", uint64(72057594037927944)},
		{gosnmp.TimeTicks, uint32(12345), 0.01, "REAL", 123.45},
		{gosnmp.OpaqueFloat, float32(21.3), 1, "REAL", 21.3},
		{gosnmp.OpaqueDouble, 21.3, 10, "LREAL", 213.0},
		{gosnmp.OctetString, text(" 49.9 "), 1, "REAL", 49.9},
		{gosnmp.OctetString, text("499"), 0.1, "REAL", 49.9},
		{gosnmp.OctetString, text("9007199254740993"), 1, "LINT", int64(9007199254740993)},
		{gosnmp.OctetString, text("UPS-1\x00"), 1, "STRING", "UPS-1"},
		{gosnmp.OctetString, text("\x00\x1b\x2c"), 1, "STRING", "00:1B:2C"},
		{gosnmp.OctetString, text("on"), 1, "BOOL", true},
		{gosnmp.Integer, 1, 1, "BOOL", true},
		{gosnmp.Integer, 2, 1, "BOOL", false},
		{gosnmp.ObjectIdentifier, ".1.3.6.1.4.1.9", 1, "STRING", "1.3.6.1.4.1.9"},
		{gosnmp.IPAddress, "10.0.0.5", 1, "STRING", "10.0.0.5"},
	} {
		dt := dataType(t, c.dataType)
		got, err := Value(&gosnmp.SnmpPDU{Type: c.pdu, Value: c.value}, PointRef{Factor: c.factor}, dt)
		if err == nil {
			got, err = models.Coerce(got, dt)
		}
		if err != nil || got != c.want {
			t.Errorf("%s %v times %v as %s: %v (%T) %v; want %v (%T)", TypeName(c.pdu), c.value, c.factor, c.dataType, got, got, err, c.want, c.want)
		}
	}
	one := PointRef{Factor: 1}
	if _, err := Value(&gosnmp.SnmpPDU{Type: gosnmp.NoSuchInstance}, one, dataType(t, "REAL")); !errors.Is(err, ErrNoSuchObject) {
		t.Errorf("no such instance: %v", err)
	}
	for _, v := range []gosnmp.SnmpPDU{{Type: gosnmp.OctetString, Value: []byte("on")}, {Type: gosnmp.IPAddress, Value: "10.0.0.5"},
		{Type: gosnmp.OpaqueFloat, Value: float32(math.NaN())}, {Type: gosnmp.Null}} {
		got, err := Value(&v, one, dataType(t, "REAL"))
		if err == nil {
			got, err = models.Coerce(got, dataType(t, "REAL"))
		}
		if err == nil {
			t.Errorf("%v became %v", v.Value, got)
		}
	}
}

func TestEncode(t *testing.T) {
	number, text := gosnmp.SnmpPDU{Type: gosnmp.Integer, Value: 5}, gosnmp.SnmpPDU{Type: gosnmp.OctetString, Value: []byte("a")}
	unsigned := gosnmp.SnmpPDU{Type: gosnmp.Gauge32, Value: uint(5)}
	bytes := gosnmp.SnmpPDU{Type: gosnmp.OctetString, Value: []byte{0, 1}}
	for _, c := range []struct {
		address, dataType string
		now               gosnmp.SnmpPDU
		value             interface{}
		want              interface{} // nil: refused
	}{
		{"1.2.0*0.1", "REAL", number, 230.4, 2304},
		{"1.2.0*0.1", "REAL", number, 230.47, nil},
		{"1.2.0", "REAL", number, 230.5, nil},
		{"1.2.0", "DINT", number, int64(-7), -7},
		{"1.2.0", "LINT", number, int64(1) << 31, nil},
		{"1.2.0", "DINT", unsigned, int64(-1), nil},
		{"1.2.0", "UDINT", unsigned, int64(math.MaxUint32), uint32(math.MaxUint32)},
		{"1.2.0:uint", "DINT", gosnmp.SnmpPDU{}, int64(7), uint32(7)},
		{"1.2.0", "BOOL", number, true, 1},
		{"1.2.0", "BOOL", number, false, 2},
		{"1.2.0:bool01", "BOOL", number, false, 0},
		{"1.2.0", "BOOL", text, true, nil},
		{"1.2.0", "STRING", text, "UPS-1", "UPS-1"},
		{"1.2.0", "STRING", number, "12", 12},
		{"1.2.0", "STRING", number, "twelve", nil},
		{"1.2.0*0.1", "REAL", text, 49.9, "499"},
		{"1.2.0", "STRING", gosnmp.SnmpPDU{Type: gosnmp.IPAddress, Value: "10.0.0.1"}, "10.0.0.5", "10.0.0.5"},
		{"1.2.0", "STRING", bytes, "00:1b", string([]byte{0, 0x1b})},
		{"1.2.0", "STRING", bytes, "hello", nil},
		{"1.2.0", "REAL", gosnmp.SnmpPDU{Type: gosnmp.OpaqueFloat, Value: float32(1)}, 1.5, float32(1.5)},
		{"1.2.0", "ULINT", gosnmp.SnmpPDU{Type: gosnmp.Counter64, Value: uint64(1)}, int64(1), nil},
	} {
		r, err := ParsePointRef(c.address)
		if err != nil {
			t.Fatal(err)
		}
		got, err := r.encode(dataType(t, c.dataType), &c.now, c.value)
		if b, ok := got.Value.([]byte); ok {
			got.Value = string(b)
		}
		if (err != nil) != (c.want == nil) || (err == nil && got.Value != c.want) {
			t.Errorf("%v to %s, a %s: %v (%T) %v; want %v", c.value, c.address, TypeName(c.now.Type), got.Value, got.Value, err, c.want)
		}
	}
}

func TestLookup(t *testing.T) {
	for oid, want := range map[string]string{".1.3.6.1.2.1.33.1.4.4.1.2.1": "upsOutputVoltage.1", ".1.3.6.1.2.1.1.3.0": "sysUpTime.0",
		".1.3.6.1.2.1.31.1.1.1.6.3": "ifHCInOctets.3", ".1.3.6.1.4.1.9.9": ""} {
		if got := NameOf(oid); got != want {
			t.Errorf("%s is %q", oid, got)
		}
	}
	if o, _, _ := Lookup(".1.3.6.1.2.1.33.1.4.1.0"); o.Labels["5"] != "battery" {
		t.Errorf("upsOutputSource: %v", o.Labels)
	}
	if f := SensorFactor(9, 1); f != 0.1 {
		t.Errorf("units, precision 1: %v", f)
	}
	if f := SensorFactor(8, 0); f != 0.001 {
		t.Errorf("milli: %v", f)
	}
	if !Before("1.3.6.1.9.1", "1.3.6.1.10.1") || Before("1.3.6.1", "1.3.6") {
		t.Error("the OIDs are ordered number by number")
	}
}

func TestMatch(t *testing.T) {
	variable := func(oid string, t gosnmp.Asn1BER, v interface{}) gosnmp.SnmpPDU {
		return gosnmp.SnmpPDU{Name: oid, Type: t, Value: v}
	}
	v1 := func(enterprise string, generic, specific int, vars ...gosnmp.SnmpPDU) *gosnmp.SnmpPacket {
		return &gosnmp.SnmpPacket{Version: gosnmp.Version1, Variables: vars,
			SnmpTrap: gosnmp.SnmpTrap{Enterprise: enterprise, GenericTrap: generic, SpecificTrap: specific}}
	}
	v2 := func(oid string, vars ...gosnmp.SnmpPDU) *gosnmp.SnmpPacket {
		return &gosnmp.SnmpPacket{Version: gosnmp.Version2c, PDUType: gosnmp.SNMPv2Trap, Variables: append([]gosnmp.SnmpPDU{
			variable(sysUpTime, gosnmp.TimeTicks, uint32(5)), variable(oidSnmpTrapOID, gosnmp.ObjectIdentifier, oid)}, vars...)}
	}
	port := variable(".1.3.6.1.2.1.2.2.1.1.3", gosnmp.Integer, 3)
	lowBattery := variable(".1.3.6.1.2.1.33.1.6.2.1.2.7", gosnmp.ObjectIdentifier, ".1.3.6.1.2.1.33.1.6.3.3")
	own := []TrapRule{{Name: "door", Raise: ".1.3.6.1.4.1.9.0.1", Clear: ".1.3.6.1.4.1.9.0.2", InstanceOID: ".1.3.6.1.4.1.9.5", ByIndex: true,
		Severity: "critical", Message: "Door open"},
		{Name: "zone", Raise: ".1.3.6.1.4.1.9.0.3", InstanceOID: ".1.3.6.1.4.1.9.6", Severity: "info", Message: "Zone"}}
	rules := slices.Concat(own, standardTrapRules)
	for _, c := range []struct {
		name   string
		packet *gosnmp.SnmpPacket
		want   TrapAction
	}{
		{"v1 linkDown", v1(".1.3.6.1.4.1.9", 2, 0, port), TrapAction{"linkDown/3", true, false, "warning", "Link down: 3"}},
		{"v2c linkUp", v2(".1.3.6.1.6.3.1.1.5.4", port), TrapAction{"linkDown/3", false, false, "warning", "Link down: 3"}},
		{"v1 coldStart", v1(".1.3.6.1.4.1.9", 0, 0), TrapAction{"coldStart", true, true, "info", "Agent restarted (cold start)"}},
		{"an alarm of the UPS", v2(".1.3.6.1.2.1.33.2.3", lowBattery),
			TrapAction{"upsAlarm/upsAlarmLowBattery", true, false, "critical", "UPS alarm: upsAlarmLowBattery"}},
		{"v1 of an SMIv2 MIB", v1(".1.3.6.1.2.1.33.2", 6, 1), TrapAction{"upsOnBattery", true, true, "warning", "UPS on battery"}},
		{"the instance in the index", v1("1.3.6.1.4.1.9", 6, 1, variable("1.3.6.1.4.1.9.5.12", gosnmp.Integer, 1)),
			TrapAction{"door/12", true, false, "critical", "Door open: 12"}},
		{"the instance in the value", v2(".1.3.6.1.4.1.9.0.3", variable(".1.3.6.1.4.1.9.6.0", gosnmp.OctetString, []byte("North wing / 2"))),
			TrapAction{"zone/North-wing-2", true, true, "info", "Zone: North-wing-2"}},
		{"one without a rule", v1(".1.3.6.1.4.1.318", 6, 4), TrapAction{}},
	} {
		trap := parseTrap(c.packet)
		if got, ok := Match(rules, &trap); got != c.want || ok != (c.want.Key != "") {
			t.Errorf("%s (%s): %+v, want %+v", c.name, trap.OID, got, c.want)
		}
	}
	if trap := parseTrap(v2(".1.3.6.1.6.3.1.1.5.3", port)); trap.Name != "linkDown" || len(trap.Varbinds) != 1 ||
		trap.Varbinds[0] != (TrapVarbind{"1.3.6.1.2.1.2.2.1.1.3", "ifIndex.3", "INTEGER", "3"}) {
		t.Errorf("%+v", trap)
	}
}

func TestTrapSources(t *testing.T) {
	c, err := ParseGatewayConfig(map[string]interface{}{"host": "10.0.0.5",
		"trap_sources": []interface{}{"10.1.0.0/16", "192.168.1.9", "localhost"}})
	if err != nil {
		t.Fatal(err)
	}
	r := &Receiver{cfg: &c}
	for from, want := range map[string]bool{"10.1.2.3": true, "192.168.1.9": true, "127.0.0.1": true, "192.168.1.10": false} {
		if got := r.allowed(t.Context(), netip.MustParseAddr(from)); got != want {
			t.Errorf("%s: %v", from, got)
		}
	}
}
