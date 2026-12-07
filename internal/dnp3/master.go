package dnp3

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

// ErrNotConnected is returned by requests while no session is up.
var ErrNotConnected = errors.New("no DNP3 connection to the outstation")

// Master polls one outstation over TCP and takes its unsolicited
// responses.
type Master struct {
	cfg GatewayConfig

	// OnMeasurements receives the points of every response (solicited or
	// unsolicited), in order, on a goroutine of its own: a slow consumer
	// never stalls the link.
	OnMeasurements func(ms []Measurement, unsolicited bool, received time.Time)
	// OnState is told when a session comes up (after the integrity poll)
	// and when it is lost.
	OnState func(up bool, err error)
	// Logf logs; nil is quiet.
	Logf func(format string, args ...interface{})
	// Dial opens the TCP connection (tests replace it).
	Dial func(ctx context.Context, addr string) (net.Conn, error)
	// Now is the clock time synchronization sends (tests replace it).
	Now func() time.Time

	mu    sync.Mutex
	sess  *msession
	reqMu sync.Mutex // one solicited request at a time

	iinMu   sync.Mutex
	lastIIN uint16
	pollNow chan struct{}
	queue   chan batch
}

type batch struct {
	ms          []Measurement
	unsolicited bool
	received    time.Time
}

// NewMaster builds a master; Run connects it.
func NewMaster(cfg *GatewayConfig) *Master {
	m := &Master{cfg: *cfg, Now: time.Now, pollNow: make(chan struct{}, 1), queue: make(chan batch, 4096)}
	m.Dial = func(ctx context.Context, addr string) (net.Conn, error) {
		d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		return d.DialContext(ctx, "tcp", addr)
	}
	return m
}

func (m *Master) logf(format string, args ...interface{}) {
	if m.Logf != nil {
		m.Logf(format, args...)
	}
}

// Connected says whether a session is up.
func (m *Master) Connected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sess != nil
}

// IIN is the last internal indications received.
func (m *Master) IIN() uint16 {
	m.iinMu.Lock()
	defer m.iinMu.Unlock()
	return m.lastIIN
}

// Run keeps a session up until ctx ends: connect, integrity poll, clear a
// restart, synchronize the clock when asked, enable unsolicited responses,
// then poll events and integrity at their intervals.
func (m *Master) Run(ctx context.Context) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case b := <-m.queue:
				if m.OnMeasurements != nil {
					m.OnMeasurements(b.ms, b.unsolicited, b.received)
				}
			}
		}
	}()
	backoff := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := m.runSession(ctx)
		if ctx.Err() != nil {
			return
		}
		if m.OnState != nil {
			m.OnState(false, err)
		}
		m.logf("outstation %s: %v", m.cfg.Address(), err)
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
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

// IntegrityPoll reads class 1, 2, 3 and 0: every event, then every static
// value.
func (m *Master) IntegrityPoll(ctx context.Context) error {
	r := &Request{Function: FcRead}
	r.AllObjects(60, 2).AllObjects(60, 3).AllObjects(60, 4).AllObjects(60, 1)
	_, err := m.request(ctx, r)
	return err
}

// EventPoll reads class 1, 2 and 3 events.
func (m *Master) EventPoll(ctx context.Context) error {
	r := &Request{Function: FcRead}
	r.AllObjects(60, 2).AllObjects(60, 3).AllObjects(60, 4)
	_, err := m.request(ctx, r)
	return err
}

// TimeSync sets the outstation's clock, by the LAN procedure (record the
// current time, then write it: g50v3) or the non-LAN one (measure the
// delay, write the time plus it: g50v1).
func (m *Master) TimeSync(ctx context.Context, lan bool) error {
	if lan {
		at := m.Now()
		if _, err := m.request(ctx, &Request{Function: FcRecordCurrentTime}); err != nil {
			return fmt.Errorf("record current time: %w", err)
		}
		w := &Request{Function: FcWrite}
		w.Count8(50, 3, putTime48(at))
		_, err := m.request(ctx, w)
		return err
	}
	sent := m.Now()
	res, err := m.request(ctx, &Request{Function: FcDelayMeasure})
	if err != nil {
		return fmt.Errorf("delay measurement: %w", err)
	}
	rtt := m.Now().Sub(sent)
	var outDelay time.Duration
	_, _ = walkObjects(res.objects, func(oh *ObjectHeader, _ uint32, obj []byte, packed int) {
		if packed == 0 && oh.Group == 52 && len(obj) == 2 {
			d := time.Duration(binary.LittleEndian.Uint16(obj))
			if oh.Variation == 1 {
				outDelay = d * time.Second
			} else {
				outDelay = d * time.Millisecond
			}
		}
	})
	delay := (rtt - outDelay) / 2
	if delay < 0 {
		delay = 0
	}
	w := &Request{Function: FcWrite}
	w.Count8(50, 1, putTime48(m.Now().Add(delay)))
	_, err = m.request(ctx, w)
	return err
}

