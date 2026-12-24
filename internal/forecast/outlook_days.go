package forecast

import (
	"math"
	"sort"
	"time"
)

// From readings to days: what an outlook learns from.

// day is one past day (24 h ending at the same hour as the last reading, or a
// local calendar day for daily amounts).
type day struct {
	weekday time.Weekday
	total   float64              // change over the day
	shape   [hoursPerDay]float64 // change since the day's start, at the end of each hour
	ok      bool                 // enough of it was read
}

// past is a history made ready: its days, and where the future starts from.
type past struct {
	days []day // oldest first; the last one ends at end
	end  time.Time
	loc  *time.Location
	last float64 // value at end
	// growing: the change is never negative (a counter, a consumption).
	growing bool
	skipped int
	lastSkp time.Time
	raw     []float64 // hourly values as they were read, for the chart
	levels  []float64 // the same cleaned, for the crossings
	start   time.Time // of levels
	inc     []float64 // hourly changes with the jumps left out (counters: reset-free)
	// all is inc with the long holes too: what changed across one is known
	// from the readings on its two sides, only not when.
	all []float64
}

const (
	// maxGapHours is the longest hole in the readings that is drawn across.
	maxGapHours = 72
	// maxMissingHours a day may have and still be learned from.
	maxMissingHours = 12
)

// usable days of a history.
func (p *past) usable() int {
	n := 0
	for i := range p.days {
		if p.days[i].ok {
			n++
		}
	}
	return n
}

// prepare turns hourly values into days, or says why it cannot. away is the
// sign of the moves to leave out as refills or replacements (0: none).
func (h *Hours) prepare(away float64) (*past, *Outlook) {
	first, n := firstReading(h.Values), lastReading(h.Values)
	if n == 0 {
		return nil, learning(ReasonNoData, 0, nil)
	}
	// The empty hours before the first reading are not a history.
	raw := h.Values[first:n]
	v := append([]float64(nil), raw...)
	end := h.Start.Add(time.Duration(n) * time.Hour)
	stale := 48.0
	if g := 3 * medianGap(v); g > stale {
		stale = g
	}
	if h.Now.Sub(end).Hours() > stale {
		return nil, learning(ReasonStale, len(v)/hoursPerDay, &end)
	}
	p := &past{end: end, loc: h.Loc, growing: h.Counter, raw: raw, start: h.Start.Add(time.Duration(first) * time.Hour)}
	if h.Counter {
		dropDips(v)
	} else {
		dropSpikes(v)
		smooth3(v)
	}
	p.levels = v
	p.last = v[lastReading(v)-1]
	p.inc, p.all = h.changes(v)
	if away != 0 && !h.Counter {
		p.leaveOut(away)
	}
	if h.Counter && h.Last != nil {
		p.last = *h.Last
	}
	p.cutDays()
	return p, nil
}

// firstReading is where the readings start, lastReading where they end.
func firstReading(v []float64) int {
	i := 0
	for i < len(v) && math.IsNaN(v[i]) {
		i++
	}
	return i
}

func lastReading(v []float64) int {
	n := len(v)
	for n > 0 && math.IsNaN(v[n-1]) {
		n--
	}
	return n
}

// medianGap is the usual distance, in hours, between two hours with a reading.
func medianGap(v []float64) float64 {
	var gaps []float64
	prev := -1
	for i, x := range v {
		if math.IsNaN(x) {
			continue
		}
		if prev >= 0 {
			gaps = append(gaps, float64(i-prev))
		}
		prev = i
	}
	sort.Float64s(gaps)
	if len(gaps) == 0 {
		return 0
	}
	return quantile(gaps, 0.5)
}

// around finds the readings just before and just after the run of k hours at i.
func around(v []float64, i, k int) (before, after float64) {
	before, after = math.NaN(), math.NaN()
	for j := i - 1; j >= 0 && j >= i-maxGapHours; j-- {
		if !math.IsNaN(v[j]) {
			before = v[j]
			break
		}
	}
	for j := i + k; j < len(v) && j < i+k+maxGapHours; j++ {
		if !math.IsNaN(v[j]) {
			after = v[j]
			break
		}
	}
	return before, after
}

