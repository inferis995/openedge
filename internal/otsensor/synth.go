package otsensor

import (
	"encoding/binary"
	"io"
	"net"
	"time"

	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/gopacket/gopacket/pcapgo"
)

// Synth builds Ethernet frames and writes them as a pcap file: the tests
// and the acceptance run make the traffic they feed the sensor with it
// (no capture from elsewhere). Hosts are named by their last octet on
// 10.10.0.0/16 unless an address is given.
type Synth struct {
	At     time.Time
	frames []synthFrame
	seq    map[string]uint32
}

type synthFrame struct {
	at   time.Time
	data []byte
}

// NewSynth starts a capture at t.
func NewSynth(t time.Time) *Synth { return &Synth{At: t, seq: map[string]uint32{}} }

// MAC is a host's made-up MAC.
func MAC(ip string) net.HardwareAddr {
	x := net.ParseIP(ip).To4()
	if x == nil {
		return net.HardwareAddr{0x02, 0, 0, 0, 0, 1}
	}
	return net.HardwareAddr{0x02, 0x00, x[0], x[1], x[2], x[3]}
}

// Advance moves the clock.
func (s *Synth) Advance(d time.Duration) { s.At = s.At.Add(d) }

func (s *Synth) add(ls ...gopacket.SerializableLayer) {
	buf := gopacket.NewSerializeBuffer()
	opts := gopacket.SerializeOptions{FixLengths: true, ComputeChecksums: true}
	if err := gopacket.SerializeLayers(buf, opts, ls...); err != nil {
		panic(err)
	}
	s.frames = append(s.frames, synthFrame{s.At, append([]byte(nil), buf.Bytes()...)})
	s.At = s.At.Add(time.Millisecond)
}

func eth(src, dst string, t layers.EthernetType) *layers.Ethernet {
	d := MAC(dst)
	if dst == "255.255.255.255" {
		d = layers.EthernetBroadcast
	}
	return &layers.Ethernet{SrcMAC: MAC(src), DstMAC: d, EthernetType: t}
}

func ip4(src, dst string, p layers.IPProtocol) *layers.IPv4 {
	return &layers.IPv4{Version: 4, TTL: 64, Protocol: p, SrcIP: net.ParseIP(src).To4(), DstIP: net.ParseIP(dst).To4()}
}

// TCP sends one TCP segment.
func (s *Synth) TCP(src string, sport uint16, dst string, dport uint16, syn, ack, rst bool, payload []byte) {
	k := src + ">" + dst
	s.seq[k] += 100
	t := &layers.TCP{SrcPort: layers.TCPPort(sport), DstPort: layers.TCPPort(dport), SYN: syn, ACK: ack, RST: rst, PSH: len(payload) > 0,
		Seq: s.seq[k], Window: 8192}
	ip := ip4(src, dst, layers.IPProtocolTCP)
	_ = t.SetNetworkLayerForChecksum(ip)
	s.add(eth(src, dst, layers.EthernetTypeIPv4), ip, t, gopacket.Payload(payload))
}

// Session opens a TCP connection, sends the requests (each answered with
// an empty acknowledgement and the response when given) and closes.
func (s *Synth) Session(client, server string, port uint16, requests ...[]byte) {
	cport := uint16(40000 + len(s.frames)%20000)
	s.TCP(client, cport, server, port, true, false, false, nil)
	s.TCP(server, port, client, cport, true, true, false, nil)
	s.TCP(client, cport, server, port, false, true, false, nil)
	for _, r := range requests {
		s.TCP(client, cport, server, port, false, true, false, r)
		s.TCP(server, port, client, cport, false, true, false, []byte{0})
	}
}

// Refused is a connection attempt the server resets (a closed port).
func (s *Synth) Refused(client, server string, port uint16) {
	cport := uint16(50000 + len(s.frames)%10000)
	s.TCP(client, cport, server, port, true, false, false, nil)
	s.TCP(server, port, client, cport, false, true, true, nil)
}

// UDP sends one datagram.
func (s *Synth) UDP(src string, sport uint16, dst string, dport uint16, payload []byte) {
	u := &layers.UDP{SrcPort: layers.UDPPort(sport), DstPort: layers.UDPPort(dport)}
	ip := ip4(src, dst, layers.IPProtocolUDP)
	_ = u.SetNetworkLayerForChecksum(ip)
	s.add(eth(src, dst, layers.EthernetTypeIPv4), ip, u, gopacket.Payload(payload))
}

// ARP sends a reply in which mac says it has ip.
func (s *Synth) ARP(ip string, mac net.HardwareAddr) {
	a := &layers.ARP{AddrType: layers.LinkTypeEthernet, Protocol: layers.EthernetTypeIPv4, HwAddressSize: 6, ProtAddressSize: 4,
		Operation: layers.ARPReply, SourceHwAddress: mac, SourceProtAddress: net.ParseIP(ip).To4(),
		DstHwAddress: layers.EthernetBroadcast, DstProtAddress: net.ParseIP(ip).To4()}
	s.add(&layers.Ethernet{SrcMAC: mac, DstMAC: layers.EthernetBroadcast, EthernetType: layers.EthernetTypeARP}, a)
}

