package calc

import (
	"slices"
	"sort"
)

const (
	// MaxSeriesSamples bounds the samples one tag keeps for its windows: ten a
	// second over 24 hours would be 864,000. What is older than the latest
	// ones is kept as blocks, so a window always covers its whole length.
	MaxSeriesSamples = 20_000
	// seriesBlocks is how many blocks the longest window over a tag is cut
	// into, 30 s each for 24 hours. Only the block a window opens in is not
	// exact: it counts for the share of it that is in the window.
	seriesBlocks = 2880
)

// Series is what one tag did recently, for the window functions: as much as
// the longest window over the tag needs, led by the value held when it opens.
type Series struct {
	keep, width int64     // ms
	tops        []float64 // the largest values the counter functions name, 0 first
	blocks      []block
	s           []Sample
}

// block is a stretch of time whose samples are not kept one by one.
type block struct {
	from, to int64
	f        []Figures // one for each of tops
}

// NewSeries keeps keepMs of samples. tops are the largest values that
// counter_delta() is given for the tag.
func NewSeries(keepMs int64, tops ...float64) *Series {
	r := &Series{tops: []float64{0}}
	r.Configure(keepMs, tops)
	return r
}

// Configure changes how much is kept, and for which counters (a definition
// changed). It answers whether that asks for more than the series has.
func (r *Series) Configure(keepMs int64, tops []float64) (more bool) {
	// Values do not reach the tags of an expression in the order of their
	// times: a window may open a little before the latest value less its
	// length.
	keepMs += keepMs/16 + 60_000
	more = keepMs > r.keep
	r.keep, r.width = keepMs, max(keepMs/seriesBlocks, 1000)
	for _, top := range tops {
		if !slices.Contains(r.tops, top) {
			r.tops = append(r.tops, top)
			more, r.blocks = true, nil // theirs do not say how much this counter advanced
		}
	}
	return more
}

// Keep is how much is kept, in ms.
func (r *Series) Keep() int64 { return r.keep }

// Len is the number of samples held one by one.
func (r *Series) Len() int { return len(r.s) }

// Oldest is the time what the series knows begins at, 0 for none.
func (r *Series) Oldest() int64 {
	switch {
	case len(r.blocks) > 0:
		return r.blocks[0].from
	case len(r.s) > 0:
		return r.s[0].Ts
	}
	return 0
}

// Latest is the time of the latest sample, 0 for none.
func (r *Series) Latest() int64 {
	if len(r.s) == 0 {
		return 0
	}
	return r.s[len(r.s)-1].Ts
}

// Add records a sample. One older than the latest goes in its place (a late
// sample); one with the time of a sample already there replaces it. It
// answers false for one that falls where only blocks are left: the series has
// to be filled from the history again to count it.
func (r *Series) Add(x Sample) bool {
	n := len(r.s)
	switch {
	case n == 0 || x.Ts > r.s[n-1].Ts:
		r.s = append(r.s, x)
	case len(r.blocks) > 0 && x.Ts <= r.s[0].Ts:
		return x == r.s[0] || x.Ts <= r.blocks[0].from
	default:
		i := sort.Search(n, func(i int) bool { return r.s[i].Ts >= x.Ts })
		if r.s[i].Ts == x.Ts {
			r.s[i] = x
		} else {
			r.s = slices.Insert(r.s, i, x)
		}
	}
	if len(r.s) > MaxSeriesSamples {
		r.fold()
	}
	r.prune()
	return true
}

