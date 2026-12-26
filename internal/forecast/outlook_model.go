package forecast

import (
	"math"
	"math/rand"
	"sort"
	"time"
)

// The habits of a quantity: what a day of it usually brings, how much days
// differ, and how much of that difference lasts.

// habits is what the past says about a coming day.
type habits struct {
	pool   []day      // the days learned from
	off    []float64  // where the signal really was at the start of each, next to its value
	mean   [7]float64 // usual change, by weekday
	drift  float64    // average change per day, over a week
	sigma  float64    // how much a day differs from its usual change
	lasts  float64    // share of that difference (its size) that stays: 1 a stock, near 0 noise around a level
	fair   float64    // correction of the differences for the means taken out of them
	jitter float64    // variance of the part that does not stay
	doubt  float64    // how uncertain the drift itself is, per day
	widen  float64    // how much too narrow the range proved on the past (≥ 1)
	span   int        // days ahead that was tried over
	// byDay, byWeekend: which days stand for a coming one.
	byDay, byWeekend bool
	// growing: amounts, that are never negative; next says which days of the
	// pool are followed by the very next one.
	growing bool
	next    []bool
}

// learn reads the habits of the last days (all of them when window is 0).
// It needs at least two usable days.
func learn(days []day, window int, growing bool) (*habits, bool) {
	if window > 0 && window < len(days) {
		days = days[len(days)-window:]
	}
	var use []day
	var next []bool
	for i := range days {
		if days[i].ok {
			use = append(use, days[i])
			next = append(next, i+1 < len(days) && days[i+1].ok)
		}
	}
	if len(use) < 2 {
		return nil, false
	}
	h := &habits{pool: use, widen: 1, span: 1, growing: growing, next: next}
	h.weekly()
	res := make([]float64, len(use))
	ss := 0.0
	for i := range use {
		res[i] = use[i].total - h.mean[use[i].weekday]
		ss += res[i] * res[i]
	}
	n := float64(len(use))
	// The groups' own means made the differences look smaller than they are.
	h.fair = math.Sqrt(n / math.Max(1, n-float64(h.groups())))
	h.sigma = h.fair * math.Sqrt(ss/n)
	for _, m := range h.mean {
		h.drift += m / 7
	}
	h.persistence(res)
	if h.lasts < stockLike && !growing {
		h.fitLine(days)
	}
	kept := h.lasts * h.sigma
	h.doubt = math.Sqrt(kept*kept/n + 6*h.jitter/(n*n*n))
	h.settle(days)
	return h, true
}

// groups is how many usual days there are.
func (h *habits) groups() int {
	switch {
	case h.byDay:
		return 7
	case h.byWeekend:
		return 2
	}
	return 1
}

// weekly decides whether the week matters: the seven weekdays apart when they
// explain what the days do better than workdays and weekend do, workdays and
// weekend when that explains anything, all days alike otherwise.
func (h *habits) weekly() {
	all := func(time.Weekday) int { return 0 }
	weekend := func(w time.Weekday) int {
		if w == time.Saturday || w == time.Sunday {
			return 1
		}
		return 0
	}
	each := func(w time.Weekday) int { return int(w) }

	mean, _ := h.group(all, 1, 1)
	fill := func(m []float64, of func(time.Weekday) int) {
		for w := range h.mean {
			h.mean[w] = m[of(time.Weekday(w))]
		}
	}
	fill(mean, all)
	m2, r2 := h.group(weekend, 2, 2)
	m7, r7 := h.group(each, 7, 3)
	switch {
	case m7 != nil && r7 > 0.05 && r7 > r2+0.05:
		h.byDay = true
		fill(m7, each)
	case m2 != nil && r2 > 0.05:
		h.byWeekend = true
		fill(m2, weekend)
	}
}

