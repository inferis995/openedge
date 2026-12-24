package utility

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	"github.com/lib/pq"
)

// LoadSeries reads tags' history in [from, to) and each one's last value
// before from.
func LoadSeries(ctx context.Context, db *sql.DB, ids []int, from, to time.Time) (map[int]*Series, error) {
	out := map[int]*Series{}
	if len(ids) == 0 {
		return out, nil
	}
	arr := make([]int64, len(ids))
	for i, id := range ids {
		arr[i] = int64(id)
		out[id] = &Series{}
	}
	rows, err := db.QueryContext(ctx, `
		SELECT DISTINCT ON (tag_id) tag_id, time, value FROM tag_history
		WHERE tag_id = ANY($1) AND time < $2 AND time > $2 - interval '7 days' AND value IS NOT NULL
		ORDER BY tag_id, time DESC`, pq.Array(arr), from)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int
		var s Sample
		if serr := rows.Scan(&id, &s.T, &s.V); serr != nil {
			_ = rows.Close()
			return nil, serr
		}
		cp := s
		out[id].Prev = &cp
	}
	_ = rows.Close()
	rows, err = db.QueryContext(ctx, `
		SELECT tag_id, time, value FROM tag_history
		WHERE tag_id = ANY($1) AND time >= $2 AND time < $3 AND value IS NOT NULL
		ORDER BY tag_id, time LIMIT 2000000`, pq.Array(arr), from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		var s Sample
		if err := rows.Scan(&id, &s.T, &s.V); err != nil {
			return nil, err
		}
		out[id].Samples = append(out[id].Samples, s)
	}
	return out, rows.Err()
}

// District is a water district.
type District struct {
	ID          int       `json:"id"`
	OrgID       int       `json:"org_id"`
	Name        string    `json:"name"`
	Inputs      []int     `json:"inputs"`
	Outputs     []int     `json:"outputs"`
	Measure     string    `json:"measure"`
	NetTagID    *int      `json:"net_tag_id"`
	NightStart  int       `json:"night_start_min"`
	NightEnd    int       `json:"night_end_min"`
	BucketMin   int       `json:"bucket_min"`
	Threshold   *float64  `json:"mnf_threshold_m3h"`
	TimeZone    string    `json:"time_zone"`
	AlarmOpenID *int      `json:"alarm_event_id"`
	CreatedAt   time.Time `json:"created_at"`
}

const districtCols = `id, org_id, name, inputs, outputs, measure, net_tag_id, night_start_min, night_end_min,
	bucket_min, mnf_threshold_m3h, time_zone, alarm_event_id, created_at`

func scanDistrict(row interface{ Scan(...interface{}) error }, d *District) error {
	var in, out pq.Int64Array
	if err := row.Scan(&d.ID, &d.OrgID, &d.Name, &in, &out, &d.Measure, &d.NetTagID, &d.NightStart, &d.NightEnd,
		&d.BucketMin, &d.Threshold, &d.TimeZone, &d.AlarmOpenID, &d.CreatedAt); err != nil {
		return err
	}
	d.Inputs, d.Outputs = ints(in), ints(out)
	return nil
}

func ints(a []int64) []int {
	out := make([]int, len(a))
	for i, v := range a {
		out[i] = int(v)
	}
	return out
}

