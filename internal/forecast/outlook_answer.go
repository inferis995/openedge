package forecast

import (
	"hash/fnv"
	"math"
	"sort"
	"time"
)

// Reach answers "when will it get to the target?".
func (h *Hours) Reach(q ReachQuery) Outlook {
	n := lastReading(h.Values)
	if n == 0 {
		return learning(ReasonNoData, 0)
	}
	last := h.Values[n-1]
	if h.Last != nil && h.Counter {
		last = *h.Last
	}
	dir := q.Direction
	if !dir.Valid() {
		dir = Toward(last, q.Target)
	}
	away := 0.0
	if q.SkipJumps {
		away = -dir.sign()
	}
	p, why := h.prepare(away)
	if p == nil {
		return learning(why, n/hoursPerDay)
	}
	o := p.reach(q.Target, dir, q.Scale, h.Now)
	lo, hi := spread(p.levels)
	o.Low, o.High = finiteOrNil(lo), finiteOrNil(hi)
	if p.skipped > 0 && o.State != OutlookLearning {
		o.Skipped, o.LastSkipped = p.skipped, ptrTo(p.lastSkp)
	}
	o.Past = p.drawLevels(h.Values[:n], o.lookBackHours())
	return o
}

// Reach answers when an amount will have been used up: Target counted from now.
func (d *Days) Reach(q ReachQuery) Outlook {
	p, why := d.prepare()
	if p == nil {
		return learning(why, len(d.Totals))
	}
	return p.reach(q.Target-d.Today, Up, q.Scale, d.Now)
}

func (p *past) reach(target float64, dir Direction, scale float64, now time.Time) Outlook {
	days := p.usable()
	o := Outlook{Target: ptrTo(target), Direction: dir, HistoryDays: days,
		Current: finiteOrNil(p.last), At: ptrTo(p.end)}
	if o.At.After(now) {
		o.At = ptrTo(now)
	}
	gap := (target - p.last) * dir.sign()
	if gap <= 0 {
		o.State = OutlookReached
		return o
	}
	if days < MinOutlookDays {
		o.wait(MinOutlookDays)
		return o
	}
	h, rec, ok := model(p, p.span(gap, dir))
	if !ok {
		o.wait(MinOutlookDays)
		return o
	}
	h.rescale(scale)
	o.PerDay = finiteOrNil(h.drift)
	if !p.growing {
		if clear, going := heading(p.days); !going {
			p.recurrence(&o, target, dir, clear*dir.sign())
			return o
		}
	}
	horizon := min(MaxLookAheadDays, max(14, 2*len(p.days)))
	shift := h.settled(p.days)
	if shift*dir.sign() >= gap {
		shift = 0
	}
	f := draw(p, h, horizon, shift, gap, dir, seedOf(p, target))
	o.LookAheadDays = horizon
	f.dates(&o, now)
	o.conclude(h, dir)
	at := float64(horizon)
	if o.P50 != nil {
		at = o.P50.Sub(p.end).Hours() / hoursPerDay
	}
	o.score(&rec, at)
	f.fan(&o, p.last, f.reachDays(&o))
	return o
}

// wait: not enough history, and how much there must be.
func (o *Outlook) wait(days int) {
	o.State, o.Reason, o.Trust, o.NeededDays = OutlookLearning, ReasonShortHistory, "", max(days, o.HistoryDays+1)
}

// span is how many days ahead the target seems to be, at the overall pace:
// what the method is then tested over.
func (p *past) span(gap float64, dir Direction) int {
	sum, n := 0.0, 0
	for i := range p.days {
		if p.days[i].ok {
			sum += p.days[i].total
			n++
		}
	}
	pace := sum / float64(max(1, n)) * dir.sign()
	if pace <= 0 || gap/pace > MaxOutlookDays {
		return len(p.days) / 3
	}
	return max(1, int(math.Ceil(gap/pace)))
}

// rescale changes the usual pace: an order that runs faster or slower than
// its line usually does.
func (h *habits) rescale(s float64) {
	if s <= 0 || s == 1 {
		return
	}
	h.drift *= s
	h.doubt *= s
	h.sigma *= s
	for w := range h.mean {
		h.mean[w] *= s
	}
	for i := range h.pool {
		h.pool[i].total *= s
		for k := range h.pool[i].shape {
			h.pool[i].shape[k] *= s
		}
	}
}

