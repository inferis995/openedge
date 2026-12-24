package forecast

import (
	"math"
	"math/rand"
	"sort"
	"testing"
	"time"
)

// Signals as plants have them, whose future is known because it was made up:
// the answers are checked against what then happened.

var rome = func() *time.Location {
	l, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		return time.UTC
	}
	return l
}()

// signal draws n hours of a quantity; it returns the hourly values.
type signal func(rng *rand.Rand, start time.Time, n int) []float64

// stock: a tank used in working hours, less at the weekend, refilled when it
// gets low (refill) or never.
func stock(perDay, noise float64, refill bool) signal {
	return func(rng *rand.Rand, start time.Time, n int) []float64 {
		v := make([]float64, n)
		x := 100.0
		for i := range v {
			t := start.Add(time.Duration(i) * time.Hour).In(rome)
			use := 0.0
			if h := t.Hour(); h >= 6 && h < 22 {
				use = perDay / 16 * math.Max(0, 1+noise*rng.NormFloat64())
			}
			if t.Weekday() == time.Sunday || t.Weekday() == time.Saturday {
				use *= 0.3
			}
			x -= use
			if refill && x < 20 && t.Hour() == 10 {
				x = 95 + 5*rng.Float64()
			}
			v[i] = x + 0.05*rng.NormFloat64()
		}
		return v
	}
}

// clogging: a filter whose pressure drop climbs, seen through the noise of the
// flow, with a daily swing.
func clogging(perDay, noise float64) signal {
	return func(rng *rand.Rand, start time.Time, n int) []float64 {
		v := make([]float64, n)
		flow := 0.0
		for i := range v {
			t := start.Add(time.Duration(i) * time.Hour).In(rome)
			flow = 0.95*flow + 0.3*noise*rng.NormFloat64()
			v[i] = 80 + perDay*float64(i)/24 + 4*math.Sin(2*math.Pi*float64(t.Hour())/24) + flow
		}
		return v
	}
}

// runHours: a machine's hour counter, two shifts on workdays, with stops.
func runHours(rng *rand.Rand, start time.Time, n int) []float64 {
	v := make([]float64, n)
	x := 1200.0
	for i := range v {
		t := start.Add(time.Duration(i) * time.Hour).In(rome)
		if h := t.Hour(); h >= 6 && h < 22 && t.Weekday() != time.Sunday && t.Weekday() != time.Saturday {
			x += math.Min(1, math.Max(0, 0.85+0.3*rng.NormFloat64()))
		}
		v[i] = x
	}
	return v
}

// around20: a room's temperature, wandering for days around its level.
func around20(rng *rand.Rand, start time.Time, n int) []float64 {
	v := make([]float64, n)
	slow := 0.0
	for i := range v {
		t := start.Add(time.Duration(i) * time.Hour).In(rome)
		slow = 0.99*slow + 0.25*rng.NormFloat64()
		v[i] = 20 + slow + math.Sin(2*math.Pi*float64(t.Hour()-9)/24) + 0.1*rng.NormFloat64()
	}
	return v
}

func firstReach(v []float64, target, sign float64) float64 {
	for i, x := range v {
		if (x-target)*sign >= 0 {
			return float64(i + 1)
		}
	}
	return math.Inf(1)
}

var outlookNow = time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)

func median(v []float64) float64 {
	s := finite(v)
	sort.Float64s(s)
	return quantile(s, 0.5)
}

// known is a signal whose history stops now and whose future is kept apart.
func known(s signal, seed int64, days, ahead int, counter bool) (h Hours, future []float64) {
	n := days * 24
	start := outlookNow.Add(-time.Duration(n) * time.Hour)
	v := s(rand.New(rand.NewSource(seed)), start, n+ahead*24)
	return Hours{Start: start, Values: v[:n], Counter: counter, Loc: rome, Now: outlookNow}, v[n:]
}

func daysFromNow(t *time.Time) float64 {
	if t == nil {
		return math.Inf(1)
	}
	return t.Sub(outlookNow).Hours() / 24
}

