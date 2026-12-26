package energy

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/history"
)

// Period is a span of days [From, To), YYYY-MM-DD.
type Period struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// ParsePeriod checks a period of days; to defaults to from + 1 day.
func ParsePeriod(from, to string) (Period, error) {
	f, err := time.Parse("2006-01-02", from)
	if err != nil {
		return Period{}, invalid("from is YYYY-MM-DD")
	}
	if to == "" {
		return Period{From: from, To: f.AddDate(0, 0, 1).Format("2006-01-02")}, nil
	}
	t, err := time.Parse("2006-01-02", to)
	if err != nil {
		return Period{}, invalid("to is YYYY-MM-DD")
	}
	if !t.After(f) {
		return Period{}, invalid("to must be after from (to is excluded)")
	}
	if t.Sub(f) > 3*367*24*time.Hour {
		return Period{}, invalid("at most three years")
	}
	return Period{From: from, To: to}, nil
}

// Amounts sums energy_daily over a period, meter by meter. A meter that
// should have measured something and did not has an amount too: no days, and a
// coverage of nothing.
func (st *Store) Amounts(ctx context.Context, org int, p Period) (map[int]Amount, error) {
	meters, err := st.ListMeters(ctx, org)
	if err != nil {
		return nil, err
	}
	return st.amounts(ctx, org, meters, p)
}

