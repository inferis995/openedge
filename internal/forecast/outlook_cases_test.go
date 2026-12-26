package forecast

import (
	"math"
	"math/rand"
	"testing"
	"time"
)

// Histories as the historian really gives them: short ones padded with empty
// hours, counters with holes and rare heavy hours, periods that are over.

// padded puts empty hours before a history, as the historian does for a tag
// younger than the look back.
func padded(h *Hours, days int) Hours {
	out := *h
	out.Values = make([]float64, days*24, days*24+len(h.Values))
	for i := range out.Values {
		out.Values[i] = math.NaN()
	}
	out.Values = append(out.Values, h.Values...)
	out.Start = h.Start.AddDate(0, 0, -days)
	return out
}

func TestEmptyHoursBeforeTheHistory(t *testing.T) {
	for k := int64(1); k <= 20; k++ {
		short, _ := known(around20, k, 20, 0, false)
		long := padded(&short, 160)
		q := ReachQuery{Target: 27, Direction: Up}
		a, b := short.Reach(q), long.Reach(q)
		if b.State != a.State || b.Reason != a.Reason || b.LookAheadDays != a.LookAheadDays || b.HistoryDays != a.HistoryDays {
			t.Fatalf("#%d: %s %s, %d days ahead; padded %s %s, %d", k, a.State, a.Reason, a.LookAheadDays, b.State, b.Reason, b.LookAheadDays)
		}
	}
	month := time.Date(2026, 11, 1, 0, 0, 0, 0, rome)
	h, _ := known(runHours, 3, 8, 0, true) // since the 10th
	h = padded(&h, 100)
	if o := h.Total(TotalQuery{From: month, To: month.AddDate(0, 1, 0)}); !o.Partial {
		t.Error("the first nine days of the month have no readings, and it does not say so")
	}
	young, _ := known(around20, 1, 5, 0, false)
	young = padded(&young, 175)
	young.Now = young.Now.Add(80 * time.Hour)
	if o := young.Reach(ReachQuery{Target: 27}); o.Reason != ReasonStale || o.HistoryDays != 5 || o.At == nil || !o.At.Equal(outlookNow) {
		t.Errorf("readings stopped: %s %s, %d days, last on %v", o.State, o.Reason, o.HistoryDays, o.At)
	}
}

func TestTotalOfAPeriodThatIsOver(t *testing.T) {
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, rome)
	to := time.Date(2026, 10, 1, 0, 0, 0, 0, rome)
	q := TotalQuery{From: from, To: to, Budget: ptrTo(3200.0)}
	d := Days{First: from.AddDate(0, 0, -60), Loc: rome, Now: outlookNow, Today: 55, Until: outlookNow}
	for i := 0; d.First.AddDate(0, 0, i).Before(outlookNow.Add(-24 * time.Hour)); i++ {
		d.Totals = append(d.Totals, 100)
	}
	h, _ := known(func(_ *rand.Rand, _ time.Time, n int) []float64 {
		v := make([]float64, n)
		for i := range v {
			v[i] = float64(i) * 100 / 24
		}
		return v
	}, 1, 140, 0, true)
	for name, o := range map[string]Outlook{"days": d.Total(q), "hours": h.Total(q)} {
		if math.Abs(*o.Current-3000) > 1 || *o.Q10 != *o.Current || *o.Q90 != *o.Current || o.State != OutlookNotExpected || len(o.Ahead) != 0 {
			t.Errorf("%s: September %v (%v to %v), %s", name, *o.Current, *o.Q10, *o.Q90, o.State)
		}
		if last := o.Past[len(o.Past)-1]; !last.T.Equal(to) || math.Abs(*last.V-3000) > 1 {
			t.Errorf("%s: drawn up to %v at %v", name, *last.V, last.T)
		}
	}
}

