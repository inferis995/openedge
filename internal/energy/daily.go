package energy

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The energy_daily job: what each meter measured each day, in each band, in
// every unit, with its cost. Everything else of the pack (balances, cost
// centers, EnPIs, baselines, CO₂, the reports) reads these rows, so a month
// of a hundred meters is a few thousand rows, not millions of samples.
//
// A day is a calendar day in the site's time zone (the report settings:
// the site's zone, else the organization's, else the server's), so it has 23
// or 25 hours on the days the clocks change. The quantity is the reports'
// own arithmetic over the historian's buckets: a counter's growth (delta,
// resets counted from zero) or a rate's integral, times the meter's
// multiplier, band by band of the calendar of the tariff that applies that
// day (the organization's default calendar without one). Each bucket of an
// hour (or of a minute, when a band edge is not on the hour) belongs to the
// band it starts in, as in the reports.

// Aggregator computes energy_daily.
type Aggregator struct {
	DB      *sql.DB
	Store   *Store
	Reports *reports.Store
}

// NewAggregator builds an aggregator on a database.
func NewAggregator(db *sql.DB) *Aggregator {
	return &Aggregator{DB: db, Store: &Store{DB: db}, Reports: &reports.Store{DB: db}}
}

// DayRow is one row of energy_daily.
type DayRow struct {
	MeterID  int
	Day      string
	Band     string
	Carrier  string
	Conv     Conversion
	Cost     float64
	TariffID *int
	HasData  bool
}

// orgContext is what one organization's days are computed with.
type orgContext struct {
	org      int
	meters   []Meter
	tariffs  []Tariff
	factors  *FactorSet
	settings Settings
	rset     reports.Settings
	zones    orgzone.Zones
	cals     map[string]*reports.Calendar
}

func (a *Aggregator) load(ctx context.Context, org int) (*orgContext, error) {
	oc := &orgContext{org: org, cals: map[string]*reports.Calendar{}}
	all, err := a.Store.ListMeters(ctx, org)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Enabled && all[i].TagID != nil {
			oc.meters = append(oc.meters, all[i])
		}
	}
	if oc.tariffs, err = a.Store.ListTariffs(ctx, org); err != nil {
		return nil, err
	}
	if oc.factors, err = a.Store.Factors(ctx, org); err != nil {
		return nil, err
	}
	if oc.settings, err = a.Store.GetSettings(ctx, org); err != nil {
		return nil, err
	}
	if oc.rset, err = a.Reports.GetSettings(ctx, org); err != nil {
		return nil, err
	}
	oc.zones = orgzone.Load(ctx, a.Reports.DB, org)
	return oc, nil
}

func (a *Aggregator) calendar(ctx context.Context, oc *orgContext, ref string) *reports.Calendar {
	if c, ok := oc.cals[ref]; ok {
		return c
	}
	c, err := a.Reports.ResolveCalendar(ctx, oc.org, ref)
	if err != nil || c == nil {
		if ref != oc.settings.Calendar {
			c = a.calendar(ctx, oc, oc.settings.Calendar)
		} else {
			p := reports.Presets["it-arera-f123"].Calendar
			c = &p
		}
	}
	oc.cals[ref] = c
	return c
}

// zone is a site's time zone for the energy days.
func (oc *orgContext) zone(siteID int) *time.Location {
	loc, err := oc.rset.ZoneOr("", siteID, oc.zones.Names(siteID)...)
	if err != nil || loc == nil {
		return reports.ServerZone()
	}
	return loc
}

// DayBounds is a calendar day [start, end) in loc.
func DayBounds(day string, loc *time.Location) (time.Time, time.Time, error) {
	d, err := time.Parse("2006-01-02", day)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("day %q is not YYYY-MM-DD", day)
	}
	start := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
	return start, time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, loc), nil
}

// meterPlan is what one meter's day is cut into.
type meterPlan struct {
	m         Meter
	tariff    *Tariff
	cal       *reports.Calendar
	intervals []reports.Interval
}

// ComputeDayRows works out one day of one organization's meters (without
// writing): exported for the tests and the preview.
func (a *Aggregator) computeDay(ctx context.Context, oc *orgContext, day string) ([]DayRow, error) {
	byZone := map[string][]meterPlan{}
	zones := map[string]*time.Location{}
	for i := range oc.meters {
		m := &oc.meters[i]
		loc := oc.zone(m.SiteID)
		zones[loc.String()] = loc
		p := meterPlan{m: *m, tariff: PickTariff(oc.tariffs, m.Carrier, m.SiteID, day)}
		ref := oc.settings.Calendar
		if p.tariff != nil {
			ref = p.tariff.Calendar
		}
		p.cal = a.calendar(ctx, oc, ref)
		byZone[loc.String()] = append(byZone[loc.String()], p)
	}
	year := 0
	if d, err := time.Parse("2006-01-02", day); err == nil {
		year = d.Year()
	}
	var out []DayRow
	for zn, plans := range byZone {
		loc := zones[zn]
		start, end, err := DayBounds(day, loc)
		if err != nil {
			return nil, err
		}
		cuts := []time.Time{start, end}
		var ids []int
		for i := range plans {
			plans[i].intervals = plans[i].cal.Split(start, end, loc)
			for _, iv := range plans[i].intervals {
				cuts = append(cuts, iv.From, iv.To)
			}
			ids = append(ids, *plans[i].m.TagID)
		}
		src := &reports.DBSource{DB: a.DB, OrgID: oc.org}
		series, err := src.Series(ctx, uniq(ids), start, end, reports.Resolution(cuts))
		if err != nil {
			return nil, err
		}
		for i := range plans {
			out = append(out, rowsOf(&plans[i], series[*plans[i].m.TagID], oc.factors, day, year)...)
		}
	}
	return out, nil
}

