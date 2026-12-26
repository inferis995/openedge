package iec104

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"sync"
	"time"
)

const (
	// firstPause and maxPause bound the wait before an address that failed is
	// tried again.
	firstPause = time.Second
	maxPause   = 15 * time.Second
	// silence is how long an interrogation can bring nothing before it is taken
	// as over: some stations do not say that they finished. longest is for one
	// that goes on all the same.
	silence = 30 * time.Second
	longest = 10 * time.Minute
	// farewell is how long a station has to confirm the end of the transfer.
	farewell = time.Second
)

// ErrNotConnected is what a request gets while no connection transfers data.
var ErrNotConnected = errors.New("not connected to the station")

// Handler takes what comes from the station. Take is called by one connection
// at a time, after its Started.
type Handler struct {
	// Started: data transfer has started with an address. ctx ends with the
	// connection.
	Started func(ctx context.Context, addr string)
	// Stopped: no connection transfers data, and why.
	Stopped func(err error)
	// Take takes an ASDU, false if nobody does: the station keeps it for the
	// next connection.
	Take func(a *ASDU) bool
	// Keep waits until what was taken is safe, false if it will not be. Only
	// then the station is told that it arrived, and forgets it.
	Keep func(ctx context.Context) bool
}

// Client is a controlling station and its connections with one controlled
// station: one for each address of the redundancy group (IEC 60870-5-104,
// clause 10). All are kept open and tested; data transfer is started on one of
// them, and goes to another when that one fails.
type Client struct {
	cfg     GatewayConfig
	h       Handler
	cancel  context.CancelFunc
	loops   sync.WaitGroup
	news    sync.Mutex // Started and Stopped are told in the order they happen
	silence time.Duration
	longest time.Duration

	mu     sync.Mutex
	open   []*link // connected, the oldest first
	active *link   // where data transfer is started, or being started
	failed map[string]error
	closed bool
}

// Start connects to the station and stays connected until Close.
func Start(cfg *GatewayConfig, h Handler) *Client {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Client{cfg: *cfg, h: h, silence: silence, longest: longest, cancel: cancel, failed: map[string]error{}}
	for i, addr := range cfg.Addresses {
		c.loops.Go(func() {
			select {
			case <-time.After(time.Duration(i) * time.Second): // the first address, if it answers, is the one used
				c.keep(ctx, addr)
			case <-ctx.Done():
			}
		})
	}
	return c
}

// Close ends the data transfer as the standard wants, so that the station
// keeps what it has not sent yet, and the connections.
func (c *Client) Close() {
	c.mu.Lock()
	c.closed = true
	l := c.active
	c.mu.Unlock()
	if l != nil {
		l.stop()
	}
	c.cancel()
	c.loops.Wait()
}

