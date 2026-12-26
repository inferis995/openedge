package calc

import (
	"context"
	"fmt"
	"hash/fnv"
	"log"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Engine evaluates the calculated tags and the rules of every organization.
// It runs in engine-historian, which sees every value of the platform.
//
//   - Observe is called with every value. A value of a tag nothing reads costs
//     one map lookup.
//   - The work is sharded like the historian's: the tags that read each other
//     (a connected component of the dependency graph) live on one worker, in
//     topological order, so a chain settles in one pass and nothing is
//     shared between workers.
//   - Definitions are reloaded when the API changes one (Reload) and every
//     minute, compiled once; the state of what did not change is kept.
//   - Only the active server evaluates (SetActive, internal/cluster): a
//     standby keeps the latest values warm and does nothing else.
//
// What a calculated tag computes is published by Output on the tag's own
// Unified Namespace topic, exactly like a driver's value, so the historian
// stores it, core-api shows it, forwards and i3X carry it. A rule's
// transitions are recorded (Store) and handed to core-api (Output), which
// carries out the actions.
type Engine struct {
	Store Store
	Out   Output
	// Workers is the number of shards (8 by default).
	Workers int
	// Clock, for tests.
	Clock func() time.Time
	// TickEvery is how often periodic tags and rule timers are looked at.
	TickEvery time.Duration
	// FlushEvery is how often the status is written to the database.
	FlushEvery time.Duration
	// ReloadEvery is how often the definitions are reloaded anyway.
	ReloadEvery time.Duration
	// Logf logs (log.Printf by default).
	Logf func(format string, a ...any)

	mu     sync.RWMutex // read by the workers while they work, written by a reload
	plan   atomic.Pointer[plan]
	shards []*shard
	active atomic.Bool

	reloadCh chan bool
	events   chan RuleEvent
	refills  chan int
	stop     chan struct{}
	wg       sync.WaitGroup

	evaluations atomic.Int64
	published   atomic.Int64
	failures    atomic.Int64
}

// Store is the engine's database.
type Store interface {
	// Load reads every definition and every organization's tags.
	Load(ctx context.Context) ([]Definition, []RuleDef, map[int]*TagSet, error)
	// RuleStates reads where each rule stood.
	RuleStates(ctx context.Context) (map[int]RuleState, error)
	// Samples hands each the tag's samples (from, to], ascending, led by the
	// one held at from.
	Samples(ctx context.Context, tagID int, from, to int64, each func(Sample)) error
	// SaveStatus writes what was evaluated since the last call.
	SaveStatus(ctx context.Context, calcs []CalcStatus, rules []RuleStatus) error
	// RecordTransition stores a rule's transition (and its new state), and
	// answers the event's id.
	RecordTransition(ctx context.Context, ev *RuleEvent) (int64, error)
}

// Output is where the engine's results go.
type Output interface {
	// PublishValue publishes a calculated tag's value on its topic.
	PublishValue(orgID, tagID int, s Sample) error
	// RuleEvent tells core-api a transition was recorded (its actions to run).
	RuleEvent(ev *RuleEvent)
}

// CalcStatus is what the engine last did with a calculated tag.
type CalcStatus struct {
	TagID       int
	Sample      Sample
	EvalAt      time.Time
	Error       string
	Evaluations int64
}

// RuleStatus is what the engine last did with a rule.
type RuleStatus struct {
	RuleID int
	Value  float64
	EvalAt time.Time
	Error  string
}

// RuleEvent is a rule's transition.
type RuleEvent struct {
	EventID int64
	RuleID  int
	OrgID   int
	From    string
	To      string
	Fired   bool
	Value   float64
	At      int64
	State   RuleState
}

// Stats counts what the engine did.
type Stats struct {
	Calcs, Rules, Inputs   int
	Evaluations, Published int64
	Failures               int64
	Active                 bool
}

type plan struct {
	calcs   map[int]*calcRT // by tag id: enabled and compiled
	rules   map[int]*ruleRT
	broken  map[int]string // calculated tags that cannot run, and why
	brokenR map[int]string
	shardOf map[int]int       // every tag read or calculated → worker
	down    map[int][]Node    // what to evaluate after a tag changes
	keep    map[int]int64     // window length per tag, ms
	tops    map[int][]float64 // the largest values of the counters, per tag
	nInputs int
	// per worker: its periodic calculated tags and its rules
	periodic [][]int
	ruleList [][]int
}

type calcRT struct {
	def     Definition
	prog    *Program
	shard   int
	nextDue int64
	last    Sample
	hasLast bool
	evals   int64
	// prev is the same tag in the plan being replaced: its runtime state is
	// carried over, with the workers idle.
	prev *calcRT
}

type ruleRT struct {
	def      RuleDef
	cond     *Program
	clear    *Program
	inputs   []int
	shard    int
	state    RuleState
	windowed bool
	lastEval int64
	lastErr  string
	prev     *ruleRT
	// stored is where the database says the rule stood (readStates).
	stored *RuleState
}

type tagState struct {
	cur    Sample
	has    bool
	series *Series
}

const (
	taskSample = iota
	taskPrefill
)

type task struct {
	kind   int
	tag    int
	s      Sample
	series *Series
}

type shard struct {
	e   *Engine
	idx int
	ch  chan task

	tags map[int]*tagState // owned by this worker (moved by a reload)
	// late is when to read a tag's windows from the history again: some of its
	// values came too late to go in their place.
	late map[int]int64

	dmu       sync.Mutex
	dirtyCalc map[int]CalcStatus
	dirtyRule map[int]RuleStatus
}

func (e *Engine) now() time.Time {
	if e.Clock != nil {
		return e.Clock()
	}
	return time.Now()
}

func (e *Engine) logf(format string, a ...any) {
	if e.Logf != nil {
		e.Logf(format, a...)
		return
	}
	log.Printf(format, a...)
}

// Start loads the definitions and starts the workers. It returns once the
// first load is done (or failed: the engine then retries on its own).
func (e *Engine) Start(ctx context.Context) {
	if e.Workers <= 0 {
		e.Workers = 8
	}
	if e.TickEvery <= 0 {
		e.TickEvery = 100 * time.Millisecond
	}
	if e.FlushEvery <= 0 {
		e.FlushEvery = 5 * time.Second
	}
	if e.ReloadEvery <= 0 {
		e.ReloadEvery = time.Minute
	}
	e.reloadCh = make(chan bool, 1)
	e.events = make(chan RuleEvent, 10000)
	e.refills = make(chan int, 100)
	e.stop = make(chan struct{})
	e.plan.Store(&plan{calcs: map[int]*calcRT{}, rules: map[int]*ruleRT{}, shardOf: map[int]int{}})
	for i := 0; i < e.Workers; i++ {
		sh := &shard{e: e, idx: i, ch: make(chan task, 10000), tags: map[int]*tagState{}, late: map[int]int64{},
			dirtyCalc: map[int]CalcStatus{}, dirtyRule: map[int]RuleStatus{}}
		e.shards = append(e.shards, sh)
	}
	if err := e.reload(ctx, true); err != nil {
		e.logf("[CALC] loading the definitions: %v (retrying)", err)
	}
	for _, sh := range e.shards {
		e.wg.Add(1)
		go sh.run()
	}
	e.wg.Add(4)
	go e.reloadLoop(ctx)
	go e.flushLoop(ctx)
	go e.eventLoop(ctx)
	go e.refillLoop()
}

// Stop ends the workers, writing the status and the queued transitions.
func (e *Engine) Stop() {
	if e.stop == nil {
		return
	}
	close(e.stop)
	e.wg.Wait()
}

// SetActive says whether this server evaluates (internal/cluster). Becoming
// active reloads the definitions and where each rule stood from the
// database: the other server may have moved them on.
func (e *Engine) SetActive(active bool) {
	if e.active.Swap(active) == active {
		return
	}
	if active {
		e.requestReload(true)
	}
}

// Active says whether this server evaluates.
func (e *Engine) Active() bool { return e.active.Load() }

// Reload asks for the definitions to be read again (the API changed one).
func (e *Engine) Reload() { e.requestReload(false) }

func (e *Engine) requestReload(states bool) {
	if e.reloadCh == nil {
		return
	}
	select {
	case e.reloadCh <- states:
	default:
		if states {
			// A reload is queued already; make sure it reads the states.
			go func() {
				select {
				case e.reloadCh <- true:
				case <-e.stop:
				}
			}()
		}
	}
}

// Stats says what the engine holds and did.
func (e *Engine) Stats() Stats {
	p := e.plan.Load()
	st := Stats{Evaluations: e.evaluations.Load(), Published: e.published.Load(),
		Failures: e.failures.Load(), Active: e.active.Load()}
	if p != nil {
		st.Calcs, st.Rules, st.Inputs = len(p.calcs), len(p.rules), p.nInputs
	}
	return st
}

// Observe hands the engine a value of a tag. Called for every value the
// historian receives; returns at once for a tag nothing reads.
func (e *Engine) Observe(tagID int, v interface{}, ts int64, q int) {
	p := e.plan.Load()
	if p == nil {
		return
	}
	idx, ok := p.shardOf[tagID]
	if !ok {
		return
	}
	f, ok := toFloat(v)
	if !ok {
		q = Bad
	}
	if ts <= 0 {
		ts = e.now().UnixMilli()
	}
	select {
	case e.shards[idx].ch <- task{kind: taskSample, tag: tagID, s: Sample{Ts: ts, V: f, Q: q}}:
	case <-e.stop:
	}
}

func toFloat(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	}
	return 0, false
}

