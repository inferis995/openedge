// Package otids is the passive IDS of the Sicurezza OT pack (module ot_ids,
// docs/modules/OT_IDS.md): the sensors and their tokens, the ingestion of their
// batches, the expected behavior learned per organization and zone, the
// detections of what departs from it, their alarms through the ISA-18.2
// path and, when a NIS2 incident module is wired, their incidents, and the
// hosts seen fed to the inventory as a discovery source.
package otids

import (
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/otassets"
	"github.com/ralph/industrial-edge-middleware/internal/otwire"
)

// Kinds of detection.
const (
	KindNewDevice   = "new_device"
	KindNewPair     = "new_pair"
	KindNewProtocol = "new_protocol"
	KindDangerousOp = "dangerous_op"
	KindOffHours    = "off_hours"
	KindCrossZone   = "cross_zone"
	KindScan        = "scan"
	KindIPConflict  = "ip_conflict"
	KindOffline     = "sensor_offline"
)

// Kinds lists the kinds of detection.
var Kinds = []string{KindNewDevice, KindNewPair, KindNewProtocol, KindDangerousOp, KindOffHours, KindCrossZone, KindScan, KindIPConflict, KindOffline}

// Severities, lowest first.
var Severities = []string{"info", "warning", "high", "critical"}

// SeverityRank orders the severities (none: above all).
func SeverityRank(s string) int {
	for i, x := range Severities {
		if x == s {
			return i
		}
	}
	return len(Severities)
}

// Baseline kinds.
const (
	BPair       = "pair"
	BProtocol   = "protocol"
	BOp         = "op"
	BDevice     = "device"
	BScanner    = "scanner"
	BIPConflict = "ip_conflict"
	BCrossZone  = "cross_zone"
)

// AssetRef is what the engine knows of an address's asset.
type AssetRef struct {
	ID     int64
	ZoneID *int64
	Name   string
}

// Known is an expected behavior already in the baseline.
type Known struct {
	Hours int // bitmask of the local hours a pair talked in
	Count int64
}

// Env is what the engine compares a batch with.
type Env struct {
	Loc         *time.Location
	OffHours    bool
	ScanTargets int
	ScanHosts   int
	Assets      map[string]AssetRef // by IP
	Conduits    []otassets.Conduit
	// Known holds the baseline's entries by Bkey(kind, key).
	Known map[string]Known
	// Learning reports whether the organization, or the zone of one of the
	// assets, is in its learning period.
	Learning func(zones ...*int64) bool
}

// Bkey is the map key of a baseline entry.
func Bkey(kind, key string) string { return kind + "\x00" + key }

// Learn is an entry the batch adds to (or refreshes in) the baseline.
type Learn struct {
	Kind      string
	Key       string
	ZoneID    *int64
	Src, Dst  string
	Protocol  string
	Transport string
	Port      int
	Code      string
	Name      string
	Category  string
	Hour      int // -1: none
	Count     int64
	First     time.Time
	Last      time.Time
}

// Candidate is a detection the batch raises (or repeats).
type Candidate struct {
	Kind      string
	Severity  string
	Key       string
	Title     string
	SrcIP     string
	DstIP     string
	SrcAsset  *int64
	DstAsset  *int64
	SrcZone   *int64
	DstZone   *int64
	Protocol  string
	Port      int
	Transport string
	Code      string
	Evidence  map[string]interface{}
	First     time.Time
	Last      time.Time
	Count     int64
}

// Plant reports whether an address belongs to the plant (private,
// link-local, shared).
func Plant(ip string) bool { return otassets.IsPlantAddress(net.ParseIP(ip)) }

// unicast reports whether an address names one host.
func unicast(ip string) bool {
	x := net.ParseIP(ip)
	if x == nil || x.IsMulticast() || x.IsUnspecified() || x.Equal(net.IPv4bcast) {
		return false
	}
	if v4 := x.To4(); v4 != nil && v4[3] == 255 {
		return false
	}
	return true
}

// endpoint is how an address enters a key: a broadcast or multicast
// destination is "*".
func endpoint(ip string) string {
	if !unicast(ip) {
		return "*"
	}
	return ip
}

// PairKey, ProtocolKey and OpKey are the baseline keys of a flow.
func PairKey(src, dst string) string { return endpoint(src) + ">" + endpoint(dst) }

