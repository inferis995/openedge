package mes

import (
	"context"
	"errors"
	"log"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/intervals"
	"github.com/ralph/industrial-edge-middleware/internal/mes/spc"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// Runtime is the live part of the MES that core-api runs: it follows the
// counters of the running orders, detects the machines' stops, takes the
// automatic SPC samples and feeds the OEE loss tree. Values reach it through
// OnValue and machine states through OnMachineState, both cheap: a map
// lookup, then a channel; the database work happens on its own goroutines.
//
// The organizations that switched a module off are left out of that
// module's work (modules.OrgsWithout), refreshed with the configuration.
type Runtime struct {
	Store *Store

	mu        sync.Mutex
	counters  map[int][]counterRef // tag → the running orders reading it
	runTags   map[int][]int        // run tag → machines
	detectors map[int]*machineDetector
	chars     map[int]*charState // by characteristic
	charTags  map[int][]int      // tag → automatic characteristics reading it
	values    chan valueMsg
	counterQ  *counterQueue // the counter tags' latest readings
	kick      chan struct{}
	lastPub   map[int64]time.Time
	orgs      map[int]bool // organizations with anything followed
}

type counterRef struct {
	order int64
	op    int64 // an operation of a routing (its counters), 0 for the order's
	org   int
	role  string
}

type machineDetector struct {
	org    int
	asset  int
	source string
	det    *Detector
}

type charState struct {
	c       Characteristic
	buf     []float64
	slot    int64           // the last sampling slot taken (SampleSlot)
	counter map[int]float64 // tag → value at the last subgroup (attributes)
	latest  map[int]float64 // tag → latest value
}

type valueMsg struct {
	tag   int
	value float64
	ok    bool
	at    time.Time
}

// NewRuntime makes a runtime; Start runs it.
func NewRuntime(st *Store) *Runtime {
	return &Runtime{Store: st, counters: map[int][]counterRef{}, runTags: map[int][]int{}, detectors: map[int]*machineDetector{},
		chars: map[int]*charState{}, charTags: map[int][]int{}, values: make(chan valueMsg, 4096), kick: make(chan struct{}, 1),
		lastPub: map[int64]time.Time{}, counterQ: newCounterQueue()}
}

// Kick asks for the configuration to be read again.
func (r *Runtime) Kick() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

// Start runs the runtime until ctx ends.
func (r *Runtime) Start(ctx context.Context) {
	bg.Guard("production orders", func() { r.reload(ctx, true) })
	bg.Loop(ctx, "production values", r.valueWorker)
	for i := 0; i < counterWorkers; i++ {
		bg.Loop(ctx, "production counters", r.counterWorker)
	}
	bg.Loop(ctx, "production orders", r.follow)
	<-ctx.Done()
	r.counterQ.close()
}

// follow reads the configuration again when it changes and does the work of
// every second.
func (r *Runtime) follow(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	lastReload, lastLosses := time.Now(), time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.kick:
			r.reload(ctx, false)
			lastReload = time.Now()
		case now := <-tick.C:
			if now.Sub(lastReload) > 15*time.Second {
				r.reload(ctx, false)
				lastReload = now
			}
			r.tickDetectors(ctx, now)
			r.tickSamples(ctx, now)
			if now.Sub(lastLosses) > 5*time.Minute {
				// One server writes the loss tree at a time (each write is an
				// upsert: a second one would only repeat it).
				if _, err := cluster.Exclusive(ctx, r.Store.DB, "mes-downtime-losses", func(ctx context.Context) {
					if err := r.Store.PopulateDowntimeLosses(ctx, now); err != nil {
						log.Printf("[MES] downtime losses: %v", err)
					}
				}); err != nil {
					log.Printf("[MES] downtime losses: %v", err)
				}
				lastLosses = now
			}
		}
	}
}