// keep keeps a connection with one address.
func (c *Client) keep(ctx context.Context, addr string) {
	for pause := firstPause; ; pause = min(pause*2, maxPause) {
		began := time.Now()
		refused, err := c.session(ctx, addr)
		if ctx.Err() != nil {
			return
		}
		c.gone(addr, refused, err)
		if time.Since(began) > time.Minute {
			pause = firstPause
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// gone takes note that an address does not answer. While data transfer goes
// from one connection to the other nobody is told that it stopped: unless there
// is no other, or the one it went to refused it.
func (c *Client) gone(addr string, refused bool, err error) {
	c.news.Lock()
	defer c.news.Unlock()
	c.mu.Lock()
	if last := c.failed[addr]; !c.closed && (last == nil || last.Error() != err.Error()) {
		log.Printf("connection to %s: %v", addr, err)
	}
	c.failed[addr] = err
	down := !c.closed && (len(c.open) == 0 || refused && !c.active.isStarted())
	c.mu.Unlock()
	if down {
		c.h.Stopped(fmt.Errorf("%s: %w", addr, err))
	}
}

// session is one connection, from its opening to its end. refused says that
// data transfer was wanted on it, and never started.
func (c *Client) session(ctx context.Context, addr string) (refused bool, err error) {
	d := net.Dialer{Timeout: c.cfg.T0, KeepAlive: 30 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false, err
	}
	l := newLink(ctx, c, conn, addr)
	c.mu.Lock()
	c.open = append(c.open, l)
	c.mu.Unlock()
	go l.watch()
	c.elect()
	l.end(l.read())
	c.mu.Lock()
	c.open = slices.DeleteFunc(c.open, func(o *link) bool { return o == l })
	if c.active == l {
		c.active, refused = nil, !l.started
	}
	c.mu.Unlock()
	c.elect()
	return refused, context.Cause(l.ctx)
}

// elect starts data transfer on one of the open connections, if it is not
// started on any.
func (c *Client) elect() {
	c.mu.Lock()
	var l *link
	if c.active == nil && len(c.open) > 0 && !c.closed {
		l = c.open[0]
		c.active = l
	}
	c.mu.Unlock()
	if l != nil {
		l.mu.Lock()
		defer l.mu.Unlock()
		_ = l.ask(UStartDTAct)
	}
}

// up tells that data transfer has started.
func (c *Client) up(l *link) {
	c.news.Lock()
	defer c.news.Unlock()
	c.mu.Lock()
	delete(c.failed, l.addr)
	c.mu.Unlock()
	log.Printf("data transfer started with %s", l.addr)
	c.h.Started(l.ctx, l.addr)
}

// Spare says what is wrong with the other connection of a redundancy group:
// nothing when it is ready to take over, or when there is no other.
func (c *Client) Spare() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, addr := range c.cfg.Addresses {
		isOpen := slices.ContainsFunc(c.open, func(l *link) bool { return l.addr == addr })
		if err := c.failed[addr]; err != nil && !isOpen && c.active != nil {
			return fmt.Sprintf("the other address of the station, %s, does not answer: %v", addr, err)
		}
	}
	return ""
}

// started is the connection that transfers data, nil when there is none.
func (c *Client) started() *link {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active.isStarted() {
		return nil
	}
	return c.active
}

// Interrogate asks a station for all its values (general interrogation) or,
// with counters, for its integrated totals, and waits until it has sent them.
// complete is false when the station never said that it finished.
func (c *Client) Interrogate(ctx context.Context, ca uint16, counters bool) (complete bool, err error) {
	o, t := InfoObject{Quality: QOIStation}, CIcNa1
	if counters {
		o, t = InfoObject{Quality: QCCGeneral}, CCiNa1
	}
	l := c.started()
	if l == nil {
		return false, ErrNotConnected
	}
	r, err := l.request(ctx, t, ca, &o)
	if err != nil {
		return false, err
	}
	defer l.forget(r)
	if err := r.confirmed(ctx, c.cfg.CommandTimeout); err != nil {
		return false, err
	}
	last := time.Now()
	for limit := last.Add(c.longest); ; {
		if t := l.lastInterrogated(); t.After(last) {
			last = t
		}
		wait := min(time.Until(last.Add(c.silence)), time.Until(limit))
		if wait <= 0 || ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err := r.terminated(ctx, wait); !errors.Is(err, errNoTermination) {
			return err == nil, err
		}
	}
}

// SyncClock sets a station's clock to the time of now.
func (c *Client) SyncClock(ctx context.Context, ca uint16) error {
	l := c.started()
	if l == nil {
		return ErrNotConnected
	}
	r, err := l.request(ctx, CCsNa1, ca, &InfoObject{Time: time.Now()})
	if err != nil {
		return err
	}
	defer l.forget(r)
	return r.confirmed(ctx, c.cfg.CommandTimeout)
}

// Send sends a command to a point and says, in words, how far the station went
// with it. With select-before-operate the point is selected first, and the
// command executed only when the station confirmed that.
//
// A command that was sent is never repeated, whatever becomes of its answer.
func (c *Client) Send(ctx context.Context, t TypeID, ca uint16, ioa uint32, value float64) (string, error) {
	l := c.started()
	if l == nil {
		return "", ErrNotConnected
	}
	done := ""
	if c.cfg.SBO && t != CBoNa1 { // a bitstring has no select
		r, err := l.request(ctx, t, ca, &InfoObject{IOA: ioa, Value: value, Quality: SelectBit})
		if err != nil {
			return "", err
		}
		err = r.confirmed(ctx, c.cfg.CommandTimeout)
		l.forget(r)
		if err != nil {
			return "", fmt.Errorf("the select was not accepted, nothing was executed: %w (a point that takes only direct commands wants select_before_operate off)", err)
		}
		done = "selected, "
	}
	r, err := l.request(ctx, t, ca, &InfoObject{IOA: ioa, Value: value})
	if err != nil {
		return "", err
	}
	defer l.forget(r)
	switch err := r.confirmed(ctx, c.cfg.CommandTimeout); {
	case errors.Is(err, errNoConfirmation), errors.Is(err, errLost):
		return "", fmt.Errorf("%w: the command was sent and may have been carried out", err)
	case err != nil && done == "":
		return "", fmt.Errorf("%w (a point that must be selected first wants select_before_operate on)", err)
	case err != nil:
		return "", err
	}
	switch err := r.terminated(ctx, c.cfg.CommandTimeout); {
	case errors.Is(err, errNoTermination):
		return done + "executed and confirmed by the station, that did not say when it ended", nil
	case errors.Is(err, errLost):
		return done + "executed and confirmed by the station; the connection was lost before it said that it ended", nil
	case err != nil:
		return "", err
	}
	return done + "executed, confirmed and terminated by the station", nil
}

var (
	errNoConfirmation = errors.New("the station does not confirm")
	errNoTermination  = errors.New("the station did not say that it finished")
	errLost           = errors.New("the connection was lost")
)

// request is something asked of the station, that waits for its answers.
type request struct {
	l       *link
	typ     TypeID
	ca      uint16
	ioa     uint32
	value   float64
	sel     bool
	answers chan *ASDU
}

// confirmed waits until the station accepts the request.
func (r *request) confirmed(ctx context.Context, timeout time.Duration) error {
	return r.await(ctx, timeout, CotActCon, errNoConfirmation)
}

// terminated waits until the station has done it.
func (r *request) terminated(ctx context.Context, timeout time.Duration) error {
	return r.await(ctx, timeout, CotActTerm, errNoTermination)
}

func (r *request) await(ctx context.Context, timeout time.Duration, cause COT, silent error) error {
	limit := time.NewTimer(timeout)
	defer limit.Stop()
	for {
		var a *ASDU
		select {
		case a = <-r.answers:
		case <-r.l.ctx.Done():
			select {
			case a = <-r.answers: // it came before the connection was lost
			default:
				return fmt.Errorf("%w (%w)", errLost, context.Cause(r.l.ctx))
			}
		case <-ctx.Done():
			return silent
		case <-limit.C:
			return silent
		}
		switch {
		case a.COT >= CotUnkType && a.COT <= CotUnkIOA:
			return RefusedError{Cause: a.COT, what: fmt.Sprintf("the station refuses %s for %d/%d: %s", r.typ, r.ca, r.ioa, a.COT)}
		case a.COT == CotDeactCon:
			return RefusedError{Cause: a.COT, what: "the station deactivated it"}
		case a.Negative && a.COT == CotActTerm:
			return RefusedError{Cause: a.COT, what: "the station accepted it and did not carry it out (negative termination)"}
		case a.Negative:
			return RefusedError{Cause: a.COT, what: "the station refuses it (negative confirmation)"}
		case a.COT == cause:
			return nil
		case a.COT == CotActTerm:
			select {
			case r.answers <- a: // a termination without a confirmation is both
			default:
			}
			return nil
		}
	}
}

// RefusedError is the station that says no.
type RefusedError struct {
	Cause COT
	what  string
}

func (e RefusedError) Error() string { return e.what }

// link is one connection.
type link struct {
	c      *Client
	addr   string
	conn   net.Conn
	ctx    context.Context // ends with the connection, its cause says why
	cancel context.CancelCauseFunc

	due chan struct{} // what was taken is to be acknowledged

	mu       sync.Mutex
	room     *sync.Cond  // the window opened
	next     uint16      // N(S) of the next I-frame
	sent     []time.Time // of the I-frames the station has not acknowledged, the oldest first
	taken    uint16      // every I-frame before it was taken
	kept     uint16      // N(R): every I-frame before it is safe
	owed     int         // I-frames taken after the last acknowledgement began
	owedAt   time.Time   // when the first of them came
	heard    time.Time   // the last frame
	image    time.Time   // the last object of an interrogation
	busy     bool        // an ASDU is being taken: the station's answers wait behind it
	asked    byte        // the U-frame that waits for its confirmation
	askedAt  time.Time
	started  bool
	stopping bool
	requests []*request
	unread   map[byte]bool // the types that were logged as not read
}

func newLink(ctx context.Context, c *Client, conn net.Conn, addr string) *link {
	l := &link{c: c, addr: addr, conn: conn, due: make(chan struct{}, 1), heard: time.Now(), unread: map[byte]bool{}}
	l.ctx, l.cancel = context.WithCancelCause(ctx)
	l.room = sync.NewCond(&l.mu)
	context.AfterFunc(l.ctx, func() {
		_ = conn.Close()
		l.mu.Lock()
		l.room.Broadcast()
		l.mu.Unlock()
	})
	return l
}

func (l *link) end(err error) { l.cancel(err) }

// isStarted says that a connection transfers data. There may be none.
func (l *link) isStarted() bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.started && !l.stopping && l.ctx.Err() == nil
}

func (l *link) lastInterrogated() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.image
}

