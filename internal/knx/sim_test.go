package knx

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// Against xknx, an independent KNX implementation: OPENEDGE_BACNET_PYTHON
// names a Python with xknx (the acceptance venv), else the test is skipped.

func freePort(t *testing.T, network string) int {
	t.Helper()
	if network == "udp" {
		var lc net.ListenConfig
		c, err := lc.ListenPacket(context.Background(), "udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		return c.LocalAddr().(*net.UDPAddr).Port
	}
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

type knxSim struct {
	addr    string
	control int
}

func startSim(t *testing.T) *knxSim {
	t.Helper()
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" {
		t.Skip("OPENEDGE_BACNET_PYTHON not set (a Python with xknx)")
	}
	if exec.CommandContext(context.Background(), py, "-c", "import xknx").Run() != nil {
		t.Skip("no xknx in " + py)
	}
	_, file, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(file), "..", "..", "test", "acceptance", "knxsim.py")
	port, control := freePort(t, "udp"), freePort(t, "tcp")
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	cmd := exec.CommandContext(context.Background(), py, "-I", script, "--address", addr, "--control", fmt.Sprint(control))
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	var d net.Dialer
	for i := 0; i < 100; i++ {
		if c, err := d.DialContext(context.Background(), "tcp", fmt.Sprintf("127.0.0.1:%d", control)); err == nil {
			c.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return &knxSim{addr: addr, control: control}
}

func (s *knxSim) get(t *testing.T, path string) []byte {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d%s", s.control, path), http.NoBody)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b []byte
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		b = append(b, buf[:n]...)
		if err != nil {
			break
		}
	}
	if resp.StatusCode != 200 {
		t.Fatalf("simulator %s: %s %s", path, resp.Status, b)
	}
	return b
}

func TestTunnelAgainstXKNX(t *testing.T) {
	s := startSim(t)
	c := NewClient(&Config{Mode: "tunnel", Gateway: s.addr, Timeout: time.Second})
	var mu sync.Mutex
	seen := map[string]Telegram{}
	got := make(chan struct{}, 16)
	c.OnTelegram = func(tg Telegram) {
		mu.Lock()
		seen[tg.Dst.String()] = tg
		mu.Unlock()
		got <- struct{}{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	for i := 0; i < 50 && !c.Connected(); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !c.Connected() || c.Address().String() != "1.1.250" {
		t.Fatalf("connected %v as %s", c.Connected(), c.Address())
	}
	wait := func(ga string) Telegram {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			mu.Lock()
			tg, ok := seen[ga]
			mu.Unlock()
			if ok {
				return tg
			}
			select {
			case <-got:
			case <-deadline:
				t.Fatalf("nothing on %s", ga)
			}
		}
	}

	// A read is answered by the device.
	temp, _ := ParseGroupAddress("1/1/1")
	if err := c.Send(ctx, Telegram{Dst: temp, APCI: APCIRead}); err != nil {
		t.Fatal(err)
	}
	tg := wait("1/1/1")
	v, err := DPT{9, 1}.Decode(tg.Payload)
	if err != nil || v != 21.5 || tg.APCI != APCIResponse || tg.Src.String() != "1.1.10" {
		t.Errorf("temperature %v %v %+v", v, err, tg)
	}

	// A sensor sends its value on change.
	s.get(t, "/set?ga=1/4/1&value=2500.25")
	tg = wait("1/4/1")
	if v, _ := (DPT{14, 56}).Decode(tg.Payload); v != 2500.25 || tg.APCI != APCIWrite {
		t.Errorf("power %v %+v", v, tg)
	}

	simWrites(ctx, t, s, c, wait)
}

// simWrites: a write to the switch, the status that follows it, and a
// setpoint the bus then holds.
func simWrites(ctx context.Context, t *testing.T, s *knxSim, c *Client, wait func(string) Telegram) {
	t.Helper()
	sw, _ := ParseGroupAddress("1/2/0")
	p, _ := DPT{1, 1}.Encode(true)
	if err := c.Send(ctx, Telegram{Dst: sw, APCI: APCIWrite, Payload: p}); err != nil {
		t.Fatal(err)
	}
	tg := wait("1/2/1")
	if v, _ := (DPT{1, 1}).Decode(tg.Payload); v != true {
		t.Errorf("light status %v", v)
	}
	sp, _ := ParseGroupAddress("1/1/2")
	p, _ = DPT{9, 1}.Encode(22.5)
	if err := c.Send(ctx, Telegram{Dst: sp, APCI: APCIWrite, Payload: p}); err != nil {
		t.Fatal(err)
	}
	var state struct {
		Values map[string]interface{} `json:"values"`
	}
	if err := json.Unmarshal(s.get(t, "/state"), &state); err != nil {
		t.Fatal(err)
	}
	if state.Values["1/1/2"] != 22.5 || state.Values["1/2/0"] != true {
		t.Errorf("bus holds %v", state.Values)
	}
}
