package fielddriver

import (
	"fmt"
	"math"
	"reflect"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
)

// gate is what a reading goes through on its way out: the tag's type, its
// conversion, its filter, then the decision whether anybody needs to know. It
// keeps the last value of every tag, so that when a device goes silent its
// tags say "bad, and it was 21.3" and never a zero nobody measured.
type gate struct {
	mu     sync.Mutex
	points map[int]*point
	// send publishes; alarm has the alarm rules judge a value (live: and takes
	// it as a sign of life of the device). They are called with the gate
	// locked, so the samples of a tag leave in the order they were made: they
	// only put them in a queue.
	send  func(models.TagPayload)
	alarm func(t *models.Tag, value interface{}, at time.Time, live bool)
	// rbe is the platform's publishing rule: how often an unchanged value is
	// published again (0: every reading; negative: never), and a deadband in
	// percent for the tags that have none.
	rbe func() (heartbeat time.Duration, percent float64)
	now func() time.Time

	stale time.Duration // the gateway's limit, for the tags without one

	scan      time.Time // when the scan going on began, zero between two
	overtaken bool      // by a command: it read values that are no longer true

	reads, published int64
}

// A device's own time is believed within these limits: beyond them its clock
// was never set, or was set wrong, and the value would be lost in the year
// 2000 or hide every value after it.
const (
	maxAhead = time.Minute
	maxAge   = 366 * 24 * time.Hour
)

type point struct {
	tag   *models.Tag
	topic string
	dt    models.DataType
	cfg   scaling.Config

	// The device's last reading, and what became of it.
	raw     *Reading
	rawAt   time.Time // the moment the last reading of any kind is of
	cur     sample
	heard   time.Time // the last answer of the source, whatever it said
	value   interface{}
	filterN int
	filter  float64
	filterT time.Time

	forced bool // a value somebody forced is the one people see

	pub     sample
	pubAt   time.Time
	last    time.Time // of the last sample published: the next is never before it
	written time.Time // when the last command for it ended
	since   time.Time // of the current quality and reason
	cut     bool      // bad because the connection was lost, not on its own
}

// sample is one state of a tag.
type sample struct {
	value    interface{}
	quality  int
	reason   string
	message  string
	at       time.Time
	sourceUs int64
	noAlarms bool
	// reading: it is what the last reading is worth, not why there is none.
	reading bool
	// known: it says again what was known, and is no sign of life.
	known bool
}

func newGate(send func(models.TagPayload), alarm func(*models.Tag, interface{}, time.Time, bool),
	rbe func() (time.Duration, float64)) *gate {
	return &gate{points: map[int]*point{}, send: send, alarm: alarm, rbe: rbe, now: time.Now}
}

// configure takes the tags of a configuration. A tag that did not change keeps
// its state; one whose conversion changed has its value worked out again from
// the last reading, for the sources that will not repeat it, and is as good or
// as bad as it was.
//
//nolint:gocyclo // what each change of a tag does to its state
func (g *gate) configure(cfg *Config, topics map[int]string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	old := g.points
	g.points = make(map[int]*point, len(cfg.all))
	now := g.now()
	g.stale = time.Duration(seconds(cfg.Connection()["stale_after_s"]) * float64(time.Second))
	for i := range cfg.all {
		t := &cfg.all[i]
		dt, ok := models.ParseDataType(t.DataType)
		if !ok {
			cfg.Reject(t.ID, ConfigFault("unknown data type %q", t.DataType))
		}
		p := &point{tag: t, topic: topics[t.ID], dt: dt, cfg: scaling.FromTag(t), heard: now, since: now}
		g.points[t.ID] = p
		_, p.forced = t.ForcedNow(now)
		var was *sample
		if q := old[t.ID]; q != nil {
			p.last = q.last
			sameSource := q.tag.Code == t.Code && q.tag.DataType == t.DataType && q.tag.ByteOrder == t.ByteOrder &&
				text(q.tag.JsonPath) == text(t.JsonPath) && !cfg.ConnectionChanged
			switch {
			case sameSource && q.tag.Rev == t.Rev && q.topic == p.topic:
				q.tag = t
				p = q
				g.points[t.ID] = p
			case sameSource:
				p.heard, p.raw, p.rawAt, p.cut, was = q.heard, q.raw, q.rawAt, q.cut, &q.cur
			}
			if p != q && p.raw == nil && q.tag.DataType == t.DataType && reflect.DeepEqual(q.cfg, p.cfg) {
				p.value = q.value // the last value known, until the device answers
			}
		}
		if !cfg.Gateway.Enabled || !t.Enabled {
			g.set(p, sample{value: p.value, quality: models.QualityBad, reason: models.ReasonDisabled, at: now}, false)
			g.force(p, now)
			continue
		}
		if p.cur.reason == models.ReasonDisabled || p.cur.reason == models.ReasonConfig {
			p.cur = sample{} // it is read again: the next reading says how it is
			p.pubAt = time.Time{}
		}
		if was != nil && p.raw != nil {
			g.resume(p, was, now)
		}
		g.force(p, now)
	}
}

