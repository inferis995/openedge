package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

const (
	// A device that does not answer is looked for again after a pause that
	// doubles from the first to the last.
	firstPause = 5 * time.Second
	lastPause  = time.Minute
	// scanLimit is how long a reading waits for the slowest device: the others
	// are due again, and it goes on by itself.
	scanLimit = 2 * time.Second
	// firstAnswer is how long the first reading waits for some device.
	firstAnswer = 10 * time.Second
	// Of the points that report their changes some are read every checkEvery:
	// it finds a device that died, and in checkAll each of the values a lost
	// notification left behind.
	checkEvery = 20 * time.Second
	checkAll   = 5 * time.Minute
	// A device's clock is looked at this often: it changes with the season, or
	// when somebody sets it.
	clockEvery = 15 * time.Minute
	// A point the device is silent about, and only about it, holds back the
	// others each time it is asked for: not more often than this.
	silentPause = 5 * time.Minute
)

var errOff = errors.New("the gateway is switched off, or is not configured properly")

// network is the BACnet network of a gateway: the client, the devices, the
// points the tags read.
type network struct {
	r      *fielddriver.Runtime
	cfg    bacnet.GatewayConfig
	ctx    context.Context
	cancel context.CancelFunc
	work   sync.WaitGroup
	alarms *alarms // nil when the gateway does not take them

	// out is held while values are reported, so that they go out in the order
	// they were read in and none of a previous configuration after it. It is
	// taken before mu.
	out sync.Mutex

	opening sync.Mutex // before mu

	mu      sync.Mutex
	client  *bacnet.Client
	devices map[uint32]*device
	view    *view
	news    chan struct{} // closed, and replaced, when a device answers or stops
	kick    chan struct{}
	failed  bool // the last reading was an error: the runtime made every tag bad

	discovering atomic.Bool
	schedules   sync.Mutex // one schedule job at a time
}

// view is the points of one configuration.
type view struct {
	since    time.Time
	ctx      context.Context
	cancel   context.CancelFunc
	points   map[int]*point // by tag
	byDevice map[uint32][]*point
	byObject map[object][]*point
}

type object struct {
	device uint32
	bacnet.ObjectID
}

// point is what a tag reads. What changes in it is held by network.out.
type point struct {
	tag     *models.Tag
	ref     bacnet.PointRef
	noFlags bool      // the object has no status flags
	read    time.Time // when it was last asked for
	told    time.Time // when the device last gave its value without being asked
	notYet  time.Time // the device was silent about it: not asked before then
	value   interface{}
	fault   error // while the object says it is in fault
}

// device is a device of the network. All but id and fixed is held by
// network.mu.
type device struct {
	id    uint32
	fixed bool // its address is in the configuration

	dev      bacnet.Device // without an address while it is not known
	zone     *time.Location
	clockAt  time.Time // when to look at its clock
	up       bool
	tried    bool // it has been up or down
	err      error
	failures int
	retryAt  time.Time
	tending  bool

	subs    map[bacnet.ObjectID]subscription
	subsAt  time.Time
	noCOV   bool
	refused int // subscriptions
	checkAt time.Time

	fill     bool // what it recorded while it was not read is still there
	trends   []trendLog
	trendsAt time.Time
}

// subscription is one to the changes of an object.
type subscription struct {
	until   time.Time
	refused bool
}

func newNetwork(r *fielddriver.Runtime, cfg *bacnet.GatewayConfig) *network {
	n := &network{r: r, cfg: *cfg, devices: map[uint32]*device{}, news: make(chan struct{}), kick: make(chan struct{}, 1)}
	n.ctx, n.cancel = context.WithCancel(context.Background())
	if cfg.Alarms && r.DB != nil {
		n.alarms = newAlarms(n)
	}
	for id := range cfg.Static {
		n.device(id)
	}
	return n
}

// device finds or makes a device; the caller holds mu, or is alone.
func (n *network) device(id uint32) *device {
	d := n.devices[id]
	if d == nil {
		addr, fixed := n.cfg.Static[id]
		d = &device{id: id, fixed: fixed, dev: bacnet.Device{Instance: id, Addr: addr}, zone: time.Local}
		n.devices[id] = d
	}
	return d
}

// spawn does something of the network's in the background, until it is closed.
func (n *network) spawn(what string, fn func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.ctx.Err() == nil {
		n.work.Go(func() { bg.Guard(what, fn) })
	}
}

