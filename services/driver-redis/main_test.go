package main

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig/certtest"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/rediskey"
)

type options = map[string]interface{}

var tag = drivertest.Tag

// server is a real Redis; the test plays the program that writes in it.
type server struct {
	t    *testing.T
	port int
	args []string
	cmd  *exec.Cmd
	*redis.Client
}

func newServer(t *testing.T, args ...string) *server {
	t.Helper()
	if _, err := exec.LookPath("redis-server"); err != nil {
		t.Skip("redis-server is not installed")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // local
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	socket := filepath.Join(dir, "s")
	s := &server{t: t, port: l.Addr().(*net.TCPAddr).Port}
	_ = l.Close()
	s.args = append([]string{"--port", strconv.Itoa(s.port), "--bind", "127.0.0.1", "--dir", dir, "--save", "", "--unixsocket", socket,
		"--logfile", filepath.Join(dir, "log")}, args...)
	// Not on the port the driver uses, so that its connections can be counted.
	s.Client = redis.NewClient(&redis.Options{Network: "unix", Addr: socket})
	t.Cleanup(func() { _ = s.Close() })
	s.start()
	t.Cleanup(func() { s.stop() })
	return s
}

func (s *server) start() {
	s.t.Helper()
	s.cmd = exec.Command("redis-server", s.args...) //nolint:gosec,noctx // it lives as long as the test, its driver included
	if err := s.cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	if !drivertest.Eventually(func() bool { return s.Ping(context.Background()).Err() == nil }) {
		s.t.Fatal("redis-server does not start")
	}
}

func (s *server) stop() {
	_ = s.cmd.Process.Kill()
	_ = s.cmd.Wait()
}

func (s *server) run(args ...interface{}) interface{} {
	s.t.Helper()
	v, err := s.Do(s.t.Context(), args...).Result()
	if err != nil {
		s.t.Fatalf("%v: %v", args, err)
	}
	return v
}

// clients are the addresses of who is connected to the port.
func (s *server) clients() string {
	s.t.Helper()
	var out []string
	for _, line := range strings.Split(fmt.Sprint(s.run("CLIENT", "LIST")), "\n") {
		for _, f := range strings.Fields(line) {
			if strings.HasPrefix(f, "addr=127.0.0.1") {
				out = append(out, f)
			}
		}
	}
	return strings.Join(out, " ")
}

func (s *server) gateway(more options) options {
	c := options{"host": "127.0.0.1", "port": s.port}
	for k, v := range more {
		c[k] = v
	}
	return c
}

func start(t *testing.T, connection options, tags ...models.Tag) *drivertest.Bench {
	t.Helper()
	return drivertest.Start(t, "redis", newProtocol, connection, tags...)
}

func problem(b *drivertest.Bench, tag int) string {
	for _, p := range b.Runtime.Status().Problems {
		if p.Tag == tag {
			return p.Message
		}
	}
	return ""
}

func TestReading(t *testing.T) {
	src := newServer(t)
	src.run("MSET", "real", "21.5", "int", "-7", "big", "18446744073709551615", "yes", "true", "one", "1", "text", "fermo è", "err", "ERR", "nan", "nan",
		"wide", "70000", "a#b", "5", "void", "")
	src.run("HSET", "oven1", "temp", "180.25", "on", "0", "state", "x")
	src.run("RPUSH", "list", "1")
	b := start(t, src.gateway(nil),
		tag(1, "real", "REAL"), tag(2, "int", "INT"), tag(3, "big", "ULINT"), tag(4, "yes", "BOOL"), tag(5, "one", "BOOL"), tag(6, "text", "STRING"),
		tag(7, `a\#b`, "DINT"), tag(8, "oven1#temp", "REAL"), tag(9, "oven1#on", "BOOL"), tag(10, "oven1#state", "STRING"),
		tag(11, "real", "LREAL"), // the same key twice
		tag(20, "err", "REAL"), tag(21, "nan", "REAL"), tag(22, "wide", "INT"), tag(23, "missing", "REAL"), tag(24, "oven1#missing", "REAL"),
		tag(25, "oven1", "REAL"), tag(26, "real#x", "REAL"), tag(27, "list", "REAL"), tag(28, "void", "REAL"),
		tag(30, "a#b#c", "REAL"), tag(31, "oven1#", "REAL"),
	)
	b.WantState("online")
	for id, want := range map[int]interface{}{1: 21.5, 2: -7, 3: uint64(18446744073709551615), 4: true, 5: true, 6: "fermo è", 7: 5, 8: 180.25, 9: false,
		10: "x", 11: 21.5} {
		b.Want(id, want)
	}
	for id, reason := range map[int]string{20: models.ReasonConfig, 21: models.ReasonSensor, 22: models.ReasonConfig, 23: models.ReasonNoData, 24: models.ReasonNoData,
		25: models.ReasonNoData, 26: models.ReasonConfig, 27: models.ReasonNoData, 28: models.ReasonConfig, 30: models.ReasonConfig, 31: models.ReasonConfig} {
		b.WantBad(id, nil, reason)
	}
	for id, want := range map[int]string{20: "ERR", 23: `"missing"`, 24: `"oven1" has no field "missing"`, 25: "key#field", 26: "WRONGTYPE"} {
		if !strings.Contains(problem(b, id), want) {
			t.Errorf("tag %d: %q does not say %q", id, problem(b, id), want)
		}
	}

	// A program that stopped, with keys that expire: the value goes bad, once,
	// and keeps the last one.
	src.run("DEL", "real")
	b.WantBad(1, 21.5, models.ReasonNoData)
	n := len(b.Samples(1))
	time.Sleep(time.Second)
	if more := len(b.Samples(1)); more != n {
		t.Errorf("a missing key was published %d more times", more-n)
	}
	src.run("SET", "real", "22")
	b.Want(1, 22)
}

func TestServerLostAndBack(t *testing.T) {
	src := newServer(t)
	src.run("SET", "a", "1")
	b := start(t, src.gateway(nil), tag(1, "a", "REAL"))
	b.Want(1, 1)
	src.stop()
	b.WantBad(1, 1, models.ReasonComm)
	b.WantState("error")
	if res := b.Write(1, 2); res.Success {
		t.Errorf("a write without a server: %+v", res)
	}
	src.start() // empty: it saved nothing
	b.WantState("online")
	b.WantBad(1, 1, models.ReasonNoData)
	src.run("SET", "a", "3")
	b.Want(1, 3)

	// It has the connection and does not answer.
	_ = src.cmd.Process.Signal(syscall.SIGSTOP)
	b.WantBad(1, 3, models.ReasonComm)
	_ = src.cmd.Process.Signal(syscall.SIGCONT)
	b.Want(1, 3)

	// It closes a connection that is not used, which is not an interruption.
	drops := b.Runtime.Status().Drops
	src.run("CLIENT", "KILL", "TYPE", "normal")
	src.run("SET", "a", "4")
	b.Want(1, 4)
	if d := b.Runtime.Status().Drops; d != drops {
		t.Errorf("a connection made again was %d interruptions", d-drops)
	}
}

func TestChanges(t *testing.T) {
	src, other := newServer(t), newServer(t)
	src.run("MSET", "a", "1", "b", "2")
	other.run("MSET", "a", "10", "b", "20")
	b := start(t, src.gateway(nil), tag(1, "a", "REAL"))
	b.Want(1, 1)
	before := src.clients()
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) {
		(*tags)[0].Code = "b"
		*tags = append(*tags, tag(2, "a", "REAL"))
	})
	b.Want(1, 2)
	b.Want(2, 1)
	if after := src.clients(); after != before {
		t.Errorf("a change of the tags made a new connection: %s, then %s", before, after)
	}
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["port"] = other.port })
	b.Want(1, 20)
	b.Want(2, 10)
	if left := src.clients(); left != "" {
		t.Errorf("the old server still has %s", left)
	}
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig["db"] = 3 })
	b.WantBad(1, 20, models.ReasonNoData)
}

