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
	// RunThresholdKW is the power above which it counts as running at a
	// resource that has no running tag for it.
	RunThresholdKW float64 `json:"run_threshold_kw"`
}

// DefaultRunThresholdKW is a service's threshold unless it is given one.
const DefaultRunThresholdKW = 0.5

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

// Sessions finds when a service ran over [from, to): from its running tag
// (on above 0.5, sample and hold), or from its power above threshold when it
// has none. The energy of a session is the integral of its power (kW → kWh);
// without a power tag a session has hours only.
func Sessions(run, power []calc.Sample, threshold float64, from, to time.Time) []Session {
	src, thr := run, 0.5
	if len(src) == 0 {
		src, thr = power, threshold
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
			out = append(out, session(time.UnixMilli(start), time.UnixMilli(at), power))
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, session(time.UnixMilli(start), time.UnixMilli(t), power))
	}
	return out
}

func session(from, to time.Time, power []calc.Sample) Session {
	s := Session{Start: from.UTC(), End: to.UTC()}
	// Exact here: the bills round once, at the end.
	s.Hours = to.Sub(from).Hours()
	if len(power) > 0 {
		a, b := from.UnixMilli(), to.UnixMilli()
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

// share is a stretch of time in which a booking pays for the services.
type share struct {
	from, to time.Time
	booking  *Booking
}

// shares says who pays when, from one resource's bookings: each from its
// start to its end (of bookings that overlap, the one that started first),
// and up to slack before and after (a service is often switched on a little
// before the booking and off a little after). A gap shorter than both slacks
// is split halfway. In time order, without overlaps.
func shares(bookings []Booking, slack time.Duration) []share {
	var list []*Booking
	for i := range bookings {
		if b := &bookings[i]; !b.Cancelled && b.To.After(b.From) {
			list = append(list, b)
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].From.Before(list[j].From) })
	var out []share
	for _, b := range list {
		from := b.From
		if n := len(out); n > 0 && out[n-1].to.After(from) {
			from = out[n-1].to
		}
		if b.To.After(from) {
			out = append(out, share{from: from, to: b.To, booking: b})
		}
	}
	for i := range out {
		if i == 0 {
			out[i].from = out[i].from.Add(-slack)
		}
		if i == len(out)-1 {
			out[i].to = out[i].to.Add(slack)
			break
		}
		if gap := out[i+1].from.Sub(out[i].to); gap > 0 {
			near := min(slack, gap/2)
			out[i].to, out[i+1].from = out[i].to.Add(near), out[i+1].from.Add(-near)
		}
	}
	return out
}

// Attribute cuts one service's sessions at the edges of its resource's
// bookings and charges each piece to the booking that had the resource
// (shares); what nobody had stays unattributed. The energy of each piece is
// its own part of the power series.
func Attribute(sessions []Session, power []calc.Sample, bookings []Booking, slack time.Duration) []Session {
	return attribute(sessions, power, shares(bookings, slack))
}

func attribute(sessions []Session, power []calc.Sample, by []share) []Session {
	var out []Session
	add := func(s *Session, from, to time.Time, b *Booking) {
		if !to.After(from) {
			return
		}
		p := session(from, to, power)
		p.Resource, p.Service = s.Resource, s.Service
		if b != nil {
			p.BookingID, p.Booking, p.Customer = b.ID, b.Label(), b.Customer
		}
		out = append(out, p)
	}
	for i := range sessions {
		s := &sessions[i]
		at := s.Start
		next := sort.Search(len(by), func(j int) bool { return by[j].to.After(at) })
		for _, h := range by[next:] {
			if !h.from.Before(s.End) {
				break
			}
			if h.from.After(at) {
				add(s, at, h.from, nil)
				at = h.from
			}
			end := h.to
			if end.After(s.End) {
				end = s.End
			}
			add(s, at, end, h.booking)
			at = end
		}
		add(s, at, s.End, nil)
	}
	return out
}

// join puts back together the pieces of a session read a stretch of time at
// a time: one that starts when the one before ends, of the same booking.
func join(pieces []Session) []Session {
	var out []Session
	for i := range pieces {
		p := &pieces[i]
		if n := len(out); n > 0 && out[n-1].End.Equal(p.Start) && out[n-1].BookingID == p.BookingID {
			out[n-1].End = p.End
			out[n-1].Hours += p.Hours
			out[n-1].KWh += p.KWh
			continue
		}
		out = append(out, *p)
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
// booking had come under customer "", last, and in place of the booking by
// their resource. Money is rounded once, on each
// line of a booking, so the bookings add up to the customers.
func Charges(sessions []Session, services []Service, price float64) (byCustomer, byBooking []Charge) {
	rate, order := map[string]*Service{}, map[string]int{}
	for i := range services {
		rate[services[i].Code], order[services[i].Code] = &services[i], i
	}
	type key struct {
		booking  int64
		resource string // of use without a booking
	}
	bookings := map[key]*Charge{}
	var keys []key // in the order of the sessions
	for i := range sessions {
		s := &sessions[i]
		k := key{booking: s.BookingID}
		if k.booking == 0 {
			k.resource = s.Resource
		}
		b := bookings[k]
		if b == nil {
			b = &Charge{Customer: s.Customer, BookingID: s.BookingID, Booking: s.Booking, Resource: s.Resource, Lines: []ChargeLine{}}
			bookings[k] = b
			keys = append(keys, k)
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
	for _, k := range keys {
		b := bookings[k]
		b.close(order)
		c := customers[b.Customer]
		if c == nil {
			c = &Charge{Customer: b.Customer, Lines: []ChargeLine{}}
			customers[b.Customer] = c
		}
		for i := range b.Lines {
			c.line(b.Lines[i].Service, b.Lines[i].Name).add(&b.Lines[i].Usage)
		}
		byBooking = append(byBooking, *b)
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