// dropDips erases a counter's readings that fall and come straight back (a
// lost reading sent as zero) or jump and come straight back (a corrupt one):
// neither is a reset nor production.
func dropDips(v []float64) {
	for k := 1; k <= 3; k++ {
		for i := 1; i+k < len(v); i++ {
			if math.IsNaN(v[i]) {
				continue
			}
			before, after := around(v, i, k)
			if math.IsNaN(before) || math.IsNaN(after) || after < before {
				continue
			}
			if v[i] < before || v[i] > after {
				for j := i; j < i+k; j++ {
					v[j] = math.NaN()
				}
			}
		}
	}
}

// dropSpikes erases one to three hours that leave the signal and come back:
// far more than it ever moves in an hour, with the readings on both sides
// agreeing with each other.
func dropSpikes(v []float64) {
	var moves []float64
	prev := math.NaN()
	for _, x := range v {
		if math.IsNaN(x) {
			continue
		}
		if !math.IsNaN(prev) {
			moves = append(moves, math.Abs(x-prev))
		}
		prev = x
	}
	if len(moves) < 24 {
		return
	}
	sort.Float64s(moves)
	limit := 10 * quantile(moves, 0.9)
	if limit <= 0 {
		return
	}
	for k := 1; k <= 3; k++ {
		for i := 1; i+k < len(v); i++ {
			if math.IsNaN(v[i]) {
				continue
			}
			before, after := around(v, i, k)
			if math.IsNaN(before) || math.IsNaN(after) {
				continue
			}
			jump := math.Min(math.Abs(v[i]-before), math.Abs(v[i]-after))
			if jump > limit && math.Abs(after-before) < 0.2*jump {
				for j := i; j < i+k; j++ {
					v[j] = math.NaN()
				}
			}
		}
	}
}

// smooth3 replaces each reading with the median of itself and its neighbors:
// a monotone signal is left as it is, a single odd hour is not a crossing.
func smooth3(v []float64) {
	src := append([]float64(nil), v...)
	for i := 1; i+1 < len(src); i++ {
		a, b, c := src[i-1], src[i], src[i+1]
		if math.IsNaN(a) || math.IsNaN(b) || math.IsNaN(c) {
			continue
		}
		v[i] = math.Max(math.Min(a, b), math.Min(math.Max(a, b), c))
	}
}

// moved is the change between two readings that follow each other.
type moved struct {
	from, to int // hours
	perHour  float64
}

// changes are the hour-by-hour changes. A hole is drawn across when it is
// short (the total is right, only its shape is lost); all has the long ones
// too. A counter's reset counts what the counter shows after it.
func (h *Hours) changes(v []float64) (inc, all []float64) {
	inc, all = make([]float64, len(v)), make([]float64, len(v))
	for i := range inc {
		inc[i], all[i] = math.NaN(), math.NaN()
	}
	reach := maxGapHours
	if g := int(3 * medianGap(v)); g > reach {
		reach = g
	}
	var moves []moved
	prev := -1
	for i, x := range v {
		if math.IsNaN(x) {
			continue
		}
		if prev >= 0 {
			d := x - v[prev]
			if h.Counter && d < 0 {
				d = math.Max(0, x)
			}
			moves = append(moves, moved{prev, i, d / float64(i-prev)})
		}
		prev = i
	}
	limit := math.Inf(1)
	if h.Counter {
		limit = jumpLimit(moves)
	}
	for _, m := range moves {
		short := m.to-m.from <= reach
		if m.perHour > limit || (h.rate && !short) {
			continue
		}
		for j := m.from + 1; j <= m.to; j++ {
			all[j] = m.perHour
			if short {
				inc[j] = m.perHour
			}
		}
	}
	return inc, all
}

// maxJumps is how many times in a history a counter may have been replaced, or
// reset to a value that is not zero.
const maxJumps = 3

// jumpLimit is how much a counter may grow in an hour before it is one of
// those: far more than in any other hour, those few apart. Load that is heavy
// for a few hours a week is no fault, however light the rest.
func jumpLimit(moves []moved) float64 {
	var up []float64
	for _, m := range moves {
		if m.perHour > 0 {
			up = append(up, m.perHour)
		}
	}
	if len(up) < 24 {
		return math.Inf(1)
	}
	sort.Float64s(up)
	return 20 * up[len(up)-1-maxJumps]
}

// spread is the range the readings move in: 2nd to 98th percentile.
func spread(v []float64) (lo, hi float64) {
	s := finite(v)
	sort.Float64s(s)
	return quantile(s, 0.02), quantile(s, 0.98)
}

