package iec104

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

// Against c104 (lib60870-C: an independent IEC 104 implementation),
// through test/acceptance/iec104sim.py: OPENEDGE_BACNET_PYTHON names a
// Python with c104 (the acceptance venv).

func freePort(t *testing.T) int {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

func simGet(t *testing.T, url string, out interface{}) {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, url, http.NoBody)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
}

//nolint:gocyclo // one scenario against an independent station, step by step
func TestAgainstC104(t *testing.T) {
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" {
		t.Skip("OPENEDGE_BACNET_PYTHON not set (a Python with c104)")
	}
	if err := exec.CommandContext(context.Background(), py, "-c", "import c104").Run(); err != nil {
		t.Skip("no c104 in OPENEDGE_BACNET_PYTHON")
	}
	_, file, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(file), "..", "..", "test", "acceptance", "iec104sim.py")
	port, ctl := freePort(t), freePort(t)
	cmd := exec.CommandContext(context.Background(), py, "-I", script, "--port", fmt.Sprint(port), "--control", fmt.Sprint(ctl))
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	base := fmt.Sprintf("http://127.0.0.1:%d", ctl)
	for i := 0; i < 100; i++ {
		if c, err := (&net.Dialer{Timeout: 100 * time.Millisecond}).DialContext(context.Background(), "tcp", fmt.Sprintf("127.0.0.1:%d", ctl)); err == nil {
			_ = c.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	cfg, err := ParseGatewayConfig(map[string]interface{}{"host": "127.0.0.1", "port": float64(port), "writes_enabled": true})
	if err != nil {
		t.Fatal(err)
	}
	c := NewClient(&cfg)
	c.Logf = t.Logf
	var mu sync.Mutex
	last := map[uint32]Update{}
	c.OnUpdate = func(u *Update) {
		mu.Lock()
		last[u.Object.IOA] = *u
		mu.Unlock()
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	go c.Run(ctx)
	select {
	case <-c.GIRequested():
	case <-time.After(10 * time.Second):
		t.Fatal("no session with c104")
	}
	if gerr := c.Interrogate(ctx); gerr != nil {
		t.Fatalf("general interrogation: %v", gerr)
	}
	if cerr := c.CounterInterrogate(ctx); cerr != nil {
		t.Fatalf("counter interrogation: %v", cerr)
	}
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	checks := []struct {
		ioa  uint32
		typ  TypeID
		v    float64
		qual int
	}{{1001, MSpTb1, 1, QualityGood}, {1002, MDpTb1, 1, QualityGood}, {2001, MMeTf1, 42.5, QualityGood},
		{2002, MMeNb1, 1234, QualityGood}, {2003, MMeNa1, 0.5, QualityGood}, {2004, MMeNc1, 7, QualityBad},
		{3001, MItTb1, 100000, QualityGood}}
	for _, ch := range checks {
		u, ok := last[ch.ioa]
		if !ok || u.Type != ch.typ || u.Object.Value != ch.v || QualityOf(u.Type, &u.Object) != ch.qual {
			t.Errorf("IOA %d: %+v (want %s %v q%d)", ch.ioa, u, ch.typ, ch.v, ch.qual)
		}
	}
	mu.Unlock()

	// A spontaneous event keeps the station's time.
	ts := time.Date(2026, 2, 3, 4, 5, 6, 789e6, time.UTC)
	simGet(t, fmt.Sprintf("%s/event?ioa=2001&value=55.25&ts=%d", base, ts.UnixMilli()), nil)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		u := last[2001]
		mu.Unlock()
		if u.COT == CotSpont && u.Object.Value == 55.25 {
			if !u.Object.Time.Equal(ts) {
				t.Fatalf("event time %v, want %v", u.Object.Time, ts)
			}
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if u := last[2001]; u.COT != CotSpont {
		t.Fatalf("no spontaneous event: %+v", u)
	}

	// Select-before-operate, confirmed and terminated.
	res, err := c.Command(ctx, CScNa1, 1, 5001, 0, true)
	if err != nil || !res.Selected || !res.Confirmed {
		t.Fatalf("single command: %+v %v", res, err)
	}
	t.Logf("single command: %+v", res)
	if res, err = c.Command(ctx, CDcNa1, 1, 5002, 2, true); err != nil || !res.Confirmed {
		t.Fatalf("double command: %+v %v", res, err)
	}
	if res, err = c.Command(ctx, CSeNc1, 1, 6001, 12.5, true); err != nil || !res.Confirmed {
		t.Fatalf("set point: %+v %v", res, err)
	}
	// Executing without the select the station requires is refused.
	if _, err = c.Command(ctx, CSeNc1, 1, 6001, 13, false); err == nil {
		t.Fatal("an execute without a select was accepted")
	}
	var st struct {
		Points   map[string]interface{} `json:"points"`
		Commands []map[string]interface{}
	}
	simGet(t, base+"/state", &st)
	if st.Points["6101"] != 12.5 || st.Points["1001"] != false {
		t.Fatalf("station state %+v", st.Points)
	}
	if err := c.ClockSync(ctx, time.Now()); err != nil {
		t.Fatalf("clock sync: %v", err)
	}
}
