package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// covSafetyPoll is how often a point that reports by change of value is read
// all the same: a lost notification (UDP) must not leave a value stale for
// longer than this.
const covSafetyPoll = 5 * time.Minute

// devicePollers is how many devices are read at once.
const devicePollers = 8

type point struct {
	tag      *models.Tag
	ref      bacnet.PointRef
	err      error // the tag code does not name a point
	reported bool  // err already reported

	lastRead time.Time // last value, by poll or by notification
}

type objKey struct {
	device uint32
	obj    bacnet.ObjectID
}

type deviceState struct {
	dev         bacnet.Device
	known       bool // dev.Addr is good
	static      bool // the address is configured, not discovered
	rpm         bool // ReadPropertyMultiple works
	failures    int
	up          bool // answered the last poll
	nextResolve time.Time
	lastErr     string
}

// network is the BACnet side of a gateway: the client, what is known of the
// devices on the network, the points the tags read, and the change-of-value
// subscriptions.
type network struct {
	d *Driver

	mu        sync.Mutex
	client    *bacnet.Client
	clientKey string
	clientErr error
	cfg       bacnetConfig
	byDevice  map[uint32][]*point
	byObject  map[objKey][]*point
	devices   map[uint32]*deviceState
	covUntil  map[objKey]time.Time
	covBroken map[objKey]bool
}

func newNetwork(d *Driver) *network {
	return &network{d: d, devices: map[uint32]*deviceState{}, covUntil: map[objKey]time.Time{}, covBroken: map[objKey]bool{}}
}

func clientKey(c *bacnetConfig) string {
	return fmt.Sprintf("%s|%s|%s|%s|%s|%d", c.LocalAddr, c.Broadcast, c.BBMD, c.BBMDTTL, c.Timeout, c.Retries)
}

// configure takes a newly loaded gateway: the points its tags name, the
// devices it knows, and a new client when the network settings changed.
func (n *network) configure(cfg *GatewayConfig) error {
	byDevice := map[uint32][]*point{}
	byObject := map[objKey][]*point{}
	var bad []*point
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		p := &point{tag: t}
		p.ref, p.err = bacnet.ParsePointRef(t.Code)
		if p.err == nil && p.ref.Device == bacnet.NoDevice {
			p.ref.Device = cfg.BACnet.DefaultDevice
			if p.ref.Device == bacnet.NoDevice {
				p.err = fmt.Errorf("tag %q names no device and the gateway has no device_instance", t.Code)
			}
		}
		if p.err != nil {
			bad = append(bad, p)
			continue
		}
		byDevice[p.ref.Device] = append(byDevice[p.ref.Device], p)
		k := objKey{p.ref.Device, p.ref.Object}
		byObject[k] = append(byObject[k], p)
	}
	known := n.d.knownAddresses()

	n.mu.Lock()
	old := n.client
	key := clientKey(&cfg.BACnet)
	recreate := key != n.clientKey || n.client == nil
	n.cfg = cfg.BACnet
	n.byDevice, n.byObject = byDevice, byObject
	for inst := range byDevice {
		if _, ok := n.devices[inst]; !ok {
			n.devices[inst] = &deviceState{dev: bacnet.Device{Instance: inst}, rpm: true}
		}
	}
	// Every device this gateway has found, not only those with tags: their
	// alarms are watched too.
	for inst, dev := range known {
		if _, ok := n.devices[inst]; !ok {
			n.devices[inst] = &deviceState{dev: dev, known: true, rpm: true}
		}
	}
	for inst, st := range n.devices {
		if a, ok := cfg.BACnet.Static[inst]; ok {
			st.dev.Addr, st.known, st.static = a, true, true
		} else if st.static {
			st.known, st.static = false, false
		}
		if !st.known {
			if k, ok := known[inst]; ok {
				st.dev, st.known = k, true
			}
		}
	}
	if recreate {
		n.client, n.clientKey, n.clientErr = nil, "", nil
	}
	n.mu.Unlock()

	for _, p := range bad {
		log.Printf("%s tag %d (%s): %v", logPrefix, p.tag.ID, p.tag.Alias, p.err)
		n.d.report(p.tag, nil, qualityBad, time.Now())
	}
	if recreate {
		if old != nil {
			_ = old.Close()
		}
		return n.ensureClient()
	}
	return nil
}

