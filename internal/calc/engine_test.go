package calc

import (
	"context"
	"sync"
	"testing"
	"time"
)

// fakeStore is an engine's database in memory.
type fakeStore struct {
	mu     sync.Mutex
	defs   []Definition
	rules  []RuleDef
	sets   map[int]*TagSet
	states map[int]RuleState
	hist   map[int][]Sample
	events []RuleEvent
	calcSt map[int]CalcStatus
	ruleSt map[int]RuleStatus
}

func (f *fakeStore) Load(context.Context) ([]Definition, []RuleDef, map[int]*TagSet, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Definition(nil), f.defs...), append([]RuleDef(nil), f.rules...), f.sets, nil
}
func (f *fakeStore) RuleStates(context.Context) (map[int]RuleState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[int]RuleState{}
	for k, v := range f.states {
		out[k] = v
	}
	return out, nil
}
func (f *fakeStore) Samples(_ context.Context, id int, from, to int64, each func(Sample)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Sample
	for _, s := range f.hist[id] {
		switch {
		case s.Ts <= from:
			out = []Sample{s} // the one held at from
		case s.Ts <= to:
			out = append(out, s)
		}
	}
	for _, s := range out {
		each(s)
	}
	return nil
}
func (f *fakeStore) SaveStatus(_ context.Context, c []CalcStatus, r []RuleStatus) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, x := range c {
		f.calcSt[x.TagID] = x
	}
	for _, x := range r {
		f.ruleSt[x.RuleID] = x
	}
	return nil
}
func (f *fakeStore) RecordTransition(_ context.Context, ev *RuleEvent) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, *ev)
	f.states[ev.RuleID] = ev.State
	return int64(len(f.events)), nil
}

// fakeOut records what the engine published.
type fakeOut struct {
	mu     sync.Mutex
	values map[int][]Sample
	events []RuleEvent
}

func (o *fakeOut) PublishValue(_, tag int, s Sample) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.values[tag] = append(o.values[tag], s)
	return nil
}
func (o *fakeOut) RuleEvent(ev *RuleEvent) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.events = append(o.events, *ev)
}
func (o *fakeOut) last(tag int) (Sample, int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	v := o.values[tag]
	if len(v) == 0 {
		return Sample{}, 0
	}
	return v[len(v)-1], len(v)
}

// clock is a settable time.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newEngine(t *testing.T, st *fakeStore) (*Engine, *fakeOut, *clock) {
	t.Helper()
	out := &fakeOut{values: map[int][]Sample{}}
	clk := &clock{t: time.UnixMilli(1_700_000_000_000)}
	e := &Engine{Store: st, Out: out, Workers: 4, Clock: clk.now, TickEvery: 5 * time.Millisecond,
		FlushEvery: 20 * time.Millisecond, Logf: t.Logf}
	e.SetActive(true)
	e.Start(context.Background())
	t.Cleanup(e.Stop)
	return e, out, clk
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func plantStore() *fakeStore {
	set := NewTagSet()
	for id, alias := range map[int]string{1: "power", 2: "flow", 3: "counter", 10: "kw2", 11: "kw4", 12: "kw8", 20: "energy", 30: "status"} {
		set.Add(id, alias)
	}
	other := NewTagSet()
	other.Add(99, "foreign")
	return &fakeStore{sets: map[int]*TagSet{7: set, 8: other}, states: map[int]RuleState{}, hist: map[int][]Sample{},
		calcSt: map[int]CalcStatus{}, ruleSt: map[int]RuleStatus{}}
}

func TestEngineChainEvaluatesInOrder(t *testing.T) {
	st := plantStore()
	upd := time.Unix(1, 0)
	st.defs = []Definition{
		// A 3-level chain, declared out of order.
		{TagID: 12, OrgID: 7, Expression: "kw4 * 2", Trigger: OnChange, Enabled: true, UpdatedAt: upd},
		{TagID: 10, OrgID: 7, Expression: "power * 2", Trigger: OnChange, Enabled: true, UpdatedAt: upd},
		{TagID: 11, OrgID: 7, Expression: "kw2 * 2", Trigger: OnChange, Enabled: true, UpdatedAt: upd},
	}
	e, out, clk := newEngine(t, st)
	e.Observe(1, 5.0, clk.now().UnixMilli(), Good)
	eventually(t, "the chain", func() bool { s, _ := out.last(12); return s.V == 40 })
	if s, n := out.last(10); s.V != 10 || n != 1 {
		t.Fatalf("first level: %+v (%d)", s, n)
	}
	// The same value again changes nothing: nothing is republished.
	e.Observe(1, 5.0, clk.now().UnixMilli()+1, Good)
	e.Observe(1, 6.0, clk.now().UnixMilli()+2, Good)
	eventually(t, "the next value", func() bool { s, _ := out.last(12); return s.V == 48 })
	if _, n := out.last(12); n != 2 {
		t.Fatalf("an unchanged result must not be published again: %d publications", n)
	}
	// Bad quality flows down the chain.
	e.Observe(1, 6.0, clk.now().UnixMilli()+3, Bad)
	eventually(t, "bad quality at the end of the chain", func() bool { s, _ := out.last(12); return s.Q == Bad })
	// Our own published values coming back from the broker are ignored.
	e.Observe(10, 1234.0, clk.now().UnixMilli()+4, Good)
	time.Sleep(20 * time.Millisecond)
	if s, _ := out.last(11); s.V == 2468 {
		t.Fatal("an echo of a calculated tag re-evaluated what reads it")
	}
}

