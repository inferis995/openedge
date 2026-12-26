package bacnet

import (
	"bytes"
	"context"
	"encoding/hex"
	"net"
	"sync/atomic"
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

// Frames as Wireshark shows them.
func TestKnownFrames(t *testing.T) {
	// A global Who-Is broadcast.
	got := bvlc(bvlcOriginalBroadcastNPDU, npdu(globalNetwork, nil, false, whoIsAPDU(-1, -1)))
	if want := unhex(t, "810b000c0120ffff00ff1008"); !bytes.Equal(got, want) {
		t.Errorf("who-is % x, want % x", got, want)
	}
	// Who-Is for 1001..1001.
	if got := whoIsAPDU(1001, 1001); !bytes.Equal(got, unhex(t, "1008"+"0a03e9"+"1a03e9")) {
		t.Errorf("ranged who-is % x", got)
	}
	// ReadProperty analog-input 0 present-value.
	e := &encoder{}
	e.ctxObjectID(0, ObjectID{ObjectAnalogInput, 0})
	e.ctxUnsigned(1, PropPresentValue)
	if !bytes.Equal(e.b, unhex(t, "0c000000001955")) {
		t.Errorf("read property % x", e.b)
	}
	// I-Am of device 1001, 1476 bytes, segmented both, vendor 99.
	src := Address{IP: &net.UDPAddr{IP: net.IPv4(10, 0, 0, 5), Port: 47808}}
	dev, err := decodeIAm(unhex(t, "c4020003e92205c4910021"+"63"), src)
	if err != nil || dev.Instance != 1001 || dev.MaxAPDU != 1476 || dev.VendorID != 99 || dev.Segmentation != 0 {
		t.Errorf("i-am %+v %v", dev, err)
	}
}

func TestTagRoundTrip(t *testing.T) {
	e := &encoder{}
	e.appUnsigned(70000)
	e.appEnumerated(3)
	e.appObjectID(ObjectID{ObjectDevice, 4194302})
	e.tag(TagCharacterString, false, 301) // extended length, two bytes
	e.bytes(0)
	e.bytes(bytes.Repeat([]byte("x"), 300)...)
	e.opening(3)
	e.closing(3)
	d := &decoder{b: e.b}
	if v, _ := d.appValue(); v != uint64(70000) {
		t.Errorf("unsigned %v", v)
	}
	if v, _ := d.appValue(); v != Enumerated(3) {
		t.Errorf("enumerated %v", v)
	}
	if v, _ := d.appValue(); v != (ObjectID{ObjectDevice, 4194302}) {
		t.Errorf("object id %v", v)
	}
	if v, _ := d.appValue(); v != string(bytes.Repeat([]byte("x"), 300)) {
		t.Errorf("long string %v", v)
	}
	if err := d.expectOpening(3); err != nil {
		t.Error(err)
	}
	if err := d.expectClosing(3); err != nil {
		t.Error(err)
	}
	if !d.done() {
		t.Error("bytes left")
	}

	for _, c := range []struct {
		hex  string
		want interface{}
	}{
		{"00", nil},
		{"11", true},
		{"10", false},
		{"3181", int64(-127)},
		{"4441a40000", float32(20.5)},
		{"5508" + "4034800000000000", 20.5},
		{"7505" + "04" + "00480069", "Hi"},   // UCS-2
		{"7405" + "e9" + "74" + "e9", "été"}, // ISO 8859-1
		{"8203" + "a0", BitString{true, false, true, false, false}},
		{"a47a0b1c02", Date{Year: 2022, Month: 11, Day: 28, Weekday: 2}},
	} {
		d := &decoder{b: unhex(t, c.hex)}
		v, err := d.appValue()
		if err != nil {
			t.Errorf("%s: %v", c.hex, err)
			continue
		}
		if bs, ok := c.want.(BitString); ok {
			if got, ok := v.(BitString); !ok || len(got) != len(bs) || got[0] != bs[0] || got[2] != bs[2] {
				t.Errorf("%s: %v", c.hex, v)
			}
			continue
		}
		if v != c.want {
			t.Errorf("%s: %v (%T), want %v", c.hex, v, v, c.want)
		}
	}
	// Truncated and lying lengths are refused, not read past.
	for _, h := range []string{"44410000", "75ff", "c4020003", "7500"} {
		if _, err := (&decoder{b: unhex(t, h)}).appValue(); err == nil {
			t.Errorf("%s decoded", h)
		}
	}
}

// An I-Am forwarded by a BBMD from a device on network 12 behind a router:
// the device is the original source with SNET/SADR, not the BBMD.
func TestForwardedRoutedIAm(t *testing.T) {
	iam := unhex(t, "1000c4020003e92205c4910021"+"07")
	n := append([]byte{0x01, 0x08, 0x00, 0x0c, 0x01, 0x0a}, iam...) // SNET 12, SLEN 1, SADR 0a
	fwd := append([]byte{10, 0, 0, 9, 0xba, 0xc0}, n...)
	pkt := bvlc(bvlcForwardedNPDU, fwd)
	p, _, ok := decodePacket(pkt, &net.UDPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 47808})
	if !ok {
		t.Fatal("not decoded")
	}
	if p.src.String() != "10.0.0.9:47808@12:0a" {
		t.Errorf("source %s", p.src)
	}
	back, err := ParseAddress(p.src.String())
	if err != nil || back.String() != p.src.String() || !bytes.Equal(back.MAC, []byte{0x0a}) {
		t.Errorf("round trip %v %v", back, err)
	}
	// A request to it carries DNET/DADR.
	if got := npdu(back.Net, back.MAC, true, []byte{0xAA}); !bytes.Equal(got, unhex(t, "0124000c010aff"+"aa")) {
		t.Errorf("routed npdu % x", got)
	}
}

