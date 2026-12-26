package bacnet

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// asked decodes what a request reads.
func asked(t *testing.T, req *apdu) []PointRef {
	t.Helper()
	d := &decoder{b: req.data}
	var out []PointRef
	for !d.done() {
		raw, err := d.expectContext(0)
		if err != nil {
			t.Fatal(err)
		}
		ref := PointRef{Object: decodeObjectID(beUint(raw))}
		if req.service == serviceReadProperty {
			p, _ := d.expectContext(1)
			ref.Property = beUint(p)
			return []PointRef{ref}
		}
		if err := d.expectOpening(1); err != nil {
			t.Fatal(err)
		}
		for !d.isContext(1, false, true) {
			p, _ := d.expectContext(0)
			ref.Property = beUint(p)
			out = append(out, ref)
		}
		_, _ = d.header()
	}
	return out
}

// value answers a read: every property of an object is worth its instance.
func value(req *apdu, refs []PointRef) []byte {
	e := &encoder{b: []byte{pduComplexACK << 4, req.invokeID, req.service}}
	if req.service == serviceReadProperty {
		e.ctxObjectID(0, refs[0].Object)
		e.ctxUnsigned(1, refs[0].Property)
		e.opening(3)
		e.appUnsigned(refs[0].Object.Instance)
		e.closing(3)
		return e.b
	}
	for _, r := range refs {
		e.ctxObjectID(0, r.Object)
		e.opening(1)
		e.ctxUnsigned(2, r.Property)
		e.opening(4)
		e.appUnsigned(r.Object.Instance)
		e.closing(4)
		e.closing(1)
	}
	return e.b
}

func points(n int) []PointRef {
	refs := make([]PointRef, n)
	for i := range refs {
		refs[i] = PointRef{Object: ObjectID{ObjectAnalogValue, uint32(i + 1)}, Property: PropPresentValue}
	}
	return refs
}

func checkValues(t *testing.T, res []PropertyResult, except ...int) {
	t.Helper()
	for i, r := range res {
		if want := uint64(i + 1); r.Value != want && !slices.Contains(except, i) {
			t.Errorf("value %d is %v (%v)", i, r.Value, r.Err)
		}
	}
}

