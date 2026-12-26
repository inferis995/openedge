package dnp3

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCRCCheckValue(t *testing.T) {
	// The catalog check value of CRC-16/DNP.
	if got := CRC([]byte("123456789")); got != 0xEA82 {
		t.Fatalf("CRC = %04X, want EA82", got)
	}
}

func TestLinkFrames(t *testing.T) {
	// A header-only frame: REQUEST LINK STATUS from master 1 to outstation 10.
	f := &Frame{Ctrl: CtrlDIR | CtrlPRM | LinkRequestLinkStatus, Dest: 10, Src: 1}
	b, err := EncodeFrame(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 10 || !bytes.Equal(b[:8], unhex(t, "056405c90a000100")) {
		t.Fatalf("frame %x", b)
	}
	if binary.LittleEndian.Uint16(b[8:]) != CRC(b[:8]) {
		t.Fatal("header CRC")
	}
	// 40 octets of user data: blocks of 16, 16 and 8, each with its CRC.
	data := make([]byte, 40)
	for i := range data {
		data[i] = byte(i)
	}
	b, _ = EncodeFrame(&Frame{Ctrl: CtrlDIR | CtrlPRM | LinkUnconfirmedData, Dest: 10, Src: 1, UserData: data})
	if len(b) != 10+40+3*2 || b[2] != 45 {
		t.Fatalf("length %d, LEN %d", len(b), b[2])
	}
	back, err := ReadFrame(bytes.NewReader(b))
	if err != nil || !bytes.Equal(back.UserData, data) || back.Dest != 10 || back.Src != 1 || back.Func() != LinkUnconfirmedData {
		t.Fatalf("%+v %v", back, err)
	}
	// One flipped bit in a data block.
	b[20] ^= 0x01
	if _, xerr := ReadFrame(bytes.NewReader(b)); xerr == nil {
		t.Fatal("a corrupted block was accepted")
	}
	// Garbage before the start octets is skipped.
	good, _ := EncodeFrame(f)
	back, err = ReadFrame(bytes.NewReader(append([]byte{0x00, 0x05, 0x99}, good...)))
	if err != nil || back.Func() != LinkRequestLinkStatus {
		t.Fatalf("resync %v", err)
	}
	if _, err := EncodeFrame(&Frame{UserData: make([]byte, 251)}); err == nil {
		t.Fatal("251 octets fit a frame")
	}
}

func TestTransportSegmentsAndReassembly(t *testing.T) {
	frag := make([]byte, 600)
	for i := range frag {
		frag[i] = byte(i * 7)
	}
	segs, next := Segment(frag, 62)
	if len(segs) != 3 || next != 1 {
		t.Fatalf("%d segments, next %d", len(segs), next)
	}
	if segs[0][0] != TransportFIR|62 || segs[1][0] != 63 || segs[2][0] != TransportFIN {
		t.Fatalf("headers %02x %02x %02x", segs[0][0], segs[1][0], segs[2][0])
	}
	var r Reassembler
	var out []byte
	for _, s := range segs {
		got, err := r.Add(s)
		if err != nil {
			t.Fatal(err)
		}
		if got != nil {
			out = got
		}
	}
	if !bytes.Equal(out, frag) {
		t.Fatal("reassembled differently")
	}
	// A missing middle segment drops the fragment.
	r = Reassembler{}
	_, _ = r.Add(segs[0])
	if _, err := r.Add(segs[2]); err == nil {
		t.Fatal("a gap was accepted")
	}
	single, _ := Segment([]byte{1, 2}, 5)
	if len(single) != 1 || single[0][0] != TransportFIR|TransportFIN|5 {
		t.Fatalf("single %x", single[0])
	}
}

func le32(v int32) string {
	return hex.EncodeToString(binary.LittleEndian.AppendUint32(nil, uint32(v)))
}
func lef32(v float32) string {
	return hex.EncodeToString(binary.LittleEndian.AppendUint32(nil, math.Float32bits(v)))
}
func t48(tm time.Time) string { return hex.EncodeToString(putTime48(tm)) }

func typeNamed(t *testing.T, name string) models.DataType {
	t.Helper()
	dt, ok := models.ParseDataType(name)
	if !ok {
		t.Fatalf("no type %s", name)
	}
	return dt
}

func TestParseObjects(t *testing.T) {
	ev := time.Date(2026, 5, 4, 3, 2, 1, 500e6, time.UTC)
	cto := time.Date(2026, 5, 4, 3, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name, objects string
		want          []Measurement
	}{
		{"g1v2, on and off", "010200" + "0001" + "81" + "01", []Measurement{{Type: BinaryInput, Value: 1}, {Type: BinaryInput, Index: 1}}},
		{"g1v1, packed", "010100" + "0a0c" + "05", []Measurement{{Type: BinaryInput, Index: 10, Value: 1}, {Type: BinaryInput, Index: 11}, {Type: BinaryInput, Index: 12, Value: 1}}},
		{"g3v1, packed two by two", "030100" + "0004" + "e401", []Measurement{{Type: DoubleBitInput}, {Type: DoubleBitInput, Index: 1, Value: 1},
			{Type: DoubleBitInput, Index: 2, Value: 2}, {Type: DoubleBitInput, Index: 3, Value: 3}, {Type: DoubleBitInput, Index: 4, Value: 1}}},
		{"g3v2", "030200" + "0000" + "81", []Measurement{{Type: DoubleBitInput, Value: 2}}},
		{"g10v2, two-octet range", "0a0201" + "2c012c01" + "81", []Measurement{{Type: BinaryOutput, Index: 300, Value: 1}}},
		{"g20v1", "140100" + "0000" + "01" + "ffffffff", []Measurement{{Type: Counter, Value: math.MaxUint32}}},
		{"g20v6, without flags", "140600" + "0202" + "ffff", []Measurement{{Type: Counter, Index: 2, Value: 65535}}},
		{"g21v5, frozen at a time", "150500" + "0000" + "01" + le32(7) + t48(ev), []Measurement{{Type: FrozenCounter, Value: 7, Time: ev}}},
		{"g30v5", "1e0500" + "0303" + "01" + lef32(230.5), []Measurement{{Type: AnalogInput, Index: 3, Value: 230.5, short: true}}},
		{"g30v4, without flags", "1e0400" + "0303" + "f6ff", []Measurement{{Type: AnalogInput, Index: 3, Value: -10}}},
		{"g30v1, over range", "1e0100" + "0404" + "21" + le32(-7), []Measurement{{Type: AnalogInput, Index: 4, Value: -7, Flags: 0x21}}},
		{"g30v6", "1e0600" + "0000" + "01" + "000000000000f83f", []Measurement{{Type: AnalogInput, Value: 1.5}}},
		{"g40v3", "280300" + "0101" + "01" + lef32(12.5), []Measurement{{Type: AnalogOutput, Index: 1, Value: 12.5, short: true}}},
		{"g110", "6e0600" + "0101" + "414243440000", []Measurement{{Type: OctetString, Index: 1, Text: "ABCD"}}},
		{"g2v2, an event with its time", "020217" + "01" + "05" + "01" + t48(ev), []Measurement{{Type: BinaryInput, Index: 5, Event: true, Time: ev}}},
		{"g32v7", "200728" + "0100" + "0300" + "01" + lef32(231) + t48(ev), []Measurement{{Type: AnalogInput, Index: 3, Value: 231, Event: true, Time: ev, short: true}}},
		{"g32v7 in the year 10889", "200728" + "0100" + "0300" + "01" + lef32(231) + "ffffffffffff", []Measurement{{Type: AnalogInput, Index: 3, Value: 231, Event: true, short: true}}},
		{"g22v5", "160528" + "0100" + "0000" + "01" + le32(123500) + t48(ev), []Measurement{{Type: Counter, Value: 123500, Event: true, Time: ev}}},
		{"g111", "6f0217" + "01" + "00" + "4f4b", []Measurement{{Type: OctetString, Text: "OK", Event: true}}},
		{"g2v3, relative to the common time", "330107" + "01" + t48(cto) + "020317" + "01" + "06" + "81" + "dc05",
			[]Measurement{{Type: BinaryInput, Index: 6, Value: 1, Event: true, Time: cto.Add(1500 * time.Millisecond)}}},
		{"g2v3 after a common time that is not synchronized", "330207" + "01" + t48(cto) + "020317" + "01" + "06" + "81" + "dc05",
			[]Measurement{{Type: BinaryInput, Index: 6, Value: 1, Event: true}}},
		{"g1v2, off line", "010200" + "0909" + "00", []Measurement{{Type: BinaryInput, Index: 9, Flags: 0}}},
		{"objects that are not read are passed over", "0d0217" + "01" + "00" + "01" + t48(ev) + "210117" + "01" + "00" + "01" + le32(1) + "220100" + "0000" + "0500" + "010200" + "0000" + "81",
			[]Measurement{{Type: BinaryInput, Value: 1}}},
		{"security statistics among the events", "790101" + "00000000" + "01" + "0100" + le32(3) + "7a0128" + "0100" + "0000" + "01" + "0100" + le32(4) + "7a0217" + "01" + "00" + "01" + "0100" + le32(5) + t48(ev) + "010200" + "0000" + "81",
			[]Measurement{{Type: BinaryInput, Value: 1}}},
		{"an object with its size before it", "46055b" + "01" + "0300" + "aabbcc" + "010200" + "0000" + "81", []Measurement{{Type: BinaryInput, Value: 1}}},
	} {
		got, err := ParseObjects(unhex(t, c.objects))
		if err != nil || len(got) != len(c.want) {
			t.Errorf("%s: %+v %v", c.name, got, err)
			continue
		}
		for i, m := range got {
			w := c.want[i]
			if c.name != "g1v2, off line" && w.Flags == 0 {
				w.Flags = FlagOnline
			}
			w.Group, w.Var = m.Group, m.Var
			if m != w {
				t.Errorf("%s: %+v, want %+v", c.name, m, w)
			}
		}
	}
	// What cannot be read says why, and what came before it is not lost.
	for objects, why := range map[string]string{
		"0102": "header of 2 octets", "010200000a": "cut after 0 objects of 11", "1e0500000001": "cut", "630100000000": "not known",
		"0102ff": "qualifier 0xff", "0102000500": "range", "6e00000000": "not known", "01011701058100": "in",
		"010202ffffffff": "cut", "010202ffffffff00000000": "range", "1e0109ffffffff": "cut",
	} {
		got, err := ParseObjects(unhex(t, "010200"+"0000"+"81"+objects))
		if err == nil || !strings.Contains(err.Error(), why) || len(got) != 1 {
			t.Errorf("%s: %+v %v, want %q", objects, got, err, why)
		}
	}
}

func FuzzParseObjects(f *testing.F) {
	f.Add([]byte{1, 2, 0, 0, 1, 0x81, 1})
	f.Add([]byte{70, 5, 0x5b, 1, 3, 0, 1, 2, 3})
	f.Add([]byte{51, 1, 0x48, 1, 0, 0}) // a time without its octets
	f.Fuzz(func(_ *testing.T, b []byte) { _, _ = ParseObjects(b) })
}

func TestJudge(t *testing.T) {
	for _, c := range []struct {
		m       Measurement
		quality int
		reason  string
		flags   string
	}{
		{Measurement{Type: BinaryInput, Flags: 0x01}, models.QualityGood, "", "ONLINE"},
		{Measurement{Type: BinaryInput}, models.QualityBad, models.ReasonDevice, ""},
		{Measurement{Type: AnalogInput, Flags: 0x02}, models.QualityBad, models.ReasonNoData, "RESTART"},
		{Measurement{Type: AnalogInput, Flags: 0x05}, models.QualityBad, models.ReasonComm, "ONLINE,COMM_LOST"},
		{Measurement{Type: AnalogInput, Flags: 0x03}, models.QualityUncertain, models.ReasonStale, "ONLINE,RESTART"},
		{Measurement{Type: Counter, Flags: 0x09}, models.QualityUncertain, models.ReasonManual, "ONLINE,REMOTE_FORCED"},
		{Measurement{Type: BinaryInput, Flags: 0x11}, models.QualityUncertain, models.ReasonManual, "ONLINE,LOCAL_FORCED"},
		{Measurement{Type: BinaryInput, Flags: 0x21}, models.QualityUncertain, models.ReasonDevice, "ONLINE,CHATTER_FILTER"},
		{Measurement{Type: AnalogInput, Flags: 0x21}, models.QualityUncertain, models.ReasonRange, "ONLINE,OVER_RANGE"},
		{Measurement{Type: AnalogOutput, Flags: 0x41}, models.QualityUncertain, models.ReasonSensor, "ONLINE,REFERENCE_ERR"},
		{Measurement{Type: Counter, Flags: 0x21}, models.QualityUncertain, models.ReasonRange, "ONLINE,ROLLOVER"},
		{Measurement{Type: FrozenCounter, Flags: 0x41}, models.QualityUncertain, models.ReasonDevice, "ONLINE,DISCONTINUITY"},
		{Measurement{Type: BinaryOutput, Flags: 0x61}, models.QualityGood, "", "ONLINE"}, // reserved bits
		{Measurement{Type: DoubleBitInput, Flags: 0x01, Value: 1}, models.QualityGood, "", "ONLINE"},
		{Measurement{Type: DoubleBitInput, Flags: 0x01, Value: 0}, models.QualityUncertain, models.ReasonDevice, "ONLINE"},
		{Measurement{Type: DoubleBitInput, Flags: 0x01, Value: 3}, models.QualityUncertain, models.ReasonDevice, "ONLINE"},
	} {
		if q, reason, _ := Judge(&c.m); q != c.quality || reason != c.reason || FlagNames(&c.m) != c.flags {
			t.Errorf("%s with flags %02x: %d %q %q", c.m.Type, c.m.Flags, q, reason, FlagNames(&c.m))
		}
	}
	on := &Measurement{Type: DoubleBitInput, Flags: 1, Value: 2}
	if v, err := TagValue(on, typeNamed(t, "BOOL")); v != true || err != nil {
		t.Errorf("a double-bit input that is on: %v %v", v, err)
	}
	if v, _ := TagValue(on, typeNamed(t, "INT")); v != 2.0 {
		t.Errorf("its code: %v", v)
	}
	if _, err := TagValue(&Measurement{Type: DoubleBitInput, Flags: 1}, typeNamed(t, "BOOL")); err == nil {
		t.Error("a breaker between two positions is off")
	}
}

func TestCommandObjects(t *testing.T) {
	for _, c := range []struct {
		address, dataType string
		value             interface{}
		want              string // the object with its header, or what the error says
	}{
		{"10/4", "BOOL", true, "0c0128" + "0100" + "0400" + "0301" + "00000000" + "00000000" + "00"},
		{"10/4", "BOOL", false, "0c0128" + "0100" + "0400" + "0401" + "00000000" + "00000000" + "00"},
		{"1/0:trip_close>12/2", "BOOL", false, "0c0128" + "0100" + "0200" + "8101" + "f4010000" + "00000000" + "00"},
		{"1/0:trip_close>2", "BOOL", true, "0c0128" + "0100" + "0200" + "4101" + "f4010000" + "00000000" + "00"},
		{"12/258:pulse", "BOOL", true, "0c0128" + "0100" + "0201" + "0101" + "f4010000" + "00000000" + "00"},
		{"12/0:pulse", "INT", 0, "0c0128" + "0100" + "0000" + "0201" + "f4010000" + "00000000" + "00"},
		{"3/1>7", "INT", 2, "0c0128" + "0100" + "0700" + "0301" + "00000000" + "00000000" + "00"}, // the code of on
		{"3/1>7", "INT", 0, "1 (off, trip) or 2 (on, close)"},
		{"10/0", "INT", 2, "0 (off, trip) or 1 (on, close)"},
		{"40/1", "REAL", 1000.0, "290328" + "0100" + "0100" + lef32(1000) + "00"},
		{"40/1", "LREAL", 1000.0, "290428" + "0100" + "0100" + "0000000000408f40" + "00"},
		{"41/1", "INT", -2, "290128" + "0100" + "0100" + le32(-2) + "00"},
		{"30/9:int16>1", "REAL", 1000.0, "290228" + "0100" + "0100" + "e803" + "00"},
		{"40/1:int16", "DINT", 40000, "option int16"},
		{"40/1:int32", "REAL", 1.5, "whole number"},
		{"40/1:float", "LREAL", 1e300, "short float"},
		{"40/1", "ULINT", 5e9, "whole number"},
		{"30/9", "REAL", 1.0, "takes no command"},
	} {
		ref, err := ParsePointRef(c.address)
		if err != nil {
			t.Fatal(err)
		}
		cmd, err := ref.Command(c.value, typeNamed(t, c.dataType), 500)
		if err != nil {
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s = %v: %v, want %q", c.address, c.value, err, c.want)
			}
			continue
		}
		if got := hex.EncodeToString(cmd.header()); got != c.want {
			t.Errorf("%s = %v: %s, want %s", c.address, c.value, got, c.want)
		}
	}
	if got := hex.EncodeToString(headers(append(Integrity[:4:4], One(AnalogInput, 300)))); got != "3c02063c03063c04063c0106"+"1e0001"+"2c012c01" {
		t.Errorf("the objects of a read: %s", got)
	}
	if s := StatusError(7).Error(); !strings.Contains(s, "LOCAL") || !strings.Contains(StatusError(99).Error(), "99") {
		t.Error(s)
	}
}

