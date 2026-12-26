package resources

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
)

// Store reads and writes the module's tables, every query scoped by the
// organization.
type Store struct {
	DB *sql.DB
}

// ErrNotFound is a row that is not there (or another organization's).
var ErrNotFound = errors.New("not found")

// ValidationError is a request the store refuses (400).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...interface{}) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

// IsValidation says whether err is a refused request.
func IsValidation(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

// Limits.
const (
	MaxCode     = 64
	MaxPeople   = 1_000_000
	MaxServices = 32
	maxMinutes  = 7 * 24 * 60
)

// code is a code as it is stored and compared: "sala 3" is "SALA 3".
func code(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

// written says whether the texts can be stored: a zero byte cannot.
func written(texts ...string) bool { return !strings.ContainsRune(strings.Join(texts, ""), 0) }

func finite(v, lo, hi float64) bool { return !math.IsNaN(v) && v >= lo && v <= hi }

// ---- settings ---------------------------------------------------------------

// Settings are an organization's settings.
type Settings struct {
	Timezone string  `json:"timezone"`
	LeadMin  float64 `json:"lead_min"`
	LagMin   float64 `json:"lag_min"`
	// DefaultMin is how long a booking lasts that carries a start or an end
	// alone.
	DefaultMin  float64 `json:"default_min"`
	MergeGapMin float64 `json:"merge_gap_min"`
	PriceKWh    float64 `json:"price_kwh"`
	EnergyTagID *int    `json:"energy_tag_id"`
	Currency    string  `json:"currency"`
}

// DefaultSettings are an organization's settings until it saves its own.
func DefaultSettings() Settings {
	return Settings{Timezone: "Europe/Rome", LeadMin: 30, LagMin: 10, DefaultMin: 60, MergeGapMin: 20, PriceKWh: 0.20, Currency: "EUR"}
}

// Location is the organization's zone.
func (s *Settings) Location() *time.Location {
	if loc, err := time.LoadLocation(s.Timezone); err == nil {
		return loc
	}
	return time.UTC
}

func minutes(m float64) time.Duration { return time.Duration(m * float64(time.Minute)) }

// Params are the window parameters, with a resource's own lead and lag.
func (s *Settings) Params(r *Resource) Params {
	p := Params{Lead: minutes(s.LeadMin), Lag: minutes(s.LagMin), MergeGap: minutes(s.MergeGapMin)}
	if r != nil && r.LeadMin != nil {
		p.Lead = minutes(*r.LeadMin)
	}
	if r != nil && r.LagMin != nil {
		p.Lag = minutes(*r.LagMin)
	}
	return p
}

// querier is a database or a transaction.
type querier interface {
	ExecContext(ctx context.Context, q string, args ...interface{}) (sql.Result, error)
	QueryContext(ctx context.Context, q string, args ...interface{}) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, q string, args ...interface{}) *sql.Row
}

// GetSettings reads the settings.
func (st *Store) GetSettings(ctx context.Context, org int) (Settings, error) {
	return settings(ctx, st.DB, org)
}

func settings(ctx context.Context, x querier, org int) (Settings, error) {
	s := DefaultSettings()
	var energy sql.NullInt64
	err := x.QueryRowContext(ctx, `SELECT timezone, lead_min, lag_min, default_min, merge_gap_min, price_kwh, energy_tag_id, currency
		FROM resource_settings WHERE org_id = $1`, org).
		Scan(&s.Timezone, &s.LeadMin, &s.LagMin, &s.DefaultMin, &s.MergeGapMin, &s.PriceKWh, &energy, &s.Currency)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	s.EnergyTagID = intPtr(energy)
	return s, err
}

func (s *Settings) validate() error {
	zone, err := orgzone.Normalize(s.Timezone)
	if err != nil {
		return invalid("%v", err)
	}
	if zone == "" {
		return invalid("the settings need a time zone")
	}
	s.Timezone = zone
	for _, m := range []struct {
		name string
		v    float64
	}{{"lead_min", s.LeadMin}, {"lag_min", s.LagMin}, {"merge_gap_min", s.MergeGapMin}} {
		if !finite(m.v, 0, maxMinutes) {
			return invalid("%s is 0 to %d minutes", m.name, maxMinutes)
		}
	}
	if !finite(s.DefaultMin, 0, maxMinutes) || s.DefaultMin == 0 {
		return invalid("default_min is more than 0, up to %d minutes", maxMinutes)
	}
	if !finite(s.PriceKWh, 0, 1e5) {
		return invalid("price_kwh must be 0 or more")
	}
	if s.Currency = code(s.Currency); s.Currency == "" {
		s.Currency = "EUR"
	}
	if len(s.Currency) > 8 || !written(s.Currency) {
		return invalid("the currency is at most 8 characters")
	}
	return nil
}

// lock serializes the changes to an organization's bookings: two imports of
// the same list at once would each create it.
func lock(ctx context.Context, tx *sql.Tx, org int) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('resource_bookings'), $1)`, org)
	return err
}

// inTx runs fn in a transaction.
func (st *Store) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// PutSettings saves the settings. A change of default_min moves the
// bookings to come that carry a start or an end alone; the past ones, charged
// already, keep the time they had.
func (st *Store) PutSettings(ctx context.Context, org int, s *Settings) error {
	if err := s.validate(); err != nil {
		return err
	}
	if err := st.checkTags(ctx, org, s.EnergyTagID); err != nil {
		return err
	}
	return st.inTx(ctx, func(tx *sql.Tx) error {
		if err := lock(ctx, tx, org); err != nil {
			return err
		}
		was, err := settings(ctx, tx, org)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO resource_settings (org_id, timezone, lead_min, lag_min, default_min, merge_gap_min, price_kwh, energy_tag_id,
				currency, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())
			ON CONFLICT (org_id) DO UPDATE SET timezone = $2, lead_min = $3, lag_min = $4, default_min = $5, merge_gap_min = $6,
				price_kwh = $7, energy_tag_id = $8, currency = $9, updated_at = now()`,
			org, s.Timezone, s.LeadMin, s.LagMin, s.DefaultMin, s.MergeGapMin, s.PriceKWh, nullInt(s.EnergyTagID), s.Currency); err != nil {
			return err
		}
		if was.DefaultMin == s.DefaultMin {
			return nil
		}
		return retime(ctx, tx, org, minutes(s.DefaultMin))
	})
}

