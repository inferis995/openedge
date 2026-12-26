package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"

	"github.com/ralph/industrial-edge-middleware/internal/redistest"
)

// kept are the current values a test's Redis holds, by key.
type kept map[string]string

func (k kept) GetMany([]string) (map[string]string, error) { return k, nil }

// wsServe is a server that streams feed to its one client, and closes ended
// when it has let go of it.
func wsServe(t *testing.T, timings wsTimings, now kept, feed <-chan *redis.Message) (url string, ended <-chan struct{}) {
	t.Helper()
	done := make(chan struct{})
	h := NewRealtimeHandler(nil, nil)
	f := newWSFeed(1, now, nil)
	go f.run(t.Context(), feed)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := h.newUpgrader()
		conn, err := u.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		c := &wsConn{conn: conn, out: newWSOutbox(), timings: timings}
		f.join(c)
		c.run(context.Background(), f.ask)
		f.leave(c)
		close(done)
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http"), done
}

func value(tag, v int, pad string) *redis.Message {
	return &redis.Message{Payload: fmt.Sprintf(`{"kind":"values","values":[{"tag_id":%d,"org_id":1,"v":%d,"ts":1,"q":0,"pad":%q}]}`, tag, v, pad)}
}

// wsMessage is a message as a client reads it.
type wsMessage struct {
	Kind   string `json:"kind"`
	Values []struct {
		Tag int `json:"tag_id"`
		V   int `json:"v"`
	} `json:"values"`
}

// Values, alarm events and a ping every millisecond on the same connection:
// with two writers the library panics ("concurrent write to websocket
// connection") and the race detector complains.
func TestWebSocketHasOneWriter(t *testing.T) {
	feed := make(chan *redis.Message)
	url, ended := wsServe(t, wsTimings{ping: time.Millisecond, pong: 5 * time.Second, write: 5 * time.Second}, nil, feed)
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
		var m wsMessage
		if err := json.Unmarshal(msg, &m); err != nil {
			t.Fatalf("%v: %s", err, msg)
		}
		if m.Kind == "alarm" {
			alarms++
			continue
		}
		for _, v := range m.Values {
			if v.V <= last[v.Tag] {
				t.Fatalf("tag %d went from %d back to %d", v.Tag, last[v.Tag], v.V)
			}
			last[v.Tag] = v.V
			if v.V == rounds {
				finished++
			}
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
	feed := make(chan *redis.Message)
	url, ended := wsServe(t, wsTimings{ping: 50 * time.Millisecond, pong: 10 * time.Second, write: 500 * time.Millisecond}, nil, feed)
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
	for name, leave := range map[string]func(*websocket.Conn){
		"closes": func(c *websocket.Conn) { _ = c.Close() },
		// Nobody reads, so nobody answers the pings either.
		"vanishes": func(*websocket.Conn) {},
	} {
		url, ended := wsServe(t, wsTimings{ping: 50 * time.Millisecond, pong: 300 * time.Millisecond, write: time.Second}, nil, make(chan *redis.Message))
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
	put := func(tag, v int) {
		o.putValues([]wsValue{{tag, json.RawMessage(strconv.Itoa(v))}}, func(int) bool { return true })
	}
	for i := 1; i <= 100; i++ {
		put(7, i)
		put(8, i)
	}
	o.putEvent([]byte(`{"kind":"alarm","tag_id":7}`))
	put(7, 101) // in the place of the one that waits
	var got []string
	for {
		m, ok := o.take()
		if !ok {
			break
		}
		got = append(got, string(m))
	}
	if want := []string{`{"kind":"values","values":[101,100]}`, `{"kind":"alarm","tag_id":7}`}; !slices.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}
	for i := range wsMaxEvents {
		if !o.putEvent([]byte(`{"kind":"alarm"}`)) {
			t.Fatalf("event %d refused", i)
		}
	}
	if o.putEvent([]byte(`{"kind":"alarm"}`)) {
		t.Error("a client may fall behind without end")
	}
}

// A screen that says which tags it shows gets their current values, then
// their changes, and nothing of the others; events always come.
func TestWebSocketOnlyTheTagsAsked(t *testing.T) {
	now := kept{
		"realtime:1": `{"tag_id":1,"org_id":1,"v":10,"ts":1,"q":0}`,
		"realtime:2": `{"tag_id":2,"org_id":1,"v":20,"ts":1,"q":0}`,
		"realtime:3": `{"tag_id":3,"org_id":9,"v":30,"ts":1,"q":0}`,
	}
	feed := make(chan *redis.Message)
	url, _ := wsServe(t, wsDefaults, now, feed)
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	next := func() string {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		var m wsMessage
		if err := json.Unmarshal(msg, &m); err != nil {
			t.Fatal(err)
		}
		out := m.Kind
		for _, v := range m.Values {
			out += fmt.Sprintf(" %d=%d", v.Tag, v.V)
		}
		return out
	}
	expect := func(want string) {
		t.Helper()
		if got := next(); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}

	feed <- value(2, 21, "")
	expect("values 2=21")
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"tags":[1,3]}`)); err != nil {
		t.Fatal(err)
	}
	expect("values 1=10")
	feed <- value(2, 22, "")
	feed <- value(1, 11, "")
	expect("values 1=11")
	feed <- &redis.Message{Payload: `{"kind":"alarm","tag_id":2}`}
	expect("alarm")
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"tags":[]}`)); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"tags":[2]}`)); err != nil {
		t.Fatal(err)
	}
	expect("values 2=20")
	feed <- value(1, 12, "")
	feed <- value(2, 23, "")
	expect("values 2=23")
}

// Two screens of one organization cost one subscription, which ends with the
// last of them.
func TestWebSocketFeedIsShared(t *testing.T) {
	c := redistest.Start(t).Client()
	h := NewRealtimeHandler(c, nil)
	one, two := &wsConn{out: newWSOutbox()}, &wsConn{out: newWSOutbox()}
	f := h.watch(1, one)
	if h.watch(1, two) != f {
		t.Fatal("a second feed")
	}
	f.ask(t.Context(), one, []byte(`{"tags":[5]}`)) // taken once subscribed
	if err := c.Publish("realtime_updates:1", value(5, 1, "").Payload); err != nil {
		t.Fatal(err)
	}
	for _, w := range []*wsConn{one, two} {
		select {
		case <-w.out.wake():
		case <-time.After(5 * time.Second):
			t.Fatal("a screen got nothing")
		}
	}
	h.leave(f, one)
	if len(h.feeds) != 1 {
		t.Error("the feed ended with a screen still there")
	}
	h.leave(f, two)
	if len(h.feeds) != 0 {
		t.Error("the feed outlived its screens")
	}
}

// The live values followed only the addresses in ALLOWED_ORIGINS: from the
// server's own IP, or behind HTTPS on the plant's network, they never came.
func TestWebSocketFromTheServersOwnPages(t *testing.T) {
	feed := make(chan *redis.Message)
	url, _ := wsServe(t, wsDefaults, nil, feed)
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