// ProtocolKey is a pair's protocol on a port.
func ProtocolKey(src, dst, proto, transport string, port int) string {
	return fmt.Sprintf("%s|%s|%s/%d", PairKey(src, dst), protoName(proto, transport, port), transport, port)
}

// OpKey is a pair's function of a protocol.
func OpKey(src, dst, proto, code string) string { return PairKey(src, dst) + "|" + proto + "|" + code }

// DeviceKeys are the keys a host is known by.
func DeviceKeys(mac, ip string) []string {
	var out []string
	if mac != "" {
		out = append(out, "mac:"+strings.ToLower(mac))
	}
	if ip != "" {
		out = append(out, "ip:"+ip)
	}
	return out
}

// CrossKey is a flow between zones accepted by a person.
func CrossKey(src, dst, service, transport string, port int) string {
	return fmt.Sprintf("%s|%s|%s/%d", PairKey(src, dst), service, transport, port)
}

func protoName(proto, transport string, port int) string {
	if proto != "" {
		return proto
	}
	if transport == "icmp" {
		return "icmp"
	}
	return "unknown"
}

func (e *Env) known(kind, key string) (Known, bool) {
	k, ok := e.Known[Bkey(kind, key)]
	return k, ok
}

func (e *Env) asset(ip string) (*int64, *int64, string) {
	a, ok := e.Assets[ip]
	if !ok {
		return nil, nil, ""
	}
	id := a.ID
	return &id, a.ZoneID, a.Name
}

func label(ip, name string) string {
	if name != "" && name != ip {
		return name + " (" + ip + ")"
	}
	return ip
}

func severityOfOp(cat string) string {
	if cat == otwire.CatWrite {
		return "high"
	}
	return "critical"
}

