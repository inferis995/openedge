package s7

import (
	"encoding/binary"
	"testing"
)

// A userdata answer to read-SZL as an S7-1500 sends it: the module
// identification (0x0011) gives the order number and the firmware.
func szlFrame(id uint16, lenThdr int, recs [][]byte) []byte {
	body := make([]byte, 8)
	binary.BigEndian.PutUint16(body[0:], id)
	binary.BigEndian.PutUint16(body[4:], uint16(lenThdr))
	binary.BigEndian.PutUint16(body[6:], uint16(len(recs)))
	for _, r := range recs {
		body = append(body, r...)
	}
	data := append([]byte{0xFF, 0x09, byte(len(body) >> 8), byte(len(body))}, body...)
	params := []byte{0x00, 0x01, 0x12, 0x08, 0x12, 0x84, 0x01, 0x01, 0x00, 0x00, 0x00, 0x00}
	f := make([]byte, 17)
	f[0] = 0x03
	f[7], f[8] = 0x32, 0x07
	binary.BigEndian.PutUint16(f[13:], uint16(len(params)))
	binary.BigEndian.PutUint16(f[15:], uint16(len(data)))
	f = append(append(f, params...), data...)
	binary.BigEndian.PutUint16(f[2:], uint16(len(f)))
	return f
}

func TestSZL(t *testing.T) {
	rec := func(idx uint16, order string, ausbg, ausbe uint16) []byte {
		r := make([]byte, 28)
		binary.BigEndian.PutUint16(r[0:], idx)
		copy(r[2:22], order+"                    ")
		binary.BigEndian.PutUint16(r[24:], ausbg)
		binary.BigEndian.PutUint16(r[26:], ausbe)
		return r
	}
	s, err := ParseSZLResponse(szlFrame(0x0011, 28, [][]byte{rec(1, "6ES7 513-1AL02-0AB0", 0, 0), rec(6, "6ES7 513-1AL02-0AB0", 0, 1),
		rec(7, "", 0x5602, 0x0904)}))
	if err != nil {
		t.Fatal(err)
	}
	var m ModuleIdentity
	m.Identity0011(s)
	if m.OrderNumber != "6ES7 513-1AL02-0AB0" || m.Firmware != "V2.9.4" || m.Hardware != "1" {
		t.Fatalf("0x0011: %+v", m)
	}
	r34 := func(idx uint16, v string) []byte {
		r := make([]byte, 34)
		binary.BigEndian.PutUint16(r[0:], idx)
		copy(r[2:], v)
		return r
	}
	s, err = ParseSZLResponse(szlFrame(0x001C, 34, [][]byte{r34(1, "Station"), r34(2, "PLC_1"), r34(5, "S C-ABC123"), r34(7, "CPU 1513-1 PN")}))
	if err != nil {
		t.Fatal(err)
	}
	m.Identity001C(s)
	if m.StationName != "Station" || m.ModuleName != "PLC_1" || m.Serial != "S C-ABC123" || m.ModuleType != "CPU 1513-1 PN" {
		t.Fatalf("0x001C: %+v", m)
	}
	// Not available: return code 0x0A.
	bad := szlFrame(0x0011, 28, nil)
	bad[len(bad)-12] = 0x0A
	if _, err := ParseSZLResponse(bad[:len(bad)-8]); err == nil {
		t.Error("an unavailable list was read")
	}
	if req := szlRequest(7, 0x0011, 0); len(req) != 33 || req[8] != 0x07 || req[22] != 0x44 || binary.BigEndian.Uint16(req[29:]) != 0x0011 {
		t.Errorf("request % x", req)
	}
}
