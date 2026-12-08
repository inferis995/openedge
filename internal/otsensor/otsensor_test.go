package otsensor

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/otwire"
)

// The sensor on traffic built with gopacket: flows oriented by the SYN,
// the functions of the industrial protocols counted, devices from ARP,
// DHCP, LLDP and traffic, an address claimed by two MACs, refused
// connections; then a pcap file read once and shipped through the queue
// to an HTTPS server checking the token.

func feed(a *Aggregator, s *Synth) {
	d, t := s.Frames()
	for i := range d {
		a.Packet(d[i], t[i])
	}
}

func flowOf(b *otwire.Batch, src, dst string, port int) *otwire.Flow {
	for i := range b.Flows {
		f := &b.Flows[i]
		if f.SrcIP == src && f.DstIP == dst && f.DstPort == port {
			return f
		}
	}
	return nil
}

//nolint:gocyclo // one scenario, step by step
func TestAggregator(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s := NewSynth(t0)
	s.Session("10.10.0.5", "10.10.0.10", 502, ModbusRequest(1, 3, 0, 0, 0, 4), ModbusRequest(1, 6, 0, 1, 0, 9))
	s.Session("10.10.0.6", "10.10.0.11", 102, S7Job(0x29, 0, 0, 0, 0, 0, 0x09, 'P', '_', 'P', 'R', 'O', 'G', 'R', 'A', 'M'))
	// A Modbus server on an unusual port, recognized by its bytes.
	s.Session("10.10.0.5", "10.10.0.12", 5020, ModbusRequest(2, 16, 0, 1, 0, 1, 2, 0, 5))
	s.Session("10.10.0.7", "10.10.0.20", 20000, DNP3Request(13, 4))
	s.Refused("10.10.0.99", "10.10.0.10", 23)
	s.Ping("10.10.0.99", "10.10.0.11", false)
	s.ARP("10.10.0.50", MAC("10.10.0.50"))
	s.ARP("10.10.0.50", MAC("10.10.0.51"))
	s.DHCPRequest("10.10.0.60", "hmi-linea1", "Siemens HMI")
	s.LLDP("10.10.0.2", "sw-cella1", "Siemens, SIMATIC NET, SCALANCE X208")

	a := NewAggregator(time.Minute, "test")
	feed(a, s)
	if a.Due(t0.Add(30 * time.Second)) {
		t.Fatal("due too early")
	}
	if !a.Due(t0.Add(61 * time.Second)) {
		t.Fatal("not due after the window")
	}
	b := a.Flush(time.Now())

	mb := flowOf(b, "10.10.0.5", "10.10.0.10", 502)
	if mb == nil || mb.Protocol != "modbus" || mb.SYN != 1 || mb.RevPackets == 0 || len(mb.Ops) != 2 {
		t.Fatalf("modbus flow: %+v", mb)
	}
	if mb.SrcMAC != MAC("10.10.0.5").String() {
		t.Errorf("client MAC %q", mb.SrcMAC)
	}
	ops := map[string]otwire.Op{}
	for _, o := range mb.Ops {
		ops[o.Code] = o
	}
	if ops["6"].Category != otwire.CatWrite || ops["3"].Category != otwire.CatRead {
		t.Errorf("modbus ops: %+v", mb.Ops)
	}
	s7 := flowOf(b, "10.10.0.6", "10.10.0.11", 102)
	if s7 == nil || s7.Protocol != "s7comm" || len(s7.Ops) != 1 || s7.Ops[0].Category != otwire.CatControl {
		t.Fatalf("s7 flow: %+v", s7)
	}
	odd := flowOf(b, "10.10.0.5", "10.10.0.12", 5020)
	if odd == nil || odd.Protocol != "modbus" || len(odd.Ops) != 1 || odd.Ops[0].Code != "16" {
		t.Fatalf("sniffed modbus: %+v", odd)
	}
	dn := flowOf(b, "10.10.0.7", "10.10.0.20", 20000)
	if dn == nil || dn.Protocol != "dnp3" || dn.Ops[0].Name != "Cold Restart" || dn.Ops[0].Unit != 4 {
		t.Fatalf("dnp3: %+v", dn)
	}
	tel := flowOf(b, "10.10.0.99", "10.10.0.10", 23)
	if tel == nil || tel.Rejected != 1 || tel.Answered() || tel.Protocol != "telnet" {
		t.Fatalf("refused: %+v", tel)
	}
	if p := flowOf(b, "10.10.0.99", "10.10.0.11", 0); p == nil || p.Transport != "icmp" || p.Answered() {
		t.Fatalf("ping: %+v", p)
	}
	if len(b.Events) != 1 || b.Events[0].Kind != "ip_conflict" || b.Events[0].IP != "10.10.0.50" || len(b.Events[0].MACs) != 2 {
		t.Fatalf("events: %+v", b.Events)
	}
	var dhcp, lldp *otwire.Device
	for i := range b.Devices {
		d := &b.Devices[i]
		if d.Hostname == "hmi-linea1" {
			dhcp = d
		}
		if d.Hostname == "sw-cella1" {
			lldp = d
		}
	}
	if dhcp == nil || dhcp.IP != "10.10.0.60" || dhcp.Info["dhcp_vendor_class"] != "Siemens HMI" {
		t.Fatalf("dhcp device: %+v", b.Devices)
	}
	if lldp == nil || lldp.IP != "10.10.0.2" || lldp.Info["lldp_capabilities"] != "bridge" || lldp.MAC != MAC("10.10.0.2").String() {
		t.Fatalf("lldp device: %+v", lldp)
	}
	if b.Stats.Packets == 0 || b.Stats.Decoded["modbus"] == 0 {
		t.Errorf("stats: %+v", b.Stats)
	}
	if !a.Empty() {
		t.Error("not reset")
	}
}

