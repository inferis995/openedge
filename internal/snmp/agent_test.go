package snmp

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/ralph/industrial-edge-middleware/internal/snmp/snmptest"
)

func client(t *testing.T, settings map[string]interface{}) *Client {
	t.Helper()
	cfg, err := ParseGatewayConfig(settings)
	if err != nil {
		t.Fatal(err)
	}
	c := NewClient(&cfg)
	t.Cleanup(c.Close)
	return c
}

func refs(t *testing.T, addresses ...string) []PointRef {
	t.Helper()
	out := make([]PointRef, len(addresses))
	for i, a := range addresses {
		var err error
		if out[i], err = ParsePointRef(a); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// read is one point now.
func read(t *testing.T, c *Client, address, dt string) (interface{}, error) {
	t.Helper()
	r := refs(t, address)
	a, err := c.Read(t.Context(), c.Plan(r))
	if err != nil {
		return nil, err
	}
	return a.Value(r[0], dataType(t, dt))
}

//nolint:gocyclo // one check after the other
func TestAgainstPysnmp(t *testing.T) {
	agent := snmptest.Start(t)
	for name, settings := range map[string]map[string]interface{}{
		"v1": {"version": "1", "write_community": "private"}, "v2c": {"write_community": "private"},
		"v3 authPriv": snmptest.User(), "v3 authNoPriv": snmptest.ReadOnly(),
	} {
		t.Run(name, func(t *testing.T) {
			c := client(t, agent.Connection(settings))
			r := refs(t, "1.3.6.1.2.1.33.1.2.5.0*0.1", "1.3.6.1.2.1.33.1.9.99.0", "1.3.6.1.2.1.1.5.0", "1.3.6.1.2.1.2.2.1.10.1")
			p := c.Plan(r)
			for range 2 {
				a, err := c.Read(t.Context(), p)
				if err != nil {
					t.Fatal(err)
				}
				if v, err := a.Value(r[0], dataType(t, "REAL")); v != 272.4 || err != nil {
					t.Errorf("the battery is at %v V, %v", v, err)
				}
				if _, err := a.Value(r[1], dataType(t, "REAL")); !errors.Is(err, ErrNoSuchObject) {
					t.Errorf("an object that does not exist: %v", err)
				}
				if v, err := a.Value(r[2], dataType(t, "STRING")); v != "UPS-QE1" || err != nil {
					t.Errorf("the name is %v, %v", v, err)
				}
				if v, err := a.Value(r[3], dataType(t, "UDINT")); v != int64(123456789) || err != nil {
					t.Errorf("the counter is %v, %v", v, err)
				}
			}
			var found []string
			walk := func(root string) error {
				found = nil
				return c.Walk(t.Context(), root, func(v gosnmp.SnmpPDU) error { found = append(found, v.Name); return nil })
			}
			if err := walk(".1.3.6.1.2.1.33.1"); err != nil || len(found) != 22 || !slices.IsSortedFunc(found, func(a, b string) int {
				if Before(a, b) {
					return -1
				}
				return 1
			}) {
				t.Errorf("the walk found %d objects, %v: %v", len(found), err, found)
			}
			if err := walk(".1.3.6.1.2.1.1.5.0"); err != nil || len(found) != 1 {
				t.Errorf("the walk of an object found %v, %v", found, err)
			}

			lowBattery := refs(t, "1.3.6.1.2.1.33.1.9.7.0")[0]
			err := c.Write(t.Context(), lowBattery, dataType(t, "DINT"), int64(8))
			if name == "v3 authNoPriv" {
				if err == nil || !strings.Contains(err.Error(), "does not let us write") {
					t.Errorf("the user that only reads writes: %v", err)
				}
				return
			}
			if name == "v1" { // the simulator compares the types of two versions
				if err == nil || !strings.Contains(err.Error(), "does not take this value") {
					t.Errorf("a refused write: %v", err)
				}
				return
			}
			if v, _ := read(t, c, "1.3.6.1.2.1.33.1.9.7.0", "DINT"); err != nil || v != int64(8) {
				t.Errorf("written: %v, and it is %v", err, v)
			}
			agent.Set("1.3.6.1.2.1.33.1.9.7.0", 5)
			for address, says := range map[string]string{"1.3.6.1.2.1.33.1.2.3.0": "read-only", "1.3.6.1.2.1.33.1.9.99.0": "no such object",
				"1.3.6.1.2.1.33.1.9.7.0:uint": "another type"} {
				err := c.Write(t.Context(), refs(t, address)[0], dataType(t, "DINT"), int64(8))
				if err == nil || !strings.Contains(err.Error(), says) {
					t.Errorf("writing %s: %v; the message must say %q", address, err, says)
				}
			}
		})
	}
}

// What a person reads when the agent does not take who asks.
func TestWhoIsRefused(t *testing.T) {
	agent := snmptest.Start(t)
	for _, c := range []struct {
		says     string
		settings map[string]interface{}
	}{
		{"does not know user", map[string]interface{}{"username": "nobody"}},
		{"auth_passphrase is wrong", map[string]interface{}{"auth_passphrase": "another-one"}},
		{"auth_protocol", map[string]interface{}{"auth_protocol": "MD5"}},
		{"priv_passphrase", map[string]interface{}{"priv_passphrase": "another-one"}},
		{"priv_protocol", map[string]interface{}{"username": "opsmd5", "auth_protocol": "MD5", "auth_passphrase": "md5-auth-2026"}},
		{"does not take the community", map[string]interface{}{"version": "2c", "community": "wrong"}},
	} {
		settings := agent.Connection(snmptest.User(), c.settings, map[string]interface{}{"retries": float64(0)})
		if _, err := read(t, client(t, settings), "1.3.6.1.2.1.1.5.0", "STRING"); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%v: %v; the message must say %q", c.settings, err, c.says)
		}
	}
	c := client(t, agent.Connection(map[string]interface{}{"write_community": "wrong", "retries": float64(0)}))
	if err := c.Write(t.Context(), refs(t, "1.3.6.1.2.1.33.1.9.7.0")[0], dataType(t, "DINT"), int64(8)); err == nil ||
		!strings.Contains(err.Error(), "write_community") {
		t.Errorf("a write with another community: %v", err)
	}
}

// An agent that restarts is found again by the next request: with the same
// engine started once more, and with another engine (a replaced card).
func TestEngineRestarts(t *testing.T) {
	agent := snmptest.Start(t)
	c := client(t, agent.Connection(snmptest.User()))
	for _, engine := range []string{"", snmptest.EngineID, "80004fb8054f746865724f6e65"} {
		if engine != "" {
			agent.Stop()
			agent.Run(engine)
		}
		if v, err := read(t, c, "1.3.6.1.2.1.1.5.0", "STRING"); v != "UPS-QE1" || err != nil {
			t.Fatalf("engine %q: %v, %v", engine, v, err)
		}
	}
}

// scripted is an agent that does what a test says.
func scripted(t *testing.T, answer func(ask *gosnmp.SnmpPacket) *gosnmp.SnmpPacket) (settings map[string]interface{}, requests *atomic.Int32) {
	t.Helper()
	conn, err := (&net.ListenConfig{}).ListenPacket(t.Context(), "udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	requests = &atomic.Int32{}
	go func() {
		buf := make([]byte, 65535)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			ask, err := (&gosnmp.GoSNMP{Version: gosnmp.Version2c}).SnmpDecodePacket(buf[:n])
			if err != nil {
				t.Errorf("a request that is not one: %v", err)
				return
			}
			requests.Add(1)
			if out := answer(ask); out != nil {
				out.Version, out.Community, out.PDUType, out.RequestID = ask.Version, ask.Community, gosnmp.GetResponse, ask.RequestID
				msg, err := out.MarshalMsg()
				if err != nil {
					t.Errorf("answering: %v", err)
				}
				_, _ = conn.WriteTo(msg, from)
			}
		}
	}()
	return map[string]interface{}{"host": "127.0.0.1", "port": float64(conn.LocalAddr().(*net.UDPAddr).Port), "timeout_ms": float64(300),
		"retries": float64(0)}, requests
}

func fives(ask *gosnmp.SnmpPacket) *gosnmp.SnmpPacket {
	out := &gosnmp.SnmpPacket{}
	for _, v := range ask.Variables {
		out.Variables = append(out.Variables, gosnmp.SnmpPDU{Name: v.Name, Type: gosnmp.Integer, Value: 5})
	}
	return out
}

func refuse(ask *gosnmp.SnmpPacket, status gosnmp.SNMPError, index int) *gosnmp.SnmpPacket {
	return &gosnmp.SnmpPacket{Error: status, ErrorIndex: uint8(index), Variables: ask.Variables}
}

// An object an agent does not have, or cannot give, does not take the others
// with it, and is not looked for again at every scan.
//
//nolint:gocyclo // one check after the other
func TestBadObjectSetApart(t *testing.T) {
	var fixed atomic.Bool
	settings, requests := scripted(t, func(ask *gosnmp.SnmpPacket) *gosnmp.SnmpPacket {
		for i, v := range ask.Variables {
			switch {
			case v.Name == ".1.3.6.7.0" && !fixed.Load():
				return refuse(ask, gosnmp.NoSuchName, i+1)
			case v.Name == ".1.3.6.12.0":
				return refuse(ask, gosnmp.GenErr, i+1)
			}
		}
		return fives(ask)
	})
	var addresses []string
	for _, n := range strings.Fields("1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20") {
		addresses = append(addresses, "1.3.6."+n+".0")
	}
	settings["version"], settings["max_oids"] = "1", float64(8)
	c := client(t, settings)
	r := refs(t, addresses...)
	p := c.Plan(r)
	for scan, most := range []int32{5, 3} {
		requests.Store(0)
		a, err := c.Read(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		for i := range r {
			v, err := a.Value(r[i], dataType(t, "INT"))
			switch i + 1 {
			case 7:
				if !errors.Is(err, ErrNoSuchObject) {
					t.Errorf("the object that is not there: %v, %v", v, err)
				}
			case 12:
				if err == nil || !strings.Contains(err.Error(), "GenErr") {
					t.Errorf("the object the agent cannot give: %v, %v", v, err)
				}
			default:
				if v != int64(5) || err != nil {
					t.Errorf("object %d: %v, %v", i+1, v, err)
				}
			}
		}
		if n := requests.Load(); n > most {
			t.Errorf("scan %d took %d requests, want at most %d", scan+1, n, most)
		}
	}
	// Once in a while it is asked for by itself, and goes back with the others.
	fixed.Store(true)
	for _, apart := range p.apart {
		apart.again = time.Now()
	}
	for range 2 {
		requests.Store(0)
		a, err := c.Read(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		if v, err := a.Value(r[6], dataType(t, "INT")); v != int64(5) || err != nil {
			t.Errorf("the object that is there now: %v, %v", v, err)
		}
	}
	if n := requests.Load(); n != 3 {
		t.Errorf("a scan takes %d requests, want 3", n)
	}
}

// An agent whose answers are small is asked for less at a time, and the size is
// found once.
func TestTooBig(t *testing.T) {
	settings, requests := scripted(t, func(ask *gosnmp.SnmpPacket) *gosnmp.SnmpPacket {
		if len(ask.Variables) > 3 || ask.MaxRepetitions > 3 {
			return refuse(ask, gosnmp.TooBig, 0)
		}
		if ask.PDUType == gosnmp.GetBulkRequest {
			return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: ".1.3.6.1.1", Type: gosnmp.Integer, Value: 1},
				{Name: ".1.3.7.1", Type: gosnmp.Integer, Value: 1}}}
		}
		return fives(ask)
	})
	c := client(t, settings)
	r := refs(t, "1.3.6.1.0", "1.3.6.2.0", "1.3.6.3.0", "1.3.6.4.0", "1.3.6.5.0", "1.3.6.6.0", "1.3.6.7.0", "1.3.6.8.0", "1.3.6.9.0", "1.3.6.10.0")
	p := c.Plan(r)
	for range 2 {
		requests.Store(0)
		a, err := c.Read(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		for i := range r {
			if v, err := a.Value(r[i], dataType(t, "INT")); v != int64(5) || err != nil {
				t.Errorf("%s: %v, %v", r[i].OID, v, err)
			}
		}
	}
	if n := requests.Load(); n != 4 {
		t.Errorf("the second scan took %d requests, want 4", n)
	}
	found := 0
	if err := c.Walk(t.Context(), ".1.3.6", func(gosnmp.SnmpPDU) error { found++; return nil }); err != nil || found != 1 {
		t.Errorf("the walk found %d objects, %v", found, err)
	}
}

// The simulator refuses every write of version 1.
func TestWriteOfVersion1(t *testing.T) {
	var held atomic.Value
	held.Store(gosnmp.SnmpPDU{Name: ".1.3.6.1.0", Type: gosnmp.Integer, Value: 5})
	settings, _ := scripted(t, func(ask *gosnmp.SnmpPacket) *gosnmp.SnmpPacket {
		if ask.PDUType == gosnmp.SetRequest && ask.Community == "private" {
			held.Store(ask.Variables[0])
		}
		return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{held.Load().(gosnmp.SnmpPDU)}}
	})
	settings["version"], settings["write_community"], settings["writes_enabled"] = "1", "private", true
	c := client(t, settings)
	r := refs(t, "1.3.6.1.0")
	if err := c.Write(t.Context(), r[0], dataType(t, "DINT"), int64(-8)); err != nil {
		t.Fatal(err)
	}
	a, err := c.Read(t.Context(), c.Plan(r))
	if err != nil {
		t.Fatal(err)
	}
	if v, err := a.Value(r[0], dataType(t, "DINT")); v != int64(-8) || err != nil {
		t.Errorf("the object is %v, %v", v, err)
	}
}