// rowsOf is one meter's rows of a day: one per band of its calendar.
func rowsOf(p *meterPlan, s *reports.Series, factors *FactorSet, day string, year int) []DayRow {
	agg := reports.AggDelta
	if p.m.Mode == ModePower {
		agg = reports.AggIntegral
	}
	f, _ := factors.For(p.m.Carrier, year)
	var out []DayRow
	for _, band := range p.cal.BandKeys() {
		q, ok := s.Agg(agg, p.intervals, band)
		q *= p.m.Multiplier
		r := DayRow{MeterID: p.m.ID, Day: day, Band: band, Carrier: p.m.Carrier, Conv: Convert(q, &f), HasData: ok}
		if p.tariff != nil {
			r.Cost = q * p.tariff.Price(band)
			id := p.tariff.ID
			r.TariffID = &id
		}
		out = append(out, r)
	}
	return out
}

// ComputeResult says what a computation did.
type ComputeResult struct {
	Days   int `json:"days"`
	Rows   int `json:"rows"`
	Meters int `json:"meters"`
}

// MaxBackfillDays bounds one backfill request.
const MaxBackfillDays = 800

// Compute works out and stores the days [from, to] (both included, YYYY-MM-DD)
// of an organization's meters and of its variables computed from tags.
func (a *Aggregator) Compute(ctx context.Context, org int, from, to string) (ComputeResult, error) {
	var res ComputeResult
	f, err1 := time.Parse("2006-01-02", from)
	t, err2 := time.Parse("2006-01-02", to)
	if err1 != nil || err2 != nil {
		return res, invalid("from and to are YYYY-MM-DD")
	}
	if t.Before(f) {
		return res, invalid("to is before from")
	}
	if int(t.Sub(f).Hours()/24)+1 > MaxBackfillDays {
		return res, invalid("at most %d days at a time", MaxBackfillDays)
	}
	oc, err := a.load(ctx, org)
	if err != nil {
		return res, err
	}
	res.Meters = len(oc.meters)
	vars, err := a.Store.ListVariables(ctx, org)
	if err != nil {
		return res, err
	}
	for d := f; !d.After(t); d = d.AddDate(0, 0, 1) {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		day := d.Format("2006-01-02")
		rows, err := a.computeDay(ctx, oc, day)
		if err != nil {
			return res, err
		}
		if err := a.write(ctx, org, day, rows); err != nil {
			return res, err
		}
		if err := a.computeVariables(ctx, oc, vars, day); err != nil {
			return res, err
		}
		res.Days++
		res.Rows += len(rows)
	}
	return res, nil
}

func (a *Aggregator) write(ctx context.Context, org int, day string, rows []DayRow) error {
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// The day is rewritten whole: a band that a changed calendar no longer
	// has, or a meter switched off, leaves no row behind.
	if _, err := tx.ExecContext(ctx, `DELETE FROM energy_daily WHERE org_id = $1 AND day = $2`, org, day); err != nil {
		return err
	}
	for i := range rows {
		r := &rows[i]
		has := 0
		if r.HasData {
			has = 1
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO energy_daily (org_id, meter_id, day, band, carrier, quantity, kwh,
			primary_kwh, tep, co2_location_kg, co2_market_kg, cost, tariff_id, buckets, computed_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14, now())`,
			org, r.MeterID, day, r.Band, r.Carrier, r.Conv.Quantity, r.Conv.KWh, r.Conv.PrimaryKWh, r.Conv.TEP,
			r.Conv.CO2Location, r.Conv.CO2Market, r.Cost, r.TariffID, has); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// computeVariables stores the day's value of the variables computed from a
// tag (a value typed in by hand is kept).
func (a *Aggregator) computeVariables(ctx context.Context, oc *orgContext, vars []Variable, day string) error {
	var ids []int
	for _, v := range vars {
		if v.Source != VarManual && v.TagID != nil {
			ids = append(ids, *v.TagID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	loc := oc.zone(0)
	start, end, err := DayBounds(day, loc)
	if err != nil {
		return err
	}
	src := &reports.DBSource{DB: a.DB, OrgID: oc.org}
	series, err := src.Series(ctx, uniq(ids), start, end, reports.Resolution([]time.Time{start, end}))
	if err != nil {
		return err
	}
	whole := []reports.Interval{{From: start, To: end}}
	for _, v := range vars {
		if v.Source == VarManual || v.TagID == nil {
			continue
		}
		s := series[*v.TagID]
		var val float64
		var ok bool
		switch v.Source {
		case VarTag:
			val, ok = s.Agg(v.Aggregate, whole, "")
		case VarHDD, VarCDD:
			var t float64
			t, ok = s.Agg(reports.AggAvg, whole, "")
			base := oc.settings.HDDBase
			if v.Source == VarCDD {
				base = oc.settings.CDDBase
			}
			if v.BaseTemp != nil {
				base = *v.BaseTemp
			}
			if v.Source == VarHDD {
				val = HeatingDegreeDays(t, base)
			} else {
				val = CoolingDegreeDays(t, base)
			}
		}
		if !ok {
			continue
		}
		if _, err := a.DB.ExecContext(ctx, `INSERT INTO energy_variable_daily (variable_id, org_id, day, value, manual)
			VALUES ($1, $2, $3, $4, FALSE)
			ON CONFLICT (variable_id, day) DO UPDATE SET value = EXCLUDED.value WHERE energy_variable_daily.manual = FALSE`,
			v.ID, oc.org, day, val); err != nil {
			return err
		}
	}
	return nil
}