// ClearRestart clears the outstation's DEVICE_RESTART indication.
func (m *Master) ClearRestart(ctx context.Context) error {
	w := &Request{Function: FcWrite}
	w.Range8(80, 1, 7, 7, []byte{0})
	_, err := m.request(ctx, w)
	return err
}

// SetUnsolicited enables or disables unsolicited responses of classes 1-3.
func (m *Master) SetUnsolicited(ctx context.Context, on bool) error {
	fc := byte(FcDisableUnsolicit)
	if on {
		fc = FcEnableUnsolicited
	}
	r := &Request{Function: fc}
	r.AllObjects(60, 2).AllObjects(60, 3).AllObjects(60, 4)
	_, err := m.request(ctx, r)
	return err
}

// CommandResult says how a command went.
type CommandResult struct {
	Selected bool
	Operated bool
	Status   byte
}

// OperateCROB sends a CROB to index: SELECT then OPERATE with sbo,
// DIRECT OPERATE otherwise. Every step must echo the object with status
// SUCCESS.
func (m *Master) OperateCROB(ctx context.Context, index uint16, c CROB, sbo bool) (CommandResult, error) {
	return m.operate(ctx, 12, 1, index, c.Bytes(), sbo)
}

// OperateAnalog sends an analog output block (g41 variation v) to index.
func (m *Master) OperateAnalog(ctx context.Context, index uint16, v byte, value float64, sbo bool) (CommandResult, error) {
	obj, err := AnalogCommand(v, value)
	if err != nil {
		return CommandResult{}, err
	}
	return m.operate(ctx, 41, v, index, obj, sbo)
}

func (m *Master) operate(ctx context.Context, g, v byte, index uint16, obj []byte, sbo bool) (CommandResult, error) {
	var res CommandResult
	step := func(fc byte) error {
		r := &Request{Function: fc}
		r.Indexed16(g, v, index, obj)
		resp, err := m.request(ctx, r)
		if err != nil {
			return err
		}
		if resp.iin&(IINNoFuncSupport|IINObjectUnknown|IINParameterError) != 0 {
			return fmt.Errorf("refused (IIN %s)", IINString(resp.iin))
		}
		echoes, err := ParseEchoes(resp.objects)
		if err != nil {
			return err
		}
		for _, e := range echoes {
			if e.Group == g && e.Index == uint32(index) {
				res.Status = e.Status
				if e.Status != 0 {
					return fmt.Errorf("status %s", CommandStatus(e.Status))
				}
				// The echo must be the object sent (its status aside).
				if len(e.Object) != len(obj) || !bytes.Equal(e.Object[:len(obj)-1], obj[:len(obj)-1]) {
					return errors.New("the outstation echoed a different object")
				}
				return nil
			}
		}
		return errors.New("the response does not echo the command")
	}
	if sbo {
		if err := step(FcSelect); err != nil {
			return res, fmt.Errorf("select: %w", err)
		}
		res.Selected = true
		if err := step(FcOperate); err != nil {
			return res, fmt.Errorf("operate: %w", err)
		}
	} else if err := step(FcDirectOperate); err != nil {
		return res, fmt.Errorf("direct operate: %w", err)
	}
	res.Operated = true
	return res, nil
}

// ---------------------------------------------------------------------------
// session
// ---------------------------------------------------------------------------

type response struct {
	iin     uint16
	objects []byte
}

type fragment struct {
	h       Header
	objects []byte
}

type msession struct {
	m      *Master
	conn   net.Conn
	wmu    sync.Mutex
	tseq   byte // transport sequence
	appSeq byte // solicited application sequence
	reasm  Reassembler
	resp   chan fragment
	closed chan struct{}
	err    error
	once   sync.Once
}

func (s *msession) close(err error) {
	s.once.Do(func() {
		s.err = err
		close(s.closed)
		_ = s.conn.Close()
	})
}

