package scheduling

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// Conflict is something wrong in a plan. Errors stop a plan from being
// published and a move from being made; warnings are shown.
type Conflict struct {
	Kind     string   `json:"kind"`     // capacity, precedence, calendar, resource, locked, horizon, past, release, late, unscheduled, material
	Severity string   `json:"severity"` // error, warning
	Keys     []string `json:"keys"`     // the operations involved
	OrderID  int64    `json:"order_id,omitempty"`
	Resource int      `json:"resource,omitempty"`
	// Minutes is how much: the overlap, the lateness, the precedence gap.
	Minutes float64 `json:"minutes,omitempty"`
	Message string  `json:"message"`
}

// Severities.
const (
	SevError   = "error"
	SevWarning = "warning"
)

// HasErrors reports whether any conflict is an error.
func HasErrors(list []Conflict) bool {
	for _, c := range list {
		if c.Severity == SevError {
			return true
		}
	}
	return false
}

// KPI are a plan's figures.
type KPI struct {
	Ops          int           `json:"ops"`
	Scheduled    int           `json:"scheduled"`
	Unscheduled  int           `json:"unscheduled"`
	Orders       int           `json:"orders"`
	LateOrders   int           `json:"late_orders"`
	OnTimePct    float64       `json:"on_time_pct"`
	TardinessH   float64       `json:"tardiness_h"`
	MaxLateH     float64       `json:"max_lateness_h"`
	Setups       int           `json:"setups"`
	SetupH       float64       `json:"setup_h"`
	Start        *time.Time    `json:"start,omitempty"`
	End          *time.Time    `json:"end,omitempty"`
	MakespanH    float64       `json:"makespan_h"`
	Utilization  float64       `json:"utilization_pct"`
	Resources    []ResourceKPI `json:"resources"`
	OrdersDetail []OrderKPI    `json:"orders_detail,omitempty"`
}

// ResourceKPI is a machine's load in the plan.
type ResourceKPI struct {
	ID          int     `json:"id"`
	Name        string  `json:"name"`
	Ops         int     `json:"ops"`
	BusyH       float64 `json:"busy_h"`
	AvailableH  float64 `json:"available_h"`
	Utilization float64 `json:"utilization_pct"`
	Setups      int     `json:"setups"`
	SetupH      float64 `json:"setup_h"`
}

// OrderKPI is an order's end against its due date.
type OrderKPI struct {
	OrderID  int64      `json:"order_id"`
	Code     string     `json:"code"`
	Start    *time.Time `json:"start,omitempty"`
	End      *time.Time `json:"end,omitempty"`
	Due      *time.Time `json:"due,omitempty"`
	LateH    float64    `json:"lateness_h"` // positive: late
	Late     bool       `json:"late"`
	Complete bool       `json:"complete"` // every operation placed
}

// Plan is a problem with its assignments: what conflicts, KPIs and moves
// are worked out on (the scheduler's result, or a stored plan).
type Plan struct {
	p     *Problem
	e     *engine
	byKey map[string]int
	asg   map[int]*Assignment
}

// NewPlan wraps the assignments of a problem.
func NewPlan(p *Problem, asg []Assignment) *Plan {
	e := newEngine(p)
	pl := &Plan{p: p, e: e, byKey: map[string]int{}, asg: map[int]*Assignment{}}
	for i := range p.Ops {
		pl.byKey[p.Ops[i].Key] = i
	}
	for k := range asg {
		a := asg[k]
		i, ok := pl.byKey[a.Key]
		if !ok {
			continue
		}
		pl.asg[i] = &a
		if e.res[a.Resource] != nil {
			e.insert(a.Resource, slot{start: a.Start, end: a.End, op: i, setup: a.SetupS})
		}
		e.placed[i] = &a
		e.ended[i] = a.End
	}
	return pl
}

// Assignments are the plan's operations in place, by machine and start.
func (pl *Plan) Assignments() []Assignment {
	out := make([]Assignment, 0, len(pl.asg))
	for _, a := range pl.asg {
		out = append(out, *a)
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Resource != out[b].Resource {
			return out[a].Resource < out[b].Resource
		}
		if !out[a].Start.Equal(out[b].Start) {
			return out[a].Start.Before(out[b].Start)
		}
		return out[a].Key < out[b].Key
	})
	return out
}

func mins(d time.Duration) float64 { return math.Round(d.Minutes()*10) / 10 }

