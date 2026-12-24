package resources

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/energy"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// The figures over a period, from the database: what the customers owe for
// the services, what running by the bookings saved, the KPIs.

// history reads a tag's samples over (from, to], led by the one held at from.
func (st *Store) history(ctx context.Context, tag *int, from, to time.Time) ([]calc.Sample, error) {
	if tag == nil || *tag <= 0 {
		return nil, nil
	}
	return calc.History(ctx, st.DB, *tag, from.UnixMilli(), to.UnixMilli(), 500_000)
}

// price is the organization's price per kWh: the Energia pack's tariff at
// the middle of the period when the pack is on and has one, else the
// setting.
func (st *Store) price(ctx context.Context, org int, s *Settings, from, to time.Time) (float64, string) {
	if modules.Enabled(ctx, st.DB, org, modules.Energy) {
		if p, ok := (&energy.Store{DB: st.DB}).ElectricityPriceAt(ctx, org, 0, from.Add(to.Sub(from)/2)); ok {
			return p.EURPerKWh, "energy"
		}
	}
	return s.PriceKWh, "configured"
}

// ChargesReport is the use of the services over a period and what it costs
// to whom.
type ChargesReport struct {
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
	PriceKWh    float64   `json:"price_kwh"`
	PriceSource string    `json:"price_source"`
	Currency    string    `json:"currency"`
	Services    []Service `json:"services"`
	ByCustomer  []Charge  `json:"by_customer"`
	ByBooking   []Charge  `json:"by_booking"`
	Sessions    []Session `json:"sessions"`
	Total       float64   `json:"total"`
}

// ChargesOver works out the sessions of every resource's services over
// [from, to), attributes them to the bookings and adds up what each
// customer owes.
func (st *Store) ChargesOver(ctx context.Context, org int, from, to time.Time) (*ChargesReport, error) {
	s, err := st.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	services, err := st.ListServices(ctx, org)
	if err != nil {
		return nil, err
	}
	list, err := st.ListResources(ctx, org)
	if err != nil {
		return nil, err
	}
	rep := &ChargesReport{From: from, To: to, Currency: s.Currency, Services: services, ByCustomer: []Charge{}, ByBooking: []Charge{}, Sessions: []Session{}}
	rep.PriceKWh, rep.PriceSource = st.price(ctx, org, &s, from, to)
	for i := range list {
		sessions, err := st.sessions(ctx, org, &list[i], &s, from, to)
		if err != nil {
			return nil, err
		}
		rep.Sessions = append(rep.Sessions, sessions...)
	}
	sort.SliceStable(rep.Sessions, func(i, j int) bool { return rep.Sessions[i].Start.Before(rep.Sessions[j].Start) })
	byCustomer, byBooking := Charges(rep.Sessions, services, rep.PriceKWh)
	rep.ByCustomer, rep.ByBooking = append(rep.ByCustomer, byCustomer...), append(rep.ByBooking, byBooking...)
	for i := range byCustomer {
		rep.Total += byCustomer[i].Total
	}
	rep.Total = r2(rep.Total)
	for i := range rep.Sessions {
		rep.Sessions[i].Hours, rep.Sessions[i].KWh = r3(rep.Sessions[i].Hours), r3(rep.Sessions[i].KWh)
	}
	return rep, nil
}

// sessions is the use of one resource's services over [from, to), each
// session attributed to its booking.
func (st *Store) sessions(ctx context.Context, org int, r *Resource, s *Settings, from, to time.Time) ([]Session, error) {
	var out []Session
	for _, p := range r.Services {
		run, err := st.history(ctx, p.RunTagID, from, to)
		if err != nil {
			return nil, err
		}
		power, err := st.history(ctx, p.PowerTagID, from, to)
		if err != nil {
			return nil, err
		}
		used := Sessions(run, power, from, to)
		for i := range used {
			used[i].Resource, used[i].Service = r.Code, p.Code
		}
		out = append(out, used...)
	}
	if len(out) == 0 {
		return nil, nil
	}
	slack := s.Params(r).Lead
	list, err := st.ListBookings(ctx, org, &BookingFilter{From: from.Add(-slack), To: to.Add(slack), Resource: r.Code})
	if err != nil {
		return nil, err
	}
	return Attribute(out, list, slack), nil
}

// ResourceSavings is a resource's saving over a period.
type ResourceSavings struct {
	Resource string `json:"resource"`
	Savings
	// Basis: "commands" (what it was told, from the first command on) or
	// "plan" (its windows, before any command was sent).
	Basis string `json:"basis"`
}

