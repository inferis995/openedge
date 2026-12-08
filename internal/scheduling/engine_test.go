package scheduling

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/intervals"
)

var t0 = time.Date(2026, 12, 7, 6, 0, 0, 0, time.UTC) // a Monday, 06:00

func at(h float64) time.Time { return t0.Add(time.Duration(h * float64(time.Hour))) }

// dayShifts is 06:00–14:00 and 14:00–22:00 every day for n days.
func dayShifts(n int) *Calendar {
	var spans []intervals.Span
	for d := 0; d < n; d++ {
		day := t0.AddDate(0, 0, d)
		spans = append(spans, intervals.Span{From: day, To: day.Add(8 * time.Hour)}, intervals.Span{From: day.Add(8 * time.Hour), To: day.Add(16 * time.Hour)})
	}
	return NewCalendar(spans)
}

func always() *Calendar { return AlwaysOpen(t0, t0.AddDate(0, 0, 60)) }

func asg(r *Result) map[string]Assignment {
	m := map[string]Assignment{}
	for _, a := range r.Assignments {
		m[a.Key] = a
	}
	return m
}

func noOverlaps(t *testing.T, r *Result) {
	t.Helper()
	by := map[int][]Assignment{}
	for _, a := range r.Assignments {
		by[a.Resource] = append(by[a.Resource], a)
	}
	for res, list := range by {
		for i := range list {
			for j := i + 1; j < len(list); j++ {
				a, b := list[i], list[j]
				if a.Start.Before(b.End) && b.Start.Before(a.End) {
					t.Errorf("machine %d: %s [%s %s] overlaps %s [%s %s]", res, a.Key, a.Start, a.End, b.Key, b.Start, b.End)
				}
			}
		}
	}
}

func TestCalendarWork(t *testing.T) {
	c := dayShifts(3) // 06–22 every day
	s, e, ok := c.AddWork(at(-1), 3600)
	if !ok || !s.Equal(at(0)) || !e.Equal(at(1)) {
		t.Fatalf("start before the shift: %v %v %v", s, e, ok)
	}
	// 15 h from 08:00: 14 h to 22:00, then 1 h from 06:00 the next day.
	_, e, _ = c.AddWork(at(2), 15*3600)
	if !e.Equal(at(25)) {
		t.Fatalf("across the night: end %v, want %v", e, at(25))
	}
	// Back: 2 h ending at 07:00 next day starts at 21:00 today.
	s, e, ok = c.SubWork(at(25), 2*3600)
	if !ok || !s.Equal(at(15)) || !e.Equal(at(25)) {
		t.Fatalf("backward across the night: %v %v", s, e)
	}
	// Ending in the night: moved back to 22:00.
	s, e, _ = c.SubWork(at(20), 3600)
	if !e.Equal(at(16)) || !s.Equal(at(15)) {
		t.Fatalf("backward from the night: %v %v", s, e)
	}
	// Work that ends exactly at the end of a shift ends there, not at the next start.
	_, e, _ = c.AddWork(at(0), 16*3600)
	if !e.Equal(at(16)) {
		t.Fatalf("end at the end of the day: %v", e)
	}
	if got := c.WorkBetween(at(0), at(48)); got != 32*3600 {
		t.Fatalf("work in two days %v", got)
	}
	if _, _, ok := c.AddWork(at(0), 100*3600); ok {
		t.Fatal("past the calendar's end must fail")
	}
	if c.Working(at(17)) || !c.Working(at(10)) {
		t.Fatal("working")
	}
}

func baseProblem() *Problem {
	return &Problem{Now: t0, Rule: RuleEDD, Direction: Forward,
		Resources: []Resource{{ID: 1, Name: "M1", Calendar: always()}, {ID: 2, Name: "M2", Calendar: always()}}}
}

