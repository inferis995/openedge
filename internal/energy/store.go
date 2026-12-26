package energy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// ValidationError is a request the store refuses (400).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...interface{}) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

// ErrNotFound is a row that is not there or not the organization's (404).
var ErrNotFound = errors.New("not found")

// ErrInUse is a row something else still needs (409).
var ErrInUse = errors.New("in use")

// Store reads and writes the pack's tables. Every method takes the
// organization and every query is scoped by it.
type Store struct {
	DB *sql.DB
	// Now is the clock (time.Now when nil): nothing is known after it.
	Now func() time.Time
}

func (st *Store) now() time.Time {
	if st.Now != nil {
		return st.Now()
	}
	return time.Now()
}

const orgTagJoin = `
	JOIN gateways g ON g.id = t.gateway_id
	JOIN areas a ON a.id = g.area_id
	JOIN sites s ON s.id = a.site_id`

// ---- settings ---------------------------------------------------------------

// Settings are an organization's energy settings.
type Settings struct {
	// Calendar cuts the days into bands for a meter whose carrier has no
	// tariff: a preset key or calendar:<id>.
	Calendar        string  `json:"calendar"`
	HDDBase         float64 `json:"hdd_base"`
	CDDBase         float64 `json:"cdd_base"`
	R2Min           float64 `json:"r2_min"`
	CVRMSEMax       float64 `json:"cv_rmse_max"`
	PeakEnabled     bool    `json:"peak_enabled"`
	PeakMinElapsedS int     `json:"peak_min_elapsed_s"`
}

// DefaultSettings are an organization's settings until it changes them.
func DefaultSettings() Settings {
	return Settings{Calendar: "it-arera-f123", HDDBase: 18, CDDBase: 22, R2Min: DefaultThresholds.R2Min,
		CVRMSEMax: DefaultThresholds.CVRMSEMax, PeakEnabled: true, PeakMinElapsedS: 120}
}

// Thresholds of the settings.
func (s Settings) Thresholds() Thresholds { return Thresholds{R2Min: s.R2Min, CVRMSEMax: s.CVRMSEMax} }

// Validate checks the settings.
func (s *Settings) Validate() error {
	if s.Calendar == "" {
		s.Calendar = "it-arera-f123"
	}
	if !strings.HasPrefix(s.Calendar, "calendar:") {
		if _, ok := reports.Presets[s.Calendar]; !ok {
			return fmt.Errorf("unknown calendar %q", s.Calendar)
		}
	}
	if s.HDDBase < -30 || s.HDDBase > 40 || s.CDDBase < -30 || s.CDDBase > 50 {
		return fmt.Errorf("base temperatures out of range")
	}
	if s.R2Min < 0 || s.R2Min > 1 || s.CVRMSEMax <= 0 || s.CVRMSEMax > 5 {
		return fmt.Errorf("r2_min is 0 to 1, cv_rmse_max greater than 0 (0.2 = 20 %%)")
	}
	if s.PeakMinElapsedS < 0 || s.PeakMinElapsedS > 840 {
		return fmt.Errorf("peak_min_elapsed_s is 0 to 840")
	}
	return nil
}

// GetSettings reads an organization's settings (the defaults when none).
func (st *Store) GetSettings(ctx context.Context, org int) (Settings, error) {
	s := DefaultSettings()
	err := st.DB.QueryRowContext(ctx, `SELECT calendar, hdd_base, cdd_base, r2_min, cv_rmse_max, peak_enabled, peak_min_elapsed_s
		FROM energy_settings WHERE org_id = $1`, org).
		Scan(&s.Calendar, &s.HDDBase, &s.CDDBase, &s.R2Min, &s.CVRMSEMax, &s.PeakEnabled, &s.PeakMinElapsedS)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultSettings(), nil
	}
	return s, err
}

// PutSettings stores an organization's settings.
func (st *Store) PutSettings(ctx context.Context, org int, s Settings) error {
	if err := s.Validate(); err != nil {
		return invalid("%v", err)
	}
	if err := st.checkCalendar(ctx, org, s.Calendar); err != nil {
		return err
	}
	_, err := st.DB.ExecContext(ctx, `
		INSERT INTO energy_settings (org_id, calendar, hdd_base, cdd_base, r2_min, cv_rmse_max, peak_enabled, peak_min_elapsed_s, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
		ON CONFLICT (org_id) DO UPDATE SET calendar = EXCLUDED.calendar, hdd_base = EXCLUDED.hdd_base,
			cdd_base = EXCLUDED.cdd_base, r2_min = EXCLUDED.r2_min, cv_rmse_max = EXCLUDED.cv_rmse_max,
			peak_enabled = EXCLUDED.peak_enabled, peak_min_elapsed_s = EXCLUDED.peak_min_elapsed_s, updated_at = now()`,
		org, s.Calendar, s.HDDBase, s.CDDBase, s.R2Min, s.CVRMSEMax, s.PeakEnabled, s.PeakMinElapsedS)
	return err
}

