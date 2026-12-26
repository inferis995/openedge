package brokerstats

import (
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt/mqtttest"
)

// The broker is not there, then it is, then it goes: the metrics are there
// only while it is.
func TestTheMetricsAreThereWhileTheBrokerIs(t *testing.T) {
	b := mqtttest.New(t)
	s := Watch(&mqtt.Config{Host: b.Host, Port: b.Port, ClientID: "core-api"})
	defer s.Close()
	if n := testutil.CollectAndCount(s); n != 0 {
		t.Fatalf("%d metrics of a broker that is not there", n)
	}
	b.Start()
	b.Publish("$SYS/broker/uptime", "2068 seconds", true)
	b.Publish("$SYS/broker/publish/messages/dropped", "3", true)
	b.Publish("$SYS/broker/version", "mosquitto version 2.1.4", true)
	b.Publish("$SYS/broker/clients/connected", "many", true)
	want := `
		# HELP broker_publish_messages_dropped Messages the broker discarded, for a client that does not keep up or whose queue is full, since it started.
		# TYPE broker_publish_messages_dropped counter
		broker_publish_messages_dropped 3
		# HELP broker_uptime Seconds since the MQTT broker started.
		# TYPE broker_uptime gauge
		broker_uptime 2068
	`
	eventually(t, "the broker's numbers", func() error { return testutil.CollectAndCompare(s, strings.NewReader(want)) })
	b.Publish("$SYS/broker/uptime", "2078 seconds", true)
	eventually(t, "the next ones", func() error {
		return testutil.CollectAndCompare(s, strings.NewReader(strings.ReplaceAll(want, "2068", "2078")))
	})
	b.Stop()
	eventually(t, "nothing", func() error { return testutil.CollectAndCompare(s, strings.NewReader("")) })
}

func TestRegisters(t *testing.T) {
	s := &Stats{client: mqtt.NewClient(mqtt.Config{Host: "127.0.0.1", Port: 1}), values: map[string]float64{}}
	if err := prometheus.NewPedanticRegistry().Register(s); err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, ok func() error) {
	t.Helper()
	var err error
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if err = ok(); err == nil {
			return
		}
	}
	t.Fatalf("%s: %v", what, err)
}
