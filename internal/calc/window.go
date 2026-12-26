package calc

import "math"

// The window functions. Each gets the samples of a tag for (from, to], led by
// the sample held when the window opens (Ts <= from) when there is one, and
// answers the value, its quality and whether there was anything good to
// compute it from.
//
// A value holds until the next one (sample and hold): that is how the
// historian stores a tag — on change, past a deadband — so a steady value
// between two samples is the first of them, not a line drawn between the two.
// Samples of bad quality open a gap: they count in no sum and no average.
// The result is uncertain when the tag's latest sample is not good.

// lastQ is the quality the result inherits: uncertain when the tag's latest
// sample is not good.
func lastQ(s []Sample) int {
	if len(s) > 0 && s[len(s)-1].Q != Good {
		return Uncertain
	}
	return Good
}

// Segments calls fn for each stretch of time (ms), within [from, to], during
// which one good sample held. It answers the total time covered.
func Segments(s []Sample, from, to int64, fn func(v float64, dt int64)) int64 {
	var total int64
	for i, x := range s {
		start := x.Ts
		if start < from {
			start = from
		}
		end := to
		if i+1 < len(s) {
			end = s[i+1].Ts
			if end > to {
				end = to
			}
		}
		if end <= start || x.Q != Good {
			continue
		}
		fn(x.V, end-start)
		total += end - start
	}
	return total
}

// WindowAvg is the time-weighted average over the window.
func WindowAvg(s []Sample, from, to int64) (float64, int, bool) {
	var sum float64
	total := Segments(s, from, to, func(v float64, dt int64) { sum += v * float64(dt) })
	if total > 0 {
		return sum / float64(total), lastQ(s), true
	}
	// No time covered (one sample exactly at the end): the plain mean of the
	// good samples in the window.
	n := 0
	for _, x := range s {
		if x.Q == Good && x.Ts > from {
			sum += x.V
			n++
		}
	}
	if n == 0 {
		return 0, Bad, false
	}
	return sum / float64(n), lastQ(s), true
}

// WindowIntegral is the integral over the window in value·hours: the energy in
// kWh of a power in kW, the volume in m³ of a flow in m³/h.
func WindowIntegral(s []Sample, from, to int64) (float64, int, bool) {
	var sum float64
	total := Segments(s, from, to, func(v float64, dt int64) { sum += v * float64(dt) })
	if total == 0 {
		// Nothing held for any time: no good sample at all is bad, a single
		// one at the window's end integrates to nothing.
		for _, x := range s {
			if x.Q == Good {
				return 0, lastQ(s), true
			}
		}
		return 0, Bad, false
	}
	return sum / 3.6e6, lastQ(s), true
}

// WindowMin is the smallest value the tag held during the window.
func WindowMin(s []Sample, from, to int64) (float64, int, bool) {
	return extreme(s, from, math.Min)
}

// WindowMax is the largest value the tag held during the window.
func WindowMax(s []Sample, from, to int64) (float64, int, bool) {
	return extreme(s, from, math.Max)
}

func extreme(s []Sample, from int64, pick func(a, b float64) float64) (float64, int, bool) {
	found := false
	var m float64
	for _, x := range s {
		if x.Q != Good {
			continue
		}
		if !found {
			m, found = x.V, true
			continue
		}
		m = pick(m, x.V)
	}
	if !found {
		return 0, Bad, false
	}
	return m, lastQ(s), true
}

// WindowDelta is the change over the window: the latest good value minus the
// one held when the window opened (or, if the tag has no value that old, the
// first good one in the window).
func WindowDelta(s []Sample, from, to int64) (float64, int, bool) {
	first, last := -1, -1
	for i, x := range s {
		if x.Q != Good {
			continue
		}
		if first < 0 {
			first = i
		}
		last = i
	}
	if first < 0 {
		return 0, Bad, false
	}
	return s[last].V - s[first].V, lastQ(s), true
}

// Counters that wrap without being told how large they get.
var autoRollover = []float64{65535, 4294967295}

// WindowCounterDelta is how much a counter (an energy meter's register, a
// piece counter) advanced over the window, across rollovers and resets.
//
// A counter that goes down either wrapped around or was reset:
//   - with max given (the counter's largest value, 65535 for a 16-bit
//     register, 999999 for a six-digit meter), it wrapped: it advanced by
//     max − previous + 1 + current;
//   - without, it wrapped when the previous value was within the last 10 % of
//     a 16- or 32-bit counter (65535, 4294967295), and was reset to zero
//     otherwise: it advanced by current.
func WindowCounterDelta(s []Sample, from, to int64, max float64) (float64, int, bool) {
	var sum float64
	prev, have := 0.0, false
	for _, x := range s {
		if x.Q != Good {
			continue
		}
		if !have {
			prev, have = x.V, true
			continue
		}
		sum += CounterIncrement(prev, x.V, max)
		prev = x.V
	}
	if !have {
		return 0, Bad, false
	}
	return sum, lastQ(s), true
}

// CounterIncrement is how much a counter advanced from prev to cur.
func CounterIncrement(prev, cur, max float64) float64 {
	if cur >= prev {
		return cur - prev
	}
	if max > 0 {
		if prev <= max {
			return max - prev + 1 + cur
		}
		return cur // above its own maximum: it was reset
	}
	for _, m := range autoRollover {
		if prev <= m && prev >= 0.9*m {
			return m - prev + 1 + cur
		}
	}
	return cur
}
