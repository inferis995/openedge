package knx

import (
	"encoding/binary"
	"fmt"
	"net"
)

// KNXnet/IP service types.
const (
	svcConnectRequest         = 0x0205
	svcConnectResponse        = 0x0206
	svcConnectionStateRequest = 0x0207
	svcConnectionStateResp    = 0x0208
	svcDisconnectRequest      = 0x0209
	svcDisconnectResponse     = 0x020A
	svcTunnellingRequest      = 0x0420
	svcTunnellingAck          = 0x0421
	svcRoutingIndication      = 0x0530
	svcRoutingBusy            = 0x0532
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
	apci := t.APCI
	if t.Payload.Small || len(t.Payload.Data) == 0 {
		b = append(b, 0x01, byte(apci>>8)&0x03, byte(apci)|t.Payload.Bits&0x3F)
		return b
	}
	b = append(b, byte(len(t.Payload.Data)+1), byte(apci>>8)&0x03, byte(apci))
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
	switch apci & 0x3C0 {
	case APCIRead, APCIResponse, APCIWrite:
		t.APCI = apci & 0x3C0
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
	if n != len(b) || n < 6 {
		return 0, nil, fmt.Errorf("%w: KNXnet/IP length %d, %d bytes", ErrMalformed, n, len(b))
	}
	return binary.BigEndian.Uint16(b[2:]), b[6:], nil
}

// hpai is a host protocol address (UDP over IPv4); nil addr is 0.0.0.0:0,
// "answer where the request came from" (NAT).
func hpai(addr *net.UDPAddr) []byte {
	b := []byte{0x08, 0x01, 0, 0, 0, 0, 0, 0}
	if addr != nil {
		if ip4 := addr.IP.To4(); ip4 != nil {
			copy(b[2:6], ip4)
		}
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

// connectResponse reads the channel, the status and the tunnel's
// individual address.
func parseConnectResponse(body []byte) (channel, status byte, addr IndividualAddress, err error) {
	if len(body) < 2 {
		return 0, 0, 0, fmt.Errorf("%w: connect response", ErrMalformed)
	}
	channel, status = body[0], body[1]
	if status != 0 {
		return channel, status, 0, nil
	}
	if len(body) < 2+8+4 {
		return 0, 0, 0, fmt.Errorf("%w: connect response", ErrMalformed)
	}
	crd := body[10:]
	return channel, status, IndividualAddress(binary.BigEndian.Uint16(crd[2:])), nil
}

// parseTunnelHeader reads the connection header of a tunnelling request or
// acknowledgement: channel, sequence, status, and what follows.
func parseTunnelHeader(body []byte) (channel, seq, status byte, rest []byte, err error) {
	if len(body) < 4 || body[0] != 0x04 {
		return 0, 0, 0, nil, fmt.Errorf("%w: connection header", ErrMalformed)
	}
	return body[1], body[2], body[3], body[4:], nil
}

// connectStatus names the KNXnet/IP error codes a connection meets.
func connectStatus(s byte) string {
	switch s {
	case 0x21:
		return "the interface does not know the connection (E_CONNECTION_ID)"
	case 0x22:
		return "the interface does not support this connection type (E_CONNECTION_TYPE)"
	case 0x23:
		return "the interface does not support this KNX layer (E_CONNECTION_OPTION)"
	case 0x24:
		return "the interface has no free tunnel (E_NO_MORE_CONNECTIONS)"
	case 0x26:
		return "the interface lost its KNX bus (E_KNX_CONNECTION)"
	case 0x27:
		return "the interface does not support tunnelling (E_TUNNELLING_LAYER)"
	}
	return fmt.Sprintf("status 0x%02x", s)
}
