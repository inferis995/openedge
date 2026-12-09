// Package otwire is what the passive OT sensor (services/ot-sensor) sends to
// core-api and how it reads the industrial protocols it sees on a mirror
// port (docs/modules/OT_IDS.md): the batch of summarized observations, and cheap,
// stateless decoders of Modbus/TCP, S7comm, EtherNet/IP and CIP, BACnet/IP,
// DNP3, IEC 60870-5-104 and OPC UA that name each message's function and
// its category (read, write, program, control, firmware…).
//
// Only the standard library: the sensor and core-api both import it.
package otwire

import (
	"fmt"
	"strings"
	"time"
)

// Categories of a function. Write, program, control and firmware change
// what a device does: the IDS watches who sends them.
const (
	CatRead       = "read"
	CatWrite      = "write"
	CatProgram    = "program"
	CatControl    = "control"
	CatFirmware   = "firmware"
	CatDiagnostic = "diagnostic"
	CatDiscovery  = "discovery"
	CatSession    = "session"
	CatMonitor    = "monitor"
	CatOther      = "other"
)

// Dangerous reports whether a category changes a device's state or program.
func Dangerous(cat string) bool {
	switch cat {
	case CatWrite, CatProgram, CatControl, CatFirmware:
		return true
	}
	return false
}

// Batch is what a sensor sends for one window (a minute by default).
type Batch struct {
	BatchID       string    `json:"batch_id"`
	SensorVersion string    `json:"sensor_version"`
	From          time.Time `json:"from"`
	To            time.Time `json:"to"`
	Flows         []Flow    `json:"flows"`
	Devices       []Device  `json:"devices"`
	Events        []Event   `json:"events"`
	Stats         Stats     `json:"stats"`
}

// Flow is the traffic between a client and a server port in the window,
// with the industrial functions the client asked for.
type Flow struct {
	SrcIP     string `json:"src_ip"`
	DstIP     string `json:"dst_ip"`
	SrcMAC    string `json:"src_mac,omitempty"`
	DstMAC    string `json:"dst_mac,omitempty"`
	DstPort   int    `json:"dst_port"`
	Transport string `json:"transport"` // tcp | udp | icmp
	// Protocol is the industrial protocol decoded (modbus, s7comm, enip,
	// bacnet, dnp3, iec104, opcua) or the port's well-known service.
	Protocol   string    `json:"protocol"`
	Packets    int64     `json:"packets"`
	Bytes      int64     `json:"bytes"`
	RevPackets int64     `json:"rev_packets"`
	RevBytes   int64     `json:"rev_bytes"`
	SYN        int64     `json:"syn,omitempty"`      // connection attempts (TCP SYN without ACK)
	Rejected   int64     `json:"rejected,omitempty"` // TCP resets from the server
	First      time.Time `json:"first"`
	Last       time.Time `json:"last"`
	Ops        []Op      `json:"ops,omitempty"`
}

// Answered reports whether the server answered at all.
func (f *Flow) Answered() bool { return f.RevPackets > 0 && f.Rejected == 0 }

// Op is a function of the protocol and how many times it was asked.
type Op struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Count    int64  `json:"count"`
	// Unit is the Modbus unit id, the DNP3 destination address, the IEC
	// 104 common address (-1: none).
	Unit int `json:"unit"`
}

// Device is a host seen on the wire.
type Device struct {
	MAC      string            `json:"mac,omitempty"`
	IP       string            `json:"ip,omitempty"`
	Hostname string            `json:"hostname,omitempty"`
	Sources  []string          `json:"sources"` // arp, dhcp, lldp, traffic
	Info     map[string]string `json:"info,omitempty"`
	First    time.Time         `json:"first"`
	Last     time.Time         `json:"last"`
}

// Event is something seen once that a flow does not tell: an address
// claimed by two MACs.
type Event struct {
	Kind   string    `json:"kind"` // ip_conflict
	At     time.Time `json:"at"`
	IP     string    `json:"ip,omitempty"`
	MACs   []string  `json:"macs,omitempty"`
	Detail string    `json:"detail,omitempty"`
}