// ---- workers -------------------------------------------------------------------

func (sh *shard) run() {
	defer sh.e.wg.Done()
	t := time.NewTicker(sh.e.TickEvery)
	defer t.Stop()
	for {
		select {
		case <-sh.e.stop:
			return
		case tk := <-sh.ch:
			if to := sh.handle(tk); to >= 0 {
				select {
				case sh.e.shards[to].ch <- tk:
				case <-sh.e.stop:
					return
				}
			}
		case <-t.C:
			sh.tick()
		}
	}
}

// handle processes a task; it answers the worker the task belongs to now
// when a reload moved its tag, -1 when it was done here.
func (sh *shard) handle(tk task) int {
	e := sh.e
	e.mu.RLock()
	defer e.mu.RUnlock()
	p := e.plan.Load()
	owner, ok := p.shardOf[tk.tag]
	if !ok {
		return -1
	}
	if owner != sh.idx {
		return owner
	}
	st := sh.state(tk.tag, p)
	if tk.kind == taskPrefill {
		if st.series != nil {
			st.series.Fill(tk.series)
		}
		return -1
	}
	active := e.active.Load()
	if _, isCalc := p.calcs[tk.tag]; isCalc && active && st.has {
		// Our own value coming back from the broker: already applied.
		return -1
	}
	sh.apply(tk.tag, st, tk.s)
	if !active {
		return -1
	}
	now := evalTime(tk.s.Ts, e.now())
	sh.cascade(p, tk.tag, now)
	return -1
}

