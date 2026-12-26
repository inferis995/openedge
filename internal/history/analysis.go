package history

import (
	"context"
	"math"
	"sort"
	"strconv"
	"time"
)

// Limit is a line a value should stay on one side of.
type Limit struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
	Above bool    `json:"above"` // beyond it means above it
}

// Limits are the lines of one tag.
type Limits []Limit

// Analysis is what a tag did over a window. Everything that can be is
// weighted by time: a value held for eight hours counts eight hours.
type Analysis struct {
	*Tag
	Source string `json:"source"` // as in Series

	Readings     int64 `json:"readings"` // good ones
	BadReadings  int64 `json:"bad_readings"`
	Uncertain    int64 `json:"uncertain_readings"`
	GoodSeconds  int64 `json:"good_seconds"`
	BadSeconds   int64 `json:"bad_seconds"`
	KnownSeconds int64 `json:"known_seconds"` // of the window up to now, with a good or a bad value
	// PercentGood is the part of the window (up to now) with a usable value.
	PercentGood Number `json:"percent_good"`
	// LongestSilence is the longest time without a reading, in seconds.
	LongestSilence int64 `json:"longest_silence_seconds"`

	First *Reading `json:"first,omitempty"` // the value the window begins with, or the first in it
	Last  *Reading `json:"last,omitempty"`  // the last reading there is

	Average       Number `json:"average"`
	SampleAverage Number `json:"sample_average"`
	StdDev        Number `json:"stddev"`
	Min           Number `json:"min"`
	MinAt         int64  `json:"min_at,omitempty"`
	Max           Number `json:"max"`
	MaxAt         int64  `json:"max_at,omitempty"`
	Range         Number `json:"range"`
	Delta         Number `json:"delta"`
	Increase      Number `json:"increase"`
	Integral      Number `json:"integral"`
	// Slope is how much the value goes up in an hour (least squares), R2 how
	// well a straight line describes it.
	Slope Number `json:"slope_per_hour"`
	R2    Number `json:"r2"`

	// Percentiles: the value it was below for that part of the time.
	Percentiles map[string]Number `json:"percentiles,omitempty"`
	Histogram   *Histogram        `json:"histogram,omitempty"`
	// States is the time in each value, for tags whose values are states.
	States []State  `json:"states,omitempty"`
	Limits []Beyond `json:"limits,omitempty"`
	Texts  []string `json:"-"`

	// Trace is the average over the common intervals of the answer.
	Trace Column `json:"trace"`
}

// Histogram is how the time is distributed over the values: Hours[i] between
// Edges[i] and Edges[i+1].
type Histogram struct {
	Edges Column `json:"edges"`
	Hours Column `json:"hours"`
}

// State is the time spent at one value.
type State struct {
	Value   Number  `json:"value"`
	Label   string  `json:"label,omitempty"`
	Seconds float64 `json:"seconds"`
	Percent float64 `json:"percent"` // of the time with a usable value
	Entries int     `json:"entries"` // how many times it went there
	Longest float64 `json:"longest_seconds"`
}

// Beyond is the time spent on the wrong side of a limit.
type Beyond struct {
	Limit
	Seconds float64 `json:"seconds"`
	Percent float64 `json:"percent"`
	Times   int     `json:"times"` // how many times it went there
	Longest float64 `json:"longest_seconds"`
}

// Correlation is how alike two tags move (Pearson's r of the averages over
// the common intervals), at the shift at which they are most alike.
type Correlation struct {
	A int `json:"a"`
	B int `json:"b"`
	// R at no shift.
	R      Number `json:"r"`
	Points int    `json:"points"`
	// BestLag is by how many seconds B follows A when they are most alike
	// (negative: comes before), BestR the correlation there.
	BestLag int64  `json:"best_lag_seconds"`
	BestR   Number `json:"best_r"`
}

// Report is the analysis of some tags over a window.
type Report struct {
	Start        int64         `json:"start"`
	End          int64         `json:"end"`
	TZ           string        `json:"tz"`
	Interval     string        `json:"interval"` // of the traces
	Times        []int64       `json:"times"`
	Tags         []*Analysis   `json:"tags"`
	Correlations []Correlation `json:"correlations,omitempty"`
}