// Stats say how the sensor is doing.
type Stats struct {
	Packets     int64            `json:"packets"`
	Bytes       int64            `json:"bytes"`
	Dropped     int64            `json:"dropped"`
	Decoded     map[string]int64 `json:"decoded,omitempty"`
	Malformed   int64            `json:"malformed,omitempty"`
	Interfaces  []string         `json:"interfaces,omitempty"`
	QueueFiles  int              `json:"queue_files"`
	QueueBytes  int64            `json:"queue_bytes"`
	QueueLost   int64            `json:"queue_lost,omitempty"`
	FlowsCapped int64            `json:"flows_capped,omitempty"`
}

// MaxOpsPerFlow bounds the distinct functions kept per flow.
const MaxOpsPerFlow = 64

// Validate checks a batch received from a sensor.
func (b *Batch) Validate() error {
	if strings.TrimSpace(b.BatchID) == "" || len(b.BatchID) > 64 {
		return fmt.Errorf("batch_id: 1 to 64 characters")
	}
	if len(b.Flows) > 200000 || len(b.Devices) > 100000 || len(b.Events) > 10000 {
		return fmt.Errorf("batch too large: split it")
	}
	for i := range b.Flows {
		f := &b.Flows[i]
		if f.SrcIP == "" || f.DstIP == "" {
			return fmt.Errorf("flow %d: addresses missing", i)
		}
		if len(f.Ops) > MaxOpsPerFlow {
			f.Ops = f.Ops[:MaxOpsPerFlow]
		}
		if f.DstPort < 0 || f.DstPort > 65535 {
			return fmt.Errorf("flow %d: port", i)
		}
	}
	return nil
}

// WellKnown names what usually listens on an OT network's ports (the
// names the inventory's Zeek import uses, docs/modules/OT_ASSETS.md).
var WellKnown = map[string]string{
	"tcp/502": "modbus", "tcp/102": "s7comm", "tcp/44818": "enip", "udp/44818": "enip", "udp/2222": "enip",
	"udp/47808": "bacnet", "tcp/20000": "dnp3", "udp/20000": "dnp3", "tcp/2404": "iec104", "tcp/4840": "opcua",
	"udp/161": "snmp", "udp/162": "snmp", "tcp/1883": "mqtt", "tcp/8883": "mqtt", "udp/34964": "profinet", "tcp/9600": "fins", "udp/9600": "fins",
	"tcp/5007": "melsec", "tcp/18245": "ge-srtp", "tcp/1911": "niagara-fox", "tcp/789": "crimson", "tcp/22": "ssh",
	"tcp/23": "telnet", "tcp/80": "http", "tcp/443": "https", "tcp/3389": "rdp", "tcp/5900": "vnc", "tcp/445": "smb",
	"tcp/21": "ftp", "udp/69": "tftp", "tcp/5938": "teamviewer", "udp/123": "ntp", "udp/53": "dns", "tcp/53": "dns",
	"udp/67": "dhcp", "udp/68": "dhcp", "udp/514": "syslog", "tcp/135": "msrpc", "udp/137": "netbios", "udp/138": "netbios",
	"tcp/139": "netbios", "udp/5353": "mdns", "udp/1900": "ssdp",
}

// Service names a port's service.
func Service(transport string, port int) string {
	return WellKnown[fmt.Sprintf("%s/%d", transport, port)]
}

// Industrial reports whether the decoders read the protocol.
func Industrial(p string) bool {
	switch p {
	case "modbus", "s7comm", "enip", "bacnet", "dnp3", "iec104", "opcua":
		return true
	}
	return false
}

// FlowState is what a decoder remembers of a flow between two packets.
type FlowState struct {
	// OPCUAPlain: the secure channel was opened with security policy None,
	// so the service of each message can be read.
	OPCUAPlain bool
}