// The dates given are right on average, and the range holds about as often as
// it says it does (8 in 10; the bounds leave room for the small number of runs).
func TestReachKeepsItsWord(t *testing.T) {
	const runs = 30
	for _, c := range []struct {
		name    string
		s       signal
		counter bool
		days    int
		by      float64 // how far the target is
		err     float64 // largest median error of the date
	}{
		{"tank, a month of history, empty in two weeks", stock(6, 0.8, false), false, 28, -80, 0.08},
		{"tank, three months, down a quarter in days", stock(6, 0.8, false), false, 84, -20, 0.2},
		{"filter, three months, due in a month", clogging(0.5, 3), false, 84, 15, 0.25},
		{"run hours, a month, next service in a week", runHours, true, 28, 50, 0.05},
		{"run hours, three months, service in 50 days", runHours, true, 84, 500, 0.03},
	} {
		inside := 0
		var errs []float64
		for k := 0; k < runs; k++ {
			h, future := known(c.s, int64(k+1), c.days, 200, c.counter)
			goal := h.Values[len(h.Values)-1] + c.by
			truth := firstReach(future, goal, Toward(0, c.by).sign()) / 24
			o := h.Reach(ReachQuery{Target: goal})
			if o.State != OutlookExpected {
				t.Errorf("%s #%d: %s %s", c.name, k, o.State, o.Reason)
				continue
			}
			if truth >= daysFromNow(o.P10)-0.05 && truth <= daysFromNow(o.P90)+0.05 {
				inside++
			}
			errs = append(errs, math.Abs(daysFromNow(o.P50)-truth)/truth)
		}
		if inside < runs*6/10 {
			t.Errorf("%s: the range held %d times in %d", c.name, inside, runs)
		}
		if e := median(errs); e > c.err {
			t.Errorf("%s: median error %.3f, want at most %.3f", c.name, e, c.err)
		}
	}
}

// A signal that wanders around its level is not said to be on its way
// somewhere, however far it happens to be from it now.
func TestReachDoesNotInventTrends(t *testing.T) {
	const runs = 40
	invented, seldom := 0, 0
	for k := 0; k < runs; k++ {
		h, _ := known(around20, int64(k+1), 84, 0, false)
		if o := h.Reach(ReachQuery{Target: 27, Direction: Up}); o.State == OutlookExpected {
			invented++
		}
		o := h.Reach(ReachQuery{Target: 23, Direction: Up})
		if o.State == OutlookRecurrent && *o.EveryDays > 1 && *o.EveryDays < 28 {
			seldom++
		}
	}
	if invented > runs/10 {
		t.Errorf("27 degrees expected %d times in %d", invented, runs)
	}
	if seldom < runs*7/10 {
		t.Errorf("23 degrees, which it does touch now and then: recurrent %d times in %d", seldom, runs)
	}
}

func TestReachLeavesOutRefills(t *testing.T) {
	h, _ := known(stock(6, 0.3, true), 3, 84, 0, false)
	last := h.Values[len(h.Values)-1]
	o := h.Reach(ReachQuery{Target: 5, Direction: Down, SkipJumps: true})
	if o.State != OutlookExpected || o.Skipped < 3 || o.LastSkipped == nil {
		t.Fatalf("not refilled: %s %s, %d refills left out", o.State, o.Reason, o.Skipped)
	}
	// 6 a day on workdays, 1.8 at the weekend: 4.8 on average.
	if want, got := (last-5)/4.8, daysFromNow(o.P50); math.Abs(got-want) > 0.3*want+1 {
		t.Errorf("empty in %.1f days, want about %.1f", got, want)
	}
	// Left in, the refills keep it from ever getting there: 20 is the lowest
	// it has been.
	o = h.Reach(ReachQuery{Target: 5, Direction: Down})
	if o.State != OutlookNotExpected || o.Skipped != 0 {
		t.Errorf("refilled as usual: %s %s, %d left out", o.State, o.Reason, o.Skipped)
	}
	// And they have it at 40 again and again.
	o = h.Reach(ReachQuery{Target: 40, Direction: Down})
	if o.State != OutlookRecurrent && o.State != OutlookReached {
		t.Errorf("40, refilled as usual: %s %s", o.State, o.Reason)
	}
}

// A daily charge is the signal's own habit, not somebody refilling it.
func TestReachKeepsDailySwings(t *testing.T) {
	swing := func(_ *rand.Rand, start time.Time, n int) []float64 {
		v := make([]float64, n)
		for i := range v {
			h := start.Add(time.Duration(i) * time.Hour).In(rome).Hour()
			v[i] = 90 - 2*math.Mod(float64(h+12), 24)
			if h >= 10 && h < 12 {
				v[i] = 44 + 23*float64(h-9)
			}
			v[i] -= 0.1 * float64(i) / 24
		}
		return v
	}
	h, _ := known(swing, 1, 60, 0, false)
	if o := h.Reach(ReachQuery{Target: 20, Direction: Down, SkipJumps: true}); o.Skipped != 0 {
		t.Errorf("%d daily charges taken for refills", o.Skipped)
	}
}