// Fill puts what older knows, read from the history, before the samples the
// series has received itself; the two are of the same tag, and configured
// alike.
func (r *Series) Fill(older *Series) {
	if !slices.Equal(r.tops, older.tops) || len(older.s) == 0 {
		return
	}
	own := r.s
	if len(older.blocks) > 0 {
		own = own[sort.Search(len(own), func(i int) bool { return own[i].Ts > older.s[0].Ts }):]
	}
	s := make([]Sample, 0, len(older.s)+len(own))
	for _, x := range older.s {
		for len(own) > 0 && own[0].Ts < x.Ts {
			s, own = append(s, own[0]), own[1:]
		}
		if len(own) > 0 && own[0].Ts == x.Ts {
			continue
		}
		s = append(s, x)
	}
	s = append(s, own...)
	r.s, r.blocks = s, older.blocks
	for len(r.s) > MaxSeriesSamples {
		r.fold()
	}
	r.prune()
}

// fold turns the oldest eighth of the samples into blocks.
func (r *Series) fold() {
	n := len(r.s)
	at, end := max(r.s[0].Ts, r.s[n-1].Ts-r.keep), r.s[n/8].Ts
	for at < end {
		var last *block // when it is not a whole one yet
		if k := len(r.blocks); k > 0 && r.blocks[k-1].to-r.blocks[k-1].from < r.width {
			last = &r.blocks[k-1]
		}
		to := at + r.width
		if last != nil {
			to = last.from + r.width
		}
		to = min(to, end)
		in := r.Window(at, to)
		b := block{from: at, to: to, f: make([]Figures, len(r.tops))}
		for i, top := range r.tops {
			b.f[i] = Measure(in, at, to, top)
		}
		if last != nil {
			last.to = to
			for i, top := range r.tops {
				last.f[i].join(&b.f[i], top)
			}
		} else {
			r.blocks = append(r.blocks, b)
		}
		at = to
	}
	r.s = r.s[n/8:]
}

// prune drops what no window needs any more: everything older than keep
// before the latest sample, except the one held at that point.
func (r *Series) prune() {
	n := len(r.s)
	if n == 0 {
		return
	}
	cut := r.s[n-1].Ts - r.keep
	old := 0
	for old < len(r.blocks) && r.blocks[old].to <= cut {
		old++
	}
	// Re-slicing leaves the memory to the next growth of the slice, which
	// copies only what is still there.
	r.blocks = r.blocks[old:]
	if len(r.blocks) > 0 {
		return
	}
	// The first sample after the cut; the one before it is the held value.
	if i := sort.Search(n, func(i int) bool { return r.s[i].Ts > cut }); i > 1 {
		r.s = r.s[i-1:]
	}
}

// Window is the samples kept one by one with from < Ts <= to, led by the one
// held at from. The slice is the series' own: read it, do not keep it.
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

// Measure is what the tag did over (from, to]. top is the largest value the
// counter can show, 0 when it is not known.
func (r *Series) Measure(from, to int64, top float64) Figures {
	var f Figures
	at := from // up to where f is complete
	if n := len(r.blocks); n > 0 {
		k := max(slices.Index(r.tops, top), 0)
		for i := sort.Search(n, func(i int) bool { return r.blocks[i].to > from }); i < n && r.blocks[i].from < to; i++ {
			b := &r.blocks[i]
			part := b.f[k].part(max(from, b.from)-b.from, min(to, b.to)-b.from)
			f.join(&part, top)
			at = min(to, b.to)
		}
	}
	if at < to {
		tail := Measure(r.Window(at, to), at, to, top)
		f.join(&tail, top)
	}
	f.Span = to - from
	return f
}

// part is the figures from a to b, in ms from the beginning of f's stretch,
// as if it had all happened evenly.
func (f *Figures) part(a, b int64) Figures {
	if a <= 0 && b >= f.Span {
		return *f
	}
	x, y := float64(a)/float64(f.Span), float64(b)/float64(f.Span)
	p := *f
	p.Span = b - a
	p.Known = int64(float64(f.Known) * (y - x))
	if f.Known == f.Span {
		p.Known = p.Span
	}
	p.area, p.up = f.area*(y-x), f.up*(y-x)
	p.first, p.last = f.first+(f.last-f.first)*x, f.first+(f.last-f.first)*y
	return p
}
