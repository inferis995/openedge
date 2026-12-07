package dnp3

import (
	"bytes"
	"context"
	"encoding/binary"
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
	back, err := DecodeFrame(b)
	if err != nil || !bytes.Equal(back.UserData, data) || back.Dest != 10 || back.Src != 1 || back.Func() != LinkUnconfirmedData {
		t.Fatalf("%+v %v", back, err)
	}
	// One flipped bit in a data block.
	b[20] ^= 0x01
	if _, xerr := DecodeFrame(b); xerr == nil {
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

func TestParseObjects(t *testing.T) {
	ev := time.Date(2026, 5, 4, 3, 2, 1, 500e6, time.UTC)
	cto := time.Date(2026, 5, 4, 3, 0, 0, 0, time.UTC)
	objs := "" +
		// g1v2, range 0-1: online+state, online off
		"010200" + "0001" + "81" + "01" +
		// g1v1 packed, range 10-12: 1,0,1
		"010100" + "0a0c" + "05" +
		// g3v2 range 0-0: online, state on (10b)
		"030200" + "0000" + "81" +
		// g20v1 range 0-0: online, 123456
		"140100" + "0000" + "01" + le32(123456) +
		// g30v5 range 3-3: online, 230.5
		"1e0500" + "0303" + "01" + lef32(230.5) +
		// g30v1 index 4, over range: flags 0x21, -7
		"1e0100" + "0404" + "21" + le32(-7) +
		// g40v3 range 1-1: online, 12.5
		"280300" + "0101" + "01" + lef32(12.5) +
		// g2v2 events, count 1 index-prefixed (0x17): index 5, state off, time
		"020217" + "01" + "05" + "01" + t48(ev) +
		// g32v7 event: index 3 (0x28), 231.0 at ev
		"200728" + "0100" + "0300" + "01" + lef32(231) + t48(ev) +
		// g22v5 counter event with time: index 0
		"160528" + "0100" + "0000" + "01" + le32(123500) + t48(ev) +
		// CTO then g2v3 with a relative time of 1500 ms
		"330107" + "01" + t48(cto) +
		"020317" + "01" + "06" + "81" + "dc05" +
		// a point offline: g1v2 index 9 flags 0
		"010200" + "0909" + "00"
	ms, headers, err := ParseObjects(unhex(t, objs))
	if err != nil {
		t.Fatal(err)
	}
	if len(headers) != 13 {
		t.Fatalf("%d headers", len(headers))
	}
	type exp struct {
		pt    PointType
		idx   uint32
		v     float64
		q     int
		event bool
		tm    time.Time
	}
	want := []exp{
		{BinaryInput, 0, 1, QualityGood, false, time.Time{}},
		{BinaryInput, 1, 0, QualityGood, false, time.Time{}},
		{BinaryInput, 10, 1, QualityGood, false, time.Time{}},
		{BinaryInput, 11, 0, QualityGood, false, time.Time{}},
		{BinaryInput, 12, 1, QualityGood, false, time.Time{}},
		{DoubleBitInput, 0, 2, QualityGood, false, time.Time{}},
		{Counter, 0, 123456, QualityGood, false, time.Time{}},
		{AnalogInput, 3, 230.5, QualityGood, false, time.Time{}},
		{AnalogInput, 4, -7, QualityUncertain, false, time.Time{}},
		{AnalogOutput, 1, 12.5, QualityGood, false, time.Time{}},
		{BinaryInput, 5, 0, QualityGood, true, ev},
		{AnalogInput, 3, 231, QualityGood, true, ev},
		{Counter, 0, 123500, QualityGood, true, ev},
		{BinaryInput, 6, 1, QualityGood, true, cto.Add(1500 * time.Millisecond)},
		{BinaryInput, 9, 0, QualityBad, false, time.Time{}},
	}
	if len(ms) != len(want) {
		t.Fatalf("%d measurements: %+v", len(ms), ms)
	}
	for i, w := range want {
		m := ms[i]
		if m.Type != w.pt || m.Index != w.idx || m.Value != w.v || QualityOf(&m) != w.q || m.Event != w.event || !m.Time.Equal(w.tm) {
			t.Errorf("%d: %+v (q %d %s), want %+v", i, m, QualityOf(&m), FlagNames(&m), w)
		}
	}
	for _, bad := range []string{"0102", "010200000a", "1e0500000001", "630100000000", "0102ff"} {
		if _, _, err := ParseObjects(unhex(t, bad)); err == nil {
			t.Errorf("%s parsed", bad)
		}
	}
}

func TestRequestsAndCommands(t *testing.T) {
	r := &Request{Function: FcRead, Seq: 3}
	r.AllObjects(60, 2).AllObjects(60, 3).AllObjects(60, 4).AllObjects(60, 1)
	if got := hex.EncodeToString(r.Bytes()); got != "c3013c02063c0306"+"3c0406"+"3c0106" {
		t.Fatalf("integrity poll %s", got)
	}
	ref, _ := ParsePointRef("10/4")
	c, err := ref.CROBFor(true, 1000)
	if err != nil {
		t.Fatal(err)
	}
	sel := &Request{Function: FcSelect, Seq: 4}
	sel.Indexed16(12, 1, 4, c.Bytes())
	// c4 03 | 0c 01 28 0100 0400 | 03 01 00000000 00000000 00
	if got := hex.EncodeToString(sel.Bytes()); got != "c4030c01280100040003010000000000000000"+"00" {
		t.Fatalf("select %s", got)
	}
	ref, _ = ParsePointRef("1/0:trip_close>12/2")
	c, _ = ref.CROBFor(false, 500)
	if c.Code != OpPulseOn|TccTrip || c.OnMs != 500 || ref.CommandIndex != 2 {
		t.Fatalf("trip %+v %+v", c, ref)
	}
	c, _ = ref.CROBFor(true, 500)
	if c.Code != 0x41 {
		t.Fatalf("close %02x", c.Code)
	}
	ref, _ = ParsePointRef("10/0:pulse")
	c, _ = ref.CROBFor(false, 250)
	if c.Code != OpPulseOff {
		t.Fatalf("pulse off %02x", c.Code)
	}
	if _, xerr := ref.CROBFor(2.0, 1); xerr == nil {
		t.Fatal("2 is a CROB value")
	}
	for v, want := range map[byte]string{1: "e803000000", 2: "e80300", 3: lef32(1000) + "00", 4: "0000000000408f4000"} {
		b, aerr := AnalogCommand(v, 1000)
		if aerr != nil || hex.EncodeToString(b) != want {
			t.Errorf("g41v%d: %x %v", v, b, aerr)
		}
	}
	if _, xerr := AnalogCommand(2, 40000); xerr == nil {
		t.Error("40000 fit g41v2")
	}
	if _, xerr := AnalogCommand(1, 1.5); xerr == nil {
		t.Error("1.5 fit g41v1")
	}
	echo := "0c0128" + "0100" + "0400" + "03010000000000000000" + "04"
	es, err := ParseEchoes(unhex(t, echo))
	if err != nil || len(es) != 1 || es[0].Index != 4 || es[0].Status != 4 || CommandStatus(es[0].Status) != "NOT_SUPPORTED" {
		t.Fatalf("echo %+v %v", es, err)
	}
}

func TestPointRefs(t *testing.T) {
	good := [][2]string{{"1/0", "1/0"}, {"30/5", "30/5"}, {"10/4", "10/4"}, {"12/7", "12/7"}, {"40/1:float", "40/1:float"},
		{"41/3:int16", "41/3:int16"}, {"1/0>12/0", "1/0>12/0"}, {"1/0:trip_close>0", "1/0:trip_close>12/0"}, {"30/2>7", "30/2>41/7"},
		{" 20 / 65535 ", "20/65535"}, {"3/2", "3/2"}, {"21/0", "21/0"}}
	for _, g := range good {
		in, want := g[0], g[1]
		r, err := ParsePointRef(in)
		if err != nil || r.Code() != want {
			t.Errorf("%q: %q %v", in, r.Code(), err)
		}
	}
	for _, bad := range []string{"", "1", "2/0", "1/65536", "50/1", "30/1:pulse", "10/1:float", "20/0>3", "1/0>30/1", "x/1"} {
		if _, err := ParsePointRef(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	r, _ := ParsePointRef("30/5")
	if r.Writable() {
		t.Error("an analog input took a command")
	}
	r, _ = ParsePointRef("40/1")
	if !r.Writable() || r.AnalogVariation("REAL") != 3 || r.AnalogVariation("INT") != 1 {
		t.Errorf("40/1 %+v", r)
	}
}

func TestGatewayConfig(t *testing.T) {
	c, err := ParseGatewayConfig(map[string]interface{}{"host": "10.0.0.9", "outstation_address": 1024.0, "writes_enabled": true})
	if err != nil || c.Address() != "10.0.0.9:20000" || c.OutstationAddress != 1024 || !c.SBO || c.TimeSync != "lan" {
		t.Fatalf("%+v %v", c, err)
	}
	for _, bad := range []map[string]interface{}{{}, {"host": "h", "master_address": 10.0},
		{"host": "h", "event_poll_s": 0.0, "unsolicited": false}, {"host": "h", "time_sync": "gps"},
		{"host": "h", "integrity_interval_s": 5.0}, {"host": "h", "port": 0.0}} {
		if _, err := ParseGatewayConfig(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

// ---------------------------------------------------------------------------
// The master against a scripted outstation
// ---------------------------------------------------------------------------

type fakeOutstation struct {
	t        *testing.T
	ln       net.Listener
	mu       sync.Mutex
	requests [][]byte
	timeSet  []time.Time
	iin      uint16
	refuse   bool
	conn     net.Conn
	sendMu   sync.Mutex
	tseq     byte
}

func (f *fakeOutstation) send(c net.Conn, frag []byte) {
	f.sendMu.Lock()
	defer f.sendMu.Unlock()
	segs, next := Segment(frag, f.tseq)
	f.tseq = next
	for _, s := range segs {
		b, _ := EncodeFrame(&Frame{Ctrl: CtrlPRM | LinkUnconfirmedData, Dest: 1, Src: 10, UserData: s})
		_, _ = c.Write(b)
	}
}

func (f *fakeOutstation) serve() {
	c, err := f.ln.Accept()
	if err != nil {
		return
	}
	f.mu.Lock()
	f.conn = c
	f.mu.Unlock()
	var r Reassembler
	for {
		fr, err := ReadFrame(c)
		if err != nil {
			return
		}
		if fr.Dest != 10 || fr.Src != 1 || fr.Ctrl&CtrlDIR == 0 {
			f.t.Errorf("frame to %d from %d ctrl %02x", fr.Dest, fr.Src, fr.Ctrl)
		}
		frag, err := r.Add(fr.UserData)
		if err != nil || frag == nil {
			continue
		}
		ac, fc := frag[0], frag[1]
		f.mu.Lock()
		f.requests = append(f.requests, frag)
		iin := f.iin
		refuse := f.refuse
		f.mu.Unlock()
		resp := []byte{AppFIR | AppFIN | ac&0x0f, FcResponse, byte(iin), byte(iin >> 8)}
		switch fc {
		case FcConfirm:
			continue
		case FcRead:
			if len(frag) > 8 && frag[2] == 60 && frag[3] == 2 && len(frag) >= 14 { // integrity
				resp = append(resp, unhex(f.t, "010200"+"0001"+"81"+"01"+"1e0500"+"0000"+"01"+lef32(42.5))...)
			}
		case FcWrite:
			if frag[2] == 50 {
				f.mu.Lock()
				f.timeSet = append(f.timeSet, time48(frag[6:12]))
				f.iin &^= IINNeedTime
				f.mu.Unlock()
				resp[2] &^= byte(IINNeedTime)
			}
			if frag[2] == 80 {
				f.mu.Lock()
				f.iin &^= IINDeviceRestart
				f.mu.Unlock()
				resp[2] &^= byte(IINDeviceRestart)
			}
		case FcSelect, FcOperate, FcDirectOperate:
			obj := append([]byte(nil), frag[2:]...)
			if refuse {
				obj[len(obj)-1] = 7 // LOCAL
			}
			resp = append(resp, obj...)
		}
		f.send(c, resp)
	}
}

func (f *fakeOutstation) unsolicited(frag []byte) {
	f.mu.Lock()
	c := f.conn
	f.mu.Unlock()
	f.send(c, frag)
}

//nolint:gocyclo // one scenario against a scripted outstation, step by step
func TestMasterPollsCommandsSyncsTimeAndTakesUnsolicited(t *testing.T) {
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	os := &fakeOutstation{t: t, ln: ln, iin: IINDeviceRestart | IINNeedTime}
	go os.serve()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	cfg, _ := ParseGatewayConfig(map[string]interface{}{"host": host, "port": port, "event_poll_s": 1.0, "response_timeout_s": 2.0})
	m := NewMaster(&cfg)
	fixed := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { return fixed }
	var mu sync.Mutex
	var got []Measurement
	var unsol []bool
	m.OnMeasurements = func(ms []Measurement, u bool, _ time.Time) {
		mu.Lock()
		got = append(got, ms...)
		for range ms {
			unsol = append(unsol, u)
		}
		mu.Unlock()
	}
	up := make(chan struct{}, 1)
	m.OnState = func(isUp bool, _ error) {
		if isUp {
			up <- struct{}{}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	select {
	case <-up:
	case <-time.After(5 * time.Second):
		t.Fatal("no session")
	}
	time.Sleep(500 * time.Millisecond)
	mu.Lock()
	if len(got) < 3 || got[2].Type != AnalogInput || got[2].Value != 42.5 {
		t.Fatalf("integrity values %+v", got)
	}
	mu.Unlock()
	os.mu.Lock()
	if len(os.timeSet) != 1 || !os.timeSet[0].Equal(fixed) || os.iin != 0 {
		t.Fatalf("time %v, iin %04x", os.timeSet, os.iin)
	}
	fcs := []byte{}
	for _, r := range os.requests {
		fcs = append(fcs, r[1])
	}
	os.mu.Unlock()
	// disable unsolicited, integrity, clear restart, integrity, record time, write time, enable unsolicited
	want := []byte{FcDisableUnsolicit, FcRead, FcWrite, FcRead, FcRecordCurrentTime, FcWrite, FcEnableUnsolicited}
	if !bytes.HasPrefix(fcs, want) {
		t.Fatalf("startup %v, want %v", fcs, want)
	}
	// An unsolicited event, which asks for a confirmation.
	ev := time.Date(2026, 6, 1, 11, 59, 0, 0, time.UTC)
	os.unsolicited(unhex(t, "f582"+"0000"+"020217"+"01"+"00"+"01"+t48(ev)))
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	last, lastU := got[len(got)-1], unsol[len(unsol)-1]
	mu.Unlock()
	if !lastU || !last.Event || !last.Time.Equal(ev) || last.Value != 0 {
		t.Fatalf("unsolicited %+v", last)
	}
	os.mu.Lock()
	conf := os.requests[len(os.requests)-1]
	os.mu.Unlock()
	if conf[1] != FcConfirm || conf[0] != AppFIR|AppFIN|AppUNS|5 {
		t.Fatalf("confirmation %x", conf)
	}
	ref, _ := ParsePointRef("10/3")
	crob, _ := ref.CROBFor(true, 1000)
	res, err := m.OperateCROB(ctx, 3, crob, true)
	if err != nil || !res.Selected || !res.Operated {
		t.Fatalf("SBO %+v %v", res, err)
	}
	if _, xerr := m.OperateAnalog(ctx, 1, 3, 12.5, false); xerr != nil {
		t.Fatalf("direct operate: %v", xerr)
	}
	os.mu.Lock()
	os.refuse = true
	os.mu.Unlock()
	res, err = m.OperateCROB(ctx, 3, crob, true)
	if err == nil || res.Selected {
		t.Fatalf("a LOCAL select went on: %+v %v", res, err)
	}
	os.mu.Lock()
	lastFC := os.requests[len(os.requests)-1][1]
	os.mu.Unlock()
	if lastFC != FcSelect {
		t.Fatalf("an operate followed a refused select (%d)", lastFC)
	}
}