func TestReachReached(t *testing.T) {
	h, _ := known(stock(6, 0.3, false), 1, 10, 0, false)
	if o := h.Reach(ReachQuery{Target: 99, Direction: Down}); o.State != OutlookReached {
		t.Errorf("99 going down from %.0f: %s", *o.Current, o.State)
	}
	if o := h.Reach(ReachQuery{Target: 120, Direction: Up}); o.State != OutlookNotExpected || o.Reason != ReasonAway {
		t.Errorf("120 going up while it empties: %s %s", o.State, o.Reason)
	}
}

func TestReachSaysWhenItCannotTell(t *testing.T) {
	h, _ := known(stock(6, 0.3, false), 1, 2, 0, false)
	if o := h.Reach(ReachQuery{Target: 10}); o.State != OutlookLearning || o.Reason != ReasonShortHistory || o.NeededDays <= o.HistoryDays {
		t.Errorf("two days of history: %s %s, needs %d", o.State, o.Reason, o.NeededDays)
	}
	// Ten days of a wandering signal: a slow trend could not be told yet.
	h, _ = known(around20, 5, 10, 0, false)
	if o := h.Reach(ReachQuery{Target: 40}); o.State != OutlookLearning || o.NeededDays != trendDays {
		t.Errorf("ten days of a wandering signal: %s %s, needs %d", o.State, o.Reason, o.NeededDays)
	}
	h, _ = known(stock(6, 0.3, false), 1, 20, 0, false)
	h.Now = h.Now.Add(5 * 24 * time.Hour)
	if o := h.Reach(ReachQuery{Target: -30}); o.State != OutlookLearning || o.Reason != ReasonStale {
		t.Errorf("silent for five days: %s %s", o.State, o.Reason)
	}
	empty := Hours{Loc: rome, Now: outlookNow, Values: []float64{math.NaN()}}
	if o := empty.Reach(ReachQuery{Target: 1}); o.Reason != ReasonNoData {
		t.Errorf("no data: %s %s", o.State, o.Reason)
	}
	flat := make([]float64, 30*24)
	for i := range flat {
		flat[i] = 7
	}
	still := Hours{Start: outlookNow.Add(-30 * 24 * time.Hour), Values: flat, Loc: rome, Now: outlookNow}
	if o := still.Reach(ReachQuery{Target: 9}); o.State != OutlookNotExpected || o.Reason != ReasonStable {
		t.Errorf("a value that never moves: %s %s", o.State, o.Reason)
	}
	still.Counter = true
	if o := still.Reach(ReachQuery{Target: 9}); o.State != OutlookNotExpected {
		t.Errorf("a counter that never moves: %s %s", o.State, o.Reason)
	}
}

// Lost readings sent as zero, corrupt ones, a reset and holes in the history
// change neither the pace nor the total.
func TestCounterFaults(t *testing.T) {
	clean, _ := known(runHours, 7, 60, 0, true)
	last := clean.Values[len(clean.Values)-1]
	want := clean.Reach(ReachQuery{Target: last + 200})

	h := clean
	h.Values = append([]float64(nil), clean.Values...)
	v := h.Values
	v[300], v[700], v[701] = 0, 0, 0
	v[500] = 65535
	for i := 900; i < 940; i++ {
		v[i] = math.NaN()
	}
	for i := 1000; i < len(v); i++ { // reset: counts from zero again
		v[i] -= clean.Values[999]
	}
	got := h.Reach(ReachQuery{Target: v[len(v)-1] + 200})
	if got.State != OutlookExpected {
		t.Fatalf("%s %s", got.State, got.Reason)
	}
	if a, b := daysFromNow(got.P50), daysFromNow(want.P50); math.Abs(a-b) > 0.1*b {
		t.Errorf("200 more hours in %.1f days, %.1f without the faults", a, b)
	}
	from := h.Start.Add(24 * time.Hour)
	tot := h.Total(TotalQuery{From: from, To: outlookNow.Add(24 * time.Hour)})
	if grew := last - clean.Values[23]; math.Abs(*tot.Current-grew) > 2 {
		t.Errorf("counted %.1f hours, want %.1f", *tot.Current, grew)
	}
}

