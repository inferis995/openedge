// Package utility computes the indicators of the Utility pack from the tags'
// history: water balance and minimum night flow of a district, and the
// performance of a photovoltaic plant (IEC 61724-1 basic: performance ratio,
// reference and final yields, availability).
package utility

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	"github.com/lib/pq"
)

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