// reload reads what the runtime follows: the counter tags of the running
// orders, the detectors, the automatic characteristics.
func (r *Runtime) reload(ctx context.Context, first bool) {
	st := r.Store
	counters := r.readCounters(ctx, modules.OrgsWithout(ctx, st.DB, ProductionOrdersModule))
	dets, err := st.ListDetectors(ctx, 0)
	if err != nil {
		log.Printf("[MES] detectors: %v", err)
	}
	var open map[int]time.Time
	if first {
		open, _ = st.OpenStops(ctx)
	}
	chars, err := st.ListCharacteristics(ctx, 0)
	if err != nil {
		log.Printf("[MES] characteristics: %v", err)
	}
	offDown := modules.OrgsWithout(ctx, st.DB, DowntimeModule)
	offQual := modules.OrgsWithout(ctx, st.DB, QualityModule)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.counters = counters
	r.applyDetectors(dets, open, offDown)
	r.applyCharacteristics(chars, offQual)
	orgs := map[int]bool{}
	for _, refs := range counters {
		for _, c := range refs {
			orgs[c.org] = true
		}
	}
	for _, md := range r.detectors {
		if md.source == "run_tag" {
			orgs[md.org] = true
		}
	}
	for _, cs := range r.chars {
		orgs[cs.c.OrgID] = true
	}
	r.orgs = orgs
}

// readCounters reads the counter tags of the running orders.
func (r *Runtime) readCounters(ctx context.Context, off map[int]bool) map[int][]counterRef {
	counters := map[int][]counterRef{}
	// The running orders without a routing count on their own counters;
	// a routing's running operations on theirs.
	rows, err := r.Store.DB.QueryContext(ctx, `SELECT id, 0, org_id, good_tag_id, total_tag_id, scrap_tag_id FROM production_orders o
		WHERE status = 'running' AND (good_tag_id IS NOT NULL OR total_tag_id IS NOT NULL OR scrap_tag_id IS NOT NULL)
		AND NOT EXISTS (SELECT 1 FROM production_order_operations x WHERE x.order_id = o.id)
		UNION ALL
		SELECT order_id, id, org_id, good_tag_id, total_tag_id, scrap_tag_id FROM production_order_operations
		WHERE status = 'running' AND (good_tag_id IS NOT NULL OR total_tag_id IS NOT NULL OR scrap_tag_id IS NOT NULL)`)
	if err != nil {
		log.Printf("[MES] orders: %v", err)
		return counters
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, op int64
		var org int
		var g, t, s nullableInt
		if rows.Scan(&id, &op, &org, &g, &t, &s) != nil || off[org] {
			continue
		}
		for i, tag := range []*int{g.ptr(), t.ptr(), s.ptr()} {
			if tag != nil {
				counters[*tag] = append(counters[*tag], counterRef{order: id, op: op, org: org, role: [3]string{"good", "total", "scrap"}[i]})
			}
		}
	}
	return counters
}

// applyDetectors keeps the detectors of the configuration (r.mu held): a
// machine whose detector did not change keeps its state.
func (r *Runtime) applyDetectors(dets []DetectorConfig, open map[int]time.Time, off map[int]bool) {
	runTags := map[int][]int{}
	keep := map[int]bool{}
	for i := range dets {
		d := &dets[i]
		if !d.Enabled || off[d.OrgID] {
			continue
		}
		keep[d.AssetID] = true
		md := r.detectors[d.AssetID]
		if md == nil || md.source != d.Source || md.org != d.OrgID {
			md = &machineDetector{org: d.OrgID, asset: d.AssetID, source: d.Source, det: &Detector{}}
			if since, ok := open[d.AssetID]; ok {
				md.det.Restore(since)
			}
			r.detectors[d.AssetID] = md
		}
		md.det.MinDuration = time.Duration(d.MinSeconds) * time.Second
		if d.Source == "run_tag" && d.RunTagID != nil {
			runTags[*d.RunTagID] = append(runTags[*d.RunTagID], d.AssetID)
		}
	}
	for a := range r.detectors {
		if !keep[a] {
			delete(r.detectors, a)
		}
	}
	r.runTags = runTags
}

// applyCharacteristics keeps the automatic characteristics (r.mu held): one
// whose chart and tags did not change keeps its buffers.
func (r *Runtime) applyCharacteristics(chars []Characteristic, off map[int]bool) {
	charTags := map[int][]int{}
	keep := map[int]bool{}
	for i := range chars {
		c := chars[i]
		if !c.Enabled || c.Sampling != "auto" || c.TagID == nil || off[c.OrgID] {
			continue
		}
		keep[c.ID] = true
		cs := r.chars[c.ID]
		if cs == nil || !sameSampling(&cs.c, &c) {
			cs = &charState{counter: map[int]float64{}, latest: map[int]float64{}}
			if c.LastSampledAt != nil {
				cs.slot = SampleSlot(*c.LastSampledAt, c.IntervalS)
			}
			r.chars[c.ID] = cs
		}
		cs.c = c
		charTags[*c.TagID] = append(charTags[*c.TagID], c.ID)
		if c.SizeTagID != nil {
			charTags[*c.SizeTagID] = append(charTags[*c.SizeTagID], c.ID)
		}
	}
	for id := range r.chars {
		if !keep[id] {
			delete(r.chars, id)
		}
	}
	r.charTags = charTags
}

