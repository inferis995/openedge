package bacnet

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"sync"
	"time"
)

// Config is how the client joins the BACnet/IP network.
type Config struct {
	// LocalAddr is the UDP address to bind, ":47808" by default. Devices
	// answer a broadcast Who-Is with a broadcast I-Am to port 47808, so a
	// client that discovers by broadcast must own that port on the host.
	LocalAddr string
	// BroadcastAddr is where a Who-Is is broadcast, "192.168.1.255:47808"
	// for instance. Empty: the broadcast address of every IPv4 interface.
	BroadcastAddr string
	// BBMD makes the client a foreign device of that BBMD (ip[:port]): it
	// registers, and broadcasts through it. For a client outside the
	// building's subnet, or in a container without the plant's broadcast.
	BBMD    string
	BBMDTTL time.Duration
	// Timeout is how long a confirmed request waits for each answer,
	// Retries how many times it is sent again.
	Timeout time.Duration
	Retries int
	// MaxOutstanding caps the requests in flight at once.
	MaxOutstanding int
	Logf           func(format string, args ...interface{})
}

// Device is a device that answered a Who-Is.
type Device struct {
	Instance     uint32
	Addr         Address
	MaxAPDU      uint32
	Segmentation uint32 // 0 both, 1 transmit, 2 receive, 3 none
	VendorID     uint32
}

// CanSendSegmented reports whether the device can send a segmented answer.
func (d Device) CanSendSegmented() bool { return d.Segmentation == 0 || d.Segmentation == 1 }

// Error is a BACnet Error answer: the device understood and refused.
type Error struct{ Class, Code uint32 }

func (e *Error) Error() string { return "BACnet error " + errorText(e.Class, e.Code) }

// Error classes and codes the driver tells apart.
const (
	ErrorClassObject   = 1
	ErrorClassProperty = 2
	ErrorClassServices = 5
	CodeUnknownObject  = 31
	CodeUnknownProp    = 32
	CodeNotArray       = 50 // property-is-not-an-array
)

// RejectError is a Reject: the request was not understood (an unsupported
// service, for one).
type RejectError struct{ Reason byte }

func (e *RejectError) Error() string { return "BACnet reject: " + rejectReasons[e.Reason] }

// AbortError is an Abort, typically an answer too big to send.
type AbortError struct{ Reason byte }

func (e *AbortError) Error() string { return "BACnet abort: " + abortReasons[e.Reason] }

// IsTooBig reports whether the answer did not fit: the request should be
// split.
func IsTooBig(err error) bool {
	var a *AbortError
	if errors.As(err, &a) {
		return a.Reason == 1 || a.Reason == 4 || a.Reason == 11
	}
	var r *RejectError
	return errors.As(err, &r) && r.Reason == 1
}

// IsUnsupported reports whether the device does not implement the service.
func IsUnsupported(err error) bool {
	var r *RejectError
	if errors.As(err, &r) && r.Reason == 9 {
		return true
	}
	var e *Error
	return errors.As(err, &e) && e.Class == ErrorClassServices
}

// ErrTimeout: no answer.
var ErrTimeout = errors.New("BACnet: no answer from the device")

// Client is a BACnet/IP client on one UDP socket.
type Client struct {
	cfg       Config
	conn      *net.UDPConn
	broadcast []*net.UDPAddr
	bbmd      *net.UDPAddr

	mu      sync.Mutex
	pending map[byte]*transaction
	nextID  byte
	slots   chan struct{}

	whoisMu  sync.Mutex
	iamSinks map[chan Device]struct{}

	covMu sync.RWMutex
	onCOV func(COVNotification)

	eventHooks

	bbmdResult chan int
	closed     chan struct{}
	wg         sync.WaitGroup
}

type transaction struct {
	dst      Address
	service  byte
	segments []byte
	nextSeq  byte
	done     chan result
}

type result struct {
	data []byte
	err  error
}

