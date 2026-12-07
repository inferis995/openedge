package snmp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

// Against an agent simulated with pysnmp (an independent implementation,
// test/acceptance/snmpsim.py): OPENEDGE_BACNET_PYTHON names a Python with
// it (the acceptance venv).

func freeUDP(t *testing.T) int {
	t.Helper()
	c, err := (&net.ListenConfig{}).ListenPacket(context.Background(), "udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func freeTCP(t *testing.T) int {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

type agentSim struct {
	port, control int
}

func (s *agentSim) get(t *testing.T, path string) map[string]interface{} {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d%s", s.control, path), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]interface{}
	_ = json.Unmarshal(b, &out)
	return out
}

func startAgent(t *testing.T) *agentSim {
	t.Helper()
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" {
		t.Skip("OPENEDGE_BACNET_PYTHON not set (a Python with pysnmp)")
	}
	if err := exec.CommandContext(context.Background(), py, "-c", "import pysnmp").Run(); err != nil {
		t.Skip("no pysnmp in OPENEDGE_BACNET_PYTHON")
	}
	_, file, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(file), "..", "..", "test", "acceptance", "snmpsim.py")
	s := &agentSim{port: freeUDP(t), control: freeTCP(t)}
	cmd := exec.CommandContext(context.Background(), py, "-I", script, "--address", fmt.Sprintf("127.0.0.1:%d", s.port), "--control", fmt.Sprint(s.control))
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for i := 0; i < 100; i++ {
		if c, err := (&net.Dialer{Timeout: 100 * time.Millisecond}).DialContext(context.Background(), "tcp", fmt.Sprintf("127.0.0.1:%d", s.control)); err == nil {
			_ = c.Close()
			return s
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the agent did not start")
	return nil
}

func TestAgainstPysnmp(t *testing.T) {
	sim := startAgent(t)
	ctx := context.Background()
	for _, c := range []map[string]interface{}{
		{"version": "2c"},
		{"version": "1"},
		{"version": "3", "username": "ops", "auth_protocol": "SHA256", "auth_passphrase": "ops-auth-2026",
			"priv_protocol": "AES", "priv_passphrase": "ops-priv-2026"},
		{"version": "3", "username": "opsmd5", "auth_protocol": "MD5", "auth_passphrase": "md5-auth-2026"},
	} {
		c["host"], c["port"] = "127.0.0.1", float64(sim.port)
		cfg, err := ParseGatewayConfig(c)
		if err != nil {
			t.Fatal(err)
		}
		cl := NewClient(&cfg)
		vals, err := cl.Get(ctx, []string{".1.3.6.1.2.1.33.1.2.5.0", ".1.3.6.1.2.1.33.1.4.4.1.2.1", ".1.3.6.1.2.1.1.5.0", ".1.3.6.1.2.1.33.1.9.99.0"})
		if err != nil {
			t.Fatalf("v%s: %v", c["version"], err)
		}
		v, _ := Value(vals[".1.3.6.1.2.1.33.1.2.5.0"], PointRef{Factor: 0.1}, "REAL")
		name, _ := Value(vals[".1.3.6.1.2.1.1.5.0"], PointRef{Factor: 1}, "STRING")
		if v != 272.4 || name != "UPS-QE1" {
			t.Errorf("v%s: %v %v", c["version"], v, name)
		}
		if _, err := Value(vals[".1.3.6.1.2.1.33.1.9.99.0"], PointRef{Factor: 1}, "REAL"); err != ErrNoSuchObject {
			t.Errorf("v%s: a missing object: %v", c["version"], err)
		}
		n := 0
		if err := cl.Walk(ctx, ".1.3.6.1.2.1.33.1", func(gosnmp.SnmpPDU) error { n++; return nil }); err != nil || n < 20 {
			t.Errorf("v%s walk: %d objects, %v", c["version"], n, err)
		}
		cl.Close()
	}
	// SET with the write community, refused with the read one.
	cfg, _ := ParseGatewayConfig(map[string]interface{}{"host": "127.0.0.1", "port": float64(sim.port), "write_community": "private"})
	cl := NewClient(&cfg)
	defer cl.Close()
	pdu, _ := SetPDU(PointRef{OID: ".1.3.6.1.2.1.33.1.9.7.0", Factor: 1}, "DINT", float64(8))
	if _, err := cl.Set(ctx, pdu); err != nil {
		t.Fatal(err)
	}
	vals, _ := cl.Get(ctx, []string{".1.3.6.1.2.1.33.1.9.7.0"})
	if v, _ := Value(vals[".1.3.6.1.2.1.33.1.9.7.0"], PointRef{Factor: 1}, "DINT"); v != float64(8) {
		t.Errorf("after SET: %v", v)
	}
	ro, _ := ParseGatewayConfig(map[string]interface{}{"host": "127.0.0.1", "port": float64(sim.port)})
	rc := NewClient(&ro)
	defer rc.Close()
	if _, err := rc.Set(ctx, pdu); err == nil {
		t.Error("a SET with the read community accepted")
	}

	// Traps and an inform to a listener.
	trapPort := freeUDP(t)
	lcfg, _ := ParseGatewayConfig(map[string]interface{}{"host": "127.0.0.1", "trap_port": float64(trapPort)})
	got := make(chan Trap, 8)
	tl := NewTrapListener(&lcfg, "", "[TEST]", func(p *gosnmp.SnmpPacket, _ *net.UDPAddr) { got <- ParseTrap(p) })
	go func() { _ = tl.Listen(fmt.Sprintf("127.0.0.1:%d", trapPort)) }()
	defer tl.Close()
	<-tl.Listening()
	target := fmt.Sprintf("127.0.0.1:%d", trapPort)
	for _, q := range []string{"kind=linkdown&version=1", "kind=alarm_add&version=2c&inform=1", "kind=onbattery&version=1"} {
		res := sim.get(t, "/trap?"+q+"&target="+target)
		if q == "kind=alarm_add&version=2c&inform=1" && res["answered"] != true {
			t.Errorf("the inform was not answered: %v", res)
		}
		select {
		case tr := <-got:
			a, ok := Match(lcfg.TrapRules, &tr)
			if !ok {
				t.Errorf("%s: no rule for %+v", q, tr)
				continue
			}
			want := map[string]string{"kind=linkdown&version=1": "linkDown/2", "kind=alarm_add&version=2c&inform=1": "upsAlarm/upsAlarmLowBattery",
				"kind=onbattery&version=1": "upsOnBattery"}[q]
			if a.Key() != want {
				t.Errorf("%s: %s, want %s", q, a.Key(), want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: no trap", q)
		}
	}
}
