// Package redistest gives a test a Redis of its own. Test code only.
package redistest

import (
	"context"
	"net"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/redis"
)

// Server is a redis-server of one test.
type Server struct {
	Port int
	cmd  *exec.Cmd
}

// Start runs a redis-server, empty and without persistence, until the end of
// the test. The test is skipped where the program is not installed.
func Start(t *testing.T) *Server {
	t.Helper()
	if _, err := exec.LookPath("redis-server"); err != nil {
		t.Skip("redis-server is not installed")
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Port: ln.Addr().(*net.TCPAddr).Port}
	_ = ln.Close()
	s.Run(t)
	t.Cleanup(s.Stop)
	return s
}

// Run starts the server again after Stop, empty.
func (s *Server) Run(t *testing.T) {
	t.Helper()
	s.cmd = exec.CommandContext(context.Background(), "redis-server", "--port", strconv.Itoa(s.Port), //nolint:gosec // a port number
		"--bind", "127.0.0.1", "--save", "", "--appendonly", "no", "--dir", t.TempDir())
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := s.Client()
	defer func() { _ = c.Disconnect() }()
	for deadline := time.Now().Add(10 * time.Second); c.Ping() != nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("redis-server does not answer")
		}
	}
}

// Stop ends the server and all it held.
func (s *Server) Stop() {
	if s.cmd == nil {
		return
	}
	_ = s.cmd.Process.Kill()
	_ = s.cmd.Wait()
	s.cmd = nil
}

// Client is a new connection to the server.
func (s *Server) Client() *redis.Client {
	return redis.NewClient(redis.Config{Host: "127.0.0.1", Port: s.Port})
}