// SavingsReport is every commanded resource's saving over a period.
type SavingsReport struct {
	From        time.Time         `json:"from"`
	To          time.Time         `json:"to"`
	PriceKWh    float64           `json:"price_kwh"`
	PriceSource string            `json:"price_source"`
	Currency    string            `json:"currency"`
	Resources   []ResourceSavings `json:"resources"`
	Total       Savings           `json:"total"`
}

// SavingsOver works out each commanded resource's saving against its fixed
// schedule over [from, to): from the commands sent, or from the planned
// windows for a resource that has none.
func (st *Store) SavingsOver(ctx context.Context, org int, from, to time.Time) (*SavingsReport, error) {
	s, err := st.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	list, err := st.ListResources(ctx, org)
	if err != nil {
		return nil, err
	}
	rep := &SavingsReport{From: from, To: to, Currency: s.Currency, Resources: []ResourceSavings{}}
	rep.PriceKWh, rep.PriceSource = st.price(ctx, org, &s, from, to)
	t := &rep.Total
	for i := range list {
		r := &list[i]
		if r.CommandTagID == nil {
			continue
		}
		run, err := st.running(ctx, org, r, &s, from, to)
		if err != nil {
			return nil, err
		}
		sv := SavingsOf(run.windows, r.Fixed(), run.from, run.to, s.Location(), r.PowerKW, rep.PriceKWh)
		rep.Resources = append(rep.Resources, ResourceSavings{Resource: r.Code, Savings: sv, Basis: run.basis})
		t.RunHours += sv.RunHours
		t.FixedHours += sv.FixedHours
		t.SavedHours += sv.SavedHours
		t.SavedKWh += sv.SavedKWh
		t.SavedCost += sv.SavedCost
	}
	t.RunHours, t.FixedHours, t.SavedHours, t.SavedKWh, t.SavedCost = r3(t.RunHours), r3(t.FixedHours), r3(t.SavedHours), r3(t.SavedKWh), r2(t.SavedCost)
	if t.FixedHours > 0 {
		t.SavedPct = r2(100 * t.SavedHours / t.FixedHours)
	}
	return rep, nil
}

// run is when a resource ran, over the part of a period that is known.
type run struct {
	windows  []Window
	from, to time.Time
	basis    string
}

// running is when a resource ran over [from, to): from its commands, known
// from the first one until now; before any, as its bookings plan.
func (st *Store) running(ctx context.Context, org int, r *Resource, s *Settings, from, to time.Time) (*run, error) {
	acts, err := st.ListActions(ctx, org, r.ID, from, to)
	if err != nil {
		return nil, err
	}
	var prior string
	err = st.DB.QueryRowContext(ctx, `SELECT action FROM resource_actions WHERE resource_id = $1 AND org_id = $2 AND ok AND at < $3
		ORDER BY at DESC, id DESC LIMIT 1`, r.ID, org, from).Scan(&prior)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var cs []Command
	if prior != "" {
		cs = append(cs, Command{On: prior == ModeOn, At: from})
	}
	for i := range acts {
		if a := &acts[i]; a.OK {
			cs = append(cs, Command{On: a.Action == ModeOn, At: a.At})
		}
	}
	if len(cs) > 0 {
		out := &run{from: cs[0].At, to: to, basis: "commands"}
		if now := time.Now(); now.Before(to) {
			out.to = now
		}
		out.windows = RunWindows(cs, out.to)
		return out, nil
	}
	plan, err := st.Plan(ctx, org, r, s, from, to, time.Now())
	if err != nil {
		return nil, err
	}
	return &run{windows: plan.Windows, from: from, to: to, basis: "plan"}, nil
}

// KPIs are the figures of the resources over a period.
type KPIs struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
	// Bookings and People are of the bookings that start in the period,
	// but the cancelled ones; Cancelled counts those.
	Bookings     int      `json:"bookings"`
	Cancelled    int      `json:"cancelled"`
	People       int      `json:"people"`
	EnergyKWh    *float64 `json:"energy_kwh"`
	EnergySource string   `json:"energy_source"`
	KWhPerPerson *float64 `json:"kwh_per_person"`
	// Utilization is the share of each resource's fixed schedule (the hours
	// it is open) that was booked (%), Availability the share of the time
	// its availability tag was on; each resource and on average.
	Utilization      map[string]float64 `json:"utilization"`
	UtilizationMean  *float64           `json:"utilization_mean"`
	Availability     map[string]float64 `json:"availability"`
	AvailabilityMean *float64           `json:"availability_mean"`
}

