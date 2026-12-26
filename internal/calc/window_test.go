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
	// Bad samples are skipped, not taken as a reset, and leave a doubt.
	s := []Sample{{Ts: 0, V: 100}, {Ts: 1, V: 0, Q: Bad}, {Ts: 2, V: 120}}
	if got, q, _ := WindowCounterDelta(s, 0, 3, 0); got != 20 || q != Uncertain {
		t.Fatalf("got %v q %v", got, q)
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
	for ts := int64(-100_000); ts <= 5000; ts += 100 {
		r.Add(Sample{Ts: ts, V: float64(ts)})
	}
	// Kept: the last second and what a window opening a minute earlier needs.
	if r.Keep() != 61_062 || r.Oldest() != -56_100 || r.Len() != 612 {
		t.Fatalf("keep %d oldest %d len %d", r.Keep(), r.Oldest(), r.Len())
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
}

const day = int64(24 * 60 * minute)

// A window of any length is worked out over the whole of it: 24 hours of a tag
// sampled ten times a second, against the same figures from all the samples.
func TestSeriesCoversTheWholeWindow(t *testing.T) {
	const top = 999
	from := int64(1_700_000_000_000)
	r := NewSeries(day, top)
	var all []Sample
	counter := 0.0
	for i := int64(0); i < day/100; i++ {
		counter++
		if i%5000 == 4999 {
			counter = 3 // a reset, or a rollover at 999
		}
		x := Sample{Ts: from + i*100, V: math.Mod(counter, top+1)}
		switch {
		case i == 200_000:
			x.V = -7 // for a tenth of a second, five hours in
		case i/36_000 == 10:
			x.Q = Bad // the eleventh hour
		}
		all = append(all, x)
		if !r.Add(x) {
			t.Fatal("a sample in order is taken")
		}
	}
	if r.Len() > MaxSeriesSamples || len(r.blocks) > seriesBlocks+200 {
		t.Fatalf("not bounded: %d samples, %d blocks", r.Len(), len(r.blocks))
	}
	to := from + day
	for name, w := range map[string][2]int64{
		"the day": {from, to}, "12 h": {to - day/2, to}, "one that has ended": {from + day/4, to - day/8},
		"among the samples": {to - 10*minute, to}, "an odd length": {to - 20_000_123, to},
	} {
		for _, max := range []float64{0, top} {
			got := r.Measure(w[0], w[1], max)
			want := Measure(window(all, w[0], w[1]), w[0], w[1], max)
			tol := 0.0005 // of a block, where the window opens
			if name == "the day" || name == "among the samples" {
				tol = 1e-9
			}
			check := func(what string, g, w float64) {
				t.Helper()
				if math.Abs(g-w) > tol*math.Abs(w)+1e-9 {
					t.Errorf("%s (%v), %s: %v, want %v", name, max, what, g, w)
				}
			}
			check("known", float64(got.Known), float64(want.Known))
			check("area", got.area, want.area)
			check("advance", got.up, want.up)
			check("min", got.min, want.min)
			check("max", got.max, want.max)
			if w[1] == to {
				check("last", got.last, want.last)
			}
			if got.quality() != want.quality() {
				t.Errorf("%s: quality %d, want %d", name, got.quality(), want.quality())
			}
		}
	}
}

func window(s []Sample, from, to int64) []Sample {
	r := Series{s: s}
	return r.Window(from, to)
}

// What is not known of a window makes its figures uncertain; nothing known at
// all, bad.
func TestUnknownPartOfAWindow(t *testing.T) {
	cases := []struct {
		name string
		s    []Sample
		q    int
		avg  float64
	}{
		{"all known", []Sample{{Ts: 0, V: 10}, {Ts: 30 * minute, V: 20}}, Good, 15},
		{"known from its half on", []Sample{{Ts: 30 * minute, V: 20}}, Uncertain, 20},
		{"a gap in the middle", []Sample{{Ts: 0, V: 10}, {Ts: 10 * minute, Q: Bad}, {Ts: 50 * minute, V: 20}}, Uncertain, 15},
		{"an uncertain reading", []Sample{{Ts: 0, V: 10}, {Ts: 30 * minute, V: 20, Q: Uncertain}}, Uncertain, 15},
		{"nothing", nil, Bad, 0},
		{"nothing good", []Sample{{Ts: 0, Q: Bad}}, Bad, 0},
	}
	for _, c := range cases {
		v, q, ok := WindowAvg(c.s, 0, 60*minute)
		if q != c.q || ok != (c.q != Bad) || !near(v, c.avg) {
			t.Errorf("%s: %v quality %d, want %v quality %d", c.name, v, q, c.avg, c.q)
		}
	}
}

// What the history knows goes before what came since, and what only the
// series received stays.
func TestFillFromTheHistory(t *testing.T) {
	stored, live, all := NewSeries(day), NewSeries(day), []Sample(nil)
	for i := int64(0); i <= day/1000; i++ {
		x := Sample{Ts: i * 1000, V: float64(i % 100)}
		if i%10 == 0 || i < day/2000 { // half of the day the historian kept one in ten
			stored.Add(x)
		} else if i < day/1000-500 {
			continue
		}
		all = append(all, x)
		if i >= day/1000-500 {
			live.Add(x)
		}
	}
	live.Fill(stored)
	if live.Len() > MaxSeriesSamples || live.Latest() != day || live.Oldest() != 0 {
		t.Fatalf("%d samples from %d to %d", live.Len(), live.Oldest(), live.Latest())
	}
	got, want := live.Measure(0, day, 0), Measure(all, 0, day, 0)
	if got.Known != want.Known || !near(got.area/want.area, 1) || !near(got.up, want.up) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	// A value for the morning now would have to change what is only a block.
	if live.Add(Sample{Ts: 1500, V: 5}) {
		t.Fatal("it cannot be counted")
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