// retime works out again when the bookings not over yet that lack a planned
// time take their resource.
func retime(ctx context.Context, tx *sql.Tx, org int, def time.Duration) error {
	list, err := bookings(ctx, tx, `WHERE org_id = $1 AND to_at > now() AND (start_at IS NULL OR end_at IS NULL) FOR UPDATE`, org)
	if err != nil {
		return err
	}
	for i := range list {
		b := &list[i]
		from, to := b.Occupied(def)
		if from.Equal(b.From) && to.Equal(b.To) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE resource_bookings SET from_at = $2, to_at = $3 WHERE id = $1`, b.ID, from, to); err != nil {
			return err
		}
	}
	return nil
}

func intPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	i := int(v.Int64)
	return &i
}

func nullInt(p *int) interface{} {
	if p == nil || *p <= 0 {
		return nil
	}
	return *p
}

// checkTags checks that every tag given is the organization's.
func (st *Store) checkTags(ctx context.Context, org int, tags ...*int) error {
	distinct := map[int64]bool{}
	var ids []int64
	for _, t := range tags {
		if t != nil && *t > 0 && !distinct[int64(*t)] {
			distinct[int64(*t)] = true
			ids = append(ids, int64(*t))
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var n int
	if err := st.DB.QueryRowContext(ctx, `SELECT count(DISTINCT t.id) FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1 AND t.id = ANY($2)`,
		org, pq.Array(ids)).Scan(&n); err != nil {
		return err
	}
	if n != len(ids) {
		return invalid("a tag given is not a tag of this organization")
	}
	return nil
}

// duplicate says whether err is a unique constraint's ("" for any).
func duplicate(err error, constraint string) bool {
	var pe *pq.Error
	return errors.As(err, &pe) && pe.Code == "23505" && (constraint == "" || pe.Constraint == constraint)
}

// affected is ErrNotFound when a change found no row.
func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- services ---------------------------------------------------------------

// ListServices lists the organization's services.
func (st *Store) ListServices(ctx context.Context, org int) ([]Service, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT id, code, name, rate_per_hour, price_kwh, run_threshold_kw FROM resource_services WHERE org_id = $1 ORDER BY code`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Service{}
	for rows.Next() {
		s, err := scanService(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func scanService(sc interface{ Scan(...interface{}) error }) (Service, error) {
	var s Service
	var price sql.NullFloat64
	if err := sc.Scan(&s.ID, &s.Code, &s.Name, &s.RatePerHour, &price, &s.RunThresholdKW); err != nil {
		return s, err
	}
	if price.Valid {
		s.PriceKWh = &price.Float64
	}
	return s, nil
}

// SaveService creates (id 0) or replaces a service.
func (st *Store) SaveService(ctx context.Context, org, id int, s *Service) (*Service, error) {
	s.Code, s.Name = code(s.Code), strings.TrimSpace(s.Name)
	if s.Code == "" || len(s.Code) > MaxCode || len(s.Name) > 120 || !written(s.Code, s.Name) {
		return nil, invalid("a service needs a code of 1 to %d characters and a name of at most 120", MaxCode)
	}
	if !finite(s.RatePerHour, 0, 1e6) || s.PriceKWh != nil && !finite(*s.PriceKWh, 0, 1e5) {
		return nil, invalid("rate_per_hour and price_kwh must be 0 or more")
	}
	if !finite(s.RunThresholdKW, 0, 1e5) {
		return nil, invalid("run_threshold_kw must be 0 or more")
	}
	const back = ` RETURNING id, code, name, rate_per_hour, price_kwh, run_threshold_kw`
	var row *sql.Row
	if id == 0 {
		row = st.DB.QueryRowContext(ctx, `INSERT INTO resource_services (org_id, code, name, rate_per_hour, price_kwh, run_threshold_kw)
			VALUES ($1, $2, $3, $4, $5, $6)`+back, org, s.Code, s.Name, s.RatePerHour, s.PriceKWh, s.RunThresholdKW)
	} else {
		row = st.DB.QueryRowContext(ctx, `UPDATE resource_services SET code = $3, name = $4, rate_per_hour = $5, price_kwh = $6,
			run_threshold_kw = $7 WHERE id = $1 AND org_id = $2`+back, id, org, s.Code, s.Name, s.RatePerHour, s.PriceKWh, s.RunThresholdKW)
	}
	out, err := scanService(row)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, ErrNotFound
	case duplicate(err, ""):
		return nil, invalid("service %s exists already", s.Code)
	case err != nil:
		return nil, err
	}
	return &out, nil
}

// DeleteService deletes a service no resource offers any more: the charges
// are worked out from what the resources offer, so the past ones would go
// with it.
func (st *Store) DeleteService(ctx context.Context, org, id int) error {
	var used int
	if err := st.DB.QueryRowContext(ctx, `SELECT count(*) FROM resource_service_points p JOIN resource_services s ON s.id = p.service_id
		WHERE p.service_id = $1 AND s.org_id = $2`, id, org).Scan(&used); err != nil {
		return err
	}
	if used > 0 {
		return invalid("%d resources offer this service: take it off them first", used)
	}
	return affected(st.DB.ExecContext(ctx, `DELETE FROM resource_services WHERE id = $1 AND org_id = $2`, id, org))
}

// ---- resources --------------------------------------------------------------

// ServicePoint is where a service is metered at a resource.
type ServicePoint struct {
	ServiceID int `json:"service_id"`
	// Code and Name are the service's (on reads).
	Code       string `json:"code"`
	Name       string `json:"name"`
	RunTagID   *int   `json:"run_tag_id"`
	PowerTagID *int   `json:"power_tag_id"`
}

// Resource is something that can be booked, with the point the platform
// commands to make it ready.
type Resource struct {
	ID    int    `json:"id"`
	OrgID int    `json:"org_id"`
	Code  string `json:"code"`
	Name  string `json:"name"`
	// Kind is the organization's own word for it (room, bay, berth…).
	Kind   string `json:"kind"`
	SiteID *int   `json:"site_id"`
	// CommandTagID is written OnValue when the resource must be ready and
	// OffValue when it need not (nothing without it: bookings and charges
	// only).
	CommandTagID *int    `json:"command_tag_id"`
	OnValue      float64 `json:"on_value"`
	OffValue     float64 `json:"off_value"`
	// OffMode: "write" the off value, or "release" the platform's command
	// (BACnet: the point goes back to its schedule).
	OffMode string   `json:"off_mode"`
	LeadMin *float64 `json:"lead_min"`
	LagMin  *float64 `json:"lag_min"`
	// PowerKW is what it draws while on, for the saving against the fixed
	// schedule it would keep without bookings.
	PowerKW    float64 `json:"power_kw"`
	FixedStart string  `json:"fixed_start"`
	FixedEnd   string  `json:"fixed_end"`
	// FixedDays are the schedule's days, 0 Sunday to 6 Saturday (none given:
	// every day).
	FixedDays []int `json:"fixed_days"`
	// AvailTagID is on while the resource can be used.
	AvailTagID     *int           `json:"avail_tag_id"`
	Services       []ServicePoint `json:"services"`
	Mode           string         `json:"mode"`
	ModeUntil      *time.Time     `json:"mode_until"`
	ModeBy         string         `json:"mode_by"`
	State          string         `json:"state"`
	StateChangedAt *time.Time     `json:"state_changed_at"`
	Enabled        bool           `json:"enabled"`
}

// Fixed is the resource's fixed schedule.
func (r *Resource) Fixed() FixedSchedule {
	return FixedSchedule{Start: r.FixedStart, End: r.FixedEnd, Days: r.FixedDays}
}

const resourceCols = `id, org_id, code, name, kind, site_id, command_tag_id, on_value, off_value, off_mode, lead_min, lag_min,
	power_kw, fixed_start, fixed_end, fixed_days, avail_tag_id, mode, mode_until, mode_by, state, state_changed_at, enabled`

func scanResource(sc interface{ Scan(...interface{}) error }) (Resource, error) {
	r := Resource{Services: []ServicePoint{}}
	var site, command, avail sql.NullInt64
	var lead, lag sql.NullFloat64
	var until, changed sql.NullTime
	var days pq.Int64Array
	if err := sc.Scan(&r.ID, &r.OrgID, &r.Code, &r.Name, &r.Kind, &site, &command, &r.OnValue, &r.OffValue, &r.OffMode, &lead, &lag,
		&r.PowerKW, &r.FixedStart, &r.FixedEnd, &days, &avail, &r.Mode, &until, &r.ModeBy, &r.State, &changed, &r.Enabled); err != nil {
		return r, err
	}
	r.SiteID, r.CommandTagID, r.AvailTagID = intPtr(site), intPtr(command), intPtr(avail)
	for _, d := range days {
		r.FixedDays = append(r.FixedDays, int(d))
	}
	if lead.Valid {
		r.LeadMin = &lead.Float64
	}
	if lag.Valid {
		r.LagMin = &lag.Float64
	}
	if until.Valid {
		r.ModeUntil = &until.Time
	}
	if changed.Valid {
		r.StateChangedAt = &changed.Time
	}
	return r, nil
}

// resources reads the resources of a condition, with their services.
func (st *Store) resources(ctx context.Context, org int, where string, args ...interface{}) ([]Resource, error) {
	//nolint:gosec // G202: where is one of this package's constants, the values are arguments
	rows, err := st.DB.QueryContext(ctx, `SELECT `+resourceCols+` FROM resources WHERE org_id = $1 `+where+` ORDER BY code`, append([]interface{}{org}, args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Resource{}
	at := map[int]int{}
	var ids []int64
	for rows.Next() {
		var r Resource
		if r, err = scanResource(rows); err != nil {
			return nil, err
		}
		at[r.ID] = len(out)
		ids = append(ids, int64(r.ID))
		out = append(out, r)
	}
	if err = rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	points, err := st.DB.QueryContext(ctx, `SELECT p.resource_id, p.service_id, s.code, s.name, p.run_tag_id, p.power_tag_id
		FROM resource_service_points p JOIN resource_services s ON s.id = p.service_id
		WHERE s.org_id = $1 AND p.resource_id = ANY($2) ORDER BY s.code`, org, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = points.Close() }()
	for points.Next() {
		var id int
		var p ServicePoint
		var run, power sql.NullInt64
		if err := points.Scan(&id, &p.ServiceID, &p.Code, &p.Name, &run, &power); err != nil {
			return nil, err
		}
		p.RunTagID, p.PowerTagID = intPtr(run), intPtr(power)
		r := &out[at[id]]
		r.Services = append(r.Services, p)
	}
	return out, points.Err()
}

// ListResources lists the organization's resources.
func (st *Store) ListResources(ctx context.Context, org int) ([]Resource, error) {
	return st.resources(ctx, org, "")
}

// GetResource reads one resource.
func (st *Store) GetResource(ctx context.Context, org, id int) (*Resource, error) {
	list, err := st.resources(ctx, org, `AND id = $2`, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

func (r *Resource) validate() error {
	r.Code, r.Name, r.Kind = code(r.Code), strings.TrimSpace(r.Name), strings.TrimSpace(r.Kind)
	if r.Code == "" || len(r.Code) > MaxCode {
		return invalid("a resource needs a code of 1 to %d characters", MaxCode)
	}
	if len(r.Name) > 120 || len(r.Kind) > 64 {
		return invalid("the name is at most 120 characters, the kind 64")
	}
	if !written(r.Code, r.Name, r.Kind) {
		return invalid("the code, the name and the kind have no zero bytes")
	}
	if r.OffMode == "" {
		r.OffMode = "write"
	}
	if r.OffMode != "write" && r.OffMode != "release" {
		return invalid("off_mode is write or release")
	}
	for _, v := range []*float64{r.LeadMin, r.LagMin} {
		if v != nil && !finite(*v, 0, maxMinutes) {
			return invalid("lead_min and lag_min are 0 to %d minutes", maxMinutes)
		}
	}
	if !finite(r.PowerKW, 0, 1e5) {
		return invalid("power_kw is 0 to 100000")
	}
	if math.IsNaN(r.OnValue) || math.IsInf(r.OnValue, 0) || math.IsNaN(r.OffValue) || math.IsInf(r.OffValue, 0) {
		return invalid("on_value and off_value are numbers")
	}
	if err := r.schedule(); err != nil {
		return err
	}
	return offered(r.Services)
}

// schedule checks the fixed schedule: 05:00 to 23:00 of every day where none
// is given.
func (r *Resource) schedule() error {
	if r.FixedStart == "" {
		r.FixedStart = "05:00"
	}
	if r.FixedEnd == "" {
		r.FixedEnd = "23:00"
	}
	if !r.Fixed().Valid() {
		return invalid("fixed_start and fixed_end are HH:MM")
	}
	if len(r.FixedDays) == 0 {
		r.FixedDays = []int{0, 1, 2, 3, 4, 5, 6}
	}
	r.FixedDays = slices.Clone(r.FixedDays)
	slices.Sort(r.FixedDays)
	for i, d := range r.FixedDays {
		if d < 0 || d > 6 || i > 0 && d == r.FixedDays[i-1] {
			return invalid("fixed_days are days of the week, 0 (Sunday) to 6 (Saturday), each once")
		}
	}
	return nil
}

// offered checks a resource's services.
func offered(services []ServicePoint) error {
	if len(services) > MaxServices {
		return invalid("at most %d services", MaxServices)
	}
	seen := map[int]bool{}
	for _, p := range services {
		if seen[p.ServiceID] {
			return invalid("the same service twice")
		}
		seen[p.ServiceID] = true
		if nullInt(p.RunTagID) == nil && nullInt(p.PowerTagID) == nil {
			return invalid("a service needs its running tag, its power tag or both")
		}
	}
	return nil
}

// Releases says whether the resource is put off by giving its point back to
// its own schedule. Not while it is forced off by hand: the schedule may have
// it run.
func (r *Resource) Releases() bool { return r.OffMode == "release" && r.Mode != ModeOff }

// releasable checks that the command tag's point can be given back: only a
// BACnet one has a schedule or a default to return to.
func (st *Store) releasable(ctx context.Context, r *Resource) error {
	if r.OffMode != "release" || nullInt(r.CommandTagID) == nil {
		return nil
	}
	var driver string
	if err := st.DB.QueryRowContext(ctx, `SELECT g.driver_type FROM tags t JOIN gateways g ON g.id = t.gateway_id WHERE t.id = $1`,
		*r.CommandTagID).Scan(&driver); err != nil {
		return err
	}
	if driver != BACnet {
		return invalid("off_mode release is for BACnet command tags: with a %s one the off value is written (off_mode write)", driver)
	}
	return nil
}

// BACnet is the driver type of the gateways whose points can be released.
const BACnet = "BACNET_IP"

// refs checks that what the resource names is the organization's.
func (st *Store) refs(ctx context.Context, org int, r *Resource) error {
	tags := []*int{r.CommandTagID, r.AvailTagID}
	ids := make([]int64, 0, len(r.Services))
	for i := range r.Services {
		tags = append(tags, r.Services[i].RunTagID, r.Services[i].PowerTagID)
		ids = append(ids, int64(r.Services[i].ServiceID))
	}
	if err := st.checkTags(ctx, org, tags...); err != nil {
		return err
	}
	if err := st.releasable(ctx, r); err != nil {
		return err
	}
	var n int
	if err := st.DB.QueryRowContext(ctx, `SELECT count(*) FROM resource_services WHERE org_id = $1 AND id = ANY($2)`, org, pq.Array(ids)).Scan(&n); err != nil {
		return err
	}
	if n != len(ids) {
		return invalid("a service given is not one of this organization's")
	}
	if nullInt(r.SiteID) == nil {
		return nil
	}
	err := st.DB.QueryRowContext(ctx, `SELECT 1 FROM sites WHERE id = $1 AND org_id = $2`, *r.SiteID, org).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return invalid("site %d is not one of this organization's", *r.SiteID)
	}
	return err
}

// SaveResource creates (id 0) or replaces a resource. Its mode and state are
// kept, unless what it was told last is not what it would be told now (another
// command tag, another value) or its commands were suspended meanwhile: then
// it is commanded at the next round. A new
// code takes its bookings along.
func (st *Store) SaveResource(ctx context.Context, org, id int, r *Resource) (*Resource, error) {
	if err := r.validate(); err != nil {
		return nil, err
	}
	if err := st.refs(ctx, org, r); err != nil {
		return nil, err
	}
	args := []interface{}{org, r.Code, r.Name, r.Kind, nullInt(r.SiteID), nullInt(r.CommandTagID), r.OnValue, r.OffValue, r.OffMode,
		r.LeadMin, r.LagMin, r.PowerKW, r.FixedStart, r.FixedEnd, nullInt(r.AvailTagID), r.Enabled, pq.Array(r.FixedDays)}
	err := st.inTx(ctx, func(tx *sql.Tx) error {
		if err := lock(ctx, tx, org); err != nil {
			return err
		}
		if id == 0 {
			if err := tx.QueryRowContext(ctx, `
				INSERT INTO resources (org_id, code, name, kind, site_id, command_tag_id, on_value, off_value, off_mode, lead_min, lag_min,
					power_kw, fixed_start, fixed_end, avail_tag_id, enabled, fixed_days)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17) RETURNING id`, args...).Scan(&id); err != nil {
				return err
			}
		} else if err := updateResource(ctx, tx, org, id, r, args); err != nil {
			return err
		}
		return servicePoints(ctx, tx, id, r.Services)
	})
	switch {
	case duplicate(err, "idx_resources_command_tag"):
		var other string
		_ = st.DB.QueryRowContext(ctx, `SELECT code FROM resources WHERE command_tag_id = $1 AND org_id = $2`, nullInt(r.CommandTagID), org).Scan(&other)
		return nil, invalid("resource %s has this command tag already: what one point switches is one resource", other)
	case duplicate(err, ""):
		return nil, invalid("resource %s exists already", r.Code)
	case err != nil:
		return nil, err
	}
	return st.GetResource(ctx, org, id)
}

func updateResource(ctx context.Context, tx *sql.Tx, org, id int, r *Resource, args []interface{}) error {
	was, tag, err := inForce(ctx, tx, org, id)
	if err != nil {
		return err
	}
	if tag != nil && (r.CommandTagID == nil || *r.CommandTagID != *tag) {
		if err = was.undo("before giving it another command tag"); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `
		UPDATE resources SET code = $2, name = $3, kind = $4, site_id = $5, command_tag_id = $6, on_value = $7, off_value = $8,
			off_mode = $9, lead_min = $10, lag_min = $11, power_kw = $12, fixed_start = $13, fixed_end = $14, avail_tag_id = $15,
			enabled = $16, fixed_days = $17,
			state = CASE WHEN command_tag_id IS DISTINCT FROM $6 OR $16 AND NOT enabled OR state = 'on' AND on_value <> $7
				OR state = 'off' AND (off_value <> $8 OR off_mode <> $9) THEN '' ELSE state END
		WHERE org_id = $1 AND id = $18`, append(args, id)...); err != nil {
		return err
	}
	if now := args[1].(string); now != was.code {
		_, err = tx.ExecContext(ctx, `UPDATE resource_bookings SET resource = $3 WHERE org_id = $1 AND resource = $2`, org, was.code, now)
	}
	return err
}

func servicePoints(ctx context.Context, tx *sql.Tx, id int, points []ServicePoint) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM resource_service_points WHERE resource_id = $1`, id); err != nil {
		return err
	}
	for _, p := range points {
		if _, err := tx.ExecContext(ctx, `INSERT INTO resource_service_points (resource_id, service_id, run_tag_id, power_tag_id) VALUES ($1, $2, $3, $4)`,
			id, p.ServiceID, nullInt(p.RunTagID), nullInt(p.PowerTagID)); err != nil {
			return err
		}
	}
	return nil
}

// held is what the module left on a resource's point: "on", "off" (written
// where the bookings' off gives the point back: it stays off until it is
// released) or "", nothing that has to be undone.
type held struct{ code, state, offMode string }

// inForce locks a resource and answers what it holds on its point, by the
// last command that went out to it, and that point's tag. A resource whose
// commands are suspended holds nothing: it is in the hands of who suspended
// them.
func inForce(ctx context.Context, tx *sql.Tx, org, id int) (*held, *int, error) {
	h, tag := &held{}, sql.NullInt64{}
	err := tx.QueryRowContext(ctx, `SELECT r.code, r.command_tag_id, r.off_mode, CASE WHEN NOT r.enabled THEN '' WHEN a.action = 'on' THEN 'on'
			WHEN r.off_mode = 'release' AND NOT a.released THEN 'off' ELSE '' END
		FROM resources r LEFT JOIN LATERAL (SELECT action, released FROM resource_actions
			WHERE resource_id = r.id AND ok AND command_tag_id = r.command_tag_id ORDER BY at DESC, id DESC LIMIT 1) a ON true
		WHERE r.id = $1 AND r.org_id = $2 FOR UPDATE OF r`, id, org).Scan(&h.code, &tag, &h.offMode, &h.state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	return h, intPtr(tag), err
}

// undo refuses to leave the point as it is held.
func (h *held) undo(before string) error {
	switch {
	case h.state == "":
		return nil
	case h.offMode == "release":
		return invalid("%s holds its point %s: %s, leave it to its bookings until it is off and the point given back, or suspend its commands and release the point from its tag",
			h.code, h.state, before)
	}
	return invalid("%s is on: switch it off by hand %s, or suspend its commands and see to its point yourself", h.code, before)
}

// DeleteResource deletes a resource that holds nothing on its point; its
// bookings stay.
func (st *Store) DeleteResource(ctx context.Context, org, id int) error {
	return st.inTx(ctx, func(tx *sql.Tx) error {
		h, _, err := inForce(ctx, tx, org, id)
		if err != nil {
			return err
		}
		if err = h.undo("before deleting it"); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM resources WHERE id = $1`, id)
		return err
	})
}

// Modes of a resource, and the states it is commanded to.
const (
	ModeAuto = "auto"
	ModeOn   = "on"
	ModeOff  = "off"
)

// SetMode overrides a resource by hand (on or off, until a time or until
// put back to auto) or gives it back to its bookings.
func (st *Store) SetMode(ctx context.Context, org, id int, mode string, until *time.Time, by string) (*Resource, error) {
	if mode != ModeAuto && mode != ModeOn && mode != ModeOff {
		return nil, invalid("mode is auto, on or off")
	}
	if mode == ModeAuto {
		until = nil
	}
	if until != nil && !until.After(time.Now()) {
		return nil, invalid("until is in the past")
	}
	if err := affected(st.DB.ExecContext(ctx, `UPDATE resources SET `+heldOff("$3")+`, mode = $3, mode_until = $4, mode_by = $5
		WHERE id = $1 AND org_id = $2`, id, org, mode, until, by)); err != nil {
		return nil, err
	}
	return st.GetResource(ctx, org, id)
}

// heldOff has a resource that is off commanded again when it passes from the
// bookings' off to one by hand, or back, and the two are not the same command
// (Releases).
func heldOff(mode string) string {
	return `state = CASE WHEN state = 'off' AND off_mode = 'release' AND (mode = 'off') <> (` + mode + `::text = 'off') THEN '' ELSE state END`
}

// EndOverrides gives back to their bookings the resources whose override is
// over.
func (st *Store) EndOverrides(ctx context.Context, now time.Time) error {
	//nolint:gosec // G202: a constant, no text from outside
	_, err := st.DB.ExecContext(ctx, `UPDATE resources SET `+heldOff("'auto'")+`, mode = 'auto', mode_until = NULL, mode_by = 'expired'
		WHERE mode <> 'auto' AND mode_until <= $1`, now)
	return err
}

// ---- commands ---------------------------------------------------------------

// Action is a command the module sent to a resource.
type Action struct {
	ID         int64  `json:"id"`
	ResourceID int    `json:"resource_id"`
	Resource   string `json:"resource"`
	Action     string `json:"action"`
	Reason     string `json:"reason"`
	BookingID  *int64 `json:"booking_id,omitempty"`
	OK         bool   `json:"ok"`
	Detail     string `json:"detail"`
	// Attempts is how many times in a row the command failed the same way
	// (At is the last).
	Attempts int       `json:"attempts"`
	At       time.Time `json:"at"`
}

// Command sends a command to a resource with send and logs it in a, unless
// the resource is no longer as r was read: then nothing is sent, and the next
// round decides anew. The resource is held until the command is logged: who
// changes it waits, so its state is always of the last command that went out.
// A command that fails again as it did, tried at every round, stays one line;
// fresh says it is a new one.
func (st *Store) Command(ctx context.Context, org int, r *Resource, a *Action, send func() error) (fresh bool, _ error) {
	err := st.inTx(ctx, func(tx *sql.Tx) error {
		var same bool
		err := tx.QueryRowContext(ctx, `SELECT COALESCE(enabled AND command_tag_id = $3 AND on_value = $4 AND off_value = $5 AND off_mode = $6
			AND mode = $7 AND state = $8, false) FROM resources WHERE id = $1 AND org_id = $2 FOR UPDATE`,
			r.ID, org, nullInt(r.CommandTagID), r.OnValue, r.OffValue, r.OffMode, r.Mode, r.State).Scan(&same)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !same {
			return nil
		}
		if err != nil {
			return err
		}
		a.OK = true
		if failure := send(); failure != nil {
			a.OK, a.Detail = false, failure.Error()
		}
		fresh, err = record(ctx, tx, org, r, a)
		return err
	})
	return fresh, err
}

// record logs a command and, when it was sent, the resource's state.
func record(ctx context.Context, tx *sql.Tx, org int, r *Resource, a *Action) (fresh bool, _ error) {
	a.Detail = truncate(a.Detail, 500)
	if !a.OK {
		err := affected(tx.ExecContext(ctx, `UPDATE resource_actions SET attempts = attempts + 1, at = $4
			WHERE id = (SELECT id FROM resource_actions WHERE resource_id = $1 AND org_id = $2 ORDER BY at DESC, id DESC LIMIT 1)
			AND NOT ok AND action = $3 AND detail = $5`, r.ID, org, a.Action, a.At, a.Detail))
		if !errors.Is(err, ErrNotFound) {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO resource_actions (org_id, resource_id, action, reason, booking_id, ok, detail, at, command_tag_id, released)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, org, r.ID, a.Action, a.Reason, a.BookingID, a.OK, a.Detail, a.At,
		nullInt(r.CommandTagID), a.Action == ModeOff && r.Releases()); err != nil {
		return false, err
	}
	if !a.OK {
		return true, nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE resources SET state = $3, state_changed_at = $4 WHERE id = $1 AND org_id = $2`, r.ID, org, a.Action, a.At)
	return true, err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// ListActions lists a resource's (0: every resource's) commands in
// [from, to), oldest first; of more than 10000, the latest.
func (st *Store) ListActions(ctx context.Context, org, resource int, from, to time.Time) ([]Action, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT * FROM (
			SELECT a.id, a.resource_id, r.code, a.action, a.reason, a.booking_id, a.ok, a.detail, a.attempts, a.at
			FROM resource_actions a JOIN resources r ON r.id = a.resource_id
			WHERE a.org_id = $1 AND a.at >= $2 AND a.at < $3 AND ($4 = 0 OR a.resource_id = $4) ORDER BY a.at DESC, a.id DESC LIMIT 10000) x
		ORDER BY at, id`, org, from, to, resource)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Action{}
	for rows.Next() {
		var a Action
		var b sql.NullInt64
		if err := rows.Scan(&a.ID, &a.ResourceID, &a.Resource, &a.Action, &a.Reason, &b, &a.OK, &a.Detail, &a.Attempts, &a.At); err != nil {
			return nil, err
		}
		if b.Valid {
			a.BookingID = &b.Int64
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