func TestPrecedenceAndTransfer(t *testing.T) {
	p := baseProblem()
	p.Jobs = []Job{{ID: 1, Code: "A", Priority: 5}}
	p.Ops = []Op{
		{Key: "a10", JobID: 1, Stage: 10, Resources: []int{1}, RunS: 3600},
		{Key: "a20", JobID: 1, Stage: 20, Resources: []int{2}, RunS: 1800, TransferS: 900},
		{Key: "a21", JobID: 1, Stage: 20, Resources: []int{1}, RunS: 600}, // parallel to a20
		{Key: "a30", JobID: 1, Stage: 30, Resources: []int{2}, RunS: 600},
	}
	r := Schedule(p)
	m := asg(r)
	if !m["a10"].Start.Equal(at(0)) || !m["a10"].End.Equal(at(1)) {
		t.Fatalf("a10 %+v", m["a10"])
	}
	if !m["a20"].Start.Equal(at(1.25)) {
		t.Fatalf("a20 starts after a10 + 15 min transfer: %v", m["a20"].Start)
	}
	if !m["a21"].Start.Equal(at(1)) {
		t.Fatalf("a21 has no transfer: %v", m["a21"].Start)
	}
	if !m["a30"].Start.Equal(m["a20"].End) {
		t.Fatalf("a30 waits for the whole stage 20: %v vs %v", m["a30"].Start, m["a20"].End)
	}
	if HasErrors(r.Conflicts) {
		t.Fatalf("conflicts %+v", r.Conflicts)
	}
}

func TestOneAtATimeAndCalendar(t *testing.T) {
	p := baseProblem()
	p.Resources = []Resource{{ID: 1, Name: "M1", Calendar: dayShifts(5)}}
	for i := 0; i < 5; i++ {
		p.Jobs = append(p.Jobs, Job{ID: int64(i + 1), Code: fmt.Sprintf("J%d", i), Priority: 5})
		p.Ops = append(p.Ops, Op{Key: fmt.Sprintf("j%d", i), JobID: int64(i + 1), Stage: 10, Resources: []int{1}, RunS: 5 * 3600})
	}
	r := Schedule(p)
	noOverlaps(t, r)
	if len(r.Assignments) != 5 {
		t.Fatalf("placed %d", len(r.Assignments))
	}
	// 25 h of work on a 16 h day: the fourth job crosses the night.
	m := asg(r)
	if !m["j3"].Start.Equal(at(15)) || !m["j3"].End.Equal(at(28)) {
		t.Fatalf("j3 resumes next morning: %v %v", m["j3"].Start, m["j3"].End)
	}
	for _, a := range r.Assignments {
		if !p.Resources[0].Calendar.Working(a.Start) {
			t.Fatalf("%s starts off shift", a.Key)
		}
	}
	if r.KPI.Utilization != 100 {
		t.Fatalf("utilization %v", r.KPI.Utilization)
	}
}

func TestDispatchRules(t *testing.T) {
	mk := func(rule Rule) *Result {
		p := baseProblem()
		p.Rule = rule
		p.Resources = p.Resources[:1]
		p.SameFamilyNoSetup = true
		p.Jobs = []Job{
			{ID: 1, Code: "A", Priority: 9, Due: at(5), Family: "red"},
			{ID: 2, Code: "B", Priority: 1, Due: at(50), Family: "blue"},
			{ID: 3, Code: "C", Priority: 5, Due: at(20), Family: "red"},
		}
		for _, j := range p.Jobs {
			p.Ops = append(p.Ops, Op{Key: j.Code, JobID: j.ID, Stage: 10, Resources: []int{1}, RunS: 3600, SetupS: 1800})
		}
		return Schedule(p)
	}
	order := func(r *Result) string {
		s := ""
		for _, a := range r.Assignments {
			s += a.Key
		}
		return s
	}
	if got := order(mk(RuleEDD)); got != "ACB" {
		t.Errorf("EDD %s", got)
	}
	if got := order(mk(RulePriority)); got != "BCA" {
		t.Errorf("priority %s", got)
	}
	// Setup: A (red, earliest due), then C (red: no setup), then B.
	r := mk(RuleSetup)
	if got := order(r); got != "ACB" {
		t.Errorf("setup %s", got)
	}
	if r.KPI.Setups != 2 {
		t.Errorf("setups %d, want 2 (A and B; C follows A)", r.KPI.Setups)
	}
	// Priority rule: B, C (red after blue: setup), A (red: none): 2 setups, A
	// still on time.
	if k := mk(RulePriority).KPI; k.Setups != 2 || k.LateOrders != 0 || k.MaxLateH != -1 {
		t.Errorf("priority KPIs %+v", k)
	}
}

