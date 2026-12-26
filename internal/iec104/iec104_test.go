package iec104

import (
	"bytes"
	"encoding/hex"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

func qualityOf(t TypeID, o *InfoObject) int {
	q, _, _ := Judge(t, o)
	return q
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestUFramesAreTheStandardBytes(t *testing.T) {
	for fn, want := range map[byte]string{
		UStartDTAct: "680407000000", UStartDTCon: "68040b000000",
		UStopDTAct: "680413000000", UStopDTCon: "680423000000",
		UTestFRAct: "680443000000", UTestFRCon: "680483000000",
	} {
		if got := hex.EncodeToString(EncodeU(fn)); got != want {
			t.Errorf("%s: %s, want %s", UName(fn), got, want)
		}
		a, _, err := ParseAPDU(unhex(t, want))
		if err != nil || a.Kind != FrameU || a.UFunc != fn {
			t.Errorf("parse %s: %+v %v", want, a, err)
		}
	}
}

func TestIAndSFrameSequenceNumbers(t *testing.T) {
	// N(S) = 5, N(R) = 3: shifted left one bit, LSB 0 for I.
	b, err := EncodeI(5, 3, []byte{0x64, 0x01, 0x06, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x14})
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(b[:6]); got != "680e0a000600" {
		t.Fatalf("I header %s", got)
	}
	a, asdu, err := ParseAPDU(b)
	if err != nil || a.Kind != FrameI || a.SendSeq != 5 || a.RecvSeq != 3 || len(asdu) != 10 {
		t.Fatalf("%+v %d %v", a, len(asdu), err)
	}
	// Wrap-around at 2^15.
	b, _ = EncodeI(32767, 32767, []byte{1, 1, 3, 0, 1, 0, 1, 0, 0, 1})
	a, _, _ = ParseAPDU(b)
	if a.SendSeq != 32767 || a.RecvSeq != 32767 {
		t.Fatalf("wrap %+v", a)
	}
	if seqDiff(2, 32766) != 4 {
		t.Fatalf("seqDiff across the wrap: %d", seqDiff(2, 32766))
	}
	s := EncodeS(12)
	if hex.EncodeToString(s) != "680401001800" {
		t.Fatalf("S %x", s)
	}
	a, _, err = ParseAPDU(s)
	if err != nil || a.Kind != FrameS || a.RecvSeq != 12 {
		t.Fatalf("%+v %v", a, err)
	}
}

func TestMalformedAPDUsAreRefused(t *testing.T) {
	for _, h := range []string{"", "6904070000", "680307000000", "680407000000ff", "6804ff000000", "680401000000aa", "68040a000000"} {
		if _, _, err := ParseAPDU(unhex(t, h)); err == nil {
			t.Errorf("%q parsed", h)
		}
	}
	if _, _, err := ReadAPDU(bytes.NewReader(unhex(t, "6802"))); err == nil {
		t.Error("short length read")
	}
}

func TestCP56Time2a(t *testing.T) {
	// 2026-03-15 14:27:33.456, Sunday (7), UTC.
	tm := time.Date(2026, 3, 15, 14, 27, 33, 456e6, time.UTC)
	b := EncodeCP56(tm, time.UTC)
	// ms 33456 = 0x82B0; minute 27; hour 14; day 15 | (7<<5) = 0xEF; month 3; year 26.
	if got := hex.EncodeToString(b); got != "b0821b0eef031a" {
		t.Fatalf("encoded %s", got)
	}
	back, inv, err := DecodeCP56(b, time.UTC)
	if err != nil || inv || !back.Equal(tm) {
		t.Fatalf("decoded %v %v %v", back, inv, err)
	}
	// The IV bit; a station on local time.
	b[2] |= 0x80
	rome, _ := time.LoadLocation("Europe/Rome")
	back, inv, err = DecodeCP56(b, rome)
	if err != nil || !inv || back.UTC().Hour() != 13 {
		t.Fatalf("local %v %v %v", back.UTC(), inv, err)
	}
	if _, _, err = DecodeCP56(unhex(t, "ffff1b0eef031a"), time.UTC); err == nil {
		t.Fatal("65535 ms accepted")
	}
	if _, _, err = DecodeCP56(b[:5], time.UTC); err == nil {
		t.Fatal("5 bytes accepted")
	}
	if _, _, err = DecodeCP56(unhex(t, "b0821b0e1f021a"), time.UTC); err == nil {
		t.Fatal("31 February accepted")
	}
	// Summer time sets SU on encode.
	summer := EncodeCP56(time.Date(2026, 7, 1, 10, 0, 0, 0, rome), rome)
	if summer[3]&0x80 == 0 || summer[3]&0x1f != 10 {
		t.Fatalf("SU %08b", summer[3])
	}
	// On the last Sunday of October the hour from 2 to 3 comes twice: the
	// summer bit says which it is. A station that never sets it is read too.
	for _, at := range []time.Time{time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC), time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC)} {
		if back, _, err := DecodeCP56(EncodeCP56(at, rome), rome); err != nil || !back.Equal(at) {
			t.Errorf("%s came back as %s (%v)", at, back.UTC(), err)
		}
	}
	summer[3] &^= 0x80
	if back, _, _ := DecodeCP56(summer, rome); back.UTC().Hour() != 8 {
		t.Errorf("10 in summer without the summer bit is %s", back.UTC())
	}
}

