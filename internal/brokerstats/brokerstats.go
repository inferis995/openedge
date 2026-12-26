// Package brokerstats serves what the MQTT broker says about itself (the
// topics under $SYS) as metrics: up since when, clients, messages, memory.
//
// It has a connection of its own, so that a broker that refuses core-api's
// can still be told from a broker that is down. The metrics exist while that
// connection does: with the broker gone there is no broker_uptime, and with a
// broker that answers and has stopped working it no longer grows. Both are the
// alert MQTTBrokerDown (monitoring/alert.rules.yml).
package brokerstats

import (
	"strconv"
	"strings"
	"sync"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
)

const (
	filter = "$SYS/broker/#"
	prefix = "$SYS/broker/"
)

type metric struct {
	desc *prometheus.Desc
	kind prometheus.ValueType
}

// metrics by topic, as Mosquitto publishes them. A broker of another make has
// others, or none, and then there is nothing to show.
var metrics = map[string]metric{
	"uptime": {prometheus.NewDesc("broker_uptime",
		"Seconds since the MQTT broker started.", nil, nil), prometheus.GaugeValue},
	"clients/connected": {prometheus.NewDesc("broker_clients_connected",
		"Clients connected to the MQTT broker.", nil, nil), prometheus.GaugeValue},
	"clients/disconnected": {prometheus.NewDesc("broker_clients_disconnected",
		"Clients that are away and whose messages the broker keeps.", nil, nil), prometheus.GaugeValue},
	"messages/received": {prometheus.NewDesc("broker_messages_received",
		"MQTT packets received by the broker since it started.", nil, nil), prometheus.CounterValue},
	"messages/sent": {prometheus.NewDesc("broker_messages_sent",
		"MQTT packets sent by the broker since it started.", nil, nil), prometheus.CounterValue},
	"publish/messages/dropped": {prometheus.NewDesc("broker_publish_messages_dropped",
		"Messages the broker discarded, for a client that does not keep up or whose queue is full, since it started.", nil, nil), prometheus.CounterValue},
	"heap/current": {prometheus.NewDesc("broker_heap_current",
		"Bytes of memory the broker is using.", nil, nil), prometheus.GaugeValue},
	"retained messages/count": {prometheus.NewDesc("broker_retained_messages",
		"Topics whose last value the broker keeps.", nil, nil), prometheus.GaugeValue},
	"subscriptions/count": {prometheus.NewDesc("broker_subscriptions",
		"Subscriptions of all the clients.", nil, nil), prometheus.GaugeValue},
}

// Stats is the broker's last word on each metric. It is a prometheus.Collector.
type Stats struct {
	client *mqtt.Client

	mu     sync.Mutex
	values map[string]float64
}

// Watch connects to the broker of cfg, with cfg's login and a client id of its
// own, and follows what it says until Close.
func Watch(cfg *mqtt.Config) *Stats {
	own := mqtt.Config{Host: cfg.Host, Port: cfg.Port, Scheme: cfg.Scheme, ClientID: cfg.ClientID + "-broker-stats",
		Username: cfg.Username, Password: cfg.Password, CleanSession: true, KeepAlive: cfg.KeepAlive, Secondary: true}
	s := &Stats{client: mqtt.NewClient(own), values: map[string]float64{}}
	// Not connected yet: it subscribes on every connection.
	_ = s.client.Subscribe(filter, s.heard)
	// It waits for an answer, and goes on trying by itself without one.
	bg.Go("broker stats", func() { _ = s.client.Connect() })
	return s
}

// Close ends the connection.
func (s *Stats) Close() { s.client.Disconnect(100) }

func (s *Stats) heard(topic string, payload []byte) {
	key := strings.TrimPrefix(topic, prefix)
	if _, ok := metrics[key]; !ok {
		return
	}
	number, _, _ := strings.Cut(string(payload), " ") // "2068 seconds"
	v, err := strconv.ParseFloat(number, 64)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[key] = v
}

// Describe implements prometheus.Collector.
func (s *Stats) Describe(ch chan<- *prometheus.Desc) {
	for _, m := range metrics {
		ch <- m.desc
	}
}

// Collect implements prometheus.Collector.
func (s *Stats) Collect(ch chan<- prometheus.Metric) {
	if !s.client.IsConnected() {
		// What it was before going says nothing of the broker that comes back.
		s.mu.Lock()
		defer s.mu.Unlock()
		clear(s.values)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, v := range s.values {
		m := metrics[key]
		ch <- prometheus.MustNewConstMetric(m.desc, m.kind, v)
	}
}
