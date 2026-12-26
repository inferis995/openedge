package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// job is the points of one device that are read together.
type job struct {
	d       *device
	points  []*point
	running atomic.Bool

	// What was asked the last time, and how; flagged says after which values
	// come the status flags.
	asked   []*point
	plan    *bacnet.Plan
	flagged []bool
}

// scan reads the points of a group, every device at the same time. The error
// is of the network, or of all its devices.
func (n *network) scan(ctx context.Context, g *fielddriver.Group) error {
	if _, err := n.open(); err != nil {
		return err
	}
	if err := n.verdict(ctx); err != nil {
		n.failed = true
		return err
	}
	n.mu.Lock()
	v := n.view
	n.mu.Unlock()
	jobs, ok := g.Plan.([]*job)
	if !ok {
		jobs = n.jobs(v, g.Tags)
		g.Plan = jobs
	}
	every := g.Every
	if n.failed {
		// The runtime has made every tag bad, the slow ones and those that
		// report their changes too: all are read, whatever their rate.
		all := make([]*models.Tag, 0, len(v.points))
		for _, p := range v.points {
			all = append(all, p.tag)
		}
		jobs, every, n.failed = n.jobs(v, all), 0, false
	}
	var started sync.WaitGroup
	for _, j := range jobs {
		n.fail(v, j.d, j.points)
		if !n.answers(j.d) || !j.running.CompareAndSwap(false, true) {
			continue
		}
		started.Add(1)
		n.spawn("reading a device", func() {
			defer started.Done()
			defer j.running.Store(false)
			if err := n.read(v, j, n.due(v, j, every)); err != nil {
				n.down(j.d, err, true)
			}
		})
	}
	ended := make(chan struct{})
	go func() { started.Wait(); close(ended) }()
	limit := time.NewTimer(scanLimit)
	defer limit.Stop()
	select {
	case <-ended:
	case <-limit.C:
	case <-ctx.Done():
		return ctx.Err()
	}
	err := n.verdict(ctx)
	n.failed = err != nil
	return err
}

func (n *network) answers(d *device) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return d.up
}

// jobs puts together the points of each device.
func (n *network) jobs(v *view, tags []*models.Tag) []*job {
	n.mu.Lock()
	defer n.mu.Unlock()
	byDevice := map[uint32]*job{}
	var out []*job
	for _, t := range tags {
		p := v.points[t.ID]
		if p == nil {
			continue
		}
		j := byDevice[p.ref.Device]
		if j == nil {
			j = &job{d: n.devices[p.ref.Device]}
			byDevice[p.ref.Device] = j
			out = append(out, j)
		}
		j.points = append(j.points, p)
	}
	return out
}

// due are the points of a job to read now: not those just read when the device
// came back, and not those that report their changes, whose device is known to
// be there.
func (n *network) due(v *view, j *job, every time.Duration) []*point {
	n.out.Lock()
	defer n.out.Unlock()
	now := time.Now()
	covered := n.covered(j.d, now)
	var out []*point
	for _, p := range j.points {
		switch {
		case now.Before(p.notYet):
		case every == 0 || p.read.IsZero():
			out = append(out, p)
		case covered(p):
			if n.current(v) {
				n.r.Heard(p.tag.ID)
			}
		case now.Sub(p.read) >= every/2:
			out = append(out, p)
		}
	}
	return out
}

// current says whether a view is the one in use; the caller holds out.
func (n *network) current(v *view) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.view == v
}

// covered says which points of a device report their changes.
func (n *network) covered(d *device, now time.Time) func(*point) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	on := map[bacnet.ObjectID]bool{}
	for obj, s := range d.subs {
		on[obj] = !s.refused && now.Before(s.until)
	}
	return func(p *point) bool { return reportable(p) && on[p.ref.Object] }
}

// reportable says whether a device can report the changes of a point: of an
// object it reports the present value.
func reportable(p *point) bool { return p.ref.Property == bacnet.PropPresentValue }

// read asks a device for some points and reports them. The error is of the
// device.
func (n *network) read(v *view, j *job, points []*point) error {
	if len(points) == 0 {
		return nil
	}
	c, dev := n.clientAnd(j.d)
	if j.plan == nil || !slices.Equal(points, j.asked) {
		n.plan(j, dev, points)
	}
	start := time.Now()
	res, err := c.Read(v.ctx, dev, j.plan)
	if err == nil {
		var faults map[bacnet.ObjectID]error
		if faults, err = n.faults(v, c, dev, res); err == nil {
			n.report(v, j, points, res, faults, start)
			return nil
		}
	}
	if v.ctx.Err() != nil {
		return nil // another configuration: not the device's doing
	}
	return fmt.Errorf("device %d at %s: %w", j.d.id, dev.Addr, err)
}