// group averages the days by group and says how much of their variance that
// explains (adjusted for the number of groups). nil when a group has fewer
// than least days.
func (h *habits) group(of func(time.Weekday) int, k, least int) (mean []float64, explained float64) {
	mean = make([]float64, k)
	cnt := make([]int, k)
	total := 0.0
	for i := range h.pool {
		g := of(h.pool[i].weekday)
		mean[g] += h.pool[i].total
		cnt[g]++
		total += h.pool[i].total
	}
	for g := range mean {
		if cnt[g] < least {
			return nil, 0
		}
		mean[g] /= float64(cnt[g])
	}
	n := len(h.pool)
	total /= float64(n)
	within, around := 0.0, 0.0
	for i := range h.pool {
		x := h.pool[i].total
		d := x - mean[of(h.pool[i].weekday)]
		within += d * d
		around += (x - total) * (x - total)
	}
	if n <= k || around <= 0 {
		return mean, 0
	}
	return mean, 1 - (within/float64(n-k))/(around/float64(n-1))
}

// persistence tells a stock from a level. What a day leaves in a tank is still
// there a week later; what a windy day adds to a pressure is gone tomorrow. Of
// a stock, the change over k days varies k times as much as over one; around a
// level it varies the same. A line through those variances gives both parts.
func (h *habits) persistence(res []float64) {
	h.lasts, h.jitter = 1, 0
	n := len(res)
	v1 := h.sigma * h.sigma
	if n < 12 || v1 <= 0 {
		return
	}
	most := min(n/3, 28)
	slope, stays := varianceLine(res, 1, most)
	if math.Sqrt(slope/v1) < stockLike && most >= 12 {
		// Around a level. Noise that takes a few days to fade makes the short
		// spans climb too: only the long ones tell what stays.
		if s, j := varianceLine(res, most/3, most); s < slope {
			slope, stays = s, j
		}
	}
	h.jitter = stays
	h.lasts = math.Min(3, math.Sqrt(slope/v1))
	if h.lasts >= stockLike {
		h.lasts = math.Max(1, h.lasts)
	}
}

// stockLike is the share from which a day's difference is taken to stay whole:
// between a stock and a level the estimate is too rough to believe the middle.
const stockLike = 0.6

// varianceLine fits a line to the variance of the change over k days, for k
// from least to most: its slope is what stays per day, its height at zero what
// does not.
func varianceLine(res []float64, least, most int) (slope, height float64) {
	n := len(res)
	cum := make([]float64, n+1)
	for i, r := range res {
		cum[i+1] = cum[i] + r
	}
	var sw, sx, sy, sxx, sxy float64
	for k := least; k <= most; k++ {
		sum := 0.0
		for i := 0; i+k <= n; i++ {
			d := cum[i+k] - cum[i]
			sum += d * d
		}
		// The mean was taken out, which flattens long spans: put it back.
		v := sum / float64(n-k+1) / (1 - float64(k)/float64(n+1))
		w, x := 1/float64(k), float64(k)
		sw += w
		sx += w * x
		sy += w * v
		sxx += w * x * x
		sxy += w * x * v
	}
	if den := sw*sxx - sx*sx; den > 0 {
		slope = math.Max(0, (sw*sxy-sx*sy)/den)
	}
	return slope, math.Max(0, (sy-slope*sx)/sw)
}

// fitLine takes the drift from a line through the whole window instead of from
// its two ends, which a noisy signal makes meaningless.
func (h *habits) fitLine(days []day) {
	level := make([]float64, len(days)+1)
	for i := range days {
		c := days[i].total
		if !days[i].ok {
			c = h.mean[days[i].weekday]
		}
		level[i+1] = level[i] + c
	}
	slope, _, ok := linearFit(level)
	if !ok {
		return
	}
	for w := range h.mean {
		h.mean[w] += slope - h.drift
	}
	h.drift = slope
}

// spreadOver is the error the model expects of itself over n days.
func (h *habits) spreadOver(n float64) float64 {
	kept := h.lasts * h.sigma
	return math.Sqrt(n*kept*kept + n*n*h.doubt*h.doubt + h.jitter)
}

// settle works out, for every day learned from, where the signal really was
// when it began: what its hours are then measured from.
func (h *habits) settle(days []day) {
	h.off = make([]float64, len(h.pool))
	if h.jitter <= 0 || h.growing {
		return
	}
	k := 0
	for i := range days {
		if days[i].ok {
			h.off[k] = h.settled(days[:i])
			k++
		}
	}
}

