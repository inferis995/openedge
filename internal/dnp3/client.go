package dnp3

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"sync"
	"time"
)

const (
	// firstPause and maxPause bound the wait before the outstation is tried
	// again.
	firstPause = time.Second
	maxPause   = 15 * time.Second
)

var (
	// ErrNotConnected is what a request gets while there is no connection.
	ErrNotConnected = errors.New("not connected to the outstation")
	// ErrSilent is a request that got no answer: nobody knows whether it
	// arrived.
	ErrSilent = errors.New("the outstation does not answer")

	errLost = errors.New("the connection was lost")
	errBusy = errors.New("the outstation is still answering another request: nothing was sent")
)

// Handler takes what comes from the outstation. Its functions are called one
// at a time: Started, then Take, and Stopped at the end.
type Handler struct {
	// Started: the outstation answers. ctx ends with the connection.
	Started func(ctx context.Context)
	// Stopped: there is no connection, and why.
	Stopped func(err error)
	// Take takes a response, false if nobody does: the outstation keeps its
	// events.
	Take func(r *Response) bool
	// Keep waits until what was taken is safe, false if it will not be. Only
	// then the outstation is told that its events arrived, and forgets them.
	Keep func(ctx context.Context) bool
}

// Response is what the outstation sent in one message.
type Response struct {
	IIN         IIN
	Unsolicited bool
	Points      []Measurement
	Unread      bool // there was more in it, that cannot be read
}

// Client is a DNP3 master and its connection with one outstation.
type Client struct {
	cfg    GatewayConfig
	h      Handler
	cancel context.CancelFunc
	loop   sync.WaitGroup

	mu   sync.Mutex
	link *link // whose outstation answers, or nil
}

// Start connects to the outstation and stays connected until Close.
func Start(cfg *GatewayConfig, h Handler) *Client {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Client{cfg: *cfg, h: h, cancel: cancel}
	c.loop.Go(func() { c.keep(ctx) })
	return c
}

// Close ends the connection. The events the outstation has not been told of
// stay with it.
func (c *Client) Close() {
	c.cancel()
	c.loop.Wait()
}

