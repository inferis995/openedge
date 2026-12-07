package iec104

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

// Update is one information object received in the monitor direction.
type Update struct {
	Type     TypeID
	COT      COT
	CA       uint16
	Object   InfoObject
	Received time.Time
}

// ErrNotConnected is returned by requests while no session is started.
var ErrNotConnected = errors.New("no IEC 104 connection to the station")

// Client is a controlling station (master) talking to one controlled
// station, reachable at one or two addresses of a redundancy group: one
// connection is started (STARTDT) at a time, the other address takes over
// when it fails, and every (re)connection is followed by a general
// interrogation, so nothing is missed across the switch.
type Client struct {
	cfg GatewayConfig

	// OnUpdate receives every monitored object (spontaneous, interrogated,
	// periodic, return information), in order, on a goroutine of its own:
	// a slow consumer (a broker that is away) never stalls the link, whose
	// TESTFR and acknowledgements must go on.
	OnUpdate func(*Update)
	// OnState is told when a connection is started (up, its address) and
	// when it is lost.
	OnState func(up bool, addr string, err error)
	// Logf logs; nil is quiet.
	Logf func(format string, args ...interface{})
	// Dial opens the TCP connection (tests replace it).
	Dial func(ctx context.Context, addr string) (net.Conn, error)

	mu      sync.Mutex
	sess    *session
	giAgain chan struct{}
	queue   chan *Update
}

// queueLen is the objects waiting for OnUpdate before the reading
// goroutine waits too.
const queueLen = 65536

// NewClient builds a client; Run connects it.
func NewClient(cfg *GatewayConfig) *Client {
	c := &Client{cfg: *cfg, giAgain: make(chan struct{}, 1), queue: make(chan *Update, queueLen)}
	c.Dial = func(ctx context.Context, addr string) (net.Conn, error) {
		d := net.Dialer{Timeout: c.cfg.T0, KeepAlive: 30 * time.Second}
		return d.DialContext(ctx, "tcp", addr)
	}
	return c
}

func (c *Client) logf(format string, args ...interface{}) {
	if c.Logf != nil {
		c.Logf(format, args...)
	}
}

// Connected says whether a session is started, and to which address.
func (c *Client) Connected() (bool, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sess == nil {
		return false, ""
	}
	return true, c.sess.addr
}

// Run keeps a session up until ctx ends: it connects to the first address
// that answers, starts data transfer, interrogates, and goes to the other
// address when the connection fails.
func (c *Client) Run(ctx context.Context) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case u := <-c.queue:
				if c.OnUpdate != nil {
					c.OnUpdate(u)
				}
			}
		}
	}()
	addrs := c.cfg.Addresses()
	backoff := time.Second
	next := 0
	for ctx.Err() == nil {
		addr := addrs[next%len(addrs)]
		start := time.Now()
		err := c.runSession(ctx, addr)
		if ctx.Err() != nil {
			return
		}
		if c.OnState != nil {
			c.OnState(false, addr, err)
		}
		c.logf("connection to %s: %v", addr, err)
		next++ // the other address of the group first
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		if next%len(addrs) == 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
		}
	}
}

// Interrogate runs a general (station) interrogation and waits for its
// termination: the station's whole image arrives through OnUpdate, with
// cause "interrogated".
func (c *Client) Interrogate(ctx context.Context) error {
	return c.activate(ctx, CIcNa1, 0, QOIStation, true)
}

// CounterInterrogate reads every integrated total (RQT general, no freeze).
func (c *Client) CounterInterrogate(ctx context.Context) error {
	return c.activate(ctx, CCiNa1, 0, QCCGeneral, true)
}

// ClockSync sets the station's clock.
func (c *Client) ClockSync(ctx context.Context, t time.Time) error {
	s := c.current()
	if s == nil {
		return ErrNotConnected
	}
	a := &ASDU{Type: CCsNa1, COT: CotAct, Originator: c.cfg.Originator, CA: c.cfg.CommonAddress,
		Objects: []InfoObject{{IOA: 0, Time: t}}}
	_, err := s.request(ctx, a, false, c.cfg.CommandTimeout)
	return err
}

func (c *Client) activate(ctx context.Context, t TypeID, ioa uint32, qual byte, term bool) error {
	s := c.current()
	if s == nil {
		return ErrNotConnected
	}
	a := &ASDU{Type: t, COT: CotAct, Originator: c.cfg.Originator, CA: c.cfg.CommonAddress,
		Objects: []InfoObject{{IOA: ioa, Quality: qual}}}
	timeout := c.cfg.CommandTimeout
	if t == CIcNa1 || t == CCiNa1 {
		timeout = 2 * time.Minute // a large station takes a while to send its image
	}
	_, err := s.request(ctx, a, term, timeout)
	return err
}