func (st *Store) checkCalendar(ctx context.Context, org int, ref string) error {
	if !strings.HasPrefix(ref, "calendar:") {
		return nil
	}
	id, err := strconv.Atoi(strings.TrimPrefix(ref, "calendar:"))
	if err != nil {
		return invalid("calendar %q: want calendar:<id>", ref)
	}
	if _, err := (&reports.Store{DB: st.DB}).GetCalendar(ctx, org, id); err != nil {
		return invalid("calendar %d is not one of this organization's", id)
	}
	return nil
}

// ---- meters -----------------------------------------------------------------

const meterCols = `id, org_id, site_id, area_id, parent_id, name, code, kind, carrier, tag_id, mode, multiplier,
	power_tag_id, cost_center, contracted_kw, peak_threshold_kw, enabled, notes`

func scanMeter(sc interface{ Scan(...interface{}) error }) (Meter, error) {
	var m Meter
	var area, parent, tag, ptag sql.NullInt64
	var contracted, threshold sql.NullFloat64
	err := sc.Scan(&m.ID, &m.OrgID, &m.SiteID, &area, &parent, &m.Name, &m.Code, &m.Kind, &m.Carrier, &tag, &m.Mode,
		&m.Multiplier, &ptag, &m.CostCenter, &contracted, &threshold, &m.Enabled, &m.Notes)
	m.AreaID, m.ParentID, m.TagID, m.PowerTagID = intPtr(area), intPtr(parent), intPtr(tag), intPtr(ptag)
	m.ContractedKW, m.PeakThresholdKW = floatPtr(contracted), floatPtr(threshold)
	return m, err
}

func intPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	x := int(v.Int64)
	return &x
}

func floatPtr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	x := v.Float64
	return &x
}