func TestPointRefs(t *testing.T) {
	for in, want := range map[string]string{"1/0": "1/0", "30/5": "30/5", "10/4": "10/4", "12/7": "12/7", "40/1:float": "40/1:float",
		"41/3:int16": "41/3:int16", "1/0>12/0": "1/0>12/0", "1/0:trip_close>0": "1/0:trip_close>12/0", "30/2>7": "30/2>41/7",
		" 20 / 65535 ": "20/65535", "3/2": "3/2", "21/0": "21/0", "10/4>5": "10/4>12/5", "110/1": "110/1", "40/1 : FLOAT": "40/1:float"} {
		r, err := ParsePointRef(in)
		if err != nil || r.Code() != want {
			t.Errorf("%q: %q %v", in, r.Code(), err)
		}
	}
	for in, want := range map[string]string{"": "group/index", "1": "group/index", "2/0": "the group", "1/65536": "0 to 65535", "50/1": "the group",
		"30/1:pulse": "takes none", "10/1:float": "latch, pulse, trip_close", "41/1:latch": "int32, int16, float, double", "20/0>3": "takes no command",
		"1/0>30/1": "group 12", "x/1": "the group", "12/1>2": "a command already", "1/0>x": "after >", "110/0>1": "takes no command"} {
		if _, err := ParsePointRef(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", in, err, want)
		}
	}
	for in, writable := range map[string]bool{"30/5": false, "1/0": false, "40/1": true, "10/0": true, "12/0": true, "30/5>1": true} {
		if r, _ := ParsePointRef(in); r.Writable() != writable {
			t.Errorf("%s writable: %v", in, r.Writable())
		}
	}
}

