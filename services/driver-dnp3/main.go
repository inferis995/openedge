// driver-dnp3 is the DNP3 master of one outstation over TCP
// (docs/drivers/DRIVERS.md). What it shares with the other drivers is
// internal/fielddriver; the protocol is internal/dnp3.
//
// The outstation keeps its changes as events, and gives them when it is asked
// or, if it can, by itself; an integrity poll reads everything it has: at the
// connection, when it restarts or loses events, and every
// integrity_interval_s.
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

	"github.com/ralph/industrial-edge-middleware/internal/dnp3"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/telecontrol"
)

const (
	// againAfter is the least time between two integrity polls nobody but the
	// driver asked for.
	againAfter = 10 * time.Second
	// clockAfter is the least time between two settings of the clock, for an
	// outstation that never stops asking.
	clockAfter = time.Minute
	// eventPoll is how often an outstation is asked for its events when it
	// should send them by itself and cannot.
	eventPoll = 5 * time.Second
	// maxLooks is how many points are read in one request: it has to fit in 249
	// octets, all that some outstations take.
	maxLooks = 30
)

// lookAfter is when the state of an output is read after its command: some have
// it at once, others when they next look at their own terminals.
var lookAfter = []time.Duration{0, time.Second, 5 * time.Second, 15 * time.Second}

