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
	// client that discovers by broadcast must own that port on the host. With
	// an IP address the client is only on the interface that has it.
	LocalAddr string
	// BroadcastAddr is where a Who-Is is broadcast, "192.168.1.255:47808"
	// for instance. Empty: the broadcast address of every IPv4 interface, or
	// of the one LocalAddr names.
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
	Logf    func(format string, args ...interface{})
}

const (
	// inFlight is how many devices can be asked at once: more answers than
	// that would not fit the socket's buffer. A device that has not answered
	// for slotTime does not count any more: the silent ones do not hold back
	// the others.
	inFlight = 64
	slotTime = time.Second
	// bbmdRetry is how soon a BBMD that did not take the registration is asked
	// again.
	bbmdRetry = 15 * time.Second
	// iamTime is how long after a Who-Is a device can still be answering it.
	iamTime = 10 * time.Second
)

// Device is a device that answered a Who-Is.
type Device struct {
	Instance     uint32
	Addr         Address
	MaxAPDU      uint32
	Segmentation uint32 // 0 both, 1 transmit, 2 receive, 3 none
	VendorID     uint32
}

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
	CodeInvalidIndex   = 42 // invalid-array-index
	CodeNoSubscription = 43 // cov-subscription-failed: of that object
	CodeNotArray       = 50 // property-is-not-an-array
)

// IsMissing reports whether the device says that it has no such object,
// property or array element: asking again will not help.
func IsMissing(err error) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	switch e.Code {
	case CodeUnknownObject, CodeUnknownProp, CodeInvalidIndex, CodeNotArray:
		return true
	}
	return false
}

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
	return errors.As(err, &e) && e.Class == ErrorClassServices && e.Code != CodeNoSubscription
}

// ErrTimeout: no answer.
var ErrTimeout = errors.New("BACnet: no answer from the device")

// Client is a BACnet/IP client on one UDP port.
type Client struct {
	cfg       Config
	conn      *net.UDPConn
	extra     []*net.UDPConn // where broadcasts arrive, when conn is on one address
	broadcast []*net.UDPAddr
	bbmd      *net.UDPAddr

	mu    sync.Mutex
	nodes map[string]*node // by address
	slots chan struct{}

	whoisMu  sync.Mutex
	iamSinks map[chan Device]struct{}
	onIAm    func(dev Device, asked bool)
	lastAsk  time.Time // when somebody last asked who is there

	covMu sync.RWMutex
	onCOV func(COVNotification)

	eventHooks

	bbmdResult chan int
	bbmdFirst  chan struct{} // closed when the first registration has an outcome
	bbmdErr    error         // of the last registration; under mu
	closed     chan struct{}
	closing    sync.Once
	wg         sync.WaitGroup
}

// node is a device the client speaks with. It is asked one thing at a time:
// small controllers, and the routers in front of them, drop what comes while
// they are busy.
type node struct {
	turn     chan struct{}
	lastID   byte
	pending  *transaction
	multiple int // what it makes of ReadPropertyMultiple
}

type transaction struct {
	id       byte
	segments []byte
	nextSeq  byte
	arriving chan struct{} // a segment of the answer has arrived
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
		nodes:      map[string]*node{},
		slots:      make(chan struct{}, inFlight),
		iamSinks:   map[chan Device]struct{}{},
		bbmdResult: make(chan int, 1),
		bbmdFirst:  make(chan struct{}),
		closed:     make(chan struct{}),
	}
	c.broadcast = interfaceBroadcasts(laddr.IP)
	if cfg.BroadcastAddr != "" {
		b, err := ParseAddress(cfg.BroadcastAddr)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		c.broadcast = []*net.UDPAddr{b.IP}
	}
	if cfg.BBMD != "" {
		b, err := ParseAddress(cfg.BBMD)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		c.bbmd = b.IP
	}
	// A socket on one address does not get what is sent to the broadcast one,
	// and that is where devices announce themselves.
	if laddr.IP != nil && !laddr.IP.IsUnspecified() {
		port := c.LocalAddr().Port
		for _, b := range c.broadcast {
			extra, err := net.ListenUDP("udp4", &net.UDPAddr{IP: b.IP, Port: port})
			if err != nil {
				cfg.Logf("BACnet: the broadcasts to %s are not received: %v", b.IP, err)
				continue
			}
			c.extra = append(c.extra, extra)
		}
	}
	for _, conn := range append([]*net.UDPConn{conn}, c.extra...) {
		c.wg.Go(func() { c.receive(conn) })
	}
	if c.bbmd != nil {
		c.wg.Go(c.keepRegistered)
	}
	return c, nil
}

// LocalAddr is the bound address.
func (c *Client) LocalAddr() *net.UDPAddr { return c.conn.LocalAddr().(*net.UDPAddr) }

// Close stops the client; requests in flight fail.
func (c *Client) Close() error {
	var err error
	c.closing.Do(func() {
		close(c.closed)
		err = c.conn.Close()
		for _, e := range c.extra {
			_ = e.Close()
		}
	})
	c.wg.Wait()
	return err
}