// write sends a frame. The caller has the lock.
func (l *link) write(b []byte) error {
	_ = l.conn.SetWriteDeadline(time.Now().Add(l.c.cfg.T1))
	_, err := l.conn.Write(b)
	if err != nil {
		l.end(err)
	}
	return err
}

// ask sends a U-frame that wants a confirmation. The caller has the lock.
func (l *link) ask(fn byte) error {
	l.asked, l.askedAt = fn, time.Now()
	return l.write(EncodeU(fn))
}

// stop ends the data transfer: what was taken is acknowledged, what comes from
// now on is not, and the station keeps it for the next connection.
func (l *link) stop() {
	l.mu.Lock()
	l.stopping = true
	l.mu.Unlock()
	l.owe()
	select {
	case <-l.ctx.Done():
	case <-time.After(farewell):
	}
}

// owe has what was taken acknowledged.
func (l *link) owe() {
	select {
	case l.due <- struct{}{}:
	default:
	}
}

// acknowledge tells the station that what was taken arrived, once it is safe,
// and then, if that is what is wanted, to stop the data transfer. Meanwhile the
// station can go on, up to its k.
func (l *link) acknowledge() error {
	l.mu.Lock()
	taken := l.taken
	l.owed = 0
	l.mu.Unlock()
	if !l.c.h.Keep(l.ctx) {
		return errors.New("what the station sent could not be kept")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.kept = taken
	err := l.write(EncodeS(l.kept))
	if err == nil && l.stopping && l.owed == 0 && l.asked != UStopDTAct {
		err = l.ask(UStopDTAct)
	}
	return err
}

// request sends an activation. Its answers are the ones to the same type and
// address; the caller forgets it when it wants no more of them.
func (l *link) request(ctx context.Context, t TypeID, ca uint16, o *InfoObject) (*request, error) {
	asdu, err := EncodeASDU(&ASDU{Type: t, COT: CotAct, Originator: l.c.cfg.Originator, CA: ca, Objects: []InfoObject{*o}}, l.c.cfg.Location)
	if err != nil {
		return nil, err
	}
	echo, err := DecodeASDU(asdu, l.c.cfg.Location) // the value as the answers have it
	if err != nil {
		return nil, err
	}
	wake := context.AfterFunc(ctx, func() {
		l.mu.Lock()
		l.room.Broadcast()
		l.mu.Unlock()
	})
	defer wake()
	l.mu.Lock()
	defer l.mu.Unlock()
	for len(l.sent) >= l.c.cfg.K && l.ctx.Err() == nil && ctx.Err() == nil {
		l.room.Wait()
	}
	switch {
	case l.ctx.Err() != nil:
		return nil, fmt.Errorf("%w (%w)", errLost, context.Cause(l.ctx))
	case ctx.Err() != nil:
		return nil, errors.New("the station does not acknowledge what it was sent before")
	}
	r := &request{l: l, typ: t, ca: ca, ioa: o.IOA, value: echo.Objects[0].Value, sel: selects(t, o), answers: make(chan *ASDU, 8)}
	frame, err := EncodeI(l.next, l.kept, asdu)
	if err != nil {
		return nil, err
	}
	l.requests = append(l.requests, r)
	if err := l.write(frame); err != nil {
		return nil, err
	}
	l.next = (l.next + 1) & seqMask
	l.sent = append(l.sent, time.Now())
	return r, nil
}

func selects(t TypeID, o *InfoObject) bool {
	return t >= CScNa1 && t < CBoNa1 && o.Quality&SelectBit != 0
}

func (l *link) forget(r *request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.requests = slices.DeleteFunc(l.requests, func(o *request) bool { return o == r })
}

// answer gives an ASDU of the control direction to whoever waits for it.
func (l *link) answer(a *ASDU) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range l.requests {
		// With another value it is the late answer to a command of before.
		if r.typ != a.Type || r.ca != a.CA || len(a.Objects) == 0 || a.Objects[0].IOA != r.ioa || a.Objects[0].Value != r.value {
			continue
		}
		// The end is always that of the execution: some stations (lib60870)
		// send it with the select bit of the select.
		if sel := selects(a.Type, &a.Objects[0]) && a.COT != CotActTerm; sel != r.sel {
			continue
		}
		select {
		case r.answers <- a:
		default:
		}
		return
	}
}