// evalTime is the time an evaluation is made at: the sample's own, so a
// batch of late values is computed at the times they were taken, unless it
// is implausible (more than a day old, or ahead of this clock).
func evalTime(ts int64, wall time.Time) int64 {
	w := wall.UnixMilli()
	if ts <= 0 || ts > w+60_000 || ts < w-int64(24*time.Hour/time.Millisecond) {
		return w
	}
	return ts
}

func (sh *shard) state(tag int, p *plan) *tagState {
	st := sh.tags[tag]
	if st == nil {
		st = &tagState{}
		if k := p.keep[tag]; k > 0 {
			st.series = NewSeries(k, p.tops[tag]...)
		}
		sh.tags[tag] = st
	}
	return st
}

func (sh *shard) apply(tag int, st *tagState, s Sample) {
	if !st.has || s.Ts >= st.cur.Ts {
		st.cur, st.has = s, true
	}
	if st.series != nil && !st.series.Add(s) && sh.late[tag] == 0 {
		sh.late[tag] = sh.e.now().Add(refillAfter).UnixMilli()
	}
}

// cascade evaluates what reads tag, in order.
func (sh *shard) cascade(p *plan, tag int, now int64) {
	wall := sh.e.now().UnixMilli()
	for _, n := range p.down[tag] {
		if n.Rule {
			if r := p.rules[n.ID]; r != nil {
				sh.evalRule(r, wall)
			}
			continue
		}
		if c := p.calcs[n.ID]; c != nil {
			sh.evalCalc(p, c, now)
		}
	}
}

