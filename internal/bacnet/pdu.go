package bacnet

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// BVLC functions (Annex J.2).
const (
	bvlcResult                       = 0x00
	bvlcForwardedNPDU                = 0x04
	bvlcRegisterForeignDevice        = 0x05
	bvlcDistributeBroadcast          = 0x09
	bvlcOriginalUnicastNPDU          = 0x0A
	bvlcOriginalBroadcastNPDU        = 0x0B
	bvlcType                         = 0x81
	DefaultPort                      = 47808
	maxNPDU                          = 1497
	globalNetwork             uint16 = 0xFFFF
)

// APDU types (clause 20.1).
const (
	pduConfirmedRequest   = 0
	pduUnconfirmedRequest = 1
	pduSimpleACK          = 2
	pduComplexACK         = 3
	pduSegmentACK         = 4
	pduError              = 5
	pduReject             = 6
	pduAbort              = 7
)

// Services.
const (
	serviceConfirmedCOVNotification = 1
	serviceSubscribeCOV             = 5
	serviceReadProperty             = 12
	serviceReadPropertyMultiple     = 14

	serviceIAm                        = 0
	serviceUnconfirmedCOVNotification = 2
	serviceWhoIs                      = 8
)

// Address is where a device is reached: the BACnet/IP node that carries its
// traffic and, for a device behind a BACnet router (an MS/TP trunk of field
// controllers, for instance), its network number and MAC on that network.
type Address struct {
	IP  *net.UDPAddr
	Net uint16 // 0: on the local network
	MAC []byte
}

// String is "10.0.0.5:47808", or "10.0.0.5:47808@12:0a" for a device on
// network 12 with MAC 0x0a behind the router at 10.0.0.5.
func (a Address) String() string {
	if a.IP == nil {
		return ""
	}
	s := a.IP.String()
	if a.Net != 0 {
		s += fmt.Sprintf("@%d:%s", a.Net, hex.EncodeToString(a.MAC))
	}
	return s
}

// ParseAddress reads an address written by Address.String, or a bare IP
// (port 47808).
func ParseAddress(s string) (Address, error) {
	var a Address
	s = strings.TrimSpace(s)
	malformed := func(why interface{}) (Address, error) {
		return Address{}, fmt.Errorf("the BACnet address %q cannot be used (%v): write it as 10.0.0.5, with :port if it is not %d, and @network:mac for a device behind a router (10.0.0.5@12:0a)", s, why, DefaultPort)
	}
	host, routed, hasRoute := strings.Cut(s, "@")
	if !strings.Contains(host, ":") {
		host += ":" + strconv.Itoa(DefaultPort)
	}
	udp, err := net.ResolveUDPAddr("udp4", host)
	if err != nil {
		return malformed(err)
	}
	if udp.IP == nil || udp.Port == 0 {
		return malformed("no address")
	}
	a.IP = udp
	if hasRoute {
		n, mac, _ := strings.Cut(routed, ":")
		network, err := strconv.ParseUint(n, 10, 16)
		if err != nil || network == 0 || network == uint64(globalNetwork) {
			return malformed("the network is a number from 1 to 65534")
		}
		m, err := hex.DecodeString(mac)
		if err != nil || len(m) == 0 || len(m) > 255 {
			return malformed("the MAC is in hexadecimal, two digits a byte")
		}
		a.Net, a.MAC = uint16(network), m
	}
	return a, nil
}

// bvlc wraps an NPDU in a BVLC header.
func bvlc(function byte, npdu []byte) []byte {
	b := make([]byte, 4, 4+len(npdu))
	b[0], b[1] = bvlcType, function
	binary.BigEndian.PutUint16(b[2:], uint16(4+len(npdu)))
	return append(b, npdu...)
}

