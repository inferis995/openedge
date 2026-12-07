package snmp

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

func TestParseGatewayConfig(t *testing.T) {
	c, err := ParseGatewayConfig(map[string]interface{}{"host": "10.0.0.5"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 161 || c.Version != gosnmp.Version2c || c.Community != "public" || c.WriteCommunity != "public" ||
		c.TrapPort != 0 || len(c.TrapRules) != len(StandardTrapRules()) || c.TrapSources[0] != "10.0.0.5" {
		t.Errorf("defaults: %+v", c)
	}
	c, err = ParseGatewayConfig(map[string]interface{}{"ip": "ups1", "version": "3", "username": "ops",
		"auth_protocol": "sha-256", "auth_passphrase": "authpass1", "priv_protocol": "AES", "priv_passphrase": "privpass1",
		"trap_port": float64(1162), "trap_alarms": []interface{}{map[string]interface{}{"name": "door", "raise": "1.3.6.1.4.1.9.0.1",
			"clear": "1.3.6.1.4.1.9.0.2", "severity": "critical"}}})
	if err != nil {
		t.Fatal(err)
	}
	if c.SecurityLevel != gosnmp.AuthPriv || c.AuthProtocol != gosnmp.SHA256 || c.PrivProtocol != gosnmp.AES ||
		c.TrapPort != 1162 || c.TrapRules[0].Name != "door" || c.TrapRules[0].Raise != ".1.3.6.1.4.1.9.0.1" {
		t.Errorf("v3: %+v", c)
	}
	for _, bad := range []map[string]interface{}{
		{},
		{"host": "a", "version": "4"},
		{"host": "a", "version": "3"},
		{"host": "a", "version": "3", "username": "u", "auth_passphrase": "short"},
		{"host": "a", "version": "3", "username": "u", "auth_protocol": "SHA3", "auth_passphrase": "longenough"},
		{"host": "a", "trap_port": float64(162)},
		{"host": "a", "trap_alarms": []interface{}{map[string]interface{}{"name": "x", "raise": "nope"}}},
		{"host": "a", "max_oids": float64(0)},
	} {
		if _, err := ParseGatewayConfig(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestParsePointRef(t *testing.T) {
	r, err := ParsePointRef("1.3.6.1.2.1.33.1.2.5.0*0.1")
	if err != nil || r.OID != ".1.3.6.1.2.1.33.1.2.5.0" || r.Factor != 0.1 || r.Code() != "1.3.6.1.2.1.33.1.2.5.0*0.1" {
		t.Errorf("%+v %v", r, err)
	}
	r, err = ParsePointRef(" .1.3.6.1.4.1.318.1.1.4.4.2.1.3.1 :int")
	if err != nil || r.SetType != "int" || r.Factor != 1 {
		t.Errorf("%+v %v", r, err)
	}
	r, err = ParsePointRef("trap:linkDown/3")
	if err != nil || r.Trap != "linkDown/3" || r.Code() != "trap:linkDown/3" {
		t.Errorf("%+v %v", r, err)
	}
	for _, bad := range []string{"", "abc", "1", "1.3.6.1*0", "1.3.6.1:float", "4.1.2", "trap:"} {
		if _, err := ParsePointRef(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestValue(t *testing.T) {
	ref := PointRef{OID: ".1", Factor: 0.1}
	v, err := Value(gosnmp.SnmpPDU{Type: gosnmp.Integer, Value: 2304}, ref, "REAL")
	if err != nil || v != 230.4 {
		t.Errorf("%v %v", v, err)
	}
	v, _ = Value(gosnmp.SnmpPDU{Type: gosnmp.Gauge32, Value: uint(1)}, PointRef{Factor: 1}, "BOOL")
	if v != true {
		t.Errorf("TruthValue 1: %v", v)
	}
	v, _ = Value(gosnmp.SnmpPDU{Type: gosnmp.Integer, Value: 2}, PointRef{Factor: 1}, "BOOL")
	if v != false {
		t.Errorf("TruthValue 2: %v", v)
	}
	v, _ = Value(gosnmp.SnmpPDU{Type: gosnmp.OctetString, Value: []byte(" 49.9 ")}, PointRef{Factor: 1}, "REAL")
	if v != 49.9 {
		t.Errorf("text number: %v", v)
	}
	v, _ = Value(gosnmp.SnmpPDU{Type: gosnmp.Counter64, Value: uint64(1) << 40}, PointRef{Factor: 1}, "REAL")
	if v != float64(uint64(1)<<40) {
		t.Errorf("counter64: %v", v)
	}
	v, _ = Value(gosnmp.SnmpPDU{Type: gosnmp.OctetString, Value: []byte{0, 0x1b, 0x2c}}, PointRef{Factor: 1}, "STRING")
	if v != "00:1B:2C" {
		t.Errorf("binary: %v", v)
	}
	if _, err := Value(gosnmp.SnmpPDU{Type: gosnmp.NoSuchInstance}, ref, "REAL"); err != ErrNoSuchObject {
		t.Errorf("no such instance: %v", err)
	}
	if _, err := Value(gosnmp.SnmpPDU{Type: gosnmp.OctetString, Value: []byte("on")}, ref, "REAL"); err == nil {
		t.Error("text as a number accepted")
	}
}

func TestSetPDU(t *testing.T) {
	p, err := SetPDU(PointRef{OID: ".1.2", Factor: 0.1}, "REAL", 230.4)
	if err != nil || p.Type != gosnmp.Integer || p.Value != 2304 {
		t.Errorf("%+v %v", p, err)
	}
	p, _ = SetPDU(PointRef{OID: ".1.2", Factor: 1}, "BOOL", false)
	if p.Value != 2 {
		t.Errorf("TruthValue false: %+v", p)
	}
	p, _ = SetPDU(PointRef{OID: ".1.2", Factor: 1, SetType: "bool01"}, "BOOL", false)
	if p.Value != 0 {
		t.Errorf("bool01 false: %+v", p)
	}
	p, _ = SetPDU(PointRef{OID: ".1.2", Factor: 1}, "STRING", "UPS-1")
	if p.Type != gosnmp.OctetString || p.Value != "UPS-1" {
		t.Errorf("string: %+v", p)
	}
	if _, err := SetPDU(PointRef{OID: ".1.2", Factor: 1, SetType: "uint"}, "DINT", -1); err == nil {
		t.Error("negative gauge accepted")
	}
	if _, err := SetPDU(PointRef{Trap: "x", Factor: 1}, "BOOL", true); err == nil {
		t.Error("trap point written")
	}
}

func TestLookupAndSensors(t *testing.T) {
	if n := NameOf(".1.3.6.1.2.1.33.1.4.4.1.2.1"); n != "upsOutputVoltage.1" {
		t.Errorf("%q", n)
	}
	if n := NameOf(".1.3.6.1.2.1.1.3.0"); n != "sysUpTime.0" {
		t.Errorf("%q", n)
	}
	if n := NameOf(".1.3.6.1.4.1.9.9"); n != "" {
		t.Errorf("%q", n)
	}
	if f := SensorFactor(9, 1); f != 0.1 {
		t.Errorf("units, precision 1: %v", f)
	}
	if f := SensorFactor(8, 0); f != 0.001 {
		t.Errorf("milli: %v", f)
	}
	if u, dt := SensorUnit(8); u != "°C" || dt != "REAL" {
		t.Errorf("%s %s", u, dt)
	}
}

func TestTraps(t *testing.T) {
	rules := StandardTrapRules()
	v1 := &gosnmp.SnmpPacket{Version: gosnmp.Version1, SnmpTrap: gosnmp.SnmpTrap{GenericTrap: 2}, Variables: []gosnmp.SnmpPDU{
		{Name: ".1.3.6.1.2.1.2.2.1.1.3", Type: gosnmp.Integer, Value: 3}}}
	tr := ParseTrap(v1)
	if tr.OID != OIDLinkDown || tr.Name != "linkDown" {
		t.Fatalf("%+v", tr)
	}
	a, ok := Match(rules, &tr)
	if !ok || !a.Raise || a.Event || a.Key() != "linkDown/3" {
		t.Errorf("%+v", a)
	}
	up := ParseTrap(&gosnmp.SnmpPacket{Version: gosnmp.Version2c, Variables: []gosnmp.SnmpPDU{
		{Name: ".1.3.6.1.2.1.1.3.0", Type: gosnmp.TimeTicks, Value: uint32(5)},
		{Name: ".1.3.6.1.6.3.1.1.4.1.0", Type: gosnmp.ObjectIdentifier, Value: ".1.3.6.1.6.3.1.1.5.4"},
		{Name: ".1.3.6.1.2.1.2.2.1.1.3", Type: gosnmp.Integer, Value: 3}}})
	a, ok = Match(rules, &up)
	if !ok || a.Raise || a.Key() != "linkDown/3" || len(up.Varbinds) != 1 || up.Varbinds[0].Name != "ifIndex.3" {
		t.Errorf("%+v %+v", a, up)
	}
}

func TestUPSTraps(t *testing.T) {
	rules := StandardTrapRules()
	ups := ParseTrap(&gosnmp.SnmpPacket{Version: gosnmp.Version2c, PDUType: gosnmp.InformRequest, Variables: []gosnmp.SnmpPDU{
		{Name: ".1.3.6.1.6.3.1.1.4.1.0", Type: gosnmp.ObjectIdentifier, Value: ".1.3.6.1.2.1.33.2.3"},
		{Name: ".1.3.6.1.2.1.33.1.6.2.1.2.7", Type: gosnmp.ObjectIdentifier, Value: ".1.3.6.1.2.1.33.1.6.3.3"}}})
	a, ok := Match(rules, &ups)
	if !ok || !ups.Inform || a.Key() != "upsAlarm/upsAlarmLowBattery" || a.Severity != "critical" {
		t.Errorf("%+v", a)
	}
	ent := ParseTrap(&gosnmp.SnmpPacket{Version: gosnmp.Version1, SnmpTrap: gosnmp.SnmpTrap{GenericTrap: 6, SpecificTrap: 4, Enterprise: "1.3.6.1.4.1.318"}})
	if ent.OID != ".1.3.6.1.4.1.318.0.4" {
		t.Errorf("enterprise: %s", ent.OID)
	}
	if _, ok := Match(rules, &ent); ok {
		t.Error("an unknown trap matched")
	}
	cold := ParseTrap(&gosnmp.SnmpPacket{Version: gosnmp.Version1, SnmpTrap: gosnmp.SnmpTrap{GenericTrap: 0}})
	a, _ = Match(rules, &cold)
	if !a.Event || a.Key() != "coldStart" || a.Severity != "info" {
		t.Errorf("%+v", a)
	}
}

func TestTrapSources(t *testing.T) {
	c := GatewayConfig{TrapSources: []string{"10.1.0.0/16", "192.168.1.9"}}
	for ip, want := range map[string]bool{"10.1.2.3": true, "192.168.1.9": true, "192.168.1.10": false} {
		if got := c.TrapSourceAllowed(net.ParseIP(ip)); got != want {
			t.Errorf("%s: %v", ip, got)
		}
	}
}

// A trap sent to the listener reaches the handler; one with another
// community does not.
func TestTrapListener(t *testing.T) {
	cfg, err := ParseGatewayConfig(map[string]interface{}{"host": "127.0.0.1", "trap_port": float64(1162), "trap_community": "traps"})
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan Trap, 4)
	tl := NewTrapListener(&cfg, "", "[TEST]", func(p *gosnmp.SnmpPacket, _ *net.UDPAddr) { got <- ParseTrap(p) })
	l, err := (&net.ListenConfig{}).ListenPacket(context.Background(), "udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.LocalAddr().String()
	_ = l.Close()
	go func() { _ = tl.Listen(addr) }()
	defer tl.Close()
	select {
	case <-tl.Listening():
	case <-time.After(3 * time.Second):
		t.Fatal("not listening")
	}
	host, port, _ := net.SplitHostPort(addr)
	send := func(community string) {
		var p uint16
		for _, c := range port {
			p = p*10 + uint16(c-'0')
		}
		g := &gosnmp.GoSNMP{Target: host, Port: p, Version: gosnmp.Version2c, Community: community, Timeout: time.Second}
		if err := g.Connect(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = g.Conn.Close() }()
		_, err := g.SendTrap(gosnmp.SnmpTrap{Variables: []gosnmp.SnmpPDU{
			{Name: ".1.3.6.1.6.3.1.1.4.1.0", Type: gosnmp.ObjectIdentifier, Value: ".1.3.6.1.6.3.1.1.5.3"},
			{Name: ".1.3.6.1.2.1.2.2.1.1.2", Type: gosnmp.Integer, Value: 2}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	send("wrong")
	send("traps")
	select {
	case tr := <-got:
		if tr.OID != OIDLinkDown || !strings.HasPrefix(tr.Varbinds[0].OID, "1.3.6.1.2.1.2.2.1.1") {
			t.Errorf("%+v", tr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no trap")
	}
	select {
	case tr := <-got:
		t.Errorf("a second trap passed: %+v", tr)
	case <-time.After(300 * time.Millisecond):
	}
}