// Current, Window and Measure make the worker a Source: the tags a program
// reads are all on its worker.
func (sh *shard) Current(id int) (Sample, bool) {
	st := sh.tags[id]
	if st == nil || !st.has {
		return Sample{}, false
	}
	return st.cur, true
}

func (sh *shard) Window(id int, from, to int64) []Sample {
	st := sh.tags[id]
	if st == nil || st.series == nil {
		return nil
	}
	return st.series.Window(from, to)
}

// Measure is Series.Measure.
func (sh *shard) Measure(id int, from, to int64, top float64) Figures {
	st := sh.tags[id]
	if st == nil || st.series == nil {
		return Figures{Span: to - from}
	}
	return st.series.Measure(from, to, top)
}

func (sh *shard) evalCalc(p *plan, c *calcRT, now int64) {
	e := sh.e
	res := c.prog.Eval(sh, now)
	e.evaluations.Add(1)
	c.evals++
	s := Sample{Ts: now, V: res.V, Q: res.Q}
	st := sh.state(c.def.TagID, p)
	sh.apply(c.def.TagID, st, s)
	errText := ""
	if res.Err != nil {
		errText = res.Err.Error()
		e.failures.Add(1)
	}
	changed := !c.hasLast || c.last.V != s.V || c.last.Q != s.Q
	if changed || c.def.Trigger == Periodic {
		if err := e.Out.PublishValue(c.def.OrgID, c.def.TagID, s); err != nil {
			if errText == "" {
				errText = "publishing: " + err.Error()
			}
		} else {
			e.published.Add(1)
			c.last, c.hasLast = s, true
		}
	}
	sh.dmu.Lock()
	sh.dirtyCalc[c.def.TagID] = CalcStatus{TagID: c.def.TagID, Sample: s, EvalAt: e.now(), Error: errText, Evaluations: c.evals}
	sh.dmu.Unlock()
}

func (sh *shard) evalRule(r *ruleRT, now int64) {
	e := sh.e
	cond := r.cond.Eval(sh, now)
	e.evaluations.Add(1)
	known := cond.Q != Bad
	errText := ""
	if cond.Err != nil {
		errText = cond.Err.Error()
	}
	var clr Result
	hasClear := r.clear != nil
	if hasClear {
		clr = r.clear.Eval(sh, now)
		if clr.Q == Bad {
			known = false
			if errText == "" && clr.Err != nil {
				errText = "clear condition: " + clr.Err.Error()
			}
		}
	}
	r.lastEval = now
	r.lastErr = errText
	if tr := r.state.Step(r.def.Timing, now, cond.V != 0, hasClear, clr.V != 0, known); tr != nil {
		ev := RuleEvent{RuleID: r.def.ID, OrgID: r.def.OrgID, From: tr.From, To: tr.To, Fired: tr.Fired,
			Value: cond.V, At: tr.At, State: r.state}
		select {
		case e.events <- ev:
		default:
			e.logf("[CALC] rule %d: the transition queue is full, %s → %s not recorded", r.def.ID, tr.From, tr.To)
		}
	}
	sh.dmu.Lock()
	sh.dirtyRule[r.def.ID] = RuleStatus{RuleID: r.def.ID, Value: cond.V, EvalAt: e.now(), Error: errText}
	sh.dmu.Unlock()
}

