// Package otsensor is the passive OT sensor (services/ot-sensor,
// docs/modules/OT_IDS.md): it reads frames from a mirror port or from pcap files,
// never sends one, decodes Ethernet, VLAN, IPv4/IPv6, TCP, UDP, ICMP, ARP,
// DHCP and LLDP with gopacket and the industrial protocols with
// internal/otwire, summarizes a window of traffic (flows with their
// function counts, devices, events) and ships it to core-api over HTTPS
// with a per-sensor token, through a queue on disk.
package otsensor

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"

	"github.com/ralph/industrial-edge-middleware/internal/otwire"
)

// MaxFlows bounds the flows of one window; more are counted, not kept.
const MaxFlows = 100000

type flowKey struct {
	client, server string
	port           uint16
	transport      string
}

type flowAcc struct {
	otwire.Flow
	ops     []otwire.Op
	state   otwire.FlowState
	sniffed int
}

// orientKey is a conversation whatever its direction.
type orientKey struct {
	a, b      string // "ip:port", a < b
	transport string
}

type orientVal struct {
	serverIsA bool
	used      time.Time
}

// Aggregator summarizes the frames of a window. Safe for one reader and a
// flushing timer at once.
type Aggregator struct {
	Window  time.Duration
	Version string

	mu      sync.Mutex
	from    time.Time
	flows   map[flowKey]*flowAcc
	orient  map[orientKey]orientVal
	devices map[string]*otwire.Device
	arp     map[string]map[string]time.Time
	stats   otwire.Stats
	last    time.Time
	beat    bool

	eth     layers.Ethernet
	dot1q   layers.Dot1Q
	ip4     layers.IPv4
	ip6     layers.IPv6
	tcp     layers.TCP
	udp     layers.UDP
	icmp    layers.ICMPv4
	arpL    layers.ARP
	payload gopacket.Payload
	parser  *gopacket.DecodingLayerParser
	decoded []gopacket.LayerType
}

// NewAggregator makes an aggregator for windows of the given length.
func NewAggregator(window time.Duration, version string) *Aggregator {
	if window <= 0 {
		window = time.Minute
	}
	a := &Aggregator{Window: window, Version: version}
	a.parser = gopacket.NewDecodingLayerParser(layers.LayerTypeEthernet, &a.eth, &a.dot1q, &a.ip4, &a.ip6, &a.tcp, &a.udp, &a.icmp, &a.arpL, &a.payload)
	a.parser.IgnoreUnsupported = true
	a.reset()
	a.orient = map[orientKey]orientVal{}
	return a
}

func (a *Aggregator) reset() {
	a.flows = map[flowKey]*flowAcc{}
	a.devices = map[string]*otwire.Device{}
	a.arp = map[string]map[string]time.Time{}
	a.stats = otwire.Stats{Decoded: map[string]int64{}}
	a.from = time.Time{}
	a.beat = false
}

// Beat marks a window with no traffic to send all the same: the batch is
// the sensor's heartbeat.
func (a *Aggregator) Beat(t time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.from.IsZero() {
		a.from = t
	}
	if t.After(a.last) {
		a.last = t
	}
	a.beat = true
}

// AddDropped counts frames the kernel dropped.
func (a *Aggregator) AddDropped(n int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stats.Dropped += n
}

// Due reports whether a frame at t belongs to the next window.
func (a *Aggregator) Due(t time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.from.IsZero() && t.Sub(a.from) >= a.Window
}

// Empty reports whether the window saw nothing.
func (a *Aggregator) Empty() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats.Packets == 0 && !a.beat
}