func (st *Store) amounts(ctx context.Context, org int, meters []Meter, p Period) (map[int]Amount, error) {
	rows, err := st.DB.QueryContext(ctx, `
		SELECT meter_id, band, SUM(quantity), SUM(kwh), SUM(primary_kwh), SUM(tep), SUM(co2_location_kg), SUM(co2_market_kg),
		       SUM(cost), COUNT(DISTINCT day) FILTER (WHERE buckets > 0), SUM(buckets)
		FROM energy_daily WHERE org_id = $1 AND day >= $2 AND day < $3
		GROUP BY meter_id, band`, org, p.From, p.To)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out, known := map[int]Amount{}, map[int]time.Duration{}
	for rows.Next() {
		var id, days int
		var seconds int64
		var band string
		var c Conversion
		var cost float64
		if err := rows.Scan(&id, &band, &c.Quantity, &c.KWh, &c.PrimaryKWh, &c.TEP, &c.CO2Location, &c.CO2Market, &cost, &days, &seconds); err != nil {
			return nil, err
		}
		known[id] += time.Duration(seconds) * time.Second
		a := out[id]
		a.Conversion = a.Add(c)
		a.Cost += cost
		if a.ByBand == nil {
			a.ByBand, a.Costs = map[string]float64{}, map[string]float64{}
		}
		a.ByBand[band] += c.Quantity
		a.Costs[band] += cost
		if days > a.Days {
			a.Days = days
		}
		out[id] = a
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, st.cover(ctx, org, meters, p, out, known)
}

// Balance is the meter tree over a period with everything derived from it.
type Balance struct {
	Period      Period                       `json:"period"`
	SiteID      int                          `json:"site_id,omitempty"`
	Roots       []*Node                      `json:"roots"`
	ByCarrier   map[string]Amount            `json:"by_carrier"`
	CostCenters map[string]map[string]Amount `json:"cost_centers"`
	Bands       []string                     `json:"bands"`
	// Totals of the carriers that count (scope 1 and 2): final and primary
	// energy, TEP, CO₂, cost.
	Totals Amount `json:"totals"`
}

// Balance works out the tree of a period; siteID 0 is every site.
func (st *Store) Balance(ctx context.Context, org, siteID int, p Period) (*Balance, error) {
	meters, err := st.ListMeters(ctx, org)
	if err != nil {
		return nil, err
	}
	if siteID > 0 {
		var keep []Meter
		for i := range meters {
			if meters[i].SiteID == siteID {
				keep = append(keep, meters[i])
			}
		}
		meters = keep
	}
	amounts, err := st.amounts(ctx, org, meters, p)
	if err != nil {
		return nil, err
	}
	roots := Tree(meters, amounts)
	b := &Balance{Period: p, SiteID: siteID, Roots: roots, ByCarrier: ByCarrier(roots), CostCenters: CostCenters(roots)}
	if b.Roots == nil {
		b.Roots = []*Node{}
	}
	bands := map[string]bool{}
	for i := range meters {
		for k := range amounts[meters[i].ID].ByBand {
			bands[k] = true
		}
	}
	for k := range bands {
		b.Bands = append(b.Bands, k)
	}
	sort.Strings(b.Bands)
	year := 0
	if t, perr := time.Parse("2006-01-02", p.From); perr == nil {
		year = t.Year()
	}
	fs, err := st.Factors(ctx, org)
	if err != nil {
		return nil, err
	}
	for carrier, a := range b.ByCarrier {
		f, _ := fs.For(carrier, year)
		if f.Scope == 0 {
			continue
		}
		b.Totals = b.Totals.Plus(&Amount{Conversion: a.Conversion, Cost: a.Cost, Coverage: a.Coverage})
	}
	return b, nil
}

// DayEnergy is a set of meters' energy in a day.
type DayEnergy struct {
	Energy float64
	Coverage
	// Whole reports a day that is over and known: one to learn from, or to
	// judge.
	Whole bool
	over  bool
}

// DailyEnergy is the energy of a set of meters day by day over a period:
// in the carrier's unit when they share one (unit is its unit), in kWh
// otherwise. A day of which nothing is known is there, with no KnownHours,
// when a meter should have measured it.
func (st *Store) DailyEnergy(ctx context.Context, org int, meterIDs []int, p Period) (map[string]DayEnergy, string, error) {
	all, err := st.ListMeters(ctx, org)
	if err != nil {
		return nil, "", err
	}
	var meters []Meter
	carriers := map[string]bool{}
	for i := range all {
		if slices.Contains(meterIDs, all[i].ID) {
			meters = append(meters, all[i])
			carriers[all[i].Carrier] = true
		}
	}
	unit := "kWh"
	if len(carriers) == 1 {
		if c, ok := CarrierByKey(meters[0].Carrier); ok {
			unit = c.Unit
		}
	}
	days, err := st.meterDays(ctx, org, meters, p)
	if err != nil {
		return nil, "", err
	}
	out := map[string]DayEnergy{}
	for i := range days {
		d := &days[i]
		sum := out[d.day]
		if len(carriers) == 1 {
			sum.Energy += d.Quantity
		} else {
			sum.Energy += d.KWh
		}
		sum.Coverage = sum.with(&d.Coverage)
		sum.over = d.over
		sum.Whole = d.over && sum.KnownHours > 0 && !sum.incomplete()
		out[d.day] = sum
	}
	return out, unit, nil
}

// variableDays reads variables' values over a period, by variable and day.
func (st *Store) variableDays(ctx context.Context, org int, ids []int, p Period) (map[int]map[string]float64, error) {
	out := map[int]map[string]float64{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := st.DB.QueryContext(ctx, `SELECT variable_id, to_char(day, 'YYYY-MM-DD'), value FROM energy_variable_daily
		WHERE org_id = $1 AND variable_id = ANY($2) AND day >= $3 AND day < $4`, org, pq.Array(ids), p.From, p.To)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		var d string
		var v float64
		if err := rows.Scan(&id, &d, &v); err != nil {
			return nil, err
		}
		if out[id] == nil {
			out[id] = map[string]float64{}
		}
		out[id][d] = v
	}
	return out, rows.Err()
}

// Days lists the days of a period.
func (p Period) Days() []string {
	f, _ := time.Parse("2006-01-02", p.From)
	t, _ := time.Parse("2006-01-02", p.To)
	var out []string
	for d := f; d.Before(t); d = d.AddDate(0, 0, 1) {
		out = append(out, d.Format("2006-01-02"))
	}
	return out
}

// holdManual carries a manual variable's last value forward over the days
// with none (a surface, a number of beds: typed once, valid until changed).
func holdManual(vals map[string]float64, days []string, before *float64) map[string]float64 {
	out := map[string]float64{}
	cur := before
	for _, d := range days {
		if v, ok := vals[d]; ok {
			x := v
			cur = &x
		}
		if cur != nil {
			out[d] = *cur
		}
	}
	return out
}

// lastBefore is a variable's last value before a day.
func (st *Store) lastBefore(ctx context.Context, org, id int, day string) *float64 {
	var v float64
	if err := st.DB.QueryRowContext(ctx, `SELECT value FROM energy_variable_daily WHERE org_id = $1 AND variable_id = $2 AND day < $3
		ORDER BY day DESC LIMIT 1`, org, id, day).Scan(&v); err != nil {
		return nil
	}
	return &v
}

// variableSeries is each variable's value per day over a period, manual
// ones held forward.
func (st *Store) variableSeries(ctx context.Context, org int, ids []int, p Period) (map[int]map[string]float64, error) {
	raw, err := st.variableDays(ctx, org, ids, p)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		v, err := st.GetVariable(ctx, org, id)
		if err != nil {
			return nil, err
		}
		if v.Source == VarManual {
			raw[id] = holdManual(raw[id], p.Days(), st.lastBefore(ctx, org, id, p.From))
		}
	}
	return raw, nil
}

