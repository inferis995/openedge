package spc

// The run rules read the points in sigmas from the center line (Point.Z).
// Each rule is judged on the window that ends at a point, so a violation is
// reported on the point that completes it — the newest, the one an alarm is
// about.
//
// Nelson (1984):
//
//	1  one point beyond 3σ
//	2  nine points in a row on the same side of the center line
//	3  six points in a row steadily increasing or decreasing
//	4  fourteen points in a row alternating up and down
//	5  two out of three points beyond 2σ on the same side
//	6  four out of five points beyond 1σ on the same side
//	7  fifteen points in a row within 1σ on either side
//	8  eight points in a row beyond 1σ on either side
//
// Western Electric (1956) are rules 1, 5 and 6 and the run of eight on one
// side (rule 2 with 8 points instead of 9): RuleSetWesternElectric.

// Rule sets.
const (
	RuleSetNelson          = "nelson"
	RuleSetWesternElectric = "western_electric"
)

// RuleNames describe the rules, by number.
var RuleNames = map[int]string{
	1: "one point beyond 3 sigma",
	2: "points in a row on the same side of the center line",
	3: "six points in a row steadily increasing or decreasing",
	4: "fourteen points in a row alternating up and down",
	5: "two out of three points beyond 2 sigma on the same side",
	6: "four out of five points beyond 1 sigma on the same side",
	7: "fifteen points in a row within 1 sigma",
	8: "eight points in a row beyond 1 sigma on either side",
}

// RuleNamesIt are the same names in Italian, the language of the messages
// the server writes itself (alarms, nonconformities).
var RuleNamesIt = map[int]string{
	1: "un punto oltre i limiti di controllo",
	2: "troppi punti di fila dalla stessa parte della media",
	3: "sei punti di fila sempre in salita o in discesa",
	4: "quattordici punti di fila che salgono e scendono alternati",
	5: "due punti su tre lontani dalla media, dalla stessa parte",
	6: "quattro punti su cinque spostati dalla stessa parte",
	7: "quindici punti di fila troppo vicini alla media",
	8: "otto punti di fila lontani dalla media, da una parte o dall'altra",
}

// AllRules are the eight Nelson rules.
var AllRules = []int{1, 2, 3, 4, 5, 6, 7, 8}

// Violation is a rule broken at a point.
type Violation struct {
	Index int `json:"index"`
	Rule  int `json:"rule"`
}

// Check applies the enabled rules to the z-scores and returns, for each
// point, the rules it completes. set is RuleSetNelson (default) or
// RuleSetWesternElectric, which restricts to rules 1, 2, 5, 6 with a run of
// eight for rule 2.
func Check(z []float64, enabled []int, set string) [][]int {
	on := map[int]bool{}
	for _, r := range enabled {
		on[r] = true
	}
	run2 := 9
	if set == RuleSetWesternElectric {
		run2 = 8
		for _, r := range []int{3, 4, 7, 8} {
			delete(on, r)
		}
	}
	out := make([][]int, len(z))
	for i := range z {
		var hit []int
		for _, r := range AllRules {
			if on[r] && breaks(z, i, r, run2) {
				hit = append(hit, r)
			}
		}
		out[i] = hit
	}
	return out
}

// Violations flattens Check.
func Violations(z []float64, enabled []int, set string) []Violation {
	var out []Violation
	for i, rs := range Check(z, enabled, set) {
		for _, r := range rs {
			out = append(out, Violation{Index: i, Rule: r})
		}
	}
	return out
}

func sign(v float64) int {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	}
	return 0
}

// breaks reports whether rule r is broken by the window ending at i.
func breaks(z []float64, i, r, run2 int) bool {
	switch r {
	case 1:
		return z[i] > 3 || z[i] < -3
	case 2:
		return sameSide(z, i, run2)
	case 3:
		return trend(z, i, 6)
	case 4:
		return alternating(z, i, 14)
	case 5:
		return kOfM(z, i, 2, 3, 2)
	case 6:
		return kOfM(z, i, 4, 5, 1)
	case 7:
		return within(z, i, 15)
	case 8:
		return outside(z, i, 8)
	}
	return false
}

func sameSide(z []float64, i, n int) bool {
	if i+1 < n {
		return false
	}
	s := sign(z[i])
	if s == 0 {
		return false
	}
	for j := i - n + 1; j <= i; j++ {
		if sign(z[j]) != s {
			return false
		}
	}
	return true
}

// trend: n points, each strictly above (or below) the one before.
func trend(z []float64, i, n int) bool {
	if i+1 < n {
		return false
	}
	up, down := true, true
	for j := i - n + 2; j <= i; j++ {
		if z[j] <= z[j-1] {
			up = false
		}
		if z[j] >= z[j-1] {
			down = false
		}
	}
	return up || down
}

// alternating: n points, each step changing direction.
func alternating(z []float64, i, n int) bool {
	if i+1 < n {
		return false
	}
	prev := 0
	for j := i - n + 2; j <= i; j++ {
		d := sign(z[j] - z[j-1])
		if d == 0 || d == prev {
			return false
		}
		prev = d
	}
	return true
}

// kOfM: k of the last m points beyond limit sigmas on the same side, the
// point at i among them.
func kOfM(z []float64, i, k, m int, limit float64) bool {
	if i+1 < m {
		return false
	}
	for _, s := range []float64{1, -1} {
		if z[i]*s <= limit {
			continue
		}
		c := 0
		for j := i - m + 1; j <= i; j++ {
			if z[j]*s > limit {
				c++
			}
		}
		if c >= k {
			return true
		}
	}
	return false
}

func within(z []float64, i, n int) bool {
	if i+1 < n {
		return false
	}
	for j := i - n + 1; j <= i; j++ {
		if z[j] > 1 || z[j] < -1 {
			return false
		}
	}
	return true
}

func outside(z []float64, i, n int) bool {
	if i+1 < n {
		return false
	}
	for j := i - n + 1; j <= i; j++ {
		if z[j] <= 1 && z[j] >= -1 {
			return false
		}
	}
	return true
}
