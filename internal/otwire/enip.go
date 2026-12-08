package otwire

import "encoding/binary"

// EtherNet/IP: a 24-byte encapsulation header (command, length, session,
// status, context, options, little-endian), then for SendRRData and
// SendUnitData the common packet format whose data item carries a CIP
// request: service, request path (class, instance, symbol), data. The
// Connection Manager's Unconnected Send and the Multiple Service Packet
// are opened to read the requests inside.

//nolint:dupl // a table of the protocol, like the others
var enipCommands = map[int]fn{
	0x0004: {"List Services", CatDiscovery}, 0x0063: {"List Identity", CatDiscovery}, 0x0064: {"List Interfaces", CatDiscovery},
	0x0065: {"Register Session", CatSession}, 0x0066: {"Unregister Session", CatSession},
}

//nolint:dupl // a table of the protocol, like the others
var cipServices = map[int]fn{
	0x01: {"Get Attributes All", CatRead}, 0x02: {"Set Attributes All", CatWrite}, 0x03: {"Get Attribute List", CatRead},
	0x04: {"Set Attribute List", CatWrite}, 0x05: {"Reset", CatControl}, 0x06: {"Start", CatControl}, 0x07: {"Stop", CatControl},
	0x08: {"Create", CatWrite}, 0x09: {"Delete", CatWrite}, 0x0A: {"Multiple Service Packet", CatOther}, 0x0D: {"Apply Attributes", CatWrite},
	0x0E: {"Get Attribute Single", CatRead}, 0x10: {"Set Attribute Single", CatWrite}, 0x11: {"Find Next Object Instance", CatDiscovery},
	0x15: {"Restore", CatWrite}, 0x16: {"Save", CatWrite}, 0x18: {"Get Member", CatRead}, 0x19: {"Set Member", CatWrite},
	0x4C: {"Read Tag", CatRead}, 0x4D: {"Write Tag", CatWrite}, 0x4E: {"Read Modify Write Tag", CatWrite},
	0x52: {"Read Tag Fragmented", CatRead}, 0x53: {"Write Tag Fragmented", CatWrite}, 0x55: {"Get Instance Attribute List", CatDiscovery},
}

var cipConnMgr = map[int]fn{
	0x52: {"Unconnected Send", CatOther}, 0x54: {"Forward Open", CatSession}, 0x5B: {"Large Forward Open", CatSession},
	0x4E: {"Forward Close", CatSession},
}

// DecodeENIP reads the commands and CIP services of an EtherNet/IP payload.
func DecodeENIP(p []byte) []Op {
	var o ops
	for len(p) >= 24 {
		cmd := int(binary.LittleEndian.Uint16(p[0:2]))
		n := int(binary.LittleEndian.Uint16(p[2:4]))
		body := p[24:]
		if n < len(body) {
			body = body[:n]
		}
		switch cmd {
		case 0x006F, 0x0070:
			cpf(&o, body, cmd == 0x0070)
		default:
			if x, ok := enipCommands[cmd]; ok {
				o.add("enip:"+hex(cmd), x.name, x.cat, -1)
			} else if cmd != 0 {
				o.add("enip:"+hex(cmd), "Command "+hex(cmd), CatOther, -1)
			}
		}
		if 24+n >= len(p) {
			break
		}
		p = p[24+n:]
	}
	return o.list
}

// cpf reads the common packet format of SendRRData/SendUnitData.
func cpf(o *ops, b []byte, connected bool) {
	if len(b) < 8 {
		return
	}
	count := int(binary.LittleEndian.Uint16(b[6:8]))
	b = b[8:]
	for i := 0; i < count && len(b) >= 4; i++ {
		typ := int(binary.LittleEndian.Uint16(b[0:2]))
		n := int(binary.LittleEndian.Uint16(b[2:4]))
		if 4+n > len(b) {
			n = len(b) - 4
		}
		data := b[4 : 4+n]
		switch typ {
		case 0x00B2:
			cipRequest(o, data, 0)
		case 0x00B1:
			if connected && len(data) > 2 {
				cipRequest(o, data[2:], 0) // sequence count first
			}
		}
		b = b[4+n:]
	}
}

// cipPath reads the class of a request path and whether it names a symbol.
func cipPath(path []byte) (class int, symbol bool) {
	class = -1
	for len(path) >= 2 {
		seg := path[0]
		switch {
		case seg == 0x20:
			class = int(path[1])
			path = path[2:]
		case seg == 0x21 && len(path) >= 4:
			class = int(binary.LittleEndian.Uint16(path[2:4]))
			path = path[4:]
		case seg == 0x24 || seg == 0x28 || seg == 0x30:
			path = path[2:]
		case (seg == 0x25 || seg == 0x29 || seg == 0x31) && len(path) >= 4:
			path = path[4:]
		case seg == 0x91:
			symbol = true
			n := int(path[1])
			n += n % 2
			if 2+n > len(path) {
				return
			}
			path = path[2+n:]
		default:
			return
		}
	}
	return
}

//nolint:gocyclo // the CIP objects that wrap or change a request
func cipRequest(o *ops, m []byte, depth int) {
	if len(m) < 2 || depth > 3 {
		return
	}
	svc := int(m[0])
	if svc&0x80 != 0 { // a reply
		return
	}
	words := int(m[1])
	if 2+2*words > len(m) {
		return
	}
	path := m[2 : 2+2*words]
	data := m[2+2*words:]
	class, symbol := cipPath(path)
	code := "cip:" + hex(svc)
	switch {
	case class == 0x06:
		if svc == 0x52 && len(data) >= 4 {
			// Unconnected Send: priority, ticks, the embedded request's size, the request.
			size := int(binary.LittleEndian.Uint16(data[2:4]))
			if 4+size <= len(data) {
				cipRequest(o, data[4:4+size], depth+1)
				return
			}
		}
		if x, ok := cipConnMgr[svc]; ok {
			o.add("cm:"+hex(svc), x.name, x.cat, -1)
			return
		}
	case svc == 0x0A && class == 0x02 && len(data) >= 2:
		n := int(binary.LittleEndian.Uint16(data[0:2]))
		if 2+2*n > len(data) {
			return
		}
		for i := 0; i < n; i++ {
			off := int(binary.LittleEndian.Uint16(data[2+2*i:]))
			end := len(data)
			if i+1 < n {
				end = int(binary.LittleEndian.Uint16(data[2+2*(i+1):]))
			}
			if off < end && end <= len(data) {
				cipRequest(o, data[off:end], depth+1)
			}
		}
		return
	case class == 0xA1 && svc != 0x0E && svc != 0x01 && svc != 0x03:
		// The non-volatile storage object: a firmware update.
		o.add("cip:"+hex(svc)+"@0xA1", "Firmware (NV storage) "+hex(svc), CatFirmware, -1)
		return
	case class == 0x01 && svc == 0x05:
		o.add("cip:0x05@identity", "Reset (Identity object)", CatControl, -1)
		return
	}
	if x, ok := cipServices[svc]; ok {
		if (svc == 0x52 || svc == 0x53) && !symbol && class >= 0 {
			o.add(code, "Service "+hex(svc), CatOther, -1)
			return
		}
		o.add(code, x.name, x.cat, -1)
		return
	}
	o.add(code, "Service "+hex(svc), CatOther, -1)
}