// leaveOut sets aside the sudden moves in the away direction: runs of hours
// that cover at least a quarter of the signal's range much faster than it
// moves the other way. They are refills, replacements, resets — somebody's
// doing, not the signal's habit — only if they are rare: a battery that
// charges every morning is not being refilled.
func (p *past) leaveOut(away float64) {
	lo, hi := spread(p.levels)
	if !(hi > lo) {
		return
	}
	var toward []float64
	for _, d := range p.inc {
		if d*away < 0 {
			toward = append(toward, -d*away)
		}
	}
	if len(toward) == 0 {
		return
	}
	sort.Float64s(toward)
	usual := quantile(toward, 0.5)

	type run struct{ from, to int }
	var runs []run
	for i := 0; i < len(p.inc); i++ {
		if !(p.inc[i]*away > 0) {
			continue
		}
		j, rise := i, 0.0
		for ; j < len(p.inc) && p.inc[j]*away > 0; j++ {
			rise += p.inc[j] * away
		}
		if rise >= 0.25*(hi-lo) && rise/float64(j-i) >= 4*usual {
			runs = append(runs, run{i, j})
		}
		i = j
	}
	if float64(len(runs)) > float64(len(p.inc))/hoursPerDay/3 {
		return
	}
	for _, r := range runs {
		for k := r.from; k < r.to; k++ {
			p.inc[k], p.all[k] = math.NaN(), math.NaN()
		}
		p.skipped++
		p.lastSkp = p.start.Add(time.Duration(r.from) * time.Hour)
	}
}

// cutDays cuts the hourly changes into days ending at the last reading. An hour
// missing gets its share of what changed across the hole or, when that is not
// known, what that hour usually brings; a day with too many of them is not
// learned from.
func (p *past) cutDays() {
	n := len(p.inc) / hoursPerDay
	off := len(p.inc) - n*hoursPerDay
	// What each hour of the day usually brings.
	var usual [hoursPerDay]float64
	for h := 0; h < hoursPerDay; h++ {
		sum, cnt := 0.0, 0
		for d := 0; d < n; d++ {
			if x := p.inc[off+d*hoursPerDay+h]; !math.IsNaN(x) {
				sum += x
				cnt++
			}
		}
		if cnt > 0 {
			usual[h] = sum / float64(cnt)
		}
	}
	p.days = make([]day, n)
	for d := range p.days {
		first := off + d*hoursPerDay
		// Counted back from the end: when the clocks change, the days before
		// must not swap names with the ones after.
		x := day{weekday: p.weekdayAhead(d - n)}
		missing := 0
		for h := 0; h < hoursPerDay; h++ {
			c := p.inc[first+h]
			if math.IsNaN(c) {
				if c = p.all[first+h]; math.IsNaN(c) {
					c = usual[h]
				}
				missing++
			}
			x.total += c
			x.shape[h] = x.total
		}
		x.ok = missing <= maxMissingHours
		p.days[d] = x
	}
	p.days = recent(p.days)
}

// recent keeps the days habits are learned from; an older history serves the
// totals only.
func recent(days []day) []day {
	return days[max(0, len(days)-MaxOutlookDays):]
}

// prepare turns daily amounts into days, spread evenly over their hours.
func (d *Days) prepare() (*past, *Outlook) {
	n := lastReading(d.Totals)
	if n == 0 {
		return nil, learning(ReasonNoData, 0, nil)
	}
	p := &past{loc: d.Loc, growing: true, start: d.First}
	p.days = make([]day, n)
	date := d.First.In(d.Loc)
	for i := range p.days {
		x := day{weekday: date.AddDate(0, 0, i).Weekday(), ok: !math.IsNaN(d.Totals[i])}
		if x.ok {
			x.total = math.Max(0, d.Totals[i])
		}
		for h := range x.shape {
			x.shape[h] = x.total * float64(h+1) / hoursPerDay
		}
		p.days[i] = x
	}
	p.days = recent(p.days)
	p.end = date.AddDate(0, 0, n)
	if d.Now.Sub(p.end) > 3*hoursPerDay*time.Hour {
		return nil, learning(ReasonStale, n, &p.end)
	}
	return p, nil
}

// weekdayAhead is the weekday of the j-th day after the end (negative: before
// it): the one most of its hours fall in.
func (p *past) weekdayAhead(j int) time.Weekday {
	return p.end.In(p.loc).Add(hoursPerDay/2*time.Hour).AddDate(0, 0, j).Weekday()
}
