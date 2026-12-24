package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/telemetry"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// Alarms and commands must get through whatever the live values are doing,
// and one bad message must not end a worker.
func TestShards(t *testing.T) {
	live := newRealtimeShards("live test", 1, 4)
	hold := make(chan struct{})
	live.offer("a", func() { <-hold })
	time.Sleep(10 * time.Millisecond) // the worker has it
	taken := 0
	start := time.Now()
	for i := 0; i < 100; i++ {
		if live.offer("a", func() {}) {
			taken++
		}
	}
	if taken != 4 || live.dropped.Load() != 96 || time.Since(start) > time.Second {
		t.Errorf("%d taken, %d dropped in %s", taken, live.dropped.Load(), time.Since(start))
	}
	recovered := make(chan struct{})
	stop := make(chan struct{})
	defer close(stop)
	go live.watchDrops(20*time.Millisecond, stop, func() { close(recovered) })
	close(hold)
	select {
	case <-recovered:
	case <-time.After(5 * time.Second):
		t.Error("nobody was told that values were lost")
	}

	alarms := newRealtimeShards("alarm test", 2, 10)
	var mu sync.Mutex
	var got []int
	done := make(chan struct{})
	for i := 0; i < 1000; i++ {
		alarms.run("rule 7", func() {
			if i == 500 {
				panic("an event nobody expected")
			}
			mu.Lock()
			got = append(got, i)
			mu.Unlock()
			if i == 999 {
				close(done)
			}
		})
	}
	<-done
	if len(got) != 999 {
		t.Fatalf("%d of 999 events handled", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i] < got[i-1] {
			t.Fatalf("event %d after %d", got[i], got[i-1])
		}
	}
}

func TestAlarmKeyKeepsARuleTogether(t *testing.T) {
	raise := alarmKey([]byte(`{"event_id":1,"tag_id":4,"definition_id":9,"status":"ACTIVE"}`))
	if clear := alarmKey([]byte(`{"event_id":1,"tag_id":4,"definition_id":9,"status":"CLEARED"}`)); clear != raise {
		t.Errorf("%s and %s", raise, clear)
	}
	if other := alarmKey([]byte(`{"tag_id":4,"definition_id":10}`)); other == raise {
		t.Error("another rule has the same key")
	}
	_ = alarmKey([]byte(`not json`))
}

// fakeUNS is a broker's retained messages.
type fakeUNS struct {
	up       bool
	retained map[string]string
}

func (f *fakeUNS) IsConnected() bool { return f.up }
func (f *fakeUNS) PublishQuiet(topic string, payload interface{}, _ byte, retained bool) error {
	if !f.up {
		return errors.New("not connected")
	}
	if retained {
		f.retained[topic] = payload.(string)
	}
	return nil
}
func (f *fakeUNS) PublishBatch(msgs []mqtt.Message) (int, error) {
	if !f.up {
		return 0, errors.New("not connected")
	}
	for _, m := range msgs {
		f.retained[m.Topic] = string(m.Payload)
	}
	return len(msgs), nil
}

// What core-api computes about the machines is retained on a broker that can
// lose it, or be away when it changes.
func TestKeptPublisher(t *testing.T) {
	b := &fakeUNS{up: true, retained: map[string]string{}}
	k := newKeptPublisher(b)
	_ = k.PublishWithQoS("m1/_state", "running", 1, true)
	_ = k.PublishWithQoS("m1/_events/state", "an event is news, not state", 1, false)
	_ = k.PublishWithQoS("m2/_state", "running", 1, true)
	b.up = false
	if err := k.PublishWithQoS("m1/_state", "stopped", 1, true); err == nil {
		t.Error("published on a broker that is not there")
	}
	k.resend() // too early: nothing to publish on
	b.up, b.retained = true, map[string]string{}
	// The machine m2 was renamed: the Syncer cleared its topic.
	_, _ = syncPublisher{Client: mqtt.NewClient(mqtt.Config{Host: "127.0.0.1", Port: 1, Secondary: true}), kept: k}.
		PublishBatch([]mqtt.Message{{Topic: "m2/_state", Retained: true}})
	k.resend()
	if len(b.retained) != 1 || b.retained["m1/_state"] != "stopped" {
		t.Errorf("on the new broker: %v", b.retained)
	}
}

func TestNamespaceCheck(t *testing.T) {
	const topic = "uns/1/s/a/l/m/temp/_meta"
	a, ok := topics.ParseUNS(topic)
	if !ok {
		t.Fatal(topic)
	}
	yes := func() bool { return true }
	var n namespaceCheck
	n.onMessage(&a, topic, []byte("before any connection"), true)
	n.start()
	n.onMessage(&a, topic, []byte("{}"), true)
	docs := n.collect(yes, 50*time.Millisecond, time.Second)
	if len(docs) != 1 || docs[topic] != uns.Digest([]byte("{}")) {
		t.Errorf("collected %v", docs)
	}
	if docs := n.collect(yes, 50*time.Millisecond, time.Second); docs != nil {
		t.Errorf("a check nobody started found %v", docs)
	}
	n.start()
	if docs := n.collect(func() bool { return false }, 50*time.Millisecond, time.Second); docs != nil {
		t.Errorf("a connection that did not last holds %v: everything would be published again", docs)
	}
	n.start()
	if docs := n.collect(yes, 50*time.Millisecond, time.Second); docs == nil || len(docs) != 0 {
		t.Errorf("an empty broker: %v", docs)
	}
}

// A client that never finishes its headers is let go; an upload and a
// download that take longer than the headers' limit are not.
func TestHTTPServerTimeouts(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/upload", func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		if err != nil || n != 6 {
			http.Error(w, "cut short", http.StatusBadRequest)
			return
		}
		for i := 0; i < 6; i++ {
			_, _ = w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	})
	srv := newHTTPServer("", mux)
	if srv.ReadHeaderTimeout <= 0 || srv.IdleTimeout <= 0 || srv.ReadTimeout != 0 || srv.WriteTimeout != 0 {
		t.Fatalf("header %s idle %s read %s write %s", srv.ReadHeaderTimeout, srv.IdleTimeout, srv.ReadTimeout, srv.WriteTimeout)
	}
	srv.ReadHeaderTimeout = 300 * time.Millisecond
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Shutdown(context.Background()) }()

	slow, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = slow.Close() }()
	_, _ = slow.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\nX-Slow: "))
	_ = slow.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err = bufio.NewReader(slow).ReadByte(); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Error("a connection with half a header is still open")
	}

	pr, pw := io.Pipe()
	go func() {
		for i := 0; i < 6; i++ {
			_, _ = pw.Write([]byte("x"))
			time.Sleep(100 * time.Millisecond)
		}
		_ = pw.Close()
	}()
	res, err := http.Post("http://"+ln.Addr().String()+"/upload", "application/octet-stream", pr) //nolint:noctx // a test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if body, err := io.ReadAll(res.Body); err != nil || len(body) != 6 {
		t.Errorf("a long transfer was cut: %q %v", body, err)
	}
}

// A handler that panics answers 500 and is counted under its route.
func TestAPanicInAHandlerIsCounted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(recoverRequests())
	r.GET("/api/broken/:id", func(*gin.Context) { panic("boom") })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/broken/7", nil))
	n := testutil.ToFloat64(telemetry.PanicsRecovered.WithLabelValues("http GET /api/broken/:id"))
	if w.Code != http.StatusInternalServerError || n != 1 {
		t.Fatalf("answered %d, counted %v", w.Code, n)
	}
}