// CommandResult says how far a command went.
type CommandResult struct {
	Selected   bool // the select was confirmed
	Confirmed  bool // the execute was confirmed (positive ACT_CON)
	Terminated bool // the station sent ACT_TERM
}

// Command sends a command (C_SC_NA_1, C_DC_NA_1, C_SE_NA_1/NB_1/NC_1) to
// ca/ioa. With sbo it selects first (S/E = 1) and executes only when the
// select is confirmed; every step waits for its activation confirmation,
// a negative one is an error. The termination (ACT_TERM) is waited for but
// not every station sends one: its absence is reported, not an error.
func (c *Client) Command(ctx context.Context, t TypeID, ca uint16, ioa uint32, value float64, sbo bool) (CommandResult, error) {
	var res CommandResult
	s := c.current()
	if s == nil {
		return res, ErrNotConnected
	}
	if ca == 0 {
		ca = c.cfg.CommonAddress
	}
	mk := func(sel bool) *ASDU {
		var q byte
		if sel {
			q = SelectBit
		}
		return &ASDU{Type: t, COT: CotAct, Originator: c.cfg.Originator, CA: ca,
			Objects: []InfoObject{{IOA: ioa, Value: value, Quality: q}}}
	}
	if sbo {
		if _, err := s.request(ctx, mk(true), false, c.cfg.CommandTimeout); err != nil {
			return res, fmt.Errorf("select: %w", err)
		}
		res.Selected = true
	}
	got, err := s.request(ctx, mk(false), true, c.cfg.CommandTimeout)
	if err != nil {
		if got.confirmed {
			res.Confirmed = true
			if errors.Is(err, errNoTermination) {
				return res, nil
			}
		}
		return res, fmt.Errorf("execute: %w", err)
	}
	res.Confirmed, res.Terminated = true, true
	return res, nil
}

func (c *Client) current() *session {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sess
}

// GIRequested is signaled when the station announces it (re)initialized
// (M_EI_NA_1): the driver interrogates again.
func (c *Client) GIRequested() <-chan struct{} { return c.giAgain }

// ---------------------------------------------------------------------------
// session: one TCP connection
// ---------------------------------------------------------------------------

type waitKey struct {
	t   TypeID
	ca  uint16
	ioa uint32
}

type session struct {
	c    *Client
	conn net.Conn
	addr string

	wmu      sync.Mutex // writes and the send state
	cond     *sync.Cond
	vs, va   uint16      // next N(S); oldest unacknowledged
	sentAt   []time.Time // send time of each unacknowledged I-frame
	vr       uint16      // next N(R) expected
	unacked  int         // I-frames received, not yet acknowledged
	firstUn  time.Time   // when the oldest of them arrived
	lastRx   time.Time
	uPending byte // a U act awaiting its con
	uSentAt  time.Time
	started  chan struct{}
	closed   chan struct{}
	err      error
	once     sync.Once

	wmuWait sync.Mutex
	waiters map[waitKey][]chan *ASDU
}

func (c *Client) runSession(ctx context.Context, addr string) error {
	conn, err := c.Dial(ctx, addr)
	if err != nil {
		return err
	}
	s := &session{c: c, conn: conn, addr: addr, lastRx: time.Now(), started: make(chan struct{}),
		closed: make(chan struct{}), waiters: map[waitKey][]chan *ASDU{}}
	s.cond = sync.NewCond(&s.wmu)
	go s.timers()
	go func() {
		select {
		case <-ctx.Done():
			s.close(ctx.Err())
		case <-s.closed:
		}
	}()
	readErr := make(chan error, 1)
	go func() { readErr <- s.readLoop() }()

	if err := s.sendU(UStartDTAct); err != nil {
		s.close(err)
		return err
	}
	select {
	case <-s.started:
	case <-s.closed:
		<-readErr
		return s.err
	case <-time.After(c.cfg.T1):
		s.close(errors.New("no STARTDT confirmation within t1"))
		<-readErr
		return s.err
	}
	c.mu.Lock()
	c.sess = s
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.sess == s {
			c.sess = nil
		}
		c.mu.Unlock()
	}()
	if c.OnState != nil {
		c.OnState(true, addr, nil)
	}
	c.logf("data transfer started with %s", addr)
	// The station's image, now: whatever happened while no connection
	// was started (another address, a restart) is in it.
	select {
	case c.giAgain <- struct{}{}:
	default:
	}
	<-readErr
	return s.err
}