// A router's MAC carries many addresses: they keep no MAC.
func TestRouterMAC(t *testing.T) {
	a := NewAggregator(time.Minute, "test")
	s := NewSynth(time.Now())
	for i := 1; i <= 6; i++ {
		ip := "192.0.2." + itoa(i)
		s.TCP(ip, 1000, "10.10.0.10", 502, true, false, false, nil)
	}
	d, ts := s.Frames()
	// Rewrite the source MAC as the router's.
	for i := range d {
		copy(d[i][6:12], MAC("10.10.0.1"))
		a.Packet(d[i], ts[i])
	}
	b := a.Flush(time.Now())
	for _, dv := range b.Devices {
		if dv.IP != "" && dv.MAC == MAC("10.10.0.1").String() {
			t.Fatalf("router MAC kept on %s", dv.IP)
		}
	}
}

func TestOnceShipsThroughTheQueue(t *testing.T) {
	var mu sync.Mutex
	var got []otwire.Batch
	fail := 1
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != IngestPath || r.Header.Get("Authorization") != "Bearer oes_test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if fail > 0 { // the first attempt fails: the batch stays queued
			fail--
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		raw, _ := io.ReadAll(zr)
		var b otwire.Batch
		if json.Unmarshal(raw, &b) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		got = append(got, b)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewSynth(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	s.Session("10.10.0.5", "10.10.0.10", 502, ModbusRequest(1, 3, 0, 0, 0, 4))
	s.Advance(90 * time.Second) // a second window
	s.Session("10.10.0.5", "10.10.0.10", 502, ModbusRequest(1, 16, 0, 1, 0, 1, 2, 0, 5))
	var buf bytes.Buffer
	if err := s.WritePcap(&buf); err != nil {
		t.Fatal(err)
	}
	pc := filepath.Join(dir, "cap.pcap")
	if err := os.WriteFile(pc, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{URL: srv.URL, Token: "oes_test", Files: []string{pc}, QueueDir: filepath.Join(dir, "q"), Window: time.Minute,
		CAFile: ca, Version: "test", Once: true, OnceTimeout: 30 * time.Second}
	if err := Run(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[0].Flows) != 1 || len(got[1].Flows) != 1 || got[1].Flows[0].Ops[0].Code != "16" {
		t.Fatalf("batches: %+v", got)
	}
	ents, _ := os.ReadDir(filepath.Join(dir, "q"))
	for _, e := range ents {
		if !e.IsDir() {
			t.Errorf("left in the queue: %s", e.Name())
		}
	}
	// Plain HTTP is refused.
	cfg.URL = "http://example.invalid"
	if err := Run(context.Background(), cfg); err == nil {
		t.Error("http accepted")
	}
}

func TestQueueBound(t *testing.T) {
	q, err := NewQueue(t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := q.Put(&otwire.Batch{BatchID: "b" + itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if q.Len() != 1 || q.lost.Load() != 2 {
		t.Fatalf("queue %d lost %d", q.Len(), q.lost.Load())
	}
}