// KPIsOver works out the KPIs over [from, to).
func (st *Store) KPIsOver(ctx context.Context, org int, from, to time.Time) (*KPIs, error) {
	s, err := st.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	k := &KPIs{From: from, To: to, Availability: map[string]float64{}, Utilization: map[string]float64{}}
	if err = st.DB.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE NOT cancelled), count(*) FILTER (WHERE cancelled),
		COALESCE(sum(people) FILTER (WHERE NOT cancelled), 0)
		FROM resource_bookings WHERE org_id = $1 AND from_at >= $2 AND from_at < $3`, org, from, to).Scan(&k.Bookings, &k.Cancelled, &k.People); err != nil {
		return nil, err
	}
	if kwh, src, ok := st.energy(ctx, org, &s, from, to); ok {
		k.EnergyKWh, k.EnergySource = &kwh, src
		if k.People > 0 {
			v := r3(kwh / float64(k.People))
			k.KWhPerPerson = &v
		}
	}
	list, err := st.ListResources(ctx, org)
	if err != nil {
		return nil, err
	}
	all, err := st.ListBookings(ctx, org, &BookingFilter{From: from, To: to})
	if err != nil {
		return nil, err
	}
	by := map[string][]Booking{}
	for i := range all {
		by[all[i].Resource] = append(by[all[i].Resource], all[i])
	}
	for i := range list {
		r := &list[i]
		open := r.Fixed().Windows(from, to, s.Location())
		if hours := Overlap(open, from, to); hours > 0 && r.Enabled {
			k.Utilization[r.Code] = r2(100 * Overlap(Intersect(open, Windows(by[r.Code], Params{})), from, to).Hours() / hours.Hours())
		}
		if r.AvailTagID == nil {
			continue
		}
		hist, err := st.history(ctx, r.AvailTagID, from, to)
		if err != nil {
			return nil, err
		}
		if avg, _, ok := calc.WindowAvg(hist, from.UnixMilli(), to.UnixMilli()); ok {
			k.Availability[r.Code] = r2(100 * avg)
		}
	}
	k.UtilizationMean, k.AvailabilityMean = mean(k.Utilization), mean(k.Availability)
	return k, nil
}

func mean(m map[string]float64) *float64 {
	if len(m) == 0 {
		return nil
	}
	var sum float64
	for _, v := range m {
		sum += v
	}
	v := r2(sum / float64(len(m)))
	return &v
}

// energy is the organization's electricity over [from, to): the general
// electricity meters of the Energia pack when it is on and has them (whole
// days), else the configured energy counter tag.
func (st *Store) energy(ctx context.Context, org int, s *Settings, from, to time.Time) (float64, string, bool) {
	if modules.Enabled(ctx, st.DB, org, modules.Energy) {
		if kwh, ok := st.metered(ctx, org, s.Location(), from, to); ok {
			return kwh, "energy", true
		}
	}
	if s.EnergyTagID != nil {
		hist, err := st.history(ctx, s.EnergyTagID, from, to)
		if err == nil {
			if d, _, ok := calc.WindowCounterDelta(hist, from.UnixMilli(), to.UnixMilli(), 0); ok {
				return r3(d), "counter", true
			}
		}
	}
	return 0, "", false
}

// metered is the general electricity meters' energy over the days of
// [from, to).
func (st *Store) metered(ctx context.Context, org int, loc *time.Location, from, to time.Time) (float64, bool) {
	es := &energy.Store{DB: st.DB}
	meters, err := es.ListMeters(ctx, org)
	if err != nil {
		return 0, false
	}
	p := energy.Period{From: from.In(loc).Format("2006-01-02"), To: to.In(loc).Format("2006-01-02")}
	if p.To == p.From {
		p.To = to.In(loc).AddDate(0, 0, 1).Format("2006-01-02")
	}
	amounts, err := es.Amounts(ctx, org, p)
	if err != nil {
		return 0, false
	}
	total, found := 0.0, false
	for i := range meters {
		m := &meters[i]
		if m.Kind != energy.KindGeneral || m.Carrier != energy.Electricity {
			continue
		}
		if a, ok := amounts[m.ID]; ok && a.Days > 0 {
			total += a.KWh
			found = true
		}
	}
	return r3(total), found
}
