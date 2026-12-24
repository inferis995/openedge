package mqtt_test

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt/mqtttest"
	"github.com/ralph/industrial-edge-middleware/internal/telemetry"
)

func waitFor(t *testing.T, what string, d time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("still waiting after %s for %s", d, what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func newClient(b *mqtttest.Broker, id string) *mqtt.Client {
	return mqtt.NewClient(mqtt.Config{Host: b.Host, Port: b.Port, ClientID: id, CleanSession: true, AutoReconnect: true})
}

// A client that starts before its broker subscribes when the broker comes:
// before, Subscribe failed, forgot the topic, and the client connected later
// and heard nothing for the rest of its life.
func TestSubscribeBeforeTheBrokerIsThere(t *testing.T) {
	b := mqtttest.New(t)
	c := newClient(b, "early")
	defer c.Disconnect(50)
	go func() { _ = c.Connect() }() // no broker: waits, and keeps trying
	time.Sleep(100 * time.Millisecond)

	var got atomic.Int32
	if err := c.Subscribe("sys/alarms/#", func(string, []byte) { got.Add(1) }); err != nil {
		t.Fatalf("a subscription declared without a broker is not an error: %v", err)
	}
	if n := len(c.Unsubscribed()); n != 1 {
		t.Fatalf("%d subscriptions reported missing, want 1", n)
	}
	if c.IsConnected() {
		t.Fatal("connected to a broker that is not there")
	}
	b.Start()
	waitFor(t, "the subscription", 12*time.Second, func() bool { return b.Subscribers("sys/alarms/#") == 1 })
	waitFor(t, "the acknowledgement", time.Second, func() bool { return len(c.Unsubscribed()) == 0 })
	b.Publish("sys/alarms/1/x", "{}", false)
	waitFor(t, "the message", 2*time.Second, func() bool { return got.Load() == 1 })
	if n := b.Subscribes("sys/alarms/#"); n != 1 {
		t.Fatalf("subscribed %d times on one connection, want once", n)
	}
}

// The broker restarting many times: every subscription is made once per
// connection, each message arrives once, and nothing accumulates.
func TestSubscriptionsSurviveManyRestarts(t *testing.T) {
	b := mqtttest.New(t)
	b.Start()
	c := newClient(b, "restarts")
	defer c.Disconnect(50)
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	var got, hooks atomic.Int32
	for _, f := range []string{"uns/#", "sys/alarms/#", "sys/health/#"} {
		if err := c.Subscribe(f, func(string, []byte) { got.Add(1) }); err != nil {
			t.Fatal(err)
		}
	}
	c.OnConnected(func() { hooks.Add(1) })
	waitFor(t, "the first connection's hook", time.Second, func() bool { return hooks.Load() == 1 })
	before := runtime.NumGoroutine()

	const restarts = 3
	for i := 1; i <= restarts; i++ {
		b.Stop()
		waitFor(t, "the loss to be noticed", 5*time.Second, func() bool { return !c.IsConnected() })
		b.Start()
		waitFor(t, "every subscription again", 15*time.Second, func() bool {
			return b.Subscribers("uns/#") == 1 && b.Subscribers("sys/alarms/#") == 1 && b.Subscribers("sys/health/#") == 1 &&
				len(c.Unsubscribed()) == 0
		})
		want := got.Load() + 1
		b.Publish("sys/alarms/1/x", "{}", false)
		waitFor(t, "the message", 2*time.Second, func() bool { return got.Load() >= want })
		time.Sleep(30 * time.Millisecond)
		if got.Load() != want {
			t.Fatalf("restart %d: the message was handled %d times", i, got.Load()-want+1)
		}
		waitFor(t, "the hook", time.Second, func() bool { return hooks.Load() == int32(i+1) })
	}
	if n := b.Subscribes("uns/#"); n != restarts+1 {
		t.Errorf("subscribed %d times over %d connections", n, restarts+1)
	}
	waitFor(t, "the goroutines of the old connections to end", 5*time.Second, func() bool { return runtime.NumGoroutine() <= before+3 })
}

// A subscription the broker refuses is reported, kept, and made as soon as
// the broker's rules allow it.
func TestRefusedSubscriptionIsReported(t *testing.T) {
	b := mqtttest.New(t)
	b.Refuse("sys/write/#", true)
	b.Start()
	c := newClient(b, "refused")
	defer c.Disconnect(50)
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	if err := c.Subscribe("sys/write/#", func(string, []byte) {}); err == nil {
		t.Fatal("the broker refused and nobody was told")
	}
	if got := c.Unsubscribed(); len(got) != 1 || got[0] != "sys/write/#" {
		t.Fatalf("missing: %v", got)
	}
	if g := testutil.ToFloat64(telemetry.MQTTSubscriptionsPending); g != 1 {
		t.Fatalf("openedge_mqtt_subscriptions_pending = %v, want 1", g)
	}
	b.Refuse("sys/write/#", false)
	waitFor(t, "the retry", 8*time.Second, func() bool { return b.Subscribers("sys/write/#") == 1 && len(c.Unsubscribed()) == 0 })
	if g := testutil.ToFloat64(telemetry.MQTTSubscriptionsPending); g != 0 {
		t.Fatalf("openedge_mqtt_subscriptions_pending = %v, want 0", g)
	}
}

// A handler that panics on one message does not end the process, nor the
// messages after it.
func TestPanicInAHandler(t *testing.T) {
	b := mqtttest.New(t)
	b.Start()
	c := newClient(b, "panics")
	defer c.Disconnect(50)
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	var good atomic.Int32
	if err := c.Subscribe("sys/alarms/#", func(topic string, _ []byte) {
		if topic == "sys/alarms/bad" {
			panic("unexpected payload")
		}
		good.Add(1)
	}); err != nil {
		t.Fatal(err)
	}
	counter := telemetry.PanicsRecovered.WithLabelValues("mqtt sys/alarms/#")
	before := testutil.ToFloat64(counter)
	b.Publish("sys/alarms/bad", "x", false)
	b.Publish("sys/alarms/good", "x", false)
	waitFor(t, "the message after the bad one", 2*time.Second, func() bool { return good.Load() == 1 })
	if got := testutil.ToFloat64(counter) - before; got != 1 {
		t.Fatalf("counted %v panics, want 1", got)
	}
}

// A connection to somebody else's broker does not move the gauges of the
// platform's.
func TestSecondaryStaysOutOfTheGauges(t *testing.T) {
	b := mqtttest.New(t)
	b.Start()
	main := newClient(b, "main")
	defer main.Disconnect(50)
	if err := main.Connect(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the gauge", time.Second, func() bool { return testutil.ToFloat64(telemetry.MQTTConnected) == 1 })
	cloud := mqtt.NewClient(mqtt.Config{Host: b.Host, Port: b.Port, ClientID: "cloud", CleanSession: true, Secondary: true})
	if err := cloud.Connect(); err != nil {
		t.Fatal(err)
	}
	cloud.Disconnect(50)
	time.Sleep(50 * time.Millisecond)
	if g := testutil.ToFloat64(telemetry.MQTTConnected); g != 1 {
		t.Fatalf("openedge_mqtt_connected = %v after the cloud connection closed, want 1", g)
	}
}