// settled is where the signal really is, for one that jitters around a level:
// the last reading weighed with the ones of the days before at the same hour.
// It is returned as a correction to the last value.
func (h *habits) settled(days []day) float64 {
	kept := h.lasts * h.lasts * h.sigma * h.sigma
	noise := h.jitter / 2
	if noise <= 0 || len(days) < 3 || h.growing {
		return 0
	}
	r := kept / noise
	alpha := (math.Sqrt(r*r+4*r) - r) / 2
	if floor := 2 / float64(min(len(days), 14)+1); alpha < floor {
		alpha = floor
	}
	if alpha >= 0.95 {
		return 0
	}
	// How far each earlier day's end lies from the last, usual change apart.
	sum, weight, w, diff := 0.0, 0.0, 1.0, 0.0
	for i := len(days) - 1; i >= 0 && w > 0.01; i-- {
		sum += w * diff
		weight += w
		diff -= days[i].total - h.mean[days[i].weekday]
		w *= 1 - alpha
	}
	return sum / weight
}

// record is what the method scored on the past.
type record struct {
	err   float64 // total error over total change (0.1 = 10%)
	tests int
	span  int // days ahead it was tested over
	widen float64
}

const maxOrigins = 12

// check asks the method about days already known: from each of several past
// moments, how much would change over the next span days, compared with what
// did.
func check(p *past, window, span int) record {
	rec := record{span: span, widen: 1, err: math.NaN()}
	n := len(p.days)
	least := max(MinOutlookDays, min(span, 14))
	step := max(1, span/2)
	var miss, moved float64
	var z []float64
	for o := n - span; o >= least && rec.tests < maxOrigins; o -= step {
		h, ok := learn(p.days[:o], window, p.growing)
		if !ok {
			continue
		}
		got, want, missing := 0.0, 0.0, 0
		for i := o; i < o+span; i++ {
			if !p.days[i].ok {
				missing++
				continue
			}
			got += p.days[i].total
			want += h.mean[p.days[i].weekday]
		}
		if missing*2 > span {
			continue
		}
		want += h.settled(p.days[:o])
		miss += math.Abs(got - want)
		moved += math.Abs(got)
		if sd := h.spreadOver(float64(span)); sd > 0 {
			z = append(z, math.Abs(got-want)/sd)
		}
		rec.tests++
	}
	if rec.tests == 0 {
		return rec
	}
	if moved > 0 {
		rec.err = miss / moved
	}
	if len(z) >= 4 {
		// 8 in 10 should fall within 1.28 deviations; when they did not, the
		// range is made as wide as it should have been.
		sort.Float64s(z)
		rec.widen = math.Min(3, math.Max(1, quantile(z, 0.8)/1.2816))
	}
	return rec
}

// windows of the past a habit may be learned from: the longest that does about
// as well as any is preferred, a shorter one when the signal changed its ways.
var windows = []int{0, 56, 28, 14}

// model learns the habits of a past, choosing how much of it to learn from by
// how well each choice would have done, and how wide the range must be.
func model(p *past, span int) (*habits, record, bool) {
	n := len(p.days)
	span = max(1, min(span, n/3))
	var best record
	window, found := 0, false
	for _, w := range windows {
		if w >= n {
			continue
		}
		rec := check(p, w, span)
		if rec.tests == 0 {
			continue
		}
		if !found || (rec.tests >= 5 && rec.err < 0.8*best.err) {
			best, window, found = rec, w, true
		}
	}
	if !found {
		best = record{err: math.NaN(), span: span, widen: 1}
	}
	h, ok := learn(p.days, window, p.growing)
	if !ok {
		return nil, best, false
	}
	h.widen, h.span = best.widen, max(1, best.span)
	return h, best, true
}

// trendDays are needed to tell a trend from a wandering signal.
const trendDays = 14