func TestAlternativeResources(t *testing.T) {
	p := baseProblem()
	p.Jobs = []Job{{ID: 1, Code: "A"}, {ID: 2, Code: "B"}}
	p.Ops = []Op{
		{Key: "a", JobID: 1, Stage: 10, Resources: []int{1, 2}, RunS: 3600},
		{Key: "b", JobID: 2, Stage: 10, Resources: []int{1, 2}, RunS: 3600},
	}
	p.Resources[1].Efficiency = 0.8 // M2 is slower, still ends b first
	m := asg(Schedule(p))
	if m["a"].Resource != 1 || m["b"].Resource != 2 || !m["b"].End.Equal(at(1.25)) {
		t.Fatalf("alternative: %+v %+v", m["a"], m["b"])
	}
}

func TestPinnedStaysAndRunningOpKeepsItsMachine(t *testing.T) {
	p := baseProblem()
	p.Resources = p.Resources[:1]
	p.Jobs = []Job{{ID: 1, Code: "A"}, {ID: 2, Code: "B"}, {ID: 3, Code: "C"}}
	p.Ops = []Op{
		{Key: "a", JobID: 1, Stage: 10, Resources: []int{1}, RunS: 2 * 3600, Locked: true,
			Fixed: Placement{Resource: 1, Start: at(-1)}}, // running since an hour, 2 h left
		{Key: "b", JobID: 2, Stage: 10, Resources: []int{1}, RunS: 3600, Pinned: true,
			Fixed: Placement{Resource: 1, Start: at(4)}},
		{Key: "c", JobID: 3, Stage: 10, Resources: []int{1}, RunS: 3600},
	}
	r := Schedule(p)
	m := asg(r)
	if !m["a"].Start.Equal(at(-1)) || !m["a"].End.Equal(at(2)) || !m["a"].Locked {
		t.Fatalf("running %+v", m["a"])
	}
	if !m["b"].Start.Equal(at(4)) || !m["b"].Pinned {
		t.Fatalf("pinned moved: %+v", m["b"])
	}
	// c fits in the gap between a and b.
	if !m["c"].Start.Equal(at(2)) || !m["c"].End.Equal(at(3)) {
		t.Fatalf("c in the gap: %+v", m["c"])
	}
	noOverlaps(t, r)
}

func TestBackwardJustInTime(t *testing.T) {
	p := baseProblem()
	p.Direction = Backward
	p.Jobs = []Job{{ID: 1, Code: "A", Due: at(10)}, {ID: 2, Code: "B", Due: at(1)}, {ID: 3, Code: "C"}}
	p.Ops = []Op{
		{Key: "a10", JobID: 1, Stage: 10, Resources: []int{1}, RunS: 3600},
		{Key: "a20", JobID: 1, Stage: 20, Resources: []int{2}, RunS: 3600, TransferS: 1800},
		{Key: "b", JobID: 2, Stage: 10, Resources: []int{1}, RunS: 2 * 3600}, // cannot make it: forward
		{Key: "c", JobID: 3, Stage: 10, Resources: []int{2}, RunS: 3600},     // no due date: forward
	}
	r := Schedule(p)
	m := asg(r)
	if !m["a20"].End.Equal(at(10)) || !m["a20"].Start.Equal(at(9)) {
		t.Fatalf("a20 ends at the due date: %+v", m["a20"])
	}
	if !m["a10"].End.Equal(at(8.5)) {
		t.Fatalf("a10 ends a transfer before a20: %+v", m["a10"])
	}
	if !m["b"].Start.Equal(at(0)) {
		t.Fatalf("b forward from now: %+v", m["b"])
	}
	if !m["c"].Start.Equal(at(0)) {
		t.Fatalf("c forward: %+v", m["c"])
	}
	noOverlaps(t, r)
}

func TestUnschedulable(t *testing.T) {
	p := baseProblem()
	p.Resources = []Resource{{ID: 1, Calendar: AlwaysOpen(t0, at(2))}}
	p.Jobs = []Job{{ID: 1, Code: "A"}}
	p.Ops = []Op{
		{Key: "a10", JobID: 1, Stage: 10, Resources: []int{1}, RunS: 3 * 3600},
		{Key: "a20", JobID: 1, Stage: 20, Resources: []int{1}, RunS: 60},
		{Key: "x", JobID: 1, Stage: 5}, // no machine
	}
	r := Schedule(p)
	got := map[string]string{}
	for _, u := range r.Unscheduled {
		got[u.Key] = u.Reason
	}
	want := map[string]string{"x": "no_resource", "a10": "predecessor", "a20": "predecessor"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unscheduled %v", got)
	}
	p.Ops = p.Ops[:2]
	r = Schedule(p)
	if len(r.Unscheduled) != 2 || r.Unscheduled[0].Reason != "horizon" {
		t.Fatalf("horizon %+v", r.Unscheduled)
	}
}

