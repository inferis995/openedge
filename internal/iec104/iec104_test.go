package iec104

import (
	"bytes"
	"context"
	"encoding/hex"
	"math"
	"net"
	"sync"
	"testing"
	"time"
)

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
	// Summer time sets SU on encode.
	summer := EncodeCP56(time.Date(2026, 7, 1, 10, 0, 0, 0, rome), rome)
	if summer[3]&0x80 == 0 || summer[3]&0x1f != 10 {
		t.Fatalf("SU %08b", summer[3])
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
		{"M_SP_NA_1 on", "01010300010001000001", MSpNa1, 1, 1, QualityGood, false},
		{"M_SP_NA_1 invalid", "0101030001000200008" + "1", MSpNa1, 2, 1, QualityBad, false},
		{"M_DP_NA_1 on, not topical", "03011400010003000042", MDpNa1, 3, 2, QualityUncertain, false},
		{"M_DP_NA_1 indeterminate", "03011400010004000003", MDpNa1, 4, 3, QualityBad, false},
		// 0x4000 = 0.5 normalized
		{"M_ME_NA_1", "0901030001000a0000004000", MMeNa1, 10, 0.5, QualityGood, false},
		{"M_ME_NB_1 negative, overflow", "0b01030001000b000018fc01", MMeNb1, 11, -1000, QualityUncertain, false},
		// 230.5 as IEEE float: 0x43668000
		{"M_ME_NC_1", "0d01030001000c00000080664300", MMeNc1, 12, 230.5, QualityGood, false},
		{"M_IT_NA_1 seq 3", "0f01250001000d00003930000003", MItNa1, 13, 12345, QualityGood, false},
		{"M_IT_NA_1 carry", "0f01250001000e00003930000023", MItNa1, 14, 12345, QualityUncertain, false},
		{"M_SP_TB_1", "1e0103000100150000" + "01" + tag, MSpTb1, 21, 1, QualityGood, true},
		{"M_DP_TB_1", "1f0103000100160000" + "01" + tag, MDpTb1, 22, 1, QualityGood, true},
		{"M_ME_TD_1", "220103000100170000" + "0040" + "00" + tag, MMeTd1, 23, 0.5, QualityGood, true},
		{"M_ME_TE_1", "230103000100180000" + "6400" + "20" + tag, MMeTe1, 24, 100, QualityUncertain, true},
		{"M_ME_TF_1", "240103000100190000" + "00806643" + "00" + tag, MMeTf1, 25, 230.5, QualityGood, true},
		{"M_IT_TB_1", "2501030001001a0000" + "39300000" + "00" + tag, MItTb1, 26, 12345, QualityGood, true},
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
			if q := QualityOf(a.Type, &o); q != c.quality {
				t.Fatalf("quality %d (%s), want %d", q, QualityFlags(a.Type, &o), c.quality)
			}
			if o.HasTime() != c.timed {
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
	}{{100, 1, QualityGood}, {101, 0, QualityGood}, {102, 1, QualityBad}} {
		o := a.Objects[i]
		if o.IOA != want.ioa || o.Value != want.v || QualityOf(a.Type, &o) != want.q {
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

func TestPointRefs(t *testing.T) {
	good := [][2]string{
		{"1/1001", "1/1001"}, {" 1 / 1001 :SP ", "1/1001:sp"}, {"2/2001:me_nc", "2/2001:me_nc"},
		{"1/1001:dp>5001", "1/1001:dp>5001"}, {"1/6001:se_nc", "1/6001:se_nc"}, {"65534/16777215:it", "65534/16777215:it"},
	}
	for _, g := range good {
		in, want := g[0], g[1]
		r, err := ParsePointRef(in)
		if err != nil || r.Code() != want {
			t.Errorf("%q: %q %v", in, r.Code(), err)
		}
	}
	for _, bad := range []string{"", "1001", "0/1", "65535/1", "1/16777216", "1/1:xx", "1/1:sc>2", "1/1:it>2", "1/1>0", "a/b"} {
		if _, err := ParsePointRef(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	r, _ := ParsePointRef("1/1001:dp>5001")
	if typ, ioa, err := r.CommandType("BOOL"); err != nil || typ != CDcNa1 || ioa != 5001 {
		t.Errorf("dp command %v %d %v", typ, ioa, err)
	}
	r, _ = ParsePointRef("1/7")
	for dt, want := range map[string]TypeID{"BOOL": CScNa1, "REAL": CSeNc1, "INT": CSeNb1} {
		if typ, ioa, err := r.CommandType(dt); err != nil || typ != want || ioa != 7 {
			t.Errorf("%s: %v %v", dt, typ, err)
		}
	}
	if _, _, err := r.CommandType("STRING"); err == nil {
		t.Error("a STRING tag took a command")
	}
	r, _ = ParsePointRef("1/7:it")
	if _, _, err := r.CommandType("DINT"); err == nil {
		t.Error("an integrated total took a command")
	}
	if !r.Accepts(MItTb1) || r.Accepts(MSpNa1) {
		t.Error("it accepts")
	}
	r, _ = ParsePointRef("1/7")
	if !r.Accepts(MMeTf1) || r.Accepts(CScNa1) {
		t.Error("untyped accepts")
	}
}

func TestCommandValues(t *testing.T) {
	ok := []struct {
		t    TypeID
		in   interface{}
		want float64
	}{{CScNa1, true, 1}, {CScNa1, 0.0, 0}, {CDcNa1, true, 2}, {CDcNa1, false, 1}, {CDcNa1, 2.0, 2}, {CDcNa1, 1.0, 1},
		{CSeNb1, 1000.0, 1000}, {CSeNc1, "12.5", 12.5}, {CSeNa1, -0.25, -0.25}}
	for _, c := range ok {
		if v, err := CommandValue(c.t, c.in); err != nil || v != c.want {
			t.Errorf("%s %v: %v %v", c.t, c.in, v, err)
		}
	}
	for _, c := range []struct {
		t  TypeID
		in interface{}
	}{{CScNa1, 2.0}, {CDcNa1, 3.0}, {CSeNb1, 1.5}, {CSeNb1, 70000.0}, {CSeNa1, 1.0}, {CSeNc1, "x"}, {MSpNa1, 1.0}} {
		if _, err := CommandValue(c.t, c.in); err == nil {
			t.Errorf("%s %v accepted", c.t, c.in)
		}
	}
}

func TestGatewayConfig(t *testing.T) {
	c, err := ParseGatewayConfig(map[string]interface{}{"host": "10.0.0.5", "backup_host": "10.0.1.5", "common_address": 7.0,
		"time_zone": "Europe/Rome", "writes_enabled": true, "k": 12.0, "w": 8.0})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Addresses(); len(got) != 2 || got[0] != "10.0.0.5:2404" || got[1] != "10.0.1.5:2404" {
		t.Fatalf("addresses %v", got)
	}
	if c.CommonAddress != 7 || !c.WritesEnabled || !c.SBO || c.Location.String() != "Europe/Rome" {
		t.Fatalf("%+v", c)
	}
	for _, bad := range []map[string]interface{}{
		{}, {"host": "a b"}, {"host": "h", "port": 70000.0}, {"host": "h", "w": 20.0, "k": 12.0},
		{"host": "h", "t1_s": 10.0, "t2_s": 10.0}, {"host": "h", "time_zone": "Mars/Base"},
		{"host": "h", "gi_interval_s": 5.0}, {"host": "h", "common_address": 0.0},
	} {
		if _, err := ParseGatewayConfig(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

// ---------------------------------------------------------------------------
// The client against a scripted controlled station
// ---------------------------------------------------------------------------

type fakeStation struct {
	t        *testing.T
	ln       net.Listener
	mu       sync.Mutex
	commands []ASDU
	refuse   bool // negative confirmation of selects
	noAck    bool // never acknowledge I-frames (t1)
	conns    int
}

func newFakeStation(t *testing.T) *fakeStation {
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeStation{t: t, ln: ln}
	go f.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return f
}

func (f *fakeStation) serve() {
	for {
		c, err := f.ln.Accept()
		if err != nil {
			return
		}
		f.mu.Lock()
		f.conns++
		f.mu.Unlock()
		go f.session(c)
	}
}

func (f *fakeStation) session(c net.Conn) {
	defer func() { _ = c.Close() }()
	var vs, vr uint16
	send := func(a *ASDU) {
		b, _ := EncodeASDU(a, time.UTC)
		fr, _ := EncodeI(vs, vr, b)
		vs++
		_, _ = c.Write(fr)
	}
	for {
		apci, body, err := ReadAPDU(c)
		if err != nil {
			return
		}
		switch apci.Kind {
		case FrameU:
			switch apci.UFunc {
			case UStartDTAct:
				_, _ = c.Write(EncodeU(UStartDTCon))
			case UTestFRAct:
				_, _ = c.Write(EncodeU(UTestFRCon))
			}
			continue
		case FrameS:
			continue
		}
		vr++
		if f.noAck {
			continue
		}
		_, _ = c.Write(EncodeS(vr))
		a, err := DecodeASDU(body, time.UTC)
		if err != nil {
			f.t.Errorf("station: %v", err)
			return
		}
		f.mu.Lock()
		f.commands = append(f.commands, *a)
		refuse := f.refuse
		f.mu.Unlock()
		con := *a
		con.COT = CotActCon
		switch a.Type {
		case CIcNa1:
			send(&con)
			send(&ASDU{Type: MSpNa1, COT: CotInrogen, CA: 1, Objects: []InfoObject{{IOA: 1001, Value: 1}}})
			send(&ASDU{Type: MMeNc1, COT: CotInrogen, CA: 1, Objects: []InfoObject{{IOA: 2001, Value: 230.5}}})
			term := *a
			term.COT = CotActTerm
			send(&term)
			// and a spontaneous event with its time
			send(&ASDU{Type: MSpTb1, COT: CotSpont, CA: 1, Objects: []InfoObject{{IOA: 1001, Value: 0,
				Time: time.Date(2026, 1, 2, 3, 4, 5, 6e6, time.UTC)}}})
		case CScNa1, CDcNa1, CSeNc1:
			if refuse && a.Objects[0].Quality&SelectBit != 0 {
				con.Negative = true
				send(&con)
				continue
			}
			send(&con)
			if a.Objects[0].Quality&SelectBit == 0 {
				term := *a
				term.COT = CotActTerm
				send(&term)
			}
		case CCsNa1, CCiNa1:
			send(&con)
			term := *a
			term.COT = CotActTerm
			send(&term)
		}
	}
}

func testConfig(addr string) GatewayConfig {
	host, port, _ := net.SplitHostPort(addr)
	c, _ := ParseGatewayConfig(map[string]interface{}{"host": host, "port": port, "t1_s": 2.0, "t2_s": 1.0, "t3_s": 1.0,
		"command_timeout_s": 2.0})
	return c
}

//nolint:gocyclo // one scenario against a scripted station, step by step
func TestClientInterrogatesCommandsAndKeepsSourceTime(t *testing.T) {
	st := newFakeStation(t)
	cfg := testConfig(st.ln.Addr().String())
	c := NewClient(&cfg)
	var mu sync.Mutex
	var got []Update
	c.OnUpdate = func(u *Update) {
		mu.Lock()
		got = append(got, *u)
		mu.Unlock()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	select {
	case <-c.GIRequested():
	case <-time.After(3 * time.Second):
		t.Fatal("no session")
	}
	if err := c.Interrogate(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	if len(got) != 3 || got[0].COT != CotInrogen || got[1].Object.Value != 230.5 {
		t.Fatalf("updates %+v", got)
	}
	ev := got[2]
	mu.Unlock()
	if ev.COT != CotSpont || !ev.Object.Time.Equal(time.Date(2026, 1, 2, 3, 4, 5, 6e6, time.UTC)) {
		t.Fatalf("event %+v", ev)
	}
	res, err := c.Command(ctx, CScNa1, 1, 5001, 1, true)
	if err != nil || !res.Selected || !res.Confirmed || !res.Terminated {
		t.Fatalf("SBO %+v %v", res, err)
	}
	st.mu.Lock()
	n := len(st.commands)
	sel, exe := st.commands[n-2], st.commands[n-1]
	st.mu.Unlock()
	if sel.Objects[0].Quality&SelectBit == 0 || exe.Objects[0].Quality&SelectBit != 0 || exe.Objects[0].IOA != 5001 {
		t.Fatalf("select %+v execute %+v", sel, exe)
	}
	if _, xerr := c.Command(ctx, CSeNc1, 1, 6001, 12.5, false); xerr != nil {
		t.Fatalf("direct set point: %v", xerr)
	}
	st.mu.Lock()
	st.refuse = true
	st.mu.Unlock()
	res, err = c.Command(ctx, CDcNa1, 1, 5002, 2, true)
	if err == nil || res.Selected {
		t.Fatalf("a refused select went on: %+v", res)
	}
	st.mu.Lock()
	last := st.commands[len(st.commands)-1]
	st.mu.Unlock()
	if last.Objects[0].Quality&SelectBit == 0 {
		t.Fatal("an execute followed a refused select")
	}
	if err := c.ClockSync(ctx, time.Now()); err != nil {
		t.Fatalf("clock sync: %v", err)
	}
	if err := c.CounterInterrogate(ctx); err != nil {
		t.Fatalf("CI: %v", err)
	}
}

func TestClientFailsOverToTheBackupAddress(t *testing.T) {
	st := newFakeStation(t)
	// The primary refuses connections: a closed port.
	var dlc net.ListenConfig
	dead, _ := dlc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	deadAddr := dead.Addr().String()
	_ = dead.Close()
	h1, p1, _ := net.SplitHostPort(deadAddr)
	h2, p2, _ := net.SplitHostPort(st.ln.Addr().String())
	cfg, err := ParseGatewayConfig(map[string]interface{}{"host": h1, "port": p1, "backup_host": h2, "backup_port": p2, "t0_s": 1.0})
	if err != nil {
		t.Fatal(err)
	}
	c := NewClient(&cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	for i := 0; i < 50; i++ {
		if up, addr := c.Connected(); up {
			if addr != st.ln.Addr().String() {
				t.Fatalf("connected to %s", addr)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("never reached the backup address")
}

func TestT1ClosesAnUnacknowledgedSession(t *testing.T) {
	st := newFakeStation(t)
	st.noAck = true
	cfg := testConfig(st.ln.Addr().String())
	cfg.T1, cfg.T2 = 500*time.Millisecond, 200*time.Millisecond
	c := NewClient(&cfg)
	lost := make(chan error, 1)
	c.OnState = func(up bool, _ string, err error) {
		if !up {
			select {
			case lost <- err:
			default:
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	<-c.GIRequested()
	go func() { _ = c.Interrogate(ctx) }()
	select {
	case err := <-lost:
		if err == nil {
			t.Fatal("no reason")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("t1 did not close the session")
	}
}