// dates reads the crossing times of the futures.
func (f *futures) dates(o *Outlook, now time.Time) {
	c := append([]float64(nil), f.crossing...)
	sort.Float64s(c)
	hit := 0
	for _, x := range c {
		if !math.IsInf(x, 1) {
			hit++
		}
	}
	prob := float64(hit) / float64(len(c))
	o.Probability = &prob
	at := func(q float64) *time.Time {
		x := c[min(len(c)-1, int(q*float64(len(c))))]
		if math.IsInf(x, 1) {
			return nil
		}
		t := f.p.end.Add(time.Duration(x) * time.Hour)
		if t.Before(now) {
			t = now
		}
		return &t
	}
	o.P10, o.P50, o.P90 = at(0.1), at(0.5), at(0.9)
}

// conclude puts the probability into a word.
func (o *Outlook) conclude(h *habits, dir Direction) {
	switch pr := *o.Probability; {
	case pr >= 0.5:
		o.State = OutlookExpected
	case pr >= 0.1:
		o.State = OutlookUnlikely
	default:
		o.State = OutlookNotExpected
		o.Reason = ReasonBeyond
		if h.drift*dir.sign() <= 0 {
			o.Reason = ReasonAway
		}
	}
}

func (o *Outlook) score(rec *record, horizon float64) {
	o.Trust = rec.trust(horizon, o.HistoryDays)
	o.TypicalError = finiteOrNil(rec.err)
	o.Tests = rec.tests
}

// recurrence answers for a signal that goes nowhere: how often it has been
// there, instead of a date that would mean nothing. hint is how much it leans
// towards the target, short of a trend.
func (p *past) recurrence(o *Outlook, target float64, dir Direction, hint float64) {
	s := dir.sign()
	lo, hi := spread(p.levels)
	margin := 0.05 * (hi - lo)
	times, there := 0, false
	for _, x := range p.levels {
		switch {
		case math.IsNaN(x):
		case (x-target)*s >= 0:
			if !there {
				times++
			}
			there = true
		case (target-x)*s > margin:
			there = false
		}
	}
	span := float64(len(p.levels)) / hoursPerDay
	o.Times = times
	o.Trust = TrustMedium
	if o.HistoryDays >= 4*trendDays && hint < 1.5 {
		o.Trust = TrustHigh
	}
	switch {
	case times >= 3:
		o.State = OutlookRecurrent
		o.EveryDays = ptrTo(span / float64(times))
	case o.HistoryDays < trendDays:
		// Too early to tell a slow trend from a signal that wanders.
		o.wait(trendDays)
	case times > 0:
		o.State = OutlookUnlikely
		o.LookAheadDays = 30
		o.Probability = ptrTo(math.Min(0.49, 1-math.Exp(-30*float64(times)/span)))
	default:
		o.State, o.Reason = OutlookNotExpected, ReasonStable
	}
}

// Total answers "how much by the end of the period?" for a counter.
func (h *Hours) Total(q TotalQuery) Outlook {
	p, why := h.prepare(0)
	if p == nil {
		return learning(why, lastReading(h.Values)/hoursPerDay)
	}
	sum := func(from, to time.Time) (total float64, whole bool) {
		seen := 0
		for i, d := range p.inc {
			t := p.start.Add(time.Duration(i) * time.Hour)
			if t.Before(from) || !t.Before(to) || math.IsNaN(d) {
				continue
			}
			total += d
			seen++
		}
		return total, float64(seen) >= 0.95*to.Sub(from).Hours()
	}
	soFar, _ := sum(q.From, p.end.Add(time.Hour))
	o := p.total(q, soFar, soFar, h.Now)
	o.Partial = p.start.After(q.From.Add(hoursPerDay * time.Hour))
	o.Past = countUp(q.From, p.start, p.inc, func(i int) time.Time { return p.start.Add(time.Duration(i) * time.Hour) })
	if before, whole := sum(periodBefore(q)); whole {
		o.Previous = &before
	}
	return o
}

// Total answers "how much by the end of the period?" for daily amounts.
func (d *Days) Total(q TotalQuery) Outlook {
	p, why := d.prepare()
	if p == nil {
		return learning(why, len(d.Totals))
	}
	first := d.First.In(d.Loc)
	sum := func(from, to time.Time) (total float64, whole bool) {
		seen, want := 0, 0
		for i, x := range d.Totals {
			t := first.AddDate(0, 0, i)
			if t.Before(from) || !t.Before(to) {
				continue
			}
			want++
			if !math.IsNaN(x) {
				total += x
				seen++
			}
		}
		return total, seen > 0 && float64(seen) >= 0.95*math.Round(to.Sub(from).Hours()/hoursPerDay) && want >= seen
	}
	done, _ := sum(q.From, p.end)
	o := p.total(q, done, done+d.Today, d.Now)
	o.Partial = first.After(q.From)
	o.Past = countUp(q.From, first, d.Totals, func(i int) time.Time { return first.AddDate(0, 0, i) })
	if before, whole := sum(periodBefore(q)); whole {
		o.Previous = &before
	}
	return o
}