// sameSampling reports whether two versions of a characteristic sample the
// same way.
func sameSampling(a, b *Characteristic) bool {
	return a.Chart == b.Chart && a.SubgroupSize == b.SubgroupSize && a.IntervalS == b.IntervalS && sameInt(a.TagID, b.TagID) &&
		sameInt(a.SizeTagID, b.SizeTagID)
}

// WantsOrg reports whether the runtime follows any tag of an organization:
// values of the others are not even decoded.
func (r *Runtime) WantsOrg(org int) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.orgs[org]
}

func sameInt(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// OnValue is called for every tag value core-api receives.
func (r *Runtime) OnValue(tagID int, v interface{}, quality int, ts int64) {
	if r == nil {
		return
	}
	r.mu.Lock()
	_, isCounter := r.counters[tagID]
	_, isRun := r.runTags[tagID]
	_, isChar := r.charTags[tagID]
	r.mu.Unlock()
	if !isCounter && !isRun && !isChar {
		return
	}
	f, ok := number(v)
	at := time.Now()
	if ts > 0 {
		at = time.UnixMilli(ts)
	}
	if isCounter && !isRun && !isChar {
		// Only the latest reading of a counter matters (cumulative).
		if ok && quality == 0 {
			r.counterQ.push(valueMsg{tag: tagID, value: f, ok: true, at: at})
		}
		return
	}
	select {
	case r.values <- valueMsg{tag: tagID, value: f, ok: ok && quality == 0, at: at}:
	default:
		// Full: a counter is cumulative, its next value carries what this
		// one would have; a run state repeats too.
	}
}

func number(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		switch s {
		case "true", "on":
			return 1, true
		case "false", "off":
			return 0, true
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	}
	return 0, false
}

func (r *Runtime) valueWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case m := <-r.values:
			r.handleValue(ctx, m)
		}
	}
}

func (r *Runtime) handleValue(ctx context.Context, m valueMsg) {
	refs, actions := r.observe(m)
	r.applyDetector(ctx, actions)
	if !m.ok {
		return
	}
	r.applyRefs(ctx, m, refs)
}

// observe takes a value in and answers which counters it is for and what the
// detectors make of it. Here and below the lock is released by a defer: a
// worker that panics is started again, and would wait for it for ever.
func (r *Runtime) observe(m valueMsg) ([]counterRef, []detAction) {
	r.mu.Lock()
	defer r.mu.Unlock()
	refs := append([]counterRef(nil), r.counters[m.tag]...)
	assets := append([]int(nil), r.runTags[m.tag]...)
	chars := append([]int(nil), r.charTags[m.tag]...)
	if m.ok {
		for _, id := range chars {
			if cs := r.chars[id]; cs != nil {
				cs.latest[m.tag] = m.value
				if spc.Variables(cs.c.Chart) && cs.c.TagID != nil && *cs.c.TagID == m.tag {
					cs.buf = append(cs.buf, m.value)
					if n := maxInt(cs.c.SubgroupSize, 1); len(cs.buf) > n {
						cs.buf = cs.buf[len(cs.buf)-n:]
					}
				}
			}
		}
	}
	var actions []detAction
	if m.ok {
		for _, a := range assets {
			if md := r.detectors[a]; md != nil && md.source == "run_tag" {
				for _, act := range md.det.Observe(m.value != 0, runWord(m.value != 0), m.at) {
					actions = append(actions, detAction{md.org, a, act})
				}
			}
		}
	}
	return refs, actions
}

// applyCounters applies a counter tag's reading to the running orders and
// operations reading it.
func (r *Runtime) applyCounters(ctx context.Context, m valueMsg) {
	r.mu.Lock()
	refs := append([]counterRef(nil), r.counters[m.tag]...)
	r.mu.Unlock()
	r.applyRefs(ctx, m, refs)
}