// What nobody measured is not zero: a period without readings has no total, and
// one with some of them missing cannot be said to be under a limit.
func TestTotalOfAPeriodNobodyMeasured(t *testing.T) {
	month := func(m time.Month, budget float64) TotalQuery {
		return TotalQuery{From: time.Date(2026, m, 1, 0, 0, 0, 0, rome), To: time.Date(2026, m+1, 1, 0, 0, 0, 0, rome), Budget: &budget}
	}
	// Read since the middle of September.
	d := Days{First: time.Date(2026, 9, 16, 0, 0, 0, 0, rome), Loc: rome, Now: outlookNow, Today: 55, Until: outlookNow}
	for i := 0; d.First.AddDate(0, 0, i).Before(outlookNow.Add(-24 * time.Hour)); i++ {
		d.Totals = append(d.Totals, 100)
	}
	h := Hours{Start: d.First, Counter: true, Loc: rome, Now: outlookNow}
	for i, n := 0, int(outlookNow.Sub(d.First).Hours()); i < n; i++ {
		h.Values = append(h.Values, float64(i)*100/24)
	}
	for name, total := range map[string]func(TotalQuery) Outlook{"days": d.Total, "hours": h.Total} {
		if o := total(month(8, 3200)); o.State != OutlookLearning || o.Reason != ReasonNoData || o.Trust != "" || o.Current != nil || o.PeriodEnd == nil {
			t.Errorf("%s: August, never read: %s %s, %v, trust %q", name, o.State, o.Reason, o.Current, o.Trust)
		}
		if o := total(month(9, 3200)); o.State != OutlookEstimated || !o.Partial || o.Trust != TrustLow || o.Probability != nil || math.Abs(*o.Current-1500) > 10 {
			t.Errorf("%s: half of September: %s, partial %v, trust %q, %v", name, o.State, o.Partial, o.Trust, *o.Current)
		}
		// Over is over, whatever is missing.
		if o := total(month(9, 1000)); o.State != OutlookReached {
			t.Errorf("%s: half of September over the limit: %s", name, o.State)
		}
	}
}

// A furnace on six hours a week draws two hundred times the standby: that is
// what it uses, not a fault of the counter. A counter replaced is.
func TestHeavyHoursAndReplacedCounters(t *testing.T) {
	furnace := func(_ *rand.Rand, start time.Time, n int) []float64 {
		v := make([]float64, n)
		x := 0.0
		for i := range v {
			x++
			if l := start.Add(time.Duration(i) * time.Hour).In(rome); l.Weekday() == time.Tuesday && l.Hour() >= 8 && l.Hour() < 14 {
				x += 199
			}
			v[i] = x
		}
		return v
	}
	month := time.Date(2026, 11, 1, 0, 0, 0, 0, rome)
	q := TotalQuery{From: month, To: month.AddDate(0, 1, 0)}
	h, _ := known(furnace, 1, 90, 0, true)
	// 720 hours of standby and four Tuesdays.
	want := 720 + 4*6*199.0
	check := func(name string, h Hours) {
		t.Helper()
		o := h.Total(q)
		begin := h.Values[int(month.Sub(h.Start).Hours())-1]
		if name == "as it is" && math.Abs(*o.Current-(h.Values[len(h.Values)-1]-begin)) > 1 {
			t.Errorf("%s: %0.f so far", name, *o.Current)
		}
		if math.Abs(*o.Q50-want) > 0.15*want || *o.Q10 >= *o.Q90 {
			t.Errorf("%s: November %.0f (%.0f to %.0f), want about %.0f", name, *o.Q50, *o.Q10, *o.Q90, want)
		}
	}
	check("as it is", h)
	replaced := h
	replaced.Values = append([]float64(nil), h.Values...)
	for i := 90*24 - 30; i < len(replaced.Values); i++ {
		replaced.Values[i] += 400000
	}
	check("replaced", replaced)
}

// What a counter counted while nobody read it is the difference between the
// readings on the two sides.
func TestCounterSilentForDays(t *testing.T) {
	h, _ := known(func(_ *rand.Rand, _ time.Time, n int) []float64 {
		v := make([]float64, n)
		for i := range v {
			v[i] = 10 * float64(i)
		}
		return v
	}, 1, 60, 0, true)
	for i := len(h.Values) - 200; i < len(h.Values)-100; i++ {
		h.Values[i] = math.NaN()
	}
	month := time.Date(2026, 11, 1, 0, 0, 0, 0, rome)
	o := h.Total(TotalQuery{From: month, To: month.AddDate(0, 1, 0), Budget: ptrTo(7000.0)})
	if math.Abs(*o.Q50-7200) > 40 || o.State != OutlookExpected || o.Partial {
		t.Errorf("November %.0f, %s, partial %v; want 7200", *o.Q50, o.State, o.Partial)
	}
	// Of a power nobody read, instead, nothing is known: it says so.
	p := Hours{Start: h.Start, Loc: rome, Now: outlookNow, Values: append([]float64(nil), h.Values...)}
	for i := range p.Values {
		p.Values[i] *= 0
		p.Values[i] += 10
	}
	p.addUp(1)
	if o := p.Total(TotalQuery{From: month, To: month.AddDate(0, 1, 0)}); !o.Partial || math.Abs(*o.PerDay-240) > 1 {
		t.Errorf("a power silent for four days: partial %v, %.0f a day", o.Partial, *o.PerDay)
	}
}