// A walk that is refused halfway, or goes round in circles, says so.
// A command that got no answer may have arrived: it is not given twice, while
// a reading is asked for again.
func TestWriteGivenOnce(t *testing.T) {
	settings, requests := scripted(t, func(*gosnmp.SnmpPacket) *gosnmp.SnmpPacket { return nil })
	settings["timeout_ms"], settings["retries"], settings["write_community"], settings["writes_enabled"] = float64(100), float64(2), "private", true
	c := client(t, settings)
	r := refs(t, "1.3.6.1.0:int")
	if err := c.Write(t.Context(), r[0], dataType(t, "DINT"), int64(8)); err == nil || !strings.Contains(err.Error(), "the value may have arrived") {
		t.Errorf("a write that got no answer: %v", err)
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("the write was sent %d times", n)
	}
	requests.Store(0)
	if _, err := c.Read(t.Context(), c.Plan(r)); err == nil || strings.Contains(err.Error(), "arrived") {
		t.Errorf("a reading that got no answer: %v", err)
	}
	if n := requests.Load(); n != 3 {
		t.Errorf("the reading was asked for %d times, want 3", n)
	}
}

func TestWalkFails(t *testing.T) {
	for says, answer := range map[string]func(ask *gosnmp.SnmpPacket) *gosnmp.SnmpPacket{
		"GenErr": func(ask *gosnmp.SnmpPacket) *gosnmp.SnmpPacket { return refuse(ask, gosnmp.GenErr, 1) },
		"goes back": func(*gosnmp.SnmpPacket) *gosnmp.SnmpPacket {
			return &gosnmp.SnmpPacket{Variables: []gosnmp.SnmpPDU{{Name: ".1.3.6.5", Type: gosnmp.Integer, Value: 1}}}
		},
	} {
		settings, _ := scripted(t, answer)
		if err := client(t, settings).Walk(t.Context(), ".1.3.6", func(gosnmp.SnmpPDU) error { return nil }); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%v; the message must say %q", err, says)
		}
	}
}

