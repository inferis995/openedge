package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
)

// wsTimings shortens a connection's timings for one test.
func wsTimings(t *testing.T, ping, pong, write time.Duration) {
	t.Helper()
	p, o, w := wsPingEvery, wsPongWait, wsWriteTimeout
	wsPingEvery, wsPongWait, wsWriteTimeout = ping, pong, write
	t.Cleanup(func() { wsPingEvery, wsPongWait, wsWriteTimeout = p, o, w })
}

// wsServe is a server that streams feed to its one client, and closes ended
// when it has let go of it.
func wsServe(t *testing.T, feed <-chan *redis.Message) (url string, ended <-chan struct{}) {
	t.Helper()
	done := make(chan struct{})
	h := NewRealtimeHandler(nil, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := h.newUpgrader()
		conn, err := u.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		h.serve(context.Background(), conn, feed)
		close(done)
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http"), done
}

func value(tag, v int, pad string) *redis.Message {
	return &redis.Message{Payload: fmt.Sprintf(`{"tag_id":%d,"org_id":1,"v":%d,"ts":1,"q":192,"pad":%q}`, tag, v, pad)}
}

// Values, alarm events and a ping every millisecond on the same connection:
// with two writers the library panics ("concurrent write to websocket
// connection") and the race detector complains.
func TestWebSocketHasOneWriter(t *testing.T) {
	wsTimings(t, time.Millisecond, 5*time.Second, 5*time.Second)
	feed := make(chan *redis.Message)
	url, ended := wsServe(t, feed)
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	pings := 0
	conn.SetPingHandler(func(d string) error {
		pings++
		return conn.WriteControl(websocket.PongMessage, []byte(d), time.Now().Add(time.Second))
	})

	const tags, rounds = 20, 500
	go func() {
		for i := 1; i <= rounds; i++ {
			for tag := 1; tag <= tags; tag++ {
				feed <- value(tag, i, "")
			}
			if i%50 == 0 {
				feed <- &redis.Message{Payload: fmt.Sprintf(`{"definition_id":%d,"kind":"alarm","tag_id":1}`, i)}
			}
		}
	}()

	last := map[int]int{}
	alarms := 0
	_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	for finished := 0; finished < tags || alarms < rounds/50; {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("after %d pings: %v", pings, err)
		}
		var m struct {
			Kind string `json:"kind"`
			Tag  int    `json:"tag_id"`
			V    int    `json:"v"`
		}
		if err := json.Unmarshal(msg, &m); err != nil {
			t.Fatalf("%v: %s", err, msg)
		}
		if m.Kind == "alarm" {
			alarms++
			continue
		}
		if m.V <= last[m.Tag] {
			t.Fatalf("tag %d went from %d back to %d", m.Tag, last[m.Tag], m.V)
		}
		last[m.Tag] = m.V
		if m.V == rounds {
			finished++
		}
	}
	if pings == 0 {
		t.Error("no ping arrived: the test did not exercise what it is for")
	}
	_ = conn.Close()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the handler outlived its client")
	}
}

// A client that stops reading must not hold up whoever produces the values,
// and is closed when a write has been stuck for the write timeout.
func TestWebSocketSlowClient(t *testing.T) {
	wsTimings(t, 50*time.Millisecond, 10*time.Second, 500*time.Millisecond)
	feed := make(chan *redis.Message)
	url, ended := wsServe(t, feed)
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	pad := strings.Repeat("x", 64<<10)
	deadline := time.After(10 * time.Second)
	for i := 0; ; i++ {
		start := time.Now()
		select {
		case feed <- value(i%500, i, pad):
			if d := time.Since(start); d > 200*time.Millisecond {
				t.Fatalf("the client held up the producer for %s", d)
			}
		case <-ended:
			return
		case <-deadline:
			t.Fatal("a client that never reads was never closed")
		}
	}
}

// A client that closes, and one that vanishes without closing, free what
// they hold even when there is nothing to send them.
func TestWebSocketGoneClient(t *testing.T) {
	wsTimings(t, 50*time.Millisecond, 300*time.Millisecond, time.Second)
	for name, leave := range map[string]func(*websocket.Conn){
		"closes": func(c *websocket.Conn) { _ = c.Close() },
		// Nobody reads, so nobody answers the pings either.
		"vanishes": func(*websocket.Conn) {},
	} {
		url, ended := wsServe(t, make(chan *redis.Message))
		conn, _, err := websocket.DefaultDialer.Dial(url, nil)
		if err != nil {
			t.Fatal(err)
		}
		leave(conn)
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Errorf("%s: the handler is still there", name)
		}
		_ = conn.Close()
	}
}

func TestWebSocketOutbox(t *testing.T) {
	o := newWSOutbox()
	for i := 1; i <= 100; i++ {
		o.put([]byte(value(7, i, "").Payload))
		o.put([]byte(value(8, i, "").Payload))
	}
	o.put([]byte(`{"kind":"alarm","tag_id":7}`))
	var got []string
	for {
		m, ok := o.take()
		if !ok {
			break
		}
		got = append(got, string(m))
	}
	if len(got) != 3 || !strings.Contains(got[0], `"tag_id":7,"org_id":1,"v":100`) ||
		!strings.Contains(got[1], `"tag_id":8,"org_id":1,"v":100`) || !strings.Contains(got[2], "alarm") {
		t.Fatalf("waiting: %q", got)
	}
	for i := 0; i < wsMaxEvents; i++ {
		if !o.put([]byte(`{"kind":"alarm"}`)) {
			t.Fatalf("event %d refused", i)
		}
	}
	if o.put([]byte(`{"kind":"alarm"}`)) {
		t.Error("a client may fall behind without end")
	}
}

// The live values followed only the addresses in ALLOWED_ORIGINS: from the
// server's own IP, or behind HTTPS on the plant's network, they never came.
func TestWebSocketFromTheServersOwnPages(t *testing.T) {
	feed := make(chan *redis.Message)
	url, _ := wsServe(t, feed)
	own := "http" + strings.TrimPrefix(url, "ws")
	conn, _, err := websocket.DefaultDialer.Dial(url, http.Header{"Origin": {own}})
	if err != nil {
		t.Fatalf("a page of this server is refused: %v", err)
	}
	_ = conn.Close()

	h := NewRealtimeHandler(nil, []string{"https://portal.example.com"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := h.newUpgrader()
		if c, err := u.Upgrade(w, r, nil); err == nil {
			_ = c.Close()
		}
	}))
	defer srv.Close()
	for origin, want := range map[string]int{
		"https://portal.example.com": http.StatusSwitchingProtocols,
		"https://evil.example":       http.StatusForbidden,
	} {
		c, resp, _ := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), http.Header{"Origin": {origin}})
		if c != nil {
			_ = c.Close()
		}
		if resp == nil || resp.StatusCode != want {
			t.Errorf("%s: %v, want %d", origin, resp, want)
		}
	}
}