// DHCPRequest is a client asking for ip under a host name.
func (s *Synth) DHCPRequest(ip, hostname, vendor string) {
	mac := MAC(ip)
	d := &layers.DHCPv4{Operation: layers.DHCPOpRequest, HardwareType: layers.LinkTypeEthernet, HardwareLen: 6, Xid: 7, ClientHWAddr: mac,
		Options: layers.DHCPOptions{
			layers.NewDHCPOption(layers.DHCPOptMessageType, []byte{byte(layers.DHCPMsgTypeRequest)}),
			layers.NewDHCPOption(layers.DHCPOptRequestIP, net.ParseIP(ip).To4()),
			layers.NewDHCPOption(layers.DHCPOptHostname, []byte(hostname)),
			layers.NewDHCPOption(layers.DHCPOptClassID, []byte(vendor)),
			layers.NewDHCPOption(layers.DHCPOptEnd, nil),
		}}
	u := &layers.UDP{SrcPort: 68, DstPort: 67}
	ipl := &layers.IPv4{Version: 4, TTL: 64, Protocol: layers.IPProtocolUDP, SrcIP: net.IPv4zero.To4(), DstIP: net.IPv4bcast.To4()}
	_ = u.SetNetworkLayerForChecksum(ipl)
	s.add(&layers.Ethernet{SrcMAC: mac, DstMAC: layers.EthernetBroadcast, EthernetType: layers.EthernetTypeIPv4}, ipl, u, d)
}

// LLDP is a switch announcing itself.
func (s *Synth) LLDP(mgmt, sysName, sysDesc string) {
	mac := MAC(mgmt)
	tlv := func(t byte, v []byte) []byte {
		h := uint16(t)<<9 | uint16(len(v))
		return append([]byte{byte(h >> 8), byte(h)}, v...)
	}
	var b []byte
	b = append(b, tlv(1, append([]byte{4}, mac...))...)              // chassis: MAC
	b = append(b, tlv(2, append([]byte{5}, []byte("port 3")...))...) // port: interface name
	b = append(b, tlv(3, []byte{0, 120})...)                         // TTL
	b = append(b, tlv(5, []byte(sysName))...)
	b = append(b, tlv(6, []byte(sysDesc))...)
	b = append(b, tlv(7, []byte{0, 0x04, 0, 0x04})...) // capabilities: bridge, enabled
	ma := append([]byte{5, 1}, net.ParseIP(mgmt).To4()...)
	ma = append(ma, 2, 0, 0, 0, 1, 0)
	b = append(b, tlv(8, ma)...)
	b = append(b, 0, 0)
	s.add(&layers.Ethernet{SrcMAC: mac, DstMAC: net.HardwareAddr{0x01, 0x80, 0xc2, 0, 0, 0x0e}, EthernetType: layers.EthernetTypeLinkLayerDiscovery},
		gopacket.Payload(b))
}

// Ping is an echo request (answered or not).
func (s *Synth) Ping(src, dst string, answered bool) {
	req := &layers.ICMPv4{TypeCode: layers.CreateICMPv4TypeCode(layers.ICMPv4TypeEchoRequest, 0), Id: 1, Seq: 1}
	s.add(eth(src, dst, layers.EthernetTypeIPv4), ip4(src, dst, layers.IPProtocolICMPv4), req)
	if answered {
		rep := &layers.ICMPv4{TypeCode: layers.CreateICMPv4TypeCode(layers.ICMPv4TypeEchoReply, 0), Id: 1, Seq: 1}
		s.add(eth(dst, src, layers.EthernetTypeIPv4), ip4(dst, src, layers.IPProtocolICMPv4), rep)
	}
}

// WritePcap writes the frames as a classic pcap file.
func (s *Synth) WritePcap(w io.Writer) error {
	pw := pcapgo.NewWriter(w)
	if err := pw.WriteFileHeader(65535, layers.LinkTypeEthernet); err != nil {
		return err
	}
	for _, f := range s.frames {
		if err := pw.WritePacket(gopacket.CaptureInfo{Timestamp: f.at, CaptureLength: len(f.data), Length: len(f.data)}, f.data); err != nil {
			return err
		}
	}
	return nil
}

// Frames answers the frames and their times (for feeding an aggregator).
func (s *Synth) Frames() ([][]byte, []time.Time) {
	d := make([][]byte, len(s.frames))
	t := make([]time.Time, len(s.frames))
	for i, f := range s.frames {
		d[i], t[i] = f.data, f.at
	}
	return d, t
}

// ---- requests of the industrial protocols ------------------------------------

// ModbusRequest is a Modbus/TCP request.
func ModbusRequest(unit byte, pdu ...byte) []byte {
	b := []byte{0x00, 0x01, 0x00, 0x00, 0, 0, unit}
	binary.BigEndian.PutUint16(b[4:6], uint16(len(pdu)+1))
	return append(b, pdu...)
}

// S7Job is an S7comm job over TPKT/COTP with the given parameters
// (function first).
func S7Job(param ...byte) []byte {
	s7 := []byte{0x32, 0x01, 0, 0, 0, 1, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(s7[6:8], uint16(len(param)))
	s7 = append(s7, param...)
	b := append([]byte{0x03, 0x00, 0, 0, 0x02, 0xF0, 0x80}, s7...)
	binary.BigEndian.PutUint16(b[2:4], uint16(len(b)))
	return b
}

// DNP3Request is a DNP3 request with the given function to an outstation.
func DNP3Request(fc byte, dst uint16) []byte {
	user := []byte{0xC0, 0xC0, fc, 0x0C, 0x01, 0x28}
	b := []byte{0x05, 0x64, byte(5 + len(user)), 0xC4, 0, 0, 0x03, 0x00, 0xAA, 0xBB}
	binary.LittleEndian.PutUint16(b[4:6], dst)
	b = append(b, user...)
	return append(b, 0xCC, 0xDD)
}
