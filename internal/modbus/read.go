package modbus

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"time"
)

// failurePause is the refusedPause of an address at which the device says that
// it failed, which may pass.
const failurePause = 10 * time.Second

// unit is what is known of a device of the line.
type unit struct {
	answers bool // the last time it was asked
	// err is why it is asked rarely: the last time, at asked, it did not
	// answer.
	err   error
	asked time.Time
	// probe is the place asked for next, to see whether it is there.
	probe int
}

// Plan is what is read together: the blocks, and what the devices made of
// them.
type Plan struct {
	items []Item
	units []*unitPlan
}

type unitPlan struct {
	number byte
	tables []*tablePlan
}

type tablePlan struct {
	table Table
	spans []*span
	// blocks are nil when they have to be worked out.
	blocks []*block
}

// block is what one request reads.
type block struct {
	spans []*span
	read  bool // it has been, as it is
	// missed is how many times in a row nothing came of it.
	missed int
}

// span is a place that is read: the items on it have the same address and
// size.
type span struct {
	start, count int
	items        []int
	// err is why it is asked by itself, and rarely.
	err  error
	next time.Time
	// apart: it does not go in one request with the places before it.
	apart bool
}

func (s *span) end() int { return s.start + s.count }

// Result is the value of an item, or why there is none.
type Result struct {
	Value interface{}
	Err   error
}

// NewPlan groups what is to be read. The results of Read are in the order of
// the items.
func (c *Client) NewPlan(items []Item) *Plan {
	p := &Plan{items: items}
	units := map[byte]*unitPlan{}
	tables := map[[2]byte]*tablePlan{}
	spans := map[[4]int]*span{}
	for i := range items {
		it := &items[i]
		number, _ := c.of(it)
		u := units[number]
		if u == nil {
			u = &unitPlan{number: number}
			units[number] = u
			p.units = append(p.units, u)
		}
		t := tables[[2]byte{number, byte(it.Table)}]
		if t == nil {
			t = &tablePlan{table: it.Table}
			tables[[2]byte{number, byte(it.Table)}] = t
			u.tables = append(u.tables, t)
		}
		key := [4]int{int(number), int(it.Table), it.Number, it.registers()}
		s := spans[key]
		if s == nil {
			s = &span{start: it.Number, count: it.registers()}
			spans[key] = s
			t.spans = append(t.spans, s)
		}
		s.items = append(s.items, i)
	}
	for _, t := range tables {
		sort.Slice(t.spans, func(i, j int) bool {
			a, b := t.spans[i], t.spans[j]
			return a.start < b.start || a.start == b.start && a.count < b.count
		})
	}
	return p
}

// group works out the blocks: places near each other in one request, as far as
// the device gives them.
func (c *Client) group(t *tablePlan) {
	limit, gap := c.limits(t.table)
	t.blocks = nil
	var b *block
	end := 0
	for _, s := range t.spans {
		switch {
		case s.err != nil:
			b = nil
			continue
		case b == nil, s.apart, s.start > end+gap, max(end, s.end())-b.spans[0].start > limit:
			b, end = &block{}, 0
			t.blocks = append(t.blocks, b)
		}
		b.spans = append(b.spans, s)
		end = max(end, s.end())
	}
}

func (c *Client) limits(t Table) (most, gap int) {
	if t.bits() {
		return 16 * c.cfg.MaxRegisters, 16 * c.cfg.MaxGap
	}
	return c.cfg.MaxRegisters, c.cfg.MaxGap
}

// enoughSilence is how many units may be silent, with no other answering,
// before a reading gives up: the rest is for the next one.
const enoughSilence = 3