// tick runs what is due without a new value: periodic tags, rules waiting
// out a `for`, rules over windows (their value moves with time).
func (sh *shard) tick() {
	e := sh.e
	if !e.active.Load() {
		return
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	p := e.plan.Load()
	if p == nil || sh.idx >= len(p.periodic) {
		return
	}
	now := e.now().UnixMilli()
	for _, id := range p.periodic[sh.idx] {
		c := p.calcs[id]
		if c == nil || now < c.nextDue {
			continue
		}
		period := c.def.PeriodMs
		for c.nextDue <= now {
			c.nextDue += period
		}
		sh.evalCalc(p, c, now)
		sh.cascade(p, id, now)
	}
	for _, id := range p.ruleList[sh.idx] {
		r := p.rules[id]
		if r == nil {
			continue
		}
		due := false
		if dl := r.state.Deadline(r.def.Timing); dl > 0 && now >= dl {
			due = true
		}
		if r.windowed && now-r.lastEval >= 1000 {
			due = true
		}
		if due {
			sh.evalRule(r, now)
		}
	}
	for id, at := range sh.late {
		if now < at {
			continue
		}
		select {
		case e.refills <- id:
			delete(sh.late, id)
		default: // at the next tick
		}
	}
}

// ---- loading -------------------------------------------------------------------

func (e *Engine) reloadLoop(ctx context.Context) {
	defer e.wg.Done()
	t := time.NewTicker(e.ReloadEvery)
	defer t.Stop()
	for {
		states := false
		select {
		case <-e.stop:
			return
		case <-ctx.Done():
			return
		case states = <-e.reloadCh:
		case <-t.C:
		}
		rctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		if err := e.reload(rctx, states); err != nil {
			e.logf("[CALC] reloading the definitions: %v", err)
		}
		cancel()
	}
}

func shardFor(group, n int) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strconv.Itoa(group)))
	return int(h.Sum32() % uint32(n))
}

// reload reads the definitions, compiles what changed, plans the evaluation
// and swaps the plan in, moving the workers' state where it now belongs.
func (e *Engine) reload(ctx context.Context, readStates bool) error {
	defs, rules, tagsets, err := e.Store.Load(ctx)
	if err != nil {
		return err
	}
	var states map[int]RuleState
	if readStates {
		if states, err = e.Store.RuleStates(ctx); err != nil {
			return err
		}
	}
	old := e.plan.Load()
	p := &plan{calcs: map[int]*calcRT{}, rules: map[int]*ruleRT{}, broken: map[int]string{}, brokenR: map[int]string{},
		shardOf: map[int]int{}, down: map[int][]Node{}, keep: map[int]int64{}, tops: map[int][]float64{}}
	deps := p.compileCalcs(old, defs, tagsets)
	ruleDeps := p.compileRules(old, rules, tagsets, states)
	p.schedule(BuildGraph(deps, ruleDeps), e.Workers)
	prefill := e.swap(p)
	e.report(p, prefill)
	return nil
}

// compileCalcs compiles the enabled calculated tags (what did not change
// keeps its program) and answers what each reads, without cycles.
func (p *plan) compileCalcs(old *plan, defs []Definition, tagsets map[int]*TagSet) map[int][]int {
	deps := map[int][]int{}
	for i := range defs {
		d := &defs[i]
		if !d.Enabled {
			continue
		}
		ts := tagsets[d.OrgID]
		c := &calcRT{def: *d, prev: old.calcs[d.TagID]}
		if c.prev != nil && c.prev.def.UpdatedAt.Equal(d.UpdatedAt) && c.prev.def.Expression == d.Expression {
			c.prog = c.prev.prog
		} else {
			prog, cerr := Compile(d.Expression, ts, d.Bindings)
			if cerr != nil {
				p.broken[d.TagID] = cerr.Error()
				continue
			}
			c.prog = prog
		}
		if why := foreignInput(c.prog.Inputs, ts); why != "" {
			p.broken[d.TagID] = why
			continue
		}
		if d.Trigger == Periodic && d.PeriodMs <= 0 {
			p.broken[d.TagID] = "periodic without a period"
			continue
		}
		p.calcs[d.TagID] = c
		deps[d.TagID] = c.prog.Inputs
	}
	// A cycle would have been refused when saved; a definition changed in
	// the database by hand, or two saved at once, must not hang a worker.
	for cyc := FindCycle(deps); cyc != nil; cyc = FindCycle(deps) {
		for _, id := range cyc.Path {
			if _, ok := p.calcs[id]; ok {
				p.broken[id] = cyc.Error()
				delete(p.calcs, id)
				delete(deps, id)
			}
		}
	}
	return deps
}

