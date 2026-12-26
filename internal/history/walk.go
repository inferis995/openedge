package history

import (
	"math"
	"sort"
)

// The arithmetic of the historian: from readings that came at whatever
// instants they came, to what a tag did over an interval.
//
// A tag has a value between its readings too, and most of the time is between
// readings: a tag stored on change is silent while it does not change, a
// laboratory result comes once a shift. Counting readings instead of time gets
// every such tag wrong (an average that leans to the moments when much was
// happening, an hour without a reading that has no value at all), so
// everything here is about time. Between two readings the value is held
// (Step) or goes straight from one to the other (Linear); a reading of bad
// quality ends what came before it, and nothing is known until the next good
// one.

// Line is how a tag's value goes from one reading to the next.
type Line string

const (
	Step   Line = "step"   // held until the next reading
	Linear Line = "linear" // straight to the next reading
)

// group is a stretch of consecutive readings: one of them, or what a rollup
// keeps of a minute, an hour or a day of them. Times are epoch ms.
type group struct {
	t0, t1 int64 // the first and the last reading
	// first and last are NaN when that reading was bad.
	first, last float64
	// of the good readings
	sum, sumSq, min, max float64
	n, bad, uncertain    int64
	// deltas is the sum of the increases from one reading to the next inside
	// the group (a rollup only knows its ends).
	deltas float64
}

func reading(t int64, v float64, uncertain bool) group {
	g := group{t0: t, t1: t, first: v, last: v, sum: v, sumSq: v * v, min: v, max: v, n: 1}
	if uncertain {
		g.uncertain = 1
	}
	return g
}

func badReading(t int64) group {
	return group{t0: t, t1: t, first: math.NaN(), last: math.NaN(), bad: 1}
}

// means are the average of the value and of its square between the first and
// the last reading of a rollup's bucket, taking the readings as evenly spaced.
// n readings have n-1 intervals between them: held, each value but the last
// fills one; with straight lines the first and the last count for a half.
func (g *group) means(line Line) (avg, sq float64) {
	n, sum, squares := float64(g.n), g.sum, g.sumSq
	switch {
	case g.n < 2 || math.IsNaN(g.first) || math.IsNaN(g.last):
		return sum / n, squares / n
	case line == Step:
		sum, squares = sum-g.last, squares-g.last*g.last
	default:
		sum, squares = sum-(g.first+g.last)/2, squares-(g.first*g.first+g.last*g.last)/2
	}
	avg = min(g.max, max(g.min, sum/(n-1)))
	return avg, max(avg*avg, squares/(n-1))
}

// Bucket is what a tag did in [Start, End): epoch ms.
type Bucket struct {
	Start, End int64

	// Readings in the interval: good ones (Uncertain of which are doubtful),
	// and bad ones.
	Count, Bad, Uncertain int64

	// Milliseconds with a usable value and with a bad one. What is left is
	// time nothing is known about: before the first reading there ever was,
	// or after now.
	GoodMs, BadMs int64

	// InMs is the part of GoodMs with the value inside the band asked for.
	InMs int64

	Min, Max     float64
	MinAt, MaxAt int64
	// At is the value at Start, Last the value when the interval ends (or
	// the last usable one in it).
	At, Last float64
	opened   float64 // the first usable value in it

	// Counter is how much a counter went up (a value that goes down is a
	// counter that was reset).
	Counter float64

	area, area2 float64 // value × ms, value² × ms
	// the readings themselves, not weighted by time
	sum, sumSq float64
	has        bool // Min and Max are set
}

func newBucket(lo, hi int64) Bucket {
	return Bucket{Start: lo, End: hi, At: math.NaN(), Last: math.NaN(), opened: math.NaN(), Min: math.NaN(), Max: math.NaN()}
}

// Avg is the time-weighted average, NaN when there was no usable value.
func (b *Bucket) Avg() float64 {
	if b.GoodMs > 0 {
		return b.area / float64(b.GoodMs)
	}
	if b.Count > 0 { // a reading at the very end, or an interval of no length
		return b.sum / float64(b.Count)
	}
	return math.NaN()
}

// StdDev is the time-weighted standard deviation.
func (b *Bucket) StdDev() float64 {
	if b.GoodMs <= 0 {
		return math.NaN()
	}
	m := b.Avg()
	return math.Sqrt(math.Max(0, b.area2/float64(b.GoodMs)-m*m))
}