func TestTotalKeepsItsWord(t *testing.T) {
	const runs = 30
	month := time.Date(2026, 11, 1, 0, 0, 0, 0, rome)
	next := month.AddDate(0, 1, 0)
	left := int(next.Sub(outlookNow).Hours())
	inside := 0
	var errs []float64
	for k := 0; k < runs; k++ {
		h, future := known(runHours, int64(k+1), 60, 30, true)
		begin := h.Values[int(month.Sub(h.Start).Hours())-1]
		truth := future[left-1] - begin
		o := h.Total(TotalQuery{From: month, To: next})
		if o.State != OutlookEstimated || o.Previous == nil || o.Partial {
			t.Fatalf("#%d: %s %s, previous %v, partial %v", k, o.State, o.Reason, o.Previous, o.Partial)
		}
		if truth >= *o.Q10 && truth <= *o.Q90 {
			inside++
		}
		errs = append(errs, math.Abs(*o.Q50-truth)/truth)
	}
	if inside < runs*6/10 {
		t.Errorf("the range held %d times in %d", inside, runs)
	}
	if e := median(errs); e > 0.02 {
		t.Errorf("median error %.3f", e)
	}
}

// A month still to start counts from its first day, and so do its limit and
// its drawing.
func TestTotalOfAPeriodToCome(t *testing.T) {
	december := time.Date(2026, 12, 1, 0, 0, 0, 0, rome)
	january := december.AddDate(0, 1, 0)
	q := TotalQuery{From: december, To: january}
	d := Days{First: time.Date(2026, 8, 1, 0, 0, 0, 0, rome), Loc: rome, Now: outlookNow, Today: 40, Until: outlookNow}
	today := time.Date(outlookNow.Year(), outlookNow.Month(), outlookNow.Day(), 0, 0, 0, 0, rome)
	rng := rand.New(rand.NewSource(1))
	for at := d.First; at.Before(today); at = at.AddDate(0, 0, 1) {
		x := 100 + 10*rng.NormFloat64()
		if w := at.Weekday(); w == time.Saturday || w == time.Sunday {
			x = 30
		}
		d.Totals = append(d.Totals, x)
	}
	// December 2026: 23 workdays and 8 weekend days.
	want := 23*100.0 + 8*30
	o := d.Total(q)
	if o.Current != nil || o.Past != nil || math.Abs(*o.Q50-want) > 0.03*want || *o.Q10 >= *o.Q50 || *o.Q90 <= *o.Q50 {
		t.Errorf("December: %.0f (%.0f to %.0f), so far %v, want about %.0f", *o.Q50, *o.Q10, *o.Q90, o.Current, want)
	}
	first, last := o.Ahead[0], o.Ahead[len(o.Ahead)-1]
	if !first.T.Equal(december) || *first.Q50 != 0 || !last.T.Equal(january) || math.Abs(*last.Q50-*o.Q50) > 1 {
		t.Errorf("drawn from %v %v to %v %v", first.T, *first.Q50, last.T, *last.Q50)
	}
	q.Budget = ptrTo(want / 2)
	if o = d.Total(q); o.State != OutlookExpected || o.P50.Before(december.AddDate(0, 0, 13)) || o.P50.After(december.AddDate(0, 0, 18)) {
		t.Errorf("half of it: %s on %v", o.State, o.P50)
	}
	q.Budget = ptrTo(want * 1.3)
	if o = d.Total(q); o.State != OutlookNotExpected {
		t.Errorf("a third more: %s", o.State)
	}

	h, future := known(runHours, 7, 60, 50, true)
	at := func(when time.Time) float64 { return future[int(when.Sub(outlookNow).Hours())-1] }
	truth := at(january) - at(december)
	o = h.Total(TotalQuery{From: december, To: january})
	if math.Abs(*o.Q50-truth) > 0.1*truth || o.Current != nil {
		t.Errorf("running hours in December: %.0f, were %.0f", *o.Q50, truth)
	}
}

