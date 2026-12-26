package knx

import (
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
)

// KNXnet/IP service types.
const (
	svcConnectRequest          = 0x0205
	svcConnectResponse         = 0x0206
	svcConnectionStateRequest  = 0x0207
	svcConnectionStateResponse = 0x0208
	svcDisconnectRequest       = 0x0209
	svcDisconnectResponse      = 0x020A
	svcTunnellingRequest       = 0x0420
	svcTunnellingAck           = 0x0421
	svcRoutingIndication       = 0x0530
	svcRoutingBusy             = 0x0532
)

// cEMI message codes.
const (
	cemiLDataReq = 0x11
	cemiLDataInd = 0x29
	cemiLDataCon = 0x2E
)

// Group services (APCI).
const (
	APCIRead     = 0x000
	APCIResponse = 0x040
	APCIWrite    = 0x080
)

// Telegram is a group telegram: a read of an address, or a response or a
// write carrying a value.
type Telegram struct {
	Src     IndividualAddress
	Dst     GroupAddress
	APCI    int
	Payload Payload
}

// ServiceName is "read", "response" or "write".
func (t *Telegram) ServiceName() string {
	switch t.APCI {
	case APCIRead:
		return "read"
	case APCIResponse:
		return "response"
	}
	return "write"
}

// cemiFrame is an L_Data message: the code, the telegram, and (in a
// confirmation) whether the bus took it.
type cemiFrame struct {
	Code     byte
	Telegram Telegram
	Failed   bool // L_Data.con with the error bit: not delivered
}

// encodeCEMI builds an L_Data frame for a group telegram.
func encodeCEMI(code byte, t *Telegram) []byte {
	b := []byte{code, 0x00, 0xBC, 0xE0, byte(t.Src >> 8), byte(t.Src), byte(t.Dst >> 8), byte(t.Dst)}
	b = append(b, byte(len(t.Payload.Data)+1), byte(t.APCI>>8)&0x03, byte(t.APCI)|t.Payload.Bits&0x3F)
	return append(b, t.Payload.Data...)
}

// decodeCEMI reads an L_Data frame. Frames to individual addresses and
// services other than group read, response and write come back with ok
// false.
func decodeCEMI(b []byte) (f cemiFrame, ok bool, err error) {
	if len(b) < 2 {
		return f, false, fmt.Errorf("%w: cEMI too short", ErrMalformed)
	}
	f.Code = b[0]
	if f.Code != cemiLDataInd && f.Code != cemiLDataCon && f.Code != cemiLDataReq {
		return f, false, nil
	}
	p := 2 + int(b[1]) // additional information skipped
	if len(b) < p+9 {
		return f, false, fmt.Errorf("%w: L_Data too short", ErrMalformed)
	}
	ctrl1, ctrl2 := b[p], b[p+1]
	f.Failed = f.Code == cemiLDataCon && ctrl1&0x01 != 0
	if ctrl2&0x80 == 0 {
		return f, false, nil // to an individual address
	}
	t := &f.Telegram
	t.Src = IndividualAddress(binary.BigEndian.Uint16(b[p+2:]))
	t.Dst = GroupAddress(binary.BigEndian.Uint16(b[p+4:]))
	n := int(b[p+6])
	tpdu := b[p+7:]
	if len(tpdu) != n+1 || n < 1 {
		return f, false, fmt.Errorf("%w: L_Data length %d, %d bytes", ErrMalformed, n, len(tpdu))
	}
	if tpdu[0]&0xFC != 0 {
		return f, false, nil // not a T_Data_Group
	}
	apci := int(tpdu[0]&0x03)<<8 | int(tpdu[1])
	switch t.APCI = apci & 0x3C0; t.APCI {
	case APCIRead, APCIResponse, APCIWrite:
	default:
		return f, false, nil
	}
	if n == 1 {
		t.Payload = Payload{Small: true, Bits: byte(apci) & 0x3F}
	} else {
		t.Payload = Payload{Data: append([]byte(nil), tpdu[2:]...)}
	}
	return f, true, nil
}

// knxipFrame is a KNXnet/IP frame: its service and body.
func knxipFrame(service uint16, body []byte) []byte {
	b := []byte{0x06, 0x10, byte(service >> 8), byte(service), 0, 0}
	binary.BigEndian.PutUint16(b[4:], uint16(6+len(body)))
	return append(b, body...)
}