// Read reads a plan and reports every item of it once, by its index, a unit at
// a time. What the devices refuse, and the units that do not answer, cost their
// own items only: an error is of the connection, or of all the units. One plan
// at a time.
func (c *Client) Read(ctx context.Context, p *Plan, report func(item int, r Result)) error {
	out := make([]Result, len(p.items))
	tell := func(u *unitPlan) {
		for _, t := range u.tables {
			for _, s := range t.spans {
				for _, i := range s.items {
					report(i, out[i])
				}
			}
		}
	}
	silent := 0
	var last error
	read := func(u *unitPlan) error {
		st, start := c.unit(u.number), time.Now()
		if err := (&reader{c: c, u: u, unit: st, items: p.items, out: out}).all(ctx); err != nil {
			return err
		}
		if last = st.err; last != nil {
			silent++
			st.asked = time.Now()
			// The silent ones take a tenth of the time, however many they are.
			c.probeAt = st.asked.Add(max(10*time.Since(start), time.Second))
		}
		tell(u)
		return nil
	}
	skip := func(u *unitPlan) {
		u.fail(out, c.unit(u.number).err)
		tell(u)
	}
	var waiting *unitPlan // the silent unit that was asked the longest ago
	for _, u := range p.units {
		if st := c.unit(u.number); st.err != nil {
			switch {
			case waiting == nil:
				waiting = u
			case st.asked.Before(c.unit(waiting.number).asked):
				skip(waiting)
				waiting = u
			default:
				skip(u)
			}
			continue
		}
		if err := read(u); err != nil {
			return err
		}
		if silent == enoughSilence && !c.anybody() {
			break
		}
	}
	if waiting != nil {
		// When nobody answers there is no one to slow down.
		if silent == 0 && (!c.anybody() || !time.Now().Before(c.probeAt)) {
			if err := read(waiting); err != nil {
				return err
			}
		} else {
			skip(waiting)
		}
	}
	if silent > 0 && !c.anybody() {
		// The connection may be one that is not there any more.
		c.reconnect()
		return last
	}
	return nil
}

// Ping asks for nothing but an answer: the state of a connection on which
// nothing is read.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.read(ctx, c.cfg.Unit, Holding, 0, 1)
	if silence(err) {
		c.reconnect()
	}
	if lost(err) || silence(err) {
		return err
	}
	return nil // it refuses, so it is there
}

// Forget forgets who answered and who did not: the units that are read may not
// be the same any more.
func (c *Client) Forget() { c.units = map[byte]*unit{} }

func (c *Client) unit(number byte) *unit {
	u := c.units[number]
	if u == nil {
		u = &unit{}
		c.units[number] = u
	}
	return u
}

// anybody says whether a unit, of this plan or another, answered the last
// time.
func (c *Client) anybody() bool {
	for _, u := range c.units {
		if u.answers {
			return true
		}
	}
	return false
}

func (u *unitPlan) fail(out []Result, err error) {
	for _, t := range u.tables {
		for _, s := range t.spans {
			s.fail(out, err)
		}
	}
}

func (s *span) fail(out []Result, err error) {
	for _, i := range s.items {
		out[i] = Result{Err: err}
	}
}

// refuse leaves a place out of the blocks, until next.
func (s *span) refuse(out []Result, err error, next time.Time) {
	s.fail(out, err)
	s.err, s.next = err, next
}

// silence says whether nobody answered, or the converter says so.
func silence(err error) bool {
	var none NoAnswerError
	var e Exception
	return errors.As(err, &none) || errors.As(err, &e) && (e.Code == 10 || e.Code == 11)
}

func wrong(err error) bool {
	var bad BadAnswerError
	return errors.As(err, &bad)
}

// lost says whether the connection failed, and not a unit.
func lost(err error) bool {
	var e Exception
	return err != nil && !silence(err) && !wrong(err) && !errors.As(err, &e)
}

// reader is one reading of one unit.
type reader struct {
	c     *Client
	u     *unitPlan
	unit  *unit
	items []Item
	out   []Result
	asked bool // something, in this reading
	// alive: it answered, and has not been silent since.
	alive bool
}