// chartPoints is about how many points a chart's past has.
const chartPoints = 90

// countUp is what was counted since the beginning of the period, drawn:
// amounts[i] was added between at(i) and at(i+1).
func countUp(from, start time.Time, amounts []float64, at func(i int) time.Time) []OutlookPoint {
	if start.After(from) {
		from = start
	}
	first := sort.Search(len(amounts), func(i int) bool { return !at(i).Before(from) })
	if first == len(amounts) {
		return nil
	}
	step := (len(amounts) - first + chartPoints - 1) / chartPoints
	sum := 0.0
	out := []OutlookPoint{{T: from, V: ptrTo(0.0)}}
	for i := first; i < len(amounts); i++ {
		if !math.IsNaN(amounts[i]) {
			sum += amounts[i]
		}
		// Whole steps counted back from the latest one.
		if (len(amounts)-1-i)%step == 0 {
			out = append(out, OutlookPoint{T: at(i + 1), V: ptrTo(sum)})
		}
	}
	return out
}

// periodBefore is the period before: the month before for a month, the same
// length of time otherwise.
func periodBefore(q TotalQuery) (from, to time.Time) {
	f, t := q.From, q.To
	months := (t.Year()-f.Year())*12 + int(t.Month()) - int(f.Month())
	if months > 0 && f.AddDate(0, months, 0).Equal(t) {
		return f.AddDate(0, -months, 0), f
	}
	return f.AddDate(0, 0, -int(math.Round(t.Sub(f).Hours()/hoursPerDay))), f
}

// total projects what is counted from done (at the end of the history) to the
// end of the period; soFar is what is counted now.
func (p *past) total(q TotalQuery, done, soFar float64, now time.Time) Outlook {
	o := Outlook{State: OutlookEstimated, Target: q.Budget, HistoryDays: p.usable(),
		Current: ptrTo(soFar), At: ptrTo(p.end), PeriodStart: ptrTo(q.From), PeriodEnd: ptrTo(q.To)}
	if o.At.After(now) || p.end.Before(now) {
		o.At = ptrTo(now)
	}
	if o.HistoryDays < MinOutlookDays {
		o.wait(MinOutlookDays)
		return o
	}
	left := q.To.Sub(p.end).Hours()
	if left <= 0 {
		o.Q10, o.Q50, o.Q90 = &soFar, &soFar, &soFar
		o.Trust = TrustHigh
		o.budget(nil, soFar, now)
		return o
	}
	days := int(math.Ceil(left / hoursPerDay))
	h, rec, ok := model(p, days)
	if !ok {
		o.wait(MinOutlookDays)
		return o
	}
	o.PerDay = finiteOrNil(h.drift)
	gap := math.NaN()
	if q.Budget != nil {
		gap = *q.Budget - done
	}
	f := draw(p, h, days, 0, gap, Up, seedOf(p, left))
	end := make([]float64, len(f.ends))
	for k := range end {
		end[k] = math.Max(soFar, done+f.after(k, left))
	}
	sort.Float64s(end)
	o.Q10, o.Q50, o.Q90 = ptrTo(quantile(end, 0.1)), ptrTo(quantile(end, 0.5)), ptrTo(quantile(end, 0.9))
	// The error is on what is still to come: what is counted is counted.
	if rest := *o.Q50 - done; *o.Q50 > 0 && !math.IsNaN(rec.err) {
		rec.err *= rest / *o.Q50
	}
	o.score(&rec, float64(days))
	for k, x := range f.crossing {
		if x > left {
			f.crossing[k] = math.Inf(1)
		}
	}
	o.budget(f, soFar, now)
	f.fan(&o, done, left/hoursPerDay)
	return o
}

// budget says whether the total goes over it, and when.
func (o *Outlook) budget(f *futures, soFar float64, now time.Time) {
	if o.Target == nil {
		return
	}
	if soFar >= *o.Target {
		o.State = OutlookReached
		o.Probability = ptrTo(1.0)
		return
	}
	if f == nil {
		o.State, o.Probability = OutlookNotExpected, ptrTo(0.0)
		return
	}
	f.dates(o, now)
	switch pr := *o.Probability; {
	case pr >= 0.5:
		o.State = OutlookExpected
	case pr >= 0.1:
		o.State = OutlookUnlikely
	default:
		o.State = OutlookNotExpected
	}
}