// AnalysisQuery asks for a Report.
type AnalysisQuery struct {
	Start, End time.Time
	Loc        *time.Location
	Bins       int // of the histogram; 0: 24
	Limits     map[int][]Limit
	Line       Line
}

const (
	tracePoints = 400
	maxStates   = 100
)

// Analyze reports on each tag, and on how they move together.
//
//nolint:gocritic // a copy: what is missing in the request is filled in here
func (s *Store) Analyze(ctx context.Context, tags []*Tag, q AnalysisQuery) (*Report, error) {
	if q.Loc == nil {
		q.Loc = time.UTC
	}
	if q.Bins <= 0 || q.Bins > 200 {
		q.Bins = 24
	}
	iv := Nice(q.Start, q.End, tracePoints)
	bounds, err := iv.Bounds(q.Start, q.End, q.Loc)
	if err != nil {
		return nil, err
	}
	rep := &Report{Start: bounds[0], End: bounds[len(bounds)-1], TZ: q.Loc.String(), Interval: iv.String(),
		Times: bounds[:len(bounds)-1], Tags: make([]*Analysis, len(tags))}
	if err := Each(ctx, tags, func(ctx context.Context, i int, t *Tag) error {
		if q.Line != "" && !t.Text() {
			c := *t
			c.Line = q.Line
			t = &c
		}
		var err error
		rep.Tags[i], err = s.analyze(ctx, t, bounds, &q)
		return err
	}); err != nil {
		return nil, err
	}
	step := iv.Approx().Milliseconds() / 1000
	for i, a := range rep.Tags {
		for _, b := range rep.Tags[i+1:] {
			if !a.Text() && !b.Text() {
				rep.Correlations = append(rep.Correlations, correlate(a, b, step))
			}
		}
	}
	return rep, nil
}

func (s *Store) analyze(ctx context.Context, t *Tag, bounds []int64, q *AnalysisQuery) (*Analysis, error) {
	c := &collector{tag: t}
	w, err := s.walk(ctx, t, bounds, calculationRows, func(w *walker) {
		w.onPiece = c.piece
		w.onGroup = c.group
	})
	if err != nil {
		return nil, err
	}
	total := newBucket(w.start(), w.end())
	total.At = w.buckets[0].At
	trace := make(Column, len(w.buckets))
	for i := range w.buckets {
		total.merge(&w.buckets[i])
		if trace[i] = math.NaN(); !t.Text() {
			trace[i] = w.buckets[i].Avg()
		}
	}
	upTo := min(w.end(), w.now)
	a := &Analysis{
		Tag: t, Source: w.from.String(), Texts: w.texts.names, Trace: trace,
		Readings: total.Count, BadReadings: total.Bad, Uncertain: total.Uncertain,
		GoodSeconds: total.GoodMs / 1000, BadSeconds: total.BadMs / 1000, KnownSeconds: (total.GoodMs + total.BadMs) / 1000,
		PercentGood: None, LongestSilence: c.silence(w, upTo) / 1000,
		First: c.firstReading, Last: c.lastReading,
		Average: None, SampleAverage: None, StdDev: None, Min: None, Max: None, Range: None,
		Delta: None, Increase: None, Integral: None, Slope: None, R2: None,
	}
	if upTo > w.start() {
		a.PercentGood = Number(100 * float64(total.GoodMs) / float64(upTo-w.start()))
	}
	if w.first != nil {
		if a.Last == nil {
			a.Last = asReading(w.first)
		}
		if a.First == nil || a.First.Time > w.start() {
			a.First = asReading(w.first)
		}
	}
	if t.Discrete() || t.Line == Step && c.few() {
		a.States = c.states(w.texts.names, upTo)
	}
	if t.Text() {
		return a, nil
	}
	for f, to := range map[Function]*Number{Average: &a.Average, SampleAverage: &a.SampleAverage, StdDev: &a.StdDev, Min: &a.Min, Max: &a.Max,
		Range: &a.Range, Delta: &a.Delta, Increase: &a.Increase, Integral: &a.Integral} {
		*to = Number(f.Of(&total))
	}
	if total.has {
		a.MinAt, a.MaxAt = total.MinAt, total.MaxAt
	}
	a.Slope, a.R2 = c.line(w.start())
	a.Limits = c.beyond(q.Limits[t.ID], total.GoodMs)
	if total.has && !t.Discrete() {
		a.Percentiles = c.percentiles()
		a.Histogram = c.histogram(total.Min, total.Max, q.Bins)
	}
	return a, nil
}