// ensureClient opens the client if it is not open: the port may have been
// busy at the last attempt.
func (n *network) ensureClient() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.client != nil {
		return nil
	}
	c, err := bacnet.NewClient(&bacnet.Config{
		LocalAddr:     n.cfg.LocalAddr,
		BroadcastAddr: n.cfg.Broadcast,
		BBMD:          n.cfg.BBMD,
		BBMDTTL:       n.cfg.BBMDTTL,
		Timeout:       n.cfg.Timeout,
		Retries:       n.cfg.Retries,
		Logf: func(f string, a ...interface{}) {
			log.Printf(logPrefix+" "+f, a...)
		},
	})
	if err != nil {
		n.clientErr = err
		return err
	}
	c.OnCOV(n.onCOV)
	if n.d.alarms != nil {
		c.OnEvent(n.d.alarms.onNotification)
	}
	n.client, n.clientKey, n.clientErr = c, clientKey(&n.cfg), nil
	log.Printf("%s listening on %s", logPrefix, c.LocalAddr())
	return nil
}

func (n *network) currentClient() (*bacnet.Client, bacnetConfig) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.client, n.cfg
}

func (n *network) close() {
	n.mu.Lock()
	c := n.client
	n.client = nil
	n.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}

// learn records a device's address, as an I-Am gave it.
func (n *network) learn(dev bacnet.Device) {
	n.mu.Lock()
	defer n.mu.Unlock()
	st, ok := n.devices[dev.Instance]
	if !ok {
		st = &deviceState{rpm: true}
		n.devices[dev.Instance] = st
	}
	if st.static {
		st.dev.MaxAPDU, st.dev.Segmentation, st.dev.VendorID = dev.MaxAPDU, dev.Segmentation, dev.VendorID
		return
	}
	st.dev, st.known = dev, true
}

// poll reads every device that has tags, a few devices at a time.
func (n *network) poll(ctx context.Context) {
	if err := n.ensureClient(); err != nil {
		n.mu.Lock()
		var all []*point
		for _, ps := range n.byDevice {
			all = append(all, ps...)
		}
		n.mu.Unlock()
		log.Printf("%s %v", logPrefix, err)
		for _, p := range all {
			n.d.report(p.tag, nil, qualityBad, time.Now())
		}
		n.d.setConnected(false)
		return
	}
	n.mu.Lock()
	insts := make([]uint32, 0, len(n.byDevice))
	for inst := range n.byDevice {
		insts = append(insts, inst)
	}
	n.mu.Unlock()
	sort.Slice(insts, func(i, j int) bool { return insts[i] < insts[j] })
	if len(insts) == 0 {
		n.d.setConnected(true)
		return
	}

	var wg sync.WaitGroup
	var answered sync.Map
	sem := make(chan struct{}, devicePollers)
	for _, inst := range insts {
		wg.Add(1)
		sem <- struct{}{}
		go func(inst uint32) {
			defer wg.Done()
			defer func() { <-sem }()
			if n.pollDevice(ctx, inst) {
				answered.Store(inst, true)
			}
		}(inst)
	}
	wg.Wait()
	any := false
	answered.Range(func(_, _ interface{}) bool { any = true; return false })
	n.d.setConnected(any)
}

// resolve finds a device's address with a Who-Is for it alone, sent to the
// broadcast and to every configured target.
func (n *network) resolve(ctx context.Context, c *bacnet.Client, inst uint32) (*deviceState, error) {
	n.mu.Lock()
	st := n.devices[inst]
	cfg := n.cfg
	if st == nil {
		st = &deviceState{dev: bacnet.Device{Instance: inst}, rpm: true}
		n.devices[inst] = st
	}
	if st.known {
		n.mu.Unlock()
		return st, nil
	}
	if time.Now().Before(st.nextResolve) {
		err := errors.New(st.lastErr)
		n.mu.Unlock()
		return nil, err
	}
	n.mu.Unlock()

	devs, err := c.WhoIs(ctx, int64(inst), int64(inst), cfg.Targets, cfg.Timeout)
	if err == nil && len(devs) == 0 {
		err = fmt.Errorf("device %d does not answer Who-Is", inst)
	}
	if err != nil {
		n.mu.Lock()
		st.failures++
		st.lastErr = err.Error()
		st.nextResolve = time.Now().Add(backoff(st.failures))
		n.mu.Unlock()
		return nil, err
	}
	n.learn(devs[0])
	n.mu.Lock()
	st = n.devices[inst]
	n.mu.Unlock()
	go n.d.rememberDevice(devs[0])
	return st, nil
}