func TestTotalBudget(t *testing.T) {
	month := time.Date(2026, 11, 1, 0, 0, 0, 0, rome)
	d := Days{First: month.AddDate(0, 0, -90), Loc: rome, Now: outlookNow, Today: 40, Until: outlookNow}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 90+17; i++ { // complete days, up to yesterday
		x := 100 + 10*rng.NormFloat64()
		if w := d.First.AddDate(0, 0, i).Weekday(); w == time.Saturday || w == time.Sunday {
			x = 30
		}
		d.Totals = append(d.Totals, x)
	}
	q := TotalQuery{From: month, To: month.AddDate(0, 1, 0)}
	// November 2026: 21 workdays and 9 weekend days.
	want := 21*100.0 + 9*30
	o := d.Total(q)
	if math.Abs(*o.Q50-want) > 0.03*want || *o.Q10 >= *o.Q50 || *o.Q90 <= *o.Q50 {
		t.Errorf("month: %.0f (%.0f to %.0f), want about %.0f", *o.Q50, *o.Q10, *o.Q90, want)
	}
	if n := len(o.Past); n < 2 || *o.Past[0].V != 0 || !o.Past[0].T.Equal(month) || math.Abs(*o.Past[n-1].V-*o.Ahead[0].Q50) > 1 || !o.Past[n-1].T.Equal(o.Ahead[0].T) {
		t.Errorf("drawn from %+v to %+v", o.Past, o.Ahead[0])
	}
	if o.Previous == nil || math.Abs(*o.Previous-(22*100+9*30)) > 100 {
		t.Errorf("October: %v", o.Previous)
	}
	for _, c := range []struct {
		budget float64
		state  string
	}{{1200, OutlookReached}, {2000, OutlookExpected}, {3000, OutlookNotExpected}} {
		q.Budget = &c.budget
		if b := d.Total(q); b.State != c.state {
			t.Errorf("budget %.0f: %s (p %v), want %s", c.budget, b.State, *b.Probability, c.state)
		}
	}
	q.Budget = ptrTo(2000.0)
	o = d.Total(q)
	if o.P50 == nil || o.P50.Before(outlookNow) || !o.P50.Before(q.To) {
		t.Errorf("over 2000 on %v", o.P50)
	}
}

func TestOutlookIsRepeatable(t *testing.T) {
	h, _ := known(stock(6, 0.8, false), 1, 28, 0, false)
	a, b := h.Reach(ReachQuery{Target: -90}), h.Reach(ReachQuery{Target: -90})
	if !a.P50.Equal(*b.P50) || !a.P10.Equal(*b.P10) || *a.Probability != *b.Probability {
		t.Error("the same question over the same data gave two answers")
	}
	if n := len(a.Ahead); n < 5 || n > 70 || len(a.Past) == 0 || len(a.Past) > 100 {
		t.Errorf("chart: %d points of past, %d ahead", len(a.Past), n)
	}
	for i := 1; i < len(a.Ahead); i++ {
		p := a.Ahead[i]
		if !p.T.After(a.Ahead[i-1].T) || *p.Q10 > *p.Q50 || *p.Q50 > *p.Q90 {
			t.Fatalf("chart point %d: %+v", i, p)
		}
	}
}

// Parts withdrawn now and then: a few big days among many empty ones.
func TestReachWithRareAmounts(t *testing.T) {
	d := Days{First: outlookNow.In(rome).Truncate(24*time.Hour).AddDate(0, 0, -180), Loc: rome, Now: outlookNow}
	d.First = time.Date(d.First.Year(), d.First.Month(), d.First.Day(), 0, 0, 0, 0, rome)
	for i := 0; i < 180; i++ {
		x := 0.0
		if i%15 == 7 {
			x = 2
		}
		d.Totals = append(d.Totals, x)
	}
	o := d.Reach(ReachQuery{Target: 10}) // five more withdrawals, about 75 days
	if o.State != OutlookExpected || daysFromNow(o.P50) < 45 || daysFromNow(o.P50) > 110 {
		t.Errorf("%s %s in %.0f days", o.State, o.Reason, daysFromNow(o.P50))
	}
}

func BenchmarkReach(b *testing.B) {
	h, _ := known(stock(6, 0.8, false), 1, 170, 0, false)
	for i := 0; i < b.N; i++ {
		h.Reach(ReachQuery{Target: -900})
	}
}

// A level that swings every day gets to its target on a swing: the drawing
// shows it there too, and not a day's end that is still short of it.
func TestDrawingMeetsTheDate(t *testing.T) {
	h, _ := known(func(_ *rand.Rand, _ time.Time, n int) []float64 {
		v := make([]float64, n)
		for i := range v {
			v[i] = 100 + float64(i)/24 + 10*math.Sin(2*math.Pi*float64(i%24)/24)
		}
		return v
	}, 1, 60, 0, false)
	o := h.Reach(ReachQuery{Target: h.Values[len(h.Values)-1] + 40})
	if o.P50 == nil {
		t.Fatalf("%s", o.State)
	}
	for i := 1; i < len(o.Ahead); i++ {
		if o.Ahead[i].T.Before(*o.P50) {
			continue
		}
		if got := *o.Ahead[i].Q50; math.Abs(got-*o.Target) > 2.5 {
			t.Errorf("on %v it is drawn at %.1f, the target is %.1f", o.Ahead[i].T, got, *o.Target)
		}
		return
	}
	t.Error("not drawn as far as the date")
}
