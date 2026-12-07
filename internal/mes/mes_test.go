package mes

import (
	"errors"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestTransitions(t *testing.T) {
	path := []struct{ action, to string }{
		{ActionRelease, StatusReleased}, {ActionStart, StatusRunning}, {ActionPause, StatusPaused},
		{ActionResume, StatusRunning}, {ActionComplete, StatusCompleted}, {ActionReopen, StatusPaused},
		{ActionComplete, StatusCompleted}, {ActionClose, StatusClosed},
	}
	st := StatusPlanned
	for _, p := range path {
		to, err := Transition(st, p.action)
		if err != nil || to != p.to {
			t.Fatalf("%s from %s = %s, %v; want %s", p.action, st, to, err, p.to)
		}
		st = to
	}
	for _, bad := range []struct{ from, action string }{
		{StatusClosed, ActionStart}, {StatusPlanned, ActionPause}, {StatusRunning, ActionClose},
		{StatusPaused, ActionPause}, {StatusCompleted, ActionStart},
	} {
		if _, err := Transition(bad.from, bad.action); !errors.Is(err, ErrTransition) {
			t.Errorf("%s from %s allowed (%v)", bad.action, bad.from, err)
		}
	}
	if _, err := Transition(StatusPlanned, "explode"); err == nil {
		t.Error("unknown action accepted")
	}
}

// A piece counter read while an order runs: increments, a PLC restart that
// zeroes it, a 16-bit rollover, and the first reading that only sets where
// the order starts.
func TestCounterAccountingWithResets(t *testing.T) {
	readings := []float64{120, 125, 130, 3, 10, 65530, 65535, 2, 7}
	last := math.NaN()
	var total float64
	resets := 0
	for _, v := range readings {
		d, reset := CounterDelta(last, v, 65535)
		if reset {
			resets++
		}
		total += d
		last = v
	}
	// 125-120=5, +5, reset → 3, +7, +65520, +5, rollover → 0+2+1=3, +5
	want := 5.0 + 5 + 3 + 7 + 65520 + 5 + 3 + 5
	if total != want || resets != 1 {
		t.Fatalf("total %v resets %d, want %v and 1", total, resets, want)
	}
	// Without the counter's range a drop is always a reset.
	if d, reset := CounterDelta(65535, 2, 0); d != 2 || !reset {
		t.Errorf("no max: %v %v", d, reset)
	}
	if d, _ := CounterDelta(math.NaN(), 50, 0); d != 0 {
		t.Errorf("first reading counted %v", d)
	}
	if d, _ := CounterDelta(10, -3, 0); d != 0 {
		t.Errorf("negative reading counted %v", d)
	}
}

func TestFromCounters(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	cases := []struct {
		good, total, scrap *float64
		want               Quantities
	}{
		{f(90), nil, f(10), Quantities{90, 10, 100}},
		{f(90), f(100), nil, Quantities{90, 10, 100}},
		{nil, f(100), f(7), Quantities{93, 7, 100}},
		{nil, f(100), nil, Quantities{100, 0, 100}},
		{nil, nil, nil, Quantities{}},
	}
	for i, c := range cases {
		if got := FromCounters(c.good, c.total, c.scrap); got != c.want {
			t.Errorf("case %d: %+v, want %+v", i, got, c.want)
		}
	}
}

func TestOrderOEE(t *testing.T) {
	// 1 hour running, 10 min planned stop, 5 min unplanned stop: planned
	// 3000 s, run 2700 s; ideal cycle 2 s, 1200 pieces, 1140 good.
	o := ComputeOrderOEE(3600, 600, 300, 2, Quantities{Good: 1140, Scrap: 60, Total: 1200})
	near := func(name string, want, got float64) {
		if math.Abs(want-got) > 1e-9 {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	near("availability", 90, o.Availability)
	near("performance", 100*2*1200/2700.0, *o.Performance)
	near("quality", 95, *o.Quality)
	near("oee", 0.9*(2400/2700.0)*0.95*100, *o.OEE)
	if o := ComputeOrderOEE(100, 0, 0, 0, Quantities{}); o.Performance != nil || o.OEE != nil {
		t.Error("no ideal cycle: performance and OEE are not measured")
	}
}

func TestActiveIntervals(t *testing.T) {
	ev := []StatusChange{{StatusReleased, 0}, {StatusRunning, 10}, {StatusPaused, 40}, {StatusRunning, 50}, {StatusCompleted, 100}}
	got := ActiveIntervals(ev, 200)
	want := []Interval{{10, 40}, {50, 100}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	if got := ActiveIntervals([]StatusChange{{StatusRunning, 10}}, 70); !reflect.DeepEqual(got, []Interval{{10, 70}}) {
		t.Fatalf("open: %v", got)
	}
	if Overlap(Interval{0, 10}, Interval{5, 20}) != 5 || Overlap(Interval{0, 1}, Interval{2, 3}) != 0 {
		t.Error("overlap")
	}
}

func TestDowntimeDetection(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	d := &Detector{MinDuration: 30 * time.Second}
	if a := d.Observe(true, "running", at(0)); len(a) != 0 {
		t.Fatalf("first running: %v", a)
	}
	// A 10 s micro-stop: no event.
	d.Observe(false, "stopped", at(10))
	if a := d.Tick(at(15)); len(a) != 0 {
		t.Fatalf("tick inside the minimum: %v", a)
	}
	if a := d.Observe(true, "running", at(20)); len(a) != 1 || !a[0].MicroStop {
		t.Fatalf("micro-stop: %v", a)
	}
	// A real stop: opens once it lasts 30 s, at the moment it began.
	d.Observe(false, "fault", at(100))
	if a := d.Observe(false, "fault", at(110)); len(a) != 0 {
		t.Fatalf("repeated state: %v", a)
	}
	a := d.Tick(at(131))
	if len(a) != 1 || !a[0].Open || !a[0].At.Equal(at(100)) || a[0].State != "fault" {
		t.Fatalf("open: %+v", a)
	}
	if again := d.Tick(at(140)); len(again) != 0 {
		t.Fatalf("opened twice: %v", again)
	}
	a = d.Observe(true, "running", at(200))
	if len(a) != 1 || !a[0].Close || !a[0].At.Equal(at(200)) {
		t.Fatalf("close: %+v", a)
	}
	// Started stopped (first observation): the stop counts from then.
	d2 := &Detector{MinDuration: time.Second}
	d2.Observe(false, "stopped", at(0))
	if a := d2.Tick(at(2)); len(a) != 1 || !a[0].Open {
		t.Fatalf("first observation stopped: %v", a)
	}
	// Restored from the database: the next running closes it.
	d3 := &Detector{MinDuration: time.Minute}
	d3.Restore(at(0))
	if a := d3.Observe(true, "running", at(5)); len(a) != 1 || !a[0].Close {
		t.Fatalf("restored: %v", a)
	}
	// No minimum: every stop is an event at once.
	d4 := &Detector{}
	d4.Observe(true, "running", at(0))
	if a := d4.Observe(false, "stopped", at(1)); len(a) != 1 || !a[0].Open {
		t.Fatalf("no minimum: %v", a)
	}
}

func TestParetoAndReliability(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	stop := func(reason int, name, cat string, from, to int) Stop {
		return Stop{AssetID: 1, ReasonID: reason, Reason: name, Category: cat,
			Start: t0.Add(time.Duration(from) * time.Second), End: t0.Add(time.Duration(to) * time.Second)}
	}
	stops := []Stop{
		stop(1, "Guasto", CategoryUnplanned, 0, 600),
		stop(2, "Setup", CategoryPlanned, 1000, 1300),
		stop(1, "Guasto", CategoryUnplanned, 2000, 2300),
		stop(0, "", "", 3000, 3100),
	}
	bars := Pareto(stops, func(s *Stop) (string, string) {
		if s.ReasonID == 0 {
			return "unjustified", "not justified"
		}
		return s.Reason, s.Reason
	})
	if len(bars) != 3 || bars[0].Key != "Guasto" || bars[0].Seconds != 900 || bars[0].Count != 2 ||
		bars[1].Key != "Setup" || bars[2].Key != "unjustified" {
		t.Fatalf("%+v", bars)
	}
	if math.Abs(bars[2].Cumulative-100) > 1e-9 || math.Abs(bars[0].Share-100*900.0/1300) > 1e-9 {
		t.Fatalf("shares %+v", bars)
	}
	r := ComputeReliability(stops, 3600)
	// failures: two breakdowns and the unjustified one; uptime 3600-1300.
	if r.Failures != 3 || r.UptimeSeconds != 2300 || r.RepairSeconds != 1000 {
		t.Fatalf("%+v", r)
	}
	if math.Abs(r.MTBFSeconds-2300.0/3) > 1e-9 || math.Abs(r.MTTRSeconds-1000.0/3) > 1e-9 {
		t.Fatalf("%+v", r)
	}
}

// Two raw lots into order 10, which makes intermediate lot 3; lot 3 and raw
// lot 4 into order 11, which makes finished lots 5 and 6. Order 12 uses raw
// lot 7 only.
func TestGenealogy(t *testing.T) {
	links := []Link{
		{LinkConsumed, 1, 10, 50}, {LinkConsumed, 2, 10, 20}, {LinkProduced, 3, 10, 70},
		{LinkConsumed, 3, 11, 70}, {LinkConsumed, 4, 11, 5}, {LinkProduced, 5, 11, 40}, {LinkProduced, 6, 11, 35},
		{LinkConsumed, 7, 12, 1}, {LinkProduced, 8, 12, 1},
	}
	fw := Trace(links, 1, Forward, 0)
	if !reflect.DeepEqual(SortedIDs(fw.Lots), []int64{1, 3, 5, 6}) || !reflect.DeepEqual(SortedIDs(fw.Orders), []int64{10, 11}) {
		t.Fatalf("forward: lots %v orders %v", SortedIDs(fw.Lots), SortedIDs(fw.Orders))
	}
	if fw.Lots[5] != 4 || fw.Orders[11] != 3 {
		t.Errorf("depths %v %v", fw.Lots, fw.Orders)
	}
	bw := Trace(links, 6, Backward, 0)
	if !reflect.DeepEqual(SortedIDs(bw.Lots), []int64{6, 3, 4, 1, 2}) || !reflect.DeepEqual(SortedIDs(bw.Orders), []int64{11, 10}) {
		t.Fatalf("backward: lots %v orders %v", SortedIDs(bw.Lots), SortedIDs(bw.Orders))
	}
	// Depth limit: one order and its lots only.
	lim := Trace(links, 6, Backward, 2)
	if !reflect.DeepEqual(SortedIDs(lim.Lots), []int64{6, 3, 4}) {
		t.Fatalf("limited: %v", SortedIDs(lim.Lots))
	}
	// A rework cycle ends where it has been.
	cyc := make([]Link, 0, len(links)+2)
	cyc = append(cyc, links...)
	cyc = append(cyc, Link{LinkConsumed, 5, 13, 1}, Link{LinkProduced, 1, 13, 1})
	c := Trace(cyc, 1, Forward, 0)
	if len(c.Lots) != 4 || len(c.Orders) != 3 {
		t.Fatalf("cycle: %v %v", c.Lots, c.Orders)
	}
	if other := Trace(links, 7, Forward, 0); len(other.Lots) != 2 || other.Orders[12] != 1 {
		t.Fatalf("lot 7: %v", other)
	}
}