type matrix map[string]float64

func (m matrix) Lookup(r int, from, to string) (float64, bool) {
	v, ok := m[fmt.Sprintf("%d:%s>%s", r, from, to)]
	return v, ok
}

func TestSetupMatrixAndInitialFamily(t *testing.T) {
	p := baseProblem()
	p.Resources = p.Resources[:1]
	p.Resources[0].InitialFamily = "white"
	p.Matrix = matrix{"0:white>black": 7200, "1:white>grey": 600}
	p.Jobs = []Job{{ID: 1, Code: "A", Family: "black", Due: at(1)}, {ID: 2, Code: "B", Family: "grey", Due: at(2)}}
	p.Ops = []Op{
		{Key: "a", JobID: 1, Stage: 10, Resources: []int{1}, RunS: 3600, SetupS: 1800},
		{Key: "b", JobID: 2, Stage: 10, Resources: []int{1}, RunS: 3600, SetupS: 1800},
	}
	m := asg(Schedule(p))
	if m["a"].SetupS != 7200 || !m["a"].End.Equal(at(3)) {
		t.Fatalf("white→black from the matrix (any machine): %+v", m["a"])
	}
	if m["b"].SetupS != 1800 {
		t.Fatalf("black→grey has no entry: the standard %+v", m["b"])
	}
}

//nolint:gocyclo // one move per rule
func TestMoveValidation(t *testing.T) {
	p := baseProblem()
	p.Resources = []Resource{{ID: 1, Calendar: dayShifts(5)}, {ID: 2, Calendar: dayShifts(5)}, {ID: 3, Calendar: dayShifts(5)}}
	p.Jobs = []Job{{ID: 1, Code: "A", Due: at(30)}, {ID: 2, Code: "B"}}
	p.Ops = []Op{
		{Key: "a10", JobID: 1, Stage: 10, Resources: []int{1}, RunS: 3600},
		{Key: "a20", JobID: 1, Stage: 20, Resources: []int{2, 3}, RunS: 3600},
		{Key: "b", JobID: 2, Stage: 10, Resources: []int{2}, RunS: 2 * 3600},
	}
	r := Schedule(p)
	pl := NewPlan(p, r.Assignments)
	m := asg(r)
	kinds := func(v MoveResult) []string {
		var out []string
		for _, c := range v.Conflicts {
			if c.Severity == SevError {
				out = append(out, c.Kind)
			}
		}
		return out
	}
	// a20 onto M2 at b's time: capacity.
	if v := pl.Validate(Move{Key: "a20", Resource: 2, Start: m["b"].Start.Add(30 * time.Minute)}); v.OK || !reflect.DeepEqual(kinds(v), []string{"capacity", "precedence"}) {
		t.Fatalf("capacity: %+v", v)
	}
	if v := pl.Validate(Move{Key: "a20", Resource: 1, Start: at(5)}); v.OK || kinds(v)[0] != "resource" {
		t.Fatalf("resource: %+v", v)
	}
	if v := pl.Validate(Move{Key: "a20", Resource: 3, Start: at(18)}); v.OK || kinds(v)[0] != "calendar" {
		t.Fatalf("calendar: %+v", v)
	}
	if v := pl.Validate(Move{Key: "a10", Resource: 1, Start: at(3)}); v.OK || kinds(v)[0] != "precedence" {
		t.Fatalf("a10 after a20 starts: %+v", v)
	}
	// Valid: a20 to M3 later in the day; it ends past due? no (due at 30).
	v := pl.Apply(Move{Key: "a20", Resource: 3, Start: at(5)})
	if !v.OK || !v.End.Equal(at(6)) {
		t.Fatalf("valid move %+v", v)
	}
	if a := pl.Assignments(); len(a) != 3 || HasErrors(pl.Conflicts()) {
		t.Fatalf("after the move %+v %+v", a, pl.Conflicts())
	}
	for _, a := range pl.Assignments() {
		if a.Key == "a20" && (!a.Pinned || a.Resource != 3) {
			t.Fatalf("moved op pinned on M3: %+v", a)
		}
	}
	// Late is a warning, not an error.
	v = pl.Validate(Move{Key: "a20", Resource: 3, Start: at(48)})
	if !v.OK || len(v.Conflicts) != 1 || v.Conflicts[0].Kind != "late" {
		t.Fatalf("late %+v", v)
	}
}

