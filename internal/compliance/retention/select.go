// Package retention keeps data as long as an organization's policies say,
// and no longer, unless a legal hold keeps it (docs/modules/COMPLIANCE.md): before
// anything is deleted it is exported to a signed archive with a manifest of
// checksums. It also proves, day by day, that the stored history has not
// changed since (integrity proofs).
package retention

import (
	"sort"
	"time"
)

// Data classes a policy covers.
const (
	ClassHistory = "history"
	ClassAudit   = "audit"
	ClassReports = "reports"
	ClassAll     = "all" // a hold on every class
)

// Interval is a span of time, From inclusive, To exclusive; a zero From
// reaches back to the beginning, a zero To to the end.
type Interval struct {
	From time.Time `json:"from,omitempty"`
	To   time.Time `json:"to,omitempty"`
}

func (iv Interval) empty() bool {
	return !iv.From.IsZero() && !iv.To.IsZero() && !iv.From.Before(iv.To)
}

// Contains reports whether t is in the interval.
func (iv Interval) Contains(t time.Time) bool {
	return (iv.From.IsZero() || !t.Before(iv.From)) && (iv.To.IsZero() || t.Before(iv.To))
}

// Hold is a legal hold: data of a class (and, for history, of some tags)
// in a span of time that no policy may delete while it is active.
type Hold struct {
	ID         int        `json:"id"`
	Name       string     `json:"name"`
	DataClass  string     `json:"data_class"`
	TagIDs     []int      `json:"tag_ids"`
	From       *time.Time `json:"from,omitempty"`
	To         *time.Time `json:"to,omitempty"`
	Reason     string     `json:"reason,omitempty"`
	CreatedBy  string     `json:"created_by,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ReleasedAt *time.Time `json:"released_at,omitempty"`
	ReleasedBy string     `json:"released_by,omitempty"`
}

// Active reports whether the hold still holds.
func (h *Hold) Active() bool { return h.ReleasedAt == nil }

// Covers reports whether the hold applies to a class and a tag (0: the
// class has no tags).
func (h *Hold) Covers(class string, tagID int) bool {
	if !h.Active() || (h.DataClass != class && h.DataClass != ClassAll) {
		return false
	}
	if class != ClassHistory || len(h.TagIDs) == 0 || tagID == 0 {
		return true
	}
	for _, t := range h.TagIDs {
		if t == tagID {
			return true
		}
	}
	return false
}

func (h *Hold) interval() Interval {
	var iv Interval
	if h.From != nil {
		iv.From = *h.From
	}
	if h.To != nil {
		iv.To = *h.To
	}
	return iv
}

// Cutoff is the moment before which a policy of retainDays deletes.
func Cutoff(now time.Time, retainDays int) time.Time {
	return now.AddDate(0, 0, -retainDays)
}

// PurgeIntervals is what may be deleted for one tag (0 for a class
// without tags): everything before the cutoff, minus what an active hold
// covers. The intervals are disjoint and in order.
func PurgeIntervals(class string, tagID int, cutoff time.Time, holds []Hold) []Interval {
	out := []Interval{{To: cutoff}}
	var held []Interval
	for i := range holds {
		if holds[i].Covers(class, tagID) {
			held = append(held, holds[i].interval())
		}
	}
	sort.Slice(held, func(i, j int) bool { return held[i].From.Before(held[j].From) })
	for _, h := range held {
		var next []Interval
		for _, iv := range out {
			next = append(next, subtract(iv, h)...)
		}
		out = next
	}
	return out
}

// subtract removes h from iv: nothing, one or two pieces are left.
func subtract(iv, h Interval) []Interval {
	// No overlap: h ends before iv starts, or starts after iv ends.
	if (!h.To.IsZero() && !iv.From.IsZero() && !h.To.After(iv.From)) ||
		(!h.From.IsZero() && !iv.To.IsZero() && !h.From.Before(iv.To)) {
		return []Interval{iv}
	}
	var out []Interval
	if !h.From.IsZero() && (iv.From.IsZero() || h.From.After(iv.From)) {
		if left := (Interval{From: iv.From, To: h.From}); !left.empty() {
			out = append(out, left)
		}
	}
	if !h.To.IsZero() && (iv.To.IsZero() || h.To.Before(iv.To)) {
		if right := (Interval{From: h.To, To: iv.To}); !right.empty() {
			out = append(out, right)
		}
	}
	return out
}

// Selectable reports whether a record at t may be deleted.
func Selectable(t time.Time, intervals []Interval) bool {
	for _, iv := range intervals {
		if iv.Contains(t) {
			return true
		}
	}
	return false
}

// AuditPrefix is how much of a chain a policy may purge: records are
// purged as a prefix (the chain must stay verifiable from its first
// remaining record), so it ends before the first record that is new
// enough or held. times are the records' times in sequence order from
// the first remaining one (firstSeq), the head left out: it is never
// purged. It returns the last sequence number to purge (firstSeq-1: none).
func AuditPrefix(firstSeq int64, times []time.Time, intervals []Interval) int64 {
	through := firstSeq - 1
	for i, t := range times {
		if !Selectable(t, intervals) {
			break
		}
		through = firstSeq + int64(i)
	}
	return through
}
