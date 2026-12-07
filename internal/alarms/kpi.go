package alarms

import (
	"math"
	"sort"
	"strconv"
	"time"
)

// KPIOccurrence is one alarm occurrence as the alarm-system performance
// figures of ISA-18.2 (section 16) see it.
type KPIOccurrence struct {
	EventID     int
	Point       string // PointKey
	TagID       int
	Tag         string
	Message     string
	Priority    int
	Raised      time.Time
	Cleared     *time.Time
	Acked       *time.Time
	Annunciated bool // shown to an operator when raised (not shelved, suppressed or out of service)
	Target      time.Duration
}

// KPIPoint is one alarm point in a list of the report.
type KPIPoint struct {
	Point   string  `json:"point"`
	TagID   int     `json:"tag_id"`
	Tag     string  `json:"tag"`
	Message string  `json:"message"`
	Count   int     `json:"count"`
	Percent float64 `json:"percent,omitempty"`
	// Chattering: the most activations within the chatter window.
	MaxInWindow int `json:"max_in_window,omitempty"`
	// Stale: since when it has been active.
	Since *time.Time `json:"since,omitempty"`
}

// KPIReport is the alarm system's performance over a period.
type KPIReport struct {
	From  time.Time `json:"from"`
	To    time.Time `json:"to"`
	Total int       `json:"total"` // annunciated alarms raised in the period
	// ByPriority: "1".."4".
	ByPriority map[string]int `json:"by_priority"`
	// Rates per operator position (settings.operator_positions).
	AvgPer10Min float64 `json:"avg_per_10min"`
	AvgPerHour  float64 `json:"avg_per_hour"`
	AvgPerDay   float64 `json:"avg_per_day"`
	MaxPer10Min int     `json:"max_per_10min"`
	MaxPerHour  int     `json:"max_per_hour"`
	// Flood: 10-minute intervals (from the start of the period) with more
	// alarms than the flood threshold.
	Intervals          int     `json:"intervals_10min"`
	FloodIntervals     int     `json:"flood_intervals"`
	PercentTimeInFlood float64 `json:"percent_time_in_flood"`
	FloodThreshold     int     `json:"flood_threshold"`
	// The ten most frequent alarms ("bad actors") and their share.
	Top               []KPIPoint `json:"top"`
	TopTenPercent     float64    `json:"top10_percent"`
	Chattering        []KPIPoint `json:"chattering"`
	FleetingCount     int        `json:"fleeting_count"`
	Fleeting          []KPIPoint `json:"fleeting"`
	StaleCount        int        `json:"stale_count"`
	Stale             []KPIPoint `json:"stale"`
	StandingCount     int        `json:"standing_count"` // active now
	ShelvedCount      int        `json:"shelved_count"`
	SuppressedCount   int        `json:"suppressed_count"`
	OutOfServiceCount int        `json:"out_of_service_count"`
	// Mean time to acknowledge / to return to normal, in seconds, over the
	// alarms of the period that were.
	MTTAS *float64 `json:"mtta_s"`
	MTTRS *float64 `json:"mttr_s"`
	// AckedWithinTarget: % of the acknowledged alarms acknowledged within
	// their priority's response time.
	AckedWithinTarget *float64 `json:"acked_within_target_pct"`
	Acked             int      `json:"acked"`
	// The ISA-18.2 references, for whoever reads the figures.
	Targets map[string]float64 `json:"isa_targets"`
}

// ComputeKPI works out the report. occ are the alarms raised in [from, to)
// (others are ignored); open are the alarms active now (for stale and
// standing).
func ComputeKPI(occ, open []KPIOccurrence, from, to, now time.Time, settings *Settings) KPIReport {
	s := DefaultSettings()
	if settings != nil {
		s = *settings
	}
	s.Normalize()
	r := KPIReport{From: from, To: to, ByPriority: map[string]int{"1": 0, "2": 0, "3": 0, "4": 0},
		FloodThreshold: s.FloodThreshold, Top: []KPIPoint{}, Chattering: []KPIPoint{}, Fleeting: []KPIPoint{}, Stale: []KPIPoint{},
		Targets: map[string]float64{
			"acceptable_per_10min": 1, "manageable_per_10min": 2,
			"acceptable_per_hour": 6, "manageable_per_hour": 12,
			"acceptable_per_day": 144, "manageable_per_day": 288,
			"max_percent_time_in_flood": 1, "max_top10_percent": 5,
		}}
	if !to.After(from) {
		return r
	}
	k := &kpiWork{r: &r, s: &s, from: from, byPoint: map[string][]*KPIOccurrence{}, fleeting: map[string]int{}}
	for i := range occ {
		if o := &occ[i]; o.Annunciated && !o.Raised.Before(from) && o.Raised.Before(to) {
			k.in = append(k.in, o)
		}
	}
	sort.SliceStable(k.in, func(i, j int) bool { return k.in[i].Raised.Before(k.in[j].Raised) })
	r.Total = len(k.in)
	k.rates(to.Sub(from))
	k.times()
	k.points()
	k.standing(open, now)
	return r
}

// kpiWork is one computation of ComputeKPI.
type kpiWork struct {
	r        *KPIReport
	s        *Settings
	from     time.Time
	in       []*KPIOccurrence
	byPoint  map[string][]*KPIOccurrence
	order    []string // points by first raised
	fleeting map[string]int
}

