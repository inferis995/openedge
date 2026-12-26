package resources

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/energy"
	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The figures over a period, from the database: what the customers owe for
// the services, what running by the bookings saved, the KPIs.

// maxSamples is the most samples of a tag read at once, stretch the longest
// time: a tag stored every second has fewer in it, so that its samples are
// read once.
var maxSamples = 500_000

const stretch = 5 * 24 * time.Hour

// stretches reads the tags' samples over (from, to] and gives them to fn a
// stretch at a time, in order, each tag's led by the one held at the start;
// what a tag never had (or a tag not given) is empty.
func (st *Store) stretches(ctx context.Context, tags []*int, from, to time.Time, fn func(samples [][]calc.Sample, from, to time.Time)) error {
	for ; to.Sub(from) > stretch; from = from.Add(stretch) {
		if err := st.read(ctx, tags, from, from.Add(stretch), fn); err != nil {
			return err
		}
	}
	return st.read(ctx, tags, from, to, fn)
}

// read is one stretch, by halves when it has more samples than are read at
// once.
func (st *Store) read(ctx context.Context, tags []*int, from, to time.Time, fn func(samples [][]calc.Sample, from, to time.Time)) error {
	samples := make([][]calc.Sample, len(tags))
	for i, tag := range tags {
		if tag == nil || *tag <= 0 {
			continue
		}
		h, err := calc.History(ctx, st.DB, *tag, from.UnixMilli(), to.UnixMilli(), maxSamples)
		if err != nil {
			return err
		}
		if len(h) >= maxSamples {
			half := from.Add(to.Sub(from) / 2).Truncate(time.Millisecond)
			if half.Sub(from) < time.Second {
				return fmt.Errorf("tag %d has more than %d samples in a second", *tag, maxSamples)
			}
			if err := st.read(ctx, tags, from, half, fn); err != nil {
				return err
			}
			return st.read(ctx, tags, half, to, fn)
		}
		samples[i] = h
	}
	fn(samples, from, to)
	return nil
}

// elapsed is the part of [from, to) gone by now: a value held now is not
// known to hold tomorrow. False when none is.
func elapsed(from, to time.Time) (time.Time, bool) {
	if now := time.Now(); now.Before(to) {
		to = now
	}
	return to, to.After(from)
}