// compileRules compiles the enabled rules and answers what each reads.
func (p *plan) compileRules(old *plan, rules []RuleDef, tagsets map[int]*TagSet, states map[int]RuleState) map[int][]int {
	ruleDeps := map[int][]int{}
	for i := range rules {
		d := &rules[i]
		if !d.Enabled {
			continue
		}
		ts := tagsets[d.OrgID]
		r := &ruleRT{def: *d, prev: old.rules[d.ID]}
		if r.prev != nil && r.prev.def.UpdatedAt.Equal(d.UpdatedAt) {
			r.cond, r.clear = r.prev.cond, r.prev.clear
		} else if why := r.compile(ts); why != "" {
			p.brokenR[d.ID] = why
			continue
		}
		if st, ok := states[d.ID]; ok {
			r.stored = &st
		}
		r.inputs = append([]int(nil), r.cond.Inputs...)
		if r.clear != nil {
			r.inputs = mergeInts(r.inputs, r.clear.Inputs)
		}
		if why := foreignInput(r.inputs, ts); why != "" {
			p.brokenR[d.ID] = why
			continue
		}
		r.windowed = len(r.cond.Windows) > 0 || (r.clear != nil && len(r.clear.Windows) > 0)
		p.rules[d.ID] = r
		ruleDeps[d.ID] = r.inputs
	}
	return ruleDeps
}

// compile compiles the rule's condition and clear condition; it answers why
// it cannot, "" when it can.
func (r *ruleRT) compile(ts *TagSet) string {
	cond, err := Compile(r.def.Condition, ts, r.def.Bindings)
	if err != nil {
		return err.Error()
	}
	r.cond = cond
	if r.def.ClearCondition != "" {
		clr, err := Compile(r.def.ClearCondition, ts, r.def.Bindings)
		if err != nil {
			return "clear condition: " + err.Error()
		}
		r.clear = clr
	}
	return ""
}

// schedule places every tag, calculated tag and rule on a worker, and says
// what to evaluate after each tag changes and how long each tag's window is.
func (p *plan) schedule(g *Graph, workers int) {
	for tag, grp := range g.Group {
		p.shardOf[tag] = shardFor(grp, workers)
	}
	p.nInputs = len(g.Readers)
	follow := func(id int) bool {
		c := p.calcs[id]
		return c != nil && c.def.Trigger != Periodic
	}
	for tag := range g.Readers {
		p.down[tag] = g.Downstream(tag, follow)
	}
	p.periodic = make([][]int, workers)
	p.ruleList = make([][]int, workers)
	for _, id := range g.Order {
		c := p.calcs[id]
		c.shard = p.shardOf[id]
		p.keepWindows(c.prog)
		if c.def.Trigger == Periodic {
			p.periodic[c.shard] = append(p.periodic[c.shard], id)
		}
	}
	for id, r := range p.rules {
		grp, _ := g.RuleGroup(r.inputs)
		r.shard = shardFor(grp, workers)
		p.ruleList[r.shard] = append(p.ruleList[r.shard], id)
		p.keepWindows(r.cond)
		p.keepWindows(r.clear)
	}
}