func (s *session) close(err error) {
	s.once.Do(func() {
		s.err = err
		close(s.closed)
		_ = s.conn.Close()
		// Wake senders waiting for the window; close may run under wmu
		// (a failed write), so not here.
		go func() {
			s.wmu.Lock()
			s.cond.Broadcast()
			s.wmu.Unlock()
		}()
	})
}

func (s *session) write(b []byte) error {
	_ = s.conn.SetWriteDeadline(time.Now().Add(s.c.cfg.T1))
	_, err := s.conn.Write(b)
	if err != nil {
		s.close(err)
	}
	return err
}

func (s *session) sendU(fn byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if fn == UStartDTAct || fn == UTestFRAct || fn == UStopDTAct {
		s.uPending, s.uSentAt = fn, time.Now()
	}
	return s.write(EncodeU(fn))
}

// sendI sends an ASDU when the window (k) allows it.
func (s *session) sendI(asdu []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	for seqDiff(s.vs, s.va) >= s.c.cfg.K {
		select {
		case <-s.closed:
			return s.err
		default:
		}
		s.cond.Wait()
	}
	select {
	case <-s.closed:
		return s.err
	default:
	}
	b, err := EncodeI(s.vs, s.vr, asdu)
	if err != nil {
		return err
	}
	if err := s.write(b); err != nil {
		return err
	}
	s.vs = (s.vs + 1) & seqMask
	s.sentAt = append(s.sentAt, time.Now())
	s.unacked = 0 // an I-frame acknowledges what we received
	return nil
}

// ack takes the peer's N(R).
func (s *session) ack(nr uint16) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	n := seqDiff(nr, s.va)
	if n > seqDiff(s.vs, s.va) {
		return fmt.Errorf("N(R) %d acknowledges frames never sent (V(A) %d, V(S) %d)", nr, s.va, s.vs)
	}
	if n > 0 {
		s.sentAt = s.sentAt[n:]
		s.va = nr
		s.cond.Broadcast()
	}
	return nil
}

func (s *session) readLoop() error {
	for {
		apci, body, err := ReadAPDU(s.conn)
		if err != nil {
			s.close(err)
			return err
		}
		now := time.Now()
		s.wmu.Lock()
		s.lastRx = now
		s.wmu.Unlock()
		switch apci.Kind {
		case FrameU:
			switch apci.UFunc {
			case UTestFRAct:
				s.wmu.Lock()
				err = s.write(EncodeU(UTestFRCon))
				s.wmu.Unlock()
			case UStartDTCon, UTestFRCon, UStopDTCon:
				s.wmu.Lock()
				if s.uPending != 0 {
					s.uPending = 0
				}
				s.wmu.Unlock()
				if apci.UFunc == UStartDTCon {
					select {
					case <-s.started:
					default:
						close(s.started)
					}
				}
			default:
				err = fmt.Errorf("unexpected %s from the controlled station", UName(apci.UFunc))
			}
		case FrameS:
			err = s.ack(apci.RecvSeq)
		case FrameI:
			err = s.receiveI(apci, body, now)
		}
		if err != nil {
			s.close(err)
			return err
		}
	}
}

func (s *session) receiveI(apci APCI, body []byte, now time.Time) error {
	s.wmu.Lock()
	if apci.SendSeq != s.vr {
		s.wmu.Unlock()
		return fmt.Errorf("sequence error: N(S) %d, expected %d", apci.SendSeq, s.vr)
	}
	s.vr = (s.vr + 1) & seqMask
	if s.unacked == 0 {
		s.firstUn = now
	}
	s.unacked++
	var err error
	if s.unacked >= s.c.cfg.W {
		err = s.write(EncodeS(s.vr))
		s.unacked = 0
	}
	s.wmu.Unlock()
	if err != nil {
		return err
	}
	if err := s.ack(apci.RecvSeq); err != nil {
		return err
	}
	a, derr := DecodeASDU(body, s.c.cfg.Location)
	if derr != nil {
		// One ASDU the client does not read does not end the session.
		s.c.logf("%v", derr)
		if a == nil || len(a.Objects) == 0 {
			return nil
		}
	}
	s.dispatch(a, now)
	return nil
}