// ListMeters lists the organization's meters (every one, enabled or not).
func (st *Store) ListMeters(ctx context.Context, org int) ([]Meter, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+meterCols+` FROM energy_meters WHERE org_id = $1 ORDER BY name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Meter{}
	for rows.Next() {
		m, err := scanMeter(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetMeter reads one meter of the organization.
func (st *Store) GetMeter(ctx context.Context, org, id int) (*Meter, error) {
	m, err := scanMeter(st.DB.QueryRowContext(ctx, `SELECT `+meterCols+` FROM energy_meters WHERE org_id = $1 AND id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// tagDriver is the driver type of the organization's tag ("" and false when
// the tag is not the organization's).
func (st *Store) tagDriver(ctx context.Context, org, tag int) (string, bool) {
	var dt string
	err := st.DB.QueryRowContext(ctx, `SELECT g.driver_type FROM tags t`+orgTagJoin+` WHERE t.id = $1 AND s.org_id = $2`, tag, org).Scan(&dt)
	return dt, err == nil
}

// SaveMeter creates (ID 0) or replaces a meter after checking that its site,
// area, tags and parent are the organization's and that the tree stays a
// tree within one carrier and one site.
func (st *Store) SaveMeter(ctx context.Context, org int, m *Meter) (*Meter, error) {
	m.OrgID = org
	m.Normalize()
	if err := m.Validate(); err != nil {
		return nil, invalid("%v", err)
	}
	if err := st.checkMeterRefs(ctx, org, m); err != nil {
		return nil, err
	}
	if m.ID > 0 {
		if _, err := st.GetMeter(ctx, org, m.ID); err != nil {
			return nil, err
		}
	}
	all, err := st.ListMeters(ctx, org)
	if err != nil {
		return nil, err
	}
	probe := *m
	if probe.ID == 0 {
		probe.ID = -1
	}
	replaced := false
	for i := range all {
		if all[i].ID == probe.ID {
			all[i] = probe
			replaced = true
		}
	}
	if !replaced {
		all = append(all, probe)
	}
	if terr := CheckTree(all); terr != nil {
		return nil, invalid("%v", terr)
	}
	args := []interface{}{org, m.SiteID, m.AreaID, m.ParentID, m.Name, m.Code, m.Kind, m.Carrier, m.TagID, m.Mode,
		m.Multiplier, m.PowerTagID, m.CostCenter, m.ContractedKW, m.PeakThresholdKW, m.Enabled, m.Notes}
	var id int
	if m.ID == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO energy_meters (org_id, site_id, area_id, parent_id, name, code, kind,
			carrier, tag_id, mode, multiplier, power_tag_id, cost_center, contracted_kw, peak_threshold_kw, enabled, notes)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) RETURNING id`, args...).Scan(&id)
	} else {
		args = append(args, m.ID)
		err = st.DB.QueryRowContext(ctx, `UPDATE energy_meters SET site_id=$2, area_id=$3, parent_id=$4, name=$5, code=$6,
			kind=$7, carrier=$8, tag_id=$9, mode=$10, multiplier=$11, power_tag_id=$12, cost_center=$13, contracted_kw=$14,
			peak_threshold_kw=$15, enabled=$16, notes=$17, updated_at=now() WHERE org_id=$1 AND id=$18 RETURNING id`, args...).Scan(&id)
	}
	if uniqueViolation(err) {
		return nil, invalid("a meter named %q exists already", m.Name)
	}
	if err != nil {
		return nil, err
	}
	return st.GetMeter(ctx, org, id)
}

// checkMeterRefs checks that a meter's site, area and tags are the
// organization's, and that a virtual meter reads a calculated tag.
func (st *Store) checkMeterRefs(ctx context.Context, org int, m *Meter) error {
	var n int
	if err := st.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sites WHERE id = $1 AND org_id = $2`, m.SiteID, org).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return invalid("site %d is not one of this organization's", m.SiteID)
	}
	if m.AreaID != nil {
		if err := st.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM areas WHERE id = $1 AND site_id = $2`, *m.AreaID, m.SiteID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return invalid("area %d is not an area of site %d", *m.AreaID, m.SiteID)
		}
	}
	if m.TagID != nil {
		dt, ok := st.tagDriver(ctx, org, *m.TagID)
		if !ok {
			return invalid("tag %d is not one of this organization's", *m.TagID)
		}
		if m.Kind == KindVirtual && dt != "CALCULATED" {
			return invalid("a virtual meter is bound to a calculated tag: tag %d is not one", *m.TagID)
		}
	}
	if m.PowerTagID != nil {
		if _, ok := st.tagDriver(ctx, org, *m.PowerTagID); !ok {
			return invalid("tag %d is not one of this organization's", *m.PowerTagID)
		}
	}
	return nil
}

func uniqueViolation(err error) bool {
	var pe *pq.Error
	return errors.As(err, &pe) && pe.Code == "23505"
}

// DeleteMeter deletes a meter with its daily figures and peaks, and clears its
// peak alarm. A meter with sub-meters is refused: move or delete them first.
func (st *Store) DeleteMeter(ctx context.Context, org, id int) error {
	var n int
	if err := st.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM energy_meters WHERE org_id = $1 AND parent_id = $2`, org, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrInUse
	}
	// One statement: every part of it sees the rows as they were before.
	err := st.DB.QueryRowContext(ctx, `WITH gone AS (DELETE FROM energy_meters WHERE org_id = $1 AND id = $2 RETURNING id),
		cleared AS (UPDATE alarm_events SET status = 'CLEARED', clear_time = NOW() WHERE clear_time IS NULL
			AND id IN (SELECT s.alarm_event_id FROM energy_peak_state s JOIN gone g ON g.id = s.meter_id))
		SELECT COUNT(*) FROM gone`, org, id).Scan(&n)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- factors ----------------------------------------------------------------

const factorCols = `id, org_id, carrier, year, kwh_per_unit, primary_factor, tep_per_unit, co2_location_kg, co2_market_kg, scope, source`

func scanFactor(sc interface{ Scan(...interface{}) error }) (Factor, error) {
	var f Factor
	var org sql.NullInt64
	var mkt sql.NullFloat64
	err := sc.Scan(&f.ID, &org, &f.Carrier, &f.Year, &f.KWhPerUnit, &f.PrimaryFactor, &f.TEPPerUnit, &f.CO2Location, &mkt, &f.Scope, &f.Source)
	f.OrgID = intPtr(org)
	f.CO2Market = floatPtr(mkt)
	return f, err
}

