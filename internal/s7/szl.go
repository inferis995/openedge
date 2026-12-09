package s7

import (
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

// System status lists (SZL): the read-only way an S7 CPU says what it is.
// 0x0011 is the module identification (order number, hardware and firmware
// versions), 0x001C the component identification (station and module
// names, serial number, plant designation). They are what the identify
// step of the OT asset inventory reads (docs/modules/OT_ASSETS.md); nothing in the
// CPU changes.

// SZL is a list as read: its records, each LenThdr bytes long.
type SZL struct {
	ID      uint16
	Index   uint16
	LenThdr int
	Records [][]byte
}

// ModuleIdentity is what SZL 0x0011 and 0x001C say of a CPU.
type ModuleIdentity struct {
	OrderNumber string
	Hardware    string
	Firmware    string
	ModuleName  string
	StationName string
	ModuleType  string
	Serial      string
	Plant       string
	Location    string
	Copyright   string
}

// ReadSZL reads one system status list (a single data unit: the lists the
// identity needs fit in one).
func (c *Client) ReadSZL(id, index uint16) (*SZL, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.connected {
		return nil, fmt.Errorf("not connected to PLC")
	}
	_ = c.conn.SetDeadline(time.Now().Add(c.config.Timeout))
	defer func() { _ = c.conn.SetDeadline(time.Time{}) }()
	c.sequenceNum++
	req := szlRequest(c.sequenceNum, id, index)
	if _, err := c.conn.Write(req); err != nil {
		c.handleConnectionError(err)
		return nil, err
	}
	resp, err := c.readTPKTFrame()
	if err != nil {
		c.handleConnectionError(err)
		return nil, err
	}
	return ParseSZLResponse(resp)
}

func szlRequest(seq, id, index uint16) []byte {
	r := make([]byte, 33)
	r[0], r[1] = tpktVersion, tpktReserved
	binary.BigEndian.PutUint16(r[2:], 33)
	r[4], r[5], r[6] = 0x02, cotpDataTransfer, 0x80
	r[7], r[8] = 0x32, s7PDUUserData
	binary.BigEndian.PutUint16(r[11:], seq)
	binary.BigEndian.PutUint16(r[13:], 8) // parameters
	binary.BigEndian.PutUint16(r[15:], 8) // data
	// Parameters: head 00 01 12, length 4, method request (0x11), type
	// request + function group 4 (CPU functions), subfunction 1 (read SZL),
	// sequence 0.
	copy(r[17:], []byte{0x00, 0x01, 0x12, 0x04, 0x11, 0x44, 0x01, 0x00})
	// Data: return code FF, transport octet string (09), length 4, SZL id, index.
	copy(r[25:], []byte{0xFF, 0x09, 0x00, 0x04})
	binary.BigEndian.PutUint16(r[29:], id)
	binary.BigEndian.PutUint16(r[31:], index)
	return r
}

// ParseSZLResponse reads a userdata answer to a read-SZL request.
func ParseSZLResponse(f []byte) (*SZL, error) {
	if len(f) < 17 || f[7] != 0x32 || f[8] != s7PDUUserData {
		return nil, fmt.Errorf("%w: not a userdata answer", errProtocol)
	}
	pl := int(binary.BigEndian.Uint16(f[13:]))
	dl := int(binary.BigEndian.Uint16(f[15:]))
	p := 17
	if p+pl+dl > len(f) || pl < 12 {
		return nil, fmt.Errorf("%w: SZL answer cut short", errProtocol)
	}
	if code := binary.BigEndian.Uint16(f[p+10:]); code != 0 {
		return nil, fmt.Errorf("SZL not available (error 0x%04X)", code)
	}
	d := f[p+pl : p+pl+dl]
	if len(d) < 4 || d[0] != 0xFF {
		code := byte(0)
		if len(d) > 0 {
			code = d[0]
		}
		return nil, fmt.Errorf("SZL not available (return code 0x%02X)", code)
	}
	n := int(binary.BigEndian.Uint16(d[2:]))
	d = d[4:]
	if n > len(d) {
		n = len(d)
	}
	d = d[:n]
	if len(d) < 8 {
		return nil, fmt.Errorf("%w: SZL header cut short", errProtocol)
	}
	s := &SZL{ID: binary.BigEndian.Uint16(d[0:]), Index: binary.BigEndian.Uint16(d[2:]), LenThdr: int(binary.BigEndian.Uint16(d[4:]))}
	count := int(binary.BigEndian.Uint16(d[6:]))
	d = d[8:]
	for i := 0; i < count && s.LenThdr > 0 && len(d) >= s.LenThdr; i++ {
		s.Records = append(s.Records, d[:s.LenThdr])
		d = d[s.LenThdr:]
	}
	return s, nil
}

func szlText(b []byte) string {
	return strings.TrimSpace(strings.Trim(string(b), "\x00 "))
}

// Identity0011 reads the module identification: index 1 the module (its
// order number), 6 the basic hardware (version in Ausbg/Ausbe), 7 the basic
// firmware (V x.y.z in the last three bytes).
func (m *ModuleIdentity) Identity0011(s *SZL) {
	for _, r := range s.Records {
		if len(r) < 28 {
			continue
		}
		idx := binary.BigEndian.Uint16(r[0:])
		order := szlText(r[2:22])
		switch idx {
		case 0x0001:
			if order != "" {
				m.OrderNumber = order
			}
		case 0x0006:
			if m.OrderNumber == "" && order != "" {
				m.OrderNumber = order
			}
			m.Hardware = fmt.Sprintf("%d", binary.BigEndian.Uint16(r[26:]))
		case 0x0007:
			m.Firmware = fmt.Sprintf("V%d.%d.%d", r[25], r[26], r[27])
		}
	}
}

// Identity001C reads the component identification: 1 the station's name,
// 2 the module's, 3 the plant designation, 4 the copyright, 5 the serial
// number, 7 the module type, 0x0B the location.
func (m *ModuleIdentity) Identity001C(s *SZL) {
	for _, r := range s.Records {
		if len(r) < 4 {
			continue
		}
		idx := binary.BigEndian.Uint16(r[0:])
		end := len(r)
		if end > 34 {
			end = 34
		}
		v := szlText(r[2:end])
		switch idx {
		case 0x0001:
			m.StationName = v
		case 0x0002:
			m.ModuleName = v
		case 0x0003:
			m.Plant = v
		case 0x0004:
			m.Copyright = v
		case 0x0005:
			m.Serial = v
		case 0x0007:
			m.ModuleType = v
		case 0x000B:
			m.Location = v
		}
	}
}

// Identify reads SZL 0x0011 and 0x001C. The second one is missing on some
// older CPUs: what the first one gave stands.
func (c *Client) Identify() (*ModuleIdentity, error) {
	m := &ModuleIdentity{}
	s, err := c.ReadSZL(0x0011, 0x0000)
	if err != nil {
		return nil, err
	}
	m.Identity0011(s)
	if s2, err2 := c.ReadSZL(0x001C, 0x0000); err2 == nil {
		m.Identity001C(s2)
	}
	return m, nil
}
