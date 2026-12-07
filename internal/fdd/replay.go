package fdd

import (
	"fmt"
	"sort"
	"strconv"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
)

// Replay judges a rule over recorded series the way the rules engine judges
// it live: the same compiled expression, the same windows (sample and hold),
// the same state machine with the rule's persistence. It answers the
// episodes the rule would have raised. Used by the tests on synthetic series
// and by POST /api/fdd/equipment/{id}/replay on the unit's history.

// Episode is one activation of a rule.
type Episode struct {
	Start int64 `json:"start"`
	// End is 0 while the rule is still active at the end of the replay.
	End int64 `json:"end"`
}

// ids resolves only the tags given.
type ids map[int]bool

func (s ids) ByAlias(alias string) (int, error) {
	return 0, fmt.Errorf("%w: %q", calc.ErrUnknownTag, alias)
}
func (s ids) Has(id int) bool { return s[id] }

// memSource is a calc.Source over recorded series up to "now".
type memSource struct {
	series map[int][]calc.Sample
	now    int64
}

func (m *memSource) upto(id int) []calc.Sample {
	s := m.series[id]
	n := sort.Search(len(s), func(i int) bool { return s[i].Ts > m.now })
	return s[:n]
}

func (m *memSource) Current(id int) (calc.Sample, bool) {
	s := m.upto(id)
	if len(s) == 0 {
		return calc.Sample{}, false
	}
	return s[len(s)-1], true
}

func (m *memSource) Window(id int, from, to int64) []calc.Sample {
	s := m.upto(id)
	i := sort.Search(len(s), func(i int) bool { return s[i].Ts > from })
	if i > 0 {
		i--
	}
	var out []calc.Sample
	for ; i < len(s) && s[i].Ts <= to; i++ {
		out = append(out, s[i])
	}
	return out
}

// Bindings are a unit's tags as the names its rules use (t42 → 42), stored
// with each rule so that an alias that happens to read "t42" can never take
// the place of tag 42.
func Bindings(roles map[string]int) calc.Bindings {
	b := calc.Bindings{}
	for _, id := range roles {
		if id > 0 {
			b["t"+strconv.Itoa(id)] = id
		}
	}
	return b
}

// Compile compiles a rule's condition for a unit.
func Compile(cond string, roles map[string]int) (*calc.Program, error) {
	set := ids{}
	for _, id := range roles {
		if id > 0 {
			set[id] = true
		}
	}
	return calc.Compile(cond, set, Bindings(roles))
}

// Timing is the engine's timing for a rule with persistence forS: it clears
// after a quarter of it (at most five minutes) back to normal.
func Timing(forS int) calc.RuleTiming {
	clear := int64(forS) * 1000 / 4
	if clear > 300_000 {
		clear = 300_000
	}
	return calc.RuleTiming{For: int64(forS) * 1000, ClearFor: clear}
}

// Replay evaluates cond every step (ms) from from to to over the series.
func Replay(cond string, roles map[string]int, forS int, series map[int][]calc.Sample, from, to, step int64) ([]Episode, error) {
	prog, err := Compile(cond, roles)
	if err != nil {
		return nil, err
	}
	for id := range series {
		s := series[id]
		sort.SliceStable(s, func(i, j int) bool { return s[i].Ts < s[j].Ts })
	}
	src := &memSource{series: series}
	timing := Timing(forS)
	var st calc.RuleState
	var out []Episode
	for now := from; now <= to; now += step {
		src.now = now
		res := prog.Eval(src, now)
		known := res.Q != calc.Bad
		tr := st.Step(timing, now, res.V != 0, false, false, known)
		if tr == nil {
			continue
		}
		switch tr.To {
		case calc.StateActive:
			// The fault began when the condition began to hold.
			out = append(out, Episode{Start: now - timing.For})
		case calc.StateCleared:
			if n := len(out); n > 0 && out[n-1].End == 0 {
				out[n-1].End = now
			}
		}
	}
	return out, nil
}