func (p *plan) keepWindows(prog *Program) {
	if prog == nil {
		return
	}
	for tag, d := range prog.Windows {
		if ms := d.Milliseconds(); ms > p.keep[tag] {
			p.keep[tag] = ms
		}
	}
	for tag, tops := range prog.Counters {
		p.tops[tag] = append(p.tops[tag], tops...)
	}
}

// swap installs the plan with every worker idle: the runtime state of what
// stayed is carried over, the tags' state moves to their worker. It answers
// the tags whose windows are new or longer (to fill from the history).
func (e *Engine) swap(p *plan) []int {
	now := e.now().UnixMilli()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, c := range p.calcs {
		c.carry(now)
	}
	for _, r := range p.rules {
		if prev := r.prev; prev != nil {
			r.state, r.lastEval = prev.state, prev.lastEval
		}
		if r.stored != nil {
			r.state = *r.stored
		}
		r.prev, r.stored = nil, nil
	}
	all := map[int]*tagState{}
	for _, sh := range e.shards {
		for id, st := range sh.tags {
			all[id] = st
		}
		sh.tags = map[int]*tagState{}
	}
	var prefill []int
	for id, idx := range p.shardOf {
		st := all[id]
		if st == nil {
			st = &tagState{}
		}
		if st.resize(p.keep[id], p.tops[id]) {
			prefill = append(prefill, id)
		}
		e.shards[idx].tags[id] = st
	}
	e.plan.Store(p)
	return prefill
}

// carry takes over the runtime state of the same tag in the plan replaced,
// and aligns a periodic tag's next evaluation to its period (every minute on
// the minute).
func (c *calcRT) carry(now int64) {
	if prev := c.prev; prev != nil {
		c.last, c.hasLast, c.evals, c.nextDue = prev.last, prev.hasLast, prev.evals, prev.nextDue
		if prev.def.PeriodMs != c.def.PeriodMs {
			c.nextDue = 0
		}
	}
	c.prev = nil
	if c.def.Trigger == Periodic && (c.nextDue == 0 || c.nextDue > now+c.def.PeriodMs) {
		c.nextDue = (now/c.def.PeriodMs + 1) * c.def.PeriodMs
	}
}

// resize gives the tag the window it now needs; it answers whether the
// window is new or longer (and has to be filled from the history).
func (st *tagState) resize(keep int64, tops []float64) bool {
	if keep == 0 {
		st.series = nil
		return false
	}
	if st.series != nil {
		return st.series.Configure(keep, tops)
	}
	st.series = NewSeries(keep, tops...)
	if st.has {
		st.series.Add(st.cur)
	}
	return true
}

// report records why what cannot run does not, and starts filling the new
// windows.
func (e *Engine) report(p *plan, prefill []int) {
	for id, why := range p.broken {
		e.logf("[CALC] calculated tag %d is not evaluated: %s", id, why)
		e.markBroken(id, why)
	}
	sh := e.shards[0]
	for id, why := range p.brokenR {
		e.logf("[CALC] rule %d is not evaluated: %s", id, why)
		sh.dmu.Lock()
		sh.dirtyRule[id] = RuleStatus{RuleID: id, EvalAt: e.now(), Error: why}
		sh.dmu.Unlock()
	}
	if len(prefill) > 0 {
		e.wg.Add(1)
		go e.prefill(p, prefill)
	}
	e.logf("[CALC] %d calculated tags, %d rules, %d tags read (%d not evaluated)",
		len(p.calcs), len(p.rules), p.nInputs, len(p.broken)+len(p.brokenR))
}

func (e *Engine) markBroken(id int, why string) {
	sh := e.shards[0]
	sh.dmu.Lock()
	sh.dirtyCalc[id] = CalcStatus{TagID: id, Sample: Sample{Q: Bad}, EvalAt: e.now(), Error: why}
	sh.dmu.Unlock()
}

// foreignInput says why a program reads a tag the organization does not
// have (deleted since, or never its own), "" when it reads none.
func foreignInput(inputs []int, ts *TagSet) string {
	for _, id := range inputs {
		if !ts.Has(id) {
			return fmt.Sprintf("tag %d is not (or no longer) a tag of this organization", id)
		}
	}
	return ""
}