func (r *Runtime) applyRefs(ctx context.Context, m valueMsg, refs []counterRef) {
	for _, ref := range refs {
		if ref.op > 0 {
			_, changed, err := r.Store.ApplyOperationCounter(ctx, OperationCounterReading{OperationID: ref.op, Role: ref.role, TagID: m.tag, Value: m.value})
			if err != nil {
				log.Printf("[MES] operation %d counter %s: %v", ref.op, ref.role, err)
				continue
			}
			if changed {
				r.publishQuantities(ctx, ref.org, ref.order)
				r.publishOperation(ctx, ref.org, ref.order, ref.op)
			}
			continue
		}
		changed, err := r.Store.ApplyCounter(ctx, CounterReading{OrderID: ref.order, Role: ref.role, TagID: m.tag, Value: m.value})
		if err != nil {
			log.Printf("[MES] order %d counter %s: %v", ref.order, ref.role, err)
			continue
		}
		if changed {
			r.publishQuantities(ctx, ref.org, ref.order)
		}
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func runWord(running bool) string {
	if running {
		return "running"
	}
	return "stopped"
}

// publishQuantities tells the namespace an order's quantities changed, at
// most once a second per order.
func (r *Runtime) publishQuantities(ctx context.Context, org int, id int64) {
	if r.Store.Hooks.OrderChanged == nil {
		return
	}
	r.mu.Lock()
	last := r.lastPub[id]
	now := time.Now()
	if now.Sub(last) < time.Second {
		r.mu.Unlock()
		return
	}
	r.lastPub[id] = now
	r.mu.Unlock()
	if o, err := r.Store.GetOrder(ctx, org, id); err == nil {
		r.Store.Hooks.OrderChanged(org, o, "quantity", o.Status)
	}
}

// publishOperation tells the namespace an operation's quantities changed,
// at most once a second per operation.
func (r *Runtime) publishOperation(ctx context.Context, org int, orderID, opID int64) {
	if r.Store.Hooks.OperationChanged == nil {
		return
	}
	r.mu.Lock()
	key := -opID // operations and orders share the throttle map
	last := r.lastPub[key]
	now := time.Now()
	if now.Sub(last) < time.Second {
		r.mu.Unlock()
		return
	}
	r.lastPub[key] = now
	r.mu.Unlock()
	o, err := r.Store.GetOrder(ctx, org, orderID)
	if err != nil {
		return
	}
	if op, err := r.Store.GetOperation(ctx, org, orderID, opID); err == nil {
		r.Store.Hooks.OperationChanged(org, o, op, "quantity", op.Status)
	}
}

// OnMachineState is called when a machine's state changes (…/_state):
// running, stopped, unknown, or a word set through the API (setup, fault…).
func (r *Runtime) OnMachineState(org, asset int, state string, at time.Time) {
	if r == nil || state == "" || state == "unknown" {
		return
	}
	if actions := r.observeState(org, asset, state, at); len(actions) > 0 {
		bg.Go("downtime detector", func() { r.applyDetector(context.Background(), actions) })
	}
}

func (r *Runtime) observeState(org, asset int, state string, at time.Time) []detAction {
	r.mu.Lock()
	defer r.mu.Unlock()
	md := r.detectors[asset]
	var actions []detAction
	if md != nil && md.source == "state" && md.org == org {
		for _, act := range md.det.Observe(state == "running", state, at) {
			actions = append(actions, detAction{org, asset, act})
		}
	}
	return actions
}

type detAction struct {
	org, asset int
	act        DetectorAction
}

func (r *Runtime) tickDetectors(ctx context.Context, now time.Time) {
	r.applyDetector(ctx, r.dueActions(now))
}

func (r *Runtime) dueActions(now time.Time) []detAction {
	r.mu.Lock()
	defer r.mu.Unlock()
	var actions []detAction
	for a, md := range r.detectors {
		for _, act := range md.det.Tick(now) {
			actions = append(actions, detAction{md.org, a, act})
		}
	}
	return actions
}

func (r *Runtime) applyDetector(ctx context.Context, actions []detAction) {
	for _, a := range actions {
		switch {
		case a.act.Open:
			if _, err := r.Store.OpenStop(ctx, a.org, a.asset, a.act.At, a.act.State); err != nil {
				log.Printf("[MES] machine %d stop: %v", a.asset, err)
			}
		case a.act.Close:
			if err := r.Store.CloseStop(ctx, a.asset, a.act.At); err != nil {
				log.Printf("[MES] machine %d restart: %v", a.asset, err)
			}
		case a.act.MicroStop:
			if err := r.Store.RecordMicroStop(ctx, a.org, a.asset, a.act.Since, a.act.At); err != nil {
				log.Printf("[MES] machine %d micro-stop: %v", a.asset, err)
			}
		}
	}
}

// tickSamples takes the automatic SPC subgroups that are due: one per
// sampling slot (the interval, aligned on the epoch so every core-api agrees
// on it). Each sample carries its slot and the database keeps one per
// characteristic and slot: with two core-api (high availability, both
// active a moment during a switchover, or several behind a balancer) the
// first stored wins and the other is dropped.
func (r *Runtime) tickSamples(ctx context.Context, now time.Time) {
	due := r.dueSamples(now)
	for i := range due {
		d := &due[i]
		if _, err := r.Store.AddSample(ctx, d.org, d.id, &d.in, "auto", "auto"); err != nil && !errors.Is(err, ErrSlotTaken) {
			log.Printf("[MES] characteristic %d sample: %v", d.id, err)
		}
	}
}

type dueSample struct {
	org, id int
	in      SampleInput
}

func (r *Runtime) dueSamples(now time.Time) []dueSample {
	var list []dueSample
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, cs := range r.chars {
		c := &cs.c
		slot := SampleSlot(now, c.IntervalS)
		if c.IntervalS <= 0 || slot <= cs.slot {
			continue
		}
		at := now
		switch {
		case spc.Variables(c.Chart):
			n := maxInt(c.SubgroupSize, 1)
			if len(cs.buf) < n {
				continue
			}
			vals := append([]float64(nil), cs.buf[len(cs.buf)-n:]...)
			cs.buf = cs.buf[:0]
			cs.slot = slot
			list = append(list, dueSample{c.OrgID, id, SampleInput{Values: vals, TakenAt: &at, Slot: &slot}})
		default:
			cur, ok := cs.latest[*c.TagID]
			if !ok {
				continue
			}
			size := float64(c.SubgroupSize)
			var sizeCur float64
			hasSize := c.SizeTagID != nil
			if hasSize {
				if sizeCur, ok = cs.latest[*c.SizeTagID]; !ok {
					continue
				}
			}
			prev, seen := cs.counter[*c.TagID]
			cs.counter[*c.TagID] = cur
			if hasSize {
				prevSize, seenSize := cs.counter[*c.SizeTagID]
				cs.counter[*c.SizeTagID] = sizeCur
				if !seenSize {
					seen = false
				} else {
					size, _ = CounterDelta(prevSize, sizeCur, 0)
				}
			}
			cs.slot = slot
			if !seen {
				continue // the first reading is where counting starts
			}
			defects, _ := CounterDelta(prev, cur, 0)
			if c.Chart != spc.C && (size <= 0 || defects > size) {
				continue // nothing produced in the interval
			}
			list = append(list, dueSample{c.OrgID, id, SampleInput{SampleSize: int(size), Defects: defects, TakenAt: &at, Slot: &slot}})
		}
	}
	return list
}

// Module keys, as the catalog has them (internal/modules).
const (
	ProductionOrdersModule = modules.ProductionOrders
	DowntimeModule         = modules.Downtime
	QualityModule          = modules.Quality
	TraceabilityModule     = modules.Traceability
)

type nullableInt struct {
	v     int64
	valid bool
}

func (n *nullableInt) Scan(src interface{}) error {
	switch x := src.(type) {
	case nil:
		n.valid = false
	case int64:
		n.v, n.valid = x, true
	case int32:
		n.v, n.valid = int64(x), true
	}
	return nil
}

func (n nullableInt) ptr() *int {
	if !n.valid {
		return nil
	}
	i := int(n.v)
	return &i
}

// PopulateDowntimeLosses records the machines' stops in the OEE loss tree
// (oee_loss_events, source "downtime") of every OEE profile measuring the
// machine (a profile's run-time, produced or good tag bound to it): the
// reason's loss category, "unjustified_stop" while nobody justified it, none
// for a planned stop without one (planned downtime is not a loss). A
// justification given later updates the record. Organizations without the
// downtime or OEE module are left out.
func (s *Store) PopulateDowntimeLosses(ctx context.Context, now time.Time) error {
	return s.populateLosses(ctx, now, nil)
}

// populateLosses writes the losses of the recent stops, or only of some:
// those just changed, however old, whose losses are written anew.
func (s *Store) populateLosses(ctx context.Context, now time.Time, only []int64) error {
	if len(only) > 0 {
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM oee_loss_events WHERE source = 'downtime' AND source_ref = ANY($1)`, pq.Array(only)); err != nil {
			return err
		}
	}
	offDown := modules.OrgsWithout(ctx, s.DB, DowntimeModule)
	offOEE := modules.OrgsWithout(ctx, s.DB, modules.OEE)
	rows, err := s.DB.QueryContext(ctx, `
		SELECT DISTINCT e.id, e.org_id, p.id, e.start_at, e.end_at,
			CASE WHEN e.reason_id IS NULL THEN 'unjustified_stop' ELSE COALESCE(r.oee_loss, '') END,
			COALESCE(r.name, ''), COALESCE(p.respect_maintenance, true)
		FROM downtime_events e
		LEFT JOIN downtime_reasons r ON r.id = e.reason_id
		JOIN asset_tags at ON at.asset_id = e.asset_id
		JOIN oee_profiles p ON p.org_id = e.org_id AND p.enabled
			AND at.tag_id IN (p.run_time_tag_id, p.produced_tag_id, p.good_tag_id)
		WHERE e.end_at IS NOT NULL AND e.planned_time AND CASE WHEN $2 THEN e.id = ANY($3::bigint[]) ELSE e.end_at > $1 END`,
		now.Add(-48*time.Hour), len(only) > 0, pq.Array(only))
	if err != nil {
		return err
	}
	type row struct {
		ev           int64
		org, profile int
		start, end   time.Time
		loss, reason string
		maint        bool
	}
	var list []row
	for rows.Next() {
		var x row
		if rows.Scan(&x.ev, &x.org, &x.profile, &x.start, &x.end, &x.loss, &x.reason, &x.maint) == nil && !offDown[x.org] && !offOEE[x.org] {
			list = append(list, x)
		}
	}
	_ = rows.Close()
	cats := map[string]int{}
	crow, err := s.DB.QueryContext(ctx, `SELECT code, id FROM oee_loss_categories`)
	if err != nil {
		return err
	}
	for crow.Next() {
		var code string
		var id int
		if crow.Scan(&code, &id) == nil {
			cats[code] = id
		}
	}
	_ = crow.Close()
	for _, x := range list {
		cat := cats[x.loss]
		// The loss is the stop's planned production time: the part inside a
		// maintenance window is not (a profile that respects maintenance
		// leaves it out of the planned time), so it is not a loss either —
		// the loss tree never holds more than the availability lost.
		minutes := x.end.Sub(x.start).Minutes()
		if x.maint && x.loss != "" {
			minutes -= intervals.Overlap(intervals.Span{From: x.start, To: x.end}, s.maintenanceSpans(ctx, x.org, x.start, x.end)).Minutes()
		}
		if x.loss == "" || cat == 0 || minutes <= 0 {
			_, _ = s.DB.ExecContext(ctx, `DELETE FROM oee_loss_events WHERE profile_id = $1 AND source = 'downtime' AND source_ref = $2`, x.profile, x.ev)
			continue
		}
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO oee_loss_events (profile_id, category_id, start_at, end_at, duration_min, source, source_ref, notes)
			VALUES ($1, $2, $3, $4, $5, 'downtime', $6, $7)
			ON CONFLICT (profile_id, source, source_ref) DO UPDATE SET category_id = EXCLUDED.category_id, start_at = EXCLUDED.start_at, end_at = EXCLUDED.end_at,
				duration_min = EXCLUDED.duration_min, notes = EXCLUDED.notes`,
			x.profile, cat, x.start, x.end, minutes, x.ev, x.reason); err != nil {
			return err
		}
	}
	return nil
}

// maintenanceSpans are the maintenance windows of an organization (and the
// platform's) intersecting [from, to], changeovers excepted (a setup loss of
// their own, inside the planned time): what the OEE leaves out of the
// planned production time. None with the maintenance module off.
func (s *Store) maintenanceSpans(ctx context.Context, org int, from, to time.Time) []intervals.Span {
	if !modules.Enabled(ctx, s.DB, org, modules.Maintenance) {
		return nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT start_at, end_at FROM maintenance_windows
		WHERE start_at < $2 AND end_at > $1 AND (org_id = $3 OR org_id IS NULL)
		AND NOT (lower(COALESCE(title, '')) LIKE '%setup%' OR lower(COALESCE(title, '')) LIKE '%cambio%'
			OR lower(COALESCE(title, '')) LIKE '%changeover%')`, from, to, org)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []intervals.Span
	for rows.Next() {
		var sp intervals.Span
		if rows.Scan(&sp.From, &sp.To) == nil {
			out = append(out, sp)
		}
	}
	return out
}