// ListFactors lists the platform's factors and the organization's own.
func (st *Store) ListFactors(ctx context.Context, org int) ([]Factor, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+factorCols+` FROM energy_factors
		WHERE org_id IS NULL OR org_id = $1 ORDER BY carrier, year, org_id NULLS FIRST`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Factor{}
	for rows.Next() {
		f, err := scanFactor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Factors is the organization's factor set.
func (st *Store) Factors(ctx context.Context, org int) (*FactorSet, error) {
	rows, err := st.ListFactors(ctx, org)
	if err != nil {
		return nil, err
	}
	return NewFactorSet(rows), nil
}

// SaveFactor stores the organization's own factor for a carrier and a year
// (org nil: the platform's default, for the global administrator).
func (st *Store) SaveFactor(ctx context.Context, org *int, f *Factor) (*Factor, error) {
	f.OrgID = org
	if err := f.Validate(); err != nil {
		return nil, invalid("%v", err)
	}
	row := st.DB.QueryRowContext(ctx, `
		INSERT INTO energy_factors (org_id, carrier, year, kwh_per_unit, primary_factor, tep_per_unit, co2_location_kg,
			co2_market_kg, scope, source, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10, now())
		ON CONFLICT ((COALESCE(org_id, 0)), carrier, year) DO UPDATE SET kwh_per_unit = EXCLUDED.kwh_per_unit,
			primary_factor = EXCLUDED.primary_factor, tep_per_unit = EXCLUDED.tep_per_unit,
			co2_location_kg = EXCLUDED.co2_location_kg, co2_market_kg = EXCLUDED.co2_market_kg, scope = EXCLUDED.scope,
			source = EXCLUDED.source, updated_at = now()
		RETURNING `+factorCols, org, f.Carrier, f.Year, f.KWhPerUnit, f.PrimaryFactor, f.TEPPerUnit, f.CO2Location,
		f.CO2Market, f.Scope, f.Source)
	out, err := scanFactor(row)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteFactor removes one of the organization's own factors: the
// platform's default applies again.
func (st *Store) DeleteFactor(ctx context.Context, org, id int) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM energy_factors WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- tariffs ----------------------------------------------------------------

const tariffCols = `id, org_id, site_id, name, carrier, calendar, COALESCE(to_char(valid_from, 'YYYY-MM-DD'), ''),
	COALESCE(to_char(valid_to, 'YYYY-MM-DD'), ''), prices, fixed_per_unit, currency`

func scanTariff(sc interface{ Scan(...interface{}) error }) (Tariff, error) {
	var t Tariff
	var site sql.NullInt64
	var prices []byte
	err := sc.Scan(&t.ID, &t.OrgID, &site, &t.Name, &t.Carrier, &t.Calendar, &t.ValidFrom, &t.ValidTo, &prices, &t.FixedPerUnit, &t.Currency)
	if err != nil {
		return t, err
	}
	t.SiteID = intPtr(site)
	t.Prices = map[string]float64{}
	_ = json.Unmarshal(prices, &t.Prices)
	return t, nil
}

// ListTariffs lists the organization's tariffs.
func (st *Store) ListTariffs(ctx context.Context, org int) ([]Tariff, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+tariffCols+` FROM energy_tariffs WHERE org_id = $1 ORDER BY carrier, valid_from NULLS FIRST, name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Tariff{}
	for rows.Next() {
		t, err := scanTariff(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetTariff reads one tariff.
func (st *Store) GetTariff(ctx context.Context, org, id int) (*Tariff, error) {
	t, err := scanTariff(st.DB.QueryRowContext(ctx, `SELECT `+tariffCols+` FROM energy_tariffs WHERE org_id = $1 AND id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func nullDate(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

// SaveTariff creates (ID 0) or replaces a tariff.
func (st *Store) SaveTariff(ctx context.Context, org int, t *Tariff) (*Tariff, error) {
	t.OrgID = org
	t.Normalize()
	if err := t.Validate(); err != nil {
		return nil, invalid("%v", err)
	}
	if err := st.checkCalendar(ctx, org, t.Calendar); err != nil {
		return nil, err
	}
	if t.SiteID != nil {
		var n int
		if err := st.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sites WHERE id = $1 AND org_id = $2`, *t.SiteID, org).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, invalid("site %d is not one of this organization's", *t.SiteID)
		}
	}
	prices, _ := json.Marshal(t.Prices)
	args := []interface{}{org, t.SiteID, t.Name, t.Carrier, t.Calendar, nullDate(t.ValidFrom), nullDate(t.ValidTo), prices, t.FixedPerUnit, t.Currency}
	var id int
	var err error
	if t.ID == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO energy_tariffs (org_id, site_id, name, carrier, calendar, valid_from, valid_to,
			prices, fixed_per_unit, currency) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, args...).Scan(&id)
	} else {
		args = append(args, t.ID)
		err = st.DB.QueryRowContext(ctx, `UPDATE energy_tariffs SET site_id=$2, name=$3, carrier=$4, calendar=$5, valid_from=$6,
			valid_to=$7, prices=$8, fixed_per_unit=$9, currency=$10, updated_at=now() WHERE org_id=$1 AND id=$11 RETURNING id`, args...).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
	}
	if uniqueViolation(err) {
		return nil, invalid("a tariff named %q exists already", t.Name)
	}
	if err != nil {
		return nil, err
	}
	return st.GetTariff(ctx, org, id)
}

// DeleteTariff deletes a tariff. The costs already computed stay until the
// days are computed again.
func (st *Store) DeleteTariff(ctx context.Context, org, id int) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM energy_tariffs WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- variables ----------------------------------------------------------------

// Variable sources.
const (
	VarManual = "manual" // typed in, day by day
	VarTag    = "tag"    // a tag's daily aggregate (production counter: delta)
	VarHDD    = "hdd"    // heating degree-days from an outdoor temperature tag
	VarCDD    = "cdd"    // cooling degree-days from an outdoor temperature tag
)

// Variable is something that explains consumption, one value a day: the
// normalizing variable of an EnPI (pieces, m², people) or a driver of a
// baseline (degree-days, production).
type Variable struct {
	ID        int      `json:"id"`
	OrgID     int      `json:"org_id"`
	Name      string   `json:"name"`
	Unit      string   `json:"unit"`
	Source    string   `json:"source"`
	TagID     *int     `json:"tag_id"`
	Aggregate string   `json:"aggregate"` // for tag: delta, integral, avg, sum, max, min, last
	BaseTemp  *float64 `json:"base_temp"` // for hdd/cdd; the settings' when empty
}

// Validate checks a variable alone.
func (v *Variable) Validate() error {
	v.Name = strings.TrimSpace(v.Name)
	if v.Name == "" || len(v.Name) > 120 || len(v.Unit) > 32 {
		return fmt.Errorf("a variable needs a name of 1 to 120 characters (unit at most 32)")
	}
	switch v.Source {
	case VarManual:
		v.TagID = nil
	case VarTag:
		if v.TagID == nil {
			return fmt.Errorf("a tag variable needs its tag")
		}
		if v.Aggregate == "" {
			v.Aggregate = reports.AggDelta
		}
		ok := false
		for _, a := range []string{reports.AggDelta, reports.AggIntegral, reports.AggAvg, reports.AggSum, reports.AggMax, reports.AggMin, reports.AggLast} {
			ok = ok || a == v.Aggregate
		}
		if !ok {
			return fmt.Errorf("aggregate is delta, integral, avg, sum, max, min or last")
		}
	case VarHDD, VarCDD:
		if v.TagID == nil {
			return fmt.Errorf("degree-days need the outdoor temperature tag")
		}
		if v.Unit == "" {
			v.Unit = "GG"
		}
	default:
		return fmt.Errorf("source is manual, tag, hdd or cdd")
	}
	return nil
}

const variableCols = `id, org_id, name, unit, source, tag_id, aggregate, base_temp`

func scanVariable(sc interface{ Scan(...interface{}) error }) (Variable, error) {
	var v Variable
	var tag sql.NullInt64
	var base sql.NullFloat64
	err := sc.Scan(&v.ID, &v.OrgID, &v.Name, &v.Unit, &v.Source, &tag, &v.Aggregate, &base)
	v.TagID, v.BaseTemp = intPtr(tag), floatPtr(base)
	return v, err
}

// ListVariables lists the organization's variables.
func (st *Store) ListVariables(ctx context.Context, org int) ([]Variable, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+variableCols+` FROM energy_variables WHERE org_id = $1 ORDER BY name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Variable{}
	for rows.Next() {
		v, err := scanVariable(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetVariable reads one variable.
func (st *Store) GetVariable(ctx context.Context, org, id int) (*Variable, error) {
	v, err := scanVariable(st.DB.QueryRowContext(ctx, `SELECT `+variableCols+` FROM energy_variables WHERE org_id = $1 AND id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// SaveVariable creates (ID 0) or replaces a variable.
func (st *Store) SaveVariable(ctx context.Context, org int, v *Variable) (*Variable, error) {
	if err := v.Validate(); err != nil {
		return nil, invalid("%v", err)
	}
	if v.TagID != nil {
		if _, ok := st.tagDriver(ctx, org, *v.TagID); !ok {
			return nil, invalid("tag %d is not one of this organization's", *v.TagID)
		}
	}
	var id int
	var err error
	if v.ID == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO energy_variables (org_id, name, unit, source, tag_id, aggregate, base_temp)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, org, v.Name, v.Unit, v.Source, v.TagID, v.Aggregate, v.BaseTemp).Scan(&id)
	} else {
		err = st.DB.QueryRowContext(ctx, `UPDATE energy_variables SET name=$3, unit=$4, source=$5, tag_id=$6, aggregate=$7, base_temp=$8
			WHERE org_id=$1 AND id=$2 RETURNING id`, org, v.ID, v.Name, v.Unit, v.Source, v.TagID, v.Aggregate, v.BaseTemp).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
	}
	if uniqueViolation(err) {
		return nil, invalid("a variable named %q exists already", v.Name)
	}
	if err != nil {
		return nil, err
	}
	return st.GetVariable(ctx, org, id)
}

// DeleteVariable deletes a variable and its values.
func (st *Store) DeleteVariable(ctx context.Context, org, id int) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM energy_variables WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return ErrNotFound
	}
	return nil
}

// DayValue is a variable's value on a day.
type DayValue struct {
	Day    string  `json:"day"`
	Value  float64 `json:"value"`
	Manual bool    `json:"manual,omitempty"`
}

// PutValues stores typed-in values of a variable (they win over computed
// ones). A manual variable with a single value on its first day holds it
// until the next one: a surface in m², a number of beds.
func (st *Store) PutValues(ctx context.Context, org, id int, vals []DayValue) error {
	if _, err := st.GetVariable(ctx, org, id); err != nil {
		return err
	}
	if len(vals) > 5000 {
		return invalid("at most 5000 values at a time")
	}
	for _, v := range vals {
		if _, err := time.Parse("2006-01-02", v.Day); err != nil {
			return invalid("day %q is not YYYY-MM-DD", v.Day)
		}
	}
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, v := range vals {
		if _, err := tx.ExecContext(ctx, `INSERT INTO energy_variable_daily (variable_id, org_id, day, value, manual)
			VALUES ($1, $2, $3, $4, TRUE) ON CONFLICT (variable_id, day) DO UPDATE SET value = EXCLUDED.value, manual = TRUE`,
			id, org, v.Day, v.Value); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Values reads a variable's daily values in [from, to).
func (st *Store) Values(ctx context.Context, org, id int, from, to string) ([]DayValue, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT to_char(day, 'YYYY-MM-DD'), value, manual FROM energy_variable_daily
		WHERE org_id = $1 AND variable_id = $2 AND day >= $3 AND day < $4 ORDER BY day`, org, id, from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []DayValue{}
	for rows.Next() {
		var v DayValue
		if err := rows.Scan(&v.Day, &v.Value, &v.Manual); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ---- EnPIs --------------------------------------------------------------------

// EnPI is an energy performance indicator: the energy of a set of meters,
// divided by a variable (kWh/piece, kWh/m², kWh/person) or alone.
type EnPI struct {
	ID          int    `json:"id"`
	OrgID       int    `json:"org_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MeterIDs    []int  `json:"meter_ids"`
	VariableID  *int   `json:"variable_id"`
	Unit        string `json:"unit"`
	// BaselineID is the baseline the EnPI is judged against (optional).
	BaselineID *int `json:"baseline_id"`
}

func (st *Store) checkMeters(ctx context.Context, org int, ids []int) error {
	if len(ids) == 0 {
		return invalid("choose at least one meter")
	}
	if len(ids) > 100 {
		return invalid("at most 100 meters")
	}
	var n int
	if err := st.DB.QueryRowContext(ctx, `SELECT COUNT(DISTINCT id) FROM energy_meters WHERE org_id = $1 AND id = ANY($2)`,
		org, pq.Array(ids)).Scan(&n); err != nil {
		return err
	}
	if n != len(uniq(ids)) {
		return invalid("a meter is not one of this organization's")
	}
	return nil
}

func uniq(ids []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

const enpiCols = `id, org_id, name, description, meter_ids, variable_id, unit, baseline_id`

func scanEnPI(sc interface{ Scan(...interface{}) error }) (EnPI, error) {
	var e EnPI
	var ids pq.Int64Array
	var v, b sql.NullInt64
	err := sc.Scan(&e.ID, &e.OrgID, &e.Name, &e.Description, &ids, &v, &e.Unit, &b)
	for _, x := range ids {
		e.MeterIDs = append(e.MeterIDs, int(x))
	}
	e.VariableID, e.BaselineID = intPtr(v), intPtr(b)
	return e, err
}

// ListEnPIs lists the organization's EnPIs.
func (st *Store) ListEnPIs(ctx context.Context, org int) ([]EnPI, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+enpiCols+` FROM energy_enpis WHERE org_id = $1 ORDER BY name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []EnPI{}
	for rows.Next() {
		e, err := scanEnPI(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// GetEnPI reads one EnPI.
func (st *Store) GetEnPI(ctx context.Context, org, id int) (*EnPI, error) {
	e, err := scanEnPI(st.DB.QueryRowContext(ctx, `SELECT `+enpiCols+` FROM energy_enpis WHERE org_id = $1 AND id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// SaveEnPI creates (ID 0) or replaces an EnPI.
func (st *Store) SaveEnPI(ctx context.Context, org int, e *EnPI) (*EnPI, error) {
	e.Name = strings.TrimSpace(e.Name)
	if e.Name == "" || len(e.Name) > 120 || len(e.Unit) > 32 || len(e.Description) > 2000 {
		return nil, invalid("an EnPI needs a name of 1 to 120 characters (unit at most 32)")
	}
	if err := st.checkMeters(ctx, org, e.MeterIDs); err != nil {
		return nil, err
	}
	if e.VariableID != nil {
		if _, err := st.GetVariable(ctx, org, *e.VariableID); err != nil {
			return nil, invalid("variable %d is not one of this organization's", *e.VariableID)
		}
	}
	if e.BaselineID != nil {
		if _, err := st.GetBaseline(ctx, org, *e.BaselineID); err != nil {
			return nil, invalid("baseline %d is not one of this organization's", *e.BaselineID)
		}
	}
	ids := pq.Array(uniq(e.MeterIDs))
	var id int
	var err error
	if e.ID == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO energy_enpis (org_id, name, description, meter_ids, variable_id, unit, baseline_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, org, e.Name, e.Description, ids, e.VariableID, e.Unit, e.BaselineID).Scan(&id)
	} else {
		err = st.DB.QueryRowContext(ctx, `UPDATE energy_enpis SET name=$3, description=$4, meter_ids=$5, variable_id=$6, unit=$7, baseline_id=$8
			WHERE org_id=$1 AND id=$2 RETURNING id`, org, e.ID, e.Name, e.Description, ids, e.VariableID, e.Unit, e.BaselineID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
	}
	if uniqueViolation(err) {
		return nil, invalid("an EnPI named %q exists already", e.Name)
	}
	if err != nil {
		return nil, err
	}
	return st.GetEnPI(ctx, org, id)
}

// DeleteEnPI deletes an EnPI.
func (st *Store) DeleteEnPI(ctx context.Context, org, id int) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM energy_enpis WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- baselines ----------------------------------------------------------------

// Baseline is a model of a set of meters' daily energy over variables,
// fitted on [TrainFrom, TrainTo) and judged from ReportFrom on.
type Baseline struct {
	ID          int    `json:"id"`
	OrgID       int    `json:"org_id"`
	Name        string `json:"name"`
	MeterIDs    []int  `json:"meter_ids"`
	VariableIDs []int  `json:"variable_ids"`
	TrainFrom   string `json:"train_from"`
	TrainTo     string `json:"train_to"`
	ReportFrom  string `json:"report_from"`
	Model       *Model `json:"model"`
	Accepted    bool   `json:"accepted"`
	Reason      string `json:"reason"`
	// Unit of the modeled energy: the carrier's when all meters share one,
	// kWh otherwise.
	Unit string `json:"unit,omitempty"`
}

const baselineCols = `id, org_id, name, meter_ids, variable_ids, to_char(train_from, 'YYYY-MM-DD'), to_char(train_to, 'YYYY-MM-DD'),
	to_char(report_from, 'YYYY-MM-DD'), model, accepted, reason`

func scanBaseline(sc interface{ Scan(...interface{}) error }) (Baseline, error) {
	var b Baseline
	var ms, vs pq.Int64Array
	var model []byte
	err := sc.Scan(&b.ID, &b.OrgID, &b.Name, &ms, &vs, &b.TrainFrom, &b.TrainTo, &b.ReportFrom, &model, &b.Accepted, &b.Reason)
	for _, x := range ms {
		b.MeterIDs = append(b.MeterIDs, int(x))
	}
	b.VariableIDs = []int{}
	for _, x := range vs {
		b.VariableIDs = append(b.VariableIDs, int(x))
	}
	if len(model) > 0 {
		var m Model
		if json.Unmarshal(model, &m) == nil {
			b.Model = &m
		}
	}
	return b, err
}

// ListBaselines lists the organization's baselines.
func (st *Store) ListBaselines(ctx context.Context, org int) ([]Baseline, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+baselineCols+` FROM energy_baselines WHERE org_id = $1 ORDER BY name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Baseline{}
	for rows.Next() {
		b, err := scanBaseline(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// GetBaseline reads one baseline.
func (st *Store) GetBaseline(ctx context.Context, org, id int) (*Baseline, error) {
	b, err := scanBaseline(st.DB.QueryRowContext(ctx, `SELECT `+baselineCols+` FROM energy_baselines WHERE org_id = $1 AND id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// checkBaseline checks a baseline's fields and references.
func (st *Store) checkBaseline(ctx context.Context, org int, b *Baseline) error {
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" || len(b.Name) > 120 {
		return invalid("a baseline needs a name of 1 to 120 characters")
	}
	if err := st.checkMeters(ctx, org, b.MeterIDs); err != nil {
		return err
	}
	if len(b.VariableIDs) > 6 {
		return invalid("at most 6 variables")
	}
	for _, id := range b.VariableIDs {
		if _, err := st.GetVariable(ctx, org, id); err != nil {
			return invalid("variable %d is not one of this organization's", id)
		}
	}
	tf, err1 := time.Parse("2006-01-02", b.TrainFrom)
	tt, err2 := time.Parse("2006-01-02", b.TrainTo)
	if b.ReportFrom == "" {
		b.ReportFrom = b.TrainTo
	}
	rf, err3 := time.Parse("2006-01-02", b.ReportFrom)
	if err1 != nil || err2 != nil || err3 != nil {
		return invalid("train_from, train_to and report_from are YYYY-MM-DD")
	}
	if !tt.After(tf) || tt.Sub(tf) > 3*366*24*time.Hour {
		return invalid("the baseline period is from train_from to train_to (excluded), at most three years")
	}
	if rf.Before(tf) {
		return invalid("report_from is before the baseline period")
	}
	return nil
}

func (st *Store) saveBaselineRow(ctx context.Context, org int, b *Baseline) (*Baseline, error) {
	model, _ := json.Marshal(b.Model)
	if b.Model == nil {
		model = nil
	}
	var id int
	var err error
	if b.ID == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO energy_baselines (org_id, name, meter_ids, variable_ids, train_from, train_to,
			report_from, model, accepted, reason) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`,
			org, b.Name, pq.Array(uniq(b.MeterIDs)), pq.Array(b.VariableIDs), b.TrainFrom, b.TrainTo, b.ReportFrom, model,
			b.Accepted, b.Reason).Scan(&id)
	} else {
		err = st.DB.QueryRowContext(ctx, `UPDATE energy_baselines SET name=$3, meter_ids=$4, variable_ids=$5, train_from=$6,
			train_to=$7, report_from=$8, model=$9, accepted=$10, reason=$11, updated_at=now() WHERE org_id=$1 AND id=$2 RETURNING id`,
			org, b.ID, b.Name, pq.Array(uniq(b.MeterIDs)), pq.Array(b.VariableIDs), b.TrainFrom, b.TrainTo, b.ReportFrom, model,
			b.Accepted, b.Reason).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
	}
	if uniqueViolation(err) {
		return nil, invalid("a baseline named %q exists already", b.Name)
	}
	if err != nil {
		return nil, err
	}
	return st.GetBaseline(ctx, org, id)
}

// DeleteBaseline deletes a baseline; EnPIs judged against it lose it.
func (st *Store) DeleteBaseline(ctx context.Context, org, id int) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM energy_baselines WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return ErrNotFound
	}
	_, _ = st.DB.ExecContext(ctx, `UPDATE energy_enpis SET baseline_id = NULL WHERE org_id = $1 AND baseline_id = $2`, org, id)
	return nil
}