// NewClient binds the socket and starts receiving.
func NewClient(cfgIn *Config) (*Client, error) {
	cfg := *cfgIn
	if cfg.LocalAddr == "" {
		cfg.LocalAddr = fmt.Sprintf(":%d", DefaultPort)
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 3 * time.Second
	}
	if cfg.Retries < 0 {
		cfg.Retries = 0
	}
	if cfg.MaxOutstanding <= 0 || cfg.MaxOutstanding > 200 {
		cfg.MaxOutstanding = 32
	}
	if cfg.BBMDTTL <= 0 {
		cfg.BBMDTTL = 10 * time.Minute
	}
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	laddr, err := net.ResolveUDPAddr("udp4", cfg.LocalAddr)
	if err != nil {
		return nil, fmt.Errorf("BACnet local address %q: %w", cfg.LocalAddr, err)
	}
	conn, err := net.ListenUDP("udp4", laddr)
	if err != nil {
		return nil, fmt.Errorf("BACnet: binding %s: %w", cfg.LocalAddr, err)
	}
	c := &Client{
		cfg:        cfg,
		conn:       conn,
		pending:    map[byte]*transaction{},
		slots:      make(chan struct{}, cfg.MaxOutstanding),
		iamSinks:   map[chan Device]struct{}{},
		bbmdResult: make(chan int, 1),
		closed:     make(chan struct{}),
	}
	if cfg.BroadcastAddr != "" {
		b, err := ParseAddress(cfg.BroadcastAddr)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		c.broadcast = []*net.UDPAddr{b.IP}
	} else {
		c.broadcast = interfaceBroadcasts()
	}
	if cfg.BBMD != "" {
		b, err := ParseAddress(cfg.BBMD)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		c.bbmd = b.IP
	}
	c.wg.Add(1)
	go c.receive()
	if c.bbmd != nil {
		c.wg.Add(1)
		go c.keepRegistered()
	}
	return c, nil
}

// LocalAddr is the bound address.
func (c *Client) LocalAddr() *net.UDPAddr { return c.conn.LocalAddr().(*net.UDPAddr) }

// Close stops the client; requests in flight fail.
func (c *Client) Close() error {
	select {
	case <-c.closed:
		return nil
	default:
	}
	close(c.closed)
	err := c.conn.Close()
	c.wg.Wait()
	return err
}

// interfaceBroadcasts is the directed broadcast of every up IPv4 interface
// that has one, on the BACnet port.
func interfaceBroadcasts() []*net.UDPAddr {
	var out []*net.UDPAddr
	ifs, _ := net.Interfaces()
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			ip := ipn.IP.To4()
			mask := ipn.Mask
			if len(mask) == 16 {
				mask = mask[12:]
			}
			bc := make(net.IP, 4)
			for i := range bc {
				bc[i] = ip[i] | ^mask[i]
			}
			out = append(out, &net.UDPAddr{IP: bc, Port: DefaultPort})
		}
	}
	if len(out) == 0 {
		out = append(out, &net.UDPAddr{IP: net.IPv4bcast, Port: DefaultPort})
	}
	return out
}

// keepRegistered registers with the BBMD and renews before the TTL runs out.
func (c *Client) keepRegistered() {
	defer c.wg.Done()
	ttl := uint16(c.cfg.BBMDTTL / time.Second)
	for {
		pkt := []byte{bvlcType, bvlcRegisterForeignDevice, 0, 6, byte(ttl >> 8), byte(ttl)}
		if _, err := c.conn.WriteToUDP(pkt, c.bbmd); err != nil {
			c.cfg.Logf("[BACNET] foreign device registration with %s: %v", c.bbmd, err)
		}
		select {
		case code := <-c.bbmdResult:
			if code != 0 {
				c.cfg.Logf("[BACNET] the BBMD %s refused the foreign device registration (result 0x%02x)", c.bbmd, code)
			}
		case <-time.After(c.cfg.Timeout):
			c.cfg.Logf("[BACNET] no answer from the BBMD %s to the foreign device registration", c.bbmd)
		case <-c.closed:
			return
		}
		select {
		case <-time.After(c.cfg.BBMDTTL / 2):
		case <-c.closed:
			return
		}
	}
}

func (c *Client) send(dst Address, expectReply bool, apdu []byte) error {
	return c.sendTo(dst.IP, bvlcOriginalUnicastNPDU, npdu(dst.Net, dst.MAC, expectReply, apdu))
}

func (c *Client) sendTo(to *net.UDPAddr, function byte, n []byte) error {
	if len(n) > maxNPDU {
		return fmt.Errorf("BACnet: request of %d bytes is too long", len(n))
	}
	_, err := c.conn.WriteToUDP(bvlc(function, n), to)
	return err
}

