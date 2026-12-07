package cmms

import (
	"math"
	"sort"
	"time"
)

// Reliability over a period, per asset, from the corrective work orders
// completed in it:
//
//	MTTR = mean of (completed − started) over the repairs
//	MTBF = (period − total repair time) / number of failures
//
// A repair not started by the app counts from when the work order was
// opened. An asset without failures has no MTBF (it is not infinite: the
// period is too short to say) and no MTTR.

// Repair is one corrective work order's repair.
type Repair struct {
	AssetID   int
	Asset     string
	Opened    time.Time
	Started   *time.Time
	Completed time.Time
}

// Reliability is an asset's figures.
type Reliability struct {
	AssetID     int      `json:"asset_id"`
	Asset       string   `json:"asset"`
	Failures    int      `json:"failures"`
	RepairHours float64  `json:"repair_hours"`
	MTTRHours   *float64 `json:"mttr_hours"`
	MTBFHours   *float64 `json:"mtbf_hours"`
	// Availability is (period − repair) / period, %.
	Availability float64 `json:"availability"`
}

// ReliabilityOf works out each asset's figures over [from, to). Repairs are
// clipped to the period.
func ReliabilityOf(repairs []Repair, from, to time.Time) []Reliability {
	period := to.Sub(from).Hours()
	by := map[int]*Reliability{}
	for _, r := range repairs {
		if !r.Completed.After(from) || !r.Completed.Before(to) {
			continue
		}
		start := r.Opened
		if r.Started != nil {
			start = *r.Started
		}
		if start.Before(from) {
			start = from
		}
		h := 0.0
		if r.Completed.After(start) {
			h = r.Completed.Sub(start).Hours()
		}
		x := by[r.AssetID]
		if x == nil {
			x = &Reliability{AssetID: r.AssetID, Asset: r.Asset}
			by[r.AssetID] = x
		}
		x.Failures++
		x.RepairHours += h
	}
	out := make([]Reliability, 0, len(by))
	for _, x := range by {
		mttr := round(x.RepairHours/float64(x.Failures), 3)
		mtbf := round(math.Max(0, period-x.RepairHours)/float64(x.Failures), 3)
		x.MTTRHours, x.MTBFHours = &mttr, &mtbf
		x.RepairHours = round(x.RepairHours, 3)
		if period > 0 {
			x.Availability = round(100*math.Max(0, period-x.RepairHours)/period, 2)
		}
		out = append(out, *x)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Failures != out[j].Failures {
			return out[i].Failures > out[j].Failures
		}
		return out[i].Asset < out[j].Asset
	})
	return out
}

func round(v float64, dec int) float64 {
	p := math.Pow(10, float64(dec))
	return math.Round(v*p) / p
}

// BacklogItem is one active work order for the backlog.
type BacklogItem struct {
	Status   string
	Priority string
	Created  time.Time
	Due      *time.Time
}

// Backlog is the work waiting.
type Backlog struct {
	Open       int            `json:"open"`
	Overdue    int            `json:"overdue"`
	ByPriority map[string]int `json:"by_priority"`
	ByStatus   map[string]int `json:"by_status"`
	// AgeDays is the mean age of the active work orders.
	AgeDays float64 `json:"age_days"`
}

// BacklogOf counts the active work orders at now.
func BacklogOf(items []BacklogItem, now time.Time) Backlog {
	b := Backlog{ByPriority: map[string]int{}, ByStatus: map[string]int{}}
	var age float64
	for _, it := range items {
		if !Active(it.Status) {
			continue
		}
		b.Open++
		b.ByPriority[it.Priority]++
		b.ByStatus[it.Status]++
		if it.Due != nil && it.Due.Before(now) {
			b.Overdue++
		}
		age += now.Sub(it.Created).Hours() / 24
	}
	if b.Open > 0 {
		b.AgeDays = round(age/float64(b.Open), 2)
	}
	return b
}