func (n *network) close() {
	n.mu.Lock()
	n.cancel()
	c := n.client
	n.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
	n.work.Wait()
}

// configure takes the tags of a configuration.
func (n *network) configure(cfg *fielddriver.Config) {
	v := &view{since: time.Now(), points: map[int]*point{}, byDevice: map[uint32][]*point{}, byObject: map[object][]*point{}}
	v.ctx, v.cancel = context.WithCancel(n.ctx)
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		ref, err := n.pointOf(t)
		if err != nil {
			cfg.Reject(t.ID, err)
			continue
		}
		p := &point{tag: t, ref: ref}
		v.points[t.ID] = p
		v.byDevice[ref.Device] = append(v.byDevice[ref.Device], p)
		o := object{ref.Device, ref.Object}
		v.byObject[o] = append(v.byObject[o], p)
	}
	if len(v.points) == 0 && n.cfg.DefaultDevice != bacnet.NoDevice {
		v.byDevice[n.cfg.DefaultDevice] = nil // without tags, whether it is there is all there is to say
	}
	n.out.Lock()
	defer n.out.Unlock()
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.view != nil {
		n.view.cancel()
	}
	n.view = v
	for id := range v.byDevice {
		n.device(id).checkAt = time.Time{}
	}
	n.wake()
}

// pointOf reads a tag's address.
func (n *network) pointOf(t *models.Tag) (bacnet.PointRef, error) {
	ref, err := n.refOf(t.Code)
	if err != nil {
		return ref, err
	}
	dt, _ := models.ParseDataType(t.DataType)
	return ref, ref.Check(dt)
}

func (n *network) refOf(code string) (bacnet.PointRef, error) {
	ref, err := bacnet.ParsePointRef(code)
	if err == nil && ref.Device == bacnet.NoDevice {
		if ref.Device = n.cfg.DefaultDevice; ref.Device == bacnet.NoDevice {
			err = fmt.Errorf("the address %q does not say which device: write it as 1001/%s, or give the gateway a device_instance", code, code)
		}
	}
	return ref, err
}

// open joins the network, if it has not yet.
func (n *network) open() (*bacnet.Client, error) {
	n.opening.Lock()
	defer n.opening.Unlock()
	if n.client != nil { // it is set here only
		return n.client, nil
	}
	cfg := n.cfg.Config
	cfg.Logf = log.Printf
	c, err := bacnet.NewClient(&cfg)
	if err != nil {
		return nil, err
	}
	c.OnCOV(n.onChange)
	c.OnIAm(n.onIAm)
	if n.alarms != nil {
		c.OnEvent(n.alarms.onNotification)
	}
	known := n.knownDevices()
	n.mu.Lock()
	if n.ctx.Err() != nil {
		n.mu.Unlock()
		_ = c.Close()
		return nil, n.ctx.Err()
	}
	n.client = c
	for id := range known {
		if d := n.device(id); d.dev.Addr.IP == nil {
			d.dev = known[id]
		}
	}
	n.mu.Unlock()
	log.Printf("on the BACnet network at %s", c.LocalAddr())
	n.spawn("the devices", n.keep)
	if n.alarms != nil {
		n.spawn("the alarms", n.alarms.run)
	}
	return c, nil
}

// wake has keep look at the devices now.
func (n *network) wake() {
	select {
	case n.kick <- struct{}{}:
	default:
	}
}

// keep looks after the devices, whatever the rate their points are read at: it
// finds those that do not answer, and keeps the subscriptions of the others.
func (n *network) keep() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		for _, d := range n.toTend(time.Now()) {
			n.spawn("a device", func() {
				defer func() {
					n.mu.Lock()
					d.tending = false
					n.mu.Unlock()
				}()
				n.tend(d)
			})
		}
		select {
		case <-n.ctx.Done():
			return
		case <-tick.C:
		case <-n.kick:
		}
	}
}

func (n *network) toTend(now time.Time) []*device {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []*device
	for id, d := range n.devices {
		points, read := n.view.byDevice[id]
		due := d.retryAt
		if d.up {
			due = d.checkAt
			if read = len(points) > 0 && (n.cfg.COV || d.fill); d.clockAt.Before(due) || !read {
				read, due = true, d.clockAt
			}
		}
		if !read {
			continue
		}
		if !d.tending && !now.Before(due) {
			d.tending = true
			out = append(out, d)
		}
	}
	return out
}