func (s *session) dispatch(a *ASDU, now time.Time) {
	switch {
	case a.Type == MEiNa1:
		s.c.logf("the station reports end of initialization (COI %d): interrogating again", firstQual(a))
		select {
		case s.c.giAgain <- struct{}{}:
		default:
		}
		return
	case a.Type.Monitor():
		for i := range a.Objects {
			select {
			case s.c.queue <- &Update{Type: a.Type, COT: a.COT, CA: a.CA, Object: a.Objects[i], Received: now}:
			case <-s.closed:
				return
			}
		}
		return
	}
	// Confirmations and terminations of what we activated, and the
	// station's refusals (unknown type, cause, address).
	for i := range a.Objects {
		k := waitKey{a.Type, a.CA, a.Objects[i].IOA}
		s.wmuWait.Lock()
		chans := s.waiters[k]
		s.wmuWait.Unlock()
		for _, ch := range chans {
			select {
			case ch <- a:
			default:
			}
		}
	}
}

func firstQual(a *ASDU) byte {
	if len(a.Objects) == 0 {
		return 0
	}
	return a.Objects[0].Quality
}

var errNoTermination = errors.New("confirmed, but the station sent no activation termination")

type reqResult struct{ confirmed bool }

// request sends an activation and waits for its confirmation, and with
// term for its termination too.
func (s *session) request(ctx context.Context, a *ASDU, term bool, timeout time.Duration) (reqResult, error) {
	var res reqResult
	b, err := EncodeASDU(a, s.c.cfg.Location)
	if err != nil {
		return res, err
	}
	k := waitKey{a.Type, a.CA, a.Objects[0].IOA}
	ch := make(chan *ASDU, 16)
	s.wmuWait.Lock()
	s.waiters[k] = append(s.waiters[k], ch)
	s.wmuWait.Unlock()
	defer func() {
		s.wmuWait.Lock()
		list := s.waiters[k]
		for i := range list {
			if list[i] == ch {
				s.waiters[k] = append(list[:i:i], list[i+1:]...)
				break
			}
		}
		if len(s.waiters[k]) == 0 {
			delete(s.waiters, k)
		}
		s.wmuWait.Unlock()
	}()
	if err := s.sendI(b); err != nil {
		return res, err
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		select {
		case <-ctx.Done():
			return res, ctx.Err()
		case <-s.closed:
			return res, fmt.Errorf("connection lost: %v", s.err)
		case <-deadline.C:
			if res.confirmed {
				return res, errNoTermination
			}
			return res, fmt.Errorf("no activation confirmation within %v", timeout)
		case r := <-ch:
			switch r.COT {
			case CotActCon:
				if r.Negative {
					return res, fmt.Errorf("the station refused it (negative activation confirmation)")
				}
				res.confirmed = true
				if !term {
					return res, nil
				}
			case CotActTerm:
				if res.confirmed || !term {
					return res, nil
				}
				// A termination without a confirmation: take it as both.
				res.confirmed = true
				return res, nil
			case CotDeactCon:
				return res, fmt.Errorf("deactivated by the station")
			case CotUnkType, CotUnkCOT, CotUnkCA, CotUnkIOA:
				return res, fmt.Errorf("the station answered %s", r.COT)
			}
		}
	}
}

// timers runs t1 (no acknowledgement), t2 (acknowledge what we received)
// and t3 (test an idle link).
func (s *session) timers() {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	cfg := &s.c.cfg
	for {
		select {
		case <-s.closed:
			return
		case <-tick.C:
		}
		now := time.Now()
		s.wmu.Lock()
		var err error
		switch {
		case len(s.sentAt) > 0 && now.Sub(s.sentAt[0]) > cfg.T1:
			err = fmt.Errorf("t1: an I-frame was not acknowledged within %v", cfg.T1)
		case s.uPending != 0 && now.Sub(s.uSentAt) > cfg.T1:
			err = fmt.Errorf("t1: %s not confirmed within %v", UName(s.uPending), cfg.T1)
		}
		if err == nil && s.unacked > 0 && now.Sub(s.firstUn) >= cfg.T2 {
			err = s.write(EncodeS(s.vr))
			s.unacked = 0
		}
		testNow := err == nil && s.uPending == 0 && now.Sub(s.lastRx) >= cfg.T3
		s.wmu.Unlock()
		if err != nil {
			s.close(err)
			return
		}
		if testNow {
			_ = s.sendU(UTestFRAct)
		}
	}
}
