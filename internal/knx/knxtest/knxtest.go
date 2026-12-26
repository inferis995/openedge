// Package knxtest runs test/acceptance/knxsim.py for the tests: a KNX IP
// interface with devices behind it, that reads and writes its frames with
// xknx, an implementation of KNX that is not ours.
package knxtest

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Points are the devices: group address → {datapoint type, value}, the value
// as xknx has it.
type Points map[string][2]interface{}

// Interface is a simulated KNX IP interface that runs.
type Interface struct {
	Host string
	Port int

	t       testing.TB
	args    []string
	control int
	cmd     *exec.Cmd
}

// Python is a Python that has xknx, or the test is skipped.
func Python(t testing.TB) string {
	t.Helper()
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" {
		t.Skip("OPENEDGE_BACNET_PYTHON is not set (a Python with xknx)")
	}
	if exec.CommandContext(t.Context(), py, "-c", "import xknx").Run() != nil { //nolint:gosec // the Python the developer names
		t.Skip("no xknx in " + py)
	}
	return py
}

// Start runs an interface until the test ends. follows are the status
// addresses that repeat what is written to another one.
func Start(t testing.TB, points Points, follows map[string]string) *Interface {
	t.Helper()
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	tcp, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	s := &Interface{Host: "127.0.0.1", Port: udp.LocalAddr().(*net.UDPAddr).Port, control: tcp.Addr().(*net.TCPAddr).Port, t: t}
	_, _ = udp.Close(), tcp.Close()
	_, here, _, _ := runtime.Caller(0)
	s.args = []string{Python(t), "-I", filepath.Join(filepath.Dir(here), "..", "..", "..", "test", "acceptance", "knxsim.py"),
		"--address", fmt.Sprintf("%s:%d", s.Host, s.Port), "--control", fmt.Sprint(s.control),
		"--points", text(t, points), "--follows", text(t, follows)}
	s.On()
	t.Cleanup(s.Off)
	return s
}

func text(t testing.TB, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// On gives the interface power, at the address it always had.
func (s *Interface) On() {
	s.t.Helper()
	s.cmd = exec.CommandContext(s.t.Context(), s.args[0], s.args[1:]...) //nolint:gosec // arguments of the test
	s.cmd.Stdout, s.cmd.Stderr = os.Stderr, os.Stderr
	if err := s.cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	var d net.Dialer
	for range 200 {
		if c, err := d.DialContext(s.t.Context(), "tcp", fmt.Sprintf("127.0.0.1:%d", s.control)); err == nil {
			_ = c.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.t.Fatal("the simulated interface does not start")
}

// Off takes the power away: it says nothing to anybody.
func (s *Interface) Off() {
	_ = s.cmd.Process.Kill()
	_ = s.cmd.Wait()
}

// Set has a device send a new value of an address.
func (s *Interface) Set(ga string, value interface{}) {
	s.t.Helper()
	s.get("/set", url.Values{"ga": {ga}, "value": {text(s.t, value)}})
}

// Send has a device send these bytes to an address.
func (s *Interface) Send(ga, hex string) {
	s.t.Helper()
	s.get("/send", url.Values{"ga": {ga}, "hex": {hex}})
}

// Mute has an address answer no read from now on.
func (s *Interface) Mute(ga string) {
	s.t.Helper()
	s.get("/mute", url.Values{"ga": {ga}})
}

// CloseTunnel has the interface close the tunnel.
func (s *Interface) CloseTunnel() {
	s.t.Helper()
	s.get("/close", nil)
}

// State is what the bus holds and what was asked of it.
type State struct {
	Values map[string]interface{} `json:"values"`
	Writes []struct {
		GA    string      `json:"ga"`
		Value interface{} `json:"value"`
	} `json:"writes"`
	Reads     map[string]int `json:"reads"`
	Tunnels   int            `json:"tunnels"`
	Connected bool           `json:"connected"`
}

// State asks the simulator what happened.
func (s *Interface) State() (st State) {
	s.t.Helper()
	if err := json.Unmarshal(s.get("/state", nil), &st); err != nil {
		s.t.Fatal(err)
	}
	return st
}

func (s *Interface) get(path string, query url.Values) []byte {
	s.t.Helper()
	req, err := http.NewRequestWithContext(s.t.Context(), http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d%s?%s", s.control, path, query.Encode()), http.NoBody)
	if err != nil {
		s.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		s.t.Fatalf("the simulator answers %s to %s: %s (%v)", resp.Status, path, b, err)
	}
	return b
}