// npdu builds a network header for the destination: with DNET/DADR when the
// device is behind a router, or DNET 0xFFFF for a global broadcast.
func npdu(dstNet uint16, dstMAC []byte, expectReply bool, apdu []byte) []byte {
	b := []byte{0x01, 0x00}
	if expectReply {
		b[1] |= 0x04
	}
	if dstNet != 0 {
		b[1] |= 0x20
		b = binary.BigEndian.AppendUint16(b, dstNet)
		b = append(b, byte(len(dstMAC)))
		b = append(b, dstMAC...)
		b = append(b, 0xFF) // hop count
	}
	return append(b, apdu...)
}

// packet is a received BVLL message, decoded down to the APDU.
type packet struct {
	src  Address
	apdu apdu
}

type apdu struct {
	kind              byte
	segmented, more   bool
	segmentedAccepted bool
	maxSegments       byte
	maxAPDU           byte
	invokeID          byte
	seq, window       byte
	service           byte
	data              []byte
	errClass, errCode uint32
	reason            byte
	nak, server       bool
}

// decodePacket decodes a datagram from udp. ok is false for anything that is
// not an APDU for an application (a BVLC result, a network-layer message, a
// frame from another protocol on the port).
func decodePacket(b []byte, udp *net.UDPAddr) (p packet, bvlcResultCode int, ok bool) {
	bvlcResultCode = -1
	if len(b) < 4 || b[0] != bvlcType || int(binary.BigEndian.Uint16(b[2:])) != len(b) {
		return p, bvlcResultCode, false
	}
	src := Address{IP: udp}
	body := b[4:]
	switch b[1] {
	case bvlcOriginalUnicastNPDU, bvlcOriginalBroadcastNPDU, bvlcDistributeBroadcast:
	case bvlcForwardedNPDU:
		if len(body) < 6 {
			return p, bvlcResultCode, false
		}
		src.IP = &net.UDPAddr{IP: net.IPv4(body[0], body[1], body[2], body[3]), Port: int(binary.BigEndian.Uint16(body[4:6]))}
		body = body[6:]
	case bvlcResult:
		if len(body) >= 2 {
			bvlcResultCode = int(binary.BigEndian.Uint16(body))
		}
		return p, bvlcResultCode, false
	default:
		return p, bvlcResultCode, false
	}
	if len(body) < 2 || body[0] != 0x01 {
		return p, bvlcResultCode, false
	}
	ctl := body[1]
	if ctl&0x80 != 0 { // network layer message
		return p, bvlcResultCode, false
	}
	i := 2
	if ctl&0x20 != 0 { // DNET present: skip it
		if len(body) < i+3 {
			return p, bvlcResultCode, false
		}
		i += 3 + int(body[i+2])
	}
	if ctl&0x08 != 0 { // SNET present: where the device really is
		if len(body) < i+3 {
			return p, bvlcResultCode, false
		}
		src.Net = binary.BigEndian.Uint16(body[i:])
		l := int(body[i+2])
		if len(body) < i+3+l {
			return p, bvlcResultCode, false
		}
		src.MAC = append([]byte(nil), body[i+3:i+3+l]...)
		i += 3 + l
	}
	if ctl&0x20 != 0 {
		i++ // hop count
	}
	if i > len(body) {
		return p, bvlcResultCode, false
	}
	a, err := decodeAPDU(body[i:])
	if err != nil {
		return p, bvlcResultCode, false
	}
	return packet{src: src, apdu: a}, bvlcResultCode, true
}

func decodeAPDU(b []byte) (apdu, error) {
	var a apdu
	if len(b) < 2 {
		return a, ErrMalformed
	}
	a.kind = b[0] >> 4
	switch a.kind {
	case pduConfirmedRequest:
		err := decodeConfirmed(&a, b)
		return a, err
	case pduUnconfirmedRequest:
		a.service, a.data = b[1], b[2:]
	case pduSimpleACK:
		if len(b) < 3 {
			return a, ErrMalformed
		}
		a.invokeID, a.service = b[1], b[2]
	case pduComplexACK:
		err := decodeComplexACK(&a, b)
		return a, err
	case pduSegmentACK:
		if len(b) < 4 {
			return a, ErrMalformed
		}
		a.nak, a.server = b[0]&0x02 != 0, b[0]&0x01 != 0
		a.invokeID, a.seq, a.window = b[1], b[2], b[3]
	case pduError:
		if len(b) < 3 {
			return a, ErrMalformed
		}
		a.invokeID, a.service = b[1], b[2]
		a.errClass, a.errCode = decodeErrorClassCode(b[3:])
	case pduReject, pduAbort:
		if len(b) < 3 {
			return a, ErrMalformed
		}
		a.server = b[0]&0x01 != 0
		a.invokeID, a.reason = b[1], b[2]
	default:
		return a, ErrMalformed
	}
	return a, nil
}