func TestDecodeMonitorTypes(t *testing.T) {
	loc := time.UTC
	tag := "b0821b0eef031a"
	cases := []struct {
		name    string
		asdu    string
		typ     TypeID
		ioa     uint32
		value   float64
		quality int
		timed   bool
	}{
		{"M_SP_NA_1 on", "01010300010001000001", MSpNa1, 1, 1, models.QualityGood, false},
		{"M_SP_NA_1 invalid", "0101030001000200008" + "1", MSpNa1, 2, 1, models.QualityBad, false},
		{"M_DP_NA_1 on, not topical", "03011400010003000042", MDpNa1, 3, 2, models.QualityUncertain, false},
		{"M_DP_NA_1 indeterminate", "03011400010004000003", MDpNa1, 4, 3, models.QualityUncertain, false},
		{"M_ST_NA_1 -3, moving", "050103000100050000fd00", MStNa1, 5, -3, models.QualityUncertain, false},
		{"M_BO_NA_1", "07010300010006000078563412" + "00", MBoNa1, 6, 0x12345678, models.QualityGood, false},
		{"M_ME_ND_1", "1501030001000700000040", MMeNd1, 7, 0.5, models.QualityGood, false},
		// 0x4000 = 0.5 normalized
		{"M_ME_NA_1", "0901030001000a0000004000", MMeNa1, 10, 0.5, models.QualityGood, false},
		{"M_ME_NB_1 negative, overflow", "0b01030001000b000018fc01", MMeNb1, 11, -1000, models.QualityUncertain, false},
		// 230.5 as IEEE float: 0x43668000
		{"M_ME_NC_1", "0d01030001000c00000080664300", MMeNc1, 12, 230.5, models.QualityGood, false},
		{"M_IT_NA_1 seq 3", "0f01250001000d00003930000003", MItNa1, 13, 12345, models.QualityGood, false},
		{"M_IT_NA_1 carry", "0f01250001000e00003930000023", MItNa1, 14, 12345, models.QualityUncertain, false},
		{"M_SP_TB_1", "1e0103000100150000" + "01" + tag, MSpTb1, 21, 1, models.QualityGood, true},
		{"M_DP_TB_1", "1f0103000100160000" + "01" + tag, MDpTb1, 22, 1, models.QualityGood, true},
		{"M_ME_TD_1", "220103000100170000" + "0040" + "00" + tag, MMeTd1, 23, 0.5, models.QualityGood, true},
		{"M_ME_TE_1", "230103000100180000" + "6400" + "20" + tag, MMeTe1, 24, 100, models.QualityUncertain, true},
		{"M_ME_TF_1", "240103000100190000" + "00806643" + "00" + tag, MMeTf1, 25, 230.5, models.QualityGood, true},
		{"M_ST_TB_1", "2001030001001b0000" + "3f00" + tag, MStTb1, 27, 63, models.QualityGood, true},
		{"M_BO_TB_1", "2101030001001c0000" + "ffffffff" + "00" + tag, MBoTb1, 28, math.MaxUint32, models.QualityGood, true},
		{"M_IT_TB_1", "2501030001001a0000" + "39300000" + "00" + tag, MItTb1, 26, 12345, models.QualityGood, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, err := DecodeASDU(unhex(t, c.asdu), loc)
			if err != nil {
				t.Fatal(err)
			}
			if a.Type != c.typ || a.CA != 1 || len(a.Objects) != 1 {
				t.Fatalf("%v", a)
			}
			o := a.Objects[0]
			if o.IOA != c.ioa || math.Abs(o.Value-c.value) > 1e-9 {
				t.Fatalf("IOA %d value %v", o.IOA, o.Value)
			}
			if q := qualityOf(a.Type, &o); q != c.quality {
				t.Fatalf("quality %d (%s), want %d", q, Flags(a.Type, &o), c.quality)
			}
			if o.Time.IsZero() == c.timed || o.TimeInvalid {
				t.Fatalf("time %v", o.Time)
			}
			if c.timed && !o.Time.Equal(time.Date(2026, 3, 15, 14, 27, 33, 456e6, time.UTC)) {
				t.Fatalf("time %v", o.Time)
			}
			// What decodes encodes back to the same bytes.
			again, err := EncodeASDU(a, loc)
			if err != nil || hex.EncodeToString(again) != c.asdu {
				t.Fatalf("re-encoded %x %v", again, err)
			}
		})
	}
}