// after is the change of one future by an hour, which may fall within a day.
func (f *futures) after(k int, hours float64) float64 {
	j := int(hours / hoursPerDay)
	if j >= f.days {
		return f.ends[k][f.days-1]
	}
	before := 0.0
	if j > 0 {
		before = f.ends[k][j-1]
	}
	return before + (f.ends[k][j]-before)*(hours-float64(j*hoursPerDay))/hoursPerDay
}

// fanPoints is about how many points a chart's future has.
const fanPoints = 48

// reachDays is how much of the future is worth drawing: a little past the
// latest likely date, or a month when there is none.
func (f *futures) reachDays(o *Outlook) float64 {
	var until *time.Time
	switch {
	case o.P90 != nil:
		until = o.P90
	case o.P50 != nil:
		until = o.P50
	default:
		return math.Min(30, float64(f.days))
	}
	d := until.Sub(f.p.end).Hours() / hoursPerDay * 1.1
	return math.Max(0.25, math.Min(d, float64(f.days)))
}

// fan is the band the futures make over so many days from the value base.
func (f *futures) fan(o *Outlook, base, days float64) {
	hours := math.Ceil(days * hoursPerDay)
	step := math.Max(1, math.Ceil(hours/fanPoints))
	fine := hours <= fineDays*hoursPerDay
	if !fine {
		step = math.Max(hoursPerDay, math.Ceil(step/hoursPerDay)*hoursPerDay)
	}
	b := finiteOrNil(base)
	o.Ahead = append(o.Ahead, OutlookPoint{T: f.p.end, Q10: b, Q50: b, Q90: b})
	buf := make([]float64, len(f.ends))
	// Day by day: at the hour of the day's swing towards the target.
	early := float64(hoursPerDay - 1 - f.peak)
	if fine {
		early = 0
	}
	for x := step; ; x += step {
		if x > hours {
			if x-hours >= step || early > 0 {
				break
			}
			x = hours
		}
		for k := range buf {
			switch i := int(x) - 1; {
			case fine && i < len(f.hourly[k]):
				buf[k] = base + f.hourly[k][i]
			case early > 0:
				buf[k] = base + f.peaks[k][int(x)/hoursPerDay-1]
			default:
				buf[k] = base + f.after(k, x)
			}
		}
		sort.Float64s(buf)
		o.Ahead = append(o.Ahead, OutlookPoint{T: f.p.end.Add(time.Duration(x-early) * time.Hour),
			Q10: finiteOrNil(quantile(buf, 0.1)), Q50: finiteOrNil(quantile(buf, 0.5)), Q90: finiteOrNil(quantile(buf, 0.9))})
	}
}

// lookBackHours is how much of the past goes with the answer's chart: as much
// as the future drawn, a week at least.
func (o *Outlook) lookBackHours() int {
	if n := len(o.Ahead); n > 1 {
		return max(7*hoursPerDay, int(o.Ahead[n-1].T.Sub(o.Ahead[0].T).Hours()))
	}
	return 30 * hoursPerDay
}

// drawLevels thins the last hours of a history to a chart's worth of points.
func (p *past) drawLevels(v []float64, hours int) []OutlookPoint {
	from := max(0, len(v)-hours)
	step := max(1, (len(v)-from+chartPoints-1)/chartPoints)
	var out []OutlookPoint
	for i := len(v) - 1; i >= from; i -= step {
		sum, n := 0.0, 0
		for j := i; j > i-step && j >= from; j-- {
			if !math.IsNaN(v[j]) {
				sum += v[j]
				n++
			}
		}
		if n > 0 {
			out = append(out, OutlookPoint{T: p.start.Add(time.Duration(i+1) * time.Hour), V: ptrTo(sum / float64(n))})
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// seedOf makes the same question over the same data give the same answer.
func seedOf(p *past, x float64) int64 {
	h := fnv.New64a()
	b := make([]byte, 0, 24)
	for _, u := range []uint64{uint64(p.end.Unix()), math.Float64bits(x), uint64(len(p.days))} { // #nosec G115 -- bits, not amounts
		for i := 0; i < 8; i++ {
			b = append(b, byte(u>>(8*i)))
		}
	}
	_, _ = h.Write(b)
	return int64(h.Sum64()) // #nosec G115 -- a seed
}