// collector keeps the stretches of a walk for what cannot be summed up on
// the way.
type collector struct {
	tag                       *Tag
	pieces                    []piece
	firstReading, lastReading *Reading
	lastAt, gap               int64
}

func (c *collector) piece(p piece) {
	// Held on: the same stretch, cut by the trace's intervals.
	if n := len(c.pieces); n > 0 {
		if l := &c.pieces[n-1]; l.t1 == p.t0 && l.v0 == l.v1 && p.v0 == p.v1 && l.v1 == p.v0 {
			l.t1 = p.t1
			return
		}
	}
	c.pieces = append(c.pieces, p)
}

func (c *collector) group(g *group) {
	if c.firstReading == nil {
		f := *g
		f.t1, f.last = f.t0, f.first
		c.firstReading = asReading(&f)
	} else {
		c.gap = max(c.gap, g.t0-c.lastAt)
	}
	if g.n+g.bad > 1 {
		c.gap = max(c.gap, (g.t1-g.t0)/(g.n+g.bad-1))
	}
	c.lastAt = g.t1
	c.lastReading = asReading(g)
}

// silence is the longest time without a reading, the two ends included.
func (c *collector) silence(w *walked, upTo int64) int64 {
	if c.firstReading == nil {
		return max(0, upTo-w.start())
	}
	return max(c.gap, c.firstReading.Time-w.start(), upTo-c.lastAt)
}

// few: so few different values that they are states.
func (c *collector) few() bool {
	seen := map[float64]bool{}
	for _, p := range c.pieces {
		if seen[p.v0] = true; len(seen) > 20 {
			return false
		}
	}
	return len(seen) > 0
}

func (c *collector) states(names []string, _ int64) []State {
	type run struct {
		State
		current float64
	}
	byValue := map[float64]*run{}
	var (
		total float64
		last  = math.NaN()
		end   int64
	)
	for _, p := range c.pieces {
		sec := float64(p.t1-p.t0) / 1000
		total += sec
		r := byValue[p.v0]
		if r == nil {
			if len(byValue) >= maxStates {
				continue
			}
			r = &run{State: State{Value: Number(p.v0), Label: c.tag.label(p.v0, names)}}
			byValue[p.v0] = r
		}
		if p.v0 != last || p.t0 != end {
			r.Entries++
			r.current = 0
		}
		r.Seconds += sec
		r.current += sec
		r.Longest = max(r.Longest, r.current)
		last, end = p.v0, p.t1
	}
	out := make([]State, 0, len(byValue))
	for _, r := range byValue {
		r.Percent = 100 * r.Seconds / total
		out = append(out, r.State)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Seconds != out[j].Seconds {
			return out[i].Seconds > out[j].Seconds
		}
		return out[i].Value < out[j].Value
	})
	return out
}

// label is the name of a value: the text of a STRING tag, or the state text
// that was given to it.
func (t *Tag) label(v float64, names []string) string {
	if t.Text() {
		if i := int(v); i >= 0 && i < len(names) {
			return names[i]
		}
		return ""
	}
	return t.ValueLabels[strconv.FormatFloat(v, 'f', -1, 64)]
}

// beyond measures the time on the wrong side of each limit.
func (c *collector) beyond(limits []Limit, goodMs int64) []Beyond {
	var out []Beyond
	for _, l := range limits {
		b := Beyond{Limit: l}
		sign := 1.0
		if !l.Above {
			sign = -1
		}
		var current float64 // of the time beyond it now
		var end int64
		out1 := func(ms float64, from, to int64) {
			if from != end || current == 0 {
				b.Times++
				current = 0
			}
			current += ms / 1000
			b.Seconds += ms / 1000
			b.Longest = max(b.Longest, current)
			end = to
		}
		for _, p := range c.pieces {
			x, y, d := sign*(p.v0-l.Value), sign*(p.v1-l.Value), float64(p.t1-p.t0)
			switch {
			case x <= 0 && y <= 0:
				current = 0
			case x >= 0 && y >= 0:
				out1(d, p.t0, p.t1)
			case x < 0: // goes beyond on the way
				out1(d*y/(y-x), -1, p.t1)
			default: // comes back
				out1(d*x/(x-y), p.t0, p.t1)
				current = 0
			}
		}
		if goodMs > 0 {
			b.Percent = 100 * b.Seconds * 1000 / float64(goodMs)
		}
		out = append(out, b)
	}
	return out
}