func decodeConfirmed(a *apdu, b []byte) error {
	if len(b) < 4 {
		return ErrMalformed
	}
	a.segmented, a.more, a.segmentedAccepted = b[0]&0x08 != 0, b[0]&0x04 != 0, b[0]&0x02 != 0
	a.maxSegments, a.maxAPDU = (b[1]>>4)&0x07, b[1]&0x0F
	a.invokeID = b[2]
	i := 3
	if a.segmented {
		if len(b) < 6 {
			return ErrMalformed
		}
		a.seq, a.window = b[3], b[4]
		i = 5
	}
	a.service, a.data = b[i], b[i+1:]
	return nil
}

func decodeComplexACK(a *apdu, b []byte) error {
	a.segmented, a.more = b[0]&0x08 != 0, b[0]&0x04 != 0
	a.invokeID = b[1]
	i := 2
	if a.segmented {
		if len(b) < 5 {
			return ErrMalformed
		}
		a.seq, a.window = b[2], b[3]
		i = 4
	}
	if len(b) <= i {
		return ErrMalformed
	}
	a.service, a.data = b[i], b[i+1:]
	return nil
}

// decodeErrorClassCode reads an Error PDU's class and code: two application
// enumerations, which a few services wrap in an opening tag 0.
func decodeErrorClassCode(b []byte) (class, code uint32) {
	d := &decoder{b: b}
	if d.isContext(0, true, false) {
		_, _ = d.header()
	}
	cls, err1 := d.appValue()
	cd, err2 := d.appValue()
	if err1 != nil || err2 != nil {
		return 0, 0
	}
	if c, ok := cls.(Enumerated); ok {
		class = uint32(c)
	}
	if c, ok := cd.(Enumerated); ok {
		code = uint32(c)
	}
	return class, code
}

// confirmedHeader is the header of a confirmed request we send: segmented
// responses accepted, up to 64 segments of 1476 bytes.
func confirmedHeader(invokeID, service byte) []byte {
	return []byte{pduConfirmedRequest<<4 | 0x02, 0x65, invokeID, service}
}

func segmentACK(invokeID, seq byte, nak bool) []byte {
	b := byte(pduSegmentACK << 4)
	if nak {
		b |= 0x02
	}
	return []byte{b, invokeID, seq, 1}
}

// errorClass/Code names, for messages.
func errorText(class, code uint32) string {
	c, ok := errorClassNames[class]
	if !ok {
		c = strconv.Itoa(int(class))
	}
	n, ok := errorCodeNames[code]
	if !ok {
		n = strconv.Itoa(int(code))
	}
	return c + "/" + n
}

// Abort and reject reasons (clause 21).
var abortReasons = map[byte]string{
	0: "other", 1: "buffer-overflow", 2: "invalid-apdu-in-this-state",
	3: "preempted-by-higher-priority-task", 4: "segmentation-not-supported",
	5: "security-error", 6: "insufficient-security", 7: "window-size-out-of-range",
	8: "application-exceeded-reply-time", 9: "out-of-resources", 10: "tsm-timeout",
	11: "apdu-too-long",
}

var rejectReasons = map[byte]string{
	0: "other", 1: "buffer-overflow", 2: "inconsistent-parameters",
	3: "invalid-parameter-data-type", 4: "invalid-tag", 5: "missing-required-parameter",
	6: "parameter-out-of-range", 7: "too-many-arguments", 8: "undefined-enumeration",
	9: "unrecognized-service",
}