// heading says whether the signal is going somewhere, rather than moving around
// a level, and how clearly (negative: downwards).
// The line through its days must be steeper than what its own noise could draw
// by chance, knowing that noise lasts: a room that wanders for a week around 20
// degrees is not on its way to 26 (the slope over its error, with the noise's
// memory counted in as Newey and West do).
func heading(days []day) (clear float64, going bool) {
	n := len(days)
	level := make([]float64, n+1)
	for i := range days {
		level[i+1] = level[i] + days[i].total
	}
	slope, icept, ok := linearFit(level)
	if !ok || slope == 0 {
		return 0, false
	}
	rest := make([]float64, n+1)
	for i, x := range level {
		rest[i] = x - icept - slope*float64(i)
	}
	memory := max(2, n/8)
	noise, still := 0.0, 0.0
	for lag := 0; lag <= memory; lag++ {
		g := 0.0
		for i := lag; i <= n; i++ {
			g += rest[i] * rest[i-lag]
		}
		if lag > 0 {
			g *= 2 * (1 - float64(lag)/float64(memory+1))
		} else {
			still = g / float64(n+1)
		}
		noise += g / float64(n+1)
	}
	size := float64(n + 1)
	noise = math.Max(noise, still)
	if noise <= 1e-12*slope*slope {
		return 100 * math.Copysign(1, slope), true
	}
	clear = slope / math.Sqrt(12*noise/(size*size*size))
	least := 3.0
	if n < trendDays {
		least = 5
	}
	return clear, math.Abs(clear) >= least && math.Abs(slope)*size >= 2*math.Sqrt(still)
}

// trust turns the record into a word. A date further than what was tested is
// worth less, and so is one tested only a few times.
func (r *record) trust(horizon float64, history int) string {
	if r.tests < 3 || math.IsNaN(r.err) || r.err > 0.35 || horizon > float64(history) {
		return TrustLow
	}
	if r.err > 0.15 || r.tests < 5 || horizon > 2*float64(r.span) {
		return TrustMedium
	}
	return TrustHigh
}

// futures are the days drawn ahead: many ways the quantity may go.
type futures struct {
	p        *past
	h        *habits
	days     int
	ends     [][]float64 // change so far, by path and day
	hourly   [][]float64 // the same by hour, for the first fineDays
	crossing []float64   // hours until the target, +Inf when never
	// peak is the hour the day is usually nearest to the target, and peaks the
	// change so far at that hour: a level that swings every day gets there on
	// a swing, not at the end of a day.
	peak  int
	peaks [][]float64
}

// fineDays are drawn hour by hour in the chart.
const fineDays = 4

// classOf a coming weekday: the days of the pool that stand for it.
func (h *habits) candidates(w time.Weekday) []int {
	weekend := func(d time.Weekday) bool { return d == time.Saturday || d == time.Sunday }
	var out []int
	for i := range h.pool {
		d := h.pool[i].weekday
		if (h.byDay && d != w) || (h.byWeekend && weekend(d) != weekend(w)) {
			continue
		}
		out = append(out, i)
	}
	return out
}

// draw plays the past forward, outlookPaths times. gap is how far the target
// is from the last value (NaN: none), in the direction dir; shift is where the
// signal really is, next to its last value.
func draw(p *past, h *habits, days int, shift, gap float64, dir Direction, seed int64) *futures {
	f := &futures{p: p, h: h, days: days,
		ends: make([][]float64, outlookPaths), hourly: make([][]float64, outlookPaths),
		crossing: make([]float64, outlookPaths), peak: h.peakHour(p, dir), peaks: make([][]float64, outlookPaths)}
	when := make([]time.Weekday, days)
	for j := range when {
		when[j] = p.weekdayAhead(j)
	}
	fine := min(days, fineDays)
	sign := dir.sign()
	rng := rand.New(rand.NewSource(seed)) // #nosec G404 -- a simulation: it must be repeatable, not secret
	next := h.drawer(rng)
	for k := range f.ends {
		f.ends[k] = make([]float64, days)
		f.hourly[k] = make([]float64, 0, fine*hoursPerDay)
		f.crossing[k] = math.Inf(1)
		// Each future also has its own idea of the drift, within the doubt.
		lean := rng.NormFloat64()
		x, pick := shift, -1
		for j := 0; j < days; j++ {
			pick = next(when[j], pick)
			d := &h.pool[pick]
			own, total := h.bring(d, when[j], lean)
			if j < fine || (math.IsInf(f.crossing[k], 1) && !math.IsNaN(gap)) {
				for i := 0; i < hoursPerDay; i++ {
					c := x - h.off[pick] + d.at(i, total, own, p.growing)
					if j < fine {
						f.hourly[k] = append(f.hourly[k], c)
					}
					if math.IsInf(f.crossing[k], 1) && c*sign >= gap {
						f.crossing[k] = float64(j*hoursPerDay + i + 1)
					}
				}
			}
			if f.peak < hoursPerDay-1 {
				f.peaks[k] = append(f.peaks[k], x-h.off[pick]+d.at(f.peak, total, own, p.growing))
			}
			x += total
			f.ends[k][j] = x
		}
	}
	return f
}