func (r *reader) all(ctx context.Context) error {
	if r.unit.err != nil {
		if there, err := r.isThere(ctx); err != nil || !there {
			return err
		}
	}
	for _, t := range r.u.tables {
		if t.blocks == nil {
			r.c.group(t)
		}
		for _, b := range t.blocks {
			if err := r.block(ctx, t, b); err != nil || r.unit.err != nil {
				return err
			}
		}
		if err := r.refused(ctx, t); err != nil || r.unit.err != nil {
			return err
		}
	}
	if !r.asked {
		// All it has was refused, and is not asked for: is the unit there?
		_, err := r.isThere(ctx)
		return err
	}
	return nil
}

func (r *reader) heard() {
	r.alive = true
	r.unit.answers, r.unit.err = true, nil
}

// isThere asks a unit for one place, to see whether it answers. Each time it
// is another: it may be the address at which this device says nothing.
func (r *reader) isThere(ctx context.Context) (bool, error) {
	type place struct {
		t Table
		s *span
	}
	var good, bad []place
	for _, t := range r.u.tables {
		for _, s := range t.spans {
			if s.err == nil {
				good = append(good, place{t.table, s})
			} else {
				bad = append(bad, place{t.table, s})
			}
		}
	}
	if len(good) == 0 {
		good = bad
	}
	at := good[len(good)-1-r.unit.probe%len(good)]
	r.unit.probe++
	_, err := r.c.read(ctx, r.u.number, at.t, at.s.start, at.s.count)
	if lost(err) {
		return false, err
	}
	if !silence(err) {
		r.heard()
		return true, nil
	}
	r.unit.answers, r.unit.err = false, err
	r.u.fail(r.out, err)
	return false, nil
}

// block reads a block. After it r.unit.err says whether the unit is silent.
func (r *reader) block(ctx context.Context, t *tablePlan, b *block) error {
	err := r.ask(ctx, t, b)
	if silence(err) || wrong(err) {
		if !r.alive {
			if there, terr := r.isThere(ctx); terr != nil || !there {
				return terr
			}
		}
		// The unit is there, and an answer can be lost on the way.
		r.alive = false
		if err = r.ask(ctx, t, b); silence(err) || wrong(err) {
			r.mute(t, b, err)
			return nil
		}
	}
	if lost(err) {
		return err
	}
	r.heard()
	if err == nil {
		b.read, b.missed = true, 0
		return nil
	}
	for _, s := range b.spans {
		s.fail(r.out, err)
	}
	var refusal Exception
	errors.As(err, &refusal)
	pause := r.c.refusedPause
	switch refusal.Code {
	case 1: // not an address: the whole table
	case 2, 3, 4:
		if len(b.spans) > 1 {
			return r.split(ctx, t, b.spans)
		}
		if refusal.Code == 4 {
			pause = min(pause, failurePause)
		}
	default:
		return nil // busy: it is asked again at the next reading
	}
	for _, s := range b.spans {
		s.refuse(r.out, err, time.Now().Add(pause))
	}
	t.blocks = nil
	return nil
}

// split reads the two halves of a block that was refused, and so on until the
// address that the device does not have. The next readings go around it.
func (r *reader) split(ctx context.Context, t *tablePlan, spans []*span) error {
	t.blocks = nil
	half := len(spans) / 2
	for _, part := range [][]*span{spans[:half], spans[half:]} {
		if err := r.block(ctx, t, &block{spans: part}); err != nil || r.unit.err != nil {
			return err
		}
	}
	for _, s := range spans {
		if s.err != nil {
			return nil //nolint:nilerr // it is the address's error, found
		}
	}
	// Each half is good: what the device does not have is between them.
	spans[half].apart = true
	return nil
}

// missesOfNoise is how many times in a row nothing may come of a block that
// was read before, and it is the line.
const missesOfNoise = 3

