package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/ralph/industrial-edge-middleware/internal/spool"
)

// health is what this service says about itself on HISTORIAN_METRICS_ADDR:
// GET /metrics for Prometheus and GET /health for the container's health
// check. The other services can be seen to be broken; a historian that is not
// storing looks like a quiet plant.
type health struct {
	written, rejected, corrupt atomic.Int64
	// samples that were not as they should be, and what was done about it
	redated, expired, unnamed atomic.Int64

	mu           sync.Mutex
	dbUp         bool
	failingSince time.Time // zero: the last write worked
	failure      string
	lastWrite    time.Time

	spoolLog, refusedLog throttled

	// Filled in by main; nil in the tests that do not need them.
	connected func() bool
	queue     func() (length, capacity int)
	disk      *spool.Spool
}

// unhealthyAfter: a database restart is over before this, and is not worth
// an alarm.
const unhealthyAfter = 60 * time.Second

func newHealth() *health { return &health{} }

func (h *health) writeWorked() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.failingSince.IsZero() {
		log.Printf("[HISTORIAN] PostgreSQL takes values again, after %v", time.Since(h.failingSince).Round(time.Second))
	}
	h.failingSince, h.failure, h.dbUp, h.lastWrite = time.Time{}, "", true, time.Now()
}

func (h *health) writeFailed(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.failingSince.IsZero() {
		h.failingSince = time.Now()
		if h.disk != nil {
			log.Printf("[HISTORIAN] PostgreSQL is not taking values: %v. They go to disk and are written when it is back", err)
		} else {
			log.Printf("[HISTORIAN] PostgreSQL is not taking values: %v. There is no spool: they wait in memory and in the broker's queue", err)
		}
	}
	h.failure, h.dbUp = err.Error(), false
}

func (h *health) ping(ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dbUp = ok
}

func (h *health) databaseUp() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.dbUp
}

// problems lists what is wrong, nothing when the values are being stored.
func (h *health) problems() []string {
	var out []string
	if h.connected != nil && !h.connected() {
		out = append(out, "not connected to the MQTT broker")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.failingSince.IsZero() && time.Since(h.failingSince) > unhealthyAfter {
		out = append(out, fmt.Sprintf("PostgreSQL has not taken a value since %s: %s",
			h.failingSince.UTC().Format(time.RFC3339), h.failure))
	}
	return out
}

func (h *health) serveHealth(w http.ResponseWriter, _ *http.Request) {
	body := struct {
		Status    string   `json:"status"`
		Reasons   []string `json:"reasons"`
		SpoolRows int64    `json:"spool_rows"`
	}{Status: "healthy", Reasons: h.problems()}
	if h.disk != nil {
		body.SpoolRows = h.disk.Stats().Records
	}
	w.Header().Set("Content-Type", "application/json")
	if len(body.Reasons) > 0 {
		body.Status = "unhealthy"
		w.WriteHeader(http.StatusServiceUnavailable)
	} else {
		body.Reasons = []string{}
	}
	_ = json.NewEncoder(w).Encode(body)
}

// Read when Prometheus asks, so nothing has to be kept in step.
var (
	descWritten = prometheus.NewDesc("openedge_historian_rows_written_total",
		"Values written to tag_history.", nil, nil)
	descDropped = prometheus.NewDesc("openedge_historian_rows_dropped_total",
		"Values that will never be in tag_history: rejected (the database refused the value, its tag was deleted), spool_full and spool_age (the disk spool reached its limit of size or age), spool_corrupt (a line of the spool could not be read).", []string{"reason"}, nil)
	descFaults = prometheus.NewDesc("openedge_historian_sample_faults_total",
		"Samples that did not come as they should: wrong_clock (their time cannot be true, in the future or before what is kept: stored at the time they arrived), too_old (from a log that goes back further than what is kept: not stored), unknown_alias (a Sparkplug metric whose name the birth was missed of: not stored, the node is asked for its birth again).", []string{"reason"}, nil)
	descQueue = prometheus.NewDesc("openedge_historian_queue_length",
		"Values in memory, waiting to be written.", nil, nil)
	descQueueCap = prometheus.NewDesc("openedge_historian_queue_capacity",
		"How many values fit in memory.", nil, nil)
	descLastWrite = prometheus.NewDesc("openedge_historian_last_write_timestamp_seconds",
		"When a write to tag_history last worked (0: not since the start).", nil, nil)
	descDBUp = prometheus.NewDesc("openedge_historian_db_up",
		"Whether PostgreSQL answered the last time it was asked.", nil, nil)
	descMQTT = prometheus.NewDesc("openedge_historian_mqtt_connected",
		"Whether the connection to the MQTT broker is up.", nil, nil)
	descSpoolRows = prometheus.NewDesc("openedge_historian_spool_rows",
		"Values on disk, waiting for PostgreSQL.", nil, nil)
	descSpoolBytes = prometheus.NewDesc("openedge_historian_spool_bytes",
		"Size of the disk spool.", nil, nil)
	descSpoolMax = prometheus.NewDesc("openedge_historian_spool_max_bytes",
		"The disk spool's limit, past which the oldest values are dropped (0: no spool).", nil, nil)
)

// Describe implements prometheus.Collector.
func (h *health) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{descWritten, descDropped, descFaults, descQueue, descQueueCap, descLastWrite, descDBUp,
		descMQTT, descSpoolRows, descSpoolBytes, descSpoolMax} {
		ch <- d
	}
}

