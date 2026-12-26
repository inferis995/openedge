package energy

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/history"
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
// or 25 hours on the days the clocks change. The quantity is a counter's
// growth or a rate's integral (measure.go), times the meter's multiplier, band
// by band of the calendar of the tariff that applies that day (the
// organization's default calendar without one).
//
// A row says for how long it knows what the meter measured (buckets, in
// seconds): a balance is made of what is known, and has to say how much that
// is. A day of which nothing is known has no rows.

// Aggregator computes energy_daily.
type Aggregator struct {
	DB      *sql.DB
	Store   *Store
	Reports *reports.Store

	hist *history.Store
}

// NewAggregator builds an aggregator on a database.
func NewAggregator(conn *sql.DB) *Aggregator {
	a := &Aggregator{DB: conn, Store: &Store{DB: conn}, Reports: &reports.Store{DB: conn}}
	a.hist = history.NewAt(conn, func() time.Time { return a.Store.now() })
	return a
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
	Known    time.Duration
}

// orgContext is what one organization's days are computed with.
type orgContext struct {
	org      int
	meters   []Meter
	tariffs  []Tariff
	factors  *FactorSet
	settings Settings
	zones    *dayZones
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
	oc.zones, err = a.Store.zones(ctx, org)
	return oc, err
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

// dayZones are the time zones an organization's energy days are cut in: the
// report settings', else the site's or the organization's own, else the
// server's.
type dayZones struct {
	settings reports.Settings
	own      orgzone.Zones
}

func (st *Store) zones(ctx context.Context, org int) (*dayZones, error) {
	rs, err := (&reports.Store{DB: st.DB}).GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	return &dayZones{rs, orgzone.Load(ctx, st.DB, org)}, nil
}

// of is a site's zone; 0 is the organization's.
func (z *dayZones) of(siteID int) *time.Location {
	loc, err := z.settings.ZoneOr("", siteID, z.own.Names(siteID)...)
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

// meterDay is what one meter's day is cut into.
type meterDay struct {
	m         *Meter
	day       string
	start     time.Time
	tariff    *Tariff
	cal       *reports.Calendar
	intervals []reports.Interval
	windows   []int // where each interval is among the windows read
}

// plan cuts some days of an organization's meters into the bands of their
// calendars.
func (a *Aggregator) plan(ctx context.Context, oc *orgContext, days []string, ws *windowSet) ([]meterDay, error) {
	var out []meterDay
	for i := range oc.meters {
		m := &oc.meters[i]
		loc := oc.zones.of(m.SiteID)
		for _, day := range days {
			start, end, err := DayBounds(day, loc)
			if err != nil {
				return nil, err
			}
			p := meterDay{m: m, day: day, start: start, tariff: PickTariff(oc.tariffs, m.Carrier, m.SiteID, day)}
			ref := oc.settings.Calendar
			if p.tariff != nil {
				ref = p.tariff.Calendar
			}
			p.cal = a.calendar(ctx, oc, ref)
			p.intervals = p.cal.Split(start, end, loc)
			for _, iv := range p.intervals {
				p.windows = append(p.windows, ws.add(iv))
			}
			out = append(out, p)
		}
	}
	return out, nil
}

// rowsOf is a meter's rows of a day, one per band of its calendar, from what
// was measured in each of its intervals. None when nothing is known.
func rowsOf(p *meterDay, got []measured, factors *FactorSet) []DayRow {
	year, _ := strconv.Atoi(p.day[:4])
	f, _ := factors.For(p.m.Carrier, year)
	some := false
	var out []DayRow
	for _, band := range p.cal.BandKeys() {
		sum := nothing()
		for i := range p.intervals {
			if p.intervals[i].Band == band {
				sum.add(&got[i])
			}
		}
		q := 0.0
		if !math.IsNaN(sum.quantity) {
			q, some = sum.quantity*p.m.Multiplier, true
		}
		r := DayRow{MeterID: p.m.ID, Day: p.day, Band: band, Carrier: p.m.Carrier, Conv: Convert(q, &f), Known: sum.known}
		if p.tariff != nil {
			r.Cost = q * p.tariff.Price(band)
			id := p.tariff.ID
			r.TariffID = &id
		}
		out = append(out, r)
	}
	if !some {
		return nil
	}
	return out
}

// ComputeResult says what a computation did.
type ComputeResult struct {
	Days   int `json:"days"`
	Rows   int `json:"rows"`
	Meters int `json:"meters"`
	// Kept is how many days of a meter were left as they were stored, because
	// the history no longer says as much of them.
	Kept int `json:"kept"`
}

// MaxBackfillDays bounds one backfill request.
const MaxBackfillDays = 800

// atOnce is how many days are read in one pass over the history.
const atOnce = 31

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
	keptSince, err := a.readingsSince(ctx)
	if err != nil {
		return res, err
	}
	var days []string
	for d := f; !d.After(t); d = d.AddDate(0, 0, 1) {
		days = append(days, d.Format("2006-01-02"))
	}
	for len(days) > 0 {
		n := min(len(days), atOnce)
		if err := a.computeDays(ctx, oc, days[:n], keptSince, &res); err != nil {
			return res, err
		}
		if err := a.computeVariables(ctx, oc, vars, days[:n], keptSince); err != nil {
			return res, err
		}
		res.Days += n
		days = days[n:]
	}
	return res, nil
}

// readingsSince is the instant before which the readings are no longer kept;
// zero when they are kept for ever.
func (a *Aggregator) readingsSince(ctx context.Context) (time.Time, error) {
	n, err := db.HistorianRetentionDays(ctx, a.DB)
	if err != nil || n <= 0 {
		return time.Time{}, err
	}
	return a.Store.now().AddDate(0, 0, -n), nil
}

func (a *Aggregator) computeDays(ctx context.Context, oc *orgContext, days []string, keptSince time.Time, res *ComputeResult) error {
	var (
		ws     windowSet
		gauges []gauge
	)
	plans, err := a.plan(ctx, oc, days, &ws)
	if err != nil || len(plans) == 0 {
		return err
	}
	for i := range oc.meters {
		gauges = append(gauges, oc.meters[i].gauge())
	}
	got, err := measure(ctx, a.hist, oc.org, gauges, ws.list)
	if err != nil {
		return err
	}
	stored, err := a.storedDays(ctx, oc.org, days)
	if err != nil {
		return err
	}
	var rows []DayRow
	for i := range plans {
		p := &plans[i]
		var known time.Duration
		var rs []DayRow
		if all := got[p.m.gauge()]; all != nil {
			mine := make([]measured, len(p.windows))
			for k, w := range p.windows {
				mine[k] = all[w]
			}
			rs = rowsOf(p, mine, oc.factors)
		}
		for k := range rs {
			known += rs[k].Known
		}
		if keepStored(known, len(rs) > 0, stored[dayKey{p.m.ID, p.day}], p.start.Before(keptSince)) {
			res.Kept++
			continue
		}
		rows = append(rows, rs...)
	}
	res.Rows += len(rows)
	return a.write(ctx, oc.org, rows)
}

// keepStored decides whether a day stays as it is stored. What the history
// says of it now is worth more, late readings and all, unless it says nothing;
// and of a day whose readings are being deleted it may say less than it did.
func keepStored(known time.Duration, some bool, stored time.Duration, old bool) bool {
	switch {
	case stored <= 0:
		return false
	case !some:
		return true
	}
	return old && known < stored-stored/100
}

// storedDays is for how long each stored day of a meter was known.
func (a *Aggregator) storedDays(ctx context.Context, org int, days []string) (map[dayKey]time.Duration, error) {
	rows, err := a.DB.QueryContext(ctx, `SELECT meter_id, to_char(day, 'YYYY-MM-DD'), SUM(buckets) FROM energy_daily
		WHERE org_id = $1 AND day = ANY($2::date[]) GROUP BY meter_id, day`, org, pq.Array(days))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[dayKey]time.Duration{}
	for rows.Next() {
		var k dayKey
		var s int64
		if err := rows.Scan(&k.meter, &k.day, &s); err != nil {
			return nil, err
		}
		out[k] = time.Duration(s) * time.Second
	}
	return out, rows.Err()
}

// write stores meters' days, each whole: a band that a changed calendar no
// longer has leaves no row behind.
func (a *Aggregator) write(ctx context.Context, org int, rows []DayRow) error {
	if len(rows) == 0 {
		return nil
	}
	n := len(rows)
	meters, tariffs := make([]int64, n), make([]sql.NullInt64, n)
	days, bands, carriers := make([]string, n), make([]string, n), make([]string, n)
	known := make([]int64, n)
	var values [7][]float64
	for i := range rows {
		r := &rows[i]
		meters[i], days[i], bands[i], carriers[i] = int64(r.MeterID), r.Day, r.Band, r.Carrier
		if r.TariffID != nil {
			tariffs[i] = sql.NullInt64{Int64: int64(*r.TariffID), Valid: true}
		}
		if known[i] = int64(r.Known.Round(time.Second) / time.Second); known[i] == 0 && r.Known > 0 {
			known[i] = 1
		}
		for k, v := range []float64{r.Conv.Quantity, r.Conv.KWh, r.Conv.PrimaryKWh, r.Conv.TEP, r.Conv.CO2Location, r.Conv.CO2Market, r.Cost} {
			values[k] = append(values[k], v)
		}
	}
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM energy_daily d USING (SELECT DISTINCT * FROM unnest($2::int[], $3::date[])) AS x(meter_id, day)
		WHERE d.org_id = $1 AND d.meter_id = x.meter_id AND d.day = x.day`, org, pq.Array(meters), pq.Array(days)); err != nil {
		return err
	}
	// A backfill and the job may write the same day at the same time.
	if _, err := tx.ExecContext(ctx, `INSERT INTO energy_daily (org_id, meter_id, day, band, carrier, quantity, kwh,
			primary_kwh, tep, co2_location_kg, co2_market_kg, cost, tariff_id, buckets, computed_at)
		SELECT $1, x.*, $2 FROM unnest($3::int[], $4::date[], $5::text[], $6::text[], $7::float8[], $8::float8[], $9::float8[],
			$10::float8[], $11::float8[], $12::float8[], $13::float8[], $14::int[], $15::int[]) AS x
		ON CONFLICT (meter_id, day, band) DO UPDATE SET carrier = EXCLUDED.carrier, quantity = EXCLUDED.quantity, kwh = EXCLUDED.kwh,
			primary_kwh = EXCLUDED.primary_kwh, tep = EXCLUDED.tep, co2_location_kg = EXCLUDED.co2_location_kg,
			co2_market_kg = EXCLUDED.co2_market_kg, cost = EXCLUDED.cost, tariff_id = EXCLUDED.tariff_id,
			buckets = EXCLUDED.buckets, computed_at = EXCLUDED.computed_at`,
		org, a.Store.now(), pq.Array(meters), pq.Array(days), pq.Array(bands), pq.Array(carriers), pq.Array(values[0]), pq.Array(values[1]),
		pq.Array(values[2]), pq.Array(values[3]), pq.Array(values[4]), pq.Array(values[5]), pq.Array(values[6]), pq.Array(tariffs),
		pq.Array(known)); err != nil {
		return err
	}
	return tx.Commit()
}

// computeVariables stores the days' values of the variables computed from a
// tag (a value typed in by hand is kept). Of a day whose readings are being
// deleted the stored value stays.
func (a *Aggregator) computeVariables(ctx context.Context, oc *orgContext, vars []Variable, days []string, keptSince time.Time) error {
	var (
		ids       []int
		counters  []gauge
		stretches []reports.Stretch
		windows   []history.Window
	)
	for i := range vars {
		switch v := &vars[i]; {
		case v.TagID == nil:
		case v.counts():
			counters = append(counters, gauge{*v.TagID, true})
		case v.Source != VarManual:
			ids = append(ids, *v.TagID)
		}
	}
	for _, day := range days {
		start, end, err := DayBounds(day, oc.zones.of(0))
		if err != nil {
			return err
		}
		stretches = append(stretches, reports.Stretch{{From: start, To: end}})
		windows = append(windows, history.Window{From: start, To: end})
	}
	src := &reports.DBSource{DB: a.DB, OrgID: oc.org, Now: a.Store.now}
	figures, err := src.Figures(ctx, uniq(ids), stretches, nil)
	if err != nil {
		return err
	}
	counted, err := measure(ctx, a.hist, oc.org, counters, windows)
	if err != nil {
		return err
	}
	for i := range vars {
		v := &vars[i]
		if v.TagID == nil || v.Source == VarManual {
			continue
		}
		grown, seen := counted[gauge{*v.TagID, true}], figures[*v.TagID]
		for k := range days {
			var (
				val float64
				ok  bool
			)
			switch {
			case v.counts() && grown != nil:
				val, ok = grown[k].quantity, !math.IsNaN(grown[k].quantity)
			case !v.counts() && seen != nil:
				val, ok = oc.variable(v, &seen[k])
			}
			if !ok {
				continue
			}
			if _, err := a.DB.ExecContext(ctx, `INSERT INTO energy_variable_daily (variable_id, org_id, day, value, manual)
				VALUES ($1, $2, $3, $4, FALSE)
				ON CONFLICT (variable_id, day) DO UPDATE SET value = EXCLUDED.value WHERE energy_variable_daily.manual = FALSE AND NOT $5`,
				v.ID, oc.org, days[k], val, windows[k].From.Before(keptSince)); err != nil {
				return err
			}
		}
	}
	return nil
}

// counts reports whether the variable is what a counter went up in the day.
func (v *Variable) counts() bool { return v.Source == VarTag && v.Aggregate == reports.AggDelta }

// variable is a variable's value of a day; false when it is not known.
func (oc *orgContext) variable(v *Variable, f *reports.Figures) (float64, bool) {
	if v.Source == VarTag {
		return f.Of(v.Aggregate)
	}
	t, ok := f.Of(reports.AggAvg)
	if !ok {
		return 0, false
	}
	base := oc.settings.HDDBase
	if v.Source == VarCDD {
		base = oc.settings.CDDBase
	}
	if v.BaseTemp != nil {
		base = *v.BaseTemp
	}
	if v.Source == VarHDD {
		return HeatingDegreeDays(t, base), true
	}
	return CoolingDegreeDays(t, base), true
}