// plan works out how to read some points: of a present value, the status flags
// too.
func (n *network) plan(j *job, dev bacnet.Device, points []*point) {
	n.out.Lock()
	defer n.out.Unlock()
	refs := make([]bacnet.PointRef, 0, 2*len(points))
	j.flagged = make([]bool, len(points))
	for i, p := range points {
		refs = append(refs, p.ref)
		if j.flagged[i] = reportable(p) && !p.noFlags; j.flagged[i] {
			refs = append(refs, bacnet.PointRef{Object: p.ref.Object, Property: bacnet.PropStatusFlags})
		}
	}
	j.asked, j.plan = points, bacnet.NewPlan(dev, refs)
}

// faults asks the objects that say they are in fault what is wrong.
func (n *network) faults(v *view, c *bacnet.Client, dev bacnet.Device, res []bacnet.PropertyResult) (map[bacnet.ObjectID]error, error) {
	var refs []bacnet.PointRef
	for i := range res {
		if res[i].Property == bacnet.PropStatusFlags && bacnet.StatusFlagsOf(res[i].Value).Fault {
			refs = append(refs, bacnet.PointRef{Object: res[i].Object, Property: bacnet.PropReliability})
		}
	}
	if len(refs) == 0 {
		return nil, nil
	}
	why, err := c.Read(v.ctx, dev, bacnet.NewPlan(dev, refs))
	if err != nil {
		return nil, err
	}
	out := map[bacnet.ObjectID]error{}
	for i := range why {
		out[why[i].Object] = faultOf(why[i].Value)
	}
	return out, nil
}

// faultOf is what an object in fault says of itself.
func faultOf(reliability interface{}) error {
	r, ok := reliability.(bacnet.Enumerated)
	if !ok || r == bacnet.ReliabilityNone {
		return errors.New("the device says this point is in fault")
	}
	err := fmt.Errorf("the device says this point is in fault: %s", bacnet.ReliabilityName(uint32(r)))
	switch {
	case r <= bacnet.ReliabilityShortedLoop:
		return fielddriver.Fault{Reason: models.ReasonSensor, Err: err}
	case r == bacnet.ReliabilityCommunication:
		return fielddriver.CommFault(err)
	}
	return err
}

// report gives the runtime what was read, in the order of the plan.
func (n *network) report(v *view, j *job, points []*point, res []bacnet.PropertyResult, faults map[bacnet.ObjectID]error, start time.Time) {
	n.out.Lock()
	defer n.out.Unlock()
	if !n.current(v) {
		return
	}
	for _, p := range points {
		p.read = start
	}
	n.found(j.d) // before its values: a point of a device that is down is bad
	for i, p := range points {
		value := res[0]
		res = res[1:]
		var flags bacnet.StatusFlags
		if j.flagged[i] {
			flags = bacnet.StatusFlagsOf(res[0].Value)
			if bacnet.IsMissing(res[0].Err) {
				p.noFlags, j.plan = true, nil
			}
			res = res[1:]
		}
		if errors.Is(value.Err, bacnet.ErrTimeout) {
			p.notYet = time.Now().Add(silentPause)
		}
		// What the device said in the meantime is newer than what was read.
		if p.told.Before(start) {
			n.r.Report(p.reading(value.Value, value.Err, flags, faults[p.ref.Object]))
		}
	}
}

// reading is what the device said of a point; fault, when it was asked, why the
// point is in fault.
func (p *point) reading(value interface{}, err error, flags bacnet.StatusFlags, fault error) fielddriver.Reading {
	r := fielddriver.Reading{Tag: p.tag.ID}
	what := bacnet.PointRef{Device: bacnet.NoDevice, Object: p.ref.Object, Property: p.ref.Property, Index: p.ref.Index}.Code()
	switch {
	case bacnet.IsMissing(err):
		r.Err = fielddriver.ConfigFault("device %d has no %s (%v)", p.ref.Device, what, err)
	case errors.Is(err, bacnet.ErrTimeout):
		r.Err = fielddriver.CommFault(fmt.Errorf("device %d does not answer about %s, and does about the rest", p.ref.Device, what))
	case err != nil:
		r.Err = err
	case flags.Fault:
		if fault != nil {
			p.fault = fault
		} else if p.fault == nil {
			p.fault = faultOf(nil)
		}
		r.Err = p.fault
	default:
		p.fault = nil
		if r.Value, err = bacnet.Plain(value); err != nil {
			r.Err = fielddriver.ConfigFault("%s of device %d: %v", what, p.ref.Device, err)
			break
		}
		p.value = r.Value
		if flags.Overridden || flags.OutOfService {
			// Somebody holds it by hand, at the device or in it.
			r.Quality, r.Reason = models.QualityUncertain, models.ReasonManual
		}
	}
	return r
}

