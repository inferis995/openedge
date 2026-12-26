package mes

import (
	"sort"
	"time"
)

// Downtime reason categories: a planned stop (changeover, cleaning, a
// break) is left out of the planned production time; an unplanned one is an
// availability loss.
const (
	CategoryPlanned   = "planned"
	CategoryUnplanned = "unplanned"
)

// OEELosses are the loss categories of the OEE loss tree (oee_loss_categories)
// a reason may map to: the Six Big Losses of ISO 22400-2 and the stops nobody
// justified.
var OEELosses = []string{"breakdown", "setup", "minor_stop", "reduced_speed", "startup_defect", "production_defect", "unjustified_stop"}

// ValidOEELoss reports whether code is a loss category ("" maps to none).
func ValidOEELoss(code string) bool {
	if code == "" {
		return true
	}
	for _, c := range OEELosses {
		if c == code {
			return true
		}
	}
	return false
}

// Detector turns a machine's running/stopped observations into downtime
// events. A stop becomes an event once it has lasted MinDuration: shorter
// ones are micro-stops (a performance loss, not downtime). It never touches a
// database: Observe and Tick answer what to record.
type Detector struct {
	MinDuration time.Duration

	running   *bool     // last known state; nil: never observed
	stopAt    time.Time // when the current stop began
	stopState string    // what the machine said when it stopped
	open      bool      // the current stop is recorded as an event
}

// DetectorAction is what the caller records.
type DetectorAction struct {
	// Open: a downtime event starts at At (the stop began then).
	Open bool
	// Close: the open event ends at At.
	Close bool
	At    time.Time
	State string
	// MicroStop: a stop shorter than the minimum, begun at Since, ended.
	MicroStop bool
	Since     time.Time
}

// Restore tells the detector an event is already open (found in the
// database at start-up).
func (d *Detector) Restore(since time.Time) {
	f := false
	d.running = &f
	d.stopAt = since
	d.open = true
}

// Observe feeds a state: running or not, at a time. Unknown states (bad
// quality, no value) must not be fed: they are neither.
func (d *Detector) Observe(running bool, state string, at time.Time) []DetectorAction {
	var out []DetectorAction
	if d.running != nil && *d.running == running {
		if !running {
			out = append(out, d.Tick(at)...)
		}
		return out
	}
	was := d.running
	r := running
	d.running = &r
	if !running {
		d.stopAt, d.stopState, d.open = at, state, false
		if d.MinDuration <= 0 {
			d.open = true
			out = append(out, DetectorAction{Open: true, At: at, State: state})
		}
		return out
	}
	if was == nil {
		return out // the first observation: running, nothing to close
	}
	if d.open {
		d.open = false
		return append(out, DetectorAction{Close: true, At: at})
	}
	return append(out, DetectorAction{MicroStop: true, Since: d.stopAt, At: at})
}

// Tick opens the event of a stop that reached the minimum duration by now.
func (d *Detector) Tick(now time.Time) []DetectorAction {
	if d.running == nil || *d.running || d.open {
		return nil
	}
	if now.Sub(d.stopAt) >= d.MinDuration {
		d.open = true
		return []DetectorAction{{Open: true, At: d.stopAt, State: d.stopState}}
	}
	return nil
}

// Running reports the last known state.
func (d *Detector) Running() (bool, bool) {
	if d.running == nil {
		return false, false
	}
	return *d.running, true
}

// Stop is one downtime event as the analyses read it.
type Stop struct {
	AssetID  int
	ShiftID  int
	ReasonID int // 0: not justified
	Reason   string
	Category string // planned | unplanned ("" when not justified: unplanned)
	Start    time.Time
	End      time.Time
}

// Seconds is the stop's duration.
func (s *Stop) Seconds() float64 { return s.End.Sub(s.Start).Seconds() }

// ParetoBar is one bar of a Pareto: a key with its total and the running
// share.
type ParetoBar struct {
	Key        string  `json:"key"`
	Label      string  `json:"label"`
	Count      int     `json:"count"`
	Seconds    float64 `json:"seconds"`
	Share      float64 `json:"share"`      // % of the total
	Cumulative float64 `json:"cumulative"` // % up to and including this bar
}

// Pareto groups stops by key (and label), sorted by duration descending
// (count, then key, break ties), with the cumulative share.
func Pareto(stops []Stop, key func(*Stop) (string, string)) []ParetoBar {
	by := map[string]*ParetoBar{}
	var total float64
	for i := range stops {
		s := &stops[i]
		k, label := key(s)
		b := by[k]
		if b == nil {
			b = &ParetoBar{Key: k, Label: label}
			by[k] = b
		}
		b.Count++
		b.Seconds += s.Seconds()
		total += s.Seconds()
	}
	return rankBars(by, total)
}

// rankBars orders the bars of a Pareto, longest first, with their shares of
// total and the cumulative curve.
func rankBars(by map[string]*ParetoBar, total float64) []ParetoBar {
	out := make([]ParetoBar, 0, len(by))
	for _, b := range by {
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Seconds != out[j].Seconds {
			return out[i].Seconds > out[j].Seconds
		}
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Key < out[j].Key
	})
	var cum float64
	for i := range out {
		if total > 0 {
			out[i].Share = 100 * out[i].Seconds / total
		}
		cum += out[i].Share
		out[i].Cumulative = cum
	}
	return out
}

// Reliability is MTBF and MTTR over a period.
type Reliability struct {
	Failures      int     `json:"failures"`
	UptimeSeconds float64 `json:"uptime_seconds"`
	RepairSeconds float64 `json:"repair_seconds"`
	MTBFSeconds   float64 `json:"mtbf_seconds"`
	MTTRSeconds   float64 `json:"mttr_seconds"`
}

// ComputeReliability: failures are the unplanned stops (justified as
// unplanned, or not justified); MTTR their mean duration; MTBF the planned
// time less every stop, over the failures.
func ComputeReliability(stops []Stop, plannedSeconds float64) Reliability {
	r := Reliability{}
	var down float64
	for i := range stops {
		s := &stops[i]
		d := s.Seconds()
		down += d
		if s.Category != CategoryPlanned {
			r.Failures++
			r.RepairSeconds += d
		}
	}
	r.UptimeSeconds = plannedSeconds - down
	if r.UptimeSeconds < 0 {
		r.UptimeSeconds = 0
	}
	if r.Failures > 0 {
		r.MTBFSeconds = r.UptimeSeconds / float64(r.Failures)
		r.MTTRSeconds = r.RepairSeconds / float64(r.Failures)
	}
	return r
}