// mute is a block at which a unit that is there says nothing, or nothing that
// can be used. To look for the address takes a wait for every question, so that
// each reading cuts it only once.
func (r *reader) mute(t *tablePlan, b *block, err error) {
	for _, s := range b.spans {
		s.fail(r.out, err)
	}
	if b.missed++; b.read && b.missed < missesOfNoise {
		return
	}
	t.blocks = nil
	if n := len(b.spans); n > 1 {
		b.spans[n/2].apart = true
		return
	}
	b.spans[0].refuse(r.out, err, time.Now().Add(r.c.refusedPause))
	// Found: what was cut to find it can be one again.
	for _, s := range t.spans {
		s.apart = false
	}
}

// refused asks for the place left out that has waited the longest, if its time
// has come. If the device has it now it may have the others too, and they are
// all tried again, together, at the next reading.
func (r *reader) refused(ctx context.Context, t *tablePlan) error {
	var due *span
	for _, s := range t.spans {
		if s.err == nil {
			continue
		}
		s.fail(r.out, s.err)
		if !time.Now().Before(s.next) && (due == nil || s.next.Before(due.next)) {
			due = s
		}
	}
	if due == nil {
		return nil
	}
	was := due.err
	due.err = nil
	if err := r.block(ctx, t, &block{spans: []*span{due}}); err != nil || r.unit.err != nil {
		due.err = was
		return err
	}
	if due.err != nil {
		return nil //nolint:nilerr // it is the address's error, still
	}
	t.blocks = nil
	for _, s := range t.spans {
		if errors.Is(s.err, was) && !silence(was) && !wrong(was) {
			s.err = nil
		}
	}
	return nil
}

// ask sends the request of a block and gives its items their values.
func (r *reader) ask(ctx context.Context, t *tablePlan, b *block) error {
	start, end, width := b.spans[0].start, 0, 2
	for _, s := range b.spans {
		end = max(end, s.end())
	}
	if t.table.bits() {
		width = 1
	}
	r.asked = true
	raw, err := r.c.read(ctx, r.u.number, t.table, start, end-start)
	if err != nil {
		return err
	}
	for _, s := range b.spans {
		for _, i := range s.items {
			it := &r.items[i]
			_, order := r.c.of(it)
			r.out[i] = Result{Value: it.decode(raw[(s.start-start)*width:], order)}
		}
	}
	return nil
}

// ReadRegisters reads holding registers of the gateway's unit, as many as they
// are, in the requests it takes.
func (c *Client) ReadRegisters(ctx context.Context, start, count int) ([]uint16, error) {
	out := make([]uint16, 0, count)
	for len(out) < count {
		raw, err := c.read(ctx, c.cfg.Unit, Holding, start+len(out), min(count-len(out), c.cfg.MaxRegisters))
		if err != nil {
			return nil, err
		}
		for ; len(raw) > 0; raw = raw[2:] {
			out = append(out, binary.BigEndian.Uint16(raw))
		}
	}
	return out, nil
}

func (c *Client) read(ctx context.Context, unit byte, t Table, start, count int) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.readLocked(ctx, unit, t, start, count)
}

// readLocked reads places of a table: two bytes for each register, one for
// each bit.
func (c *Client) readLocked(ctx context.Context, unit byte, t Table, start, count int) ([]byte, error) {
	size := 2 * count
	if t.bits() {
		size = (count + 7) / 8
	}
	data := binary.BigEndian.AppendUint16(place(start), uint16(count))
	answer, err := c.request(ctx, unit, byte(t), data, 1+size)
	if err != nil {
		return nil, err
	}
	if int(answer[0]) != size {
		return nil, BadAnswerError{fmt.Sprintf("it says %d bytes, and has %d", answer[0], size)}
	}
	raw := answer[1:]
	if !t.bits() {
		return raw, nil
	}
	bits := make([]byte, count)
	for i := range bits {
		bits[i] = raw[i/8] >> (i % 8) & 1
	}
	return bits, nil
}