// interfaceBroadcasts is the directed broadcast of every up IPv4 interface
// that has one, on the BACnet port: only of the interface with the address
// local, when that is one.
func interfaceBroadcasts(local net.IP) []*net.UDPAddr {
	every := local == nil || local.IsUnspecified()
	var out []*net.UDPAddr
	ifs, _ := net.Interfaces()
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil || (!every && !ipn.IP.Equal(local)) {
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
	if len(out) == 0 && every {
		out = append(out, &net.UDPAddr{IP: net.IPv4bcast, Port: DefaultPort})
	}
	return out
}

// keepRegistered registers with the BBMD, renews before the TTL runs out, and
// tries again soon when the BBMD does not take it.
func (c *Client) keepRegistered() {
	first := sync.OnceFunc(func() { close(c.bbmdFirst) })
	for {
		err := c.register()
		c.mu.Lock()
		news := err != nil && (c.bbmdErr == nil || c.bbmdErr.Error() != err.Error())
		c.bbmdErr = err
		c.mu.Unlock()
		first()
		wait := c.cfg.BBMDTTL / 2
		if err != nil {
			wait = min(wait, bbmdRetry)
		}
		if news {
			c.cfg.Logf("%v; again in %s", err, wait)
		}
		select {
		case <-time.After(wait):
		case code := <-c.bbmdResult:
			// It refused a broadcast: it has restarted, and forgotten us. Not
			// at once, should it refuse this too.
			if code != 0 {
				c.cfg.Logf("BACnet: the BBMD %s has lost the registration (result 0x%02x)", c.bbmd, code)
			}
			select {
			case <-time.After(time.Second):
			case <-c.closed:
				return
			}
		case <-c.closed:
			return
		}
	}
}

// register asks the BBMD once to take the client as a foreign device.
func (c *Client) register() error {
	select {
	case <-c.bbmdResult: // of something before
	default:
	}
	ttl := uint16(c.cfg.BBMDTTL / time.Second)
	if _, err := c.conn.WriteToUDP([]byte{bvlcType, bvlcRegisterForeignDevice, 0, 6, byte(ttl >> 8), byte(ttl)}, c.bbmd); err != nil {
		return fmt.Errorf("BACnet: registering with the BBMD %s: %w", c.bbmd, err)
	}
	select {
	case code := <-c.bbmdResult:
		if code != 0 {
			return fmt.Errorf("BACnet: the BBMD %s refuses this client as a foreign device (result 0x%02x): allow it in the BBMD's settings", c.bbmd, code)
		}
		return nil
	case <-time.After(c.cfg.Timeout):
		return fmt.Errorf("BACnet: the BBMD %s does not answer the registration", c.bbmd)
	case <-c.closed:
		return net.ErrClosed
	}
}

// registered waits for the first registration with the BBMD and says how the
// last one went; nil without a BBMD.
func (c *Client) registered(ctx context.Context) error {
	if c.bbmd == nil {
		return nil
	}
	select {
	case <-c.bbmdFirst:
	case <-ctx.Done():
		return ctx.Err()
	case <-c.closed:
		return net.ErrClosed
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bbmdErr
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
func (c *Client) broadcastAPDU(ctx context.Context, apdu []byte) error {
	n := npdu(globalNetwork, nil, false, apdu)
	if c.bbmd != nil {
		if err := c.registered(ctx); err != nil {
			return err
		}
		return c.sendTo(c.bbmd, bvlcDistributeBroadcast, n)
	}
	first := errors.New("BACnet: no interface to broadcast on: write the addresses of the devices in discovery_targets")
	sent := false
	for i, b := range c.broadcast {
		err := c.sendTo(b, bvlcOriginalBroadcastNPDU, n)
		sent = sent || err == nil
		if i == 0 {
			first = err
		}
	}
	if sent {
		return nil
	}
	return first
}

func (c *Client) receive(conn *net.UDPConn) {
	buf := make([]byte, 2048)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-c.closed:
				return
			default:
			}
			c.cfg.Logf("BACnet: receiving: %v", err)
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
				hook, asked := c.onIAm, time.Since(c.lastAsk) < iamTime
				c.whoisMu.Unlock()
				if hook != nil {
					hook(d, asked)
				}
			}
		case serviceWhoIs:
			c.asked()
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

func (c *Client) answer(src Address, a apdu) {
	c.mu.Lock()
	n := c.nodes[src.String()]
	if n == nil || n.pending == nil || n.pending.id != a.invokeID {
		c.mu.Unlock()
		return
	}
	t := n.pending
	var r result
	switch a.kind {
	case pduComplexACK:
		r.data = a.data
		if !a.segmented {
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
		r.data = t.segments
		if len(t.segments) > 4<<20 {
			r = result{err: errors.New("BACnet: segmented answer over 4 MB")}
			break
		}
		if a.more {
			c.mu.Unlock()
			select {
			case t.arriving <- struct{}{}:
			default:
			}
			_ = c.send(src, false, segmentACK(a.invokeID, a.seq, false))
			return
		}
	case pduError:
		r.err = &Error{Class: a.errClass, Code: a.errCode}
	case pduReject:
		r.err = &RejectError{Reason: a.reason}
	case pduAbort:
		r.err = &AbortError{Reason: a.reason}
	}
	n.pending = nil
	c.mu.Unlock()
	if a.segmented {
		_ = c.send(src, false, segmentACK(a.invokeID, a.seq, false))
	}
	t.done <- r
}

// request sends a confirmed request and waits for its answer, sending it
// again on silence.
func (c *Client) request(ctx context.Context, dst Address, service byte, params []byte) ([]byte, error) {
	return c.ask(ctx, dst, service, params, c.cfg.Retries)
}

func (c *Client) ask(ctx context.Context, dst Address, service byte, params []byte, retries int) ([]byte, error) {
	if dst.IP == nil {
		return nil, errors.New("BACnet: no address")
	}
	n := c.node(dst)
	if err := c.enter(ctx, n.turn); err != nil {
		return nil, err
	}
	defer func() { <-n.turn }()
	if err := c.enter(ctx, c.slots); err != nil {
		return nil, err
	}
	leave := sync.OnceFunc(func() { <-c.slots })
	defer leave()
	defer time.AfterFunc(slotTime, leave).Stop()

	t := &transaction{arriving: make(chan struct{}, 1), done: make(chan result, 1)}
	c.mu.Lock()
	n.lastID++
	t.id, n.pending = n.lastID, t
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		n.pending = nil
		c.mu.Unlock()
	}()

	pdu := append(confirmedHeader(t.id, service), params...)
	timer := time.NewTimer(c.cfg.Timeout)
	defer timer.Stop()
	for attempt := 0; attempt <= retries; attempt++ {
		if err := c.send(dst, true, pdu); err != nil {
			return nil, err
		}
		timer.Reset(c.cfg.Timeout)
		for waiting := true; waiting; {
			select {
			case r := <-t.done:
				return r.data, r.err
			case <-t.arriving:
				timer.Reset(c.cfg.Timeout)
				attempt = retries // what has begun to arrive is not asked again
			case <-timer.C:
				waiting = false
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-c.closed:
				return nil, net.ErrClosed
			}
		}
	}
	return nil, ErrTimeout
}

// enter waits for a place in a queue.
func (c *Client) enter(ctx context.Context, queue chan<- struct{}) error {
	select {
	case queue <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-c.closed:
		return net.ErrClosed
	}
}

func (c *Client) node(a Address) *node {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := a.String()
	n := c.nodes[key]
	if n == nil {
		n = &node{turn: make(chan struct{}, 1)}
		c.nodes[key] = n
	}
	return n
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

// OnIAm sets the function that hears every device that announces itself. asked
// is false when nobody has asked who is there: the device has just started.
func (c *Client) OnIAm(f func(dev Device, asked bool)) {
	c.whoisMu.Lock()
	c.onIAm = f
	c.whoisMu.Unlock()
}

func (c *Client) asked() {
	c.whoisMu.Lock()
	c.lastAsk = time.Now()
	c.whoisMu.Unlock()
}

// WhoIs asks devices in the instance range [low, high] (low < 0: all) to
// announce themselves and collects the answers for wait. The question is
// broadcast, and also sent to each of targets directly, for it and for the
// networks behind it: a device in another subnet is reached that way.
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

	c.asked()
	apdu := whoIsAPDU(low, high)
	sendErr := c.broadcastAPDU(ctx, apdu)
	for _, t := range targets {
		if t.Net == 0 {
			t.Net = globalNetwork
		}
		if err := c.send(t, false, apdu); err == nil {
			sendErr = nil
		}
	}
	if sendErr != nil {
		return nil, sendErr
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
			if other, twice := found[d.Instance]; twice && other.Addr.String() != d.Addr.String() {
				c.cfg.Logf("BACnet: two devices say they are number %d, %s and %s: change the instance number of one", d.Instance, other.Addr, d.Addr)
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

// maxObjects bounds what a device can say its object list holds.
const maxObjects = 100000

// ObjectList reads a device's object list: in one piece when the answer
// fits or the device can segment it, else by its elements.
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
	if !ok || n > maxObjects {
		return nil, fmt.Errorf("BACnet: device %d says its object-list is %v long", dev.Instance, nv)
	}
	refs := make([]PointRef, n)
	for i := range refs {
		idx := uint32(i + 1)
		refs[i] = PointRef{Object: devObj, Property: PropObjectList, Index: &idx}
	}
	res, err := c.Read(ctx, dev, NewPlan(dev, refs))
	if err != nil {
		return nil, err
	}
	out := make([]ObjectID, 0, n)
	for i := range res {
		oid, ok := res[i].Value.(ObjectID)
		if !ok {
			return nil, fmt.Errorf("BACnet: object-list[%d] of device %d is %v (%v)", i+1, dev.Instance, res[i].Value, res[i].Err)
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