// Integral is value × hours.
func (b *Bucket) Integral() float64 { return b.area / msPerHour }

// SampleAvg is the plain average of the readings.
func (b *Bucket) SampleAvg() float64 {
	if b.Count == 0 {
		return math.NaN()
	}
	return b.sum / float64(b.Count)
}

// PercentGood is the share of the known time with a usable value.
func (b *Bucket) PercentGood() float64 {
	if b.GoodMs+b.BadMs == 0 {
		return math.NaN()
	}
	return 100 * float64(b.GoodMs) / float64(b.GoodMs+b.BadMs)
}

// first is the value the interval begins with, or the first one in it.
func (b *Bucket) first() float64 {
	if !math.IsNaN(b.At) {
		return b.At
	}
	return b.opened
}

func (b *Bucket) see(v float64, at int64) {
	if !b.has || v < b.Min {
		b.Min, b.MinAt = v, at
	}
	if !b.has || v > b.Max {
		b.Max, b.MaxAt = v, at
	}
	b.has = true
}

// merge adds the next interval to this one.
func (b *Bucket) merge(o *Bucket) {
	b.End = o.End
	b.Count, b.Bad, b.Uncertain = b.Count+o.Count, b.Bad+o.Bad, b.Uncertain+o.Uncertain
	b.GoodMs, b.BadMs, b.InMs = b.GoodMs+o.GoodMs, b.BadMs+o.BadMs, b.InMs+o.InMs
	if o.has {
		b.see(o.Min, o.MinAt)
		b.see(o.Max, o.MaxAt)
	}
	if !math.IsNaN(o.Last) {
		b.Last = o.Last
	}
	if math.IsNaN(b.opened) {
		b.opened = o.first()
	}
	b.Counter += o.Counter
	b.area, b.area2, b.sum, b.sumSq = b.area+o.area, b.area2+o.area2, b.sum+o.sum, b.sumSq+o.sumSq
}

// piece is a stretch of time in which the value goes from v0 to v1 (equal
// when it is held): what the statistics that need more than sums listen to.
type piece struct {
	t0, t1 int64
	v0, v1 float64
}

// walker goes through a tag's readings in time order and fills the intervals
// between consecutive bounds.
type walker struct {
	line    Line
	bounds  []int64 // n+1 instants for n intervals
	buckets []Bucket
	now     int64 // nothing is known after it

	k int // the interval the walk has come to

	started bool // there has been a reading
	at      int64
	v       float64 // NaN: bad

	// onPiece, when set, is told every stretch of usable value; onGroup
	// every group of readings inside the bounds.
	onPiece func(piece)
	onGroup func(*group)
	// band, when set, is the one whose time is measured.
	band *Band
}

func newWalker(line Line, bounds []int64, now int64) *walker {
	w := &walker{line: line, bounds: bounds, now: now, buckets: make([]Bucket, 0, len(bounds))}
	for i := 0; i+1 < len(bounds); i++ {
		w.buckets = append(w.buckets, newBucket(bounds[i], bounds[i+1]))
	}
	return w
}

func (w *walker) start() int64 { return w.bounds[0] }
func (w *walker) end() int64   { return w.bounds[len(w.bounds)-1] }

// before is the last reading before the first bound: the value the first
// interval begins with.
func (w *walker) before(t int64, v float64) { w.started, w.at, w.v = true, t, v }

// add takes the next readings.
func (w *walker) add(g *group) {
	if g.t0 < w.start() { // a day of a rollup that began before the window
		g.t0 = w.start()
		g.t1 = max(g.t1, g.t0)
	}
	w.connect(g.t0, g.first)
	i := w.find(g.t0)
	if i < len(w.buckets) && g.t0 < w.end() {
		b := &w.buckets[i]
		b.Count, b.Bad, b.Uncertain = b.Count+g.n, b.Bad+g.bad, b.Uncertain+g.uncertain
		b.sum, b.sumSq = b.sum+g.sum, b.sumSq+g.sumSq
		b.Counter += g.deltas
		if g.n > 0 {
			b.see(g.min, g.t0)
			b.see(g.max, g.t0)
			if d := g.t1 - g.t0; d > 0 { // inside a rollup's bucket
				avg, sq := g.means(w.line)
				b.GoodMs += d
				if w.band != nil {
					b.InMs += int64(math.Round(w.band.inside(avg, avg) * float64(d)))
				}
				b.area += avg * float64(d)
				b.area2 += sq * float64(d)
				if w.onPiece != nil {
					w.onPiece(piece{g.t0, g.t1, avg, avg})
				}
			}
		}
		if !math.IsNaN(g.last) {
			b.Last = g.last
		}
		if math.IsNaN(b.opened) {
			if b.opened = g.first; math.IsNaN(g.first) {
				b.opened = g.last
			}
		}
		if g.t0 == b.Start {
			b.At = g.first
		}
		if w.onGroup != nil {
			w.onGroup(g)
		}
	}
	w.started, w.at, w.v = true, g.t1, g.last
}