// predEnd is when op i may start by its predecessors (zero: none placed).
func (pl *Plan) predEnd(i int) (time.Time, []string) {
	var t time.Time
	var keys []string
	op := &pl.p.Ops[i]
	for _, pi := range pl.e.preds[i] {
		var end time.Time
		switch {
		case pl.p.Ops[pi].Done:
			end = pl.e.ended[pi]
		case pl.asg[pi] != nil:
			end = pl.asg[pi].End
		default:
			continue
		}
		at := end.Add(time.Duration(op.TransferS * float64(time.Second)))
		if at.After(t) {
			t = at
			keys = []string{pl.p.Ops[pi].Key}
		}
	}
	return t, keys
}

// Conflicts checks the whole plan.
//
//nolint:gocyclo // one check per kind of conflict
func (pl *Plan) Conflicts() []Conflict {
	out := []Conflict{}
	p := pl.p
	// One operation at a time per machine.
	rids := make([]int, 0, len(pl.e.timeline))
	for r := range pl.e.timeline {
		rids = append(rids, r)
	}
	sort.Ints(rids)
	for _, r := range rids {
		tl := pl.e.timeline[r]
		for a := 0; a < len(tl); a++ {
			for b := a + 1; b < len(tl) && tl[b].start.Before(tl[a].end); b++ {
				ov := tl[a].end.Sub(tl[b].start)
				if tl[b].end.Before(tl[a].end) {
					ov = tl[b].end.Sub(tl[b].start)
				}
				if ov <= 0 {
					continue
				}
				out = append(out, Conflict{Kind: "capacity", Severity: SevError, Resource: r,
					Keys: []string{p.Ops[tl[a].op].Key, p.Ops[tl[b].op].Key}, Minutes: mins(ov),
					Message: fmt.Sprintf("%s and %s overlap on the same machine", p.Ops[tl[a].op].Key, p.Ops[tl[b].op].Key)})
			}
		}
	}
	idx := make([]int, 0, len(pl.asg))
	for i := range pl.asg {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	for _, i := range idx {
		a := pl.asg[i]
		op := &p.Ops[i]
		if at, keys := pl.predEnd(i); !at.IsZero() && a.Start.Before(at) && !op.Locked {
			out = append(out, Conflict{Kind: "precedence", Severity: SevError, Keys: append([]string{op.Key}, keys...),
				OrderID: op.JobID, Minutes: mins(at.Sub(a.Start)),
				Message: fmt.Sprintf("%s starts before the previous stage ends (and its transfer time)", op.Key)})
		}
		if !op.Locked && !contains(op.Resources, a.Resource) {
			out = append(out, Conflict{Kind: "resource", Severity: SevError, Keys: []string{op.Key}, Resource: a.Resource,
				Message: fmt.Sprintf("%s is on a machine that cannot do it", op.Key)})
		}
		if res := pl.e.res[a.Resource]; res != nil && !op.Locked && a.End.After(a.Start) && !res.Calendar.Working(a.Start) {
			out = append(out, Conflict{Kind: "calendar", Severity: SevWarning, Keys: []string{op.Key}, Resource: a.Resource,
				Message: fmt.Sprintf("%s starts outside the machine's working time", op.Key)})
		}
	}
	for i := range p.Ops {
		if _, ok := pl.asg[i]; ok || p.Ops[i].Done {
			continue
		}
		reason := "unscheduled"
		if r, ok := pl.e.unsched[i]; ok {
			reason = r
		}
		out = append(out, Conflict{Kind: "unscheduled", Severity: SevWarning, Keys: []string{p.Ops[i].Key}, OrderID: p.Ops[i].JobID,
			Message: fmt.Sprintf("%s is not in the plan (%s)", p.Ops[i].Key, reason)})
	}
	for _, o := range pl.orders() {
		if o.Late {
			out = append(out, Conflict{Kind: "late", Severity: SevWarning, OrderID: o.OrderID, Minutes: math.Round(o.LateH * 60),
				Message: fmt.Sprintf("order %s ends after its due date", o.Code)})
		}
	}
	return out
}

func contains(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// orders are the orders' ends against their due dates.
func (pl *Plan) orders() []OrderKPI {
	p := pl.p
	type acc struct {
		start, end time.Time
		total, in  int
	}
	m := map[int64]*acc{}
	for i := range p.Ops {
		op := &p.Ops[i]
		a := m[op.JobID]
		if a == nil {
			a = &acc{}
			m[op.JobID] = a
		}
		if op.Done {
			continue
		}
		a.total++
		if x := pl.asg[i]; x != nil {
			a.in++
			if a.start.IsZero() || x.Start.Before(a.start) {
				a.start = x.Start
			}
			if x.End.After(a.end) {
				a.end = x.End
			}
		}
	}
	out := make([]OrderKPI, 0, len(p.Jobs))
	for k := range p.Jobs {
		j := &p.Jobs[k]
		a := m[j.ID]
		if a == nil || a.total == 0 {
			continue
		}
		o := OrderKPI{OrderID: j.ID, Code: j.Code, Complete: a.in == a.total}
		if !a.start.IsZero() {
			s, e := a.start, a.end
			o.Start, o.End = &s, &e
		}
		if !j.Due.IsZero() {
			d := j.Due
			o.Due = &d
			if o.End != nil {
				o.LateH = math.Round(o.End.Sub(d).Hours()*100) / 100
				o.Late = o.End.After(d)
			}
		}
		out = append(out, o)
	}
	return out
}

// KPI works out the plan's figures.
//
//nolint:gocyclo // one figure after another
func (pl *Plan) KPI() KPI {
	p := pl.p
	k := KPI{Resources: []ResourceKPI{}}
	for i := range p.Ops {
		if p.Ops[i].Done {
			continue
		}
		k.Ops++
		if pl.asg[i] != nil {
			k.Scheduled++
		} else {
			k.Unscheduled++
		}
	}
	var start, end time.Time
	for _, a := range pl.asg {
		if start.IsZero() || a.Start.Before(start) {
			start = a.Start
		}
		if a.End.After(end) {
			end = a.End
		}
	}
	if !start.IsZero() {
		s, e := start, end
		k.Start, k.End = &s, &e
		k.MakespanH = round2(end.Sub(p.Now).Hours())
	}
	var busyAll, availAll float64
	for ri := range p.Resources {
		r := &p.Resources[ri]
		rk := ResourceKPI{ID: r.ID, Name: r.Name}
		for _, s := range pl.e.timeline[r.ID] {
			rk.Ops++
			// Work inside the plan's window, from now on.
			busy := r.Calendar.WorkBetween(maxT(s.start, p.Now), maxT(s.end, p.Now))
			rk.BusyH += busy / 3600
			if s.setup > 0 {
				rk.Setups++
				rk.SetupH += s.setup / 3600
			}
		}
		if !end.IsZero() && end.After(p.Now) {
			rk.AvailableH = r.Calendar.WorkBetween(p.Now, end) / 3600
		}
		if rk.AvailableH > 0 {
			rk.Utilization = round1(math.Min(100, 100*rk.BusyH/rk.AvailableH))
		}
		if rk.Ops > 0 {
			busyAll += rk.BusyH
			availAll += rk.AvailableH
		}
		k.Setups += rk.Setups
		k.SetupH += rk.SetupH
		rk.BusyH, rk.AvailableH, rk.SetupH = round2(rk.BusyH), round2(rk.AvailableH), round2(rk.SetupH)
		k.Resources = append(k.Resources, rk)
	}
	if availAll > 0 {
		k.Utilization = round1(math.Min(100, 100*busyAll/availAll))
	}
	k.SetupH = round2(k.SetupH)
	k.OrdersDetail = pl.orders()
	for _, o := range k.OrdersDetail {
		k.Orders++
		if o.Late {
			k.LateOrders++
			k.TardinessH += o.LateH
		}
		if o.LateH > k.MaxLateH || k.Orders == 1 {
			k.MaxLateH = o.LateH
		}
	}
	k.TardinessH = round2(k.TardinessH)
	if k.Orders > 0 {
		k.OnTimePct = round1(100 * float64(k.Orders-k.LateOrders) / float64(k.Orders))
	}
	return k
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }

func maxT(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// Move is a planner's move of one operation.
type Move struct {
	Key      string    `json:"key"`
	Resource int       `json:"resource"`
	Start    time.Time `json:"start"`
}

// MoveResult is what a move would give: the operation's new place and what
// it conflicts with.
type MoveResult struct {
	OK        bool       `json:"ok"`
	Start     time.Time  `json:"start"`
	End       time.Time  `json:"end"`
	SetupS    float64    `json:"setup_s"`
	Conflicts []Conflict `json:"conflicts"`
}

// Validate checks a move without making it.
//
//nolint:gocyclo // one check per rule a move must keep
func (pl *Plan) Validate(m Move) MoveResult {
	res := MoveResult{Start: m.Start, Conflicts: []Conflict{}}
	add := func(kind, sev, msg string, keys ...string) {
		res.Conflicts = append(res.Conflicts, Conflict{Kind: kind, Severity: sev, Keys: append([]string{m.Key}, keys...),
			Resource: m.Resource, Message: msg})
	}
	i, ok := pl.byKey[m.Key]
	if !ok {
		add("unscheduled", SevError, "no such operation in the plan")
		return res
	}
	op := &pl.p.Ops[i]
	if op.Done || op.Locked {
		add("locked", SevError, "the operation is running or completed: it stays where it is")
		return res
	}
	r := pl.e.res[m.Resource]
	if r == nil || !contains(op.Resources, m.Resource) {
		add("resource", SevError, "this machine cannot do the operation")
		return res
	}
	if m.Start.Before(pl.p.Now.Add(-time.Minute)) {
		add("past", SevError, "an operation cannot be moved into the past")
	}
	if !r.Calendar.Working(m.Start) {
		add("calendar", SevError, "the machine does not work at that time (outside its shifts, a holiday, maintenance or a block)")
	}
	// The setup after what runs before it on the machine.
	tl := pl.e.timeline[m.Resource]
	prevK := -1
	for k := range tl {
		if tl[k].op == i {
			continue
		}
		if tl[k].start.After(m.Start) || (tl[k].start.Equal(m.Start) && tl[k].op > i) {
			break
		}
		prevK = k
	}
	prev, hasPrev := "", false
	if prevK >= 0 {
		prev, hasPrev = pl.e.family[tl[prevK].op], true
	} else if f := r.InitialFamily; f != "" {
		prev, hasPrev = f, true
	}
	res.SetupS = pl.e.setupFor(m.Resource, prev, hasPrev, i)
	w := pl.e.work(i, m.Resource, res.SetupS)
	if _, end, ok := r.Calendar.AddWork(m.Start, w); ok {
		res.End = end
	} else {
		res.End = m.Start.Add(time.Duration(w * float64(time.Second)))
		add("horizon", SevError, "the machine's calendar ends before the operation would")
	}
	for _, x := range tl {
		if x.op == i || !x.start.Before(res.End) {
			continue
		}
		if x.end.After(m.Start) && res.End.After(x.start) {
			add("capacity", SevError, "the machine is busy with "+pl.p.Ops[x.op].Key+" then", pl.p.Ops[x.op].Key)
		}
	}
	if at, keys := pl.predEnd(i); !at.IsZero() && m.Start.Before(at) {
		add("precedence", SevError, "it would start before the previous stage ends (and its transfer time)", keys...)
	}
	for _, si := range pl.e.succs[i] {
		a := pl.asg[si]
		if a == nil {
			continue
		}
		at := res.End.Add(time.Duration(pl.p.Ops[si].TransferS * float64(time.Second)))
		if a.Start.Before(at) {
			add("precedence", SevError, "it would end after the next stage starts ("+pl.p.Ops[si].Key+")", pl.p.Ops[si].Key)
		}
	}
	if j := pl.e.jobs[op.JobID]; j != nil {
		if !j.Release.IsZero() && m.Start.Before(j.Release) {
			add("release", SevWarning, "it would start before the order's release date")
		}
		if !j.Due.IsZero() && res.End.After(j.Due) {
			add("late", SevWarning, "it would end after the order's due date")
		}
	}
	res.OK = !HasErrors(res.Conflicts)
	return res
}

// Apply makes a valid move: the operation goes there and is pinned.
func (pl *Plan) Apply(m Move) MoveResult {
	v := pl.Validate(m)
	if !v.OK {
		return v
	}
	i := pl.byKey[m.Key]
	if a := pl.asg[i]; a != nil {
		pl.e.remove(a.Resource, i)
	}
	a := &Assignment{Key: m.Key, Placement: Placement{Resource: m.Resource, Start: v.Start, End: v.End, SetupS: v.SetupS},
		RunS: pl.p.Ops[i].RunS / pl.e.res[m.Resource].Efficiency, Pinned: true}
	pl.asg[i] = a
	pl.e.placed[i] = a
	pl.e.ended[i] = a.End
	pl.e.insert(m.Resource, slot{start: a.Start, end: a.End, op: i, setup: a.SetupS})
	return v
}

// SetPinned pins or unpins an operation in place.
func (pl *Plan) SetPinned(key string, pinned bool) bool {
	i, ok := pl.byKey[key]
	if !ok || pl.asg[i] == nil {
		return false
	}
	pl.asg[i].Pinned = pinned
	return true
}