// resume gives a tag that was edited the state it had: its last reading, worth
// what the new configuration says, or the reason why there was none.
func (g *gate) resume(p *point, was *sample, now time.Time) {
	if was.reading {
		g.again(p, now, false)
		return
	}
	if s := g.judge(p, p.raw); s.quality != models.QualityBad {
		p.value = s.value
	}
	if was.at.IsZero() || was.reason == models.ReasonDisabled || was.reason == models.ReasonConfig {
		return // it is read again: the next reading says how it is
	}
	g.set(p, sample{value: p.value, quality: was.quality, reason: was.reason, message: was.message, at: now}, false)
}

// reject marks the tags the protocol cannot read as they are configured.
func (g *gate) reject(cfg *Config) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for id, err := range cfg.rejected {
		p := g.points[id]
		if p == nil {
			continue
		}
		reason := models.ReasonConfig
		if r := reasonOf(err); r != models.ReasonDevice {
			reason = r
		}
		g.set(p, sample{value: p.value, quality: models.QualityBad, reason: reason, message: err.Error(), at: g.now()}, false)
	}
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func seconds(v interface{}) float64 {
	f, _ := models.Number(v)
	return max(f, 0)
}

// scanning says that a scan begins, and what it was when it ended: true if a
// command overtook it, and it has to be done again.
func (g *gate) scanning(at time.Time) (overtaken bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	overtaken = g.overtaken
	g.scan, g.overtaken = at, false
	return overtaken
}

// wrote takes note that a command for a tag has ended: what a scan had already
// asked for is no longer true.
func (g *gate) wrote(tag int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if p := g.points[tag]; p != nil {
		p.written = g.now()
	}
}

// report takes a reading and says whether it is the tag's current value: false
// for an event older than what is known already.
func (g *gate) report(r *Reading) (current bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p := g.points[r.Tag]
	if p == nil || p.cur.reason == models.ReasonDisabled {
		return true
	}
	if !r.Event && !r.readBack && !g.scan.IsZero() && !p.written.Before(g.scan) {
		// The scan may have read it before the command.
		g.overtaken = true
		return true
	}
	g.reads++
	now := g.now()
	if r.Reason != models.ReasonStale {
		p.heard = now // what a broker kept from before is not a sign of life
	}
	if r.At.IsZero() {
		r.At = now
	}
	if late := now.Sub(r.At); late < -maxAhead || late > maxAge {
		r.At, r.SourceUs = now, 0
	}
	if r.Event && r.At.Before(p.rawAt) {
		g.past(p, r)
		return false
	}
	p.rawAt = r.At
	if r.Event && r.At.Before(p.cur.at) {
		// It happened before the tag turned bad, and its source has said
		// nothing after it: an entry of the history, and the value of now.
		c := *r
		c.NoAlarms = true // judged as the value of now
		g.past(p, &c)
		c.At, c.SourceUs, c.Event, c.NoAlarms = now, 0, false, r.NoAlarms
		r = &c
	}
	if r.Err == nil {
		p.raw = r
	}
	g.take(p, r)
	return true
}

// past publishes an event of before the current value, for the history. It
// changes nothing of the tag's state; the alarm rules do judge it, at its own
// time: it happened.
func (g *gate) past(p *point, r *Reading) {
	s := g.judge(p, r)
	if s.quality == models.QualityBad || p.forced {
		return
	}
	if !r.NoAlarms {
		g.alarm(p.tag, s.value, s.at, false)
	}
	g.published++
	g.send(models.TagPayload{TagID: p.tag.ID, Value: s.value, Quality: s.quality, Reason: s.reason,
		Timestamp: s.at.UnixMilli(), SourceUs: s.sourceUs, Past: true})
}

// again takes the last reading as if it had just been repeated: what it is
// worth has changed, or it turns out to be still true. alive: its source has
// said so.
func (g *gate) again(p *point, now time.Time, alive bool) {
	r := *p.raw
	r.At, r.SourceUs, r.Event, r.known = now, 0, false, !alive
	g.take(p, &r)
}

// take makes a reading the tag's state.
func (g *gate) take(p *point, r *Reading) {
	s := g.judge(p, r)
	if s.quality == models.QualityBad {
		p.filterN = 0
	} else {
		s.value = g.smooth(p, s.value, r.At)
		p.value = s.value
	}
	p.cut = false
	g.set(p, s, r.Event)
}