// Packet reads one Ethernet frame.
//
//nolint:gocyclo // one case per layer, then the flow
func (a *Aggregator) Packet(data []byte, ts time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.from.IsZero() {
		a.from = ts
	}
	if ts.After(a.last) {
		a.last = ts
	}
	a.stats.Packets++
	a.stats.Bytes += int64(len(data))
	if err := a.parser.DecodeLayers(data, &a.decoded); err != nil {
		a.stats.Malformed++
	}
	var srcIP, dstIP string
	var transport string
	var sport, dport uint16
	var payload []byte
	var syn, ack, rst bool
	var icmpType uint8
	for _, l := range a.decoded {
		switch l {
		case layers.LayerTypeIPv4:
			srcIP, dstIP = a.ip4.SrcIP.String(), a.ip4.DstIP.String()
		case layers.LayerTypeIPv6:
			srcIP, dstIP = a.ip6.SrcIP.String(), a.ip6.DstIP.String()
		case layers.LayerTypeTCP:
			transport, sport, dport, payload = "tcp", uint16(a.tcp.SrcPort), uint16(a.tcp.DstPort), a.tcp.Payload
			syn, ack, rst = a.tcp.SYN, a.tcp.ACK, a.tcp.RST
		case layers.LayerTypeUDP:
			transport, sport, dport, payload = "udp", uint16(a.udp.SrcPort), uint16(a.udp.DstPort), a.udp.Payload
		case layers.LayerTypeICMPv4:
			transport, icmpType = "icmp", a.icmp.TypeCode.Type()
		case layers.LayerTypeARP:
			a.arpFrame(ts)
			return
		}
	}
	if len(a.decoded) > 0 && a.decoded[0] == layers.LayerTypeEthernet && a.eth.EthernetType == layers.EthernetTypeLinkLayerDiscovery {
		a.lldp(data, ts)
		return
	}
	if srcIP == "" {
		return
	}
	srcMAC, dstMAC := a.eth.SrcMAC.String(), a.eth.DstMAC.String()
	if unicastHost(srcIP) {
		a.device(srcMAC, srcIP, "", "traffic", nil, ts)
	}
	switch transport {
	case "udp":
		if sport == 68 || dport == 67 || sport == 67 {
			a.dhcp(payload, ts)
		}
	case "icmp":
		// Echo requests make a flow (a ping sweep is a scan); replies answer it.
		switch icmpType {
		case layers.ICMPv4TypeEchoRequest:
			f := a.flow(flowKey{srcIP, dstIP, 0, "icmp"}, srcMAC, dstMAC, "icmp", ts)
			if f != nil {
				f.Packets++
				f.Bytes += int64(len(data))
			}
		case layers.ICMPv4TypeEchoReply:
			if f := a.flows[flowKey{dstIP, srcIP, 0, "icmp"}]; f != nil {
				f.RevPackets++
				f.RevBytes += int64(len(data))
			}
		}
		return
	case "":
		return
	}
	toServer := a.orientation(srcIP, sport, dstIP, dport, transport, syn, ack)
	k := flowKey{srcIP, dstIP, dport, transport}
	cmac, smac := srcMAC, dstMAC
	if !toServer {
		k = flowKey{dstIP, srcIP, sport, transport}
		cmac, smac = dstMAC, srcMAC
	}
	proto := otwire.Service(transport, int(k.port))
	f := a.flow(k, cmac, smac, proto, ts)
	if f == nil {
		return
	}
	if toServer {
		f.Packets++
		f.Bytes += int64(len(data))
		if syn && !ack {
			f.SYN++
		}
	} else {
		f.RevPackets++
		f.RevBytes += int64(len(data))
		if rst {
			f.Rejected++
		}
	}
	if len(payload) == 0 {
		return
	}
	if !otwire.Industrial(f.Protocol) && f.sniffed < 5 {
		f.sniffed++
		if p := otwire.Sniff(transport, payload); p != "" {
			f.Protocol = p
		}
	}
	if otwire.Industrial(f.Protocol) {
		if ops := otwire.Decode(f.Protocol, payload, toServer, &f.state); len(ops) > 0 {
			f.ops = otwire.Merge(f.ops, ops)
			a.stats.Decoded[f.Protocol]++
		}
	}
}

func (a *Aggregator) flow(k flowKey, cmac, smac, proto string, ts time.Time) *flowAcc {
	f := a.flows[k]
	if f == nil {
		if len(a.flows) >= MaxFlows {
			a.stats.FlowsCapped++
			return nil
		}
		f = &flowAcc{Flow: otwire.Flow{SrcIP: k.client, DstIP: k.server, DstPort: int(k.port), Transport: k.transport, Protocol: proto, First: ts}}
		a.flows[k] = f
	}
	if f.SrcMAC == "" && unicastMAC(cmac) {
		f.SrcMAC = cmac
	}
	if f.DstMAC == "" && unicastMAC(smac) {
		f.DstMAC = smac
	}
	f.Last = ts
	return f
}

// knownPort: a port a server is expected on.
func knownPort(transport string, p uint16) bool {
	return otwire.Service(transport, int(p)) != ""
}