// line fits a straight line to the value over time, every instant weighing
// the same. Times are in hours from t0.
func (c *collector) line(t0 int64) (slope, r2 Number) {
	if len(c.pieces) == 0 {
		return None, None
	}
	// From the first value, so that a small change of a large number is not
	// lost in its digits.
	var w, st, stt, sv, svv, stv float64
	from := c.pieces[0].v0
	for _, p := range c.pieces {
		p.v0, p.v1 = p.v0-from, p.v1-from
		a, b := float64(p.t0-t0)/msPerHour, float64(p.t1-t0)/msPerHour
		d := b - a
		w += d
		st += d * (a + b) / 2
		stt += d * (a*a + a*b + b*b) / 3
		sv += d * (p.v0 + p.v1) / 2
		svv += d * (p.v0*p.v0 + p.v0*p.v1 + p.v1*p.v1) / 3
		stv += d * (2*a*p.v0 + a*p.v1 + b*p.v0 + 2*b*p.v1) / 6
	}
	if w <= 0 {
		return None, None
	}
	varT, varV, cov := stt-st*st/w, svv-sv*sv/w, stv-st*sv/w
	if varT <= 0 {
		return None, None
	}
	if varV <= 1e-12*svv || svv == 0 {
		return 0, None
	}
	return Number(tidy(cov / varT)), Number(tidy(math.Min(1, cov*cov/(varT*varV))))
}

var percentiles = []struct {
	name string
	p    float64
}{{"p1", 0.01}, {"p5", 0.05}, {"p10", 0.10}, {"p25", 0.25}, {"p50", 0.50}, {"p75", 0.75}, {"p90", 0.90}, {"p95", 0.95}, {"p99", 0.99}}

// percentiles of the value over time. Going straight from one value to
// another it spends the same time at each value in between, so the time below
// a value is made of ramps and, where it is held, of steps.
func (c *collector) percentiles() map[string]Number {
	type event struct{ v, rate, jump float64 }
	events := make([]event, 0, 2*len(c.pieces))
	var total float64
	for _, p := range c.pieces {
		d, lo, hi := float64(p.t1-p.t0), min(p.v0, p.v1), max(p.v0, p.v1)
		total += d
		if hi-lo <= 1e-12*math.Max(math.Abs(hi), math.Abs(lo)) {
			events = append(events, event{v: lo, jump: d})
			continue
		}
		events = append(events, event{v: lo, rate: d / (hi - lo)}, event{v: hi, rate: -d / (hi - lo)})
	}
	if total <= 0 {
		return nil
	}
	sort.Slice(events, func(i, j int) bool { return events[i].v < events[j].v })
	out := make(map[string]Number, len(percentiles))
	below, rate, k := 0.0, 0.0, 0
	for i := 0; i < len(events) && k < len(percentiles); {
		v := events[i].v
		if i > 0 {
			prev := events[i-1].v
			next := below + rate*(v-prev)
			for k < len(percentiles) && percentiles[k].p*total < next {
				out[percentiles[k].name] = Number(min(v, prev+(percentiles[k].p*total-below)/rate))
				k++
			}
			below = next
		}
		for ; i < len(events) && events[i].v == v; i++ {
			below += events[i].jump
			rate = math.Max(0, rate+events[i].rate)
		}
		for k < len(percentiles) && percentiles[k].p*total <= below*(1+1e-12) {
			out[percentiles[k].name] = Number(v)
			k++
		}
	}
	for ; k < len(percentiles); k++ {
		out[percentiles[k].name] = Number(events[len(events)-1].v)
	}
	for name, v := range out {
		out[name] = Number(tidy(float64(v)))
	}
	return out
}