// judge works out what a reading is worth.
func (g *gate) judge(p *point, r *Reading) sample {
	s := sample{value: p.value, quality: r.Quality, reason: r.Reason, message: r.Message, at: r.At, sourceUs: r.SourceUs,
		noAlarms: r.NoAlarms, reading: r.Err == nil, known: r.known}
	bad := func(reason, message string) {
		s.quality, s.reason, s.message = models.QualityBad, reason, message
	}
	switch {
	case r.Err != nil:
		bad(reasonOf(r.Err), r.Err.Error())
	case r.Quality == models.QualityBad:
		// The device says its own value is not to be used: the last one that
		// was stays.
		if s.reason == "" {
			s.reason = models.ReasonDevice
		}
	case r.Value == nil:
		bad(models.ReasonNoData, "the device answered with no value")
	default:
		v, err := models.Coerce(r.Value, p.dt)
		if err != nil {
			reason := models.ReasonConfig
			if _, ok := err.(models.NotANumberError); ok {
				reason = models.ReasonSensor
			}
			bad(reason, err.Error())
			break
		}
		res := scaling.Convert(v, &p.cfg)
		if res.Quality == models.QualityBad {
			bad(res.Reason, fmt.Sprintf("the device reads %v", v))
			break
		}
		s.value = res.Value
		if res.Quality > s.quality {
			s.quality, s.reason, s.message = res.Quality, res.Reason, ""
		}
		if s.quality == models.QualityGood {
			s.reason, s.message = "", ""
		}
	}
	return s
}

// Number is what a value of the device is as the history keeps it: of the tag's
// type and in its units. It is for a driver that recovers what its device
// recorded; the values it reads go through Report. false: it is not a number.
func Number(v interface{}, tag *models.Tag) (float64, bool) {
	dt, ok := models.ParseDataType(tag.DataType)
	if !ok || dt.Kind == models.KindString {
		return 0, false
	}
	v, err := models.Coerce(v, dt)
	if err != nil {
		return 0, false
	}
	cfg := scaling.FromTag(tag)
	res := scaling.Convert(v, &cfg)
	if res.Quality == models.QualityBad {
		return 0, false
	}
	return models.Number(res.Value)
}

// smooth is a first-order filter with the tag's time constant, whatever the
// time between two readings.
func (g *gate) smooth(p *point, v interface{}, at time.Time) interface{} {
	if p.tag.FilterS <= 0 || !p.dt.Numeric() {
		return v
	}
	x, ok := models.Number(v)
	if !ok {
		return v
	}
	dt := at.Sub(p.filterT).Seconds()
	if p.filterN == 0 || dt < 0 {
		p.filter = x
	} else {
		p.filter += (x - p.filter) * (1 - math.Exp(-dt/p.tag.FilterS))
	}
	p.filterN, p.filterT = 1, at
	return p.filter
}

// set makes a sample the tag's state, and publishes it if it is news.
func (g *gate) set(p *point, s sample, event bool) { //nolint:gocritic // hugeParam: it is kept
	if s.quality != p.cur.quality || s.reason != p.cur.reason || p.cur.at.IsZero() {
		p.since = g.now()
	}
	p.cur = s
	if p.forced {
		return // what the device says does not go out while a value is forced
	}
	if s.quality != models.QualityBad && s.reason != models.ReasonSimulated && !s.noAlarms {
		g.alarm(p.tag, s.value, s.at, s.reason != models.ReasonStale && !s.known)
	}
	if event || g.news(p, &s) {
		g.publish(p, s)
	}
}

func (g *gate) news(p *point, s *sample) bool {
	if p.pubAt.IsZero() || s.quality != p.pub.quality || s.reason != p.pub.reason {
		return true
	}
	heartbeat, percent := g.rbe()
	if heartbeat == 0 || (heartbeat > 0 && s.quality != models.QualityBad && g.now().Sub(p.pubAt) >= heartbeat) {
		return true
	}
	return !p.near(s.value, p.pub.value, percent)
}

// near reports whether a value is the published one, within the tag's
// deadband: in engineering units, measured from the last value published, so
// that a slow drift is published when it has added up.
func (p *point) near(v, last interface{}, percent float64) bool {
	if v == last {
		return true
	}
	if !p.dt.Numeric() || v == nil || last == nil {
		return false
	}
	a, ok1 := models.Number(v)
	b, ok2 := models.Number(last)
	if !ok1 || !ok2 {
		return false
	}
	band := p.tag.PublishDeadband
	if band == 0 {
		band = math.Abs(b) * percent / 100
	}
	return band > 0 && math.Abs(a-b) < band
}

