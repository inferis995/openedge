package airport

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/energy"
	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The airport's figures over a period, from the database: the ground
// equipment's chargeback, the HVAC's savings, the KPIs.

// samplesStep is how much of a tag's history is read at a time, samplesMax the
// most samples there can be in it: 23 a second.
const (
	samplesStep = 6 * time.Hour
	samplesMax  = 500_000
)

// history reads a tag's samples over (from, to], led by the one held at from.
// A sample that repeats the one before it is left out: the value was held
// anyway, and a unit that is off says so every second of the month.
func (st *Store) history(ctx context.Context, tag *int, from, to time.Time) ([]calc.Sample, error) {
	if tag == nil || *tag <= 0 {
		return nil, nil
	}
	var out []calc.Sample
	for a := from; a.Before(to); a = a.Add(samplesStep) {
		b := earlier(a.Add(samplesStep), to)
		part, err := calc.History(ctx, st.DB, *tag, a.UnixMilli(), b.UnixMilli(), samplesMax)
		if err != nil {
			return nil, err
		}
		for _, s := range part {
			if n := len(out); n == 0 || out[n-1].V != s.V || out[n-1].Q != s.Q {
				out = append(out, s)
			}
		}
	}
	return out, nil
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// price is the €/kWh the pack's figures use: the Energia pack's tariff at
// the middle of the period when the pack is on and has one, else the
// setting.
func (st *Store) price(ctx context.Context, org int, s *Settings, from, to time.Time) (float64, string) {
	if modules.Enabled(ctx, st.DB, org, modules.Energy) {
		if p, ok := (&energy.Store{DB: st.DB}).ElectricityPriceAt(ctx, org, 0, from.Add(to.Sub(from)/2)); ok {
			return p.EURPerKWh, "energy"
		}
	}
	return s.PriceEURKWh, "configured"
}

// ChargebackReport is the ground equipment's use over a period.
type ChargebackReport struct {
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
	Rates       Rates     `json:"rates"`
	PriceSource string    `json:"price_source"`
	ByAirline   []Charge  `json:"by_airline"`
	ByFlight    []Charge  `json:"by_flight"`
	Sessions    []Session `json:"sessions"`
}

// Chargeback works out the PCA and 400 Hz sessions of every gate over
// [from, to), attributes them to the flights and bills the airlines.
func (st *Store) Chargeback(ctx context.Context, org int, from, to time.Time) (*ChargebackReport, error) {
	s, err := st.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	gates, err := st.ListGates(ctx, org)
	if err != nil {
		return nil, err
	}
	price, src := st.price(ctx, org, &s, from, to)
	r := Rates{EURPerKWh: price, PCAPerHour: s.PCARatePerHour, GPUPerHour: s.GPURatePerHour, Currency: s.Currency}
	rep := &ChargebackReport{From: from, To: to, Rates: r, PriceSource: src, Sessions: []Session{}}
	// A unit that is running has run until now, whatever the period asked for.
	until := earlier(to, time.Now())
	for i := range gates {
		g := &gates[i]
		var sessions []Session
		for _, k := range []struct {
			kind       string
			run, power *int
		}{{KindPCA, g.PCARunTag, g.PCAPowerTag}, {KindGPU, g.GPURunTag, g.GPUPowerTag}} {
			if k.run == nil && k.power == nil {
				continue
			}
			run, err := st.history(ctx, k.run, from, until)
			if err != nil {
				return nil, err
			}
			power, err := st.history(ctx, k.power, from, until)
			if err != nil {
				return nil, err
			}
			found := Sessions(run, power, from, until)
			for i := range found {
				found[i].Gate, found[i].Kind = g.Code, k.kind
			}
			sessions = append(sessions, found...)
		}
		if len(sessions) == 0 {
			continue
		}
		p := s.Params(g)
		flights, err := st.ListFlights(ctx, org, &FlightFilter{From: from.Add(-24 * time.Hour), To: to.Add(24 * time.Hour), Gate: g.Code})
		if err != nil {
			return nil, err
		}
		rep.Sessions = append(rep.Sessions, Attribute(sessions, Turns(flights, p), p.Lead)...)
	}
	sort.SliceStable(rep.Sessions, func(i, j int) bool { return rep.Sessions[i].Start.Before(rep.Sessions[j].Start) })
	rep.ByAirline, rep.ByFlight = Chargeback(rep.Sessions, r)
	for i := range rep.Sessions {
		rep.Sessions[i].Hours, rep.Sessions[i].KWh = r3(rep.Sessions[i].Hours), r3(rep.Sessions[i].KWh)
	}
	if rep.ByAirline == nil {
		rep.ByAirline = []Charge{}
	}
	if rep.ByFlight == nil {
		rep.ByFlight = []Charge{}
	}
	return rep, nil
}

// GateSavings is a gate's saving over a period.
type GateSavings struct {
	Gate string `json:"gate"`
	Savings
	// Basis: "commands" (what the HVAC was told) or "plan" (the windows,
	// before any command was sent).
	Basis string `json:"basis"`
}

// SavingsReport is every gate's saving over a period.
type SavingsReport struct {
	From        time.Time     `json:"from"`
	To          time.Time     `json:"to"`
	PriceEURKWh float64       `json:"price_eur_kwh"`
	PriceSource string        `json:"price_source"`
	Gates       []GateSavings `json:"gates"`
	Total       Savings       `json:"total"`
}

// SavingsOver works out each gate's saving against its fixed schedule over
// [from, to): from the commands sent (the state before from included), or
// from the planned windows for a gate that has none.
func (st *Store) SavingsOver(ctx context.Context, org int, from, to time.Time) (*SavingsReport, error) {
	s, err := st.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	gates, err := st.ListGates(ctx, org)
	if err != nil {
		return nil, err
	}
	price, src := st.price(ctx, org, &s, from, to)
	loc := s.Location()
	rep := &SavingsReport{From: from, To: to, PriceEURKWh: price, PriceSource: src, Gates: []GateSavings{}}
	for i := range gates {
		g := &gates[i]
		if g.HVACTag == nil {
			continue
		}
		running, basis, err := st.running(ctx, org, g, &s, from, to)
		if err != nil {
			return nil, err
		}
		sv := SavingsOf(running, g.Fixed(), from, to, loc, g.HVACKW, price)
		rep.Gates = append(rep.Gates, GateSavings{Gate: g.Code, Savings: sv, Basis: basis})
		rep.Total.FlightHours += sv.FlightHours
		rep.Total.FixedHours += sv.FixedHours
		rep.Total.SavedHours += sv.SavedHours
		rep.Total.SavedKWh += sv.SavedKWh
		rep.Total.SavedCost += sv.SavedCost
	}
	t := &rep.Total
	t.FlightHours, t.FixedHours, t.SavedHours, t.SavedKWh, t.SavedCost = r3(t.FlightHours), r3(t.FixedHours), r3(t.SavedHours), r3(t.SavedKWh), r2(t.SavedCost)
	if t.FixedHours > 0 {
		t.SavedPct = r2(100 * t.SavedHours / t.FixedHours)
	}
	return rep, nil
}

// running is when a gate's HVAC ran over [from, to).
func (st *Store) running(ctx context.Context, org int, g *Gate, s *Settings, from, to time.Time) ([]Window, string, error) {
	acts, err := st.ListActions(ctx, org, g.ID, from, to)
	if err != nil {
		return nil, "", err
	}
	var prior sql.NullString
	_ = st.DB.QueryRowContext(ctx, `SELECT action FROM airport_hvac_actions WHERE gate_id = $1 AND org_id = $2 AND ok AND at < $3
		ORDER BY at DESC, id DESC LIMIT 1`, g.ID, org, from).Scan(&prior)
	var as []Action
	if prior.Valid {
		as = append(as, Action{On: prior.String == ModeOn, At: from})
	}
	for _, a := range acts {
		if a.OK {
			as = append(as, Action{On: a.Action == ModeOn, At: a.At})
		}
	}
	if len(as) > 0 {
		end := to
		if now := time.Now(); now.Before(end) {
			end = now
		}
		return RunWindows(as, end), "commands", nil
	}
	plan, err := st.Plan(ctx, org, g, s, from, to, time.Now())
	if err != nil {
		return nil, "", err
	}
	return plan.Windows, "plan", nil
}

// KPIs are the airport's figures over a period.
type KPIs struct {
	From         time.Time `json:"from"`
	To           time.Time `json:"to"`
	Movements    int       `json:"movements"`
	Passengers   int       `json:"passengers"`
	EnergyKWh    *float64  `json:"energy_kwh"`
	EnergySource string    `json:"energy_source"`
	// EnergyCoverage is the part of the period gone by, 0 to 1, over which
	// the energy is known.
	EnergyCoverage *float64 `json:"energy_coverage"`
	KWhPerPax      *float64 `json:"kwh_per_passenger"`
	// Availability of the gates' bridges (% of the time their available
	// tag was on), each and on average, and the part of the period gone by
	// over which it is known: a gate nothing is known about is in neither.
	Availability         map[string]float64 `json:"availability"`
	AvailabilityCoverage map[string]float64 `json:"availability_coverage"`
	AvailabilityMean     *float64           `json:"availability_mean"`
	// Fault response: minutes from an alarm of the airport's systems or an
	// HVAC fault to its acknowledgement, and from a fault to its work
	// order's start and completion.
	AckMinutes        *float64 `json:"ack_minutes"`
	AckCount          int      `json:"ack_count"`
	WOStartMinutes    *float64 `json:"wo_start_minutes"`
	WOCompleteMinutes *float64 `json:"wo_complete_minutes"`
	WOCount           int      `json:"wo_count"`
}

// KPIsOver works out the KPIs over [from, to).
func (st *Store) KPIsOver(ctx context.Context, org int, from, to time.Time) (*KPIs, error) {
	s, err := st.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	k := &KPIs{From: from, To: to, Availability: map[string]float64{}, AvailabilityCoverage: map[string]float64{}}
	if err = st.DB.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(passengers), 0) FROM airport_flights
		WHERE org_id = $1 AND COALESCE(actual, estimated, scheduled) >= $2 AND COALESCE(actual, estimated, scheduled) < $3
		AND upper(status) NOT IN ('CNL','CX','X','CANCELLED','CANCELED','CANCELLATO')`, org, from, to).Scan(&k.Movements, &k.Passengers); err != nil {
		return nil, err
	}
	used, err := st.energy(ctx, org, &s, from, to)
	if err != nil {
		return nil, err
	}
	if used != nil {
		k.EnergyKWh, k.EnergySource, k.EnergyCoverage = &used.kwh, used.source, used.coverage
		if k.Passengers > 0 {
			v := r3(used.kwh / float64(k.Passengers))
			k.KWhPerPax = &v
		}
	}
	if err := st.availability(ctx, org, k); err != nil {
		return nil, err
	}
	var ack sql.NullFloat64
	if err := st.DB.QueryRowContext(ctx, `SELECT avg(EXTRACT(EPOCH FROM (ae.ack_time - ae.trigger_time)) / 60), count(ae.ack_time)
		FROM alarm_events ae JOIN tags t ON t.id = ae.tag_id JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE s.org_id = $1 AND ae.alarm_type IN ('fdd','agl','bhs') AND ae.trigger_time >= $2 AND ae.trigger_time < $3
		AND ae.ack_time IS NOT NULL`, org, from, to).Scan(&ack, &k.AckCount); err != nil {
		return nil, err
	}
	if ack.Valid {
		v := r2(ack.Float64)
		k.AckMinutes = &v
	}
	var start, done sql.NullFloat64
	// The work orders of the faults (module cmms): tolerated missing.
	if err := st.DB.QueryRowContext(ctx, `SELECT avg(EXTRACT(EPOCH FROM (w.started_at - f.started_at)) / 60),
		avg(EXTRACT(EPOCH FROM (w.completed_at - f.started_at)) / 60), count(*)
		FROM fdd_faults f JOIN cmms_work_orders w ON w.id = f.work_order_id AND w.org_id = f.org_id
		WHERE f.org_id = $1 AND f.started_at >= $2 AND f.started_at < $3`, org, from, to).Scan(&start, &done, &k.WOCount); err == nil {
		if start.Valid {
			v := r2(start.Float64)
			k.WOStartMinutes = &v
		}
		if done.Valid {
			v := r2(done.Float64)
			k.WOCompleteMinutes = &v
		}
	}
	return k, nil
}

// availability works out for how much of the period each gate's bridge was
// available, of the time that is known.
func (st *Store) availability(ctx context.Context, org int, k *KPIs) error {
	gates, err := st.ListGates(ctx, org)
	if err != nil {
		return err
	}
	var ids []int
	on := map[int]history.Band{}
	for i := range gates {
		if id := gates[i].AvailTag; id != nil {
			ids, on[*id] = append(ids, *id), history.Band{Low: 0.5, High: math.Inf(1)}
		}
	}
	if len(ids) == 0 {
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
	elapsed := earlier(k.To, hist.Now()).Sub(k.From)
	var sum float64
	n := 0
	for i := range gates {
		g := &gates[i]
		if g.AvailTag == nil {
			continue
		}
		b := byTag[*g.AvailTag]
		if b == nil || b.GoodMs == 0 {
			continue
		}
		pct := 100 * float64(b.InMs) / float64(b.GoodMs)
		k.Availability[g.Code] = r2(pct)
		k.AvailabilityCoverage[g.Code] = r3(reports.Coverage(time.Duration(b.GoodMs)*time.Millisecond, elapsed))
		sum += pct
		n++
	}
	if n > 0 {
		v := r2(sum / float64(n))
		k.AvailabilityMean = &v
	}
	return nil
}

// consumed is the airport's electricity over a period and where it comes from.
type consumed struct {
	kwh      float64
	source   string
	coverage *float64
}

// energy is the airport's electricity over [from, to), nil when nothing is
// known: the general electricity meters of the Energia pack when it is on and
// has them (whole days), else the configured energy counter tag.
func (st *Store) energy(ctx context.Context, org int, s *Settings, from, to time.Time) (*consumed, error) {
	if modules.Enabled(ctx, st.DB, org, modules.Energy) {
		if c := st.generalMeters(ctx, org, s, from, to); c != nil {
			return c, nil
		}
	}
	if s.EnergyTagID == nil {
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
	c := reports.Coverage(time.Duration(m.CoveredMs())*time.Millisecond, earlier(to, hist.Now()).Sub(from))
	return &consumed{kwh: r3(m.Increase), source: "counter", coverage: &c}, nil
}

// generalMeters is what the Energia pack's general electricity meters took,
// nil when there are none or their days are not known.
func (st *Store) generalMeters(ctx context.Context, org int, s *Settings, from, to time.Time) *consumed {
	es := &energy.Store{DB: st.DB}
	meters, err := es.ListMeters(ctx, org)
	if err != nil {
		return nil
	}
	loc := s.Location()
	p := energy.Period{From: from.In(loc).Format("2006-01-02"), To: to.In(loc).Format("2006-01-02")}
	if p.To == p.From {
		p.To = to.In(loc).AddDate(0, 0, 1).Format("2006-01-02")
	}
	amounts, err := es.Amounts(ctx, org, p)
	if err != nil {
		return nil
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
		return nil
	}
	return &consumed{kwh: r3(total.KWh), source: "energy", coverage: total.Part}
}