func main() { fielddriver.Main("dnp3", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol {
	p := &protocol{r: r, monitor: newMonitor(r)}
	p.configured = sync.NewCond(&p.mu)
	r.Handle(fmt.Sprintf("sys/dnp3/discover/%d", r.GatewayID), func(string, []byte) { p.discover() })
	return p
}

type protocol struct {
	r *fielddriver.Runtime

	mu         sync.Mutex
	configured *sync.Cond
	conf       dnp3.GatewayConfig
	cfg        *fielddriver.Config
	client     *dnp3.Client
	turn       int                // of the client: what one that was closed still says is not heard
	stop       context.CancelFunc // of what runs beside the client
	monitor    *telecontrol.Monitor
	points     map[uint32][]*point // by type and index
	session    *session            // the connection there is, or nil
	iin        dnp3.IIN            // as the outstation last sent them
	clockSet   bool                // the outstation's clock has the time of somebody
}

// session is a connection with an outstation that answers.
type session struct {
	ctx      context.Context // ends with it
	attended bool
	news     chan struct{} // there is something new in wants
	wants
}

// wants is what is to be done before it is due.
type wants struct {
	restart bool // the outstation has restarted
	clock   bool // it asks for the time
	image   bool // an integrity poll, not at once after another
	missed  bool // the same, unless one is under way: it reads the present values after what asks for this
	now     bool // an integrity poll at once
	done    []chan error
	looks   []look
}

// look is a point to read by itself, and when.
type look struct {
	item dnp3.Item
	at   time.Time
}

// point is a tag and what the outstation said of it.
type point struct {
	tag *models.Tag
	ref dnp3.PointRef
	dt  models.DataType

	asked  bool // by an integrity poll on this connection
	seen   bool // since then
	stamps telecontrol.Stamps
	sent   interface{} // the last value commanded, of a point that is only commanded
}

// Configure takes the outstation and the tags. The connection stays when it is
// the same, and the outstation is polled again for the tags that have no value.
func (p *protocol) Configure(_ context.Context, cfg *fielddriver.Config) error {
	if cfg.ConnectionChanged {
		p.Close()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if cfg.ConnectionChanged {
		var err error
		if p.conf, err = dnp3.ParseGatewayConfig(cfg.Connection()); err != nil {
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
	p.points = map[uint32][]*point{}
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		dt, _ := models.ParseDataType(t.DataType)
		ref, err := dnp3.ParsePointRef(t.Code)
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
		pt.tag = t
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

// start connects to the outstation. The caller has the lock.
func (p *protocol) start() {
	p.turn++
	turn := p.turn
	p.iin, p.clockSet = 0, false
	p.monitor = newMonitor(p.r)
	c := dnp3.Start(&p.conf, dnp3.Handler{
		Started: func(ctx context.Context) { p.started(ctx, turn) },
		Stopped: func(err error) { p.stopped(turn, err) },
		Take:    func(r *dnp3.Response) bool { return p.take(turn, r) },
		Keep:    p.r.Flush,
	})
	ctx, cancel := context.WithCancel(context.Background())
	p.client, p.stop = c, cancel
	go p.monitor.Keep(ctx, p.notice)
}

func newMonitor(r *fielddriver.Runtime) *telecontrol.Monitor {
	return telecontrol.NewMonitor(r.DB, r.GatewayID, "DNP3", func() int64 { return r.Status().Backlog })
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

// started takes a connection on which the outstation has just answered.
func (p *protocol) started(ctx context.Context, turn int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.turn != turn {
		return
	}
	for pt := range p.all() {
		pt.asked, pt.seen = false, false
	}
	p.iin = 0
	p.monitor.Connected(true, p.conf.Address, "")
	p.r.SetConnected(true, nil)
	p.onlyCommanded()
	p.session = &session{ctx: ctx, news: make(chan struct{}, 1)}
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

// notice is what people should know of the outstation.
func (p *protocol) notice() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.session == nil {
		return ""
	}
	s := p.iin.Notice()
	if !p.clockSet {
		if s != "" {
			s += "; "
		}
		s += "the clock of the outstation is not set: its events have the time they arrive at"
	}
	return s
}

// onlyCommanded gives a value to the points nobody reads: the last one
// commanded.
func (p *protocol) onlyCommanded() {
	for pt := range p.all() {
		if !pt.ref.IsCommand() || pt.seen {
			continue
		}
		pt.seen = true
		v := fielddriver.Reading{Tag: pt.tag.ID, Value: pt.sent}
		if pt.sent == nil {
			v.Err = fielddriver.Fault{Reason: models.ReasonNoData, Err: errors.New("a command is not read: the tag has the last value commanded, and there is none yet")}
		}
		p.r.Report(v)
	}
}

// want asks for something, on the connection there is. The caller has the
// lock.
func (p *protocol) want(add func(w *wants)) {
	add(&p.session.wants)
	select {
	case p.session.news <- struct{}{}:
	default:
	}
}

// job is something done when it is due, and sooner when it is wanted, but not
// twice within a time.
type job struct {
	every, apart time.Duration
	last, due    time.Time // due is zero when it is not to be done
}

func (j *job) want() {
	at := time.Now()
	if next := j.last.Add(j.apart); at.Before(next) {
		at = next
	}
	if j.due.IsZero() || at.Before(j.due) {
		j.due = at
	}
}

func (j *job) isDue() bool { return !j.due.IsZero() && !time.Now().Before(j.due) }

func (j *job) did() {
	j.last, j.due = time.Now(), time.Time{}
	if j.every > 0 {
		j.due = j.last.Add(j.every)
	}
}

// agenda is what is to be done on a connection, and when.
type agenda struct {
	restart, image, clock, events job
	enable                        bool         // the outstation is to be allowed to send its events by itself
	uncleared                     bool         // it did not answer when its restart was cleared
	waiting                       []chan error // for the next integrity poll
	looks                         []look
}

func newAgenda(conf *dnp3.GatewayConfig) *agenda {
	a := &agenda{restart: job{apart: againAfter}, image: job{every: conf.IntegrityInterval, apart: againAfter}, clock: job{apart: clockAfter},
		events: job{every: conf.EventPoll}, enable: conf.Unsolicited}
	a.image.want()
	a.events.did()
	return a
}

// add takes what is wanted.
func (a *agenda) add(w *wants) {
	for j, wanted := range map[*job]bool{&a.restart: w.restart, &a.image: w.image || w.missed, &a.clock: w.clock} {
		if wanted {
			j.want()
		}
	}
	if w.now {
		a.image.due = time.Now()
	}
	a.waiting = append(a.waiting, w.done...)
	a.looks = append(a.looks, w.looks...)
}

// look takes the points that are to be read now.
func (a *agenda) look() (items []dnp3.Item) {
	a.looks = slices.DeleteFunc(a.looks, func(l look) bool {
		switch {
		case time.Now().Before(l.at):
			return false
		case slices.Contains(items, l.item):
			return true
		case len(items) == maxLooks:
			return false
		}
		items = append(items, l.item)
		return true
	})
	return items
}

// cleared takes what became of telling the outstation that its restart was
// noticed: it is to be read and allowed to send its events again. One that did
// not answer is told again, less and less often: until then another restart does
// not show, so when it answers it is all done again.
func (a *agenda) cleared(err error, unsolicited bool) {
	a.restart.did()
	if err == nil || !a.uncleared {
		a.enable, a.image.due = unsolicited, time.Now()
	}
	if a.uncleared = errors.Is(err, dnp3.ErrSilent); !a.uncleared {
		a.restart.apart = againAfter
		return
	}
	a.restart.want()
	a.restart.apart = min(2*a.restart.apart, time.Hour)
}

// wait lasts until something is due, or wanted.
func (a *agenda) wait(s *session) {
	next := time.Hour
	for _, j := range []*job{&a.restart, &a.image, &a.clock, &a.events} {
		if !j.due.IsZero() {
			next = min(next, time.Until(j.due))
		}
	}
	for _, l := range a.looks {
		next = min(next, time.Until(l.at))
	}
	select {
	case <-s.ctx.Done():
	case <-s.news:
	case <-time.After(next):
	}
}

// attend asks the outstation for what is due, one thing at a time, as long as
// a connection lasts.
func (p *protocol) attend(s *session, c *dnp3.Client, conf *dnp3.GatewayConfig) {
	todo, first := newAgenda(conf), true
	did := func(what string, err error) bool {
		if err != nil && s.ctx.Err() == nil {
			log.Printf("%s: %v", what, err)
		}
		return err == nil
	}
	for s.ctx.Err() == nil {
		p.mu.Lock()
		w := s.wants
		s.wants = wants{}
		p.mu.Unlock()
		todo.add(&w)
		var err error
		more := false // events than the ones that were read
		items := todo.look()
		switch {
		case items != nil:
			more, err = c.Read(s.ctx, append(slices.Clone(dnp3.Events), items...)...)
			did("the state after the command was not read", err)
		case todo.restart.isDue():
			log.Print("the outstation has restarted")
			err = c.ClearRestart(s.ctx)
			did("the restart was not cleared", err)
			todo.cleared(err, conf.Unsolicited)
		case todo.image.isDue():
			more, err = p.image(s, c, len(todo.waiting) > 0)
			if did("the integrity poll failed", err) && first {
				log.Printf("integrity poll of %s done", conf.Address)
				first = false
			}
			todo.image.did()
			for _, done := range todo.waiting {
				done <- err
			}
			todo.waiting = nil
		case todo.clock.isDue():
			// After the integrity poll: the events it brings were recorded
			// with the clock as it was.
			if did("the clock of the outstation was not set", c.SetClock(s.ctx)) {
				log.Printf("outstation clock synchronized (%s)", conf.TimeSync)
				p.mu.Lock()
				p.clockSet = true
				p.mu.Unlock()
			}
			todo.clock.did()
		case todo.enable:
			todo.enable = false
			if !did("the outstation does not send its events by itself", c.EnableUnsolicited(s.ctx)) && conf.EventPoll == 0 {
				todo.events.every = eventPoll
				todo.events.want()
			}
		case todo.events.isDue():
			more, err = c.Read(s.ctx, dnp3.Events...)
			did("the events were not read", err)
			todo.events.did()
		default:
			todo.wait(s)
		}
		if more {
			todo.events.want()
		}
	}
}

// image reads everything the outstation has. The points that are not among
// what it sends for that are read by themselves, and with everything the ones
// nobody has a tag for. more says that the outstation has other events.
func (p *protocol) image(s *session, c *dnp3.Client, everything bool) (more bool, err error) {
	p.mu.Lock()
	for pt := range p.all() {
		pt.asked, pt.seen = true, pt.ref.IsCommand()
	}
	p.mu.Unlock()
	if more, err = c.Read(s.ctx, dnp3.Integrity...); err != nil {
		return false, err
	}
	for _, t := range dnp3.Types {
		if everything || p.lacks(t) {
			if _, err := c.Read(s.ctx, dnp3.All(t)); err != nil {
				return false, err
			}
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.session != s {
		return false, dnp3.ErrNotConnected
	}
	s.missed = false
	for pt := range p.all() {
		if pt.asked && !pt.seen {
			p.r.Report(fielddriver.Reading{Tag: pt.tag.ID, Err: fielddriver.ConfigFault("the outstation has no %s %d: it is not among the ones it sends", pt.ref.Type, pt.ref.Index)})
		}
	}
	return more, nil
}

// lacks says that a tag of a type has no value since the poll that is under
// way.
func (p *protocol) lacks(t dnp3.PointType) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for pt := range p.all() {
		if pt.ref.Type == t && pt.asked && !pt.seen {
			return true
		}
	}
	return false
}

// take takes what the outstation sends. While the runtime is changing the
// configuration it waits: an event must not be lost, nor go to a tag that had
// another address when it was sent.
func (p *protocol) take(turn int, r *dnp3.Response) bool {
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
	p.indications(r.IIN)
	if !p.session.attended { // it is known by now whether the outstation has restarted
		p.session.attended = true
		conf := p.conf
		go p.attend(p.session, p.client, &conf)
	}
	current := true
	for i := range r.Points {
		m := &r.Points[i]
		if !p.clockSet {
			m.Time = time.Time{}
		}
		p.saw(m, r.Unsolicited, now)
		for _, pt := range p.points[m.Key()] {
			current = p.r.Report(pt.reading(m, now)) && current
		}
	}
	if !current || r.Unread {
		p.want(func(w *wants) {
			if r.Unsolicited {
				w.image = true
			} else {
				w.missed = true
			}
		})
	}
	return true
}

// indications takes the state of the outstation, that comes with everything it
// sends.
func (p *protocol) indications(iin dnp3.IIN) {
	isNew := iin &^ p.iin
	p.iin = iin
	// An outstation asks for the time when it does not have it, but also, long
	// before its clock drifts, to have it again. After a restart it is the
	// first.
	switch {
	case isNew&dnp3.IINDeviceRestart != 0:
		p.clockSet = false
		p.want(func(w *wants) { w.restart = true })
	case isNew&dnp3.IINEventOverflow != 0:
		log.Print("the outstation has lost events: more came than it can keep")
		p.want(func(w *wants) { w.image = true })
	}
	if iin&dnp3.IINNeedTime == 0 {
		p.clockSet = true
	} else if p.conf.TimeSync != "none" {
		p.want(func(w *wants) { w.clock = true })
	}
}

// reading is what a measurement says of a tag.
func (pt *point) reading(m *dnp3.Measurement, now time.Time) fielddriver.Reading {
	r := fielddriver.Reading{Tag: pt.tag.ID}
	pt.seen = true
	if m.Event {
		r.Event = true
		r.At, r.SourceUs = pt.stamps.Of(m.Time, now)
	}
	if r.Quality, r.Reason, r.Message = dnp3.Judge(m); r.Quality != models.QualityBad {
		r.Value, r.Err = dnp3.TagValue(m, pt.dt)
	}
	return r
}

// saw keeps a measurement for the pages of the gateway.
func (p *protocol) saw(m *dnp3.Measurement, unsolicited bool, now time.Time) {
	quality, _, _ := dnp3.Judge(m)
	cause := "static"
	switch {
	case m.Event && unsolicited:
		cause = "unsolicited event"
	case m.Event:
		cause = "event"
	}
	pt := telecontrol.Point{Address: fmt.Sprintf("%d/%d", m.Type, m.Index), Kind: m.Type.Short(), TypeName: fmt.Sprintf("g%dv%d", m.Group, m.Var),
		DataType: m.Type.DataType(), Value: m.Value, Quality: quality, Flags: dnp3.FlagNames(m), Cause: cause, SeenAt: now}
	if !m.Time.IsZero() {
		pt.SourceTime = &m.Time
	}
	p.monitor.Saw(&pt, m.Event)
}

// Write sends a command and says what the outstation answered. The new state of
// a point it also reads is asked for at once.
func (p *protocol) Write(ctx context.Context, w *fielddriver.Write) (fielddriver.Written, error) {
	var none fielddriver.Written
	switch {
	case !p.conf.WritesEnabled: // Configure never runs during a Write
		return none, errors.New("commands are off for this gateway (writes_enabled)")
	case w.Release:
		return none, errors.New("DNP3 has no priorities to give back: write the value wanted")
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
		return none, dnp3.ErrNotConnected
	}
	command, err := pt.ref.Command(w.Value, pt.dt, p.conf.PulseMs)
	if err != nil {
		return none, err
	}
	message, err := c.Operate(ctx, &command)
	p.monitor.Command("dnp3", w.Tag, w.Value, message, err)
	if err != nil {
		return none, fmt.Errorf("g%dv%d to %d: %w", command.Group, command.Variation, command.Index, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if pt.ref.IsCommand() {
		pt.sent = w.Value
		return fielddriver.Written{Message: message, Read: w.Value}, nil
	}
	if p.session != nil {
		p.want(func(w *wants) { w.looks = append(w.looks, p.looksAt(pt)...) })
	}
	return fielddriver.Written{Message: message, Later: true}, nil
}

// looksAt are the readings of an output that was commanded, the last one after
// its pulse.
func (p *protocol) looksAt(pt *point) (looks []look) {
	after, now := lookAfter, time.Now()
	if o := pt.ref.Option; o == "pulse" || o == "trip_close" {
		after = append(slices.Clone(after), time.Duration(p.conf.PulseMs)*time.Millisecond+time.Second)
	}
	for _, d := range after {
		looks = append(looks, look{dnp3.One(pt.ref.Type, pt.ref.Index), now.Add(d)})
	}
	return looks
}

// discover has the outstation send everything, for the import of its points.
func (p *protocol) discover() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.monitor.Discover(func(ctx context.Context) error {
		done := make(chan error, 1)
		p.mu.Lock()
		s := p.session
		if s != nil {
			p.want(func(w *wants) { w.now, w.done = true, append(w.done, done) })
		}
		p.mu.Unlock()
		if s == nil {
			return dnp3.ErrNotConnected
		}
		select {
		case err := <-done:
			return err
		case <-s.ctx.Done():
			return dnp3.ErrNotConnected
		case <-ctx.Done():
			return errors.New("the outstation did not finish sending its points")
		}
	})
}
