// Package opcuasim runs an OPC UA server for the tests: Python's asyncua, which
// shares no code with the library the driver uses.
package opcuasim

import (
	"bufio"
	_ "embed" // the server's source
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

//go:embed server.py
var script string

// Server is a server that runs.
type Server struct {
	Port int

	t    testing.TB
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Scanner
	down bool
}

func python(t testing.TB) string {
	for _, key := range []string{"OPENEDGE_OPCUA_PYTHON", "OPENEDGE_BACNET_PYTHON"} {
		//nolint:gosec // the interpreter the tests are configured with
		if py := os.Getenv(key); py != "" && exec.CommandContext(t.Context(), py, "-c", "import asyncua").Run() == nil {
			return py
		}
	}
	t.Skip("OPENEDGE_OPCUA_PYTHON is not a Python with asyncua")
	return ""
}

// Start runs a server on a free port until the test ends. The arguments are
// server.py's.
func Start(t testing.TB, args ...string) *Server {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Port: l.Addr().(*net.TCPAddr).Port, t: t}
	_ = l.Close()
	s.Run(args...)
	t.Cleanup(s.Stop)
	return s
}

// Run starts the server again after Stop, on the same port.
func (s *Server) Run(args ...string) {
	s.t.Helper()
	//nolint:gosec // as above
	s.cmd = exec.CommandContext(s.t.Context(), python(s.t), append([]string{"-c", script, "--port", strconv.Itoa(s.Port)}, args...)...)
	s.cmd.Stderr = os.Stderr
	var err error
	if s.in, err = s.cmd.StdinPipe(); err != nil {
		s.t.Fatal(err)
	}
	out, err := s.cmd.StdoutPipe()
	if err != nil {
		s.t.Fatal(err)
	}
	if err := s.cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	s.out, s.down = bufio.NewScanner(out), false
	slow := time.AfterFunc(time.Minute, func() { _ = s.cmd.Process.Kill() })
	defer slow.Stop()
	if !s.out.Scan() || s.out.Text() != "ready" {
		s.t.Fatalf("the test server did not start: %q", s.out.Text())
	}
}

// Stop ends the server as a power cut does.
func (s *Server) Stop() {
	if !s.down {
		_ = s.cmd.Process.Kill()
		_ = s.cmd.Wait()
		s.down = true
	}
}

// Endpoint is the server's address.
func (s *Server) Endpoint() string { return fmt.Sprintf("opc.tcp://127.0.0.1:%d", s.Port) }

// Do has the server execute a command (see server.py) and gives its answer.
func (s *Server) Do(what string, args ...interface{}) interface{} {
	s.t.Helper()
	line, err := json.Marshal(append([]interface{}{what}, args...))
	if err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.in.Write(append(line, '\n')); err != nil {
		s.t.Fatal(err)
	}
	if !s.out.Scan() {
		s.t.Fatalf("the test server is gone: %v", s.out.Err())
	}
	var answer struct {
		Value interface{} `json:"value"`
		Error string      `json:"error"`
	}
	if err := json.Unmarshal(s.out.Bytes(), &answer); err != nil || answer.Error != "" {
		s.t.Fatalf("%s %v: %s %v", what, args, answer.Error, err)
	}
	return answer.Value
}
