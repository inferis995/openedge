package resources

import (
	"sort"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
)

// The metered services of a resource — power, conditioned air, water, a
// machine, whatever the organization calls them. From a service's running
// and power tags the sessions of use, each attributed to the booking that
// had the resource, and what each customer owes for time and energy.

// Service is something a resource offers and the platform meters.
type Service struct {
	ID   int    `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
	// RatePerHour is charged for the time it runs.
	RatePerHour float64 `json:"rate_per_hour"`
	// PriceKWh is charged for its energy; nil: the organization's price.
	PriceKWh *float64 `json:"price_kwh"`
}

// Session is a stretch of time a service ran at a resource.
type Session struct {
	Resource  string    `json:"resource"`
	Service   string    `json:"service"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Hours     float64   `json:"hours"`
	KWh       float64   `json:"kwh"`
	BookingID int64     `json:"booking_id,omitempty"`
	Booking   string    `json:"booking,omitempty"`
	Customer  string    `json:"customer,omitempty"`
}

// RunThresholdKW is the power above which a service without a running tag
// counts as running.
const RunThresholdKW = 0.5

// Sessions finds when a service ran over [from, to): from its running tag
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

// Attribute charges each session to the booking of its resource it overlaps
// most, within slack before and after (a service is often switched on a
// little before the booking and off a little after). A session no booking
// overlaps stays unattributed. The bookings are one resource's.
func Attribute(sessions []Session, bookings []Booking, slack time.Duration) []Session {
	out := make([]Session, len(sessions))
	for i := range sessions {
		s := sessions[i]
		best, bestD := -1, time.Duration(0)
		for j := range bookings {
			if bookings[j].Cancelled {
				continue
			}
			a, b := bookings[j].From.Add(-slack), bookings[j].To.Add(slack)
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
			b := &bookings[best]
			s.BookingID, s.Booking, s.Customer = b.ID, b.Label(), b.Customer
		}
		out[i] = s
	}
	return out
}

// Label is what to call the booking: its title, else its identifier.
func (b *Booking) Label() string {
	if b.Title != "" {
		return b.Title
	}
	return b.ExternalID
}

// Usage is how much was used and what it costs.
type Usage struct {
	Sessions   int     `json:"sessions"`
	Hours      float64 `json:"hours"`
	KWh        float64 `json:"kwh"`
	EnergyCost float64 `json:"energy_cost"`
	TimeCost   float64 `json:"time_cost"`
	Total      float64 `json:"total"`
}

func (u *Usage) add(o *Usage) {
	u.Sessions += o.Sessions
	u.Hours += o.Hours
	u.KWh += o.KWh
	u.EnergyCost += o.EnergyCost
	u.TimeCost += o.TimeCost
}

func (u *Usage) round() {
	u.Hours, u.KWh, u.EnergyCost, u.TimeCost = r3(u.Hours), r3(u.KWh), r2(u.EnergyCost), r2(u.TimeCost)
	u.Total = r2(u.EnergyCost + u.TimeCost)
}

// ChargeLine is the use of one service.
type ChargeLine struct {
	Service string `json:"service"`
	Name    string `json:"name"`
	Usage
}

// Charge is what a customer (or a booking) owes: the sum of its lines, one
// for each service used.
type Charge struct {
	Customer  string       `json:"customer"`
	BookingID int64        `json:"booking_id,omitempty"`
	Booking   string       `json:"booking,omitempty"`
	Resource  string       `json:"resource,omitempty"`
	Lines     []ChargeLine `json:"lines"`
	Usage
}

func (c *Charge) line(service, name string) *ChargeLine {
	for i := range c.Lines {
		if c.Lines[i].Service == service {
			return &c.Lines[i]
		}
	}
	c.Lines = append(c.Lines, ChargeLine{Service: service, Name: name})
	return &c.Lines[len(c.Lines)-1]
}

// close adds the lines up, in the order of the services.
func (c *Charge) close(order map[string]int) {
	sort.SliceStable(c.Lines, func(i, j int) bool { return order[c.Lines[i].Service] < order[c.Lines[j].Service] })
	for i := range c.Lines {
		c.Lines[i].round()
		c.add(&c.Lines[i].Usage)
	}
	c.round()
}

// Charges adds the sessions up per customer and per booking, each service at
// its rates (price: the organization's price per kWh). The sessions no
// booking had come under customer "", last. Money is rounded once, on each
// line of a booking, so the bookings add up to the customers.
func Charges(sessions []Session, services []Service, price float64) (byCustomer, byBooking []Charge) {
	rate, order := map[string]*Service{}, map[string]int{}
	for i := range services {
		rate[services[i].Code], order[services[i].Code] = &services[i], i
	}
	bookings := map[int64]*Charge{}
	var ids []int64
	for i := range sessions {
		s := &sessions[i]
		b := bookings[s.BookingID]
		if b == nil {
			b = &Charge{Customer: s.Customer, BookingID: s.BookingID, Booking: s.Booking, Resource: s.Resource, Lines: []ChargeLine{}}
			bookings[s.BookingID] = b
			ids = append(ids, s.BookingID) // in the order of the sessions
		}
		one := Usage{Sessions: 1, Hours: s.Hours, KWh: s.KWh}
		name, p := s.Service, price
		if sv := rate[s.Service]; sv != nil {
			if sv.Name != "" {
				name = sv.Name
			}
			if sv.PriceKWh != nil {
				p = *sv.PriceKWh
			}
			one.TimeCost = s.Hours * sv.RatePerHour
		}
		one.EnergyCost = s.KWh * p
		b.line(s.Service, name).add(&one)
	}
	customers := map[string]*Charge{}
	for _, id := range ids {
		b := bookings[id]
		b.close(order)
		c := customers[b.Customer]
		if c == nil {
			c = &Charge{Customer: b.Customer, Lines: []ChargeLine{}}
			customers[b.Customer] = c
		}
		for i := range b.Lines {
			c.line(b.Lines[i].Service, b.Lines[i].Name).add(&b.Lines[i].Usage)
		}
		if id != 0 {
			byBooking = append(byBooking, *b)
		}
	}
	for _, c := range customers {
		c.close(order)
		byCustomer = append(byCustomer, *c)
	}
	sort.Slice(byCustomer, func(i, j int) bool {
		a, b := &byCustomer[i], &byCustomer[j]
		if (a.Customer == "") != (b.Customer == "") {
			return b.Customer == ""
		}
		if a.Total != b.Total {
			return a.Total > b.Total
		}
		return a.Customer < b.Customer
	})
	return byCustomer, byBooking
}