// broadcastAPDU sends an unconfirmed request to every device: through the
// BBMD when registered with one, else on the local broadcast. Global
// network, so routers pass it on to the networks behind them.
func (c *Client) broadcastAPDU(apdu []byte) error {
	n := npdu(globalNetwork, nil, false, apdu)
	if c.bbmd != nil {
		return c.sendTo(c.bbmd, bvlcDistributeBroadcast, n)
	}
	var first error
	for _, b := range c.broadcast {
		if err := c.sendTo(b, bvlcOriginalBroadcastNPDU, n); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (c *Client) receive() {
	defer c.wg.Done()
	buf := make([]byte, 2048)
	for {
		n, from, err := c.conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-c.closed:
				return
			default:
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			c.cfg.Logf("[BACNET] receive: %v", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		p, code, ok := decodePacket(append([]byte(nil), buf[:n]...), from)
		if code >= 0 && c.bbmd != nil && from.IP.Equal(c.bbmd.IP) {
			select {
			case c.bbmdResult <- code:
			default:
			}
		}
		if ok {
			c.dispatch(&p)
		}
	}
}

func (c *Client) dispatch(p *packet) {
	a := p.apdu
	switch a.kind {
	case pduUnconfirmedRequest:
		switch a.service {
		case serviceIAm:
			if d, err := decodeIAm(a.data, p.src); err == nil {
				c.whoisMu.Lock()
				for sink := range c.iamSinks {
					select {
					case sink <- d:
					default:
					}
				}
				c.whoisMu.Unlock()
			}
		case serviceUnconfirmedCOVNotification:
			c.deliverCOV(a.data)
		case serviceUnconfirmedEventNotification:
			c.deliverEvent(a.data, p.src)
		}
	case pduConfirmedRequest:
		if a.service == serviceConfirmedCOVNotification && !a.segmented {
			c.deliverCOV(a.data)
			_ = c.send(p.src, false, []byte{pduSimpleACK << 4, a.invokeID, a.service})
			return
		}
		if a.service == serviceConfirmedEventNotification && !a.segmented {
			c.deliverEvent(a.data, p.src)
			_ = c.send(p.src, false, []byte{pduSimpleACK << 4, a.invokeID, a.service})
			return
		}
		// A client serves nothing else: say so rather than leave the
		// device waiting.
		_ = c.send(p.src, false, []byte{pduReject << 4, a.invokeID, 9})
	case pduSimpleACK, pduComplexACK, pduError, pduReject, pduAbort:
		c.answer(p.src, a)
	}
}

// sameNode reports whether an answer came from the node a request went to.
func sameNode(a, b Address) bool {
	return a.IP != nil && b.IP != nil && a.IP.IP.Equal(b.IP.IP) && a.IP.Port == b.IP.Port && a.Net == b.Net
}

func (c *Client) answer(src Address, a apdu) {
	c.mu.Lock()
	t, ok := c.pending[a.invokeID]
	if !ok || !sameNode(t.dst, src) {
		c.mu.Unlock()
		return
	}
	var r *result
	switch a.kind {
	case pduSimpleACK:
		r = &result{}
	case pduComplexACK:
		if !a.segmented {
			r = &result{data: a.data}
			break
		}
		if a.seq != t.nextSeq {
			// Lost or repeated segment: ask again from the last good one.
			last := t.nextSeq - 1
			c.mu.Unlock()
			_ = c.send(src, false, segmentACK(a.invokeID, last, true))
			return
		}
		t.segments = append(t.segments, a.data...)
		t.nextSeq++
		if len(t.segments) > 4<<20 {
			r = &result{err: fmt.Errorf("BACnet: segmented answer over 4 MB")}
			break
		}
		c.mu.Unlock()
		_ = c.send(src, false, segmentACK(a.invokeID, a.seq, false))
		if a.more {
			return
		}
		c.mu.Lock()
		r = &result{data: t.segments}
	case pduError:
		r = &result{err: &Error{Class: a.errClass, Code: a.errCode}}
	case pduReject:
		r = &result{err: &RejectError{Reason: a.reason}}
	case pduAbort:
		r = &result{err: &AbortError{Reason: a.reason}}
	}
	delete(c.pending, a.invokeID)
	c.mu.Unlock()
	t.done <- *r
}

// request sends a confirmed request and waits for its answer, sending it
// again on silence.
func (c *Client) request(ctx context.Context, dst Address, service byte, params []byte) ([]byte, error) {
	if dst.IP == nil {
		return nil, fmt.Errorf("BACnet: no address")
	}
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.closed:
		return nil, net.ErrClosed
	}
	defer func() { <-c.slots }()

	t := &transaction{dst: dst, service: service, done: make(chan result, 1)}
	c.mu.Lock()
	id, ok := c.allocID()
	if !ok {
		c.mu.Unlock()
		return nil, fmt.Errorf("BACnet: too many requests in flight")
	}
	c.pending[id] = t
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.pending[id] == t {
			delete(c.pending, id)
		}
		c.mu.Unlock()
	}()

	pdu := append(confirmedHeader(id, service), params...)
	for attempt := 0; attempt <= c.cfg.Retries; attempt++ {
		if err := c.send(dst, true, pdu); err != nil {
			return nil, err
		}
		timer := time.NewTimer(c.cfg.Timeout)
		select {
		case r := <-t.done:
			timer.Stop()
			return r.data, r.err
		case <-timer.C:
			c.mu.Lock()
			inSegments := len(t.segments) > 0
			c.mu.Unlock()
			if inSegments {
				return nil, fmt.Errorf("%w (segmented answer interrupted)", ErrTimeout)
			}
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-c.closed:
			timer.Stop()
			return nil, net.ErrClosed
		}
	}
	return nil, ErrTimeout
}

func (c *Client) allocID() (byte, bool) {
	for i := 0; i < 256; i++ {
		id := c.nextID
		c.nextID++
		if _, busy := c.pending[id]; !busy {
			return id, true
		}
	}
	return 0, false
}

// ---------------------------------------------------------------------------
// Who-Is / I-Am
// ---------------------------------------------------------------------------

func decodeIAm(b []byte, src Address) (Device, error) {
	d := &decoder{b: b}
	var dev Device
	vals := make([]interface{}, 4)
	for i := range vals {
		v, err := d.appValue()
		if err != nil {
			return dev, err
		}
		vals[i] = v
	}
	oid, ok1 := vals[0].(ObjectID)
	maxAPDU, ok2 := vals[1].(uint64)
	seg, ok3 := vals[2].(Enumerated)
	vendor, ok4 := vals[3].(uint64)
	if !ok1 || !ok2 || !ok3 || !ok4 || oid.Type != ObjectDevice {
		return dev, ErrMalformed
	}
	return Device{Instance: oid.Instance, Addr: src, MaxAPDU: uint32(maxAPDU), Segmentation: uint32(seg), VendorID: uint32(vendor)}, nil
}

func whoIsAPDU(low, high int64) []byte {
	e := &encoder{b: []byte{pduUnconfirmedRequest << 4, serviceWhoIs}}
	if low >= 0 && high >= low {
		e.ctxUnsigned(0, uint32(low))
		e.ctxUnsigned(1, uint32(high))
	}
	return e.b
}

// WhoIs asks devices in the instance range [low, high] (low < 0: all) to
// announce themselves and collects the answers for wait. The question is
// broadcast, and also sent to each of targets directly: a device in another
// subnet, or behind NAT, is reached that way.
func (c *Client) WhoIs(ctx context.Context, low, high int64, targets []Address, wait time.Duration) ([]Device, error) {
	sink := make(chan Device, 1024)
	c.whoisMu.Lock()
	c.iamSinks[sink] = struct{}{}
	c.whoisMu.Unlock()
	defer func() {
		c.whoisMu.Lock()
		delete(c.iamSinks, sink)
		c.whoisMu.Unlock()
	}()

	apdu := whoIsAPDU(low, high)
	var sendErr error
	if len(targets) == 0 || c.bbmd != nil {
		sendErr = c.broadcastAPDU(apdu)
	}
	for _, t := range targets {
		if err := c.send(t, false, apdu); err != nil && sendErr == nil {
			sendErr = err
		}
	}

	found := map[uint32]Device{}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case d := <-sink:
			if low >= 0 && (int64(d.Instance) < low || int64(d.Instance) > high) {
				continue
			}
			found[d.Instance] = d
			if low >= 0 && low == high {
				return []Device{d}, nil
			}
		case <-timer.C:
			out := make([]Device, 0, len(found))
			for _, d := range found {
				out = append(out, d)
			}
			if len(out) == 0 && sendErr != nil {
				return nil, sendErr
			}
			return out, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// ---------------------------------------------------------------------------
// ReadProperty / ReadPropertyMultiple
// ---------------------------------------------------------------------------

// ReadProperty reads one property.
func (c *Client) ReadProperty(ctx context.Context, dst Address, obj ObjectID, prop uint32, index *uint32) (interface{}, error) {
	e := &encoder{}
	e.ctxObjectID(0, obj)
	e.ctxUnsigned(1, prop)
	if index != nil {
		e.ctxUnsigned(2, *index)
	}
	data, err := c.request(ctx, dst, serviceReadProperty, e.b)
	if err != nil {
		return nil, err
	}
	d := &decoder{b: data}
	if _, err := d.expectContext(0); err != nil {
		return nil, err
	}
	if _, err := d.expectContext(1); err != nil {
		return nil, err
	}
	if d.isContext(2, false, false) {
		if _, err := d.expectContext(2); err != nil {
			return nil, err
		}
	}
	if err := d.expectOpening(3); err != nil {
		return nil, err
	}
	return d.valuesUntilClosing(3)
}

// PropertyRef is one property to read.
type PropertyRef struct {
	Property uint32
	Index    *uint32
}

// ReadRequest is the properties to read from one object.
type ReadRequest struct {
	Object     ObjectID
	Properties []PropertyRef
}

// PropertyResult is a value read, or why it could not be.
type PropertyResult struct {
	Object   ObjectID
	Property uint32
	Index    *uint32
	Value    interface{}
	Err      error
}

// ReadPropertyMultiple reads several properties of several objects in one
// request. A property the device refuses comes back with its Err set; the
// call fails only when the request as a whole does.
func (c *Client) ReadPropertyMultiple(ctx context.Context, dst Address, reqs []ReadRequest) ([]PropertyResult, error) {
	e := &encoder{}
	for _, r := range reqs {
		e.ctxObjectID(0, r.Object)
		e.opening(1)
		for _, p := range r.Properties {
			e.ctxUnsigned(0, p.Property)
			if p.Index != nil {
				e.ctxUnsigned(1, *p.Index)
			}
		}
		e.closing(1)
	}
	data, err := c.request(ctx, dst, serviceReadPropertyMultiple, e.b)
	if err != nil {
		return nil, err
	}
	return decodeRPMAck(data)
}

func decodeRPMAck(data []byte) ([]PropertyResult, error) {
	d := &decoder{b: data}
	var out []PropertyResult
	for !d.done() {
		raw, err := d.expectContext(0)
		if err != nil || len(raw) != 4 {
			return nil, fmt.Errorf("%w: RPM object", ErrMalformed)
		}
		obj := decodeObjectID(beUint(raw))
		if err := d.expectOpening(1); err != nil {
			return nil, err
		}
		for !d.isContext(1, false, true) {
			r, rerr := decodeRPMResult(d, obj)
			if rerr != nil {
				return nil, rerr
			}
			out = append(out, r)
		}
		_, _ = d.header() // closing 1
	}
	return out, nil
}

// decodeRPMResult decodes one property of an RPM answer: its value, or the
// error the device gave for it.
func decodeRPMResult(d *decoder, obj ObjectID) (PropertyResult, error) {
	praw, err := d.expectContext(2)
	if err != nil {
		return PropertyResult{}, err
	}
	r := PropertyResult{Object: obj, Property: beUint(praw)}
	if d.isContext(3, false, false) {
		iraw, ierr := d.expectContext(3)
		if ierr != nil {
			return r, ierr
		}
		idx := beUint(iraw)
		r.Index = &idx
	}
	switch {
	case d.isContext(4, true, false):
		_, _ = d.header()
		r.Value, err = d.valuesUntilClosing(4)
		return r, err
	case d.isContext(5, true, false):
		_, _ = d.header()
		cls, err1 := d.appValue()
		code, err2 := d.appValue()
		if err1 != nil || err2 != nil {
			return r, fmt.Errorf("%w: RPM error", ErrMalformed)
		}
		ce, _ := cls.(Enumerated)
		co, _ := code.(Enumerated)
		r.Err = &Error{Class: uint32(ce), Code: uint32(co)}
		return r, d.expectClosing(5)
	}
	return r, fmt.Errorf("%w: RPM result", ErrMalformed)
}

// ObjectList reads a device's object list: in one piece when the answer
// fits or the device can segment it, else element by element.
func (c *Client) ObjectList(ctx context.Context, dev Device) ([]ObjectID, error) {
	devObj := ObjectID{Type: ObjectDevice, Instance: dev.Instance}
	v, err := c.ReadProperty(ctx, dev.Addr, devObj, PropObjectList, nil)
	if err == nil {
		if list, ok := objectIDs(v); ok {
			return list, nil
		}
		return nil, fmt.Errorf("BACnet: device %d object-list is not a list of objects", dev.Instance)
	}
	if !IsTooBig(err) {
		return nil, err
	}
	zero := uint32(0)
	nv, err := c.ReadProperty(ctx, dev.Addr, devObj, PropObjectList, &zero)
	if err != nil {
		return nil, err
	}
	n, ok := nv.(uint64)
	if !ok {
		return nil, fmt.Errorf("BACnet: device %d object-list length is %T", dev.Instance, nv)
	}
	out := make([]ObjectID, 0, n)
	for i := uint32(1); uint64(i) <= n; i++ {
		idx := i
		ov, err := c.ReadProperty(ctx, dev.Addr, devObj, PropObjectList, &idx)
		if err != nil {
			return nil, fmt.Errorf("object-list[%d]: %w", i, err)
		}
		oid, ok := ov.(ObjectID)
		if !ok {
			return nil, fmt.Errorf("BACnet: object-list[%d] is %T", i, ov)
		}
		out = append(out, oid)
	}
	return out, nil
}

func objectIDs(v interface{}) ([]ObjectID, bool) {
	switch x := v.(type) {
	case ObjectID:
		return []ObjectID{x}, true
	case []interface{}:
		out := make([]ObjectID, 0, len(x))
		for _, e := range x {
			o, ok := e.(ObjectID)
			if !ok {
				return nil, false
			}
			out = append(out, o)
		}
		return out, true
	case nil:
		return nil, true
	}
	return nil, false
}

// ---------------------------------------------------------------------------
// Change of value
// ---------------------------------------------------------------------------

// COVNotification is a change of value a device reported.
type COVNotification struct {
	ProcessID     uint32
	Device        uint32
	Object        ObjectID
	TimeRemaining uint32
	Values        map[uint32]interface{}
}

// OnCOV sets the function that receives change-of-value notifications.
func (c *Client) OnCOV(f func(COVNotification)) {
	c.covMu.Lock()
	c.onCOV = f
	c.covMu.Unlock()
}

func (c *Client) deliverCOV(b []byte) {
	n, err := decodeCOV(b)
	if err != nil {
		return
	}
	c.covMu.RLock()
	f := c.onCOV
	c.covMu.RUnlock()
	if f != nil {
		f(n)
	}
}

func decodeCOV(b []byte) (COVNotification, error) {
	var n COVNotification
	d := &decoder{b: b}
	p, err := d.expectContext(0)
	if err != nil {
		return n, err
	}
	n.ProcessID = beUint(p)
	dev, err := d.expectContext(1)
	if err != nil || len(dev) != 4 {
		return n, ErrMalformed
	}
	n.Device = decodeObjectID(beUint(dev)).Instance
	obj, err := d.expectContext(2)
	if err != nil || len(obj) != 4 {
		return n, ErrMalformed
	}
	n.Object = decodeObjectID(beUint(obj))
	tr, err := d.expectContext(3)
	if err != nil {
		return n, err
	}
	n.TimeRemaining = beUint(tr)
	if err := d.expectOpening(4); err != nil {
		return n, err
	}
	n.Values = map[uint32]interface{}{}
	for !d.isContext(4, false, true) {
		pid, v, verr := decodeCOVValue(d)
		if verr != nil {
			return n, verr
		}
		n.Values[pid] = v
	}
	return n, nil
}

// decodeCOVValue decodes one BACnetPropertyValue of a notification.
func decodeCOVValue(d *decoder) (uint32, interface{}, error) {
	pid, err := d.expectContext(0)
	if err != nil {
		return 0, nil, err
	}
	if d.isContext(1, false, false) {
		if _, err = d.expectContext(1); err != nil {
			return 0, nil, err
		}
	}
	if err = d.expectOpening(2); err != nil {
		return 0, nil, err
	}
	v, err := d.valuesUntilClosing(2)
	if err != nil {
		return 0, nil, err
	}
	if d.isContext(3, false, false) {
		if _, err = d.expectContext(3); err != nil {
			return 0, nil, err
		}
	}
	return beUint(pid), v, nil
}

// SubscribeCOV asks a device to report changes of an object for lifetime
// (unconfirmed notifications). Lifetime 0 cancels the subscription.
func (c *Client) SubscribeCOV(ctx context.Context, dst Address, processID uint32, obj ObjectID, lifetime time.Duration) error {
	e := &encoder{}
	e.ctxUnsigned(0, processID)
	e.ctxObjectID(1, obj)
	if lifetime > 0 {
		e.ctxBoolean(2, false)
		e.ctxUnsigned(3, uint32(lifetime/time.Second))
	}
	_, err := c.request(ctx, dst, serviceSubscribeCOV, e.b)
	return err
}

// ---------------------------------------------------------------------------
// Reading many points
// ---------------------------------------------------------------------------

// requestSize is the encoded size of one object's part of an RPM request.
func requestSize(r ReadRequest) int {
	n := 5 + 2 // object identifier, opening and closing tags
	for _, p := range r.Properties {
		n += 1 + len(unsignedBytes(p.Property))
		if p.Index != nil {
			n += 1 + len(unsignedBytes(*p.Index))
		}
	}
	return n
}

// ReadMany reads every property asked of a device in as few requests as it
// allows: ReadPropertyMultiple in batches that fit the device's maximum
// APDU, halved when an answer does not fit, and ReadProperty one by one for
// a device that has no ReadPropertyMultiple (rpm false, or found out here:
// the returned rpm says which to use next time).
func (c *Client) ReadMany(ctx context.Context, dev Device, reqs []ReadRequest, rpm bool) ([]PropertyResult, bool, error) {
	if !rpm {
		return c.readOneByOne(ctx, dev, reqs), false, nil
	}
	limit := int(dev.MaxAPDU)
	if limit <= 0 || limit > 1476 {
		limit = 1476
	}
	limit -= 8 // the confirmed request header
	var out []PropertyResult
	var batch []ReadRequest
	size := 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		res, err := c.readBatch(ctx, dev, batch)
		batch, size = nil, 0
		if err != nil {
			return err
		}
		out = append(out, res...)
		return nil
	}
	for _, r := range reqs {
		n := requestSize(r)
		if size+n > limit {
			if err := flush(); err != nil {
				if IsUnsupported(err) {
					return c.readOneByOne(ctx, dev, reqs), false, nil
				}
				return out, true, err
			}
		}
		batch = append(batch, r)
		size += n
	}
	if err := flush(); err != nil {
		if IsUnsupported(err) {
			return c.readOneByOne(ctx, dev, reqs), false, nil
		}
		return out, true, err
	}
	return out, true, nil
}

// readBatch reads one RPM batch, splitting it while the answer is too big.
func (c *Client) readBatch(ctx context.Context, dev Device, batch []ReadRequest) ([]PropertyResult, error) {
	res, err := c.ReadPropertyMultiple(ctx, dev.Addr, batch)
	if err == nil || !IsTooBig(err) {
		return res, err
	}
	if len(batch) == 1 {
		if len(batch[0].Properties) == 1 {
			return c.readOneByOne(ctx, dev, batch), nil
		}
		var out []PropertyResult
		for _, p := range batch[0].Properties {
			r, perr := c.readBatch(ctx, dev, []ReadRequest{{Object: batch[0].Object, Properties: []PropertyRef{p}}})
			if perr != nil {
				return out, perr
			}
			out = append(out, r...)
		}
		return out, nil
	}
	half := len(batch) / 2
	a, err := c.readBatch(ctx, dev, batch[:half])
	if err != nil {
		return a, err
	}
	b, err := c.readBatch(ctx, dev, batch[half:])
	return append(a, b...), err
}

func (c *Client) readOneByOne(ctx context.Context, dev Device, reqs []ReadRequest) []PropertyResult {
	var out []PropertyResult
	for _, r := range reqs {
		for _, p := range r.Properties {
			v, err := c.ReadProperty(ctx, dev.Addr, r.Object, p.Property, p.Index)
			out = append(out, PropertyResult{Object: r.Object, Property: p.Property, Index: p.Index, Value: v, Err: err})
		}
	}
	return out
}
