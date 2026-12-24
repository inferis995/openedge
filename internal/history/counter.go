package history

import "math"

// The registers that wrap without anybody saying how large they get.
var registers = [...]float64{math.MaxUint16, math.MaxUint32}

// Advance is how much a counter (an energy meter's register, a piece
// counter) went up from one reading to the next. largest is the highest value
// it can show, 999999 for a meter of six digits, 0 when it is not known.
//
// A counter that goes down has either wrapped around, and has counted what
// was missing to its largest value too, or was reset, and has counted what it
// shows. Without the largest value it is taken to have wrapped when it was
// within a tenth of the end of a 16- or 32-bit register. One that goes down
// by less than a hundredth has done neither: somebody corrected it, or it is
// a totalizer that comes as an analogue value and trembles.
func Advance(prev, cur, largest float64) float64 {
	switch {
	case math.IsNaN(prev) || math.IsNaN(cur):
		return 0
	case cur >= prev:
		return cur - prev
	case prev-cur < math.Abs(prev)/100:
		return 0
	case largest > 0:
		if prev <= largest {
			return largest - prev + 1 + max(cur, 0)
		}
		return max(cur, 0) // above its own largest value: it was reset
	}
	for _, m := range registers {
		if prev <= m && prev >= 0.9*m && cur >= 0 {
			return m - prev + 1 + cur
		}
		// the same register read with a sign goes on from its lowest value
		if half := (m + 1) / 2; prev < half && prev >= 0.9*half && cur >= -half && cur <= -0.9*half {
			return cur - prev + m + 1
		}
	}
	return max(cur, 0)
}