// tend finds a device that does not answer and reads all its points; of one
// that does, it renews the subscriptions and reads the points it has not heard
// of for the longest time.
func (n *network) tend(d *device) {
	n.mu.Lock()
	v, up := n.view, d.up
	n.mu.Unlock()
	points := v.byDevice[d.id]
	until := v.since // its first points: they are read since then
	if !up {
		until = time.Now()
		err := n.reach(d)
		if err == nil && len(points) > 0 {
			err = n.read(v, &job{d: d}, points)
		}
		if err != nil {
			n.down(d, err, false)
			return
		}
		n.found(d)
		n.r.SetConnected(true, nil)
	} else {
		n.lookAtClock(d)
	}
	n.mu.Lock()
	fill := d.fill && len(points) > 0
	d.fill = d.fill && !fill
	n.mu.Unlock()
	if fill {
		n.fillHole(d, until)
	}
	if !n.cfg.COV || len(points) == 0 {
		return
	}
	err := n.subscribe(v, d, points)
	if err == nil && up {
		err = n.check(v, d, points)
	}
	if err != nil {
		n.down(d, err, true)
	}
	n.mu.Lock()
	d.checkAt = time.Now().Add(checkEvery)
	n.mu.Unlock()
}

// reach finds a device: at the address it had, or by asking the network who it
// is.
func (n *network) reach(d *device) error {
	c, dev := n.clientAnd(d)
	if dev.Addr.IP != nil {
		if err := n.probe(c, d, dev); err == nil || d.fixed || n.ctx.Err() != nil {
			return err
		}
	}
	found, err := c.WhoIs(n.ctx, int64(d.id), int64(d.id), n.cfg.Targets, n.cfg.Timeout)
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return fmt.Errorf("device %d does not answer: no device on the network says it has this number", d.id)
	}
	n.remember(&found[0])
	return n.probe(c, d, found[0])
}

// probe asks a device how long a message it takes and what time it has.
func (n *network) probe(c *bacnet.Client, d *device, dev bacnet.Device) error {
	obj := bacnet.ObjectID{Type: bacnet.ObjectDevice, Instance: d.id}
	res, err := c.Read(n.ctx, dev, bacnet.NewPlan(dev, []bacnet.PointRef{{Object: obj, Property: bacnet.PropMaxAPDULength},
		{Object: obj, Property: bacnet.PropLocalDate}, {Object: obj, Property: bacnet.PropLocalTime}}))
	if err != nil {
		return fmt.Errorf("device %d at %s: %w", d.id, dev.Addr, err)
	}
	var e *bacnet.Error
	if errors.As(res[0].Err, &e) && e.Code == bacnet.CodeUnknownObject {
		return fielddriver.ConfigFault("the device at %s is not number %d: correct its address or its number", dev.Addr, d.id)
	}
	if size, ok := res[0].Value.(uint64); ok {
		dev.MaxAPDU = uint32(size)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	d.dev, d.zone, d.clockAt = dev, zoneOf(res[1].Value, res[2].Value, time.Now()), time.Now().Add(clockEvery)
	return nil
}

// lookAtClock looks at the clock of a device that answers, when it is time.
func (n *network) lookAtClock(d *device) {
	c, dev := n.clientAnd(d)
	n.mu.Lock()
	due := !time.Now().Before(d.clockAt)
	if due {
		d.clockAt = time.Now().Add(clockEvery)
	}
	n.mu.Unlock()
	if !due {
		return
	}
	obj := bacnet.ObjectID{Type: bacnet.ObjectDevice, Instance: d.id}
	res, err := c.Read(n.ctx, dev, bacnet.NewPlan(dev, []bacnet.PointRef{{Object: obj, Property: bacnet.PropLocalDate}, {Object: obj, Property: bacnet.PropLocalTime}}))
	if err != nil || res[0].Err != nil || res[1].Err != nil {
		return // the points say whether it answers
	}
	n.mu.Lock()
	d.zone = zoneOf(res[0].Value, res[1].Value, time.Now())
	n.mu.Unlock()
}

// zoneOf is the time zone of a device's clock, from what it shows now: a device
// writes its times without one. A quarter of an hour is what zones differ by at
// least; the rest is the clock's own error.
func zoneOf(date, clock interface{}, now time.Time) *time.Location {
	day, ok1 := date.(bacnet.Date)
	tod, ok2 := clock.(bacnet.Time)
	if !ok1 || !ok2 {
		return time.Local
	}
	stamp := bacnet.TimeStamp{Kind: 2, Date: day, Time: tod}
	shown := stamp.Go(time.UTC)
	offset := shown.Sub(now).Round(15 * time.Minute)
	_, here := now.In(time.Local).Zone()
	if shown.IsZero() || offset.Abs() > 14*time.Hour || offset == time.Duration(here)*time.Second {
		return time.Local
	}
	return time.FixedZone("device", int(offset/time.Second))
}

// found makes a device one that answers.
func (n *network) found(d *device) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if d.up {
		return
	}
	d.up, d.tried, d.fill, d.err, d.failures = true, true, true, nil, 0
	log.Printf("device %d answers at %s", d.id, d.dev.Addr)
	n.changed()
}