func parseKNXIP(b []byte) (service uint16, body []byte, err error) {
	if len(b) < 6 || b[0] != 0x06 || b[1] != 0x10 {
		return 0, nil, fmt.Errorf("%w: KNXnet/IP header", ErrMalformed)
	}
	n := int(binary.BigEndian.Uint16(b[4:]))
	if n != len(b) {
		return 0, nil, fmt.Errorf("%w: KNXnet/IP length %d, %d bytes", ErrMalformed, n, len(b))
	}
	return binary.BigEndian.Uint16(b[2:]), b[6:], nil
}

// hpai is a host protocol address (UDP over IPv4); nil addr is 0.0.0.0:0,
// "answer where the request came from" (NAT).
func hpai(addr *net.UDPAddr) []byte {
	b := []byte{0x08, 0x01, 0, 0, 0, 0, 0, 0}
	if addr != nil {
		copy(b[2:6], addr.IP.To4())
		binary.BigEndian.PutUint16(b[6:], uint16(addr.Port))
	}
	return b
}

func connectRequest(local *net.UDPAddr) []byte {
	body := append(hpai(local), hpai(local)...)
	body = append(body, 0x04, 0x04, 0x02, 0x00) // tunnel connection, link layer
	return knxipFrame(svcConnectRequest, body)
}

func channelRequest(service uint16, channel byte, local *net.UDPAddr) []byte {
	return knxipFrame(service, append([]byte{channel, 0x00}, hpai(local)...))
}

func tunnellingRequest(channel, seq byte, cemi []byte) []byte {
	return knxipFrame(svcTunnellingRequest, append([]byte{0x04, channel, seq, 0x00}, cemi...))
}

func tunnellingAck(channel, seq, status byte) []byte {
	return knxipFrame(svcTunnellingAck, []byte{0x04, channel, seq, status})
}

func routingIndication(cemi []byte) []byte { return knxipFrame(svcRoutingIndication, cemi) }

// connection is what an interface answers to a connect request: the channel,
// and where the tunnel's telegrams go (not valid: where the request went).
type connection struct {
	channel byte
	data    netip.AddrPort
}

func parseConnectResponse(body []byte) (c connection, err error) {
	if len(body) >= 2 && body[1] != 0 {
		return c, statusError(body[1])
	}
	if len(body) < 2+8+4 {
		return c, fmt.Errorf("%w: connect response", ErrMalformed)
	}
	c.channel = body[0]
	ip, port := netip.AddrFrom4([4]byte(body[4:8])), binary.BigEndian.Uint16(body[8:])
	if !ip.IsUnspecified() && port != 0 {
		c.data = netip.AddrPortFrom(ip, port)
	}
	return c, nil
}

// parseTunnelHeader reads the connection header of a tunnelling request or
// acknowledgement: channel, sequence, status, and what follows.
func parseTunnelHeader(body []byte) (channel, seq, status byte, rest []byte, err error) {
	if len(body) < 4 || body[0] != 0x04 {
		return 0, 0, 0, nil, fmt.Errorf("%w: connection header", ErrMalformed)
	}
	return body[1], body[2], body[3], body[4:], nil
}

// statusError is an error code of KNXnet/IP.
type statusError byte

func (s statusError) Error() string {
	switch s {
	case 0x21:
		return "the interface does not know this tunnel any more (E_CONNECTION_ID)"
	case 0x22, 0x23, 0x29:
		return fmt.Sprintf("the interface does not offer tunnelling as asked (0x%02x): it may be a router (mode routing), or accept only secure tunnels", byte(s))
	case 0x24:
		return "the interface has no free tunnel: other programs hold them all (ETS, a visualization, another gateway); " +
			"close one, or give this gateway an interface of its own (E_NO_MORE_CONNECTIONS)"
	case 0x25:
		return "the interface has no free address on the bus for another tunnel: give its tunnels different addresses in ETS (E_NO_MORE_UNIQUE_CONNECTIONS)"
	case 0x26:
		return "the interface found an error in the tunnel (E_DATA_CONNECTION)"
	case 0x27:
		return "the interface is not connected to the KNX bus (E_KNX_CONNECTION)"
	}
	return fmt.Sprintf("the interface answers with the error 0x%02x", byte(s))
}