// read takes the frames until the connection ends.
func (l *link) read() error {
	for {
		apci, body, err := ReadAPDU(l.conn)
		if err != nil {
			return err
		}
		l.mu.Lock()
		l.heard = time.Now()
		l.mu.Unlock()
		switch apci.Kind {
		case FrameU:
			err = l.control(apci.UFunc)
		case FrameS:
			err = l.acknowledged(apci.RecvSeq)
		case FrameI:
			if err = l.acknowledged(apci.RecvSeq); err == nil {
				err = l.take(apci.SendSeq, body)
			}
		}
		if err != nil {
			return err
		}
	}
}

func (l *link) control(fn byte) error {
	l.mu.Lock()
	if fn == UTestFRAct {
		defer l.mu.Unlock()
		return l.write(EncodeU(UTestFRCon))
	}
	waited := l.asked
	switch {
	case waited == UStartDTAct && fn == UStartDTCon:
		l.started = true
	case waited == UTestFRAct && fn == UTestFRCon, waited == UStopDTAct && fn == UStopDTCon:
	case fn == UStartDTCon, fn == UTestFRCon, fn == UStopDTCon: // late, or to nobody
		l.mu.Unlock()
		return nil
	default:
		l.mu.Unlock()
		return fmt.Errorf("the station sends %s, that only the controlling station sends", UName(fn))
	}
	l.asked = 0
	l.mu.Unlock()
	switch fn {
	case UStartDTCon:
		l.c.up(l)
	case UStopDTCon:
		return errors.New("data transfer stopped")
	}
	return nil
}