// A sensor of ENTITY-SENSOR-MIB says itself whether its value is good.
func TestSensorState(t *testing.T) {
	const value, state = "1.3.6.1.2.1.99.1.1.1.4.", ".1.3.6.1.2.1.99.1.1.1.5."
	settings, _ := scripted(t, func(ask *gosnmp.SnmpPacket) *gosnmp.SnmpPacket {
		out := fives(ask)
		for i := range out.Variables {
			switch v := &out.Variables[i]; v.Name {
			case state + "1":
				v.Value = 1
			case state + "2":
				v.Value = 2
			case state + "3":
				v.Value = 3
			case state + "4":
				v.Type, v.Value = gosnmp.NoSuchInstance, nil
			case state + "5":
				v.Value = 1
			case "." + value + "5":
				v.Value = 1000000000
			}
		}
		return out
	})
	c := client(t, settings)
	for row, want := range map[string]string{"1": "", "2": "cannot get", "3": ErrSensorFailed.Error(), "4": "", "5": ErrSensorRange.Error()} {
		v, err := read(t, c, value+row, "INT")
		if (want == "" && (v != int64(5) || err != nil)) || (want != "" && (err == nil || !strings.Contains(err.Error(), want))) {
			t.Errorf("sensor %s: %v, %v; want %q", row, v, err, want)
		}
	}
}

