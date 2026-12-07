// Package intervals is the arithmetic of stretches of time the OEE's
// planned production time needs: the time a line is not meant to produce is
// the UNION of the stretches that say so (outside every shift, a
// maintenance window, a stop justified as planned), so a planned stop
// inside a maintenance window is left out once, not twice.
package intervals

import (
	"sort"
	"time"
)

// Span is the half-open stretch [From, To).
type Span struct {
	From, To time.Time
}

// Duration is the span's length (zero when empty or reversed).
func (s Span) Duration() time.Duration {
	if !s.To.After(s.From) {
		return 0
	}
	return s.To.Sub(s.From)
}

// Union merges overlapping and adjacent spans into disjoint ones, in time
// order. Empty spans are dropped.
func Union(spans []Span) []Span {
	list := make([]Span, 0, len(spans))
	for _, s := range spans {
		if s.To.After(s.From) {
			list = append(list, s)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].From.Before(list[j].From) })
	out := list[:0]
	for _, s := range list {
		if n := len(out); n > 0 && !s.From.After(out[n-1].To) {
			if s.To.After(out[n-1].To) {
				out[n-1].To = s.To
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

// Clip is the part of each span inside [from, to).
func Clip(spans []Span, from, to time.Time) []Span {
	var out []Span
	for _, s := range spans {
		if s.From.Before(from) {
			s.From = from
		}
		if s.To.After(to) {
			s.To = to
		}
		if s.To.After(s.From) {
			out = append(out, s)
		}
	}
	return out
}

// Total is the length of the union of the spans: what overlaps counts once.
func Total(spans []Span) time.Duration {
	var d time.Duration
	for _, s := range Union(spans) {
		d += s.Duration()
	}
	return d
}

// Complement is what of [from, to) no span covers.
func Complement(spans []Span, from, to time.Time) []Span {
	var out []Span
	cur := from
	for _, s := range Union(Clip(spans, from, to)) {
		if s.From.After(cur) {
			out = append(out, Span{From: cur, To: s.From})
		}
		if s.To.After(cur) {
			cur = s.To
		}
	}
	if to.After(cur) {
		out = append(out, Span{From: cur, To: to})
	}
	return out
}

// Remaining is how much of [from, to) is left once the union of the spans
// is taken out: the planned production time of a window once the
// non-production stretches are.
func Remaining(from, to time.Time, spans []Span) time.Duration {
	if !to.After(from) {
		return 0
	}
	return to.Sub(from) - Total(Clip(spans, from, to))
}

// Overlap is how much of s the union of the spans covers.
func Overlap(s Span, spans []Span) time.Duration {
	return Total(Clip(spans, s.From, s.To))
}