// Districts lists an organization's districts (every one with org 0).
func Districts(ctx context.Context, db *sql.DB, org int) ([]District, error) {
	q := `SELECT ` + districtCols + ` FROM water_districts WHERE ($1 = 0 OR org_id = $1) ORDER BY name`
	rows, err := db.QueryContext(ctx, q, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []District{}
	for rows.Next() {
		var d District
		if err := scanDistrict(rows, &d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// LoadDistrict reads one district of org (any with org 0).
func LoadDistrict(ctx context.Context, db *sql.DB, org, id int) (District, error) {
	var d District
	err := scanDistrict(db.QueryRowContext(ctx, `SELECT `+districtCols+` FROM water_districts
		WHERE id = $1 AND ($2 = 0 OR org_id = $2)`, id, org), &d)
	return d, err
}

// Location is the district's zone.
func (d *District) Location() *time.Location {
	if loc, err := time.LoadLocation(d.TimeZone); err == nil {
		return loc
	}
	return time.UTC
}

// NightWindow is the night of a local date: [start, end) on that date.
func (d *District) NightWindow(night time.Time) (time.Time, time.Time) {
	loc := d.Location()
	day := time.Date(night.Year(), night.Month(), night.Day(), 0, 0, 0, 0, loc)
	return day.Add(time.Duration(d.NightStart) * time.Minute), day.Add(time.Duration(d.NightEnd) * time.Minute)
}

func (d *District) series(ctx context.Context, db *sql.DB, from, to time.Time) ([]Series, []Series, error) {
	ids := append(append([]int{}, d.Inputs...), d.Outputs...)
	all, err := LoadSeries(ctx, db, ids, from, to)
	if err != nil {
		return nil, nil, err
	}
	var in, out []Series
	for _, id := range d.Inputs {
		in = append(in, *all[id])
	}
	for _, id := range d.Outputs {
		out = append(out, *all[id])
	}
	return in, out, nil
}

// Balance is the district's water balance over [from, to).
func (d *District) Balance(ctx context.Context, db *sql.DB, from, to time.Time) (Balance, error) {
	in, out, err := d.series(ctx, db, from, to)
	if err != nil {
		return Balance{}, err
	}
	return WaterBalance(in, out, d.Measure, from, to), nil
}

// Night is the minimum night flow of a local date. A district measured by
// totalizers has no flow to take a minimum of: its night flow is the
// volume of each bucket over the bucket's hours.
func (d *District) Night(ctx context.Context, db *sql.DB, night time.Time) (NightFlow, bool, error) {
	from, to := d.NightWindow(night)
	width := time.Duration(d.BucketMin) * time.Minute
	in, out, err := d.series(ctx, db, from, to)
	if err != nil {
		return NightFlow{}, false, err
	}
	if d.Measure == "volume" {
		in, out = rates(in, from, to, width), rates(out, from, to, width)
	}
	nf, ok := MinimumNightFlow(in, out, from, to, width)
	return nf, ok, nil
}

// rates turns totalizers into flows: per bucket, its growth over its hours.
func rates(list []Series, from, to time.Time, width time.Duration) []Series {
	out := make([]Series, len(list))
	for i := range list {
		var s Series
		for a := from; a.Before(to); a = a.Add(width) {
			b := a.Add(width)
			s.Samples = append(s.Samples, Sample{T: a, V: list[i].Increase(a, b) / width.Hours()})
		}
		out[i] = s
	}
	return out
}

// Plant is a photovoltaic plant.
type Plant struct {
	ID              int       `json:"id"`
	OrgID           int       `json:"org_id"`
	Name            string    `json:"name"`
	PeakKWp         float64   `json:"peak_power_kwp"`
	EnergyTagID     *int      `json:"energy_tag_id"`
	EnergyUnit      string    `json:"energy_unit"`
	PowerTagID      *int      `json:"power_tag_id"`
	PowerUnit       string    `json:"power_unit"`
	IrradianceTagID *int      `json:"irradiance_tag_id"`
	ExportTagID     *int      `json:"export_tag_id"`
	ExportUnit      string    `json:"export_unit"`
	ThresholdWm2    float64   `json:"threshold_wm2"`
	CreatedAt       time.Time `json:"created_at"`
}

const plantCols = `id, org_id, name, peak_power_kwp, energy_tag_id, energy_unit, power_tag_id, power_unit,
	irradiance_tag_id, export_tag_id, export_unit, threshold_wm2, created_at`

func scanPlant(row interface{ Scan(...interface{}) error }, p *Plant) error {
	return row.Scan(&p.ID, &p.OrgID, &p.Name, &p.PeakKWp, &p.EnergyTagID, &p.EnergyUnit, &p.PowerTagID, &p.PowerUnit,
		&p.IrradianceTagID, &p.ExportTagID, &p.ExportUnit, &p.ThresholdWm2, &p.CreatedAt)
}

// Plants lists an organization's plants.
func Plants(ctx context.Context, db *sql.DB, org int) ([]Plant, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+plantCols+` FROM pv_plants WHERE ($1 = 0 OR org_id = $1) ORDER BY name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Plant{}
	for rows.Next() {
		var p Plant
		if err := scanPlant(rows, &p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// LoadPlant reads one plant of org (any with org 0).
func LoadPlant(ctx context.Context, db *sql.DB, org, id int) (Plant, error) {
	var p Plant
	err := scanPlant(db.QueryRowContext(ctx, `SELECT `+plantCols+` FROM pv_plants WHERE id = $1 AND ($2 = 0 OR org_id = $2)`,
		id, org), &p)
	return p, err
}

// kilo is the factor to kWh or kW.
func kilo(unit string) float64 {
	switch unit {
	case "W", "Wh":
		return 0.001
	case "MW", "MWh":
		return 1000
	}
	return 1
}

func idOf(p *int) []int {
	if p == nil {
		return nil
	}
	return []int{*p}
}

// Performance computes the plant's performance over [from, to).
func (p *Plant) Performance(ctx context.Context, db *sql.DB, from, to time.Time) (PVPerformance, error) {
	ids := append(append(append(idOf(p.EnergyTagID), idOf(p.PowerTagID)...), idOf(p.IrradianceTagID)...), idOf(p.ExportTagID)...)
	all, err := LoadSeries(ctx, db, ids, from, to)
	if err != nil {
		return PVPerformance{}, err
	}
	return p.compute(all, from, to), nil
}

func (p *Plant) compute(all map[int]*Series, from, to time.Time) PVPerformance {
	var r PVPerformance
	switch {
	case p.EnergyTagID != nil:
		r.EnergyKWh = all[*p.EnergyTagID].Increase(from, to) * kilo(p.EnergyUnit)
	case p.PowerTagID != nil:
		e, _ := all[*p.PowerTagID].Integral(from, to)
		r.EnergyKWh = e * kilo(p.PowerUnit)
	}
	if p.ExportTagID != nil {
		r.ExportKWh = all[*p.ExportTagID].Increase(from, to) * kilo(p.ExportUnit)
	}
	if p.IrradianceTagID != nil {
		h, _ := all[*p.IrradianceTagID].Integral(from, to)
		r.IrradiationKWhM2 = h / 1000
	}
	r.Ratios(p.PeakKWp)
	if p.IrradianceTagID != nil && p.PowerTagID != nil {
		pw := scaled(all[*p.PowerTagID], kilo(p.PowerUnit))
		r.AvailabilityPct, r.SunHours, r.ProducingSunHours = Availability(all[*p.IrradianceTagID], &pw, from, to, p.ThresholdWm2, 0)
	}
	return r
}

func scaled(s *Series, k float64) Series {
	out := Series{}
	if s.Prev != nil {
		v := Sample{T: s.Prev.T, V: s.Prev.V * k}
		out.Prev = &v
	}
	for _, x := range s.Samples {
		out.Samples = append(out.Samples, Sample{T: x.T, V: x.V * k})
	}
	return out
}

// PlantDay is one day of a plant.
type PlantDay struct {
	Day string `json:"day"`
	PVPerformance
}

// Days computes the performance of each local day in [from, to).
func (p *Plant) Days(ctx context.Context, db *sql.DB, from, to time.Time, loc *time.Location) ([]PlantDay, error) {
	ids := append(append(append(idOf(p.EnergyTagID), idOf(p.PowerTagID)...), idOf(p.IrradianceTagID)...), idOf(p.ExportTagID)...)
	all, err := LoadSeries(ctx, db, ids, from, to)
	if err != nil {
		return nil, err
	}
	var out []PlantDay
	f := from.In(loc)
	day := time.Date(f.Year(), f.Month(), f.Day(), 0, 0, 0, 0, loc)
	for ; day.Before(to) && len(out) < 400; day = day.AddDate(0, 0, 1) {
		a, b := day, day.AddDate(0, 0, 1)
		if a.Before(from) {
			a = from
		}
		if b.After(to) {
			b = to
		}
		out = append(out, PlantDay{Day: day.Format("2006-01-02"), PVPerformance: p.compute(all, a, b)})
	}
	return out, nil
}

// ArrivalTracker remembers, per tag, when its last value arrived and the
// time it carried: the remote sites view shows the delay between them.
type ArrivalTracker struct {
	m sync.Map // tag id → Arrival
}

// Arrival is a tag's last value as received.
type Arrival struct {
	At     time.Time
	Source time.Time
}

// Observe records a value of tag id carrying ts (ms since the epoch).
func (a *ArrivalTracker) Observe(id int, ts int64) {
	if a == nil {
		return
	}
	src := time.Time{}
	if ts > 0 {
		src = time.UnixMilli(ts)
	}
	a.m.Store(id, Arrival{At: time.Now(), Source: src})
}

// Kept records a value the broker had kept: when it first arrived is not
// known, and it says less than anything seen arriving. It counts as arrived at
// the time it carries, never later than now.
func (a *ArrivalTracker) Kept(id int, ts int64) {
	if a == nil || ts <= 0 {
		return
	}
	src := time.UnixMilli(ts)
	at := src
	if now := time.Now(); at.After(now) {
		at = now
	}
	a.m.LoadOrStore(id, Arrival{At: at, Source: src})
}

// Get is a tag's last arrival.
func (a *ArrivalTracker) Get(id int) (Arrival, bool) {
	if a == nil {
		return Arrival{}, false
	}
	v, ok := a.m.Load(id)
	if !ok {
		return Arrival{}, false
	}
	return v.(Arrival), true
}

// ErrNotFound is a district or plant not of the organization.
var ErrNotFound = fmt.Errorf("not found")
