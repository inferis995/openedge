package mqtt

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// These run against a real broker, one that allows anonymous clients:
//
//	OPENEDGE_TEST_MQTT=127.0.0.1:1883
func broker(t *testing.T) Config {
	t.Helper()
	addr := os.Getenv("OPENEDGE_TEST_MQTT")
	if addr == "" {
		t.Skip("OPENEDGE_TEST_MQTT not set")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := strconv.Atoi(port)
	return Config{Host: host, Port: p, CleanSession: true, ClientID: fmt.Sprintf("test-%s-%d", t.Name(), time.Now().UnixNano())}
}

func connect(t *testing.T, c *Client) {
	t.Helper()
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Disconnect(100) })
}

type inbox struct {
	mu   sync.Mutex
	got  []string
	keep []Delivery
}

func (i *inbox) add(d Delivery) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.got = append(i.got, string(d.Payload))
	i.keep = append(i.keep, d)
}

func (i *inbox) wait(t *testing.T, n int) []string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		i.mu.Lock()
		got := append([]string(nil), i.got...)
		i.mu.Unlock()
		if len(got) >= n || time.Now().After(deadline) {
			if len(got) != n {
				t.Fatalf("%d messages arrived, want %d: %v", len(got), n, got)
			}
			return got
		}
	}
}

// What the historian's restart depends on: the broker sends what it queued as
// soon as the client is back, before any subscription, and what was not
// acknowledged comes again.
func TestAPersistentSessionLosesNothingAcrossARestart(t *testing.T) {
	cfg := broker(t)
	topic := "uns/" + cfg.ClientID
	session := cfg
	session.CleanSession, session.ManualAck = false, true
	pub := NewClient(Config{Host: cfg.Host, Port: cfg.Port, CleanSession: true, ClientID: cfg.ClientID + "-pub"})
	connect(t, pub)

	first, in := NewClient(session), &inbox{}
	first.Handle(topic, in.add)
	if err := first.Connect(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond) // the subscription is made in the background
	for _, p := range []string{"stored", "in memory"} {
		if err := pub.PublishQuiet(topic, p, 1, false); err != nil {
			t.Fatal(err)
		}
	}
	in.wait(t, 2)
	in.keep[0].Ack()
	time.Sleep(200 * time.Millisecond)
	first.Disconnect(100) // with "in memory" not acknowledged
	if err := pub.PublishQuiet(topic, "while it was away", 1, false); err != nil {
		t.Fatal(err)
	}

	second, in2 := NewClient(session), &inbox{}
	second.Handle(topic, func(d Delivery) { in2.add(d); d.Ack() })
	connect(t, second)
	got := in2.wait(t, 2)
	if got[0] != "in memory" || got[1] != "while it was away" {
		t.Errorf("came after the restart: %v", got)
	}
}

// The driver's side of an outage: what it published meanwhile arrives, in
// order, without waiting for a new connection, and the value a new subscriber
// finds on the topic is the last one read, not the last one replayed.
func TestTheSpoolIsReplayedAndTheNewestValueStaysRetained(t *testing.T) {
	cfg := broker(t)
	topic := "uns/" + cfg.ClientID
	sub, in := NewClient(Config{Host: cfg.Host, Port: cfg.Port, CleanSession: true, ClientID: cfg.ClientID + "-sub"}), &inbox{}
	connect(t, sub)
	if err := sub.Subscribe(topic+"/#", func(_ string, p []byte) { in.add(Delivery{Payload: p}) }); err != nil {
		t.Fatal(err)
	}

	cfg.SpoolPath = filepath.Join(t.TempDir(), "spool.jsonl")
	drv := NewClient(cfg)
	for i := range 5 { // no connection yet: to the disk
		if err := drv.PublishQuiet(topic+"/moving", fmt.Sprint("old ", i), 1, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := drv.PublishQuiet(topic+"/still", "only", 1, true); err != nil {
		t.Fatal(err)
	}
	if err := drv.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { drv.Disconnect(100) })
	if err := drv.PublishQuiet(topic+"/moving", "now", 1, true); err != nil {
		t.Fatal(err)
	}
	got := in.wait(t, 7)
	next := 0
	for _, g := range got {
		if g == fmt.Sprint("old ", next) {
			next++
		}
	}
	if next != 5 {
		t.Errorf("replayed out of order: %v", got)
	}
	for deadline := time.Now().Add(3 * time.Second); drv.SpoolPending() > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d bytes still in the spool", drv.SpoolPending())
		}
	}

	late, last := NewClient(Config{Host: cfg.Host, Port: cfg.Port, CleanSession: true, ClientID: cfg.ClientID + "-late"}), map[string]string{}
	var mu sync.Mutex
	connect(t, late)
	if err := late.Subscribe(topic+"/#", func(tp string, p []byte) { mu.Lock(); last[tp] = string(p); mu.Unlock() }); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if last[topic+"/still"] != "only" {
		t.Errorf("the value of a topic not published since is %q, want the replayed one", last[topic+"/still"])
	}
	if last[topic+"/moving"] != "now" {
		t.Errorf("the topic's value is %q after the replay, want the newest", last[topic+"/moving"])
	}
}