// bring is what a day like d brings when it comes on a weekday w, in a future
// that leans that much from the usual; own is the part of d that was here to
// stay.
func (h *habits) bring(d *day, w time.Weekday, lean float64) (own, total float64) {
	differs := d.total - h.mean[d.weekday]
	if h.growing {
		// The day as it was, a little more or less of it: whatever is added to
		// amounts instead of multiplying them, those near zero cannot go below
		// it and the total comes out too high.
		return d.total, (d.total + h.mean[w] - h.mean[d.weekday]) * math.Max(0, 1+lean*h.unsure())
	}
	return h.mean[d.weekday] + math.Min(1, h.lasts)*differs, h.mean[w] + h.widen*(h.lasts*h.fair*differs+lean*h.doubt)
}

// unsure is how uncertain the usual pace of an amount is, next to itself: what
// the days learned from leave open, and what the range proved short of when it
// was tried on the past.
func (h *habits) unsure() float64 {
	if h.drift <= 0 {
		return 0
	}
	n := float64(h.span)
	short := (h.widen*h.widen - 1) * h.spreadOver(n) * h.spreadOver(n) / (n * n)
	return math.Min(0.6, math.Sqrt(h.doubt*h.doubt+short)/h.drift)
}

// drawer picks the past day that stands for a coming one, given the one before
// it. Amounts whose days go together (a campaign, a stop, a job every ten days)
// are drawn in runs of days that did follow each other, as long as that lasts;
// anything else a day at a time.
func (h *habits) drawer(rng *rand.Rand) func(w time.Weekday, before int) int {
	var stand, same [7][]int
	for w := range stand {
		stand[w] = h.candidates(time.Weekday(w))
	}
	for i := range h.pool {
		same[h.pool[i].weekday] = append(same[h.pool[i].weekday], i)
	}
	goOn := 1 - 1/h.together()
	return func(w time.Weekday, before int) int {
		of := stand[w]
		if goOn > 0 {
			if before >= 0 && h.next[before] && h.pool[before+1].weekday == w && rng.Float64() < goOn {
				return before + 1
			}
			// A run that begins on its own weekday can go on through the week.
			if len(same[w]) > 0 {
				of = same[w]
			}
		}
		return of[rng.Intn(len(of))]
	}
}

// together is how many days in a row go together, on average.
func (h *habits) together() float64 {
	if !h.growing || h.sigma <= 0 {
		return 1
	}
	// How much more, or less, the days vary summed up than one by one: for a
	// habit that fades from a day to the next, that says how fast it does.
	r := h.lasts * h.lasts
	if r < 1 {
		r = 1 / math.Max(r, 1e-3)
	}
	if r < 1.5 {
		return 1
	}
	return math.Max(1, math.Min(1+2*(r-1), float64(len(h.pool))/3))
}

// peakHour is the hour (0 to 23, from when the days are cut) the usual day is
// nearest to a target in the direction dir.
func (h *habits) peakHour(p *past, dir Direction) int {
	best := hoursPerDay - 1
	if p.growing || len(h.pool) == 0 {
		return best
	}
	var usual [hoursPerDay]float64
	for i := range h.pool {
		for j, x := range h.pool[i].shape {
			usual[j] += x * dir.sign()
		}
	}
	for j, x := range usual {
		if x > usual[best] {
			best = j
		}
	}
	return best
}

// at is the change by the end of hour i of a day like d, of which own was here
// to stay, when the day brings total instead.
func (d *day) at(i int, total, own float64, growing bool) float64 {
	if growing {
		if d.total > 0 {
			return d.shape[i] * total / d.total
		}
		return total * float64(i+1) / hoursPerDay
	}
	return d.shape[i] + (total-own)*float64(i+1)/hoursPerDay
}