// price is the organization's price per kWh: the Energia pack's tariff at
// the middle of the period when the pack is on and has one in the settings'
// currency, else the setting.
func (st *Store) price(ctx context.Context, org int, s *Settings, from, to time.Time) (float64, string) {
	if modules.Enabled(ctx, st.DB, org, modules.Energy) {
		p, ok := (&energy.Store{DB: st.DB}).ElectricityPriceAt(ctx, org, 0, from.Add(to.Sub(from)/2))
		if ok && strings.EqualFold(p.Currency, s.Currency) {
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
	to, begun := elapsed(from, to)
	if !begun {
		return rep, nil
	}
	threshold := map[int]float64{}
	for i := range services {
		threshold[services[i].ID] = services[i].RunThresholdKW
	}
	for i := range list {
		sessions, err := st.sessions(ctx, org, &list[i], &s, threshold, from, to)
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
// service's power threshold by its id, every session (or piece of one)
// attributed to its booking.
func (st *Store) sessions(ctx context.Context, org int, r *Resource, s *Settings, threshold map[int]float64, from, to time.Time) ([]Session, error) {
	if len(r.Services) == 0 {
		return nil, nil
	}
	slack := s.Params(r).Lead
	list, err := st.ListBookings(ctx, org, &BookingFilter{From: from.Add(-slack), To: to.Add(slack), Resource: r.Code})
	if err != nil {
		return nil, err
	}
	by := shares(list, slack)
	var out []Session
	for _, p := range r.Services {
		var used []Session
		err := st.stretches(ctx, []*int{p.RunTagID, p.PowerTagID}, from, to, func(h [][]calc.Sample, from, to time.Time) {
			run, power := h[0], h[1]
			if p.RunTagID != nil && len(run) == 0 {
				return // not known to run yet
			}
			used = append(used, attribute(Sessions(run, power, threshold[p.ServiceID], from, to), power, by)...)
		})
		if err != nil {
			return nil, err
		}
		used = join(used)
		for i := range used {
			used[i].Resource, used[i].Service = r.Code, p.Code
		}
		out = append(out, used...)
	}
	return out, nil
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

// lastBefore is the last command of a resource that went through before t, ""
// for none.
func (st *Store) lastBefore(ctx context.Context, org, id int, t time.Time) (string, error) {
	var action string
	err := st.DB.QueryRowContext(ctx, `SELECT action FROM resource_actions WHERE resource_id = $1 AND org_id = $2 AND ok AND at < $3
		ORDER BY at DESC, id DESC LIMIT 1`, id, org, t).Scan(&action)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return action, err
}

// running is when a resource ran over [from, to): from its commands, known
// from the first one until now; before any, as its bookings plan.
func (st *Store) running(ctx context.Context, org int, r *Resource, s *Settings, from, to time.Time) (*run, error) {
	acts, err := st.ListActions(ctx, org, r.ID, from, to)
	if err != nil {
		return nil, err
	}
	prior, err := st.lastBefore(ctx, org, r.ID, from)
	if err != nil {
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
	// EnergyCoverage is the part of the period gone by, 0 to 1, over which
	// the energy is known.
	EnergyCoverage *float64 `json:"energy_coverage"`
	KWhPerPerson   *float64 `json:"kwh_per_person"`
	// Utilization is the share of each resource's fixed schedule (the hours
	// it is open) that was booked (%), Availability the share of the time
	// known its availability tag was on; each resource and on average.
	// AvailabilityCoverage is the part of the period gone by, 0 to 1, over
	// which that is known.
	Utilization          map[string]float64 `json:"utilization"`
	UtilizationMean      *float64           `json:"utilization_mean"`
	Availability         map[string]float64 `json:"availability"`
	AvailabilityCoverage map[string]float64 `json:"availability_coverage"`
	AvailabilityMean     *float64           `json:"availability_mean"`
}

// KPIsOver works out the KPIs over [from, to).
func (st *Store) KPIsOver(ctx context.Context, org int, from, to time.Time) (*KPIs, error) {
	s, err := st.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	k := &KPIs{From: from, To: to, Availability: map[string]float64{}, AvailabilityCoverage: map[string]float64{}, Utilization: map[string]float64{}}
	if err = st.DB.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE NOT cancelled), count(*) FILTER (WHERE cancelled),
		COALESCE(sum(people) FILTER (WHERE NOT cancelled), 0)
		FROM resource_bookings WHERE org_id = $1 AND from_at >= $2 AND from_at < $3`, org, from, to).Scan(&k.Bookings, &k.Cancelled, &k.People); err != nil {
		return nil, err
	}
	used, err := st.energy(ctx, org, &s, from, to)
	if err != nil {
		return nil, err
	}
	if used != nil {
		k.EnergyKWh, k.EnergySource, k.EnergyCoverage = &used.kwh, used.source, used.coverage
		if k.People > 0 {
			v := r3(used.kwh / float64(k.People))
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
	}
	if err := st.available(ctx, org, list, k); err != nil {
		return nil, err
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

// available works out for how much of the period each resource was available, of
// the time that is known: one nothing is known about has no figure.
func (st *Store) available(ctx context.Context, org int, list []Resource, k *KPIs) error {
	var ids []int
	on := map[int]history.Band{}
	for i := range list {
		if id := list[i].AvailTagID; id != nil {
			ids, on[*id] = append(ids, *id), history.Band{Low: 0.5, High: math.Inf(1)}
		}
	}
	to, begun := elapsed(k.From, k.To)
	if len(ids) == 0 || !begun {
		return nil
	}
	hist := history.New(st.DB)
	tags, _, err := hist.Tags(ctx, history.Caller{Org: org}, ids)
	if err != nil {
		return err
	}
	for i, t := range tags {
		state := *t
		state.Line = history.Step // available or not, whatever the tag's type
		tags[i] = &state
	}
	got, err := hist.Windows(ctx, tags, []history.Window{{From: k.From, To: k.To}}, on)
	if err != nil {
		return err
	}
	byTag := map[int]*history.Bucket{}
	for i, t := range tags {
		byTag[t.ID] = &got[i][0]
	}
	for i := range list {
		r := &list[i]
		if r.AvailTagID == nil {
			continue
		}
		b := byTag[*r.AvailTagID]
		if b == nil || b.GoodMs == 0 {
			continue
		}
		k.Availability[r.Code] = r2(100 * float64(b.InMs) / float64(b.GoodMs))
		k.AvailabilityCoverage[r.Code] = r3(reports.Coverage(time.Duration(b.GoodMs)*time.Millisecond, to.Sub(k.From)))
	}
	return nil
}

// consumed is the electricity taken over a period, where it comes from and the
// part of the period it is known for.
type consumed struct {
	kwh      float64
	source   string
	coverage *float64
}

// energy is the organization's electricity over [from, to), nil when nothing is
// known: the general electricity meters of the Energia pack when it is on and
// has them (whole days), else the configured energy counter tag.
func (st *Store) energy(ctx context.Context, org int, s *Settings, from, to time.Time) (*consumed, error) {
	if modules.Enabled(ctx, st.DB, org, modules.Energy) {
		if c, err := st.metered(ctx, org, s.Location(), from, to); c != nil || err != nil {
			return c, err
		}
	}
	until, begun := elapsed(from, to)
	if s.EnergyTagID == nil || !begun {
		return nil, nil
	}
	hist := history.New(st.DB)
	tags, _, err := hist.Tags(ctx, history.Caller{Org: org}, []int{*s.EnergyTagID})
	if err != nil || len(tags) == 0 {
		return nil, err
	}
	counter := *tags[0]
	counter.Line = history.Linear // energy goes on between two readings of its counter
	got, err := hist.Meters(ctx, []*history.Tag{&counter}, []history.Window{{From: from, To: to}}, nil)
	if err != nil {
		return nil, err
	}
	m := &got[0][0]
	if math.IsNaN(m.Increase) {
		return nil, nil
	}
	c := reports.Coverage(time.Duration(m.CoveredMs())*time.Millisecond, until.Sub(from))
	return &consumed{kwh: r3(m.Increase), source: "counter", coverage: &c}, nil
}

// metered is what the general electricity meters took over the days of
// [from, to), nil when there are none or none of their days is known.
func (st *Store) metered(ctx context.Context, org int, loc *time.Location, from, to time.Time) (*consumed, error) {
	es := &energy.Store{DB: st.DB}
	meters, err := es.ListMeters(ctx, org)
	if err != nil {
		return nil, err
	}
	p := energy.Period{From: from.In(loc).Format("2006-01-02"), To: to.In(loc).Format("2006-01-02")}
	if p.To == p.From {
		p.To = to.In(loc).AddDate(0, 0, 1).Format("2006-01-02")
	}
	amounts, err := es.Amounts(ctx, org, p)
	if err != nil {
		return nil, err
	}
	var total energy.Amount
	for i := range meters {
		m := &meters[i]
		if m.Kind != energy.KindGeneral || m.Carrier != energy.Electricity {
			continue
		}
		if a, ok := amounts[m.ID]; ok { // one without data takes from the coverage
			total = total.Plus(&a)
		}
	}
	if total.Days == 0 {
		return nil, nil
	}
	return &consumed{kwh: r3(total.KWh), source: "energy", coverage: total.Part}, nil
}
