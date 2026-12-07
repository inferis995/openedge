package airport

import (
	"sort"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
)

// Ground support equipment at a gate: the preconditioned air unit (PCA) and
// the 400 Hz ground power unit (GPU). From their running and power tags the
// sessions of use, each attributed to the flight that was at the gate, and
// the chargeback of energy and time to the airlines.

// Kinds of ground equipment.
const (
	KindPCA = "pca"
	KindGPU = "gpu"
)

// Session is a stretch of time a unit ran.
type Session struct {
	Gate     string    `json:"gate"`
	Kind     string    `json:"kind"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Hours    float64   `json:"hours"`
	KWh      float64   `json:"kwh"`
	FlightID int64     `json:"flight_id,omitempty"`
	Flight   string    `json:"flight,omitempty"`
	Airline  string    `json:"airline,omitempty"`
}

// RunThresholdKW is the power above which a unit without a running tag
// counts as running.
const RunThresholdKW = 0.5

// Sessions finds when a unit ran over [from, to): from its running tag
// (on above 0.5, sample and hold), or from its power above RunThresholdKW
// when it has none. The energy of a session is the integral of its power
// (kW → kWh); without a power tag a session has hours only.
func Sessions(run, power []calc.Sample, from, to time.Time) []Session {
	src, thr := run, 0.5
	if len(src) == 0 {
		src, thr = power, RunThresholdKW
	}
	f, t := from.UnixMilli(), to.UnixMilli()
	var out []Session
	var start int64 = -1
	for i, s := range src {
		on := s.Q == calc.Good && s.V > thr
		at := s.Ts
		if at < f {
			at = f
		}
		if at >= t {
			break
		}
		if i+1 < len(src) && src[i+1].Ts <= f {
			continue // superseded before the period
		}
		switch {
		case on && start < 0:
			start = at
		case !on && start >= 0:
			out = append(out, session(start, at, power))
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, session(start, t, power))
	}
	return out
}

func session(a, b int64, power []calc.Sample) Session {
	s := Session{Start: time.UnixMilli(a).UTC(), End: time.UnixMilli(b).UTC()}
	// Exact here: the bills round once, at the end.
	s.Hours = float64(b-a) / 3_600_000
	if len(power) > 0 {
		if kwh, _, ok := calc.WindowIntegral(slice(power, a, b), a, b); ok {
			s.KWh = kwh
		}
	}
	return s
}

// slice is the part of a sorted series a window over (a, b] reads.
func slice(s []calc.Sample, a, b int64) []calc.Sample {
	i := sort.Search(len(s), func(i int) bool { return s[i].Ts > a })
	if i > 0 {
		i--
	}
	j := sort.Search(len(s), func(j int) bool { return s[j].Ts > b })
	return s[i:j]
}

// Turn is the time an aircraft spends at a gate: an arrival and the
// departure that follows it, or a lone arrival or departure.
type Turn struct {
	Start     time.Time
	End       time.Time
	Arrival   *Flight
	Departure *Flight
}

// Airline is the airline that pays for the turn: the departure's, else the
// arrival's.
func (t *Turn) Airline() string {
	if t.Departure != nil && t.Departure.Airline != "" {
		return t.Departure.Airline
	}
	if t.Arrival != nil {
		return t.Arrival.Airline
	}
	return ""
}

// Flight is the flight a session is charged to: the departure's, else
// the arrival's.
func (t *Turn) Flight() *Flight {
	if t.Departure != nil {
		return t.Departure
	}
	return t.Arrival
}

// maxTurn is the longest an arrival and a departure are taken for one
// aircraft's stay.
const maxTurn = 16 * time.Hour

// Turns pairs a gate's flights into turns: an arrival with the next
// departure at the gate when no other arrival comes between and it leaves
// within maxTurn. A lone arrival occupies the gate for its dwell, a lone
// departure from boarding (Params).
func Turns(flights []Flight, p Params) []Turn {
	fs := make([]Flight, 0, len(flights))
	for i := range flights {
		if !flights[i].Cancelled() {
			fs = append(fs, flights[i])
		}
	}
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].Best().Before(fs[j].Best()) })
	var out []Turn
	for i := 0; i < len(fs); i++ {
		f := &fs[i]
		if f.Direction == Arrival && i+1 < len(fs) && fs[i+1].Direction == Departure &&
			fs[i+1].Best().Sub(f.Best()) <= maxTurn {
			d := &fs[i+1]
			out = append(out, Turn{Start: f.Best(), End: d.Best(), Arrival: f, Departure: d})
			i++
			continue
		}
		a, b := Occupied(f, p)
		t := Turn{Start: a, End: b}
		if f.Direction == Arrival {
			t.Arrival = f
		} else {
			t.Departure = f
		}
		out = append(out, t)
	}
	return out
}

// Attribute charges each session to the turn it overlaps most (within
// slack before and after the turn: a PCA is often connected a little
// before on-block and kept a little after). A session no turn overlaps is
// left unattributed.
func Attribute(sessions []Session, turns []Turn, slack time.Duration) []Session {
	out := make([]Session, len(sessions))
	for i := range sessions {
		s := sessions[i]
		best, bestD := -1, time.Duration(0)
		for j := range turns {
			a, b := turns[j].Start.Add(-slack), turns[j].End.Add(slack)
			if s.Start.After(a) {
				a = s.Start
			}
			if s.End.Before(b) {
				b = s.End
			}
			if d := b.Sub(a); d > bestD {
				best, bestD = j, d
			}
		}
		if best >= 0 {
			f := turns[best].Flight()
			s.FlightID, s.Flight, s.Airline = f.ID, f.Flight, turns[best].Airline()
		}
		out[i] = s
	}
	return out
}

// Rates price the use of ground equipment.
type Rates struct {
	EURPerKWh  float64 `json:"eur_kwh"`
	PCAPerHour float64 `json:"pca_per_hour"`
	GPUPerHour float64 `json:"gpu_per_hour"`
	Currency   string  `json:"currency"`
}

// Charge is an airline's (or a flight's) bill.
type Charge struct {
	Airline    string  `json:"airline"`
	Flight     string  `json:"flight,omitempty"`
	FlightID   int64   `json:"flight_id,omitempty"`
	Sessions   int     `json:"sessions"`
	PCAHours   float64 `json:"pca_hours"`
	PCAKWh     float64 `json:"pca_kwh"`
	GPUHours   float64 `json:"gpu_hours"`
	GPUKWh     float64 `json:"gpu_kwh"`
	EnergyCost float64 `json:"energy_cost"`
	TimeCost   float64 `json:"time_cost"`
	Total      float64 `json:"total"`
}

func (c *Charge) add(s *Session, r Rates) {
	c.Sessions++
	if s.Kind == KindPCA {
		c.PCAHours += s.Hours
		c.PCAKWh += s.KWh
		c.TimeCost += s.Hours * r.PCAPerHour
	} else {
		c.GPUHours += s.Hours
		c.GPUKWh += s.KWh
		c.TimeCost += s.Hours * r.GPUPerHour
	}
	c.EnergyCost += s.KWh * r.EURPerKWh
}

func (c *Charge) round() {
	c.PCAHours, c.PCAKWh, c.GPUHours, c.GPUKWh = r3(c.PCAHours), r3(c.PCAKWh), r3(c.GPUHours), r3(c.GPUKWh)
	c.EnergyCost, c.TimeCost = r2(c.EnergyCost), r2(c.TimeCost)
	c.Total = r2(c.EnergyCost + c.TimeCost)
}

// Chargeback adds the sessions up per airline and per flight. The
// unattributed sessions come under airline "".
func Chargeback(sessions []Session, r Rates) (byAirline, byFlight []Charge) {
	al := map[string]*Charge{}
	fl := map[int64]*Charge{}
	for i := range sessions {
		s := &sessions[i]
		a := al[s.Airline]
		if a == nil {
			a = &Charge{Airline: s.Airline}
			al[s.Airline] = a
		}
		a.add(s, r)
		if s.FlightID != 0 {
			f := fl[s.FlightID]
			if f == nil {
				f = &Charge{Airline: s.Airline, Flight: s.Flight, FlightID: s.FlightID}
				fl[s.FlightID] = f
			}
			f.add(s, r)
		}
	}
	for _, c := range al {
		c.round()
		byAirline = append(byAirline, *c)
	}
	for _, c := range fl {
		c.round()
		byFlight = append(byFlight, *c)
	}
	sort.Slice(byAirline, func(i, j int) bool {
		if byAirline[i].Total != byAirline[j].Total {
			return byAirline[i].Total > byAirline[j].Total
		}
		return byAirline[i].Airline < byAirline[j].Airline
	})
	sort.Slice(byFlight, func(i, j int) bool { return byFlight[i].Flight < byFlight[j].Flight })
	return byAirline, byFlight
}
