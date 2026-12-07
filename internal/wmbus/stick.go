package wmbus

import "fmt"

// A receiver stick turns the radio's telegrams into bytes on a serial
// line, each in its own framing. A Stick knows one: the requests that set
// it up and how to find the telegrams in what it sends.
type Stick interface {
	// Setup is what to send when the port opens: the radio mode.
	Setup(mode string) ([][]byte, error)
	// Decode finds the telegrams in buf, the bytes read so far; it says how
	// many bytes it used (the rest waits for more).
	Decode(buf []byte) (frames []Frame, consumed int)
}

// Frame is a telegram as received: the link layer from the L-field on,
// without the CRCs (the stick checked and removed them), with the signal
// when the stick reports it.
type Frame struct {
	Data []byte
	RSSI *int // dBm
}

var sticks = map[string]func() Stick{
	"im871a": func() Stick { return &IM871A{} },
}

// NewStick makes the stick of a gateway's setting.
func NewStick(name string) (Stick, error) {
	f, ok := sticks[name]
	if !ok {
		return nil, fmt.Errorf("wmbus: no stick %q", name)
	}
	return f(), nil
}

// IM871A is IMST's WM-Bus HCI (iM871A, iM170A, iU891A in wM-Bus mode):
//
//	A5 | ctrl<<4|endpoint | msg id | length | payload | [time 4] [RSSI 1] [CRC 2]
//
// A telegram is RADIOLINK (endpoint 2) WMBUSMSG_IND (0x03); its payload is
// the link layer from the C-field on (the L-field is not repeated), CRCs
// removed. The control nibble says what follows the payload: 0x2 a time
// stamp, 0x4 the RSSI, 0x8 a CRC.
type IM871A struct{}

// HCI endpoints and messages.
const (
	hciSOF            = 0xA5
	epDevMgmt         = 0x01
	epRadioLink       = 0x02
	epHWTest          = 0x03
	msgSetConfigReq   = 0x03
	msgWMBusMsgInd    = 0x03
	im871aMaxPayload  = 255
	im871aRSSIPresent = 0x4
)

// im871aModes are the radio modes of DEVMGMT_MSG_SET_CONFIG_REQ: S1 0,
// T1 3, C1 (frame format B, what C1 meters send) 7.
var im871aModes = map[string]byte{"S1": 0x00, "T1": 0x03, "C1": 0x07}

// Setup asks the stick, without saving it, for the radio mode and the RSSI
// after each telegram: DEVMGMT SET_CONFIG with the radio mode (IIF1 0x02)
// and the RSSI and time stamp switches (IIF2 0x30: RSSI on, time off).
func (IM871A) Setup(mode string) ([][]byte, error) {
	m, ok := im871aModes[mode]
	if !ok {
		return nil, fmt.Errorf("wmbus: the iM871A has no mode %q (S1, T1, C1)", mode)
	}
	return [][]byte{{hciSOF, epDevMgmt, msgSetConfigReq, 6, 0x00, 0x02, m, 0x30, 0x01, 0x00}}, nil
}

// Decode reads HCI messages; the telegrams among them are returned.
func (IM871A) Decode(buf []byte) ([]Frame, int) {
	var out []Frame
	p := 0
	for {
		for p < len(buf) && buf[p] != hciSOF {
			p++ // noise, or the middle of a message the port opened in
		}
		if len(buf)-p < 4 {
			return out, p
		}
		ctrl, ep, msg, n := buf[p+1]>>4, buf[p+1]&0x0F, buf[p+2], int(buf[p+3])
		if ctrl&0x1 != 0 || (ep != epDevMgmt && ep != epRadioLink && ep != epHWTest) {
			p++ // not a start of message after all
			continue
		}
		size := 4 + n
		if ctrl&0x2 != 0 {
			size += 4
		}
		if ctrl&0x4 != 0 {
			size++
		}
		if ctrl&0x8 != 0 {
			size += 2
		}
		if len(buf)-p < size {
			return out, p
		}
		if ep == epRadioLink && msg == msgWMBusMsgInd && n > 0 {
			f := Frame{Data: append([]byte{byte(n)}, buf[p+4:p+4+n]...)}
			if ctrl&im871aRSSIPresent != 0 {
				i := p + 4 + n
				if ctrl&0x2 != 0 {
					i += 4
				}
				dbm := im871aDBm(buf[i])
				f.RSSI = &dbm
			}
			out = append(out, f)
		}
		p += size
	}
}

// im871aDBm converts the stick's RSSI byte: 45 is -100 dBm, 205 is -20,
// linearly between (the curve of IMST's documentation).
func im871aDBm(v byte) int {
	return -100 + int(float64(int(v)-45)*80.0/160.0)
}

// EncodeIM871A wraps a payload as the stick sends it (tests and the
// simulator's reference): a WMBUSMSG_IND with the RSSI byte.
func EncodeIM871A(linkWithoutL []byte, rssi byte) []byte {
	b := []byte{hciSOF, im871aRSSIPresent<<4 | epRadioLink, msgWMBusMsgInd, byte(len(linkWithoutL))}
	b = append(b, linkWithoutL...)
	return append(b, rssi)
}