// fail makes points of a device that does not answer bad.
func (n *network) fail(v *view, d *device, points []*point) {
	n.out.Lock()
	defer n.out.Unlock()
	n.mu.Lock()
	silent, err := d.tried && !d.up && n.view == v, d.err
	n.mu.Unlock()
	if !silent {
		return
	}
	var f fielddriver.Fault
	if !errors.As(err, &f) {
		err = fielddriver.CommFault(err)
	}
	for _, p := range points {
		n.r.Report(fielddriver.Reading{Tag: p.tag.ID, Err: err})
	}
}

// onChange takes a change of value a device reports.
func (n *network) onChange(note bacnet.COVNotification) {
	if note.ProcessID != uint32(n.r.GatewayID) {
		return
	}
	n.out.Lock()
	defer n.out.Unlock()
	n.mu.Lock()
	d, v := n.devices[note.Device], n.view
	if d == nil || v == nil {
		n.mu.Unlock()
		return
	}
	up := d.up
	flags := bacnet.StatusFlagsOf(note.Values[bacnet.PropStatusFlags])
	switch {
	case !up:
		d.retryAt = time.Time{} // it is back
	case flags.Fault:
		d.checkAt = time.Time{} // to ask it why
	}
	n.mu.Unlock()
	if !up || flags.Fault {
		n.wake()
	}
	if !up {
		return
	}
	now := time.Now()
	for _, p := range v.byObject[object{note.Device, note.Object}] {
		value, ok := note.Values[p.ref.Property]
		if !ok || p.ref.Index != nil {
			continue
		}
		if flags.Fault {
			p.read = time.Time{}
		}
		p.told = now
		n.r.Report(p.reading(value, nil, flags, nil))
	}
}

// subscribe asks a device to report the changes of its present values, and
// asks again when half of the time it agreed to is left. What it refuses to
// report is read at its rate, and it is asked again when that time is over.
func (n *network) subscribe(v *view, d *device, points []*point) error {
	c, dev := n.clientAnd(d)
	var why error
	refused := 0
	asked := map[bacnet.ObjectID]bool{}
	for _, p := range points {
		obj := p.ref.Object
		if !reportable(p) || asked[obj] {
			continue
		}
		asked[obj] = true
		n.mu.Lock()
		s, off := d.subs[obj], d.noCOV || !d.up
		n.mu.Unlock()
		if off {
			return nil
		}
		now := time.Now()
		if s.refused && now.Before(s.until) {
			refused++
			continue
		}
		if s.until.Sub(now) > n.cfg.COVLifetime/2 {
			continue
		}
		err := c.SubscribeCOV(v.ctx, dev.Addr, uint32(n.r.GatewayID), obj, n.cfg.COVLifetime)
		if v.ctx.Err() != nil {
			return nil
		}
		silent := errors.Is(err, bacnet.ErrTimeout)
		if silent && !c.Answers(v.ctx, dev) {
			return fmt.Errorf("device %d at %s: %w", d.id, dev.Addr, err)
		}
		n.mu.Lock()
		none := bacnet.IsUnsupported(err) || silent && d.subs == nil
		if d.subs == nil {
			d.subs, d.subsAt = map[bacnet.ObjectID]subscription{}, now
		}
		d.subs[obj] = subscription{until: now.Add(n.cfg.COVLifetime), refused: err != nil}
		d.noCOV = none
		n.mu.Unlock()
		if none {
			log.Printf("device %d does not report changes (%v): its points are read at their rate", d.id, err)
			return nil
		}
		if err != nil {
			why = err
			refused++
		}
	}
	if why != nil && refused != d.refused { // d.refused: of the goroutine that tends it
		log.Printf("device %d does not report the changes of %d points (%v): they are read at their rate", d.id, refused, why)
	}
	d.refused = refused
	return nil
}

// check reads the points that report their changes and were read the longest
// ago.
func (n *network) check(v *view, d *device, points []*point) error {
	covered := n.covered(d, time.Now())
	n.out.Lock()
	var old []*point
	for _, p := range points {
		if covered(p) {
			old = append(old, p)
		}
	}
	slices.SortStableFunc(old, func(a, b *point) int { return a.read.Compare(b.read) })
	n.out.Unlock()
	rounds := int(checkAll / checkEvery)
	return n.read(v, &job{d: d}, old[:min(len(old), max(25, (len(old)+rounds-1)/rounds))])
}
