package redis_test

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/redis"
)

// fakeRedis answers +PONG to PING and +OK to everything else, on a port that
// stays the same when it is stopped and started.
type fakeRedis struct {
	addr  string
	mu    sync.Mutex
	ln    net.Listener
	conns []net.Conn
}

func (f *fakeRedis) start(t *testing.T) {
	t.Helper()
	addr := f.addr
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.ln, f.addr = ln, ln.Addr().String()
	f.mu.Unlock()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			f.mu.Lock()
			f.conns = append(f.conns, c)
			f.mu.Unlock()
			go serveRedis(c)
		}
	}()
}

func (f *fakeRedis) stop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = f.ln.Close()
	for _, c := range f.conns {
		_ = c.Close()
	}
	f.conns = nil
}

func serveRedis(c net.Conn) {
	defer func() { _ = c.Close() }()
	r := bufio.NewReader(c)
	for {
		line, err := r.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "*") {
			return
		}
		n, _ := strconv.Atoi(strings.TrimSpace(line[1:]))
		var args []string
		for i := 0; i < n; i++ {
			if _, err := r.ReadString('\n'); err != nil { // $len
				return
			}
			arg, err := r.ReadString('\n')
			if err != nil {
				return
			}
			args = append(args, strings.TrimSpace(arg))
		}
		answer := "+OK\r\n"
		switch strings.ToUpper(args[0]) {
		case "PING":
			answer = "+PONG\r\n"
		case "HELLO":
			answer = "-ERR unknown command\r\n"
		}
		if _, err := c.Write([]byte(answer)); err != nil {
			return
		}
	}
}

// A watched Redis that goes away makes commands fail at once, not after the
// driver's dials and retries, and they work again by themselves when it is
// back.
func TestWatch(t *testing.T) {
	f := &fakeRedis{}
	f.start(t)
	f.stop() // absent at start
	host, port, _ := net.SplitHostPort(f.addr)
	p, _ := strconv.Atoi(port)
	c := redis.NewClient(redis.Config{Host: host, Port: p})
	defer func() { _ = c.Disconnect() }()

	changes := make(chan bool, 10)
	ctx, cancel := context.WithCancel(context.Background())
	watched := make(chan struct{})
	go func() { c.Watch(ctx, func(up bool, _ error) { changes <- up }); close(watched) }()
	expect := func(want bool) {
		t.Helper()
		select {
		case got := <-changes:
			if got != want {
				t.Fatalf("up = %v, want %v", got, want)
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("no change to up = %v", want)
		}
	}

	expect(false)
	for round := 0; round < 2; round++ {
		start := time.Now()
		for i := 0; i < 1000; i++ {
			if err := c.Set("k", "v", 0); !errors.Is(err, redis.ErrUnavailable) {
				t.Fatalf("set without a server: %v", err)
			}
		}
		if err := c.SetMany(map[string]string{"a": "1"}, 0); !errors.Is(err, redis.ErrUnavailable) {
			t.Fatalf("pipeline without a server: %v", err)
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("1000 commands without a server took %s", d)
		}
		if c.Available() {
			t.Error("Available without a server")
		}
		f.start(t)
		expect(true)
		if err := c.Set("k", "v", 0); err != nil {
			t.Fatalf("set after it came back: %v", err)
		}
		f.stop()
		expect(false)
	}
	cancel()
	select {
	case <-watched:
	case <-time.After(5 * time.Second):
		t.Error("the watcher outlived its context")
	}
}