// bigProblem is n operations of n/5 orders (5 stages each) over r machines,
// each stage with an alternative, shifts two per day.
func bigProblem(n, r int, seed int64, rule Rule) *Problem {
	rnd := rand.New(rand.NewSource(seed))
	p := &Problem{Now: t0, Rule: rule, Direction: Forward, SameFamilyNoSetup: true}
	for i := 1; i <= r; i++ {
		p.Resources = append(p.Resources, Resource{ID: i, Name: fmt.Sprintf("M%d", i), Calendar: dayShifts(400)})
	}
	for j := 0; j < n/5; j++ {
		job := Job{ID: int64(j + 1), Code: fmt.Sprintf("OP-%05d", j), Priority: 1 + rnd.Intn(9),
			Due: t0.Add(time.Duration(24+rnd.Intn(24*60)) * time.Hour), Family: fmt.Sprintf("F%d", rnd.Intn(8))}
		p.Jobs = append(p.Jobs, job)
		for s := 0; s < 5; s++ {
			a := 1 + rnd.Intn(r)
			b := 1 + rnd.Intn(r)
			p.Ops = append(p.Ops, Op{Key: fmt.Sprintf("%d-%d", j, s), JobID: job.ID, Stage: (s + 1) * 10, Seq: (s + 1) * 10,
				Resources: []int{a, b}, SetupS: float64(300 + rnd.Intn(1800)), RunS: float64(1800 + rnd.Intn(4*3600)),
				TransferS: float64(rnd.Intn(3600))})
		}
	}
	return p
}

func TestDeterministicAndOrderIndependent(t *testing.T) {
	for _, rule := range []Rule{RuleEDD, RulePriority, RuleSetup} {
		a := Schedule(bigProblem(500, 10, 7, rule))
		p := bigProblem(500, 10, 7, rule)
		// The same problem with its operations and orders shuffled.
		rnd := rand.New(rand.NewSource(1))
		rnd.Shuffle(len(p.Ops), func(i, j int) { p.Ops[i], p.Ops[j] = p.Ops[j], p.Ops[i] })
		rnd.Shuffle(len(p.Jobs), func(i, j int) { p.Jobs[i], p.Jobs[j] = p.Jobs[j], p.Jobs[i] })
		b := Schedule(p)
		if !reflect.DeepEqual(a.Assignments, b.Assignments) {
			t.Fatalf("%s: not deterministic", rule)
		}
		noOverlaps(t, a)
		if HasErrors(a.Conflicts) || a.KPI.Unscheduled != 0 {
			t.Fatalf("%s: %d unscheduled, conflicts %v", rule, a.KPI.Unscheduled, a.Conflicts[:min(3, len(a.Conflicts))])
		}
	}
}

func TestFiveThousandOperationsInSeconds(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	for _, rule := range []Rule{RuleEDD, RuleSetup} {
		p := bigProblem(5000, 50, 42, rule)
		start := time.Now()
		r := Schedule(p)
		took := time.Since(start)
		t.Logf("%s: 5000 operations on 50 machines in %v: %d late of %d, utilization %.1f%%, %d setups",
			rule, took, r.KPI.LateOrders, r.KPI.Orders, r.KPI.Utilization, r.KPI.Setups)
		if limit := 5 * time.Second; (!raceEnabled && took > limit) || took > 20*limit {
			t.Fatalf("too slow: %v", took)
		}
		if r.KPI.Scheduled != 5000 || HasErrors(r.Conflicts) {
			t.Fatalf("scheduled %d, errors %v", r.KPI.Scheduled, HasErrors(r.Conflicts))
		}
	}
}

func BenchmarkSchedule5000x50(b *testing.B) {
	for _, rule := range []Rule{RuleEDD, RulePriority, RuleSetup} {
		b.Run(string(rule), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				p := bigProblem(5000, 50, 42, rule)
				b.StartTimer()
				Schedule(p)
			}
		})
	}
	b.Run("backward", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			p := bigProblem(5000, 50, 42, RuleEDD)
			p.Direction = Backward
			b.StartTimer()
			Schedule(p)
		}
	})
}
