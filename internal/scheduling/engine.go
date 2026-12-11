// Package scheduling is the finite-capacity production scheduler of the
// MES (docs/modules/SCHEDULING.md): it places the operations of the open production
// orders on the machines, one at a time per machine, inside each machine's
// working time (its shifts, less holidays, maintenance and blocks), in the
// order of each routing's stages with their transfer times, keeping what is
// pinned or already running where it is.
//
// The heuristic is deterministic and fast — thousands of operations in a
// fraction of a second: a non-delay dispatcher that, at each step, takes the
// operations that could start first and picks one by a dispatching rule
// (earliest due date, priority, shortest setup), then places it at the
// earliest gap of the candidate machine (primary or alternative) where it
// ends first. Backward scheduling places each order as late as its due date
// allows (just in time) and falls back to forward for an order that cannot
// make it from now.
//
// The package does no I/O: store.go loads a Problem from the database and
// saves the Result.
package scheduling

import (
	"math"
	"sort"
	"time"
)

// Rule is a dispatching rule.
type Rule string

// Dispatching rules.
const (
	// RuleEDD: earliest due date first, then priority.
	RuleEDD Rule = "edd"
	// RulePriority: the order's priority first (1 highest), then due date.
	RulePriority Rule = "priority"
	// RuleSetup: the shortest setup on the machine first (orders of the
	// same family together), then due date.
	RuleSetup Rule = "setup"
)

// Direction says where scheduling starts from.
type Direction string

// Directions.
const (
	Forward  Direction = "forward"
	Backward Direction = "backward"
)

// ValidRule reports whether r is a rule.
func ValidRule(r Rule) bool { return r == RuleEDD || r == RulePriority || r == RuleSetup }

// ValidDirection reports whether d is a direction.
func ValidDirection(d Direction) bool { return d == Forward || d == Backward }

// Resource is a machine with its working time.
type Resource struct {
	ID       int
	Name     string
	Calendar *Calendar
	// Efficiency divides the run time (1 = the standard; 0 is taken as 1).
	Efficiency float64
	// InitialFamily is the family of what the machine made last (its
	// setup state when the plan starts); empty when unknown.
	InitialFamily string
}

// Job is a production order.
type Job struct {
	ID       int64
	Code     string
	Priority int // 1 (highest) … 9 (lowest)
	Release  time.Time
	Due      time.Time
	Family   string
}

// Op is an operation to place: one of a routing, or the order itself when
// it has none.
type Op struct {
	Key         string
	JobID       int64
	OperationID int64
	Stage       int
	Seq         int
	Name        string
	// Resources are the machines that can do it, the primary first.
	Resources []int
	SetupS    float64 // setup at the standard (when the family changes)
	RunS      float64 // run time of the quantity still to make, at 100 %
	// TransferS is the least time between the end of the previous stage
	// and the start of this operation (transport, cooling, drying).
	TransferS float64
	// Done: completed; it holds no machine, its successors may start
	// after DoneAt.
	Done   bool
	DoneAt time.Time
	// Locked: running or paused on Fixed.Resource since Fixed.Start; it
	// stays there and its end follows the work left.
	Locked bool
	// Pinned: the planner fixed it on Fixed.Resource at Fixed.Start; it is
	// never moved by the scheduler.
	Pinned bool
	Fixed  Placement
}