// Evaluate compares a batch with the baseline: what the learning period
// (or an entry already known) adds to it, and what departs from it.
//
//nolint:gocyclo // one rule after the other, as docs/modules/OT_IDS.md lists them
func Evaluate(b *otwire.Batch, e *Env) ([]Learn, []Candidate) {
	if e.Loc == nil {
		e.Loc = time.UTC
	}
	learn := map[string]*Learn{}
	cands := map[string]*Candidate{}
	addLearn := func(l Learn) {
		k := Bkey(l.Kind, l.Key)
		if x, ok := learn[k]; ok {
			x.Count += l.Count
			if l.Hour >= 0 {
				x.Hour = l.Hour // hours are folded per flow below
			}
			if l.Last.After(x.Last) {
				x.Last = l.Last
			}
			return
		}
		learn[k] = &l
	}
	hourBits := map[string]int{}
	addCand := func(c Candidate) {
		if x, ok := cands[c.Key]; ok {
			x.Count += c.Count
			if c.Last.After(x.Last) {
				x.Last = c.Last
			}
			return
		}
		cands[c.Key] = &c
	}

	// Devices: from what the sensor announced, and every plant address
	// that talked.
	type host struct {
		mac, ip, hostname string
		first, last       time.Time
		sources           []string
	}
	hosts := map[string]*host{}
	seenIP := map[string]bool{}
	for di := range b.Devices {
		d := &b.Devices[di]
		if d.IP != "" && !Plant(d.IP) {
			continue
		}
		hosts[d.MAC+"|"+d.IP] = &host{mac: d.MAC, ip: d.IP, hostname: d.Hostname, first: d.First, last: d.Last, sources: d.Sources}
		if d.IP != "" {
			seenIP[d.IP] = true
		}
	}
	for fi := range b.Flows {
		f := &b.Flows[fi]
		for _, ip := range []string{f.SrcIP, f.DstIP} {
			if seenIP[ip] || !Plant(ip) || !unicast(ip) {
				continue
			}
			if ip == f.DstIP && f.RevPackets == 0 {
				continue // an address nobody answers from is not a host seen
			}
			seenIP[ip] = true
			hosts["|"+ip] = &host{ip: ip, first: f.First, last: f.Last, sources: []string{"traffic"}}
		}
	}
	hostKeys := make([]string, 0, len(hosts))
	for k := range hosts {
		hostKeys = append(hostKeys, k)
	}
	sort.Strings(hostKeys)
	for _, hk := range hostKeys {
		h := hosts[hk]
		keys := DeviceKeys(h.mac, h.ip)
		_, zone, name := e.asset(h.ip)
		known := false
		for _, k := range keys {
			if _, ok := e.known(BDevice, k); ok {
				known = true
			}
		}
		if known || e.Learning(zone) {
			for _, k := range keys {
				addLearn(Learn{Kind: BDevice, Key: k, ZoneID: zone, Src: h.ip, Name: h.hostname, Hour: -1, Count: 1, First: h.first, Last: h.last})
			}
			continue
		}
		id, _, _ := e.asset(h.ip)
		who := label(h.ip, firstNonEmpty(name, h.hostname))
		if h.ip == "" {
			who = h.mac
		}
		addCand(Candidate{Kind: KindNewDevice, Severity: "warning", Key: KindNewDevice + "|" + keys[0], Title: "Nuovo dispositivo in rete: " + who,
			SrcIP: h.ip, SrcAsset: id, SrcZone: zone, First: h.first, Last: h.last, Count: 1,
			Evidence: map[string]interface{}{"mac": h.mac, "ip": h.ip, "hostname": h.hostname, "sources": h.sources}})
	}

	// Flows.
	type scanAcc struct {
		unanswered  map[string]bool
		hostsByPort map[string]map[string]bool
		newHosts    map[string]map[string]bool
		first, last time.Time
	}
	scans := map[string]*scanAcc{}
	for i := range b.Flows {
		f := &b.Flows[i]
		srcID, srcZone, srcName := e.asset(f.SrcIP)
		dstID, dstZone, dstName := e.asset(f.DstIP)
		learning := e.Learning(srcZone, dstZone)
		hour := f.First.In(e.Loc).Hour()
		pk := PairKey(f.SrcIP, f.DstIP)
		zone := srcZone
		if zone == nil {
			zone = dstZone
		}
		base := Candidate{SrcIP: f.SrcIP, DstIP: f.DstIP, SrcAsset: srcID, DstAsset: dstID, SrcZone: srcZone, DstZone: dstZone,
			Protocol: protoName(f.Protocol, f.Transport, f.DstPort), Port: f.DstPort, Transport: f.Transport, First: f.First, Last: f.Last, Count: 1}
		from, to := label(f.SrcIP, srcName), label(f.DstIP, dstName)
		if endpoint(f.DstIP) == "*" {
			to = "broadcast/multicast " + f.DstIP
		}
		flowEv := map[string]interface{}{"packets": f.Packets, "bytes": f.Bytes, "answered": f.Answered(), "protocol": base.Protocol,
			"port": f.DstPort, "transport": f.Transport, "ops": f.Ops}

		// Scans: what a source tried and nobody answered, and hosts it
		// reached on one port for the first time.
		if unicast(f.DstIP) {
			s := scans[f.SrcIP]
			if s == nil {
				s = &scanAcc{unanswered: map[string]bool{}, hostsByPort: map[string]map[string]bool{}, newHosts: map[string]map[string]bool{}, first: f.First}
				scans[f.SrcIP] = s
			}
			target := fmt.Sprintf("%s:%s/%d", f.DstIP, f.Transport, f.DstPort)
			if !f.Answered() {
				s.unanswered[target] = true
			}
			port := fmt.Sprintf("%s/%d", f.Transport, f.DstPort)
			if s.hostsByPort[port] == nil {
				s.hostsByPort[port], s.newHosts[port] = map[string]bool{}, map[string]bool{}
			}
			s.hostsByPort[port][f.DstIP] = true
			if _, ok := e.known(BPair, pk); !ok {
				s.newHosts[port][f.DstIP] = true
			}
			if f.First.Before(s.first) {
				s.first = f.First
			}
			if f.Last.After(s.last) {
				s.last = f.Last
			}
		}
		// A flow nobody answered is a scan's, not a conversation to learn.
		if unicast(f.DstIP) && !f.Answered() && f.Transport != "udp" {
			continue
		}

		// The pair, its hours.
		kp, pairKnown := e.known(BPair, pk)
		switch {
		case learning || pairKnown:
			addLearn(Learn{Kind: BPair, Key: pk, ZoneID: zone, Src: f.SrcIP, Dst: endpoint(f.DstIP), Hour: hour, Count: 1, First: f.First, Last: f.Last})
			hourBits[Bkey(BPair, pk)] |= 1 << hour
			if pairKnown && !learning && e.OffHours && kp.Hours != 0 && kp.Count >= 10 && kp.Hours&(1<<hour) == 0 {
				c := base
				c.Kind, c.Severity, c.Key = KindOffHours, "warning", fmt.Sprintf("%s|%s|%d", KindOffHours, pk, hour)
				c.Title = fmt.Sprintf("Comunicazione fuori dagli orari abituali: %s → %s alle %02d", from, to, hour)
				c.Evidence = merge(flowEv, map[string]interface{}{"hour": hour, "usual_hours": hoursList(kp.Hours)})
				addCand(c)
			}
		default:
			sev := "warning"
			if !Plant(f.SrcIP) || (unicast(f.DstIP) && !Plant(f.DstIP)) {
				sev = "high"
			}
			c := base
			c.Kind, c.Severity, c.Key = KindNewPair, sev, KindNewPair+"|"+pk
			c.Title = "Nuova comunicazione: " + from + " → " + to + " (" + base.Protocol + ")"
			c.Evidence = flowEv
			addCand(c)
		}

		// The protocol between them.
		prk := ProtocolKey(f.SrcIP, f.DstIP, f.Protocol, f.Transport, f.DstPort)
		if _, ok := e.known(BProtocol, prk); ok || learning {
			addLearn(Learn{Kind: BProtocol, Key: prk, ZoneID: zone, Src: f.SrcIP, Dst: endpoint(f.DstIP), Protocol: base.Protocol, Transport: f.Transport,
				Port: f.DstPort, Hour: -1, Count: 1, First: f.First, Last: f.Last})
		} else if pairKnown {
			sev := "warning"
			if otwire.Industrial(f.Protocol) {
				sev = "high"
			}
			c := base
			c.Kind, c.Severity, c.Key = KindNewProtocol, sev, KindNewProtocol+"|"+prk
			c.Title = fmt.Sprintf("Nuovo protocollo tra %s e %s: %s %s/%d", from, to, base.Protocol, f.Transport, f.DstPort)
			c.Evidence = flowEv
			addCand(c)
		}

		// Functions that change a device.
		for _, op := range f.Ops {
			if !otwire.Dangerous(op.Category) {
				continue
			}
			ok := OpKey(f.SrcIP, f.DstIP, f.Protocol, op.Code)
			if _, known := e.known(BOp, ok); known || learning {
				addLearn(Learn{Kind: BOp, Key: ok, ZoneID: zone, Src: f.SrcIP, Dst: endpoint(f.DstIP), Protocol: f.Protocol, Transport: f.Transport,
					Port: f.DstPort, Code: op.Code, Name: op.Name, Category: op.Category, Hour: -1, Count: op.Count, First: f.First, Last: f.Last})
				continue
			}
			c := base
			c.Kind, c.Severity, c.Key, c.Code, c.Count = KindDangerousOp, severityOfOp(op.Category), KindDangerousOp+"|"+ok, op.Code, op.Count
			c.Title = fmt.Sprintf("Comando %s (%s) da sorgente inattesa: %s → %s", op.Name, opWord(op.Category), from, to)
			c.Evidence = merge(flowEv, map[string]interface{}{"function": op.Name, "code": op.Code, "category": op.Category, "count": op.Count, "unit": op.Unit})
			addCand(c)
		}

		// Between zones, against the conduits.
		if srcZone != nil && dstZone != nil && *srcZone != *dstZone {
			svc := base.Protocol
			if svc == "unknown" {
				svc = ""
			}
			fl := otassets.Flow{SrcIP: f.SrcIP, DstIP: f.DstIP, Port: f.DstPort, Transport: f.Transport, Service: svc, SrcAssetID: srcID, DstAssetID: dstID,
				SrcZoneID: srcZone, DstZoneID: dstZone, Connections: f.Packets, LastSeen: f.Last}
			if fs := otassets.Conformance([]otassets.Flow{fl}, e.Conduits); len(fs) > 0 {
				ck := CrossKey(f.SrcIP, f.DstIP, svc, f.Transport, f.DstPort)
				if _, ok := e.known(BCrossZone, ck); !ok {
					sev := "high"
					if fs[0].Kind == "protocol_not_allowed" {
						sev = "warning"
					}
					c := base
					c.Kind, c.Severity, c.Key = KindCrossZone, sev, KindCrossZone+"|"+ck
					c.Title = fmt.Sprintf("Flusso tra zone non ammesso (%s): %s → %s, %s %s/%d", findingWord(fs[0].Kind), from, to, base.Protocol, f.Transport, f.DstPort)
					c.Evidence = merge(flowEv, map[string]interface{}{"finding": fs[0].Kind, "conduit_id": fs[0].ConduitID, "conduit": fs[0].Conduit})
					addCand(c)
				}
			}
		}
	}

	// Scans.
	srcs := make([]string, 0, len(scans))
	for s := range scans {
		srcs = append(srcs, s)
	}
	sort.Strings(srcs)
	for _, src := range srcs {
		s := scans[src]
		if _, ok := e.known(BScanner, src); ok {
			continue
		}
		maxNew, port := 0, ""
		for p, hs := range s.newHosts {
			if len(hs) > maxNew {
				maxNew, port = len(hs), p
			}
		}
		_, zone, name := e.asset(src)
		horizontal := maxNew >= e.ScanHosts && !e.Learning(zone)
		if len(s.unanswered) < e.ScanTargets && !horizontal {
			continue
		}
		id, _, _ := e.asset(src)
		targets := make([]string, 0, len(s.unanswered))
		for t := range s.unanswered {
			targets = append(targets, t)
		}
		sort.Strings(targets)
		if len(targets) > 50 {
			targets = targets[:50]
		}
		addCand(Candidate{Kind: KindScan, Severity: "high", Key: KindScan + "|" + src, SrcIP: src, SrcAsset: id, SrcZone: zone,
			Title: fmt.Sprintf("Scansione dalla sorgente %s: %d destinazioni senza risposta, %d nuovi host su %s", label(src, name), len(s.unanswered), maxNew, port),
			First: s.first, Last: s.last, Count: 1,
			Evidence: map[string]interface{}{"unanswered": len(s.unanswered), "new_hosts_on_port": maxNew, "port": port, "targets": targets}})
	}

	// Events.
	for _, ev := range b.Events {
		if ev.Kind != "ip_conflict" {
			continue
		}
		if _, ok := e.known(BIPConflict, ev.IP); ok {
			continue
		}
		id, zone, name := e.asset(ev.IP)
		addCand(Candidate{Kind: KindIPConflict, Severity: "high", Key: KindIPConflict + "|" + ev.IP, SrcIP: ev.IP, SrcAsset: id, SrcZone: zone,
			Title: "Indirizzo conteso da più MAC (possibile ARP spoofing): " + label(ev.IP, name) + " — " + strings.Join(ev.MACs, ", "),
			First: ev.At, Last: ev.At, Count: 1, Evidence: map[string]interface{}{"macs": ev.MACs, "detail": ev.Detail}})
	}

	ls := make([]Learn, 0, len(learn))
	for k, l := range learn {
		l.Hour = hourBits[k]
		ls = append(ls, *l)
	}
	sort.Slice(ls, func(i, j int) bool { return Bkey(ls[i].Kind, ls[i].Key) < Bkey(ls[j].Kind, ls[j].Key) })
	cs := make([]Candidate, 0, len(cands))
	for _, c := range cands {
		cs = append(cs, *c)
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].Key < cs[j].Key })
	return ls, cs
}

func merge(a, b map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

func hoursList(bits int) []int {
	out := []int{}
	for h := 0; h < 24; h++ {
		if bits&(1<<h) != 0 {
			out = append(out, h)
		}
	}
	return out
}

func opWord(cat string) string {
	switch cat {
	case otwire.CatWrite:
		return "scrittura"
	case otwire.CatProgram:
		return "programmazione"
	case otwire.CatControl:
		return "controllo/arresto"
	case otwire.CatFirmware:
		return "firmware"
	}
	return cat
}

func findingWord(k string) string {
	switch k {
	case "no_conduit":
		return "nessun condotto"
	case "direction":
		return "direzione non ammessa"
	case "protocol_not_allowed":
		return "protocollo non ammesso dal condotto"
	}
	return k
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
