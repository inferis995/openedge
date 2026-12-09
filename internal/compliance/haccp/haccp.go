// Package haccp is the HACCP module of the Compliance pack
// (docs/modules/COMPLIANCE.md): critical control points bound to tags (cold rooms,
// blast chillers, cooking) or read by hand, with critical limits and a
// monitoring frequency; monitoring records written automatically; a
// deviation raises an ISA-18.2 alarm and asks for a corrective action
// (what was done, by whom, what became of the product), signed when the
// organization uses electronic signatures; verification records; the log
// an inspector reads, through the report engine.
package haccp

import (
	"sort"
	"time"
)

// Kinds of control point.
var Kinds = []string{"cold_room", "freezer", "blast_chiller", "cooking", "hot_holding", "other"}

// Product dispositions after a deviation.
var Dispositions = []string{"released", "reworked", "discarded", "held", "not_applicable"}

// CCP is a critical control point.
type CCP struct {
	ID              int        `json:"id"`
	OrgID           int        `json:"org_id"`
	Name            string     `json:"name"`
	Kind            string     `json:"kind"`
	Hazard          string     `json:"hazard"`
	Location        string     `json:"location"`
	TagID           *int       `json:"tag_id,omitempty"`
	TagAlias        string     `json:"tag_alias,omitempty"`
	Unit            string     `json:"unit"`
	LimitMin        *float64   `json:"limit_min,omitempty"`
	LimitMax        *float64   `json:"limit_max,omitempty"`
	IntervalMinutes int        `json:"interval_minutes"`
	DeviationDelayS int        `json:"deviation_delay_s"`
	Monitoring      string     `json:"monitoring"`
	CorrectivePlan  string     `json:"corrective_plan"`
	Enabled         bool       `json:"enabled"`
	OutSince        *time.Time `json:"out_since,omitempty"`
	CreatedBy       string     `json:"created_by,omitempty"`
}

// Manual reports whether the point is read by hand (no tag).
func (c *CCP) Manual() bool { return c.TagID == nil }

// Verdict of a value against a point's critical limits.
const (
	Within = "within"
	Low    = "below"
	High   = "above"
)

// Evaluate compares a value with the critical limits: a limit is
// respected when the value equals it.
func Evaluate(c *CCP, v float64) string {
	if c.LimitMin != nil && v < *c.LimitMin {
		return Low
	}
	if c.LimitMax != nil && v > *c.LimitMax {
		return High
	}
	return Within
}

// Gap is a span longer than the monitoring frequency without a record.
type Gap struct {
	CCPID   int       `json:"ccp_id"`
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Minutes int       `json:"minutes"`
}

// Gaps finds where a point went unmonitored over [from, to): any stretch
// between two records (or the period's edges) longer than the interval
// plus a tolerance (a tenth of the interval, at least one minute).
func Gaps(ccpID int, records []time.Time, interval time.Duration, from, to time.Time) []Gap {
	if interval <= 0 || !from.Before(to) {
		return nil
	}
	tol := interval / 10
	if tol < time.Minute {
		tol = time.Minute
	}
	ts := make([]time.Time, 0, len(records)+2)
	for _, t := range records {
		if !t.Before(from) && t.Before(to) {
			ts = append(ts, t)
		}
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i].Before(ts[j]) })
	var out []Gap
	prev := from
	check := func(next time.Time) {
		if next.Sub(prev) > interval+tol {
			out = append(out, Gap{CCPID: ccpID, From: prev, To: next, Minutes: int(next.Sub(prev).Minutes())})
		}
		prev = next
	}
	for _, t := range ts {
		check(t)
	}
	check(to)
	return out
}

// Due reports whether a point needs a monitoring record: none yet, or the
// last is an interval old.
func Due(c *CCP, last *time.Time, now time.Time) bool {
	return last == nil || now.Sub(*last) >= time.Duration(c.IntervalMinutes)*time.Minute
}

// DeviationStarts reports whether an excursion that began at outSince has
// lasted long enough to be a deviation.
func DeviationStarts(c *CCP, outSince, now time.Time) bool {
	return now.Sub(outSince) >= time.Duration(c.DeviationDelayS)*time.Second
}
