package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
	"github.com/ralph/industrial-edge-middleware/internal/utility"
)

// memoryRedis is a Redis that knows GET, MGET and SET, on a port of its own.
type memoryRedis struct {
	mu   sync.Mutex
	keys map[string]string
}

func newMemoryRedis(t *testing.T) (*memoryRedis, *redis.Client) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	m := &memoryRedis{keys: map[string]string{}}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go m.serve(c)
		}
	}()
	c := redis.NewClient(redis.Config{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port})
	t.Cleanup(func() { _ = c.Disconnect() })
	return m, c
}

func (m *memoryRedis) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	r := bufio.NewReader(c)
	read := func() string {
		line, _ := r.ReadString('\n')
		return strings.TrimSpace(line)
	}
	for {
		n, err := strconv.Atoi(strings.TrimPrefix(read(), "*"))
		if err != nil {
			return
		}
		args := make([]string, n)
		for i := range args {
			_ = read() // its length
			args[i] = read()
		}
		if _, err := c.Write([]byte(m.answer(args))); err != nil {
			return
		}
	}
}

func (m *memoryRedis) answer(args []string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch strings.ToUpper(args[0]) {
	case "GET":
		if v, ok := m.keys[args[1]]; ok {
			return fmt.Sprintf("$%d\r\n%s\r\n", len(v), v)
		}
		return "$-1\r\n"
	case "MGET":
		out := fmt.Sprintf("*%d\r\n", len(args)-1)
		for _, k := range args[1:] {
			if v, ok := m.keys[k]; ok {
				out += fmt.Sprintf("$%d\r\n%s\r\n", len(v), v)
			} else {
				out += "$-1\r\n"
			}
		}
		return out
	case "SET":
		m.keys[args[1]] = args[2]
	case "PUBLISH":
		return ":0\r\n"
	case "HELLO":
		return "-ERR unknown command\r\n"
	}
	return "+OK\r\n"
}

// What the broker sends again when core-api or Redis comes back is not news:
// the values of a gateway that is down stay bad.
func TestAKeptMessageIsNotNews(t *testing.T) {
	m, rc := newMemoryRedis(t)
	kept, heard := owners, goodArrivals
	owners = nil
	t.Cleanup(func() { owners, goodArrivals = kept, heard })

	now := time.Now().UnixMilli()
	before := now - time.Hour.Milliseconds()
	ahead := now + 2*time.Hour.Milliseconds() // a clock two hours ahead
	lost := fmt.Sprintf(`{"tag_id":1,"v":5,"ts":%d,"q":2,"qr":"comm_failure","lost":true}`, before)
	good := fmt.Sprintf(`{"tag_id":1,"v":5,"ts":%d,"q":0}`, before)
	message := func(v string, ts int64, q int) string {
		return fmt.Sprintf(`{"tag_id":1,"v":%s,"ts":%d,"q":%d}`, v, ts, q)
	}
	untimed := `{"tag_id":1,"v":%s,"q":%d}`

	for _, c := range []struct {
		what     string
		stored   string
		message  string
		retained bool
		news     bool
	}{
		{"the reading that was lost, again", lost, message("5", before, 0), true, false},
		{"one from before it", lost, message("4", before-1000, 0), true, false},
		{"one that nobody had seen", lost, message("6", before+1000, 0), true, true},
		{"the driver is back with the same reading", lost, message("5", before, 0), false, true},
		{"its time cannot be true, and it says the same", lost, message("5", ahead, 0), true, false},
		{"it has no time, and says the same", lost, fmt.Sprintf(untimed, "5", 0), true, false},
		{"it has no time, and says something else", lost, fmt.Sprintf(untimed, "6", 0), true, true},
		{"it has no time, and has just arrived", lost, fmt.Sprintf(untimed, "5", 0), false, true},
		{"a good value again, without a time", good, fmt.Sprintf(untimed, "5", 0), true, false},
		{"it has gone bad meanwhile", good, fmt.Sprintf(untimed, "5", 2), true, true},
		{"it has another value meanwhile", good, message("7", ahead, 0), true, true},
		{"nothing is known", "", fmt.Sprintf(untimed, "5", 0), true, true},
		{"nothing is known, with a time", "", message("5", before, 0), true, true},
	} {
		m.mu.Lock()
		m.keys = map[string]string{}
		if c.stored != "" {
			m.keys["realtime:1"] = c.stored
		}
		m.mu.Unlock()
		goodArrivals = &utility.ArrivalTracker{}
		handleDataUpdate("uns/1/s/a/l/m/t", []byte(c.message), c.retained, rc)
		m.mu.Lock()
		got := m.keys["realtime:1"]
		_, shadow := m.keys["tag_shadow:1"]
		m.mu.Unlock()
		if (got != c.stored) != c.news || shadow != c.news {
			t.Errorf("%s: %s", c.what, got)
		}
		if at, ok := goodArrivals.Get(1); ok && !c.news && time.Since(at.At) < time.Minute {
			t.Errorf("%s: it counts as heard at %s", c.what, at.At)
		}
		var v liveValue
		if err := json.Unmarshal([]byte(got), &v); err != nil || v.Timestamp > time.Now().UnixMilli() {
			t.Errorf("%s: a value of the future: %s %v", c.what, got, err)
		}
	}
}

// A value still in raw counts is compared in the units of the stored one.
func TestAKeptMessageIsComparedInItsUnits(t *testing.T) {
	m, rc := newMemoryRedis(t)
	kept := owners
	owners = nil
	scalingCache.Store(1, scaling.Config{Enabled: true, RawMax: 100, EuMax: 10})
	t.Cleanup(func() { owners = kept; scalingCache.Delete(1) })
	stored := `{"tag_id":1,"v":5,"ts":1700000000000,"q":2,"lost":true,"eu":true}`
	m.keys["realtime:1"] = stored
	handleDataUpdate("uns/1/s/a/l/m/t", []byte(`{"tag_id":1,"v":50,"q":0}`), true, rc)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.keys["realtime:1"] != stored {
		t.Errorf("50 counts are the 5 that was lost: %s", m.keys["realtime:1"])
	}
}