// rates: per operator, per interval, floods.
func (k *kpiWork) rates(span time.Duration) {
	r, ops := k.r, float64(k.s.OperatorPositions)
	r.AvgPer10Min = round2(float64(r.Total) / (span.Minutes() / 10) / ops)
	r.AvgPerHour = round2(float64(r.Total) / span.Hours() / ops)
	r.AvgPerDay = round2(float64(r.Total) / (span.Hours() / 24) / ops)
	// Fixed 10-minute and hour intervals from the start of the period.
	const ten = 10 * time.Minute
	r.Intervals = int((span + ten - 1) / ten)
	per10 := make([]int, r.Intervals)
	perHour := make([]int, int((span+time.Hour-1)/time.Hour))
	for _, o := range k.in {
		r.ByPriority[strconv.Itoa(o.Priority)]++
		per10[int(o.Raised.Sub(k.from)/ten)]++
		perHour[int(o.Raised.Sub(k.from)/time.Hour)]++
		if _, seen := k.byPoint[o.Point]; !seen {
			k.order = append(k.order, o.Point)
		}
		k.byPoint[o.Point] = append(k.byPoint[o.Point], o)
	}
	for _, n := range per10 {
		r.MaxPer10Min = maxInt(r.MaxPer10Min, n)
		if n > k.s.FloodThreshold {
			r.FloodIntervals++
		}
	}
	for _, n := range perHour {
		r.MaxPerHour = maxInt(r.MaxPerHour, n)
	}
	if r.Intervals > 0 {
		r.PercentTimeInFlood = round2(100 * float64(r.FloodIntervals) / float64(r.Intervals))
	}
}

func maxInt(a, b int) int {
	if b > a {
		return b
	}
	return a
}

// times: to acknowledge and to return to normal; fleeting alarms.
func (k *kpiWork) times() {
	var ackSum, clearSum float64
	var nClear, inTarget int
	fleetUnder := time.Duration(k.s.FleetingSeconds) * time.Second
	for _, o := range k.in {
		if o.Acked != nil {
			d := o.Acked.Sub(o.Raised)
			ackSum += d.Seconds()
			k.r.Acked++
			if o.Target <= 0 || d <= o.Target {
				inTarget++
			}
		}
		if o.Cleared != nil {
			d := o.Cleared.Sub(o.Raised)
			clearSum += d.Seconds()
			nClear++
			if d < fleetUnder {
				k.r.FleetingCount++
				k.fleeting[o.Point]++
			}
		}
	}
	if k.r.Acked > 0 {
		v := round2(ackSum / float64(k.r.Acked))
		pct := round2(100 * float64(inTarget) / float64(k.r.Acked))
		k.r.MTTAS, k.r.AckedWithinTarget = &v, &pct
	}
	if nClear > 0 {
		v := round2(clearSum / float64(nClear))
		k.r.MTTRS = &v
	}
}

func (k *kpiWork) point(key string, count int) KPIPoint {
	first := k.byPoint[key][0]
	p := KPIPoint{Point: key, TagID: first.TagID, Tag: first.Tag, Message: first.Message, Count: count}
	if k.r.Total > 0 {
		p.Percent = round2(100 * float64(count) / float64(k.r.Total))
	}
	return p
}

// points: the bad actors, the chattering and the fleeting alarms.
func (k *kpiWork) points() {
	r := k.r
	// Bad actors: most frequent first; ties by first raised.
	keys := append([]string(nil), k.order...)
	sort.SliceStable(keys, func(i, j int) bool { return len(k.byPoint[keys[i]]) > len(k.byPoint[keys[j]]) })
	topSum := 0
	for i := 0; i < len(keys) && i < 10; i++ {
		r.Top = append(r.Top, k.point(keys[i], len(k.byPoint[keys[i]])))
		topSum += len(k.byPoint[keys[i]])
	}
	if r.Total > 0 {
		r.TopTenPercent = round2(100 * float64(topSum) / float64(r.Total))
	}
	// Chattering: as many activations as chatter_count within the window.
	win := time.Duration(k.s.ChatterWindowS) * time.Second
	for _, key := range keys {
		list := k.byPoint[key]
		if best := mostWithin(list, win); best >= k.s.ChatterCount {
			p := k.point(key, len(list))
			p.MaxInWindow = best
			r.Chattering = append(r.Chattering, p)
		}
		if n := k.fleeting[key]; n > 0 {
			r.Fleeting = append(r.Fleeting, k.point(key, n))
		}
	}
}

// mostWithin is the most occurrences (sorted by time) within any window.
func mostWithin(list []*KPIOccurrence, win time.Duration) int {
	best, j := 0, 0
	for i := range list {
		for list[i].Raised.Sub(list[j].Raised) > win {
			j++
		}
		best = maxInt(best, i-j+1)
	}
	return best
}

// standing: what is active now, and what of it is stale.
func (k *kpiWork) standing(open []KPIOccurrence, now time.Time) {
	r := k.r
	staleAfter := time.Duration(k.s.StaleHours) * time.Hour
	for i := range open {
		o := &open[i]
		if o.Cleared != nil {
			continue
		}
		r.StandingCount++
		if now.Sub(o.Raised) > staleAfter {
			r.StaleCount++
			since := o.Raised
			r.Stale = append(r.Stale, KPIPoint{Point: o.Point, TagID: o.TagID, Tag: o.Tag, Message: o.Message, Count: 1, Since: &since})
		}
	}
	sort.SliceStable(r.Stale, func(i, j int) bool { return r.Stale[i].Since.Before(*r.Stale[j].Since) })
	if len(r.Stale) > 50 {
		r.Stale = r.Stale[:50]
	}
}

func round2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}