// send writes an application fragment as link frames from the master.
func (s *msession) send(frag []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	segs, next := Segment(frag, s.tseq)
	s.tseq = next
	for _, seg := range segs {
		b, err := EncodeFrame(&Frame{Ctrl: CtrlDIR | CtrlPRM | LinkUnconfirmedData,
			Dest: s.m.cfg.OutstationAddress, Src: s.m.cfg.MasterAddress, UserData: seg})
		if err != nil {
			return err
		}
		_ = s.conn.SetWriteDeadline(time.Now().Add(s.m.cfg.ResponseTimeout))
		if _, err := s.conn.Write(b); err != nil {
			s.close(err)
			return err
		}
	}
	return nil
}

func (s *msession) sendLink(fn byte, primary bool) error {
	ctrl := byte(CtrlDIR) | fn
	if primary {
		ctrl |= CtrlPRM
	}
	b, _ := EncodeFrame(&Frame{Ctrl: ctrl, Dest: s.m.cfg.OutstationAddress, Src: s.m.cfg.MasterAddress})
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(s.m.cfg.ResponseTimeout))
	_, err := s.conn.Write(b)
	return err
}

//nolint:gocyclo // the startup sequence of a session, step by step
func (m *Master) runSession(ctx context.Context) error {
	conn, err := m.Dial(ctx, m.cfg.Address())
	if err != nil {
		return err
	}
	s := &msession{m: m, conn: conn, resp: make(chan fragment, 8), closed: make(chan struct{})}
	go func() {
		select {
		case <-ctx.Done():
			s.close(ctx.Err())
		case <-s.closed:
		}
	}()
	readDone := make(chan struct{})
	go func() { s.readLoop(); close(readDone) }()
	m.mu.Lock()
	m.sess = s
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if m.sess == s {
			m.sess = nil
		}
		m.mu.Unlock()
	}()

	// Startup: no unsolicited response while the image is read, then the
	// image (events first), then what the outstation's indications ask.
	if err := m.SetUnsolicited(ctx, false); err != nil {
		m.logf("disable unsolicited: %v", err)
		if errors.Is(err, ErrNotConnected) || isClosed(s) {
			<-readDone
			return s.err
		}
	}
	if err := m.IntegrityPoll(ctx); err != nil {
		s.close(fmt.Errorf("integrity poll: %w", err))
		<-readDone
		return s.err
	}
	if m.OnState != nil {
		m.OnState(true, nil)
	}
	m.logf("integrity poll of %s done (IIN %s)", m.cfg.Address(), IINString(m.IIN()))
	m.housekeeping(ctx)
	if m.cfg.Unsolicited {
		if err := m.SetUnsolicited(ctx, true); err != nil {
			m.logf("enable unsolicited: %v", err)
		}
	}

	var evTick, intTick <-chan time.Time
	if m.cfg.EventPoll > 0 {
		t := time.NewTicker(m.cfg.EventPoll)
		defer t.Stop()
		evTick = t.C
	}
	if m.cfg.IntegrityInterval > 0 {
		t := time.NewTicker(m.cfg.IntegrityInterval)
		defer t.Stop()
		intTick = t.C
	}
	for {
		select {
		case <-s.closed:
			<-readDone
			return s.err
		case <-evTick:
			if err := m.EventPoll(ctx); err != nil {
				m.logf("event poll: %v", err)
			}
		case <-intTick:
			if err := m.IntegrityPoll(ctx); err != nil {
				m.logf("integrity poll: %v", err)
			}
		case <-m.pollNow:
			if err := m.IntegrityPoll(ctx); err != nil {
				m.logf("integrity poll: %v", err)
			}
		}
		m.housekeeping(ctx)
	}
}

func isClosed(s *msession) bool {
	select {
	case <-s.closed:
		return true
	default:
		return false
	}
}

// housekeeping answers the indications: a restart is cleared and followed
// by an integrity poll; NEED_TIME by a time synchronization.
func (m *Master) housekeeping(ctx context.Context) {
	iin := m.IIN()
	if iin&IINDeviceRestart != 0 {
		if err := m.ClearRestart(ctx); err != nil {
			m.logf("clear restart: %v", err)
		} else if err := m.IntegrityPoll(ctx); err != nil {
			m.logf("integrity poll after a restart: %v", err)
		}
	}
	if m.IIN()&IINNeedTime != 0 && m.cfg.TimeSync != "none" {
		if err := m.TimeSync(ctx, m.cfg.TimeSync == "lan"); err != nil {
			m.logf("time synchronization: %v", err)
		} else {
			m.logf("outstation clock synchronized (%s)", m.cfg.TimeSync)
		}
	}
}