// Decode reads the functions of one TCP or UDP payload of a protocol.
// toServer: the payload goes from the client to the server port.
func Decode(protocol string, payload []byte, toServer bool, st *FlowState) []Op {
	if len(payload) == 0 {
		return nil
	}
	switch protocol {
	case "modbus":
		return DecodeModbus(payload, toServer)
	case "s7comm":
		return DecodeS7(payload)
	case "enip":
		return DecodeENIP(payload)
	case "bacnet":
		return DecodeBACnet(payload)
	case "dnp3":
		return DecodeDNP3(payload)
	case "iec104":
		return DecodeIEC104(payload)
	case "opcua":
		if st == nil {
			st = &FlowState{}
		}
		return DecodeOPCUA(payload, toServer, st)
	}
	return nil
}

// Sniff names the industrial protocol of a payload by its first bytes,
// for a server on an unusual port ("" when none is recognized).
//
//nolint:gocyclo // one signature per protocol
func Sniff(transport string, p []byte) string {
	if transport == "udp" {
		if len(p) >= 4 && p[0] == 0x81 && int(p[2])<<8|int(p[3]) == len(p) {
			return "bacnet"
		}
		if len(p) >= 10 && p[0] == 0x05 && p[1] == 0x64 {
			return "dnp3"
		}
		return ""
	}
	switch {
	case len(p) >= 8 && p[2] == 0 && p[3] == 0 && int(p[4])<<8|int(p[5]) == len(p)-6 && p[7] > 0 && p[7] < 0x80+0x5b:
		return "modbus"
	case len(p) >= 7 && p[0] == 0x03 && p[1] == 0x00 && int(p[2])<<8|int(p[3]) == len(p) && (p[5] == 0xF0 || p[5] == 0xE0 || p[5] == 0xD0):
		return "s7comm"
	case len(p) >= 10 && p[0] == 0x05 && p[1] == 0x64:
		return "dnp3"
	case len(p) >= 6 && p[0] == 0x68 && int(p[1]) == len(p)-2:
		return "iec104"
	case len(p) >= 8 && (string(p[:3]) == "HEL" || string(p[:3]) == "OPN" || string(p[:3]) == "MSG") && (p[3] == 'F' || p[3] == 'C'):
		return "opcua"
	case len(p) >= 24 && int(p[2])|int(p[3])<<8 == len(p)-24 && (p[0] == 0x65 || p[0] == 0x6F || p[0] == 0x70 || p[0] == 0x63) && p[1] == 0:
		return "enip"
	}
	return ""
}

// ops counts functions by code.
type ops struct {
	list []Op
	idx  map[string]int
}

func (o *ops) add(code, name, cat string, unit int) {
	if o.idx == nil {
		o.idx = map[string]int{}
	}
	k := fmt.Sprintf("%s/%d", code, unit)
	if i, ok := o.idx[k]; ok {
		o.list[i].Count++
		return
	}
	if len(o.list) >= MaxOpsPerFlow {
		return
	}
	o.idx[k] = len(o.list)
	o.list = append(o.list, Op{Code: code, Name: name, Category: cat, Count: 1, Unit: unit})
}

// Merge adds the counts of b to a (same code and unit).
func Merge(a []Op, b []Op) []Op {
	o := ops{list: a, idx: map[string]int{}}
	for i := range a {
		o.idx[fmt.Sprintf("%s/%d", a[i].Code, a[i].Unit)] = i
	}
	for _, x := range b {
		k := fmt.Sprintf("%s/%d", x.Code, x.Unit)
		if i, ok := o.idx[k]; ok {
			o.list[i].Count += x.Count
			continue
		}
		if len(o.list) >= MaxOpsPerFlow {
			continue
		}
		o.idx[k] = len(o.list)
		o.list = append(o.list, x)
	}
	return o.list
}

func hex(v int) string { return fmt.Sprintf("0x%02X", v) }
