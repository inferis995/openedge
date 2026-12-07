package airport

import (
	"context"
	"database/sql"
	"sort"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/energy"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// The airport's figures over a period, from the database: the ground
// equipment's chargeback, the HVAC's savings, the KPIs.

// history reads a tag's samples over (from, to], led by the one held at from.
func (st *Store) history(ctx context.Context, tag *int, from, to time.Time) ([]calc.Sample, error) {
	if tag == nil || *tag <= 0 {
		return nil, nil
	}
	return calc.History(ctx, st.DB, *tag, from.UnixMilli(), to.UnixMilli(), 500_000)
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
			run, err := st.history(ctx, k.run, from, to)
			if err != nil {
				return nil, err
			}
			power, err := st.history(ctx, k.power, from, to)
			if err != nil {
				return nil, err
			}
			found := Sessions(run, power, from, to)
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
	KWhPerPax    *float64  `json:"kwh_per_passenger"`
	// Availability of the gates' bridges (% of the time their available
	// tag was on), each and on average.
	Availability     map[string]float64 `json:"availability"`
	AvailabilityMean *float64           `json:"availability_mean"`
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
	k := &KPIs{From: from, To: to, Availability: map[string]float64{}}
	if err = st.DB.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(passengers), 0) FROM airport_flights
		WHERE org_id = $1 AND COALESCE(actual, estimated, scheduled) >= $2 AND COALESCE(actual, estimated, scheduled) < $3
		AND upper(status) NOT IN ('CNL','CX','X','CANCELLED','CANCELED','CANCELLATO')`, org, from, to).Scan(&k.Movements, &k.Passengers); err != nil {
		return nil, err
	}
	if kwh, src, ok := st.energy(ctx, org, &s, from, to); ok {
		k.EnergyKWh, k.EnergySource = &kwh, src
		if k.Passengers > 0 {
			v := r3(kwh / float64(k.Passengers))
			k.KWhPerPax = &v
		}
	}
	gates, err := st.ListGates(ctx, org)
	if err != nil {
		return nil, err
	}
	var sum float64
	n := 0
	for i := range gates {
		g := &gates[i]
		if g.AvailTag == nil {
			continue
		}
		hist, err := st.history(ctx, g.AvailTag, from, to)
		if err != nil {
			return nil, err
		}
		if avg, _, ok := calc.WindowAvg(hist, from.UnixMilli(), to.UnixMilli()); ok {
			k.Availability[g.Code] = r2(100 * avg)
			sum += 100 * avg
			n++
		}
	}
	if n > 0 {
		v := r2(sum / float64(n))
		k.AvailabilityMean = &v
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

// energy is the airport's electricity over [from, to): the general
// electricity meters of the Energia pack when it is on and has them (whole
// days), else the configured energy counter tag.
func (st *Store) energy(ctx context.Context, org int, s *Settings, from, to time.Time) (float64, string, bool) {
	if modules.Enabled(ctx, st.DB, org, modules.Energy) {
		es := &energy.Store{DB: st.DB}
		meters, err := es.ListMeters(ctx, org)
		if err == nil {
			loc := s.Location()
			p := energy.Period{From: from.In(loc).Format("2006-01-02"), To: to.In(loc).Format("2006-01-02")}
			if p.To == p.From {
				p.To = to.In(loc).AddDate(0, 0, 1).Format("2006-01-02")
			}
			amounts, err := es.Amounts(ctx, org, p)
			if err == nil {
				total, found := 0.0, false
				for i := range meters {
					m := &meters[i]
					if m.Kind == energy.KindGeneral && m.Carrier == energy.Electricity {
						if a, ok := amounts[m.ID]; ok && a.Days > 0 {
							total += a.KWh
							found = true
						}
					}
				}
				if found {
					return r3(total), "energy", true
				}
			}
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