// RequestIntegrity asks the running session for an integrity poll.
func (m *Master) RequestIntegrity() {
	select {
	case m.pollNow <- struct{}{}:
	default:
	}
}

// request sends a request and gathers its response, every fragment of it.
func (m *Master) request(ctx context.Context, r *Request) (response, error) {
	m.reqMu.Lock()
	defer m.reqMu.Unlock()
	m.mu.Lock()
	s := m.sess
	m.mu.Unlock()
	if s == nil {
		return response{}, ErrNotConnected
	}
	// Drop a stale response a late outstation sent after a timeout.
	for len(s.resp) > 0 {
		<-s.resp
	}
	s.wmu.Lock()
	r.Seq = s.appSeq
	s.appSeq = (s.appSeq + 1) & 0x0f
	s.wmu.Unlock()
	if err := s.send(r.Bytes()); err != nil {
		return response{}, err
	}
	var out response
	first := true
	for {
		timer := time.NewTimer(m.cfg.ResponseTimeout)
		select {
		case <-ctx.Done():
			timer.Stop()
			return out, ctx.Err()
		case <-s.closed:
			timer.Stop()
			return out, fmt.Errorf("connection lost: %v", s.err)
		case <-timer.C:
			return out, fmt.Errorf("no response within %v", m.cfg.ResponseTimeout)
		case f := <-s.resp:
			timer.Stop()
			if first && f.h.Seq() != r.Seq {
				continue // a response to something else
			}
			if first && f.h.Control&AppFIR == 0 {
				continue
			}
			first = false
			out.iin |= f.h.IIN
			out.objects = append(out.objects, f.objects...)
			if f.h.Control&AppFIN != 0 {
				out.iin = f.h.IIN
				return out, nil
			}
		}
	}
}

func (s *msession) readLoop() {
	m := s.m
	for {
		f, err := ReadFrame(s.conn)
		if err != nil {
			if errors.Is(err, ErrCRC) {
				m.logf("%v: frame dropped", err)
				continue
			}
			s.close(err)
			return
		}
		if f.Dest != m.cfg.MasterAddress || f.Src != m.cfg.OutstationAddress {
			continue
		}
		if f.Primary() {
			switch f.Func() {
			case LinkRequestLinkStatus:
				_ = s.sendLink(LinkStatus, false)
				continue
			case LinkResetLinkStates, LinkTestLinkStates:
				_ = s.sendLink(LinkAck, false)
				continue
			case LinkConfirmedUserData:
				_ = s.sendLink(LinkAck, false)
			case LinkUnconfirmedData:
			default:
				_ = s.sendLink(LinkNotSupported, false)
				continue
			}
		} else {
			continue // ACK, LINK_STATUS: nothing to do over TCP
		}
		frag, err := s.reasm.Add(f.UserData)
		if err != nil {
			m.logf("%v", err)
			continue
		}
		if frag == nil {
			continue
		}
		s.fragment(frag)
	}
}

func (s *msession) fragment(frag []byte) {
	m := s.m
	now := time.Now()
	h, objs, err := ParseResponse(frag)
	if err != nil {
		m.logf("%v", err)
		return
	}
	m.iinMu.Lock()
	m.lastIIN = h.IIN
	m.iinMu.Unlock()
	unsol := h.Function == FcUnsolicited
	if h.Control&AppCON != 0 {
		c := &Request{Function: FcConfirm, Seq: h.Seq(), UNS: unsol}
		if err := s.send(c.Bytes()); err != nil {
			return
		}
	}
	ms, _, perr := ParseObjects(objs)
	if perr != nil {
		m.logf("response objects: %v", perr)
	}
	if len(ms) > 0 {
		select {
		case m.queue <- batch{ms: ms, unsolicited: unsol, received: now}:
		case <-s.closed:
			return
		}
	}
	if unsol {
		if h.IIN&IINDeviceRestart != 0 {
			m.RequestIntegrity()
		}
		return
	}
	select {
	case s.resp <- fragment{h: h, objects: objs}:
	default:
		m.logf("a response nobody waited for was dropped")
	}
}
