// Package labor is the operator labor time of module labor
// (docs/modules/LABOR.md): operators clock in and out of orders, operations and
// indirect activities (setup, cleaning, training, waiting, maintenance work
// orders) from the operator panel, the phone or a badge; their time is
// credited to what they worked on under the organization's split rule,
// stopped at the end of the shift, corrected by supervisors with a reason,
// and compared with the standard (efficiency) and costed by the hourly rate
// of the operator or their role.
//
// Privacy: an operator sees their own entries, a supervisor those of their
// areas, an administrator everything; rates and costs are the
// administrators' only.
package labor

import (
	"sort"
	"time"
)

// Split rules: how an operator's time is credited while they are clocked
// on several things at once (several machines tended together).
const (
	// RuleFull: each thing gets the whole time (machine tending: the
	// operator's hour is on each machine's operation).
	RuleFull = "full"
	// RuleSplit: the time is shared equally among what runs at once.
	RuleSplit = "split"
	// RuleExclusive: clocking on something stops what was running.
	RuleExclusive = "exclusive"
)

// Span is an entry's interval.
type Span struct {
	ID         int64
	Start, End time.Time
}

// Allocate credits each span with seconds under a rule: the whole span
// (full, exclusive), or each moment shared equally among the spans
// running at it (split).
func Allocate(spans []Span, rule string) map[int64]float64 {
	out := make(map[int64]float64, len(spans))
	if rule != RuleSplit {
		for _, s := range spans {
			if s.End.After(s.Start) {
				out[s.ID] = s.End.Sub(s.Start).Seconds()
			} else {
				out[s.ID] = 0
			}
		}
		return out
	}
	// Sweep the boundaries: between two, every span running gets the
	// stretch over how many run.
	type edge struct {
		at    time.Time
		start bool
		id    int64
	}
	edges := make([]edge, 0, 2*len(spans))
	for _, s := range spans {
		out[s.ID] = 0
		if !s.End.After(s.Start) {
			continue
		}
		edges = append(edges, edge{s.Start, true, s.ID}, edge{s.End, false, s.ID})
	}
	sort.Slice(edges, func(i, j int) bool {
		if !edges[i].at.Equal(edges[j].at) {
			return edges[i].at.Before(edges[j].at)
		}
		// Ends before starts at the same instant: nothing is shared for
		// a zero-length overlap.
		return !edges[i].start && edges[j].start
	})
	running := map[int64]bool{}
	var last time.Time
	for _, e := range edges {
		if len(running) > 0 {
			d := e.at.Sub(last).Seconds() / float64(len(running))
			for id := range running {
				out[id] += d
			}
		}
		if e.start {
			running[e.id] = true
		} else {
			delete(running, e.id)
		}
		last = e.at
	}
	return out
}

// Efficiency is standard over actual time, in percent (nil without actual
// time).
func Efficiency(standardS, actualS float64) *float64 {
	if actualS <= 0 {
		return nil
	}
	v := standardS / actualS * 100
	return &v
}

// StandardS is the standard labor of an operation: its setup and its run
// time per unit over the quantity made, times the crew.
func StandardS(setupS, runS, qty, crew float64) float64 {
	if crew <= 0 {
		crew = 1
	}
	if qty < 0 {
		qty = 0
	}
	return (setupS + runS*qty) * crew
}