// A request ends with its context, not with the timeout.
func TestCancel(t *testing.T) {
	settings, _ := scripted(t, func(*gosnmp.SnmpPacket) *gosnmp.SnmpPacket { return nil })
	settings["timeout_ms"], settings["retries"] = float64(30000), float64(5)
	c := client(t, settings)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := c.Read(ctx, c.Plan(refs(t, "1.3.6.1.0"))); err == nil {
		t.Error("an answer from nobody")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("it took %s", took)
	}
}

// Traps and informs of v1, v2c and v3 are received, and an inform is confirmed
// only when it is taken.
//
//nolint:gocyclo // one check after the other
func TestListen(t *testing.T) {
	agent := snmptest.Start(t)
	port := snmptest.FreePort(t)
	cfg, err := ParseGatewayConfig(agent.Connection(snmptest.User(), map[string]interface{}{"trap_port": float64(port), "trap_community": "traps"}))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Listen(&cfg, 7)
	if err != nil {
		t.Fatal(err)
	}
	got, room := make(chan Trap, 8), atomic.Bool{}
	room.Store(true)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- r.Run(ctx, func(trap Trap) bool {
			if room.Load() {
				got <- trap
			}
			return room.Load()
		})
	}()
	next := func(version, name string, inform bool) {
		t.Helper()
		select {
		case trap := <-got:
			if trap.Version != version || trap.Name != name || trap.Inform != inform || trap.Source != "127.0.0.1" || trap.At.IsZero() {
				t.Errorf("%+v", trap)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("the %s of v%s did not arrive", name, version)
		}
	}
	agent.Trap(port, "kind=linkdown&version=1&community=traps")
	next("1", "linkDown", false)
	if !agent.Trap(port, "kind=alarm_add&version=2c&inform=1&community=traps") {
		t.Error("the inform was not confirmed")
	}
	next("2c", "upsTrapAlarmEntryAdded", true)
	if agent.Trap(port, "kind=alarm_add&version=2c&inform=1&community=other") {
		t.Error("an inform of another community was confirmed")
	}
	if err := snmptest.Notify(t, port, "trap", "ops-auth-2026"); err != nil {
		t.Error(err)
	}
	next("3", "linkDown", false)
	if err := snmptest.Notify(t, port, "inform", "ops-auth-2026"); err != nil {
		t.Error(err)
	}
	next("3", "linkDown", true)
	if err := snmptest.Notify(t, port, "inform", "another-passphrase"); err == nil {
		t.Error("an inform with another passphrase was confirmed")
	}
	room.Store(false)
	if agent.Trap(port, "kind=alarm_add&version=2c&inform=1&community=traps") {
		t.Error("an inform there was no room for was confirmed")
	}
	select {
	case trap := <-got:
		t.Errorf("a trap that was not to be taken: %+v", trap)
	default:
	}
	// The port is taken: the error says so.
	if _, err := Listen(&cfg, 7); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Errorf("two on a port: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}
