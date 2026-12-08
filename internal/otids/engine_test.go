package otids

import (
	"fmt"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/otassets"
	"github.com/ralph/industrial-edge-middleware/internal/otwire"
)

// The baseline and the detections without a database: what the learning
// period learns, what departs from it afterwards, each kind of detection
// and what keeps one quiet.

func i64(v int64) *int64 { return &v }

var t0 = time.Date(2026, 12, 1, 10, 15, 0, 0, time.UTC)

func flow(src, dst string, port int, proto string, ops ...otwire.Op) otwire.Flow {
	return otwire.Flow{SrcIP: src, DstIP: dst, DstPort: port, Transport: "tcp", Protocol: proto, Packets: 4, RevPackets: 3, First: t0, Last: t0.Add(time.Second), Ops: ops}
}

func env(learning bool) *Env {
	return &Env{Loc: time.UTC, ScanTargets: 5, ScanHosts: 4, Known: map[string]Known{},
		Assets: map[string]AssetRef{
			"10.0.1.10": {ID: 1, ZoneID: i64(1), Name: "PLC-1"},
			"10.0.1.20": {ID: 2, ZoneID: i64(1), Name: "HMI-1"},
			"10.0.2.30": {ID: 3, ZoneID: i64(2), Name: "SCADA"},
			"10.0.2.40": {ID: 4, ZoneID: i64(2), Name: "EWS"},
		},
		Conduits: []otassets.Conduit{{ID: 9, Name: "SCADA ↔ cella", ZoneA: 2, ZoneB: 1, Direction: "a_to_b", Rules: []otassets.Rule{{Service: "modbus"}}}},
		Learning: func(...*int64) bool { return learning }}
}

func learnAll(e *Env, ls []Learn) {
	for li := range ls {
		l := &ls[li]
		k := e.Known[Bkey(l.Kind, l.Key)]
		k.Hours |= l.Hour
		k.Count += l.Count
		e.Known[Bkey(l.Kind, l.Key)] = k
	}
}

func byKind(cs []Candidate) map[string][]Candidate {
	out := map[string][]Candidate{}
	for ci := range cs {
		c := &cs[ci]
		out[c.Kind] = append(out[c.Kind], *c)
	}
	return out
}

//nolint:gocyclo // one scenario, step by step
func TestLearnThenDetect(t *testing.T) {
	write := otwire.Op{Code: "16", Name: "Write Multiple Registers", Category: otwire.CatWrite, Count: 2, Unit: 1}
	read := otwire.Op{Code: "3", Name: "Read Holding Registers", Category: otwire.CatRead, Count: 50, Unit: 1}
	normal := &otwire.Batch{
		Flows:   []otwire.Flow{flow("10.0.2.30", "10.0.1.10", 502, "modbus", read, write), flow("10.0.1.20", "10.0.1.10", 102, "s7comm")},
		Devices: []otwire.Device{{MAC: "02:00:0a:00:01:0a", IP: "10.0.1.10", Sources: []string{"arp"}, First: t0, Last: t0}},
	}
	// During learning: nothing is detected, everything is learned.
	e := env(true)
	ls, cs := Evaluate(normal, e)
	if len(cs) != 0 {
		t.Fatalf("detections while learning: %+v", cs)
	}
	kinds := map[string]int{}
	for _, l := range ls {
		kinds[l.Kind]++
	}
	if kinds[BPair] != 2 || kinds[BProtocol] != 2 || kinds[BOp] != 1 || kinds[BDevice] < 3 {
		t.Fatalf("learned: %v %+v", kinds, ls)
	}
	for _, l := range ls {
		if l.Kind == BPair && l.Hour != 1<<10 {
			t.Errorf("hours of %s: %b", l.Key, l.Hour)
		}
	}
	// After learning, the same traffic is quiet; it refreshes the baseline.
	learnAll(e, ls)
	e.Learning = func(...*int64) bool { return false }
	ls2, cs := Evaluate(normal, e)
	if len(cs) != 0 || len(ls2) != len(ls) {
		t.Fatalf("known traffic: %d learned, detections %+v", len(ls2), cs)
	}

	// What departs from it.
	stop := otwire.Op{Code: "job:0x29", Name: "PLC Stop", Category: otwire.CatControl, Count: 1}
	odd := &otwire.Batch{
		Flows: []otwire.Flow{
			// The HMI now writes to the PLC over Modbus: new protocol, a write never seen from it.
			flow("10.0.1.20", "10.0.1.10", 502, "modbus", write),
			// The EWS stops the PLC across zones on S7: new pair, control command, no conduit rule for s7comm.
			flow("10.0.2.40", "10.0.1.10", 102, "s7comm", stop),
			// The SCADA's usual write, now from the PLC to the SCADA's zone: against the conduit's direction.
			flow("10.0.1.10", "10.0.2.30", 502, "modbus"),
			// A laptop nobody knows talks to the internet.
			flow("10.0.1.99", "203.0.113.7", 443, "https"),
		},
		Devices: []otwire.Device{{MAC: "02:aa:bb:cc:dd:ee", IP: "10.0.1.99", Sources: []string{"dhcp"}, Hostname: "laptop", First: t0, Last: t0}},
		Events:  []otwire.Event{{Kind: "ip_conflict", IP: "10.0.1.10", MACs: []string{"02:00:0a:00:01:0a", "02:66:66:66:66:66"}, At: t0}},
	}
	_, cs = Evaluate(odd, e)
	k := byKind(cs)
	if len(k[KindNewProtocol]) != 1 || k[KindNewProtocol][0].Severity != "high" {
		t.Errorf("new protocol: %+v", k[KindNewProtocol])
	}
	ops := map[string]Candidate{}
	for _, c := range k[KindDangerousOp] {
		ops[c.SrcIP+" "+c.Code] = c
	}
	if ops["10.0.1.20 16"].Severity != "high" || ops["10.0.2.40 job:0x29"].Severity != "critical" || len(ops) != 2 {
		t.Errorf("dangerous ops: %+v", k[KindDangerousOp])
	}
	pairs := map[string]Candidate{}
	for _, c := range k[KindNewPair] {
		pairs[c.SrcIP+">"+c.DstIP] = c
	}
	if pairs["10.0.1.99>203.0.113.7"].Severity != "high" || pairs["10.0.2.40>10.0.1.10"].Severity != "warning" {
		t.Errorf("new pairs: %+v", k[KindNewPair])
	}
	cross := map[string]string{}
	for _, c := range k[KindCrossZone] {
		cross[c.SrcIP+">"+c.DstIP] = c.Evidence["finding"].(string)
	}
	if cross["10.0.2.40>10.0.1.10"] != "protocol_not_allowed" || cross["10.0.1.10>10.0.2.30"] != "direction" {
		t.Errorf("cross zone: %v", cross)
	}
	// The laptop, and the EWS never seen while learning.
	if len(k[KindNewDevice]) != 2 || k[KindNewDevice][0].SrcIP != "10.0.2.40" || k[KindNewDevice][1].Evidence["hostname"] != "laptop" {
		t.Errorf("new device: %+v", k[KindNewDevice])
	}
	if len(k[KindIPConflict]) != 1 {
		t.Errorf("ip conflict: %+v", k[KindIPConflict])
	}

	// A person accepted the conflict and the cross-zone flow: quiet.
	e.Known[Bkey(BIPConflict, "10.0.1.10")] = Known{}
	e.Known[Bkey(BCrossZone, CrossKey("10.0.1.10", "10.0.2.30", "modbus", "tcp", 502))] = Known{}
	_, cs = Evaluate(odd, e)
	k = byKind(cs)
	if len(k[KindIPConflict]) != 0 || len(k[KindCrossZone]) != 1 {
		t.Errorf("accepted still detected: %+v %+v", k[KindIPConflict], k[KindCrossZone])
	}
}