func backoff(failures int) time.Duration {
	d := time.Duration(failures) * 10 * time.Second
	if d > 5*time.Minute {
		d = 5 * time.Minute
	}
	return d
}

type readKey struct {
	obj   bacnet.ObjectID
	prop  uint32
	index int64
}

func keyOf(obj bacnet.ObjectID, prop uint32, idx *uint32) readKey {
	k := readKey{obj: obj, prop: prop, index: -1}
	if idx != nil {
		k.index = int64(*idx)
	}
	return k
}

// pollDevice reads one device's points and reports them. It returns whether
// the device answered.
func (n *network) pollDevice(ctx context.Context, inst uint32) bool {
	c, cfg := n.currentClient()
	if c == nil {
		return false
	}
	// The moment the device is asked: what it answers is stamped from here
	// on, what its trend logs kept before here can fill a hole.
	asked := time.Now()
	points, due := n.duePoints(inst, &cfg)
	st, err := n.resolve(ctx, c, inst)
	if err != nil {
		n.markDown(inst)
		n.fail(points, err)
		return false
	}
	if cfg.COV {
		n.subscribe(ctx, c, st, points, &cfg)
	}
	if len(due) == 0 {
		return true
	}
	n.mu.Lock()
	dev, rpm := st.dev, st.rpm
	n.mu.Unlock()
	results, rpm, err := c.ReadMany(ctx, dev, readRequests(due), rpm)
	n.mu.Lock()
	st.rpm = rpm
	n.mu.Unlock()
	if err != nil && len(results) == 0 {
		n.mu.Lock()
		st.failures++
		st.lastErr = err.Error()
		if st.failures >= 3 && !st.static {
			// It may have moved: find it again, not before the backoff.
			st.known = false
			st.nextResolve = time.Now().Add(backoff(st.failures))
		}
		st.up = false
		n.mu.Unlock()
		n.fail(due, err)
		return false
	}
	n.mu.Lock()
	st.failures = 0
	back := !st.up
	st.up = true
	n.mu.Unlock()
	n.reportResults(due, results, err)
	if back {
		n.d.trends.deviceBack(inst, asked)
	}
	return true
}

// markDown records that the device did not answer.
func (n *network) markDown(inst uint32) {
	n.mu.Lock()
	if st := n.devices[inst]; st != nil {
		st.up = false
	}
	n.mu.Unlock()
}

// duePoints are a device's points, and those of them to read now: a point
// that reports by change of value is read only every covSafetyPoll.
func (n *network) duePoints(inst uint32, cfg *bacnetConfig) (points, due []*point) {
	n.mu.Lock()
	defer n.mu.Unlock()
	points = n.byDevice[inst]
	now := time.Now()
	for _, p := range points {
		k := objKey{inst, p.ref.Object}
		viaCOV := cfg.COV && p.ref.Property == bacnet.PropPresentValue && p.ref.Index == nil &&
			n.covUntil[k].After(now) && !n.covBroken[k]
		if viaCOV && now.Sub(p.lastRead) < covSafetyPoll {
			continue
		}
		due = append(due, p)
	}
	return points, due
}

// readRequests is one request entry per object: the properties its tags
// read, and the status flags with a present value.
func readRequests(due []*point) []bacnet.ReadRequest {
	var reqs []bacnet.ReadRequest
	index := map[bacnet.ObjectID]int{}
	seen := map[readKey]bool{}
	add := func(i int, obj bacnet.ObjectID, prop uint32, idx *uint32) {
		k := keyOf(obj, prop, idx)
		if !seen[k] {
			seen[k] = true
			reqs[i].Properties = append(reqs[i].Properties, bacnet.PropertyRef{Property: prop, Index: idx})
		}
	}
	for _, p := range due {
		i, ok := index[p.ref.Object]
		if !ok {
			i = len(reqs)
			index[p.ref.Object] = i
			reqs = append(reqs, bacnet.ReadRequest{Object: p.ref.Object})
		}
		add(i, p.ref.Object, p.ref.Property, p.ref.Index)
		if p.ref.Property == bacnet.PropPresentValue {
			add(i, p.ref.Object, bacnet.PropStatusFlags, nil)
		}
	}
	return reqs
}

