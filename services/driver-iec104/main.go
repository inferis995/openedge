// driver-iec104 is the controlling station of an IEC 60870-5-104 controlled
// station (docs/drivers/DRIVERS.md): one gateway, one station, on one or two
// addresses. What it shares with the other drivers is internal/fielddriver; the
// protocol is internal/iec104.
//
// The station speaks when something changes, and sends everything it has when
// it is interrogated: at the connection, then every gi_interval_s.
package main

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/iec104"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/telecontrol"
)

const (
	// againAfter is the least time between two interrogations nobody but the
	// driver asked for.
	againAfter = 10 * time.Second
	// retryAfter is how long an interrogation that failed waits.
	retryAfter = time.Minute
	// clockEvery is how often the station's clock is set, with clock_sync.
	clockEvery = time.Hour
)

func main() { fielddriver.Main("iec104", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol {
	p := &protocol{r: r, monitor: newMonitor(r)}
	p.configured = sync.NewCond(&p.mu)
	r.Handle(fmt.Sprintf("sys/iec104/discover/%d", r.GatewayID), func(string, []byte) { p.discover() })
	return p
}

type protocol struct {
	r *fielddriver.Runtime

	mu         sync.Mutex
	configured *sync.Cond
	conf       iec104.GatewayConfig
	cfg        *fielddriver.Config
	client     *iec104.Client
	turn       int                // of the client: what one that was closed still says is not heard
	stop       context.CancelFunc // of what runs beside the client
	monitor    *telecontrol.Monitor
	points     map[uint64][]*point // by common address and object address
	session    *session            // the connection that transfers data, nil when there is none
}

// session is a connection on which data transfer is started.
type session struct {
	ctx  context.Context // ends with it
	news chan struct{}   // there is something new in wants
	wants
}

// wants is what is to be done before it is due.
type wants struct {
	image bool         // an interrogation, not at once after another
	now   bool         // an interrogation at once
	clock bool         // the station has restarted: its clock is to be set too
	done  []chan error // get the outcome of the interrogation
}

// point is a tag and what the station said of it.
type point struct {
	tag *models.Tag
	ref iec104.PointRef
	dt  models.DataType

	seen   bool // on this connection
	wrong  bool // the station sends something that is not for this tag
	stamps telecontrol.Stamps
	sent   interface{} // the last value commanded, of a point that is only commanded
}

// Configure takes the station and the tags. The connection stays when it is
// the same, and the station is interrogated again for the tags that have no
// value.
func (p *protocol) Configure(_ context.Context, cfg *fielddriver.Config) error {
	if cfg.ConnectionChanged {
		p.Close()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if cfg.ConnectionChanged {
		var err error
		if p.conf, err = iec104.ParseGatewayConfig(cfg.Connection()); err != nil {
			return err
		}
	}
	p.cfg = cfg
	incomplete := p.place(cfg)
	p.configured.Broadcast()
	if p.client == nil {
		p.start()
	} else if p.session != nil && incomplete {
		p.onlyCommanded()
		p.want(func(w *wants) { w.now = true })
	}
	return nil
}

// place finds the points of the tags. A tag that did not change keeps what is
// known of its point; incomplete says that one has no value yet.
func (p *protocol) place(cfg *fielddriver.Config) (incomplete bool) {
	old := map[int]*point{}
	for pt := range p.all() {
		old[pt.tag.ID] = pt
	}
	p.points = map[uint64][]*point{}
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		dt, _ := models.ParseDataType(t.DataType)
		ref, err := iec104.ParsePointRef(t.Code)
		if err == nil {
			err = ref.Check(dt)
		}
		if err != nil {
			cfg.Reject(t.ID, fielddriver.ConfigFault("%w", err))
			continue
		}
		pt := &point{ref: ref, dt: dt}
		if o := old[t.ID]; o != nil && o.ref == ref && o.dt.Name == dt.Name {
			pt = o
		}
		pt.tag, pt.seen, pt.wrong = t, pt.seen && !pt.wrong, false
		incomplete = incomplete || !pt.seen
		p.points[ref.Key()] = append(p.points[ref.Key()], pt)
	}
	return incomplete
}

// all are the points of the tags.
func (p *protocol) all() iter.Seq[*point] {
	return func(yield func(*point) bool) {
		for _, list := range p.points {
			for _, pt := range list {
				if !yield(pt) {
					return
				}
			}
		}
	}
}

// start connects to the station. The caller has the lock.
func (p *protocol) start() {
	p.turn++
	turn := p.turn
	p.monitor = newMonitor(p.r)
	c := iec104.Start(&p.conf, iec104.Handler{
		Started: func(ctx context.Context, addr string) { p.started(ctx, turn, addr) },
		Stopped: func(err error) { p.stopped(turn, err) },
		Take:    func(a *iec104.ASDU) bool { return p.take(turn, a) },
		Keep:    p.r.Flush,
	})
	ctx, cancel := context.WithCancel(context.Background())
	p.client, p.stop = c, cancel
	go p.monitor.Keep(ctx, c.Spare)
}

func newMonitor(r *fielddriver.Runtime) *telecontrol.Monitor {
	return telecontrol.NewMonitor(r.DB, r.GatewayID, "IEC_104", func() int64 { return r.Status().Backlog })
}

// Close ends the connection.
func (p *protocol) Close() {
	p.mu.Lock()
	c := p.client
	p.client, p.session, p.points = nil, nil, nil
	p.turn++
	p.configured.Broadcast()
	p.mu.Unlock()
	if c != nil {
		c.Close()
		p.stop()
	}
}

// started takes a connection on which data transfer has just started.
func (p *protocol) started(ctx context.Context, turn int, addr string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.turn != turn {
		return
	}
	for pt := range p.all() {
		pt.seen, pt.wrong = false, false
	}
	p.monitor.Connected(true, addr, "")
	p.r.SetConnected(true, nil)
	p.onlyCommanded()
	p.session = &session{ctx: ctx, news: make(chan struct{}, 1)}
	conf := p.conf
	go p.attend(p.session, p.client, &conf)
}

func (p *protocol) stopped(turn int, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.turn != turn {
		return
	}
	p.session = nil
	p.monitor.Connected(false, "", err.Error())
	p.r.SetConnected(false, err)
}

// onlyCommanded gives a value to the points the station never sends: the last
// one commanded.
func (p *protocol) onlyCommanded() {
	for pt := range p.all() {
		if !pt.ref.IsCommand() || pt.seen {
			continue
		}
		pt.seen = true
		v := fielddriver.Reading{Tag: pt.tag.ID, Value: pt.sent}
		if pt.sent == nil {
			v.Err = fielddriver.Fault{Reason: models.ReasonNoData, Err: errors.New("the station never sends a command: the tag has the last value commanded, and there is none yet")}
		}
		p.r.Report(v)
	}
}

// want asks for something, on the connection there is: without one there is
// nobody to ask. The caller has the lock.
func (p *protocol) want(add func(w *wants)) {
	if p.session == nil {
		return
	}
	add(&p.session.wants)
	select {
	case p.session.news <- struct{}{}:
	default:
	}
}

// attend interrogates the station, and sets its clock, as long as a connection
// lasts.
//
//nolint:gocyclo // one timer after the other
func (p *protocol) attend(s *session, c *iec104.Client, conf *iec104.GatewayConfig) {
	const never = 10000 * time.Hour
	after := func(d time.Duration) time.Time {
		if d == 0 {
			d = never
		}
		return time.Now().Add(d)
	}
	due := func(t time.Time) bool { return !time.Now().Before(t) && s.ctx.Err() == nil }
	clock, image, totals := after(0), time.Now(), after(0)
	if conf.ClockSync {
		clock = time.Now()
	}
	if conf.CIInterval > 0 {
		totals = time.Now()
	}
	var last time.Time
	for s.ctx.Err() == nil {
		p.mu.Lock()
		w := s.wants
		s.wants = wants{}
		p.mu.Unlock()
		if w.image || w.now {
			at := time.Now()
			if next := last.Add(againAfter); !w.now && at.Before(next) {
				at = next
			}
			sooner := func(t *time.Time, wanted bool) {
				if wanted && at.Before(*t) {
					*t = at
				}
			}
			sooner(&image, true)
			sooner(&totals, conf.CIInterval > 0 || w.done != nil)
			sooner(&clock, conf.ClockSync && w.clock)
		}
		if due(clock) {
			p.setClock(s.ctx, c)
			clock = after(clockEvery)
		}
		var err error
		if due(image) {
			last = time.Now()
			err = p.interrogate(s.ctx, c, false, w.done != nil)
			if image = after(conf.GIInterval); err != nil && image.After(after(retryAfter)) {
				image = after(retryAfter)
			}
		}
		if due(totals) {
			_ = p.interrogate(s.ctx, c, true, w.done != nil)
			totals = after(conf.CIInterval)
		}
		for _, done := range w.done {
			done <- err
		}
		next := slices.MinFunc([]time.Time{clock, image, totals}, time.Time.Compare)
		select {
		case <-s.ctx.Done():
		case <-time.After(time.Until(next)):
		case <-s.news:
		}
	}
}

// stations are the common addresses the tags name; the gateway's own when they
// name none, and always when everything is wanted.
func (p *protocol) stations(everything bool) []uint16 {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []uint16
	for pt := range p.all() {
		out = append(out, pt.ref.CA)
	}
	if everything || len(out) == 0 {
		out = append(out, p.conf.CommonAddress)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (p *protocol) setClock(ctx context.Context, c *iec104.Client) {
	for _, ca := range p.stations(false) {
		if err := c.SyncClock(ctx, ca); err != nil {
			log.Printf("the clock of station %d was not set: %v", ca, err)
		}
	}
}

// interrogate has the stations send all their values, or their counters. The
// error is that of the last one, if none answered.
func (p *protocol) interrogate(ctx context.Context, c *iec104.Client, counters, everything bool) (failed error) {
	what, answered := "the interrogation", false
	if counters {
		what = "the counter interrogation"
	}
	for _, ca := range p.stations(everything) {
		complete, err := c.Interrogate(ctx, ca, counters)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch {
		case err != nil:
			failed = fmt.Errorf("%s of station %d: %w", what, ca, err)
			log.Print(failed)
		case !complete:
			log.Printf("station %d did not say that %s ended", ca, what)
		}
		answered = answered || err == nil
		p.missing(ctx, ca, counters, complete, err)
	}
	if answered {
		return nil
	}
	return failed
}

// missing says why the points that an interrogation should have brought have
// no value.
func (p *protocol) missing(ctx context.Context, ca uint16, counters, complete bool, failure error) {
	var refused iec104.RefusedError
	no := errors.As(failure, &refused)
	if !complete && !no {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.session == nil || p.session.ctx != ctx {
		return
	}
	for pt := range p.all() {
		// An address without a type may be anything: it is judged when
		// everything was asked.
		mine := pt.ref.Kind == "it" == counters
		if pt.ref.Kind == "" {
			mine = counters == (p.conf.CIInterval > 0)
		}
		if pt.seen || pt.ref.CA != ca || !mine {
			continue
		}
		err := fielddriver.ConfigFault("the station answers an interrogation without %d/%d: it has no such object, or does not send it", ca, pt.ref.IOA)
		switch {
		case no && refused.Cause == iec104.CotUnkCA:
			err = fielddriver.ConfigFault("the station has no common address %d", ca)
		case no:
			err = fielddriver.Fault{Reason: models.ReasonNoData, Err: fmt.Errorf("%w: the value comes when the station sends it by itself", failure)}
		}
		p.r.Report(fielddriver.Reading{Tag: pt.tag.ID, Err: err})
	}
}

// take takes what the station sends. While the runtime is changing the
// configuration it waits: an event must not be lost, nor go to a tag that had
// another address when it was sent.
func (p *protocol) take(turn int, a *iec104.ASDU) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for p.turn == turn && p.cfg != p.r.Config() {
		p.configured.Wait()
	}
	if p.turn != turn {
		return false
	}
	now := time.Now()
	p.monitor.Heard(now)
	switch {
	case a.Test: // the station is being tried out: not a state of the plant
		return true
	case a.Type == iec104.MEiNa1:
		log.Print("the station has restarted")
		p.want(func(w *wants) { w.now, w.clock = true, true })
		return true
	}
	// A change the station recorded, or that a command made. The rest is the
	// value of now, whatever time it carries.
	event := a.COT == iec104.CotSpont || a.COT == iec104.CotRetRem || a.COT == iec104.CotRetLoc
	current := true
	for i := range a.Objects {
		o := &a.Objects[i]
		var source time.Time
		if !o.TimeInvalid {
			source = o.Time
		}
		p.saw(a, o, source, now, event)
		for _, pt := range p.points[iec104.ObjectKey(a.CA, o.IOA)] {
			if !pt.ref.IsCommand() {
				current = p.r.Report(pt.reading(a.Type, o, source, now, event)) && current
			}
		}
	}
	if !current {
		p.want(func(w *wants) { w.image = true })
	}
	return true
}

// reading is what an object says of a tag.
func (pt *point) reading(t iec104.TypeID, o *iec104.InfoObject, source, now time.Time, event bool) fielddriver.Reading {
	r := fielddriver.Reading{Tag: pt.tag.ID}
	pt.seen = true
	if err := pt.ref.Accepts(t, pt.dt); err != nil {
		pt.wrong, r.Err = true, fielddriver.ConfigFault("%w", err)
		return r
	}
	pt.wrong = false
	if event {
		r.Event = true
		r.At, r.SourceUs = pt.stamps.Of(source, now)
	}
	if r.Quality, r.Reason, r.Message = iec104.Judge(t, o); r.Quality != models.QualityBad {
		r.Value, r.Err = iec104.TagValue(t, o, pt.dt)
	}
	return r
}

// saw keeps an object for the pages of the gateway.
func (p *protocol) saw(a *iec104.ASDU, o *iec104.InfoObject, source, now time.Time, event bool) {
	kind := iec104.KindOf(a.Type)
	quality, _, _ := iec104.Judge(a.Type, o)
	pt := telecontrol.Point{Address: fmt.Sprintf("%d/%d", a.CA, o.IOA), Kind: kind, TypeName: a.Type.String(), DataType: iec104.DataTypeFor(kind),
		Value: o.Value, Quality: quality, Flags: iec104.Flags(a.Type, o), Cause: a.COT.String(), SeenAt: now}
	if !source.IsZero() {
		pt.SourceTime = &source
	}
	p.monitor.Saw(&pt, event)
}

// Write sends a command and says what the station answered. The new state of a
// point it also sends comes from the station, like any other change.
func (p *protocol) Write(ctx context.Context, w *fielddriver.Write) (fielddriver.Written, error) {
	var none fielddriver.Written
	switch {
	case !p.conf.WritesEnabled: // Configure never runs during a Write
		return none, errors.New("commands are off for this gateway (writes_enabled)")
	case w.Release:
		return none, errors.New("IEC 60870-5-104 has no priorities to give back: write the value wanted")
	}
	var pt *point
	p.mu.Lock()
	for q := range p.all() {
		if q.tag.ID == w.Tag.ID {
			pt = q
		}
	}
	c := p.client
	p.mu.Unlock()
	if pt == nil || c == nil {
		return none, iec104.ErrNotConnected
	}
	command, ioa, err := pt.ref.Command(pt.dt)
	var value float64
	if err == nil {
		value, err = iec104.CommandValue(command, w.Value)
	}
	message := ""
	if err == nil {
		message, err = c.Send(ctx, command, pt.ref.CA, ioa, value)
	}
	p.monitor.Command("iec104", w.Tag, w.Value, message, err)
	if err != nil {
		return none, fmt.Errorf("%s to %d/%d: %w", command, pt.ref.CA, ioa, err)
	}
	if !pt.ref.IsCommand() {
		return fielddriver.Written{Message: message, Later: true}, nil
	}
	p.mu.Lock()
	pt.sent = w.Value
	p.mu.Unlock()
	return fielddriver.Written{Message: message, Read: w.Value}, nil
}

// discover has the station send everything, for the import of its points.
func (p *protocol) discover() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.monitor.Discover(func(ctx context.Context) error {
		done := make(chan error, 1)
		p.mu.Lock()
		s := p.session
		p.want(func(w *wants) { w.now, w.done = true, append(w.done, done) })
		p.mu.Unlock()
		if s == nil {
			return iec104.ErrNotConnected
		}
		select {
		case err := <-done:
			return err
		case <-s.ctx.Done():
			return iec104.ErrNotConnected
		case <-ctx.Done():
			return errors.New("the station did not finish sending its points")
		}
	})
}