func TestSequenceOfObjects(t *testing.T) {
	// SQ=1, three single points from IOA 100: one address, three SIQs.
	a, err := DecodeASDU(unhex(t, "0183140001006400000100"+"81"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if !a.SQ || a.COT != CotInrogen || len(a.Objects) != 3 {
		t.Fatalf("%v", a)
	}
	for i, want := range []struct {
		ioa uint32
		v   float64
		q   int
	}{{100, 1, models.QualityGood}, {101, 0, models.QualityGood}, {102, 1, models.QualityBad}} {
		o := a.Objects[i]
		if o.IOA != want.ioa || o.Value != want.v || qualityOf(a.Type, &o) != want.q {
			t.Errorf("object %d: %+v", i, o)
		}
	}
	if _, err := DecodeASDU(unhex(t, "018314000100640000010081ff"), time.UTC); err == nil {
		t.Error("a trailing byte was accepted")
	}
	if _, err := DecodeASDU(unhex(t, "7f0103000100010000"), time.UTC); err == nil {
		t.Error("an unknown type was decoded")
	}
}

func TestCommandsEncode(t *testing.T) {
	cases := []struct {
		a    ASDU
		want string
	}{
		// C_IC_NA_1 act, CA 1, IOA 0, QOI 20
		{ASDU{Type: CIcNa1, COT: CotAct, CA: 1, Objects: []InfoObject{{IOA: 0, Quality: QOIStation}}}, "6401060001000000001" + "4"},
		// C_CI_NA_1 general
		{ASDU{Type: CCiNa1, COT: CotAct, CA: 1, Objects: []InfoObject{{Quality: QCCGeneral}}}, "65010600010000000005"},
		// C_SC_NA_1 select ON at 5001
		{ASDU{Type: CScNa1, COT: CotAct, CA: 1, Objects: []InfoObject{{IOA: 5001, Value: 1, Quality: SelectBit}}}, "2d010600010089130081"},
		// C_DC_NA_1 execute ON (2)
		{ASDU{Type: CDcNa1, COT: CotAct, CA: 1, Objects: []InfoObject{{IOA: 5002, Value: 2}}}, "2e01060001008a130002"},
		// C_SE_NB_1 execute 1000
		{ASDU{Type: CSeNb1, COT: CotAct, CA: 1, Objects: []InfoObject{{IOA: 6001, Value: 1000}}}, "310106000100711700e80300"},
		// C_SE_NC_1 select 12.5 = 0x41480000
		{ASDU{Type: CSeNc1, COT: CotAct, CA: 1, Objects: []InfoObject{{IOA: 6002, Value: 12.5, Quality: SelectBit}}}, "320106000100721700000048418" + "0"},
		// C_RC_NA_1 higher, C_BO_NA_1
		{ASDU{Type: CRcNa1, COT: CotAct, CA: 1, Objects: []InfoObject{{IOA: 1, Value: 2, Quality: SelectBit}}}, "2f01060001000100008" + "2"},
		{ASDU{Type: CBoNa1, COT: CotAct, CA: 1, Objects: []InfoObject{{IOA: 1, Value: 0xdeadbeef}}}, "33010600010001000" + "0efbeadde"},
		// C_SE_NA_1 -0.5
		{ASDU{Type: CSeNa1, COT: CotAct, CA: 2, Objects: []InfoObject{{IOA: 7, Value: -0.5}}}, "30010600020007000000c000"},
	}
	for _, c := range cases {
		b, err := EncodeASDU(&c.a, time.UTC)
		if err != nil || hex.EncodeToString(b) != c.want {
			t.Errorf("%s: %x (%v), want %s", c.a.Type, b, err, c.want)
		}
	}
	if _, err := EncodeASDU(&ASDU{Type: CSeNb1, Objects: []InfoObject{{Value: 40000}}}, time.UTC); err == nil {
		t.Error("40000 fit a scaled value")
	}
	if _, err := EncodeASDU(&ASDU{Type: CSeNa1, Objects: []InfoObject{{Value: 1}}}, time.UTC); err == nil {
		t.Error("1.0 fit a normalized value")
	}
	// Negative confirmation, test bit, originator round trip.
	a := ASDU{Type: CScNa1, COT: CotActCon, Negative: true, Test: true, Originator: 7, CA: 3, Objects: []InfoObject{{IOA: 1, Value: 1}}}
	b, _ := EncodeASDU(&a, time.UTC)
	back, err := DecodeASDU(b, time.UTC)
	if err != nil || !back.Negative || !back.Test || back.Originator != 7 || back.COT != CotActCon || back.CA != 3 {
		t.Fatalf("%+v %v", back, err)
	}
}

// What a person reads when an address, or the type of its tag, is wrong.
func TestCheckAddress(t *testing.T) {
	for _, c := range []struct{ address, dataType, want string }{
		{"1/1001", "BOOL", ""}, {" 1 / 1001 :SP ", "BOOL", ""}, {"2/2001:me_nc", "REAL", ""}, {"1/1001:dp>5001", "INT", ""},
		{"65534/16777215:it", "DINT", ""}, {"1/1:it", "ULINT", ""}, {"1/1:bo", "UDINT", ""}, {"1/1:st", "INT", ""}, {"1/1:me_nb", "LREAL", ""},
		{"1/6001:se_nc", "REAL", ""}, {"1/1:rc", "BOOL", ""}, {"1/1>7", "REAL", ""},
		{"1001", "BOOL", "common address/object address, as in 1/1001"}, {"0/1", "BOOL", "from 1 to 65534"}, {"65535/1", "BOOL", "from 1 to 65534"},
		{"1/16777216", "BOOL", "from 0 to 16777215"}, {"1/0x10", "BOOL", "in decimal"}, {"a/b", "BOOL", "common address"},
		{"1/1:xx", "BOOL", `the type "xx" is not one of sp, dp`}, {"1/1:", "BOOL", "is not one of"},
		{"1/1:sc>2", "BOOL", "write 1/2:sc"}, {"1/1:it>2", "DINT", "takes no command"}, {"1/1:st>2", "INT", "takes no command"}, {"1/1>0", "BOOL", "after > goes"},
		{"1/1001", "STRING", "has no text"}, {"1/1:me_nc", "INT", "its tag is REAL or LREAL, not INT"}, {"1/1:me_na", "BOOL", "a normalized value"},
		{"1/1:me_nb", "UINT", "INT, DINT"}, {"1/1:it", "INT", "DINT, UDINT"}, {"1/1:bo", "DINT", "UDINT, LINT"},
	} {
		dt, _ := models.ParseDataType(c.dataType)
		if err := CheckAddress(c.address, dt); (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q as %s: %v; want %q", c.address, c.dataType, err, c.want)
		}
	}
	for _, code := range []string{"1/1001", "1/1001:dp>5001", "2/7:se_nc"} {
		if r, err := ParsePointRef(code); err != nil || r.Code() != code {
			t.Errorf("%s came back as %s (%v)", code, r.Code(), err)
		}
	}
}

// The command an address without a type takes, by the type of its tag.
func TestCommandOfAnAddress(t *testing.T) {
	for _, c := range []struct {
		address, dataType string
		typ               TypeID
		ioa               uint32
	}{
		{"1/1", "BOOL", CScNa1, 1}, {"1/1>5", "REAL", CSeNc1, 5}, {"1/1", "DINT", CSeNb1, 1}, {"1/1", "UINT", 0, 0},
		{"1/1:dp>5", "BOOL", CDcNa1, 5}, {"1/1:rc", "INT", CRcNa1, 1}, {"1/1:it", "DINT", 0, 0},
	} {
		dt, _ := models.ParseDataType(c.dataType)
		r, err := ParsePointRef(c.address)
		if err != nil {
			t.Fatal(err)
		}
		typ, ioa, err := r.Command(dt)
		if typ != c.typ || ioa != c.ioa || (err == nil) != (c.typ != 0) {
			t.Errorf("%s as %s: %s to %d (%v)", c.address, c.dataType, typ, ioa, err)
		}
	}
}

func TestGatewayConfig(t *testing.T) {
	c, err := ParseGatewayConfig(map[string]interface{}{"host": "10.0.0.5", "backup_host": "10.0.1.5", "common_address": 7.0, "port": "2405",
		"time_zone": "Europe/Rome", "writes_enabled": true, "k": 12.0, "w": 8.0, "stale_after_s": 60.0})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.Addresses, " "); got != "10.0.0.5:2405 10.0.1.5:2405" {
		t.Errorf("addresses %s", got)
	}
	if c.CommonAddress != 7 || !c.WritesEnabled || !c.SBO || c.ClockSync || c.Location.String() != "Europe/Rome" || c.GIInterval != 15*time.Minute {
		t.Errorf("%+v", c)
	}
	if c, err := ParseGatewayConfig(map[string]interface{}{"host": "h", "k": 3.0}); err != nil || c.W != 2 {
		t.Errorf("k 3 gives w %d (%v)", c.W, err)
	}
	for _, c := range []struct {
		config map[string]interface{}
		want   string
	}{
		{map[string]interface{}{}, "host is missing"},
		{map[string]interface{}{"host": "10.0.0.5:2404"}, "the port goes in port"},
		{map[string]interface{}{"host": "a b"}, "host"},
		{map[string]interface{}{"host": "h", "port": 70000.0}, "port must be a number from 1 to 65535"},
		{map[string]interface{}{"host": "h", "backup_host": "x:1"}, "backup_port"},
		{map[string]interface{}{"host": "h", "w": 20.0, "k": 12.0}, "w (20) is more than k (12)"},
		{map[string]interface{}{"host": "h", "t1_s": 10.0, "t2_s": 10.0}, "t2_s (10) must be less than t1_s (10)"},
		{map[string]interface{}{"host": "h", "time_zone": "Mars/Base"}, "Europe/Rome"},
		{map[string]interface{}{"host": "h", "gi_interval_s": 5.0}, "at least 10"},
		{map[string]interface{}{"host": "h", "common_address": 0.0}, "common_address"},
		{map[string]interface{}{"host": "h", "writes_enabled": "maybe"}, "writes_enabled must be true or false"},
	} {
		if _, err := ParseGatewayConfig(c.config); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v; want %q", c.config, err, c.want)
		}
	}
}