// histogram spreads the time over bins of equal width between readable
// edges.
func (c *collector) histogram(lo, hi float64, bins int) *Histogram {
	lo, step := niceStep(lo, hi, bins)
	n := int(math.Floor((hi-lo)/step+1e-9)) + 1
	h := &Histogram{Edges: make(Column, n+1), Hours: make(Column, n)}
	for i := range h.Edges {
		h.Edges[i] = roundTo(lo+float64(i)*step, step)
	}
	bin := func(v float64) int { return max(0, min(n-1, int(math.Floor((v-lo)/step+1e-9)))) }
	for _, p := range c.pieces {
		hours, a, b := float64(p.t1-p.t0)/msPerHour, min(p.v0, p.v1), max(p.v0, p.v1)
		i, j := bin(a), bin(b)
		if i == j || b == a {
			h.Hours[i] += hours
			continue
		}
		for k := i; k <= j; k++ {
			x, y := math.Max(a, lo+float64(k)*step), math.Min(b, lo+float64(k+1)*step)
			if y > x {
				h.Hours[k] += hours * (y - x) / (b - a)
			}
		}
	}
	return h
}

// niceStep is a width of 1, 2, 2.5 or 5 times a power of ten that cuts
// [lo, hi] into about n, and the multiple of it to begin with.
func niceStep(lo, hi float64, n int) (from, step float64) {
	span := hi - lo
	if span <= 0 {
		span = math.Max(math.Abs(hi)*0.1, 1)
	}
	rough := span / float64(n)
	mag := math.Pow(10, math.Floor(math.Log10(rough)))
	step = 10 * mag
	for _, m := range []float64{1, 2, 2.5, 5} {
		if m*mag >= rough*(1-1e-9) {
			step = m * mag
			break
		}
	}
	return math.Floor(lo/step+1e-9) * step, step
}

// roundTo drops the noise a sum of steps leaves in the last digits.
func roundTo(v, step float64) float64 {
	digits := max(0, 2-int(math.Floor(math.Log10(step))))
	p := math.Pow(10, float64(min(digits, 15)))
	if r := math.Round(v*p) / p; !math.IsInf(r, 0) && !math.IsNaN(r) {
		return r
	}
	return v
}

// correlate compares the traces of two tags, shifted by up to a quarter of
// the window.
func correlate(a, b *Analysis, step int64) Correlation {
	c := Correlation{A: a.ID, B: b.ID, R: None, BestR: None}
	r, n := pearson(a.Trace, b.Trace, 0)
	if n < 3 || math.IsNaN(r) {
		return c
	}
	c.R, c.Points, c.BestR = Number(r), n, Number(r)
	best := r
	for lag := 1; lag <= len(a.Trace)/4; lag++ {
		for _, l := range []int{lag, -lag} {
			// Clearly better, not by the noise of a shorter overlap.
			if r, n := pearson(a.Trace, b.Trace, l); n >= len(a.Trace)/2 && math.Abs(r) > math.Abs(best)+0.02 {
				best, c.BestLag, c.BestR = r, int64(l)*step, Number(r)
			}
		}
	}
	return c
}

// pearson compares a[i] with b[i+lag].
func pearson(a, b Column, lag int) (r float64, n int) {
	var sa, sb, saa, sbb, sab, x0, y0 float64
	for i := max(0, -lag); i < len(a) && i+lag < len(b); i++ {
		x, y := a[i], b[i+lag]
		if math.IsNaN(x) || math.IsNaN(y) {
			continue
		}
		if n == 0 {
			x0, y0 = x, y
		}
		n++
		x, y = x-x0, y-y0
		sa, sb, saa, sbb, sab = sa+x, sb+y, saa+x*x, sbb+y*y, sab+x*y
	}
	if n < 3 {
		return math.NaN(), n
	}
	f := float64(n)
	va, vb := saa-sa*sa/f, sbb-sb*sb/f
	if va <= 1e-12*saa || vb <= 1e-12*sbb {
		return math.NaN(), n
	}
	return math.Max(-1, math.Min(1, (sab-sa*sb/f)/math.Sqrt(va*vb))), n
}
