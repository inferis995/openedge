package mbus

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"
)

// Against a bus simulated with pyMeterBus (an independent implementation):
// OPENEDGE_BACNET_PYTHON names a Python with it (the acceptance venv).

func freePort(t *testing.T) int {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

type mbusSim struct {
	addr    string
	control int
}

func startSim(t *testing.T) *mbusSim {
	t.Helper()
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" {
		t.Skip("OPENEDGE_BACNET_PYTHON not set (a Python with pyMeterBus)")
	}
	if exec.CommandContext(context.Background(), py, "-c", "import meterbus").Run() != nil {
		t.Skip("no pyMeterBus in " + py)
	}
	_, file, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(file), "..", "..", "test", "acceptance", "mbussim.py")
	port, control := freePort(t), freePort(t)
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
	return &mbusSim{addr: addr, control: control}
}

func (s *mbusSim) set(t *testing.T, query string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/set?%s", s.control, query), http.NoBody)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func TestBusAgainstPyMeterBus(t *testing.T) {
	s := startSim(t)
	c := NewClient(&Config{Address: s.addr, Timeout: 150 * time.Millisecond, Baud: 9600})
	defer c.Close()
	ctx := context.Background()

	var found []Found
	if err := c.ScanPrimary(ctx, 0, 8, func(f Found) { found = append(found, f) }); err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found[0].Primary != 5 || found[0].Secondary != "12345678" || found[1].Primary != 6 {
		t.Fatalf("primary scan %+v", found)
	}
	heat := found[0].Telegram
	if heat.Header.Manufacturer != "KAM" || len(heat.Records) != 6 || heat.Records[0].Value != 123456.0 || heat.Records[4].Value != 65.2 {
		t.Errorf("heat meter %+v", heat)
	}
	// The water meter answers in two telegrams, records numbered on.
	water := found[1].Telegram
	if len(water.Records) != 3 || water.Records[0].Value != 321.5 || water.Records[2].Index != 2 || water.Records[2].Storage != 1 {
		t.Errorf("water meter %+v", water.Records)
	}

	simSecondary(ctx, t, s, c)
}

// simSecondary: the secondary search finds all four meters (two left at
// primary 0 collide), and one is read by its secondary address.
func simSecondary(ctx context.Context, t *testing.T, s *mbusSim, c *Client) {
	t.Helper()
	var ids []string
	if err := c.ScanSecondary(ctx, func(f Found) {
		if f.Err != "" {
			t.Errorf("%s: %s", f.Secondary, f.Err)
		}
		ids = append(ids, f.Secondary)
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(ids)
	if fmt.Sprint(ids) != "[12345678 22334455 33000001 33000002]" {
		t.Errorf("secondary scan %v", ids)
	}

	s.set(t, "id=33000002&energy=2800.5")
	e2, err := c.ReadSecondary(ctx, "33000002")
	if err != nil || e2.Header.ID != "33000002" || e2.Records[0].Value != 2800.5 || e2.Records[1].Unit != "V" || e2.Records[2].Value != 1.5 {
		t.Errorf("33000002 %+v %v", e2, err)
	}
	if _, err := c.ReadSecondary(ctx, "99999999"); err == nil {
		t.Error("a meter that is not there answered")
	}
}