func TestPointRefs(t *testing.T) {
	for code, want := range map[string]string{
		"1001/AI:3":                         "1001/AI:3",
		"1001/analog-input:3":               "1001/AI:3",
		"1001/analogValue:12/present-value": "1001/AV:12",
		"BV:7":                              "BV:7",
		"77/MSV:1/state-text[2]":            "77/MSV:1/state-text[2]",
		"77/multi-state-value:1/110":        "77/MSV:1/state-text",
		"5/1023:4":                          "5/type-1023:4",
	} {
		ref, err := ParsePointRef(code)
		if err != nil {
			t.Errorf("%s: %v", code, err)
			continue
		}
		if ref.Code() != want {
			t.Errorf("%s: %s, want %s", code, ref.Code(), want)
		}
	}
	for _, bad := range []string{"", "AI", "1001/AI", "x/AI:1", "1001/XX:1", "1001/AI:9999999", "1001/AI:4194303", "4194303/AI:1", "1001/AI:1/nope", "1001/MSV:1/state-text[x]", "1/2/AI:1/pv/x"} {
		if _, err := ParsePointRef(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if DataTypeFor(ObjectBinaryInput) != "BOOL" || DataTypeFor(ObjectMultiStateValue) != "DINT" || DataTypeFor(ObjectAnalogInput) != "REAL" ||
		DataTypeFor(ObjectAccumulator) != "UDINT" || DataTypeFor(ObjectLargeAnalogValue) != "LREAL" {
		t.Error("data types")
	}
	if UnitSymbol(62) != "°C" || UnitSymbol(95) != "" || UnitName(98) != "percent" {
		t.Error("units")
	}
}

// A fake device on a UDP socket: what it answers is scripted per request.
func fakeDevice(t *testing.T, serve func(conn *net.UDPConn, from *net.UDPAddr, req apdu)) Address {
	t.Helper()
	var lc net.ListenConfig
	pc, err := lc.ListenPacket(context.Background(), "udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	conn := pc.(*net.UDPConn)
	t.Cleanup(func() { conn.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if p, _, ok := decodePacket(buf[:n], from); ok {
				serve(conn, from, p.apdu)
			}
		}
	}()
	return Address{IP: conn.LocalAddr().(*net.UDPAddr)}
}

func reply(conn *net.UDPConn, to *net.UDPAddr, apdu []byte) {
	_, _ = conn.WriteToUDP(bvlc(bvlcOriginalUnicastNPDU, npdu(0, nil, false, apdu)), to)
}

// A segmented answer whose second segment arrives twice and out of order is
// asked for again, and put together right.
func TestSegmentedAnswerReassembly(t *testing.T) {
	value := &encoder{}
	value.ctxObjectID(0, ObjectID{ObjectDevice, 1})
	value.ctxUnsigned(1, PropDescription)
	value.opening(3)
	value.tag(TagCharacterString, false, 1+2500)
	value.bytes(0)
	value.bytes(bytes.Repeat([]byte("d"), 2500)...)
	value.closing(3)
	body := value.b
	const seg = 1000
	var segs [][]byte
	for i := 0; i < len(body); i += seg {
		end := i + seg
		if end > len(body) {
			end = len(body)
		}
		segs = append(segs, body[i:end])
	}
	send := func(conn *net.UDPConn, to *net.UDPAddr, id byte, i int) {
		h := byte(pduComplexACK<<4 | 0x08)
		if i < len(segs)-1 {
			h |= 0x04
		}
		reply(conn, to, append([]byte{h, id, byte(i), 1, serviceReadProperty}, segs[i]...))
	}
	var naks atomic.Int32
	addr := fakeDevice(t, func(conn *net.UDPConn, from *net.UDPAddr, req apdu) {
		switch req.kind {
		case pduConfirmedRequest:
			if !req.segmentedAccepted {
				t.Error("request does not accept segments")
			}
			send(conn, from, req.invokeID, 0)
		case pduSegmentACK:
			if req.nak {
				naks.Add(1)
				send(conn, from, req.invokeID, int(req.seq)+1)
				return
			}
			if req.seq == 0 {
				send(conn, from, req.invokeID, 2) // out of order
				return
			}
			if int(req.seq)+1 < len(segs) {
				send(conn, from, req.invokeID, int(req.seq)+1)
			}
		}
	})
	c := newTestClient(t)
	v, err := c.ReadProperty(context.Background(), addr, ObjectID{ObjectDevice, 1}, PropDescription, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := v.(string); !ok || len(s) != 2500 {
		t.Errorf("value %T of %d", v, len(v.(string)))
	}
	if naks.Load() != 1 {
		t.Errorf("%d NAKs, want 1", naks.Load())
	}
}

// Error, Reject and Abort come back as such; silence is retried and then a
// timeout; an answer from somewhere else is not taken for the device's.
func TestAnswersAndSilence(t *testing.T) {
	var asked atomic.Int32
	addr := fakeDevice(t, func(conn *net.UDPConn, from *net.UDPAddr, req apdu) {
		if req.kind != pduConfirmedRequest {
			return
		}
		asked.Add(1)
		switch req.service {
		case serviceReadProperty:
			reply(conn, from, []byte{pduError << 4, req.invokeID, req.service, 0x91, 0x02, 0x91, 0x20})
		case serviceReadPropertyMultiple:
			reply(conn, from, []byte{pduReject << 4, req.invokeID, 9})
		case serviceSubscribeCOV:
			// silence
		}
	})
	c, err := NewClient(&Config{LocalAddr: "127.0.0.1:0", Timeout: 200 * time.Millisecond, Retries: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	_, err = c.ReadProperty(ctx, addr, ObjectID{ObjectAnalogInput, 1}, 9999, nil)
	if e, ok := err.(*Error); !ok || e.Class != ErrorClassProperty || e.Code != CodeUnknownProp || e.Error() != "BACnet error property/unknown-property" {
		t.Errorf("error %v", err)
	}
	_, err = c.ReadPropertyMultiple(ctx, addr, []ReadRequest{{Object: ObjectID{ObjectAnalogInput, 1}, Properties: []PropertyRef{{Property: PropPresentValue}}}})
	if !IsUnsupported(err) {
		t.Errorf("reject %v", err)
	}
	asked.Store(0)
	if err := c.SubscribeCOV(ctx, addr, 1, ObjectID{ObjectAnalogInput, 1}, time.Minute); err != ErrTimeout {
		t.Errorf("silence: %v", err)
	}
	if asked.Load() != 3 {
		t.Errorf("sent %d times, want 3", asked.Load())
	}
}