// EnPIPoint is an EnPI on a day.
type EnPIPoint struct {
	Day      string   `json:"day"`
	Energy   float64  `json:"energy"`
	Variable *float64 `json:"variable,omitempty"`
	Value    *float64 `json:"value"`
	Expected *float64 `json:"expected,omitempty"` // the baseline's energy for the day
	Coverage
}

// EnPIReport is an EnPI over a period.
type EnPIReport struct {
	EnPI       EnPI        `json:"enpi"`
	Period     Period      `json:"period"`
	EnergyUnit string      `json:"energy_unit"`
	Points     []EnPIPoint `json:"points"`
	Energy     float64     `json:"energy"`
	Variable   *float64    `json:"variable,omitempty"`
	// Value is the period's EnPI: its energy over its variable.
	Value *float64 `json:"value"`
	// Baseline, when the EnPI has one: the period's expected energy and the
	// EnPI it would have had.
	Expected       *float64 `json:"expected,omitempty"`
	BaselineValue  *float64 `json:"baseline_value,omitempty"`
	ImprovementPct *float64 `json:"improvement_pct,omitempty"`
	Coverage
}

// EnPISeries works out an EnPI day by day over a period.
func (st *Store) EnPISeries(ctx context.Context, org, id int, p Period) (*EnPIReport, error) {
	e, err := st.GetEnPI(ctx, org, id)
	if err != nil {
		return nil, err
	}
	energy, unit, err := st.DailyEnergy(ctx, org, e.MeterIDs, p)
	if err != nil {
		return nil, err
	}
	rep := &EnPIReport{EnPI: *e, Period: p, EnergyUnit: unit, Points: []EnPIPoint{}}
	var vals map[string]float64
	if e.VariableID != nil {
		vs, verr := st.variableSeries(ctx, org, []int{*e.VariableID}, p)
		if verr != nil {
			return nil, verr
		}
		vals = vs[*e.VariableID]
	}
	var expected map[string]float64
	if e.BaselineID != nil {
		if c, cerr := st.BaselineCusum(ctx, org, *e.BaselineID, p); cerr == nil {
			expected = map[string]float64{}
			for i := range c.Points {
				expected[c.Points[i].Day] = c.Points[i].Expected
			}
		}
	}
	for _, d := range p.Days() {
		day := energy[d]
		rep.Coverage = rep.with(&day.Coverage)
		if day.KnownHours == 0 {
			continue
		}
		en := day.Energy
		pt := EnPIPoint{Day: d, Energy: en, Coverage: day.Coverage}
		if e.VariableID == nil {
			pt.Value = &en
		} else if v, ok := vals[d]; ok {
			x := v
			pt.Variable = &x
			if v != 0 {
				r := en / v
				pt.Value = &r
			}
		}
		if x, ok := expected[d]; ok {
			xx := x
			pt.Expected = &xx
		}
		rep.Points = append(rep.Points, pt)
	}
	rep.summarize(e.VariableID != nil)
	return rep, nil
}