func mergeInts(a, b []int) []int {
	seen := map[int]bool{}
	for _, x := range a {
		seen[x] = true
	}
	for _, x := range b {
		if !seen[x] {
			a = append(a, x)
			seen[x] = true
		}
	}
	sortInts(a)
	return a
}

// refillAfter lets a gateway that was away deliver what it kept, and the
// historian store it, before the windows are read again.
const refillAfter = time.Minute

// prefill reads from the history what the windows of new tags need, so an
// average over the last hour is one from the start, not from the restart.
func (e *Engine) prefill(p *plan, tags []int) {
	defer e.wg.Done()
	for _, id := range tags {
		select {
		case <-e.stop:
			return
		default:
			e.fill(p, id)
		}
	}
}

// refillLoop does it again for the tags whose values came late.
func (e *Engine) refillLoop() {
	defer e.wg.Done()
	for {
		select {
		case <-e.stop:
			return
		case id := <-e.refills:
			e.fill(e.plan.Load(), id)
		}
	}
}

func (e *Engine) fill(p *plan, id int) {
	idx, ok := p.shardOf[id]
	if !ok || p.keep[id] == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r := NewSeries(p.keep[id], p.tops[id]...)
	now := e.now().UnixMilli()
	from := now - r.Keep()
	err := e.Store.Samples(ctx, id, from, now, func(x Sample) {
		x.Ts = max(x.Ts, from) // of the one held there, only that matters
		r.Add(x)
	})
	if err != nil {
		e.logf("[CALC] the windows of tag %d: %v", id, err)
		return
	}
	if r.Len() == 0 {
		return
	}
	select {
	case e.shards[idx].ch <- task{kind: taskPrefill, tag: id, series: r}:
	case <-e.stop:
	}
}

// ---- writing -------------------------------------------------------------------

func (e *Engine) flushLoop(ctx context.Context) {
	defer e.wg.Done()
	t := time.NewTicker(e.FlushEvery)
	defer t.Stop()
	for {
		select {
		case <-e.stop:
			e.flush(context.Background())
			return
		case <-t.C:
			e.flush(ctx)
		}
	}
}

func (e *Engine) flush(ctx context.Context) {
	var calcs []CalcStatus
	var rules []RuleStatus
	for _, sh := range e.shards {
		sh.dmu.Lock()
		for _, s := range sh.dirtyCalc {
			calcs = append(calcs, s)
		}
		for _, s := range sh.dirtyRule {
			rules = append(rules, s)
		}
		sh.dirtyCalc = map[int]CalcStatus{}
		sh.dirtyRule = map[int]RuleStatus{}
		sh.dmu.Unlock()
	}
	if len(calcs) == 0 && len(rules) == 0 {
		return
	}
	fctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := e.Store.SaveStatus(fctx, calcs, rules); err != nil {
		e.logf("[CALC] writing the status: %v", err)
	}
}

func (e *Engine) eventLoop(ctx context.Context) {
	defer e.wg.Done()
	for {
		select {
		case <-e.stop:
			for {
				select {
				case ev := <-e.events:
					e.record(context.Background(), &ev)
				default:
					return
				}
			}
		case ev := <-e.events:
			e.record(ctx, &ev)
		}
	}
}

func (e *Engine) record(ctx context.Context, ev *RuleEvent) {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		ev.EventID, err = e.Store.RecordTransition(rctx, ev)
		cancel()
		if err == nil {
			break
		}
		time.Sleep(time.Duration(attempt+1) * 200 * time.Millisecond)
	}
	if err != nil {
		e.logf("[CALC] rule %d: recording %s → %s: %v", ev.RuleID, ev.From, ev.To, err)
		return
	}
	e.logf("[CALC] rule %d (org %d): %s → %s (fired %t)", ev.RuleID, ev.OrgID, ev.From, ev.To, ev.Fired)
	e.Out.RuleEvent(ev)
}