func TestWrites(t *testing.T) {
	src := newServer(t)
	src.run("SET", "speed", "1", "EX", "1000")
	src.run("HSET", "drive", "run", "0")
	src.run("RPUSH", "list", "a")
	b := start(t, src.gateway(nil),
		tag(1, "speed", "REAL"), tag(2, "drive#run", "BOOL"), tag(3, "recipe", "STRING"), tag(4, "count", "DINT"), tag(5, "list", "REAL"), tag(6, "speed#x", "REAL"))
	b.Want(1, 1)
	want := func(want interface{}, args ...interface{}) {
		t.Helper()
		if got := src.run(args...); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%v is %v, want %v", args, got, want)
		}
	}
	b.MustWrite(1, 1e6)
	want("1000000", "GET", "speed")
	if left := src.run("TTL", "speed").(int64); left < 900 {
		t.Errorf("the key expires in %d s: the write took its expiry away", left)
	}
	b.MustWrite(2, true)
	want("1", "HGET", "drive", "run")
	b.MustWrite(3, "Ricetta è 12")
	b.MustWrite(4, -70000) // a key that is not there yet
	want("-70000", "GET", "count")
	for id, message := range map[int]string{5: "WRONGTYPE", 6: "WRONGTYPE"} {
		if res := b.Write(id, 1); res.Success || !strings.Contains(res.Message, message) {
			t.Errorf("tag %d: %+v", id, res)
		}
	}
	want("list", "TYPE", "list")
	if res := b.Write(4, 1.5); res.Success {
		t.Errorf("half a DINT: %+v", res)
	}
}