// enpiSums is what some of a period's days add up to.
type enpiSums struct {
	energy, variable, expected float64
	days                       int
}

func (s *enpiSums) add(pt *EnPIPoint) {
	s.energy += pt.Energy
	if pt.Variable != nil {
		s.variable += *pt.Variable
	}
	if pt.Expected != nil {
		s.expected += *pt.Expected
	}
	s.days++
}

// summarize works out the period's EnPI and, with a baseline, the EnPI it
// would have had and the improvement. The energy of a day whose variable is not
// known is not spread over the others' variable, and a day the baseline does
// not judge (it is not over, half of it is missing) is no loss: the improvement
// is that of the days it judges.
func (rep *EnPIReport) summarize(normalized bool) {
	var all, valued, judged enpiSums
	for i := range rep.Points {
		pt := &rep.Points[i]
		all.add(pt)
		if normalized && pt.Variable == nil {
			continue
		}
		valued.add(pt)
		if pt.Expected != nil {
			judged.add(pt)
		}
	}
	per := func(energy, variable float64) *float64 {
		if normalized {
			if variable == 0 {
				return nil
			}
			energy /= variable
		}
		return &energy
	}
	rep.Energy = all.energy
	if valued.days == 0 {
		return
	}
	if normalized {
		rep.Variable = &valued.variable
	}
	rep.Value = per(valued.energy, valued.variable)
	if judged.days == 0 {
		return
	}
	rep.Expected = &judged.expected
	rep.BaselineValue = per(judged.expected, judged.variable)
	if judged.expected != 0 {
		imp := (judged.expected - judged.energy) / judged.expected * 100
		rep.ImprovementPct = &imp
	}
}

// training is the rows of a baseline's model.
type training struct {
	days []string
	xs   [][]float64
	ys   []float64
	unit string
	// skipped are the days that are over and are not among them.
	skipped int
}

// trainingData is the days whose energy is known whole, with every variable.
// Half a day of energy is no saving.
func (st *Store) trainingData(ctx context.Context, org int, b *Baseline, p Period) (*training, error) {
	energy, unit, err := st.DailyEnergy(ctx, org, b.MeterIDs, p)
	if err != nil {
		return nil, err
	}
	vars, err := st.variableSeries(ctx, org, b.VariableIDs, p)
	if err != nil {
		return nil, err
	}
	out := &training{unit: unit}
	for _, d := range p.Days() {
		en := energy[d]
		x := make([]float64, 0, len(b.VariableIDs))
		complete := en.Whole
		for _, id := range b.VariableIDs {
			v, ok := vars[id][d]
			if !ok {
				complete = false
				break
			}
			x = append(x, v)
		}
		if !complete {
			if en.over {
				out.skipped++
			}
			continue
		}
		out.days = append(out.days, d)
		out.xs = append(out.xs, x)
		out.ys = append(out.ys, en.Energy)
	}
	return out, nil
}