// orientation decides who is the client of a conversation: the sender of a
// SYN, the side remembered, else the side on a well-known port (the
// destination when both are, as BACnet's 47808), else the lower port.
// It answers whether this frame goes to the server.
func (a *Aggregator) orientation(src string, sport uint16, dst string, dport uint16, transport string, syn, ack bool) bool {
	sa, da := net.JoinHostPort(src, itoa(int(sport))), net.JoinHostPort(dst, itoa(int(dport)))
	k := orientKey{sa, da, transport}
	srcIsA := true
	if da < sa {
		k = orientKey{da, sa, transport}
		srcIsA = false
	}
	var serverIsSrc bool
	switch v, ok := a.orient[k]; {
	case transport == "tcp" && syn && !ack:
		serverIsSrc = false
	case transport == "tcp" && syn && ack:
		serverIsSrc = true
	case ok:
		serverIsSrc = v.serverIsA == srcIsA
	case knownPort(transport, dport):
		serverIsSrc = false
	case knownPort(transport, sport):
		serverIsSrc = true
	default:
		serverIsSrc = sport < dport
	}
	if len(a.orient) < 500000 {
		a.orient[k] = orientVal{serverIsA: serverIsSrc == srcIsA, used: a.last}
	}
	return !serverIsSrc
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [6]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func unicastMAC(m string) bool {
	hw, err := net.ParseMAC(m)
	return err == nil && len(hw) == 6 && hw[0]&1 == 0 && m != "00:00:00:00:00:00"
}

func unicastHost(ip string) bool {
	x := net.ParseIP(ip)
	return x != nil && !x.IsUnspecified() && !x.IsMulticast() && !x.IsLoopback() && !x.Equal(net.IPv4bcast) &&
		(x.To4() == nil || x.To4()[3] != 255)
}

func (a *Aggregator) device(mac, ip, hostname, source string, info map[string]string, ts time.Time) {
	if !unicastMAC(mac) {
		mac = ""
	}
	if ip != "" && !unicastHost(ip) {
		ip = ""
	}
	if mac == "" && ip == "" {
		return
	}
	k := mac + "|" + ip
	d := a.devices[k]
	if d == nil {
		if len(a.devices) >= 50000 {
			return
		}
		d = &otwire.Device{MAC: mac, IP: ip, First: ts}
		a.devices[k] = d
	}
	d.Last = ts
	if hostname != "" {
		d.Hostname = hostname
	}
	found := false
	for _, s := range d.Sources {
		if s == source {
			found = true
		}
	}
	if !found {
		d.Sources = append(d.Sources, source)
	}
	for k, v := range info {
		if v == "" {
			continue
		}
		if d.Info == nil {
			d.Info = map[string]string{}
		}
		d.Info[k] = v
	}
}

func (a *Aggregator) arpFrame(ts time.Time) {
	mac := net.HardwareAddr(a.arpL.SourceHwAddress).String()
	ip := net.IP(a.arpL.SourceProtAddress).String()
	if ip == "0.0.0.0" || !unicastMAC(mac) {
		return // a probe claims no address
	}
	a.device(mac, ip, "", "arp", nil, ts)
	m := a.arp[ip]
	if m == nil {
		m = map[string]time.Time{}
		a.arp[ip] = m
	}
	m[mac] = ts
}

func (a *Aggregator) dhcp(payload []byte, ts time.Time) {
	var d layers.DHCPv4
	if err := d.DecodeFromBytes(payload, gopacket.NilDecodeFeedback); err != nil {
		return
	}
	mac := d.ClientHWAddr.String()
	var host, vendor, requested string
	var msgType layers.DHCPMsgType
	for _, o := range d.Options {
		switch o.Type {
		case layers.DHCPOptHostname:
			host = cleanText(string(o.Data))
		case layers.DHCPOptClassID:
			vendor = cleanText(string(o.Data))
		case layers.DHCPOptRequestIP:
			if len(o.Data) == 4 {
				requested = net.IP(o.Data).String()
			}
		case layers.DHCPOptMessageType:
			if len(o.Data) == 1 {
				msgType = layers.DHCPMsgType(o.Data[0])
			}
		}
	}
	ip := ""
	switch {
	case msgType == layers.DHCPMsgTypeAck && d.YourClientIP != nil && !d.YourClientIP.IsUnspecified():
		ip = d.YourClientIP.String()
	case d.ClientIP != nil && !d.ClientIP.IsUnspecified():
		ip = d.ClientIP.String()
	case msgType == layers.DHCPMsgTypeRequest:
		ip = requested
	}
	a.device(mac, ip, host, "dhcp", map[string]string{"dhcp_vendor_class": vendor}, ts)
}

func (a *Aggregator) lldp(data []byte, ts time.Time) {
	p := gopacket.NewPacket(data, layers.LayerTypeEthernet, gopacket.NoCopy)
	info, _ := p.Layer(layers.LayerTypeLinkLayerDiscoveryInfo).(*layers.LinkLayerDiscoveryInfo)
	base, _ := p.Layer(layers.LayerTypeLinkLayerDiscovery).(*layers.LinkLayerDiscovery)
	if info == nil {
		return
	}
	ip := ""
	if (info.MgmtAddress.Subtype == layers.IANAAddressFamilyIPV4 && len(info.MgmtAddress.Address) == 4) ||
		(info.MgmtAddress.Subtype == layers.IANAAddressFamilyIPV6 && len(info.MgmtAddress.Address) == 16) {
		ip = net.IP(info.MgmtAddress.Address).String()
	}
	caps := []string{}
	c := info.SysCapabilities.EnabledCap
	for _, x := range []struct {
		on   bool
		name string
	}{{c.Bridge, "bridge"}, {c.Router, "router"}, {c.WLANAP, "wlan_ap"}, {c.Phone, "phone"}, {c.StationOnly, "station"}} {
		if x.on {
			caps = append(caps, x.name)
		}
	}
	m := map[string]string{"lldp_system_description": cleanText(info.SysDescription), "lldp_capabilities": strings.Join(caps, ","),
		"lldp_port_description": cleanText(info.PortDescription)}
	if base != nil {
		m["lldp_port_id"] = cleanText(string(base.PortID.ID))
	}
	a.device(a.eth.SrcMAC.String(), ip, cleanText(info.SysName), "lldp", m, ts)
}

func cleanText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// Flush answers the window's batch and starts the next window.
func (a *Aggregator) Flush(now time.Time) *otwire.Batch {
	a.mu.Lock()
	defer a.mu.Unlock()
	from := a.from
	if from.IsZero() {
		from = now.Add(-a.Window)
	}
	to := a.last
	if to.Before(from) {
		to = from
	}
	b := &otwire.Batch{BatchID: newID(), SensorVersion: a.Version, From: from, To: to, Stats: a.stats}
	b.Flows = make([]otwire.Flow, 0, len(a.flows))
	for _, f := range a.flows {
		x := f.Flow
		x.Ops = f.ops
		sort.Slice(x.Ops, func(i, j int) bool { return x.Ops[i].Code < x.Ops[j].Code })
		b.Flows = append(b.Flows, x)
	}
	sort.Slice(b.Flows, func(i, j int) bool {
		if b.Flows[i].SrcIP != b.Flows[j].SrcIP {
			return b.Flows[i].SrcIP < b.Flows[j].SrcIP
		}
		if b.Flows[i].DstIP != b.Flows[j].DstIP {
			return b.Flows[i].DstIP < b.Flows[j].DstIP
		}
		return b.Flows[i].DstPort < b.Flows[j].DstPort
	})
	b.Devices = a.deviceList()
	for ip, macs := range a.arp {
		if len(macs) < 2 {
			continue
		}
		e := otwire.Event{Kind: "ip_conflict", IP: ip}
		for m, t := range macs {
			e.MACs = append(e.MACs, m)
			if t.After(e.At) {
				e.At = t
			}
		}
		sort.Strings(e.MACs)
		e.Detail = "address claimed by " + strings.Join(e.MACs, ", ")
		b.Events = append(b.Events, e)
	}
	sort.Slice(b.Events, func(i, j int) bool { return b.Events[i].IP < b.Events[j].IP })
	// Forget the orientation of conversations quiet for an hour.
	for k, v := range a.orient {
		if a.last.Sub(v.used) > time.Hour {
			delete(a.orient, k)
		}
	}
	a.reset()
	return b
}

// deviceList merges the devices by MAC and address. A MAC seen with many
// addresses in traffic is a router's: those addresses keep no MAC.
func (a *Aggregator) deviceList() []otwire.Device {
	ipsOf := map[string]map[string]bool{}
	for _, d := range a.devices {
		if d.MAC != "" && d.IP != "" {
			if ipsOf[d.MAC] == nil {
				ipsOf[d.MAC] = map[string]bool{}
			}
			ipsOf[d.MAC][d.IP] = true
		}
	}
	merged := map[string]*otwire.Device{}
	keys := []string{}
	for _, d := range a.devices {
		x := *d
		if x.MAC != "" && x.IP != "" && len(ipsOf[x.MAC]) > 4 && onlyTraffic(x.Sources) {
			x.MAC = ""
		}
		k := x.MAC + "|" + x.IP
		if m, ok := merged[k]; ok {
			for _, s := range x.Sources {
				found := false
				for _, y := range m.Sources {
					found = found || y == s
				}
				if !found {
					m.Sources = append(m.Sources, s)
				}
			}
			if x.Hostname != "" {
				m.Hostname = x.Hostname
			}
			if x.First.Before(m.First) {
				m.First = x.First
			}
			if x.Last.After(m.Last) {
				m.Last = x.Last
			}
			continue
		}
		merged[k] = &x
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]otwire.Device, 0, len(keys))
	for _, k := range keys {
		d := merged[k]
		sort.Strings(d.Sources)
		out = append(out, *d)
	}
	return out
}

func onlyTraffic(s []string) bool { return len(s) == 1 && s[0] == "traffic" }

func newID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