func TestCheckAddress(t *testing.T) {
	for _, c := range []struct{ address, dataType, want string }{
		{"1/0", "BOOL", ""}, {"3/0", "INT", ""}, {"20/0", "UDINT", ""}, {"20/0", "REAL", ""}, {"30/0", "INT", ""}, {"30/0", "REAL", ""},
		{"40/0", "LREAL", ""}, {"12/0", "BOOL", ""}, {"41/0", "DINT", ""}, {"110/0", "STRING", ""},
		{"20/0", "DINT", "20/0 is a counter: its tag is UDINT"}, {"30/0", "BOOL", "analog input"}, {"1/0", "STRING", "binary input"},
		{"110/0", "REAL", "STRING"}, {"41/0", "BOOL", "analog output command"}, {"1", "BOOL", "group/index"},
	} {
		err := CheckAddress(c.address, typeNamed(t, c.dataType))
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s as %s: %v, want %q", c.address, c.dataType, err, c.want)
		}
	}
}

func TestGatewayConfig(t *testing.T) {
	c, err := ParseGatewayConfig(map[string]interface{}{"host": "10.0.0.9", "outstation_address": 1024.0, "writes_enabled": true, "event_poll_s": "0"})
	if err != nil || c.Address != "10.0.0.9:20000" || c.OutstationAddress != 1024 || c.MasterAddress != 1 || !c.SBO || !c.Unsolicited || !c.WritesEnabled ||
		c.TimeSync != "lan" || c.EventPoll != 0 || c.IntegrityInterval != time.Hour || c.ResponseTimeout != 5*time.Second || c.PulseMs != 1000 {
		t.Fatalf("%+v %v", c, err)
	}
	for _, c := range []struct {
		key   string
		value interface{}
		want  string
	}{
		{"host", "", "host is missing"}, {"host", "10.0.0.9:20000", "the port goes in port"}, {"master_address", 10.0, "both 10"},
		{"outstation_address", 65520, "65519"}, {"time_sync", "gps", "lan, nonlan or none"}, {"integrity_interval_s", 5.0, "at least 10"},
		{"port", 0.0, "port must be"}, {"unsolicited", false, "no change would ever arrive"}, {"pulse_ms", 0, "pulse_ms"},
		{"writes_enabled", "yes", "true or false"}, {"response_timeout_s", 500, "120"},
	} {
		m := map[string]interface{}{"host": "h", "event_poll_s": 0, c.key: c.value}
		if _, err := ParseGatewayConfig(m); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %v: %v, want %q", c.key, c.value, err, c.want)
		}
	}
}

func TestSpoiltFrames(t *testing.T) {
	good, _ := EncodeFrame(&Frame{Ctrl: LinkUnconfirmedData | CtrlPRM, Dest: 1, Src: 10, UserData: []byte{1, 2, 3}})
	bad := bytes.Clone(good)
	bad[12] ^= 1
	in := bytes.NewReader(append(append(bad, 0x05), good...))
	if _, err := ReadFrame(in); !errors.Is(err, ErrFrame) {
		t.Fatalf("a spoilt frame: %v", err)
	}
	if f, err := ReadFrame(in); err != nil || !bytes.Equal(f.UserData, []byte{1, 2, 3}) {
		t.Fatalf("the frame after it: %+v %v", f, err)
	}
}