// Collect implements prometheus.Collector.
func (h *health) Collect(ch chan<- prometheus.Metric) {
	counter := func(d *prometheus.Desc, v int64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.CounterValue, float64(v), labels...)
	}
	gauge := func(d *prometheus.Desc, v float64) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v)
	}
	truth := map[bool]float64{true: 1}
	var st spool.Stats
	var limit int64
	if h.disk != nil {
		st, limit = h.disk.Stats(), h.disk.MaxBytes()
	}
	counter(descWritten, h.written.Load())
	counter(descDropped, h.rejected.Load(), "rejected")
	counter(descDropped, st.DroppedFull, "spool_full")
	counter(descDropped, st.DroppedAge, "spool_age")
	counter(descDropped, h.corrupt.Load(), "spool_corrupt")
	counter(descFaults, h.redated.Load(), "wrong_clock")
	counter(descFaults, h.expired.Load(), "too_old")
	counter(descFaults, h.unnamed.Load(), "unknown_alias")
	if h.queue != nil {
		n, c := h.queue()
		gauge(descQueue, float64(n))
		gauge(descQueueCap, float64(c))
	}
	h.mu.Lock()
	up, last := h.dbUp, h.lastWrite
	h.mu.Unlock()
	if last.IsZero() {
		gauge(descLastWrite, 0)
	} else {
		gauge(descLastWrite, float64(last.UnixMilli())/1000)
	}
	gauge(descDBUp, truth[up])
	gauge(descMQTT, truth[h.connected != nil && h.connected()])
	gauge(descSpoolRows, float64(st.Records))
	gauge(descSpoolBytes, float64(st.Bytes))
	gauge(descSpoolMax, float64(limit))
}

// registry is this service's own: the default one also has the gauges of
// core-api, linked in with the packages they share, at 0 for ever here.
func (h *health) registry() *prometheus.Registry {
	r := prometheus.NewRegistry()
	r.MustRegister(h, collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return r
}

// serve answers on addr until ctx ends. A port that cannot be had costs the
// metrics, not the history.
func (h *health) serve(ctx context.Context, addr string) {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(h.registry(), promhttp.HandlerOpts{}))
	mux.HandleFunc("GET /health", h.serveHealth)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		log.Printf("[HISTORIAN] no metrics and no health check: %v (HISTORIAN_METRICS_ADDR=%s)", err, addr)
		return
	}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	go func() {
		if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[HISTORIAN] metrics: %v", err)
		}
	}()
}

// throttled is a log line that a plant of values would otherwise repeat
// thousands of times a second: once a minute, with how many were left out.
type throttled struct {
	mu   sync.Mutex
	last time.Time
	left int
}

func (t *throttled) printf(format string, args ...interface{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if time.Since(t.last) < time.Minute {
		t.left++
		return
	}
	if t.left > 0 {
		format += fmt.Sprintf(" (and %d more like this)", t.left)
	}
	t.last, t.left = time.Now(), 0
	log.Printf(format, args...)
}
