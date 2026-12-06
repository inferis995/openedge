package calc

import (
	"errors"
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

const minute = 60_000

func TestIntegralIsEnergyFromPower(t *testing.T) {
	// 10 kW held from before the window, 40 kW from minute 30: one hour is
	// 0.5 h × 10 + 0.5 h × 40 = 25 kWh.
	s := []Sample{{Ts: -5 * minute, V: 10}, {Ts: 30 * minute, V: 40}}
	v, q, ok := WindowIntegral(s, 0, 60*minute)
	if !ok || q != Good || !near(v, 25) {
		t.Fatalf("got %v %v %v", v, q, ok)
	}
	// A bad sample opens a gap: from minute 30 to 45 nothing is counted.
	s = []Sample{{Ts: 0, V: 10}, {Ts: 30 * minute, V: 0, Q: Bad}, {Ts: 45 * minute, V: 40}}
	if v, _, _ := WindowIntegral(s, 0, 60*minute); !near(v, 5+10) {
		t.Fatalf("gap: %v", v)
	}
	if _, q, ok := WindowIntegral([]Sample{{Ts: 1, Q: Bad}}, 0, 60*minute); ok || q != Bad {
		t.Fatal("nothing good: bad")
	}
}

func TestAvgIsTimeWeighted(t *testing.T) {
	// 0 for 50 minutes, 60 for the last 10: the average is 10, not 30.
	s := []Sample{{Ts: -1, V: 0}, {Ts: 50 * minute, V: 60}}
	if v, _, _ := WindowAvg(s, 0, 60*minute); !near(v, 10) {
		t.Fatalf("avg %v", v)
	}
	// The latest sample bad: computed from the good ones, uncertain.
	s = append(s, Sample{Ts: 55 * minute, Q: Bad})
	if v, q, ok := WindowAvg(s, 0, 60*minute); !ok || q != Uncertain || !near(v, 60*5.0/55) {
		t.Fatalf("avg %v q %v", v, q)
	}
	// A single sample at the end: its value.
	if v, _, ok := WindowAvg([]Sample{{Ts: 60 * minute, V: 7}}, 0, 60*minute); !ok || v != 7 {
		t.Fatalf("avg of one %v", v)
	}
}

func TestMinMaxIncludeTheHeldValue(t *testing.T) {
	s := []Sample{{Ts: -1, V: 100}, {Ts: 10, V: 20}, {Ts: 20, V: 50}}
	if v, _, _ := WindowMax(s, 0, 30); v != 100 {
		t.Fatalf("max %v: the value held when the window opened counts", v)
	}
	if v, _, _ := WindowMin(s, 0, 30); v != 20 {
		t.Fatalf("min %v", v)
	}
}

func TestDelta(t *testing.T) {
	s := []Sample{{Ts: -10, V: 1000}, {Ts: 10, V: 1200}, {Ts: 20, V: 1250}}
	if v, _, _ := WindowDelta(s, 0, 30); v != 250 {
		t.Fatalf("delta %v", v)
	}
	// No value as old as the window: from the first one in it.
	if v, _, _ := WindowDelta(s[1:], 0, 30); v != 50 {
		t.Fatalf("delta %v", v)
	}
}

func TestCounterDeltaRolloverAndReset(t *testing.T) {
	cases := []struct {
		name string
		s    []float64
		max  float64
		want float64
	}{
		{"steady", []float64{100, 150, 300}, 0, 200},
		{"16-bit wrap, detected", []float64{65000, 65535, 10}, 0, 535 + 11},
		{"32-bit wrap, detected", []float64{4294967000, 5}, 0, 295 + 1 + 5},
		{"reset to zero", []float64{5000, 7000, 30, 50}, 0, 2000 + 30 + 20},
		{"wrap at a declared maximum", []float64{999990, 5}, 999999, 9 + 1 + 5},
		{"above the declared maximum is a reset", []float64{5000, 3}, 999, 3},
	}
	for _, c := range cases {
		var s []Sample
		for i, v := range c.s {
			s = append(s, Sample{Ts: int64(i), V: v})
		}
		if got, _, ok := WindowCounterDelta(s, -1, 100, c.max); !ok || !near(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// Bad samples are skipped, not taken as a reset.
	s := []Sample{{Ts: 0, V: 100}, {Ts: 1, V: 0, Q: Bad}, {Ts: 2, V: 120}}
	if got, q, _ := WindowCounterDelta(s, -1, 3, 0); got != 20 || q != Good {
		t.Fatalf("got %v q %v", got, q)
	}
	if v := CounterIncrement(10, 5, 0); v != 5 {
		t.Fatalf("a small counter going down was reset: %v", v)
	}
}

func TestCounterDeltaThroughAnExpression(t *testing.T) {
	m := newMem()
	for i, v := range []float64{65530, 65535, 4} {
		m.set(4, Sample{Ts: int64(i) * 1000, V: v})
	}
	r := mustCompile(t, `counter_delta(counter, "1h")`).Eval(m, 3000)
	if r.Err != nil || r.V != 5+5 {
		t.Fatalf("%+v", r)
	}
	r = mustCompile(t, `counter_delta(counter, "1h", 100000)`).Eval(m, 3000)
	if r.V != 5+(100000-65535+1+4) {
		t.Fatalf("declared maximum: %+v", r)
	}
}

func TestSeriesKeepsWhatTheWindowNeeds(t *testing.T) {
	r := NewSeries(1000)
	for ts := int64(0); ts <= 5000; ts += 100 {
		r.Add(Sample{Ts: ts, V: float64(ts)})
	}
	// Kept: the last second plus the value held when it opens.
	if r.Oldest() != 4000 || r.Len() != 11 {
		t.Fatalf("oldest %d len %d", r.Oldest(), r.Len())
	}
	w := r.Window(4500, 5000)
	if len(w) != 6 || w[0].Ts != 4500 {
		t.Fatalf("window %v", w)
	}
	// Out of order and duplicate samples.
	r.Add(Sample{Ts: 4550, V: -1})
	r.Add(Sample{Ts: 4550, V: -2})
	if w := r.Window(4500, 4600); len(w) != 3 || w[1].V != -2 {
		t.Fatalf("window %v", w)
	}
	big := NewSeries(int64(MaxWindow / 1e6))
	for i := 0; i < MaxSeriesSamples+100; i++ {
		big.Add(Sample{Ts: int64(i)})
	}
	if big.Len() != MaxSeriesSamples {
		t.Fatalf("bounded: %d", big.Len())
	}
}

func TestBoundedExecution(t *testing.T) {
	// No builtins: nothing iterates.
	for _, src := range []string{`len([1, 2]) + power`, `sum([1, 2]) + power`, `map([1, 2], # * 2)`} {
		if _, err := Compile(src, org, nil); err == nil || !errors.Is(err, ErrSyntax) {
			t.Errorf("%s: %v", src, err)
		}
	}
	// A range is the only way to build something large: the memory budget stops it.
	p := mustCompile(t, `power + ((1..50000000) == nil ? 0 : 1)`)
	m := newMem()
	m.set(1, Sample{Ts: 1, V: 1})
	if r := p.Eval(m, 1); r.Err == nil || r.Q != Bad {
		t.Fatalf("a huge range must not evaluate: %+v", r)
	}
	// The program is still usable afterwards.
	if r := mustCompile(t, `power + 1`).Eval(m, 1); r.V != 2 {
		t.Fatalf("%+v", r)
	}
}