func TestScanAndOffHours(t *testing.T) {
	e := env(false)
	b := &otwire.Batch{}
	// A sweep: six hosts on 502, nobody answers; then a vertical scan of
	// one host refused on many ports.
	for i := 0; i < 6; i++ {
		f := flow("10.0.1.66", fmt.Sprintf("10.0.1.%d", 100+i), 502, "modbus")
		f.RevPackets, f.SYN = 0, 1
		b.Flows = append(b.Flows, f)
	}
	_, cs := Evaluate(b, e)
	k := byKind(cs)
	if len(k[KindScan]) != 1 || k[KindScan][0].SrcIP != "10.0.1.66" || len(k[KindNewPair]) != 0 {
		t.Fatalf("scan: %+v", cs)
	}
	// An accepted scanner (the vulnerability scanner) is quiet.
	e.Known[Bkey(BScanner, "10.0.1.66")] = Known{}
	if _, cs = Evaluate(b, e); len(byKind(cs)[KindScan]) != 0 {
		t.Error("accepted scanner detected")
	}
	// Off hours: a pair known at 10 h talks at 3 h.
	e.OffHours = true
	e.Known[Bkey(BPair, PairKey("10.0.2.30", "10.0.1.10"))] = Known{Hours: 1 << 10, Count: 100}
	e.Known[Bkey(BProtocol, ProtocolKey("10.0.2.30", "10.0.1.10", "modbus", "tcp", 502))] = Known{Count: 100}
	e.Known[Bkey(BDevice, "ip:10.0.2.30")], e.Known[Bkey(BDevice, "ip:10.0.1.10")] = Known{}, Known{}
	night := flow("10.0.2.30", "10.0.1.10", 502, "modbus")
	night.First = time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	_, cs = Evaluate(&otwire.Batch{Flows: []otwire.Flow{night}}, e)
	if k := byKind(cs); len(k[KindOffHours]) != 1 || len(cs) != 1 {
		t.Fatalf("off hours: %+v", cs)
	}
	// A broadcast is keyed as "*".
	if PairKey("10.0.1.5", "10.0.1.255") != "10.0.1.5>*" || PairKey("10.0.1.5", "224.0.0.1") != "10.0.1.5>*" {
		t.Error("broadcast key")
	}
}