// Placement is where and when an operation runs.
type Placement struct {
	Resource int       `json:"resource"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	SetupS   float64   `json:"setup_s"`
}

// SetupMatrix gives the setup of a family change on a machine (resource 0
// in a lookup means any machine).
type SetupMatrix interface {
	Lookup(resource int, from, to string) (float64, bool)
}

// Problem is what the scheduler is given.
type Problem struct {
	Now       time.Time
	Rule      Rule
	Direction Direction
	Resources []Resource
	Jobs      []Job
	Ops       []Op
	Matrix    SetupMatrix
	// SameFamilyNoSetup: two operations of the same family in a row need
	// no setup (unless the matrix says otherwise).
	SameFamilyNoSetup bool
}

// Assignment is an operation's place in the result.
type Assignment struct {
	Key string `json:"key"`
	Placement
	RunS   float64 `json:"run_s"`
	Pinned bool    `json:"pinned"`
	Locked bool    `json:"locked"`
}

// Unscheduled is an operation the scheduler could not place, and why.
type Unscheduled struct {
	Key    string `json:"key"`
	Reason string `json:"reason"` // no_resource, horizon, predecessor
}

// Result is a schedule.
type Result struct {
	Assignments []Assignment  `json:"assignments"`
	Unscheduled []Unscheduled `json:"unscheduled"`
	Conflicts   []Conflict    `json:"conflicts"`
	KPI         KPI           `json:"kpi"`
}

// slot is an operation on a machine's timeline.
type slot struct {
	start, end time.Time
	op         int // index in Problem.Ops
	setup      float64
}

type engine struct {
	p        *Problem
	res      map[int]*Resource
	timeline map[int][]slot
	jobs     map[int64]*Job
	family   []string // per op
	preds    [][]int  // per op: the operations of the previous stage
	succs    [][]int
	placed   []*Assignment
	ended    []time.Time // per op: when its successors may start (done or placed)
	settled  []bool      // done, placed or unscheduled
	unsched  map[int]string
}

// Schedule computes a schedule. It is deterministic: the same problem gives
// the same result.
func Schedule(p *Problem) *Result {
	e := newEngine(p)
	e.placeFixed()
	all := make([]int, 0, len(p.Ops))
	for i := range p.Ops {
		if !e.settled[i] {
			all = append(all, i)
		}
	}
	if p.Direction == Backward {
		e.backward(all)
	} else {
		e.dispatch(all)
	}
	return e.result()
}

func newEngine(p *Problem) *engine {
	if !ValidRule(p.Rule) {
		p.Rule = RuleEDD
	}
	e := &engine{p: p, res: map[int]*Resource{}, timeline: map[int][]slot{}, jobs: map[int64]*Job{},
		family: make([]string, len(p.Ops)), preds: make([][]int, len(p.Ops)), succs: make([][]int, len(p.Ops)),
		placed: make([]*Assignment, len(p.Ops)), ended: make([]time.Time, len(p.Ops)), settled: make([]bool, len(p.Ops)),
		unsched: map[int]string{}}
	for i := range p.Resources {
		r := &p.Resources[i]
		if r.Efficiency <= 0 {
			r.Efficiency = 1
		}
		if r.Calendar == nil {
			r.Calendar = NewCalendar(nil)
		}
		e.res[r.ID] = r
	}
	for i := range p.Jobs {
		e.jobs[p.Jobs[i].ID] = &p.Jobs[i]
	}
	// Precedence: each stage of an order waits for the whole stage before.
	byJob := map[int64][]int{}
	for i := range p.Ops {
		op := &p.Ops[i]
		if j := e.jobs[op.JobID]; j != nil {
			e.family[i] = j.Family
		}
		byJob[op.JobID] = append(byJob[op.JobID], i)
	}
	for _, list := range byJob {
		stages := map[int][]int{}
		var keys []int
		for _, i := range list {
			st := p.Ops[i].Stage
			if _, ok := stages[st]; !ok {
				keys = append(keys, st)
			}
			stages[st] = append(stages[st], i)
		}
		sort.Ints(keys)
		for k := 1; k < len(keys); k++ {
			for _, i := range stages[keys[k]] {
				e.preds[i] = stages[keys[k-1]]
				for _, pi := range stages[keys[k-1]] {
					e.succs[pi] = append(e.succs[pi], i)
				}
			}
		}
	}
	for i := range p.Ops {
		if p.Ops[i].Done {
			e.settled[i] = true
			e.ended[i] = p.Ops[i].DoneAt
			if e.ended[i].IsZero() || e.ended[i].After(p.Now) {
				e.ended[i] = p.Now
			}
		}
	}
	return e
}

// work is the time an operation holds a machine, its setup included.
func (e *engine) work(i, r int, setup float64) float64 {
	return setup + e.p.Ops[i].RunS/e.res[r].Efficiency
}

// setupFor is the setup of operation i on machine r after an operation of
// family prev (hasPrev false: nothing known before it).
func (e *engine) setupFor(r int, prev string, hasPrev bool, i int) float64 {
	op := &e.p.Ops[i]
	to := e.family[i]
	if hasPrev && e.p.Matrix != nil && (prev != "" || to != "") {
		if v, ok := e.p.Matrix.Lookup(r, prev, to); ok {
			return v
		}
		if v, ok := e.p.Matrix.Lookup(0, prev, to); ok {
			return v
		}
	}
	if hasPrev && e.p.SameFamilyNoSetup && prev != "" && prev == to {
		return 0
	}
	return op.SetupS
}

// prevFamily is the family before position k of machine r's timeline.
func (e *engine) prevFamily(r, k int) (string, bool) {
	if k > 0 {
		return e.family[e.timeline[r][k-1].op], true
	}
	if f := e.res[r].InitialFamily; f != "" {
		return f, true
	}
	return "", false
}

func (e *engine) insert(r int, s slot) {
	tl := e.timeline[r]
	k := sort.Search(len(tl), func(k int) bool { return tl[k].start.After(s.start) })
	tl = append(tl, slot{})
	copy(tl[k+1:], tl[k:])
	tl[k] = s
	e.timeline[r] = tl
}

func (e *engine) remove(r, op int) {
	tl := e.timeline[r]
	for k := range tl {
		if tl[k].op == op {
			e.timeline[r] = append(tl[:k], tl[k+1:]...)
			return
		}
	}
}

// overlaps reports whether [s, end) meets another operation on r.
func (e *engine) overlaps(r int, s, end time.Time, self int) bool {
	for _, x := range e.timeline[r] {
		if x.op == self {
			continue
		}
		if !x.start.Before(end) {
			break
		}
		if x.end.After(s) && end.After(x.start) {
			return true
		}
		// A zero-length operation inside another one.
		if s.Equal(end) && !s.Before(x.start) && s.Before(x.end) {
			return true
		}
	}
	return false
}

// placeFixed puts the running and the pinned operations on their machines.
func (e *engine) placeFixed() {
	p := e.p
	idx := make([]int, 0)
	for i := range p.Ops {
		if !p.Ops[i].Done && (p.Ops[i].Locked || p.Ops[i].Pinned) {
			idx = append(idx, i)
		}
	}
	sort.SliceStable(idx, func(a, b int) bool {
		x, y := &p.Ops[idx[a]], &p.Ops[idx[b]]
		if !x.Fixed.Start.Equal(y.Fixed.Start) {
			return x.Fixed.Start.Before(y.Fixed.Start)
		}
		return x.Key < y.Key
	})
	for _, i := range idx {
		op := &p.Ops[i]
		r := e.res[op.Fixed.Resource]
		if r == nil {
			e.unschedule(i, "no_resource")
			continue
		}
		start := op.Fixed.Start
		var end time.Time
		setup := op.Fixed.SetupS
		if op.Locked {
			// Running: the work left, from now (it never ends in the past).
			from := start
			if from.Before(p.Now) {
				from = p.Now
			}
			setup = 0
			w := op.RunS / r.Efficiency
			if _, en, ok := r.Calendar.AddWork(from, w); ok {
				end = en
			} else {
				end = from.Add(time.Duration(w * float64(time.Second)))
			}
		} else {
			w := setup + op.RunS/r.Efficiency
			if _, en, ok := r.Calendar.AddWork(start, w); ok {
				end = en
			} else {
				end = start.Add(time.Duration(w * float64(time.Second)))
			}
		}
		e.commit(i, op.Fixed.Resource, start, end, setup)
	}
}

func (e *engine) commit(i, r int, start, end time.Time, setup float64) {
	op := &e.p.Ops[i]
	e.insert(r, slot{start: start, end: end, op: i, setup: setup})
	e.placed[i] = &Assignment{Key: op.Key, Placement: Placement{Resource: r, Start: start, End: end, SetupS: setup},
		RunS: op.RunS / e.res[r].Efficiency, Pinned: op.Pinned, Locked: op.Locked}
	e.ended[i] = end
	e.settled[i] = true
}

func (e *engine) uncommit(i int) {
	if a := e.placed[i]; a != nil {
		e.remove(a.Resource, i)
	}
	e.placed[i] = nil
	e.ended[i] = time.Time{}
	e.settled[i] = false
}

func (e *engine) unschedule(i int, reason string) {
	e.unsched[i] = reason
	e.settled[i] = true
	e.ended[i] = time.Time{}
}

// earliest start allowed for op i by its order and its predecessors (all
// settled); ok false when a predecessor was left unscheduled.
func (e *engine) release(i int) (time.Time, bool) {
	op := &e.p.Ops[i]
	t := e.p.Now
	if j := e.jobs[op.JobID]; j != nil && j.Release.After(t) {
		t = j.Release
	}
	for _, pi := range e.preds[i] {
		if _, bad := e.unsched[pi]; bad {
			return time.Time{}, false
		}
		if at := e.ended[pi].Add(time.Duration(op.TransferS * float64(time.Second))); at.After(t) {
			t = at
		}
	}
	return t, true
}

// fitForward is the earliest place of op i on machine r from est, in a gap
// of the machine's timeline.
func (e *engine) fitForward(i, r int, est time.Time) (start, end time.Time, setup float64, ok bool) {
	res := e.res[r]
	tl := e.timeline[r]
	k0 := sort.Search(len(tl), func(k int) bool { return tl[k].end.After(est) })
	t := est
	for k := k0; k <= len(tl); k++ {
		if k > 0 && tl[k-1].end.After(t) {
			t = tl[k-1].end
		}
		prev, hasPrev := e.prevFamily(r, k)
		setup = e.setupFor(r, prev, hasPrev, i)
		s, en, fits := res.Calendar.AddWork(t, e.work(i, r, setup))
		if !fits {
			return time.Time{}, time.Time{}, 0, false
		}
		if k < len(tl) {
			next := tl[k]
			if en.After(next.start) {
				continue
			}
			if need := e.setupFor(r, e.family[i], true, next.op); need > next.setup+1e-6 {
				continue
			}
		}
		if e.overlaps(r, s, en, i) {
			continue
		}
		return s, en, setup, true
	}
	return time.Time{}, time.Time{}, 0, false
}

// fitBackward is the latest place of op i on machine r ending by lf and
// starting at lower or later.
func (e *engine) fitBackward(i, r int, lf, lower time.Time) (start, end time.Time, setup float64, ok bool) {
	res := e.res[r]
	tl := e.timeline[r]
	k1 := sort.Search(len(tl), func(k int) bool { return !tl[k].start.Before(lf) })
	for k := k1; k >= 0; k-- {
		// The gap before tl[k] (or before lf at the first round).
		t := lf
		if k < len(tl) && tl[k].start.Before(t) {
			t = tl[k].start
		}
		prev, hasPrev := e.prevFamily(r, k)
		setup = e.setupFor(r, prev, hasPrev, i)
		s, en, fits := res.Calendar.SubWork(t, e.work(i, r, setup))
		if !fits || s.Before(lower) {
			return time.Time{}, time.Time{}, 0, false
		}
		if k > 0 && s.Before(tl[k-1].end) {
			continue
		}
		if k < len(tl) {
			if need := e.setupFor(r, e.family[i], true, tl[k].op); need > tl[k].setup+1e-6 {
				continue
			}
		}
		if e.overlaps(r, s, en, i) {
			continue
		}
		return s, en, setup, true
	}
	return time.Time{}, time.Time{}, 0, false
}

// best places op i on the candidate machine where it ends first.
func (e *engine) best(i int, est time.Time) (r int, start, end time.Time, setup float64, ok bool) {
	for _, c := range e.p.Ops[i].Resources {
		if e.res[c] == nil {
			continue
		}
		s, en, su, fits := e.fitForward(i, c, est)
		if !fits {
			continue
		}
		if !ok || en.Before(end) {
			r, start, end, setup, ok = c, s, en, su, true
		}
	}
	return
}

// key orders operations by the rule (the setup rule's setup comes first and
// is compared by the caller).
func (e *engine) less(a, b int) bool {
	x, y := &e.p.Ops[a], &e.p.Ops[b]
	jx, jy := e.jobs[x.JobID], e.jobs[y.JobID]
	due := func(j *Job) int64 {
		if j == nil || j.Due.IsZero() {
			return math.MaxInt64
		}
		return j.Due.Unix()
	}
	prio := func(j *Job) int {
		if j == nil {
			return 9
		}
		return j.Priority
	}
	if e.p.Rule == RulePriority {
		if prio(jx) != prio(jy) {
			return prio(jx) < prio(jy)
		}
		if due(jx) != due(jy) {
			return due(jx) < due(jy)
		}
	} else {
		if due(jx) != due(jy) {
			return due(jx) < due(jy)
		}
		if prio(jx) != prio(jy) {
			return prio(jx) < prio(jy)
		}
	}
	code := func(j *Job) string {
		if j == nil {
			return ""
		}
		return j.Code
	}
	if code(jx) != code(jy) {
		return code(jx) < code(jy)
	}
	if x.Stage != y.Stage {
		return x.Stage < y.Stage
	}
	if x.Seq != y.Seq {
		return x.Seq < y.Seq
	}
	return x.Key < y.Key
}

// dispatch schedules the operations given, forward, as a non-delay
// dispatcher: among the ready operations that could start first, the rule
// picks one.
//
//nolint:gocyclo // one loop of the dispatcher: readiness, the conflict set, the rule, the placement
func (e *engine) dispatch(list []int) {
	in := map[int]bool{}
	for _, i := range list {
		in[i] = true
	}
	waiting := map[int]int{} // unsettled predecessors
	var ready []int
	for _, i := range list {
		n := 0
		for _, pi := range e.preds[i] {
			if !e.settled[pi] {
				n++
			}
		}
		waiting[i] = n
		if n == 0 {
			ready = append(ready, i)
		}
	}
	type cand struct {
		i     int
		est   time.Time // by order and predecessors
		start time.Time // estimated, after the machines' last work
		setup float64
	}
	for len(ready) > 0 {
		cands := make([]cand, 0, len(ready))
		var tmin time.Time
		for _, i := range ready {
			est, ok := e.release(i)
			if !ok {
				cands = append(cands, cand{i: i})
				continue
			}
			c := cand{i: i, est: est, setup: math.MaxFloat64}
			for _, r := range e.p.Ops[i].Resources {
				res := e.res[r]
				if res == nil {
					continue
				}
				t := est
				tl := e.timeline[r]
				n := len(tl)
				if n > 0 && tl[n-1].end.After(t) {
					t = tl[n-1].end
				}
				if w, ok := res.Calendar.NextWorking(t); ok {
					t = w
				}
				if c.start.IsZero() || t.Before(c.start) {
					c.start = t
				}
				if e.p.Rule == RuleSetup {
					prev, has := e.prevFamily(r, n)
					if su := e.setupFor(r, prev, has, i); su < c.setup {
						c.setup = su
					}
				}
			}
			if c.start.IsZero() {
				c.start = est
			}
			if tmin.IsZero() || c.start.Before(tmin) {
				tmin = c.start
			}
			cands = append(cands, c)
		}
		// Ready operations behind an unscheduled predecessor go first:
		// they are settled without a place.
		pick := -1
		for k, c := range cands {
			if c.est.IsZero() {
				pick = k
				break
			}
		}
		if pick < 0 {
			for k, c := range cands {
				if c.start.After(tmin) {
					continue
				}
				if pick < 0 {
					pick = k
					continue
				}
				b := cands[pick]
				if e.p.Rule == RuleSetup && c.setup != b.setup {
					if c.setup < b.setup {
						pick = k
					}
					continue
				}
				if e.less(c.i, b.i) {
					pick = k
				}
			}
		}
		c := cands[pick]
		for k, i := range ready {
			if i == c.i {
				ready = append(ready[:k], ready[k+1:]...)
				break
			}
		}
		if c.est.IsZero() {
			e.unschedule(c.i, "predecessor")
		} else if len(e.p.Ops[c.i].Resources) == 0 {
			e.unschedule(c.i, "no_resource")
		} else if r, s, en, su, ok := e.best(c.i, c.est); ok {
			e.commit(c.i, r, s, en, su)
		} else {
			e.unschedule(c.i, "horizon")
		}
		for _, si := range e.succs[c.i] {
			if !in[si] || e.settled[si] {
				continue
			}
			waiting[si]--
			if waiting[si] == 0 {
				ready = append(ready, si)
			}
		}
	}
}

// backward places each order as late as its due date allows; the orders
// without a due date, with work already fixed, or that cannot make it from
// now are scheduled forward after.
func (e *engine) backward(list []int) {
	byJob := map[int64][]int{}
	var jobs []int64
	for _, i := range list {
		j := e.p.Ops[i].JobID
		if _, ok := byJob[j]; !ok {
			jobs = append(jobs, j)
		}
		byJob[j] = append(byJob[j], i)
	}
	fixedJob := map[int64]bool{}
	for i := range e.p.Ops {
		if e.settled[i] && !e.p.Ops[i].Done {
			fixedJob[e.p.Ops[i].JobID] = true
		}
	}
	first := func(j int64) int { return byJob[j][0] }
	sort.SliceStable(jobs, func(a, b int) bool { return e.less(first(jobs[a]), first(jobs[b])) })
	var forward []int
	for _, j := range jobs {
		ops := byJob[j]
		job := e.jobs[j]
		if job == nil || job.Due.IsZero() || fixedJob[j] || !e.backwardJob(job, ops) {
			forward = append(forward, ops...)
		}
	}
	if len(forward) > 0 {
		sort.Ints(forward)
		e.dispatch(forward)
	}
}

// backwardJob places an order's operations backward from its due date; on
// failure it takes back what it placed and reports false.
func (e *engine) backwardJob(job *Job, ops []int) bool {
	lower := e.p.Now
	if job.Release.After(lower) {
		lower = job.Release
	}
	sort.SliceStable(ops, func(a, b int) bool {
		x, y := &e.p.Ops[ops[a]], &e.p.Ops[ops[b]]
		if x.Stage != y.Stage {
			return x.Stage > y.Stage
		}
		return x.Seq > y.Seq
	})
	var done []int
	fail := func() bool {
		for _, i := range done {
			e.uncommit(i)
		}
		return false
	}
	for _, i := range ops {
		op := &e.p.Ops[i]
		lf := job.Due
		for _, si := range e.succs[i] {
			if a := e.placed[si]; a != nil {
				at := a.Start.Add(-time.Duration(e.p.Ops[si].TransferS * float64(time.Second)))
				if at.Before(lf) {
					lf = at
				}
			}
		}
		var best *Placement
		for _, r := range op.Resources {
			if e.res[r] == nil {
				continue
			}
			s, en, su, ok := e.fitBackward(i, r, lf, lower)
			if ok && (best == nil || s.After(best.Start)) {
				best = &Placement{Resource: r, Start: s, End: en, SetupS: su}
			}
		}
		if best == nil {
			return fail()
		}
		e.commit(i, best.Resource, best.Start, best.End, best.SetupS)
		done = append(done, i)
	}
	return true
}

func (e *engine) result() *Result {
	out := &Result{Assignments: []Assignment{}, Unscheduled: []Unscheduled{}}
	for i := range e.p.Ops {
		if a := e.placed[i]; a != nil {
			out.Assignments = append(out.Assignments, *a)
		} else if r, ok := e.unsched[i]; ok {
			out.Unscheduled = append(out.Unscheduled, Unscheduled{Key: e.p.Ops[i].Key, Reason: r})
		}
	}
	sort.SliceStable(out.Assignments, func(a, b int) bool {
		x, y := out.Assignments[a], out.Assignments[b]
		if x.Resource != y.Resource {
			return x.Resource < y.Resource
		}
		if !x.Start.Equal(y.Start) {
			return x.Start.Before(y.Start)
		}
		return x.Key < y.Key
	})
	plan := NewPlan(e.p, out.Assignments)
	plan.e.unsched = e.unsched
	out.Conflicts = plan.Conflicts()
	out.KPI = plan.KPI()
	return out
}