// acknowledged takes the N(R) of a frame.
func (l *link) acknowledged(nr uint16) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	oldest := (l.next - uint16(len(l.sent))) & seqMask
	n := seqDiff(nr, oldest)
	if n > len(l.sent) {
		return fmt.Errorf("the station acknowledges frame %d, and the next to be sent is %d", nr, l.next)
	}
	if n > 0 {
		l.sent = l.sent[n:]
		l.room.Broadcast()
	}
	return nil
}

// take takes an I-frame, and has w of them at a time acknowledged.
func (l *link) take(ns uint16, body []byte) error {
	l.mu.Lock()
	switch {
	case l.stopping:
		l.mu.Unlock()
		return nil
	case !l.started:
		l.mu.Unlock()
		return errors.New("the station sends data before it confirms the start of the data transfer (STARTDT)")
	case ns != l.taken:
		l.mu.Unlock()
		return fmt.Errorf("the station sends frame %d after %d: something was lost", ns, l.taken-1)
	}
	came := time.Now()
	l.busy = true
	l.mu.Unlock()

	took := true
	a, err := DecodeASDU(body, l.c.cfg.Location)
	switch {
	case err != nil:
		if !l.unread[body[0]] {
			l.unread[body[0]] = true
			log.Printf("what the station sends is not all read: %v", err)
		}
	case a.Type.Monitor() || a.Type == MEiNa1:
		took = l.c.h.Take(a)
	default:
		l.answer(a)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.busy = false
	// Its answers waited behind this ASDU: that is not time the station took.
	busy := time.Since(came)
	l.askedAt = l.askedAt.Add(busy)
	for i := range l.sent {
		l.sent[i] = l.sent[i].Add(busy)
	}
	if !took {
		return errors.New("nobody takes what the station sends")
	}
	if a != nil && a.COT >= CotInrogen && a.COT <= cotReqco4 {
		l.image = time.Now()
	}
	l.taken = (l.taken + 1) & seqMask
	if l.owed == 0 {
		l.owedAt = came
	}
	if l.owed++; l.owed >= l.c.cfg.W || l.stopping {
		l.owe()
	}
	return nil
}

// watch keeps the times: t1 for what waits for an answer, t2 for the frames to
// acknowledge, t3 for a connection on which nothing passes.
func (l *link) watch() {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		var err error
		select {
		case <-l.ctx.Done():
			return
		case <-l.due:
			err = l.acknowledge()
		case now := <-tick.C:
			err = l.check(now)
		}
		if err != nil {
			l.end(err)
			return
		}
	}
}

func (l *link) check(now time.Time) error {
	cfg := &l.c.cfg
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.owed > 0 && now.Sub(l.owedAt) >= cfg.T2 {
		l.owe()
	}
	if l.busy {
		return nil
	}
	switch {
	case len(l.sent) > 0 && now.Sub(l.sent[0]) > cfg.T1:
		return fmt.Errorf("the station did not acknowledge what it was sent within t1 (%s)", cfg.T1)
	case l.asked != 0 && now.Sub(l.askedAt) > cfg.T1:
		return fmt.Errorf("the station did not confirm %s within t1 (%s)", UName(l.asked), cfg.T1)
	case l.asked == 0 && now.Sub(l.heard) >= cfg.T3:
		return l.ask(UTestFRAct)
	}
	return nil
}