// reportResults publishes what was read for each point; a point the answer
// does not cover is bad, with the request's error.
func (n *network) reportResults(due []*point, results []bacnet.PropertyResult, reqErr error) {
	got := make(map[readKey]*bacnet.PropertyResult, len(results))
	for i := range results {
		r := &results[i]
		got[keyOf(r.Object, r.Property, r.Index)] = r
	}
	ts := time.Now()
	for _, p := range due {
		r, ok := got[keyOf(p.ref.Object, p.ref.Property, p.ref.Index)]
		switch {
		case !ok:
			n.reportErr(p, reqErr)
			continue
		case r.Err != nil:
			n.reportErr(p, r.Err)
			continue
		}
		v, cerr := tagValue(r.Value, p.tag.DataType)
		if cerr != nil {
			n.reportErr(p, cerr)
			continue
		}
		q := qualityGood
		if p.ref.Property == bacnet.PropPresentValue {
			if f, ok := got[keyOf(p.ref.Object, bacnet.PropStatusFlags, nil)]; ok && f.Err == nil {
				q = qualityOf(f.Value)
			}
		}
		n.mu.Lock()
		p.lastRead, p.reported = ts, false
		n.mu.Unlock()
		n.d.report(p.tag, v, q, ts)
	}
}

func (n *network) fail(points []*point, err error) {
	for _, p := range points {
		n.reportErr(p, err)
	}
}

// reportErr publishes a point as bad, logging the reason once.
func (n *network) reportErr(p *point, err error) {
	n.mu.Lock()
	first := !p.reported
	p.reported = true
	n.mu.Unlock()
	if first && err != nil {
		log.Printf("%s tag %d (%s, %s): %v", logPrefix, p.tag.ID, p.tag.Alias, p.tag.Code, err)
	}
	n.d.report(p.tag, nil, qualityBad, time.Now())
}

// subscribe keeps a change-of-value subscription on every object whose
// present value a tag reads, renewing it at half its lifetime. An object
// that refuses is polled.
func (n *network) subscribe(ctx context.Context, c *bacnet.Client, st *deviceState, points []*point, cfg *bacnetConfig) {
	now := time.Now()
	var want []objKey
	n.mu.Lock()
	dev := st.dev
	for _, p := range points {
		if p.ref.Property != bacnet.PropPresentValue || p.ref.Index != nil {
			continue
		}
		k := objKey{dev.Instance, p.ref.Object}
		if n.covBroken[k] || n.covUntil[k].Sub(now) > cfg.COVLifetime/2 {
			continue
		}
		n.covUntil[k] = now.Add(time.Second) // claimed: not asked twice at once
		want = append(want, k)
	}
	n.mu.Unlock()
	for _, k := range want {
		err := c.SubscribeCOV(ctx, dev.Addr, uint32(n.d.gatewayID), k.obj, cfg.COVLifetime)
		n.mu.Lock()
		switch {
		case err == nil:
			n.covUntil[k] = now.Add(cfg.COVLifetime)
		case bacnet.IsUnsupported(err) || isRefusal(err):
			n.covBroken[k] = true
			delete(n.covUntil, k)
			log.Printf("%s device %d %s: no change of value (%v), polled instead", logPrefix, k.device, k.obj, err)
		default:
			delete(n.covUntil, k)
		}
		n.mu.Unlock()
	}
}

func isRefusal(err error) bool {
	var e *bacnet.Error
	return errors.As(err, &e)
}

// onCOV takes a notification: the values it carries go to the tags that read
// them.
func (n *network) onCOV(note bacnet.COVNotification) {
	if note.ProcessID != uint32(n.d.gatewayID) {
		return
	}
	n.mu.Lock()
	points := n.byObject[objKey{note.Device, note.Object}]
	n.mu.Unlock()
	q := qualityGood
	if f, ok := note.Values[bacnet.PropStatusFlags]; ok {
		q = qualityOf(f)
	}
	ts := time.Now()
	for _, p := range points {
		if p.ref.Index != nil {
			continue
		}
		raw, ok := note.Values[p.ref.Property]
		if !ok {
			continue
		}
		v, err := tagValue(raw, p.tag.DataType)
		if err != nil {
			n.reportErr(p, err)
			continue
		}
		n.mu.Lock()
		p.lastRead, p.reported = ts, false
		n.mu.Unlock()
		n.d.report(p.tag, v, q, ts)
	}
}

// deviceInstances are the devices this gateway reads or has found.
func (n *network) deviceInstances() []uint32 {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]uint32, 0, len(n.devices))
	for inst, st := range n.devices {
		if st.known || len(n.byDevice[inst]) > 0 {
			out = append(out, inst)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