// publish sends a sample. Whoever keeps the last value of a tag takes nothing
// older than it: a state that follows a value whose time is ahead (a device's
// clock, a forced value repeated a moment ago) comes after it.
func (g *gate) publish(p *point, s sample) { //nolint:gocritic // hugeParam: it is kept
	now := g.now()
	if s.at.Before(p.last) {
		s.at, s.sourceUs = p.last.Add(time.Millisecond), 0
		if now.After(s.at) {
			s.at = now
		}
	}
	p.pub, p.pubAt, p.last = s, now, s.at
	g.published++
	g.send(models.TagPayload{TagID: p.tag.ID, Value: s.value, Quality: s.quality, Reason: s.reason,
		Timestamp: s.at.UnixMilli(), SourceUs: s.sourceUs})
}

// tick looks at what happens without a reading: a source silent for too long,
// a forced value that begins or ends, or is to be repeated.
func (g *gate) tick() {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	for _, p := range g.points {
		g.force(p, now)
		limit := g.stale
		if p.tag.StaleAfterS != nil {
			limit = time.Duration(*p.tag.StaleAfterS) * time.Second
		}
		if limit == 0 || p.cur.quality == models.QualityBad {
			continue
		}
		if now.Sub(p.heard) >= limit {
			s := sample{value: p.value, quality: models.QualityBad, reason: models.ReasonStale, at: now,
				message: fmt.Sprintf("nothing received for %s", limit)}
			g.set(p, s, false)
		}
	}
}

// force puts the value a person chose in place of the device's, or lets the
// device speak again.
func (g *gate) force(p *point, now time.Time) {
	v, on := p.tag.ForcedNow(now)
	switch {
	case on:
		s := sample{value: v, quality: models.QualityGood, reason: models.ReasonManual, at: now}
		repeat, _ := g.rbe()
		if !p.forced || p.pub.value != v || (repeat > 0 && now.Sub(p.pubAt) >= repeat) {
			p.forced = true
			g.publish(p, s)
		}
		// The thresholds are judged on what people see; the health of the
		// device on the device.
		g.alarm(p.tag, v, now, false)
	case p.forced:
		p.forced, p.pubAt = false, time.Time{}
		if !p.cur.at.IsZero() {
			s := p.cur
			s.at, s.sourceUs, s.known = now, 0, true
			g.set(p, s, false)
		} else {
			g.set(p, sample{value: p.value, quality: models.QualityBad, reason: models.ReasonNoData, at: now}, false)
		}
	}
}

// lost turns every tag that is read bad, each with its last value.
func (g *gate) lost(reason, message string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	for _, p := range g.points {
		if p.cur.reason == models.ReasonDisabled || p.cur.reason == models.ReasonConfig {
			continue
		}
		if p.cur.quality != models.QualityBad {
			p.cut = true
		}
		g.set(p, sample{value: p.value, quality: models.QualityBad, reason: reason, message: message, at: now}, false)
	}
}

// back undoes lost, for the tags that nothing else made bad.
func (g *gate) back() {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	for _, p := range g.points {
		if p.cut && p.raw != nil {
			g.again(p, now, false)
		}
	}
}

// silent reports whether nothing at all is heard any more: every tag that is
// read has been silent for longer than its limit.
func (g *gate) silent() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	stale := 0
	for _, p := range g.points {
		switch {
		case p.cur.reason == models.ReasonDisabled, p.cur.reason == models.ReasonConfig:
		case p.cur.quality == models.QualityBad && p.cur.reason == models.ReasonStale:
			stale++
		default:
			return false
		}
	}
	return stale > 0
}

// counts fills in what the diagnostics say of the tags.
func (g *gate) counts(st *Status) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st.Reads, st.Published = g.reads, g.published
	now := g.now()
	for _, p := range g.points {
		c := &st.Tags
		c.Total++
		if _, on := p.tag.Forced(now); on {
			c.Forced++
		}
		switch {
		case p.cur.reason == models.ReasonDisabled:
			c.Disabled++
			continue
		case p.cur.at.IsZero():
			c.Waiting++
			continue
		case p.cur.quality == models.QualityGood:
			c.Good++
			continue
		case p.cur.quality == models.QualityUncertain:
			c.Uncertain++
		default:
			c.Bad++
		}
		if p.cur.reason != models.ReasonSimulated {
			st.Problems = append(st.Problems, Problem{Tag: p.tag.ID, Alias: p.tag.Alias, Address: p.tag.Code,
				Quality: p.cur.quality, Reason: p.cur.reason, Message: p.cur.message, Since: p.since})
		}
	}
}

// sign takes note that a tag's source is alive.
func (g *gate) sign(tag int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if p := g.points[tag]; p != nil {
		p.heard = g.now()
		if p.cur.reason == models.ReasonStale && p.raw != nil {
			g.again(p, p.heard, true)
		}
	}
}
