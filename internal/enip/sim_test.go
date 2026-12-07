package enip

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Against cpppo's Logix simulator (an independent implementation of
// EtherNet/IP and the Logix services): OPENEDGE_BACNET_PYTHON names a
// Python with cpppo (the acceptance venv).

func startCpppo(t *testing.T, tags ...string) *GatewayConfig {
	t.Helper()
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" {
		t.Skip("OPENEDGE_BACNET_PYTHON not set (a Python with cpppo)")
	}
	if err := exec.CommandContext(context.Background(), py, "-c", "import cpppo").Run(); err != nil {
		t.Skip("no cpppo in OPENEDGE_BACNET_PYTHON")
	}
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	args := append([]string{"-I", "-m", "cpppo.server.enip", "--address", fmt.Sprintf("127.0.0.1:%d", port)}, tags...)
	cmd := exec.CommandContext(context.Background(), py, args...)
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for i := 0; i < 100; i++ {
		if c, derr := (&net.Dialer{Timeout: 100 * time.Millisecond}).DialContext(context.Background(), "tcp", fmt.Sprintf("127.0.0.1:%d", port)); derr == nil {
			_ = c.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	cfg, err := ParseGatewayConfig(map[string]interface{}{"host": "127.0.0.1", "port": float64(port), "writes_enabled": true})
	if err != nil {
		t.Fatal(err)
	}
	return &cfg
}

func TestAgainstCpppo(t *testing.T) {
	cfg := startCpppo(t, "Speed=REAL", "Count=DINT", "Arr=DINT[10]", "Small=SINT", "Name=STRING", "Short=SSTRING",
		"Motor.Speed=REAL", "Program:Main.Counter=INT", "Status=DINT", "Big=LREAL")
	c := NewClient(cfg)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	writes := []struct {
		code, dt string
		v        interface{}
	}{
		{"Speed", "REAL", 12.5}, {"Count", "DINT", float64(-70000)}, {"Arr[3]", "DINT", float64(33)},
		{"Small:SINT", "INT", float64(-5)}, {"Name", "STRING", "Linea 1"}, {"Short:SHORT_STRING", "STRING", "ok"},
		{"Motor.Speed", "REAL", 1450.0}, {"Program:Main.Counter", "INT", float64(7)}, {"Status", "DINT", float64(32)},
		{"Big:LREAL", "REAL", 1e10},
	}
	for _, w := range writes {
		r, err := ParsePointRef(w.code)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Write(ctx, &r, w.dt, w.v); err != nil {
			t.Fatalf("write %s: %v", w.code, err)
		}
	}
	var refs []*PointRef
	var dts []string
	for _, w := range append(writes, struct {
		code, dt string
		v        interface{}
	}{"Status.5", "BOOL", true}, struct {
		code, dt string
		v        interface{}
	}{"Nope", "REAL", nil}) {
		r, _ := ParsePointRef(w.code)
		refs = append(refs, &r)
		dts = append(dts, w.dt)
	}
	res, err := c.Read(ctx, refs, dts)
	if err != nil {
		t.Fatal(err)
	}
	for i, w := range writes {
		if res[i].Err != nil || res[i].Value != w.v {
			t.Errorf("%s: %v (%T) %v, want %v", w.code, res[i].Value, res[i].Value, res[i].Err, w.v)
		}
	}
	if b := res[len(writes)]; b.Err != nil || b.Value != true {
		t.Errorf("Status.5: %+v", b)
	}
	if n := res[len(writes)+1]; n.Err == nil {
		t.Errorf("a tag that does not exist read: %+v", n)
	}
	id, err := c.ReadIdentity(ctx)
	if err != nil || id.ProductName == "" {
		t.Errorf("identity %+v %v", id, err)
	}
	g, _ := ParsePointRef("@1/1/7:SHORT_STRING")
	res, err = c.Read(ctx, []*PointRef{&g}, []string{"STRING"})
	if err != nil || res[0].Err != nil || res[0].Value != id.ProductName {
		t.Errorf("generic attribute: %+v %v", res, err)
	}
}
