package dnp3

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

// Against dnp3py (a pure-Python IEEE 1815 implementation that shares
// nothing with this package), through test/acceptance/dnp3sim.py:
// OPENEDGE_BACNET_PYTHON names a Python with dnp3py (the acceptance venv).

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

//nolint:gocyclo // one scenario against an independent outstation, step by step
func TestAgainstDnp3py(t *testing.T) {
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" {
		t.Skip("OPENEDGE_BACNET_PYTHON not set (a Python with dnp3py)")
	}
	if err := exec.CommandContext(context.Background(), py, "-c", "import dnp3.outstation").Run(); err != nil {
		t.Skip("no dnp3py in OPENEDGE_BACNET_PYTHON")
	}
	_, file, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(file), "..", "..", "test", "acceptance", "dnp3sim.py")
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
	cfg, err := ParseGatewayConfig(map[string]interface{}{"host": "127.0.0.1", "port": float64(port), "event_poll_s": 0.0,
		"writes_enabled": true})
	if err != nil {
		t.Fatal(err)
	}
	m := NewMaster(&cfg)
	m.Logf = t.Logf
	var mu sync.Mutex
	last := map[uint64]Measurement{}
	unsolicited := 0
	m.OnMeasurements = func(ms []Measurement, u bool, _ time.Time) {
		mu.Lock()
		for _, x := range ms {
			last[MeasurementKey(x.Type, x.Index)] = x
			if u {
				unsolicited++
			}
		}
		mu.Unlock()
	}
	up := make(chan struct{}, 1)
	m.OnState = func(isUp bool, _ error) {
		if isUp {
			select {
			case up <- struct{}{}:
			default:
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	go m.Run(ctx)
	select {
	case <-up:
	case <-time.After(15 * time.Second):
		t.Fatal("no session with dnp3py")
	}
	time.Sleep(time.Second)
	get := func(pt PointType, i uint32) Measurement {
		mu.Lock()
		defer mu.Unlock()
		return last[MeasurementKey(pt, i)]
	}
	for _, c := range []struct {
		pt   PointType
		idx  uint32
		v    float64
		qual int
	}{{BinaryInput, 0, 1, QualityGood}, {BinaryInput, 1, 0, QualityGood}, {BinaryOutput, 0, 1, QualityGood},
		{AnalogInput, 0, 425, QualityGood}, {AnalogInput, 1, 38, QualityGood}, {AnalogInput, 2, 7, QualityBad},
		{Counter, 0, 100000, QualityGood}} {
		got := get(c.pt, c.idx)
		if got.Value != c.v || QualityOf(&got) != c.qual {
			t.Errorf("%s %d: %+v q%d (%s), want %v q%d", c.pt, c.idx, got, QualityOf(&got), FlagNames(&got), c.v, c.qual)
		}
	}
	if m.IIN()&IINDeviceRestart != 0 {
		t.Errorf("DEVICE_RESTART not cleared: IIN %s", IINString(m.IIN()))
	}

	// Events, reported unsolicited: dnp3py sends analog events without a
	// time (g32v1) and counter events with one (g22v5), which is kept.
	simGet(t, base+"/event?kind=ai&index=0&value=512", nil)
	ts := time.Date(2026, 2, 3, 4, 5, 6, 789e6, time.UTC)
	simGet(t, fmt.Sprintf("%s/event?kind=counter&index=0&value=100250&ts=%d", base, ts.UnixMilli()), nil)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && get(Counter, 0).Value != 100250 {
		time.Sleep(100 * time.Millisecond)
	}
	if g := get(Counter, 0); g.Value != 100250 || !g.Event || !g.Time.Equal(ts) {
		t.Fatalf("counter event %+v, want time %v", g, ts)
	}
	mu.Lock()
	n := unsolicited
	mu.Unlock()
	if g := get(AnalogInput, 0); g.Value != 512 || !g.Event || n == 0 {
		t.Fatalf("no unsolicited analog event: %+v (%d unsolicited)", g, n)
	}

	// CROB select-before-operate: latch off.
	ref, _ := ParsePointRef("10/0")
	crob, _ := ref.CROBFor(false, 1000)
	res, err := m.OperateCROB(ctx, 0, crob, true)
	if err != nil || !res.Selected || !res.Operated {
		t.Fatalf("CROB: %+v %v", res, err)
	}
	if _, err = m.OperateAnalog(ctx, 0, 3, 12.5, false); err != nil {
		t.Fatalf("analog direct operate: %v", err)
	}
	if _, err = m.OperateAnalog(ctx, 0, 1, 40, true); err != nil {
		t.Fatalf("analog SBO: %v", err)
	}
	if _, err = m.OperateCROB(ctx, 5, crob, true); err == nil {
		t.Fatal("a CROB to an index the outstation refuses succeeded")
	}
	var st struct {
		BO       map[string]interface{}   `json:"bo"`
		AO       map[string]interface{}   `json:"ao"`
		Commands []map[string]interface{} `json:"commands"`
	}
	simGet(t, base+"/state", &st)
	if st.BO["0"] != false || st.AO["0"] != float64(40) {
		t.Fatalf("outstation state %+v", st)
	}
	if len(st.Commands) < 5 || st.Commands[0]["kind"] != "select" || st.Commands[1]["kind"] != "operate" {
		t.Fatalf("commands %+v", st.Commands)
	}
	if err := m.TimeSync(ctx, true); err != nil {
		t.Fatalf("time sync (LAN): %v", err)
	}
	if err := m.TimeSync(ctx, false); err != nil {
		t.Fatalf("time sync (non-LAN): %v", err)
	}
}