const msPerHour = 3_600_000

// after ends the walk. next is the first reading after the last bound, when
// there is one: a straight line goes towards it.
func (w *walker) after(next *group) {
	if next != nil && next.t0 >= w.end() {
		w.connect(next.t0, next.first)
		return
	}
	// Held to the end of the window, or to now.
	hi := min(w.end(), w.now)
	if w.started && hi > w.at {
		w.stretch(w.at, hi, w.v, w.v)
	}
}

// connect accounts for the time from the last reading to one at t.
func (w *walker) connect(t int64, v float64) {
	if !w.started || t <= w.at {
		return
	}
	v1 := w.v
	if w.line == Linear && !math.IsNaN(v) {
		v1 = v
	}
	w.stretch(w.at, t, w.v, v1)
	if !math.IsNaN(w.v) && !math.IsNaN(v) {
		w.count(w.at, t, w.v, v)
	}
}

// count adds what a counter went up between two readings. With straight lines
// it is spread over the time between them (a meter read every eight hours has
// used something in each of them); held values change at the reading.
func (w *walker) count(t0, t1 int64, v0, v1 float64) {
	up := Advance(v0, v1, 0)
	if up <= 0 {
		return
	}
	if w.line == Step {
		if i := w.find(t1); i < len(w.buckets) && t1 >= w.start() && t1 < w.end() {
			w.buckets[i].Counter += up
		}
		return
	}
	for i := w.find(max(t0, w.start())); i < len(w.buckets) && w.buckets[i].Start < t1; i++ {
		a, b := max(t0, w.buckets[i].Start), min(t1, w.buckets[i].End)
		if b > a {
			w.buckets[i].Counter += up * float64(b-a) / float64(t1-t0)
		}
	}
}

// stretch spreads [t0, t1), in which the value goes from v0 to v1 (NaN: bad),
// over the intervals it touches.
func (w *walker) stretch(t0, t1 int64, v0, v1 float64) {
	lo, hi := max(t0, w.start()), min(t1, w.end())
	if hi <= lo {
		return
	}
	at := func(t int64) float64 {
		if v0 == v1 || t1 == t0 {
			return v0
		}
		return v0 + (v1-v0)*float64(t-t0)/float64(t1-t0)
	}
	for i := w.find(lo); i < len(w.buckets) && w.buckets[i].Start < hi; i++ {
		b := &w.buckets[i]
		a, z := max(lo, b.Start), min(hi, b.End)
		d := z - a
		if d <= 0 {
			continue
		}
		if math.IsNaN(v0) {
			b.BadMs += d
			continue
		}
		p, q := at(a), at(z)
		b.GoodMs += d
		if w.band != nil {
			b.InMs += int64(math.Round(w.band.inside(p, q) * float64(d)))
		}
		b.area += (p + q) / 2 * float64(d)
		b.area2 += (p*p + p*q + q*q) / 3 * float64(d)
		b.see(p, a)
		if q != p {
			b.see(q, z)
		}
		if a == b.Start {
			b.At = p
		}
		if math.IsNaN(b.opened) {
			b.opened = p
		}
		b.Last = q
		if w.onPiece != nil {
			w.onPiece(piece{a, z, p, q})
		}
	}
}

// find is the interval holding t; the walk only goes forward, so it is this
// one or one of the next.
func (w *walker) find(t int64) int {
	if w.k < len(w.buckets) && t < w.buckets[w.k].Start {
		w.k = 0 // cannot happen in order; start again rather than be wrong
	}
	for steps := 0; w.k < len(w.buckets) && t >= w.buckets[w.k].End; steps++ {
		if steps == 8 { // far ahead
			w.k = sort.Search(len(w.buckets), func(i int) bool { return w.buckets[i].End > t })
			break
		}
		w.k++
	}
	return w.k
}