// down makes a device one that does not, and its points with it. was is
// whether it answered for the caller: of two that find it silent, one says so.
func (n *network) down(d *device, err error, was bool) {
	n.mu.Lock()
	if d.up != was || n.ctx.Err() != nil {
		n.mu.Unlock()
		return
	}
	if was || !d.tried {
		log.Printf("device %d: %v", d.id, err)
	}
	d.up, d.tried, d.err = false, true, err
	d.subs, d.noCOV = nil, false
	d.retryAt = time.Now().Add(min(firstPause<<min(d.failures, 8), lastPause))
	d.failures++
	v := n.view
	n.changed()
	n.mu.Unlock()
	n.fail(v, d, v.byDevice[d.id])
}

// changed tells who waits that a device answers or stopped; the caller holds
// mu.
func (n *network) changed() {
	close(n.news)
	n.news = make(chan struct{})
}

// onIAm hears a device that announces itself. One that had stopped is back; one
// that answered and speaks unasked has restarted, and forgotten the
// subscriptions.
func (n *network) onIAm(dev bacnet.Device, asked bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	d := n.devices[dev.Instance]
	switch {
	case d == nil:
		return
	case !d.up:
		if !d.fixed {
			d.dev = dev
		}
		d.retryAt = time.Time{}
	case !asked && time.Since(d.subsAt) > time.Minute:
		d.subs, d.noCOV, d.checkAt = nil, false, time.Time{}
	default:
		return
	}
	n.wake()
}

// clientAnd is the client and a device's address.
func (n *network) clientAnd(d *device) (*bacnet.Client, bacnet.Device) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.client, d.dev
}

func (n *network) zone(id uint32) *time.Location {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.device(id).zone
}

// speak is a device to speak with now, which maybe no tag reads: nobody looks
// after such a one, and it is looked for here.
func (n *network) speak(id uint32) (*bacnet.Client, bacnet.Device, error) {
	c, err := n.open()
	if err != nil {
		return nil, bacnet.Device{}, err
	}
	n.mu.Lock()
	d := n.device(id)
	_, read := n.view.byDevice[id]
	n.mu.Unlock()
	if read {
		return n.answering(id)
	}
	err = n.reach(d)
	_, dev := n.clientAnd(d)
	return c, dev, err
}

// answering is a device some tag reads, to speak with now.
func (n *network) answering(id uint32) (*bacnet.Client, bacnet.Device, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	d := n.devices[id]
	switch {
	case !d.up && d.err != nil:
		return nil, bacnet.Device{}, d.err
	case !d.up:
		return nil, bacnet.Device{}, fmt.Errorf("device %d has not answered yet", id)
	}
	return n.client, d.dev, nil
}

// verdict is nil when some device answers, or none is read. While it is not
// known yet, it waits.
func (n *network) verdict(ctx context.Context) error {
	limit := time.NewTimer(firstAnswer)
	defer limit.Stop()
	for {
		n.mu.Lock()
		news, waiting, silent := n.news, false, []*device{}
		up := len(n.view.byDevice) == 0
		for id := range n.view.byDevice {
			d := n.devices[id]
			up, waiting = up || d.up, waiting || !d.tried
			silent = append(silent, d)
		}
		var err error
		if !up && !waiting {
			slices.SortFunc(silent, func(a, b *device) int { return cmp.Compare(a.id, b.id) })
			if err = silent[0].err; len(silent) > 1 {
				err = fmt.Errorf("none of the %d devices answers; the first: %w", len(silent), err)
			}
		}
		n.mu.Unlock()
		if up || err != nil {
			return err
		}
		select {
		case <-news:
		case <-limit.C:
			return errors.New("no device has answered yet")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
