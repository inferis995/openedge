package main

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt/mqtttest"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// listeningFor is a server that has heard the plant for d.
func listeningFor(d time.Duration) *hearing {
	h := &hearing{}
	h.note(true)
	h.since = h.since.Add(-d)
	return h
}

func TestHearing(t *testing.T) {
	h := &hearing{}
	if h.forAtLeast(0) {
		t.Error("it has not begun")
	}
	h = listeningFor(5 * time.Minute)
	h.note(true) // goes on
	if !h.forAtLeast(5*time.Minute) || h.forAtLeast(6*time.Minute) {
		t.Error("since the beginning, not since the last look")
	}
	h.note(false)
	h.note(true)
	if h.forAtLeast(time.Second) {
		t.Error("what was missed in between is not silence")
	}
}

// eventually waits for ok, which is looked at more often than the watch does.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 1000 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(what)
}

// The server hears the plant while its broker gives it the values, and only
// the active one of a pair does.
func TestHearingFollowsTheBrokerAndTheRole(t *testing.T) {
	b := mqtttest.New(t)
	b.Refuse(topics.UNSFilter, true)
	b.Start()
	c := mqtt.NewClient(mqtt.Config{Host: b.Host, Port: b.Port, ClientID: "hearing", CleanSession: true, AutoReconnect: true})
	_ = c.Subscribe(topics.UNSFilter, func(string, []byte) {})
	t.Cleanup(func() { c.Disconnect(50) })

	watch := func(node *cluster.Node) *hearing {
		h := &hearing{}
		go h.watch(t.Context(), c, node, 20*time.Millisecond)
		return h
	}
	single := watch(&cluster.Node{})
	hears := func() bool { return single.forAtLeast(0) }
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if hears() {
		t.Fatal("the broker refused the values")
	}
	b.Refuse(topics.UNSFilter, false)
	c.Refresh(topics.UNSFilter)
	eventually(t, "connected and subscribed, it hears", hears)
	b.Stop()
	eventually(t, "without a broker it does not", func() bool { return !hears() })
	b.Start()
	eventually(t, "the broker is back", hears)

	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// Nobody of that name holds the lock of the active server.
	standby := &cluster.Node{DB: db, Mode: "shared", Name: "hearing-test-standby"}
	if role, oerr := standby.Observe(context.Background()); oerr != nil || role != cluster.Standby {
		t.Fatalf("%s %v", role, oerr)
	}
	other := watch(standby)
	time.Sleep(200 * time.Millisecond)
	if other.forAtLeast(0) {
		t.Error("the standby hears a broker where nobody publishes")
	}
}
