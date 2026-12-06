package calc

import "sort"

// MaxSeriesSamples bounds what one tag keeps for its windows: a tag sampled
// ten times a second over a 24-hour window would otherwise hold 864,000
// samples. Past the bound the oldest go first, and the window covers less.
const MaxSeriesSamples = 20_000

// Series is the recent samples of one tag, ascending by time, for the window
// functions: what the longest window over the tag needs, plus the sample held
// when it opens.
type Series struct {
	keep int64 // ms
	s    []Sample
}

// NewSeries keeps keepMs of samples.
func NewSeries(keepMs int64) *Series { return &Series{keep: keepMs} }

// SetKeep changes how much is kept (a definition changed).
func (r *Series) SetKeep(keepMs int64) { r.keep = keepMs }

// Keep is how much is kept, in ms.
func (r *Series) Keep() int64 { return r.keep }

// Len is the number of samples held.
func (r *Series) Len() int { return len(r.s) }

// Add records a sample. One older than the latest goes in its place (a late
// sample, a prefill from the history); one with the time of a sample already
// there replaces it.
func (r *Series) Add(x Sample) {
	n := len(r.s)
	switch {
	case n == 0 || x.Ts > r.s[n-1].Ts:
		r.s = append(r.s, x)
	case x.Ts == r.s[n-1].Ts:
		r.s[n-1] = x
	default:
		i := sort.Search(n, func(i int) bool { return r.s[i].Ts >= x.Ts })
		if i < n && r.s[i].Ts == x.Ts {
			r.s[i] = x
		} else {
			r.s = append(r.s, Sample{})
			copy(r.s[i+1:], r.s[i:])
			r.s[i] = x
		}
	}
	r.prune()
}

// prune drops what no window needs any more: everything older than keep
// before the latest sample, except the one held at that point.
func (r *Series) prune() {
	n := len(r.s)
	if n == 0 {
		return
	}
	cut := r.s[n-1].Ts - r.keep
	// The first sample after the cut; the one before it is the held value.
	i := sort.Search(n, func(i int) bool { return r.s[i].Ts > cut })
	drop := i - 1
	if over := n - MaxSeriesSamples; over > drop {
		drop = over
	}
	if drop > 0 {
		r.s = append(r.s[:0], r.s[drop:]...)
	}
}

// Window is the samples with from < Ts <= to, led by the one held at from.
// The slice is the series' own: read it, do not keep it.
func (r *Series) Window(from, to int64) []Sample {
	n := len(r.s)
	lo := sort.Search(n, func(i int) bool { return r.s[i].Ts > from })
	if lo > 0 {
		lo--
	}
	hi := sort.Search(n, func(i int) bool { return r.s[i].Ts > to })
	if lo >= hi {
		return nil
	}
	return r.s[lo:hi]
}

// Oldest is the time of the oldest sample, 0 for none.
func (r *Series) Oldest() int64 {
	if len(r.s) == 0 {
		return 0
	}
	return r.s[0].Ts
}