// SaveBaseline checks a baseline, fits its model on its baseline period and
// stores it with the verdict of the organization's thresholds.
func (st *Store) SaveBaseline(ctx context.Context, org int, b *Baseline) (*Baseline, error) {
	if err := st.checkBaseline(ctx, org, b); err != nil {
		return nil, err
	}
	settings, err := st.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	data, err := st.trainingData(ctx, org, b, Period{From: b.TrainFrom, To: b.TrainTo})
	if err != nil {
		return nil, err
	}
	b.Model, b.Accepted, b.Reason = nil, false, ""
	m, ferr := Fit(data.xs, data.ys)
	if ferr != nil {
		b.Reason = fmt.Sprintf("%v (%d days with energy and every variable)", ferr, len(data.ys))
	} else {
		b.Model = m
		b.Accepted, b.Reason = settings.Thresholds().Accepts(m)
	}
	return st.saveBaselineRow(ctx, org, b)
}

// Refit fits a baseline's model again (after a backfill, or a change of the
// thresholds).
func (st *Store) Refit(ctx context.Context, org, id int) (*Baseline, error) {
	b, err := st.GetBaseline(ctx, org, id)
	if err != nil {
		return nil, err
	}
	return st.SaveBaseline(ctx, org, b)
}

// CusumReport is a baseline over a reporting period.
type CusumReport struct {
	Baseline Baseline `json:"baseline"`
	Period   Period   `json:"period"`
	Unit     string   `json:"unit"`
	// SkippedDays are the days of the period left out, because their energy or
	// a variable is not known.
	SkippedDays int `json:"skipped_days"`
	CusumSummary
}