func quickClient(t *testing.T, cfg Config) *Client { //nolint:gocritic // hugeParam: a literal for each call
	t.Helper()
	cfg.Timeout, cfg.Logf = 100*time.Millisecond, t.Logf
	if cfg.LocalAddr == "" {
		cfg.LocalAddr = "127.0.0.1:0"
	}
	c, err := NewClient(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// The requests are as long as the device takes, and no longer.
func TestPlanFitsTheDevice(t *testing.T) {
	for size, want := range map[uint32]int{1476: 5, 480: 14, 206: 34, 0: 14} {
		p := NewPlan(Device{MaxAPDU: size}, points(400))
		if len(p.batches) != want {
			t.Errorf("400 points at %d bytes: %d requests, want %d", size, len(p.batches), want)
		}
		for _, b := range p.batches {
			req := apdu{service: serviceReadPropertyMultiple}
			if limit := int(min(size, largestAPDU)); limit > 0 && len(value(&req, points(400)[:len(b)])) > limit {
				t.Errorf("an answer of %d points is longer than %d", len(b), limit)
			}
		}
	}
}

// A device that cannot answer more than some properties at once is asked in
// halves, and from then on in requests it can answer.
func TestTooManyAtOnce(t *testing.T) {
	var refused, taken atomic.Int32
	addr := fakeDevice(t, func(conn *net.UDPConn, from *net.UDPAddr, req apdu) {
		refs := asked(t, &req)
		if len(refs) > 6 {
			refused.Add(1)
			reply(conn, from, []byte{pduAbort<<4 | 1, req.invokeID, 4}) // segmentation-not-supported
			return
		}
		taken.Add(1)
		reply(conn, from, value(&req, refs))
	})
	c := quickClient(t, Config{})
	dev := Device{Instance: 1, Addr: addr, MaxAPDU: 1476}
	p := NewPlan(dev, points(20))
	for round := range 2 {
		refused.Store(0)
		taken.Store(0)
		res, err := c.Read(context.Background(), dev, p)
		if err != nil {
			t.Fatal(err)
		}
		checkValues(t, res)
		if round == 1 && (refused.Load() != 0 || taken.Load() != 4) {
			t.Errorf("asked again: %d requests refused, %d answered", refused.Load(), taken.Load())
		}
	}
}

// A device without ReadPropertyMultiple, whether it says so or is silent about
// it, is read one property at a time. It is found out once.
func TestWithoutReadPropertyMultiple(t *testing.T) {
	for name, says := range map[string]bool{"rejects": true, "silent": false} {
		t.Run(name, func(t *testing.T) {
			var multiple atomic.Int32
			addr := fakeDevice(t, func(conn *net.UDPConn, from *net.UDPAddr, req apdu) {
				if req.service == serviceReadPropertyMultiple {
					multiple.Add(1)
					if says {
						reply(conn, from, []byte{pduReject << 4, req.invokeID, 9})
					}
					return
				}
				reply(conn, from, value(&req, asked(t, &req)))
			})
			c := quickClient(t, Config{})
			dev := Device{Instance: 1, Addr: addr, MaxAPDU: 1476}
			for range 2 {
				res, err := c.Read(context.Background(), dev, NewPlan(dev, points(5)))
				if err != nil {
					t.Fatal(err)
				}
				checkValues(t, res)
			}
			if multiple.Load() != 1 {
				t.Errorf("asked %d times for what it does not have", multiple.Load())
			}
		})
	}
}

// One point the device has no answer to does not take the others with it. A
// device that is off is an error, and is not taken for one.
func TestSilenceOfAPointAndOfTheDevice(t *testing.T) {
	var off atomic.Bool
	addr := fakeDevice(t, func(conn *net.UDPConn, from *net.UDPAddr, req apdu) {
		refs := asked(t, &req)
		if off.Load() || slices.ContainsFunc(refs, func(r PointRef) bool { return r.Object.Instance == 3 && r.Property == PropPresentValue }) {
			return
		}
		reply(conn, from, value(&req, refs))
	})
	c := quickClient(t, Config{})
	dev := Device{Instance: 1, Addr: addr, MaxAPDU: 1476}
	ctx := context.Background()
	if _, err := c.Read(ctx, dev, NewPlan(dev, points(2))); err != nil {
		t.Fatal(err)
	}
	p := NewPlan(dev, points(8))
	res, err := c.Read(ctx, dev, p)
	if err != nil {
		t.Fatal(err)
	}
	checkValues(t, res, 2)
	if !errors.Is(res[2].Err, ErrTimeout) {
		t.Errorf("point 3: %v", res[2].Err)
	}
	requests := len(p.batches)
	off.Store(true)
	if _, err := c.Read(ctx, dev, p); !errors.Is(err, ErrTimeout) {
		t.Errorf("a device that is off: %v", err)
	}
	if len(p.batches) != requests {
		t.Error("the requests were made smaller for a device that was only off")
	}
}

// A device is asked one thing at a time; those that do not answer do not
// hold back one that does, however many they are.
func TestManyDevicesSomeSilent(t *testing.T) {
	var busy atomic.Int32
	addr := fakeDevice(t, func(conn *net.UDPConn, from *net.UDPAddr, req apdu) {
		if busy.Add(1) > 1 {
			t.Error("asked while it was answering")
		}
		time.Sleep(5 * time.Millisecond)
		busy.Add(-1)
		reply(conn, from, value(&req, asked(t, &req)))
	})
	c, err := NewClient(&Config{LocalAddr: "127.0.0.1:0", Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait(); _ = c.Close() }()
	silent := fakeDevice(t, func(*net.UDPConn, *net.UDPAddr, apdu) {})
	for i := range 3 * inFlight {
		wg.Go(func() {
			a := silent
			a.Net, a.MAC = 7, []byte{byte(i >> 8), byte(i)}
			_, _ = c.ReadProperty(ctx, a, ObjectID{ObjectDevice, 1}, PropObjectName, nil)
		})
	}
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	var reads sync.WaitGroup
	for range 10 {
		reads.Go(func() {
			if _, err := c.ReadProperty(ctx, addr, ObjectID{ObjectAnalogValue, 1}, PropPresentValue, nil); err != nil {
				t.Error(err)
			}
		})
	}
	reads.Wait()
	if took := time.Since(start); took > 4*slotTime {
		t.Errorf("ten reads of a device that answers took %s", took)
	}
}

// A segmented answer takes as long as it takes, while it keeps arriving.
func TestSlowSegments(t *testing.T) {
	refs := points(1)
	addr := fakeDevice(t, func(conn *net.UDPConn, from *net.UDPAddr, req apdu) {
		full := value(&apdu{service: serviceReadProperty}, refs)[3:]
		seq := 0
		if req.kind == pduSegmentACK {
			seq = int(req.seq) + 1
		}
		if seq >= len(full) {
			return
		}
		time.Sleep(30 * time.Millisecond)
		h := byte(pduComplexACK<<4 | 0x08)
		if seq < len(full)-1 {
			h |= 0x04
		}
		reply(conn, from, []byte{h, req.invokeID, byte(seq), 1, serviceReadProperty, full[seq]})
	})
	c := quickClient(t, Config{})
	v, err := c.ReadProperty(context.Background(), addr, refs[0].Object, PropPresentValue, nil)
	if err != nil || v != uint64(1) {
		t.Errorf("%v, %v", v, err)
	}
}

// iAm is a device announcing itself.
func iAm(instance uint32) []byte {
	e := &encoder{b: []byte{pduUnconfirmedRequest << 4, serviceIAm}}
	e.appObjectID(ObjectID{ObjectDevice, instance})
	e.appUnsigned(1476)
	e.appEnumerated(3)
	e.appUnsigned(99)
	return e.b
}

// A client on the address of one interface hears what is broadcast there:
// that is how devices answer a Who-Is.
func TestBroadcastsOnOneInterface(t *testing.T) {
	var local, broadcast net.IP
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.To4() == nil {
			continue
		}
		if b := interfaceBroadcasts(n.IP); len(b) == 1 {
			local, broadcast = n.IP, b[0].IP
		}
	}
	if local == nil {
		t.Skip("no interface with a broadcast address")
	}
	c := quickClient(t, Config{LocalAddr: net.JoinHostPort(local.String(), "0")})
	heard := make(chan Device, 1)
	c.OnIAm(func(d Device, _ bool) { heard <- d })
	from, err := net.ListenUDP("udp4", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer from.Close()
	to := &net.UDPAddr{IP: broadcast, Port: c.LocalAddr().Port}
	if _, err := from.WriteToUDP(bvlc(bvlcOriginalBroadcastNPDU, npdu(0, nil, false, iAm(1001))), to); err != nil {
		t.Skipf("this host does not let a broadcast out: %v", err)
	}
	select {
	case d := <-heard:
		if d.Instance != 1001 {
			t.Errorf("%+v", d)
		}
	case <-time.After(3 * time.Second):
		t.Error("the broadcast was not heard")
	}
}

// A Who-Is through a BBMD says what is wrong with the registration, and a BBMD
// that has restarted is asked again to take the client.
//
//nolint:gocyclo // one scenario, step by step
func TestForeignDevice(t *testing.T) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var answer atomic.Int32 // to the registration; negative: none
	var registered atomic.Int32
	var forgotten atomic.Bool
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			result := func(code uint16) {
				_, _ = conn.WriteToUDP(binary.BigEndian.AppendUint16([]byte{bvlcType, bvlcResult, 0, 6}, code), from)
			}
			switch {
			case n > 1 && buf[1] == bvlcRegisterForeignDevice:
				registered.Add(1)
				if a := answer.Load(); a >= 0 {
					result(uint16(a))
				}
				if answer.Load() == 0 {
					forgotten.Store(false)
				}
			case n > 1 && buf[1] == bvlcDistributeBroadcast && forgotten.Load():
				result(0x60)
			case n > 1 && buf[1] == bvlcDistributeBroadcast:
				_, _ = conn.WriteToUDP(bvlc(bvlcForwardedNPDU, append([]byte{127, 0, 0, 1, 0xba, 0xc0}, npdu(0, nil, false, iAm(1001))...)), from)
			}
		}
	}()
	who := func(c *Client) ([]Device, error) {
		return c.WhoIs(context.Background(), 1001, 1001, nil, 300*time.Millisecond)
	}
	bbmd := conn.LocalAddr().String()

	answer.Store(-1)
	if _, err := who(quickClient(t, Config{BBMD: bbmd})); err == nil || !strings.Contains(err.Error(), "does not answer the registration") {
		t.Errorf("a silent BBMD: %v", err)
	}
	answer.Store(0x30)
	if _, err := who(quickClient(t, Config{BBMD: bbmd})); err == nil || !strings.Contains(err.Error(), "refuses this client as a foreign device") {
		t.Errorf("a BBMD that refuses: %v", err)
	}
	answer.Store(0)
	c := quickClient(t, Config{BBMD: bbmd})
	if devs, err := who(c); err != nil || len(devs) != 1 || devs[0].Addr.String() != "127.0.0.1:47808" {
		t.Errorf("through the BBMD: %v, %v", devs, err)
	}
	before := registered.Load()
	forgotten.Store(true)
	if devs, _ := who(c); len(devs) != 0 {
		t.Error("a broadcast went through without a registration")
	}
	for end := time.Now().Add(5 * time.Second); registered.Load() == before && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if devs, err := who(c); err != nil || len(devs) != 1 {
		t.Errorf("after the BBMD restarted: %v, %v", devs, err)
	}
}