func TestEngineRefusesForeignTagsAndCycles(t *testing.T) {
	st := plantStore()
	upd := time.Unix(1, 0)
	st.defs = []Definition{
		// Bound by hand to a tag of organization 8: never evaluated.
		{TagID: 20, OrgID: 7, Expression: "x + 1", Bindings: Bindings{"x": 99}, Trigger: OnChange, Enabled: true, UpdatedAt: upd},
		// A cycle written straight into the database.
		{TagID: 10, OrgID: 7, Expression: "kw4 + power", Trigger: OnChange, Enabled: true, UpdatedAt: upd},
		{TagID: 11, OrgID: 7, Expression: "kw2 + 1", Trigger: OnChange, Enabled: true, UpdatedAt: upd},
	}
	e, out, clk := newEngine(t, st)
	if s := e.Stats(); s.Calcs != 0 {
		t.Fatalf("nothing may run: %+v", s)
	}
	e.Observe(99, 1.0, clk.now().UnixMilli(), Good)
	e.Observe(1, 1.0, clk.now().UnixMilli(), Good)
	time.Sleep(30 * time.Millisecond)
	if _, n := out.last(20); n != 0 {
		t.Fatal("a value of another organization reached a calculated tag")
	}
	eventually(t, "the reasons", func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.calcSt[20].Error != "" && st.calcSt[10].Error != ""
	})
}

func TestEnginePeriodicAndWindows(t *testing.T) {
	st := plantStore()
	upd := time.Unix(1, 0)
	st.defs = []Definition{
		{TagID: 20, OrgID: 7, Expression: `integral(power, "1h")`, Trigger: Periodic, PeriodMs: 60_000, Enabled: true, UpdatedAt: upd},
	}
	// The history has the last hour: 60 kW throughout.
	base := int64(1_700_000_000_000)
	st.hist[1] = []Sample{{Ts: base - 3_600_000, V: 60}}
	e, out, clk := newEngine(t, st)
	_ = e
	// Give the prefill a moment, then cross the next minute.
	time.Sleep(30 * time.Millisecond)
	clk.add(time.Minute)
	eventually(t, "the periodic evaluation", func() bool { s, n := out.last(20); return n > 0 && s.Q == Good })
	if s, _ := out.last(20); s.V < 59.9 || s.V > 60.1 {
		t.Fatalf("an hour at 60 kW is 60 kWh, got %+v", s)
	}
}

func TestEngineRuleWithFor(t *testing.T) {
	st := plantStore()
	upd := time.Unix(1, 0)
	st.rules = []RuleDef{{ID: 5, OrgID: 7, Name: "hot", Condition: "power > 80", ClearCondition: "power < 75",
		Timing: RuleTiming{For: 5000}, Enabled: true, UpdatedAt: upd}}
	e, out, clk := newEngine(t, st)
	now := func() int64 { return clk.now().UnixMilli() }
	e.Observe(1, 85.0, now(), Good)
	eventually(t, "pending", func() bool { out.mu.Lock(); defer out.mu.Unlock(); return len(out.events) == 1 })
	clk.add(6 * time.Second)
	eventually(t, "active after the delay, with no new value", func() bool {
		out.mu.Lock()
		defer out.mu.Unlock()
		return len(out.events) == 2 && out.events[1].To == StateActive && out.events[1].Fired
	})
	// Within the hysteresis: still active.
	e.Observe(1, 78.0, now(), Good)
	time.Sleep(20 * time.Millisecond)
	e.Observe(1, 70.0, now(), Good)
	eventually(t, "cleared", func() bool {
		out.mu.Lock()
		defer out.mu.Unlock()
		return len(out.events) == 3 && out.events[2].To == StateCleared
	})
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.states[5].State != StateCleared {
		t.Fatalf("the state is recorded: %+v", st.states[5])
	}
}

// Values that come hours late, for a tag with more samples than are kept one
// by one, reach the windows from the history.
func TestLateValuesReachTheWindow(t *testing.T) {
	st := plantStore()
	st.defs = []Definition{{TagID: 20, OrgID: 7, Expression: `max(power, "12h")`, Trigger: Periodic, PeriodMs: 1000, Enabled: true}}
	now := int64(1_700_000_000_000)
	var h []Sample
	for ts := now - 13*3_600_000; ts < now; ts += 1000 {
		h = append(h, Sample{Ts: ts, V: 5})
	}
	st.hist[1] = h
	e, out, clk := newEngine(t, st)
	eventually(t, "the window from the history", func() bool {
		clk.add(time.Second)
		s, _ := out.last(20)
		return s.V == 5 && s.Q == Good
	})
	late := Sample{Ts: now - 5*3_600_000 + 500, V: 80}
	e.Observe(1, late.V, late.Ts, Good)
	st.mu.Lock()
	for i := range h {
		if h[i].Ts > late.Ts {
			st.hist[1] = append(append(append([]Sample(nil), h[:i]...), late), h[i:]...)
			break
		}
	}
	st.mu.Unlock()
	eventually(t, "the late value", func() bool {
		clk.add(10 * time.Second)
		s, _ := out.last(20)
		return s.V == 80
	})
}