// BaselineCusum judges a period against a baseline's model, day by day.
// The period is clipped to start at the baseline's report_from.
func (st *Store) BaselineCusum(ctx context.Context, org, id int, p Period) (*CusumReport, error) {
	b, err := st.GetBaseline(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if b.Model == nil {
		return nil, invalid("baseline %q has no model: %s", b.Name, b.Reason)
	}
	if p.From < b.ReportFrom {
		p.From = b.ReportFrom
	}
	if p.To <= p.From {
		return &CusumReport{Baseline: *b, Period: p, CusumSummary: Cusum(nil, nil, nil)}, nil
	}
	data, err := st.trainingData(ctx, org, b, p)
	if err != nil {
		return nil, err
	}
	exp := make([]float64, len(data.ys))
	for i := range data.xs {
		exp[i] = b.Model.Predict(data.xs[i])
	}
	b.Unit = data.unit
	return &CusumReport{Baseline: *b, Period: p, Unit: data.unit, SkippedDays: data.skipped, CusumSummary: Cusum(data.days, data.ys, exp)}, nil
}

// CO2Row is a carrier's year (or period) on a site, for the inventory.
type CO2Row struct {
	SiteID      int     `json:"site_id"`
	Site        string  `json:"site"`
	Carrier     string  `json:"carrier"`
	Unit        string  `json:"unit"`
	Scope       int     `json:"scope"`
	Quantity    float64 `json:"quantity"`
	KWh         float64 `json:"kwh"`
	PrimaryKWh  float64 `json:"primary_kwh"`
	TEP         float64 `json:"tep"`
	CO2Location float64 `json:"co2_location_kg"`
	CO2Market   float64 `json:"co2_market_kg"`
	Source      string  `json:"source"`
	Coverage
}

// CO2Inventory is Scope 1 and 2 over a period.
type CO2Inventory struct {
	Period Period   `json:"period"`
	Rows   []CO2Row `json:"rows"`
	// Totals in tonnes of CO₂.
	Scope1         float64 `json:"scope1_t"`
	Scope2Location float64 `json:"scope2_location_t"`
	Scope2Market   float64 `json:"scope2_market_t"`
	KWh            float64 `json:"kwh"`
	PrimaryKWh     float64 `json:"primary_kwh"`
	TEP            float64 `json:"tep"`
	Coverage               // of the carriers that count
}

// CO2 works out the inventory of a period from the roots of the meter tree
// (a sub-meter's energy is already in its parent's), site by site and
// carrier by carrier.
func (st *Store) CO2(ctx context.Context, org int, p Period) (*CO2Inventory, error) {
	covered, err := st.rootCoverage(ctx, org, p)
	if err != nil {
		return nil, err
	}
	rows, err := st.DB.QueryContext(ctx, `
		SELECT m.site_id, s.name, COALESCE(d.carrier, m.carrier), COALESCE(SUM(d.quantity), 0), COALESCE(SUM(d.kwh), 0),
		       COALESCE(SUM(d.primary_kwh), 0), COALESCE(SUM(d.tep), 0), COALESCE(SUM(d.co2_location_kg), 0), COALESCE(SUM(d.co2_market_kg), 0)
		FROM energy_meters m JOIN sites s ON s.id = m.site_id
		LEFT JOIN energy_daily d ON d.meter_id = m.id AND d.org_id = $1 AND d.day >= $2 AND d.day < $3
		WHERE m.org_id = $1 AND m.parent_id IS NULL AND (d.meter_id IS NOT NULL OR m.enabled AND m.tag_id IS NOT NULL)
		GROUP BY 1, 2, 3 ORDER BY 2, 3`, org, p.From, p.To)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	fs, err := st.Factors(ctx, org)
	if err != nil {
		return nil, err
	}
	year := 0
	if t, perr := time.Parse("2006-01-02", p.From); perr == nil {
		year = t.Year()
	}
	inv := &CO2Inventory{Period: p, Rows: []CO2Row{}}
	for rows.Next() {
		var r CO2Row
		if err := rows.Scan(&r.SiteID, &r.Site, &r.Carrier, &r.Quantity, &r.KWh, &r.PrimaryKWh, &r.TEP, &r.CO2Location, &r.CO2Market); err != nil {
			return nil, err
		}
		f, _ := fs.For(r.Carrier, year)
		r.Scope, r.Source, r.Coverage = f.Scope, f.Source, covered[siteCarrier{r.SiteID, r.Carrier}]
		if c, ok := CarrierByKey(r.Carrier); ok {
			r.Unit = c.Unit
		}
		inv.add(&r)
	}
	return inv, rows.Err()
}

func (inv *CO2Inventory) add(r *CO2Row) {
	inv.Rows = append(inv.Rows, *r)
	switch r.Scope {
	case 1:
		inv.Scope1 += r.CO2Location / 1000
	case 2:
		inv.Scope2Location += r.CO2Location / 1000
		inv.Scope2Market += r.CO2Market / 1000
	}
	if r.Scope > 0 {
		inv.KWh += r.KWh
		inv.PrimaryKWh += r.PrimaryKWh
		inv.TEP += r.TEP
		inv.Coverage = inv.with(&r.Coverage)
	}
}

// of is the inventory of one site.
func (inv *CO2Inventory) of(siteID int) *CO2Inventory {
	out := &CO2Inventory{Period: inv.Period, Rows: []CO2Row{}}
	for i := range inv.Rows {
		if inv.Rows[i].SiteID == siteID {
			out.add(&inv.Rows[i])
		}
	}
	return out
}

type siteCarrier struct {
	site    int
	carrier string
}

// rootCoverage is how much of a period the roots of the tree know, by site
// and carrier.
func (st *Store) rootCoverage(ctx context.Context, org int, p Period) (map[siteCarrier]Coverage, error) {
	meters, err := st.ListMeters(ctx, org)
	if err != nil {
		return nil, err
	}
	amounts, err := st.amounts(ctx, org, meters, p)
	if err != nil {
		return nil, err
	}
	out := map[siteCarrier]Coverage{}
	for i := range meters {
		if m := &meters[i]; m.ParentID == nil {
			k := siteCarrier{m.SiteID, m.Carrier}
			c, a := out[k], amounts[m.ID]
			out[k] = c.with(&a.Coverage)
		}
	}
	return out, nil
}

// Peak is a quarter hour's average power on a meter.
type Peak struct {
	MeterID       int       `json:"meter_id"`
	Meter         string    `json:"meter"`
	QuarterStart  time.Time `json:"quarter_start"`
	AverageKW     float64   `json:"average_kw"`
	MaxForecastKW float64   `json:"max_forecast_kw"`
	ThresholdKW   *float64  `json:"threshold_kw"`
	Exceeded      bool      `json:"exceeded"`
	AlarmEventID  *int      `json:"alarm_event_id"`
}

// Peaks lists the recorded quarter hours of a period, highest first.
func (st *Store) Peaks(ctx context.Context, org, meterID int, from, to time.Time, limit int) ([]Peak, error) {
	if limit <= 0 || limit > 5000 {
		limit = 100
	}
	rows, err := st.DB.QueryContext(ctx, `
		SELECT p.meter_id, m.name, p.quarter_start, p.average_kw, p.max_forecast_kw, p.threshold_kw, p.exceeded, p.alarm_event_id
		FROM energy_peaks p JOIN energy_meters m ON m.id = p.meter_id
		WHERE p.org_id = $1 AND m.org_id = $1 AND ($2 = 0 OR p.meter_id = $2) AND p.quarter_start >= $3 AND p.quarter_start < $4
		ORDER BY p.average_kw DESC, p.quarter_start DESC LIMIT $5`, org, meterID, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Peak{}
	for rows.Next() {
		var p Peak
		var t sql.NullFloat64
		var a sql.NullInt64
		if err := rows.Scan(&p.MeterID, &p.Meter, &p.QuarterStart, &p.AverageKW, &p.MaxForecastKW, &t, &p.Exceeded, &a); err != nil {
			return nil, err
		}
		p.ThresholdKW = floatPtr(t)
		p.AlarmEventID = intPtr(a)
		out = append(out, p)
	}
	return out, rows.Err()
}

// ProfilePoint is a quarter hour of a meter's day.
type ProfilePoint struct {
	Start     time.Time `json:"start"`
	Quantity  *float64  `json:"quantity"`   // in the carrier's unit, nil: not known
	AverageKW *float64  `json:"average_kw"` // an electricity meter's, over the time that is known
	// KnownS is for how many seconds of the quarter the meter's reading is
	// known.
	KnownS float64 `json:"known_s"`
}

// Profile is a meter's 15-minute profile over one day. A counter read less
// often than that is spread over the time between its readings; what comes
// after the last one is not known yet.
func (st *Store) Profile(ctx context.Context, org, meterID int, day string, loc *time.Location) ([]ProfilePoint, error) {
	m, err := st.GetMeter(ctx, org, meterID)
	if err != nil {
		return nil, err
	}
	if m.TagID == nil {
		return nil, invalid("meter %q is bound to no tag", m.Name)
	}
	start, end, err := DayBounds(day, loc)
	if err != nil {
		return nil, invalid("%v", err)
	}
	windows := quarters(start, end)
	got, err := measure(ctx, history.NewAt(st.DB, st.now), org, []gauge{m.gauge()}, windows)
	if err != nil {
		return nil, err
	}
	out := make([]ProfilePoint, len(windows))
	for i, w := range windows {
		out[i].Start = w.From
		if q := got[m.gauge()]; q != nil {
			out[i].fill(m, &q[i])
		}
	}
	return out, nil
}

func (p *ProfilePoint) fill(m *Meter, q *measured) {
	if math.IsNaN(q.quantity) || q.read <= 0 {
		return
	}
	v := q.quantity * m.Multiplier
	p.Quantity, p.KnownS = &v, q.read.Seconds()
	if m.Carrier == Electricity {
		kw := v / q.read.Hours()
		p.AverageKW = &kw
	}
}

// quarters are the quarter hours from start to end.
func quarters(start, end time.Time) []history.Window {
	var out []history.Window
	for t := start; t.Before(end); t = t.Add(Quarter) {
		out = append(out, history.Window{From: t, To: t.Add(Quarter)})
	}
	return out
}
