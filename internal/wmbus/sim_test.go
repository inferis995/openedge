package wmbus

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// Against a stick and meters simulated in Python with an encoder that is
// not this package (test/acceptance/wmbussim.py, pycryptodome for AES),
// over a pseudo-terminal: OPENEDGE_BACNET_PYTHON names a Python with
// pycryptodome (the acceptance venv).

// startStick starts the simulated stick and returns its port's path.
func startStick(t *testing.T) string {
	t.Helper()
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" {
		t.Skip("OPENEDGE_BACNET_PYTHON not set (a Python with pycryptodome)")
	}
	if err := exec.CommandContext(context.Background(), py, "-c", "import Crypto.Cipher").Run(); err != nil {
		t.Skip("no pycryptodome in OPENEDGE_BACNET_PYTHON")
	}
	_, file, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(file), "..", "..", "test", "acceptance", "wmbussim.py")
	dir := t.TempDir()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	control := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	cmd := exec.CommandContext(context.Background(), py, "-I", script, "--path-file", dir+"/tty", "--control", fmt.Sprint(control), "--interval", "0.3")
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for i := 0; i < 100; i++ {
		b, _ := os.ReadFile(dir + "/tty")
		if path := strings.TrimSpace(string(b)); path != "" {
			return path
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the stick did not start")
	return ""
}

type heard struct {
	mu   sync.Mutex
	tels map[string]*Telegram
	errs map[string]error
	rssi []*int
}

// listen receives from the stick until four meters are heard (15 s).
func listen(t *testing.T, path string, keys map[string]string) *heard {
	t.Helper()
	cfg, err := ParseGatewayConfig(map[string]interface{}{"device": path, "mode": "T1"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReceiver(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := &heard{tels: map[string]*Telegram{}, errs: map[string]error{}}
	r.OnFrame = func(f Frame) {
		var key []byte
		if k, ok := keys[MeterID(f.Data)]; ok {
			key, _ = hex.DecodeString(k)
		}
		tel, derr := Decode(f.Data, key)
		h.mu.Lock()
		defer h.mu.Unlock()
		if tel != nil {
			h.tels[tel.ID], h.errs[tel.ID] = tel, derr
		}
		h.rssi = append(h.rssi, f.RSSI)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	go r.Run(ctx)
	for ctx.Err() == nil {
		h.mu.Lock()
		n := len(h.tels)
		h.mu.Unlock()
		if n == 4 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	cancel()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.tels) != 4 {
		t.Fatalf("meters heard: %v", h.tels)
	}
	return h
}

func TestAgainstSimulatedStick(t *testing.T) {
	h := listen(t, startStick(t), map[string]string{
		"12345678": "000102030405060708090A0B0C0D0E0F", "87654321": "F0E1D2C3B4A5968778695A4B3C2D1E0F"})
	for _, r := range h.rssi {
		if r == nil || *r != -60 {
			t.Errorf("RSSI %v", r)
		}
	}
	w := h.tels["12345678"]
	if h.errs["12345678"] != nil || w.Security != 5 || len(w.Records) != 3 || w.Records[0].Value != 12.345 || w.Records[2].Storage != 1 {
		t.Errorf("mode 5: %+v %v", w, h.errs["12345678"])
	}
	e := h.tels["87654321"]
	if h.errs["87654321"] != nil || !e.ELLEncrypted || e.Manufacturer != "ELS" || len(e.Records) != 3 {
		t.Errorf("ELL: %+v %v", e, h.errs["87654321"])
	} else if e.Records[0].Value != float64(1250) || e.Records[0].Unit != "kWh" || e.Records[1].Value != float64(1500) || e.Records[2].Value != 65.2 {
		t.Errorf("ELL records: %+v", e.Records)
	}
	if p := h.tels["11223344"]; h.errs["11223344"] != nil || p.Records[0].Value != 98.765 {
		t.Errorf("plain: %+v %v", p, h.errs["11223344"])
	}
	if !errors.Is(h.errs["99887766"], ErrNoKey) {
		t.Errorf("no key: %v", h.errs["99887766"])
	}
}
