package knx

import (
	"encoding/hex"
	"net"
	"testing"
)

// Vectors encoded by xknx (an independent implementation).

func TestGroupAddress(t *testing.T) {
	for s, want := range map[string]GroupAddress{"1/2/3": 0x0A03, "0/4/1": 0x0401, "31/7/255": 0xFFFF, "1/515": 0x0A03, "2563": 0x0A03} {
		g, err := ParseGroupAddress(s)
		if err != nil || g != want {
			t.Errorf("%s: %04x %v", s, uint16(g), err)
		}
	}
	if GroupAddress(0x0A03).String() != "1/2/3" {
		t.Error("string")
	}
	for _, bad := range []string{"32/0/0", "1/8/0", "1/2/256", "a/b/c", "", "1/2/3/4"} {
		if _, err := ParseGroupAddress(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	a, err := ParseIndividualAddress("1.1.250")
	if err != nil || a != 0x11FA || a.String() != "1.1.250" {
		t.Errorf("individual %04x %v", uint16(a), err)
	}
}

func TestPointRef(t *testing.T) {
	r, err := ParsePointRef("1/4/1:1.001>1/4/0")
	if err != nil || r.Status.String() != "1/4/1" || r.Write.String() != "1/4/0" || r.DPT != (DPT{1, 1}) {
		t.Fatalf("%+v %v", r, err)
	}
	if r.String() != "1/4/1:1.001>1/4/0" {
		t.Errorf("string %s", r.String())
	}
	r, err = ParsePointRef("1/2/3:DPST-9-1")
	if err != nil || r.Write != r.Status || r.String() != "1/2/3:9.001" {
		t.Errorf("%+v %v", r, err)
	}
	for _, bad := range []string{"1/2/3", "1/2/3:16.000", "1/2/3:9.001>x"} {
		if _, err := ParsePointRef(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestDPTVectors(t *testing.T) {
	cases := []struct {
		dpt  string
		v    interface{}
		wire string // hex, or "b1" for a small payload
		back interface{}
	}{
		{"1.001", true, "b1", true}, {"1.001", false, "b0", false},
		{"5.001", 0.0, "00", 0.0}, {"5.001", 50.0, "80", 50.0}, {"5.001", 100.0, "ff", 100.0}, {"5.001", 33.0, "54", 33.0},
		{"5.010", 200.0, "c8", int64(200)}, {"6.010", -100.0, "9c", int64(-100)},
		{"7.001", 60000.0, "ea60", int64(60000)}, {"8.001", -30000.0, "8ad0", int64(-30000)},
		{"9.001", 21.5, "0c33", 21.5}, {"9.001", -5.2, "85f8", -5.2}, {"9.001", 0.0, "0000", 0.0},
		{"9.001", 0.01, "0001", 0.01}, {"9.001", 280.0, "26d6", 280.0},
		{"9.004", 1234.56, "3789", 1234.56}, {"9.004", 670000.0, "7ffd", 670105.6},
		{"12.001", 4000000000.0, "ee6b2800", 4000000000.0}, {"13.001", -2000000000.0, "88ca6c00", int64(-2000000000)},
		{"14.056", 1234.5, "449a5000", 1234.5}, {"17.001", 5.0, "04", int64(5)}, {"20.102", 3.0, "03", int64(3)},
	}
	for _, c := range cases {
		d, err := ParseDPT(c.dpt)
		if err != nil {
			t.Fatal(err)
		}
		p, err := d.Encode(c.v)
		if err != nil {
			t.Errorf("%s %v: %v", c.dpt, c.v, err)
			continue
		}
		got := hex.EncodeToString(p.Data)
		if p.Small {
			got = "b" + string('0'+p.Bits)
		}
		if got != c.wire {
			t.Errorf("%s %v: %s, want %s", c.dpt, c.v, got, c.wire)
		}
		back, err := d.Decode(p)
		if err != nil || back != c.back {
			t.Errorf("%s %s: back %v (%T) %v, want %v", c.dpt, c.wire, back, back, err, c.back)
		}
	}
	d, _ := ParseDPT("9.001")
	for _, bad := range []interface{}{700000.0, "x", nil} {
		if _, err := d.Encode(bad); err == nil {
			t.Errorf("9.001 %v accepted", bad)
		}
	}
	d, _ = ParseDPT("5.010")
	if _, err := d.Encode(1.5); err == nil {
		t.Error("5.010 1.5 accepted")
	}
	if _, err := d.Decode(Payload{Data: []byte{1, 2}}); err == nil {
		t.Error("two bytes for 5.010 accepted")
	}
}

func TestCEMIVectors(t *testing.T) {
	d, _ := ParseDPT("9.001")
	p, _ := d.Encode(21.5)
	w := Telegram{Dst: 0x0A03, APCI: APCIWrite, Payload: p}
	if got := hex.EncodeToString(encodeCEMI(cemiLDataReq, &w)); got != "1100bce000000a030300800c33" {
		t.Errorf("write %s", got)
	}
	r := Telegram{Dst: 0x0A03, APCI: APCIRead}
	if got := hex.EncodeToString(encodeCEMI(cemiLDataReq, &r)); got != "1100bce000000a03010000" {
		t.Errorf("read %s", got)
	}
	raw, _ := hex.DecodeString("2900bce0110a0401010041")
	f, ok, err := decodeCEMI(raw)
	if err != nil || !ok || f.Code != cemiLDataInd {
		t.Fatalf("indication %v %v", ok, err)
	}
	tg := f.Telegram
	if tg.Src.String() != "1.1.10" || tg.Dst.String() != "0/4/1" || tg.APCI != APCIResponse || !tg.Payload.Small || tg.Payload.Bits != 1 {
		t.Errorf("indication %+v", tg)
	}
	raw, _ = hex.DecodeString("1100bce000000a030300800c33")
	f, ok, _ = decodeCEMI(raw)
	if !ok || f.Telegram.APCI != APCIWrite || hex.EncodeToString(f.Telegram.Payload.Data) != "0c33" {
		t.Errorf("write decoded %+v", f)
	}
}

func TestKNXIPVectors(t *testing.T) {
	local := &net.UDPAddr{IP: net.IPv4(192, 168, 1, 50), Port: 50000}
	check := func(name, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s\n got %s\nwant %s", name, got, want)
		}
	}
	cemi, _ := hex.DecodeString("1100bce000000a030300800c33")
	check("tunnelling request", hex.EncodeToString(tunnellingRequest(7, 3, cemi)), "061004200017040703001100bce000000a030300800c33")
	check("tunnelling ack", hex.EncodeToString(tunnellingAck(7, 3, 0)), "06100421000a04070300")
	check("connect request", hex.EncodeToString(connectRequest(local)), "06100205001a0801c0a80132c3500801c0a80132c35004040200")
	check("state request", hex.EncodeToString(channelRequest(svcConnectionStateRequest, 7, local)), "06100207001007000801c0a80132c350")
	check("disconnect request", hex.EncodeToString(channelRequest(svcDisconnectRequest, 7, local)), "06100209001007000801c0a80132c350")
	ind, _ := hex.DecodeString("2900bce0110a0401010041")
	check("routing indication", hex.EncodeToString(routingIndication(ind)), "0610053000112900bce0110a0401010041")

	raw, _ := hex.DecodeString("06100206001407000801c0a8010a0e57040411fa")
	svc, body, err := parseKNXIP(raw)
	if err != nil || svc != svcConnectResponse {
		t.Fatalf("connect response %x %v", svc, err)
	}
	ch, st, addr, err := parseConnectResponse(body)
	if err != nil || ch != 7 || st != 0 || addr.String() != "1.1.250" {
		t.Errorf("connect response %d %d %s %v", ch, st, addr, err)
	}
	if _, _, err := parseKNXIP(raw[:10]); err == nil {
		t.Error("a short frame accepted")
	}
}