// Campaigns, stops, withdrawals now and then: the total is right on average,
// however uneven the days.
func TestUnevenDaysAddUp(t *testing.T) {
	const runs = 30
	campaigns := func(phase int) signal {
		return func(_ *rand.Rand, _ time.Time, n int) []float64 {
			v := make([]float64, n)
			x := 0.0
			for i := range v {
				if (i/24+phase)%35 < 21 {
					x += 10
				}
				v[i] = x
			}
			return v
		}
	}
	sum, held := 0.0, 0
	for k := 0; k < runs; k++ {
		h, future := known(campaigns(k), int64(k), 175, 106, true)
		to := outlookNow.AddDate(0, 0, 105)
		o := h.Total(TotalQuery{From: outlookNow, To: to})
		truth := future[105*24-1] - h.Values[len(h.Values)-1]
		sum += *o.Q50 / truth / runs
		if truth >= *o.Q10 && truth <= *o.Q90 {
			held++
		}
	}
	if math.Abs(sum-1) > 0.05 || held < runs*7/10 {
		t.Errorf("campaigns: %.2f of the truth on average, the range held %d times in %d", sum, held, runs)
	}

	rng := rand.New(rand.NewSource(1))
	mean := 0.0
	for k := 0; k < runs; k++ {
		d := Days{First: time.Date(2026, 5, 22, 0, 0, 0, 0, rome), Loc: rome, Now: outlookNow}
		taken := 0.0
		for i := 0; i < 180; i++ {
			x := 0.0
			if rng.Float64() < 0.1 {
				x = 1 + float64(rng.Intn(3))
			}
			taken += x
			d.Totals = append(d.Totals, x)
		}
		o := d.Total(TotalQuery{From: time.Date(2026, 11, 18, 0, 0, 0, 0, rome), To: time.Date(2027, 2, 16, 0, 0, 0, 0, rome)})
		mean += *o.Q50 / (taken / 2) / runs
	}
	// Half of the futures lie a little below their average: a few big
	// withdrawals weigh more than as many missing.
	if mean < 0.88 || mean > 1.03 {
		t.Errorf("withdrawals: %.2f of the usual pace", mean)
	}
}

// What happened before the period is not in it, and a day almost over brings
// no other whole day.
func TestTotalAtTheEdgesOfADay(t *testing.T) {
	monday := time.Date(2026, 11, 16, 0, 0, 0, 0, rome)
	week := TotalQuery{From: monday, To: monday.AddDate(0, 0, 7), Budget: ptrTo(690.0)}
	steady := func(until time.Time) Days {
		d := Days{First: monday.AddDate(0, 0, -90), Loc: rome}
		for i := 0; d.First.AddDate(0, 0, i).Before(until); i++ {
			d.Totals = append(d.Totals, 100)
		}
		return d
	}
	// Monday at nine, and Sunday has not been worked out yet.
	d := steady(monday.AddDate(0, 0, -1))
	d.Now, d.Today = monday.Add(9*time.Hour), 37.5
	d.Until = d.Now
	if o := d.Total(week); math.Abs(*o.Q50-700) > 1 || *o.Current != 37.5 {
		t.Errorf("on Monday: %.0f, %.1f so far; want 700", *o.Q50, *o.Current)
	}
	// Sunday at half past eleven at night, and the plant was shut.
	d = steady(monday.AddDate(0, 0, 6))
	d.Now, d.Today = monday.AddDate(0, 0, 6).Add(23*time.Hour+30*time.Minute), 5
	d.Until = d.Now
	if o := d.Total(week); *o.Current != 605 || math.Abs(*o.Q50-607) > 1 || o.State != OutlookNotExpected {
		t.Errorf("on Sunday night: %.0f, %.0f so far, %s; want 607", *o.Q50, *o.Current, o.State)
	}
	if o := d.Total(week); !o.Past[len(o.Past)-1].T.Equal(o.Ahead[0].T) || *o.Past[len(o.Past)-1].V != *o.Ahead[0].Q50 {
		t.Errorf("drawn from %+v to %+v", o.Past[len(o.Past)-1], o.Ahead[0])
	}
}

// The clocks changed three weeks ago: the weekends are still the weekends.
func TestWeekendsAcrossTheClockChange(t *testing.T) {
	now := time.Date(2026, 11, 13, 22, 0, 0, 0, time.UTC) // Friday at 23
	n := 180 * 24
	h := Hours{Start: now.Add(-time.Duration(n) * time.Hour), Counter: true, Loc: rome, Now: now}
	h.Values = runHours(rand.New(rand.NewSource(1)), h.Start, n)
	o := h.Total(TotalQuery{From: time.Date(2026, 11, 14, 0, 0, 0, 0, rome), To: time.Date(2026, 11, 16, 0, 0, 0, 0, rome)})
	if *o.Q50 > 1 {
		t.Errorf("%.1f hours next weekend, want none", *o.Q50)
	}
}