// A user that cannot read everything, and one that does not exist.
func TestLogin(t *testing.T) {
	src := newServer(t)
	src.run("ACL", "SETUSER", "scada", "on", ">openedge", "%R~line:*", "+@read", "+@connection", "+set", "+hset")
	src.run("ACL", "SETUSER", "default", "resetpass", ">other")
	src.run("MSET", "line:a", "1", "line:b", "2", "secret", "3")
	src.run("HSET", "hash", "a", "1")
	connection := src.gateway(options{"username": "scada", "password": "openedge"})
	b := start(t, connection, tag(1, "line:a", "REAL"), tag(2, "secret", "REAL"), tag(3, "line:b", "REAL"), tag(4, "hash#a", "REAL"))
	b.Want(1, 1)
	b.Want(3, 2)
	b.WantBad(2, nil, models.ReasonDevice)
	b.WantBad(4, nil, models.ReasonDevice)
	b.WantState("online")
	if res := b.Write(1, 5); res.Success || !strings.Contains(res.Message, "not allowed") {
		t.Errorf("a write that is not allowed: %+v", res)
	}
	for _, c := range []options{{"username": "scada", "password": "wrong"}, {}} {
		refused := start(t, src.gateway(c), tag(1, "line:a", "REAL"))
		refused.WantState("error")
		refused.WantBad(1, nil, models.ReasonComm)
		t.Log(refused.Problems())
	}
	// The rights that the documentation asks for.
	src.run("ACL", "SETUSER", "scada", "resetkeys", "~line:*")
	b.MustWrite(1, 5)
	// The password alone is the default user's.
	b = start(t, src.gateway(options{"password": "other"}), tag(1, "secret", "REAL"))
	b.Want(1, 3)
}

func TestTLS(t *testing.T) {
	certs := certtest.New(t)
	l, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // local
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	src := newServer(t, "--tls-port", strconv.Itoa(port), "--tls-ca-cert-file", certs.Path("ca.pem"),
		"--tls-cert-file", certs.Path("server.pem"), "--tls-key-file", certs.Path("server.key"))
	src.run("SET", "a", "1")
	secure := options{"host": "127.0.0.1", "port": port, "tls": true, "tls_ca": certs.Text("ca.pem"),
		"tls_cert": certs.Text("client.pem"), "tls_private_key": certs.Text("client.key")}
	b := start(t, secure, tag(1, "a", "REAL"))
	b.Want(1, 1)
	delete(secure, "tls_ca")
	b = start(t, secure, tag(1, "a", "REAL"))
	b.WantState("error")
	if p := b.Problems(); !strings.Contains(p, "tls_ca") {
		t.Errorf("an unknown authority: %s", p)
	}
}

func TestThousandsOfKeys(t *testing.T) {
	const n = 5000
	src := newServer(t)
	tags := make([]models.Tag, n)
	pipe := src.Pipeline()
	for i := range n {
		key := fmt.Sprintf("k%d", i)
		if i%2 == 0 {
			tags[i] = tag(i+1, key, "DINT")
			pipe.Set(t.Context(), key, i, 0)
		} else {
			hash := fmt.Sprintf("h%d", i%7)
			tags[i] = tag(i+1, hash+"#"+key, "DINT")
			pipe.HSet(t.Context(), hash, key, i)
		}
	}
	if _, err := pipe.Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
	src.run("CONFIG", "RESETSTAT")
	b := start(t, src.gateway(nil), tags...)
	for i := range n {
		b.Want(i+1, i)
	}
	stats := fmt.Sprint(src.run("INFO", "commandstats"))
	if strings.Contains(stats, "cmdstat_get:") || !strings.Contains(stats, "cmdstat_mget:") || !strings.Contains(stats, "cmdstat_hmget:") {
		t.Errorf("the keys are not read together: %s", stats)
	}
}

func TestConfig(t *testing.T) {
	for _, c := range []struct {
		want       string // what the message must name
		connection options
	}{
		{"host", options{}},
		{"redis://", options{"host": "redis://plant"}},
		{"port", options{"host": "plant", "port": 0}},
		{"db", options{"host": "plant", "db": "first"}},
		{"db", options{"host": "plant", "db": -1}},
		{"password", options{"host": "plant", "username": "u"}},
		{"tls", options{"host": "plant", "tls_insecure": true}},
	} {
		if _, err := rediskey.ParseConfig(c.connection); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v; the message must name %q", c.connection, err, c.want)
		}
	}
	o, err := rediskey.ParseConfig(options{"host": "plant", "port": "6380", "db": 2.0, "password": "p"})
	if err != nil || o.Addr != "plant:6380" || o.DB != 2 || o.Password != "p" {
		t.Errorf("%+v, %v", o, err)
	}
}