func (c *Client) keep(ctx context.Context) {
	last := ""
	for pause := firstPause; ; pause = min(pause*2, maxPause) {
		began := time.Now()
		answered, err := c.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if answered || err.Error() != last {
			log.Printf("connection to %s: %v", c.cfg.Address, err)
		}
		last = err.Error()
		c.h.Stopped(err)
		if answered && time.Since(began) > time.Minute {
			pause = firstPause
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// session is one connection, from its opening to its end.
func (c *Client) session(ctx context.Context) (answered bool, err error) {
	d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", c.cfg.Address)
	if err != nil {
		return false, err
	}
	l := &link{c: c, conn: conn, turn: make(chan struct{}, 1), heard: time.Now(), unread: map[string]bool{},
		hint: fmt.Sprintf(" (outstation_address is %d and master_address %d: an outstation says nothing to other addresses)", c.cfg.OutstationAddress, c.cfg.MasterAddress)}
	l.ctx, l.cancel = context.WithCancelCause(ctx)
	context.AfterFunc(l.ctx, func() { _ = conn.Close() })

	// The outstation sends nothing by itself until its present state was
	// read. Whatever it answers to this, it answers.
	l.turn <- struct{}{}
	go func() {
		_, _ = l.request(l.ctx, FcDisableUnsolicited, headers(Events))
		<-l.turn
	}()
	go l.watch()
	l.cancel(l.read())
	c.mu.Lock()
	answered = c.link == l
	c.link = nil
	c.mu.Unlock()
	return answered, context.Cause(l.ctx)
}

// with has a connection to itself, for requests that nothing may come between.
func (c *Client) with(ctx context.Context, do func(l *link) error) error {
	c.mu.Lock()
	l := c.link
	c.mu.Unlock()
	if l == nil {
		return ErrNotConnected
	}
	select {
	case l.turn <- struct{}{}:
	case <-l.ctx.Done():
		return ErrNotConnected
	case <-ctx.Done():
		return errBusy
	}
	defer func() { <-l.turn }()
	return do(l)
}

// Read asks for objects, that go to Take. more says that the outstation sent
// events and has others. What it does not have it leaves out: that is not an
// error.
func (c *Client) Read(ctx context.Context, items ...Item) (more bool, err error) {
	var a *answer
	err = c.with(ctx, func(l *link) (err error) {
		a, err = l.request(ctx, FcRead, headers(items))
		return err
	})
	return err == nil && a.events && a.iin&IINEvents != 0, err
}

// order sends a request that carries nothing back but its outcome.
func (c *Client) order(ctx context.Context, fn byte, body []byte) error {
	return c.with(ctx, func(l *link) error { return l.order(ctx, fn, body) })
}

// EnableUnsolicited lets the outstation send its events by itself.
func (c *Client) EnableUnsolicited(ctx context.Context) error {
	return c.order(ctx, FcEnableUnsolicited, headers(Events))
}

// ClearRestart tells the outstation that its restart was noticed.
func (c *Client) ClearRestart(ctx context.Context) error {
	return c.order(ctx, FcWrite, restartOff)
}

// SetClock sets the outstation's clock to the time of now: by the procedure of
// a LAN, where a message takes no time, or by the one that measures how long it
// takes.
func (c *Client) SetClock(ctx context.Context) error {
	return c.with(ctx, func(l *link) error {
		if c.cfg.TimeSync == "lan" {
			now := time.Now()
			if err := l.order(ctx, FcRecordCurrentTime, nil); err != nil {
				return fmt.Errorf("%w (an outstation that does not take the LAN procedure wants time_sync nonlan)", err)
			}
			return l.order(ctx, FcWrite, timeObject(3, now))
		}
		sent := time.Now()
		a, err := l.request(ctx, FcDelayMeasure, nil)
		if err == nil {
			err = a.iin.Refused()
		}
		if err != nil {
			return err
		}
		took := time.Since(sent)
		_ = objects(a.objects, func(o *object) {
			if o.group == 52 { // how long the outstation held the request
				held := time.Duration(binary.LittleEndian.Uint16(o.data)) * time.Millisecond
				if o.variation == 1 {
					held *= 1000
				}
				took = max(took-held, 0)
			}
		})
		return l.order(ctx, FcWrite, timeObject(1, time.Now().Add(took/2)))
	})
}

// Operate sends a command to an output and says, in words, what the outstation
// did with it. With select-before-operate the output is selected first, and the
// command given only if the outstation took that.
//
// A command that was sent is never repeated, whatever becomes of its answer.
func (c *Client) Operate(ctx context.Context, cmd *Command) (string, error) {
	if !c.cfg.SBO {
		err := c.with(ctx, func(l *link) error { return l.command(ctx, FcDirectOperate, cmd) })
		if errors.Is(err, StatusError(2)) {
			err = fmt.Errorf("%w: turn select_before_operate on", err)
		}
		return "operated, status SUCCESS", err
	}
	err := c.with(ctx, func(l *link) error {
		if err := l.command(ctx, FcSelect, cmd); err != nil {
			return fmt.Errorf("the select was not accepted, nothing was operated: %w", err)
		}
		return l.command(ctx, FcOperate, cmd)
	})
	return "selected and operated, status SUCCESS", err
}

// link is one connection.
type link struct {
	c      *Client
	conn   net.Conn
	ctx    context.Context // ends with the connection, its cause says why
	cancel context.CancelCauseFunc
	turn   chan struct{} // has the one whose request is being answered

	mu        sync.Mutex
	transport byte    // the number of the next segment
	seq       byte    // the number of the next request
	asked     *answer // what is waited for
	heard     time.Time
	probed    time.Time // when the outstation was asked whether it is still there, zero once it answers
	busy      bool      // a response is being taken: what comes after it waits
	hint      string    // of what may be wrong, when it does not answer

	// Of the reader only.
	last    []byte // the unsolicited response before this one
	lastSeq byte
	unread  map[string]bool // what was logged as not read
}

// answer is a response on its way, in one fragment or many.
type answer struct {
	done    chan struct{}
	next    byte      // the number the next fragment has
	begun   bool      // one has come
	at      time.Time // when it was asked for, or its last fragment was taken
	iin     IIN
	events  bool
	objects []byte
}

// request sends a request and waits for the whole answer.
func (l *link) request(ctx context.Context, fn byte, body []byte) (*answer, error) {
	a, err := l.ask(ctx, fn, body)
	switch fn {
	case FcRead, FcEnableUnsolicited, FcDisableUnsolicited:
		// Between a serial line or a radio and a TCP port messages are lost,
		// and these can be asked twice.
		if errors.Is(err, ErrSilent) && ctx.Err() == nil {
			if a, err = l.ask(ctx, fn, body); errors.Is(err, ErrSilent) && ctx.Err() == nil {
				l.cancel(err)
			}
		}
	}
	return a, err
}

func (l *link) ask(ctx context.Context, fn byte, body []byte) (*answer, error) {
	l.mu.Lock()
	a := &answer{done: make(chan struct{}), next: l.seq, at: time.Now()}
	l.asked = a
	l.send(append([]byte{AppFIR | AppFIN | l.seq, fn}, body...))
	l.seq = (l.seq + 1) & appSeq
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.asked = nil
		l.mu.Unlock()
	}()
	limit := l.c.cfg.ResponseTimeout
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for {
		select {
		case <-a.done:
			return a, nil
		case <-l.ctx.Done():
			return nil, fmt.Errorf("%w (%w)", errLost, context.Cause(l.ctx))
		case <-ctx.Done():
			return nil, fmt.Errorf("%w in time", ErrSilent)
		case <-timer.C:
		}
		l.mu.Lock()
		left := limit - time.Since(a.at)
		if l.busy {
			left = limit // the wait is ours
		}
		hint := l.hint
		l.mu.Unlock()
		if left <= 0 {
			return nil, fmt.Errorf("%w within %s%s", ErrSilent, limit, hint)
		}
		timer.Reset(left)
	}
}

func (l *link) order(ctx context.Context, fn byte, body []byte) error {
	a, err := l.request(ctx, fn, body)
	if err != nil {
		return err
	}
	return a.iin.Refused()
}

// command sends a command object, that the outstation sends back with a status.
func (l *link) command(ctx context.Context, fn byte, cmd *Command) error {
	a, err := l.request(ctx, fn, cmd.header())
	if err != nil {
		if fn != FcSelect {
			err = fmt.Errorf("%w: the command was sent and may have been carried out", err)
		}
		return err
	}
	var echo []byte
	unread := objects(a.objects, func(o *object) {
		if o.group == cmd.Group && o.index == uint32(cmd.Index) {
			echo = o.data
		}
	})
	value := len(cmd.Object) - 1
	switch {
	case len(echo) > 0 && echo[len(echo)-1]&0x7f != 0:
		return StatusError(echo[len(echo)-1] & 0x7f)
	case a.iin.Refused() != nil:
		return a.iin.Refused()
	case unread != nil:
		return fmt.Errorf("the answer of the outstation cannot be read: %w", unread)
	case len(echo) != len(cmd.Object) || !bytes.Equal(echo[:value], cmd.Object[:value]):
		return errors.New("the answer of the outstation is not about the command it was sent")
	}
	return nil
}

// send sends a fragment. The caller has the lock.
func (l *link) send(fragment []byte) {
	segments, next := Segment(fragment, l.transport)
	l.transport = next
	for _, s := range segments {
		l.frame(CtrlPRM|LinkUnconfirmedData, s)
	}
}

func (l *link) frame(control byte, data []byte) {
	cfg := &l.c.cfg
	b, err := EncodeFrame(&Frame{Ctrl: CtrlDIR | control, Dest: cfg.OutstationAddress, Src: cfg.MasterAddress, UserData: data})
	if err == nil {
		_ = l.conn.SetWriteDeadline(time.Now().Add(cfg.ResponseTimeout))
		_, err = l.conn.Write(b)
	}
	if err != nil {
		l.cancel(err)
	}
}

// read takes the frames until the connection ends.
func (l *link) read() error {
	cfg := &l.c.cfg
	in := bufio.NewReader(l.conn)
	var parts Reassembler
	for {
		f, err := ReadFrame(in)
		if errors.Is(err, ErrFrame) {
			l.complain(err)
			continue
		}
		if err != nil {
			return err
		}
		l.mu.Lock()
		mine := f.Src == cfg.OutstationAddress && f.Dest == cfg.MasterAddress
		switch {
		case mine:
			l.heard, l.probed, l.hint = time.Now(), time.Time{}, ""
		case f.Src != cfg.OutstationAddress:
			l.hint = fmt.Sprintf(": what comes is from link address %d, and outstation_address is %d", f.Src, cfg.OutstationAddress)
		default:
			l.hint = fmt.Sprintf(": what comes is for link address %d, and master_address is %d", f.Dest, cfg.MasterAddress)
		}
		if mine && f.Primary() {
			switch f.Func() {
			case LinkRequestLinkStatus:
				l.frame(LinkStatus, nil)
			case LinkResetLinkStates, LinkTestLinkStates, LinkConfirmedUserData:
				l.frame(LinkAck, nil)
			}
		}
		l.mu.Unlock()
		if !mine || !f.Primary() || f.Func() != LinkUnconfirmedData && f.Func() != LinkConfirmedUserData {
			continue
		}
		fragment, err := parts.Add(f.UserData)
		if err != nil {
			l.complain(err)
		}
		if fragment != nil {
			if err := l.response(fragment); err != nil {
				return err
			}
		}
	}
}

// response takes a fragment: what the outstation sent by itself, or the next
// part of what it was asked for. Any other was asked for by nobody any more, and
// is not confirmed: the outstation keeps its events.
func (l *link) response(b []byte) error {
	h, body, err := ParseResponse(b)
	if err != nil {
		l.complain(err)
		return nil
	}
	unsolicited := h.Function == FcUnsolicited
	l.mu.Lock()
	a := l.asked
	if !unsolicited && (a == nil || h.Seq() != a.next || a.begun == (h.Control&AppFIR != 0)) {
		l.mu.Unlock()
		return nil
	}
	l.busy = true
	l.mu.Unlock()

	r := Response{IIN: h.IIN, Unsolicited: unsolicited}
	// The same response again: its confirmation was lost, its events were not.
	if !unsolicited || h.Seq() != l.lastSeq || !bytes.Equal(body, l.last) {
		if r.Points, err = ParseObjects(body); err != nil {
			r.Unread = true
			l.complain(err)
		}
	}
	l.c.mu.Lock()
	first := l.c.link != l
	l.c.link = l
	l.c.mu.Unlock()
	if first {
		l.c.h.Started(l.ctx)
	}
	confirm := h.Control&AppCON != 0
	took := l.c.h.Take(&r) && (!confirm || l.c.h.Keep(l.ctx))

	l.mu.Lock()
	defer l.mu.Unlock()
	l.busy = false
	if !took {
		return errors.New("nobody takes what the outstation sends")
	}
	if confirm {
		l.send([]byte{AppFIR | AppFIN | h.Control&(AppUNS|appSeq), FcConfirm})
	}
	if unsolicited {
		l.last, l.lastSeq = body, h.Seq()
		return nil
	}
	a.begun, a.at, a.next = true, time.Now(), (h.Seq()+1)&appSeq
	a.iin, a.objects = h.IIN, append(a.objects, body...)
	a.events = a.events || slices.ContainsFunc(r.Points, func(m Measurement) bool { return m.Event })
	if l.asked != a { // nobody waits for it any more
		return nil
	}
	l.seq = a.next
	if h.Control&AppFIN != 0 {
		l.asked = nil
		close(a.done)
	}
	return nil
}

// complain logs, once for each connection, what the outstation sends that is
// not read.
func (l *link) complain(err error) {
	if !l.unread[err.Error()] && len(l.unread) < 100 {
		l.unread[err.Error()] = true
		log.Printf("what the outstation sends is not all read: %v", err)
	}
}

// watch asks an outstation that has been silent for long whether it is still
// there: with only its own messages to wait for, a dead line looks like a quiet
// plant.
func (l *link) watch() {
	limit := l.c.cfg.ResponseTimeout
	tick := time.NewTicker(limit / 4)
	defer tick.Stop()
	for {
		select {
		case <-l.ctx.Done():
			return
		case <-tick.C:
		}
		l.mu.Lock()
		quiet := time.Since(l.heard)
		switch {
		case l.busy || l.asked != nil:
		case !l.probed.IsZero() && time.Since(l.probed) > limit:
			l.cancel(fmt.Errorf("%w any more: nothing came for %s", ErrSilent, quiet.Round(time.Second)))
		case l.probed.IsZero() && quiet > 6*limit:
			l.probed = time.Now()
			l.frame(CtrlPRM|LinkRequestLinkStatus, nil)
		}
		l.mu.Unlock()
	}
}
