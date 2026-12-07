package airport

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/lib/pq"
)

// Store reads and writes the pack's tables, every query scoped by the
// organization.
type Store struct {
	DB *sql.DB
}

// Errors of the store.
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

// ---- settings ---------------------------------------------------------------

// Settings are an airport's (an organization's) settings.
type Settings struct {
	Timezone        string  `json:"timezone"`
	LeadMin         float64 `json:"lead_min"`
	LagMin          float64 `json:"lag_min"`
	ArrivalDwellMin float64 `json:"arrival_dwell_min"`
	BoardingMin     float64 `json:"boarding_min"`
	MergeGapMin     float64 `json:"merge_gap_min"`
	PriceEURKWh     float64 `json:"price_eur_kwh"`
	PCARatePerHour  float64 `json:"pca_rate_per_hour"`
	GPURatePerHour  float64 `json:"gpu_rate_per_hour"`
	EnergyTagID     *int    `json:"energy_tag_id"`
	Currency        string  `json:"currency"`
}

// DefaultSettings are an organization's settings until it saves its own.
func DefaultSettings() Settings {
	return Settings{Timezone: "Europe/Rome", LeadMin: 45, LagMin: 15, ArrivalDwellMin: 30, BoardingMin: 60, MergeGapMin: 20,
		PriceEURKWh: 0.20, Currency: "EUR"}
}

// Location is the airport's zone.
func (s *Settings) Location() *time.Location {
	if loc, err := time.LoadLocation(s.Timezone); err == nil {
		return loc
	}
	return time.UTC
}

func minutes(m float64) time.Duration { return time.Duration(m * float64(time.Minute)) }

// Params are the window parameters, with a gate's own lead and lag.
func (s *Settings) Params(g *Gate) Params {
	p := Params{Lead: minutes(s.LeadMin), Lag: minutes(s.LagMin), ArrivalDwell: minutes(s.ArrivalDwellMin),
		Boarding: minutes(s.BoardingMin), MergeGap: minutes(s.MergeGapMin)}
	if g != nil && g.LeadMin != nil {
		p.Lead = minutes(*g.LeadMin)
	}
	if g != nil && g.LagMin != nil {
		p.Lag = minutes(*g.LagMin)
	}
	return p
}

// GetSettings reads the settings.
func (st *Store) GetSettings(ctx context.Context, org int) (Settings, error) {
	s := DefaultSettings()
	var energy sql.NullInt64
	err := st.DB.QueryRowContext(ctx, `SELECT timezone, lead_min, lag_min, arrival_dwell_min, boarding_min, merge_gap_min,
		price_eur_kwh, pca_rate_per_hour, gpu_rate_per_hour, energy_tag_id, currency FROM airport_settings WHERE org_id = $1`, org).
		Scan(&s.Timezone, &s.LeadMin, &s.LagMin, &s.ArrivalDwellMin, &s.BoardingMin, &s.MergeGapMin, &s.PriceEURKWh,
			&s.PCARatePerHour, &s.GPURatePerHour, &energy, &s.Currency)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	s.EnergyTagID = intPtr(energy)
	return s, err
}

// PutSettings saves the settings.
func (st *Store) PutSettings(ctx context.Context, org int, s *Settings) error {
	if _, err := time.LoadLocation(s.Timezone); err != nil || s.Timezone == "" {
		return invalid("unknown time zone %q", s.Timezone)
	}
	for name, v := range map[string]float64{"lead_min": s.LeadMin, "lag_min": s.LagMin, "arrival_dwell_min": s.ArrivalDwellMin,
		"boarding_min": s.BoardingMin, "merge_gap_min": s.MergeGapMin} {
		if v < 0 || v > 720 || math.IsNaN(v) {
			return invalid("%s is 0 to 720 minutes", name)
		}
	}
	for name, v := range map[string]float64{"price_eur_kwh": s.PriceEURKWh, "pca_rate_per_hour": s.PCARatePerHour, "gpu_rate_per_hour": s.GPURatePerHour} {
		if v < 0 || v > 1e5 || math.IsNaN(v) {
			return invalid("%s must be 0 or more", name)
		}
	}
	if s.Currency == "" {
		s.Currency = "EUR"
	}
	if err := st.checkTags(ctx, org, s.EnergyTagID); err != nil {
		return err
	}
	_, err := st.DB.ExecContext(ctx, `
		INSERT INTO airport_settings (org_id, timezone, lead_min, lag_min, arrival_dwell_min, boarding_min, merge_gap_min,
			price_eur_kwh, pca_rate_per_hour, gpu_rate_per_hour, energy_tag_id, currency, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, now())
		ON CONFLICT (org_id) DO UPDATE SET timezone = $2, lead_min = $3, lag_min = $4, arrival_dwell_min = $5, boarding_min = $6,
			merge_gap_min = $7, price_eur_kwh = $8, pca_rate_per_hour = $9, gpu_rate_per_hour = $10, energy_tag_id = $11,
			currency = $12, updated_at = now()`,
		org, s.Timezone, s.LeadMin, s.LagMin, s.ArrivalDwellMin, s.BoardingMin, s.MergeGapMin, s.PriceEURKWh, s.PCARatePerHour,
		s.GPURatePerHour, nullInt(s.EnergyTagID), s.Currency)
	return err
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
	var ids []int64
	for _, t := range tags {
		if t != nil && *t > 0 {
			ids = append(ids, int64(*t))
		}
	}
	if len(ids) == 0 {
		return nil
	}
	distinct := map[int64]bool{}
	for _, id := range ids {
		distinct[id] = true
	}
	var n int
	if err := st.DB.QueryRowContext(ctx, `SELECT count(DISTINCT t.id) FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1 AND t.id = ANY($2)`,
		org, pq.Array(ids)).Scan(&n); err != nil {
		return err
	}
	if n != len(distinct) {
		return invalid("a tag given is not a tag of this organization")
	}
	return nil
}

// ---- gates ------------------------------------------------------------------

// Gate is a gate or a stand with the points the pack reads and commands.
type Gate struct {
	ID       int     `json:"id"`
	OrgID    int     `json:"org_id"`
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Kind     string  `json:"kind"`
	SiteID   *int    `json:"site_id"`
	HVACTag  *int    `json:"hvac_tag_id"`
	OnValue  float64 `json:"hvac_on_value"`
	OffValue float64 `json:"hvac_off_value"`
	// OffMode: "write" the off value, or "release" the platform's command
	// (BACnet: the point goes back to its schedule).
	OffMode       string     `json:"off_mode"`
	LeadMin       *float64   `json:"lead_min"`
	LagMin        *float64   `json:"lag_min"`
	HVACKW        float64    `json:"hvac_kw"`
	FixedStart    string     `json:"fixed_start"`
	FixedEnd      string     `json:"fixed_end"`
	PCARunTag     *int       `json:"pca_run_tag_id"`
	PCAPowerTag   *int       `json:"pca_power_tag_id"`
	GPURunTag     *int       `json:"gpu_run_tag_id"`
	GPUPowerTag   *int       `json:"gpu_power_tag_id"`
	AvailTag      *int       `json:"avail_tag_id"`
	Mode          string     `json:"mode"`
	ModeUntil     *time.Time `json:"mode_until"`
	ModeBy        string     `json:"mode_by"`
	HVACState     string     `json:"hvac_state"`
	HVACChangedAt *time.Time `json:"hvac_changed_at"`
	Enabled       bool       `json:"enabled"`
}

// Fixed is the gate's fixed schedule.
func (g *Gate) Fixed() FixedSchedule { return FixedSchedule{Start: g.FixedStart, End: g.FixedEnd} }

const gateCols = `id, org_id, code, name, kind, site_id, hvac_tag_id, hvac_on_value, hvac_off_value, off_mode, lead_min, lag_min,
	hvac_kw, fixed_start, fixed_end, pca_run_tag_id, pca_power_tag_id, gpu_run_tag_id, gpu_power_tag_id, avail_tag_id, mode,
	mode_until, mode_by, hvac_state, hvac_changed_at, enabled`

func scanGate(sc interface{ Scan(...interface{}) error }) (Gate, error) {
	var g Gate
	var site, hvac, pr, pp, gr, gp, av sql.NullInt64
	var lead, lag sql.NullFloat64
	var until, changed sql.NullTime
	if err := sc.Scan(&g.ID, &g.OrgID, &g.Code, &g.Name, &g.Kind, &site, &hvac, &g.OnValue, &g.OffValue, &g.OffMode, &lead, &lag,
		&g.HVACKW, &g.FixedStart, &g.FixedEnd, &pr, &pp, &gr, &gp, &av, &g.Mode, &until, &g.ModeBy, &g.HVACState, &changed, &g.Enabled); err != nil {
		return g, err
	}
	g.SiteID, g.HVACTag, g.PCARunTag, g.PCAPowerTag, g.GPURunTag, g.GPUPowerTag, g.AvailTag =
		intPtr(site), intPtr(hvac), intPtr(pr), intPtr(pp), intPtr(gr), intPtr(gp), intPtr(av)
	if lead.Valid {
		g.LeadMin = &lead.Float64
	}
	if lag.Valid {
		g.LagMin = &lag.Float64
	}
	if until.Valid {
		g.ModeUntil = &until.Time
	}
	if changed.Valid {
		g.HVACChangedAt = &changed.Time
	}
	return g, nil
}

// ListGates lists the organization's gates.
func (st *Store) ListGates(ctx context.Context, org int) ([]Gate, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+gateCols+` FROM airport_gates WHERE org_id = $1 ORDER BY code`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Gate{}
	for rows.Next() {
		g, err := scanGate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GetGate reads one gate.
func (st *Store) GetGate(ctx context.Context, org, id int) (*Gate, error) {
	g, err := scanGate(st.DB.QueryRowContext(ctx, `SELECT `+gateCols+` FROM airport_gates WHERE id = $1 AND org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &g, nil
}

func (g *Gate) validate() error {
	g.Code = strings.ToUpper(strings.TrimSpace(g.Code))
	if g.Code == "" || len(g.Code) > 32 {
		return invalid("a gate needs a code of 1 to 32 characters")
	}
	if len(g.Name) > 120 {
		return invalid("the name is at most 120 characters")
	}
	if g.Kind == "" {
		g.Kind = "gate"
	}
	if g.Kind != "gate" && g.Kind != "stand" {
		return invalid("kind is gate or stand")
	}
	if g.OffMode == "" {
		g.OffMode = "write"
	}
	if g.OffMode != "write" && g.OffMode != "release" {
		return invalid("off_mode is write or release")
	}
	for _, v := range []*float64{g.LeadMin, g.LagMin} {
		if v != nil && (*v < 0 || *v > 720) {
			return invalid("lead_min and lag_min are 0 to 720 minutes")
		}
	}
	if g.HVACKW < 0 || g.HVACKW > 1e5 {
		return invalid("hvac_kw is 0 to 100000")
	}
	if g.FixedStart == "" {
		g.FixedStart = "05:00"
	}
	if g.FixedEnd == "" {
		g.FixedEnd = "23:00"
	}
	if !g.Fixed().Valid() {
		return invalid("fixed_start and fixed_end are HH:MM")
	}
	return nil
}

// SaveGate creates (id 0) or replaces a gate. Mode and state are kept.
func (st *Store) SaveGate(ctx context.Context, org, id int, g *Gate) (*Gate, error) {
	if err := g.validate(); err != nil {
		return nil, err
	}
	if err := st.checkTags(ctx, org, g.HVACTag, g.PCARunTag, g.PCAPowerTag, g.GPURunTag, g.GPUPowerTag, g.AvailTag); err != nil {
		return nil, err
	}
	if g.SiteID != nil && *g.SiteID > 0 {
		var one int
		if st.DB.QueryRowContext(ctx, `SELECT 1 FROM sites WHERE id = $1 AND org_id = $2`, *g.SiteID, org).Scan(&one) != nil {
			return nil, invalid("site %d is not one of this organization's", *g.SiteID)
		}
	}
	args := []interface{}{org, g.Code, g.Name, g.Kind, nullInt(g.SiteID), nullInt(g.HVACTag), g.OnValue, g.OffValue, g.OffMode,
		g.LeadMin, g.LagMin, g.HVACKW, g.FixedStart, g.FixedEnd, nullInt(g.PCARunTag), nullInt(g.PCAPowerTag), nullInt(g.GPURunTag),
		nullInt(g.GPUPowerTag), nullInt(g.AvailTag), g.Enabled}
	var err error
	if id == 0 {
		err = st.DB.QueryRowContext(ctx, `
			INSERT INTO airport_gates (org_id, code, name, kind, site_id, hvac_tag_id, hvac_on_value, hvac_off_value, off_mode, lead_min,
				lag_min, hvac_kw, fixed_start, fixed_end, pca_run_tag_id, pca_power_tag_id, gpu_run_tag_id, gpu_power_tag_id, avail_tag_id, enabled)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20) RETURNING id`, args...).Scan(&id)
	} else {
		var res sql.Result
		res, err = st.DB.ExecContext(ctx, `
			UPDATE airport_gates SET code = $2, name = $3, kind = $4, site_id = $5, hvac_tag_id = $6, hvac_on_value = $7,
				hvac_off_value = $8, off_mode = $9, lead_min = $10, lag_min = $11, hvac_kw = $12, fixed_start = $13, fixed_end = $14,
				pca_run_tag_id = $15, pca_power_tag_id = $16, gpu_run_tag_id = $17, gpu_power_tag_id = $18, avail_tag_id = $19,
				enabled = $20
			WHERE org_id = $1 AND id = $21`, append(args, id)...)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if pe, ok := err.(*pq.Error); ok && pe.Code == "23505" {
			return nil, invalid("gate %s exists already", g.Code)
		}
		return nil, err
	}
	return st.GetGate(ctx, org, id)
}

// DeleteGate deletes a gate.
func (st *Store) DeleteGate(ctx context.Context, org, id int) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM airport_gates WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Modes of a gate's HVAC.
const (
	ModeAuto = "auto"
	ModeOn   = "on"
	ModeOff  = "off"
)

// SetMode overrides a gate's HVAC by hand (on or off, until a time or
// until put back to auto) or gives it back to the flights.
func (st *Store) SetMode(ctx context.Context, org, id int, mode string, until *time.Time, by string) (*Gate, error) {
	if mode != ModeAuto && mode != ModeOn && mode != ModeOff {
		return nil, invalid("mode is auto, on or off")
	}
	if mode == ModeAuto {
		until = nil
	}
	if until != nil && !until.After(time.Now()) {
		return nil, invalid("until is in the past")
	}
	res, err := st.DB.ExecContext(ctx, `UPDATE airport_gates SET mode = $3, mode_until = $4, mode_by = $5 WHERE id = $1 AND org_id = $2`,
		id, org, mode, until, by)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return st.GetGate(ctx, org, id)
}

// ---- flights ----------------------------------------------------------------

const flightCols = `id, flight, direction, to_char(sched_date, 'YYYY-MM-DD'), airline, gate, stand, aircraft_type, scheduled, estimated,
	actual, passengers, status, source, updated_at`

func scanFlight(sc interface{ Scan(...interface{}) error }) (Flight, error) {
	var f Flight
	var est, act sql.NullTime
	var pax sql.NullInt64
	if err := sc.Scan(&f.ID, &f.Flight, &f.Direction, &f.SchedDate, &f.Airline, &f.Gate, &f.Stand, &f.AircraftType, &f.Scheduled,
		&est, &act, &pax, &f.Status, &f.Source, &f.UpdatedAt); err != nil {
		return f, err
	}
	if est.Valid {
		f.Estimated = &est.Time
	}
	if act.Valid {
		f.Actual = &act.Time
	}
	if pax.Valid {
		n := int(pax.Int64)
		f.Passengers = &n
	}
	return f, nil
}

// FlightFilter narrows a list of flights.
type FlightFilter struct {
	From, To time.Time
	Gate     string
	Airline  string
}

// ListFlights lists the flights whose best time is in [from, to), by time.
func (st *Store) ListFlights(ctx context.Context, org int, f *FlightFilter) ([]Flight, error) {
	q := `SELECT ` + flightCols + ` FROM airport_flights WHERE org_id = $1
		AND COALESCE(actual, estimated, scheduled) >= $2 AND COALESCE(actual, estimated, scheduled) < $3`
	args := []interface{}{org, f.From, f.To}
	if f.Gate != "" {
		args = append(args, strings.ToUpper(f.Gate))
		q += fmt.Sprintf(" AND gate = $%d", len(args))
	}
	if f.Airline != "" {
		args = append(args, strings.ToUpper(f.Airline))
		q += fmt.Sprintf(" AND upper(airline) = $%d", len(args))
	}
	rows, err := st.DB.QueryContext(ctx, q+` ORDER BY COALESCE(actual, estimated, scheduled), flight LIMIT 5000`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Flight{}
	for rows.Next() {
		fl, err := scanFlight(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, fl)
	}
	return out, rows.Err()
}

// GetFlight reads one flight.
func (st *Store) GetFlight(ctx context.Context, org int, id int64) (*Flight, error) {
	f, err := scanFlight(st.DB.QueryRowContext(ctx, `SELECT `+flightCols+` FROM airport_flights WHERE id = $1 AND org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// ImportResult says what an import did.
type ImportResult struct {
	Records   int      `json:"records"`
	Created   int      `json:"created"`
	Updated   int      `json:"updated"`
	Unchanged int      `json:"unchanged"`
	Errors    int      `json:"errors"`
	Notes     []string `json:"notes,omitempty"`
}

func (r *ImportResult) note(format string, a ...interface{}) {
	if len(r.Notes) < 50 {
		r.Notes = append(r.Notes, fmt.Sprintf(format, a...))
	}
}

// Import stores records as flights: new ones created, known ones updated in
// the fields the record carries, the same record twice changing nothing.
func (st *Store) Import(ctx context.Context, org int, recs []Record, f *Format, source string, connectorID *int) (*ImportResult, error) {
	s, err := st.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	loc := s.Location()
	res := &ImportResult{Records: len(recs)}
	for i, r := range recs {
		in, err := r.ToFlight(f, loc)
		if err != nil {
			res.Errors++
			res.note("record %d: %v", i+1, err)
			continue
		}
		action, err := st.Upsert(ctx, org, in, source, connectorID)
		if err != nil {
			return res, err
		}
		switch action {
		case "created":
			res.Created++
		case "updated":
			res.Updated++
		default:
			res.Unchanged++
		}
	}
	return res, nil
}

// Upsert stores one flight: "created", "updated" or "unchanged".
func (st *Store) Upsert(ctx context.Context, org int, in *FlightInput, source string, connectorID *int) (string, error) {
	cur, err := scanFlight(st.DB.QueryRowContext(ctx, `SELECT `+flightCols+` FROM airport_flights
		WHERE org_id = $1 AND flight = $2 AND direction = $3 AND sched_date = $4`, org, in.Flight.Flight, in.Direction, in.SchedDate))
	if errors.Is(err, sql.ErrNoRows) {
		_, err = st.DB.ExecContext(ctx, `
			INSERT INTO airport_flights (org_id, flight, direction, sched_date, airline, gate, stand, aircraft_type, scheduled,
				estimated, actual, passengers, status, source, connector_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
			ON CONFLICT (org_id, flight, direction, sched_date) DO NOTHING`,
			org, in.Flight.Flight, in.Direction, in.SchedDate, in.Airline, in.Gate, in.Stand, in.AircraftType, in.Scheduled,
			in.Estimated, in.Actual, in.Passengers, in.Status, source, nullInt(connectorID))
		return "created", err
	}
	if err != nil {
		return "", err
	}
	next := cur
	merge(&next, in)
	if same(&cur, &next) {
		return "unchanged", nil
	}
	_, err = st.DB.ExecContext(ctx, `UPDATE airport_flights SET airline = $2, gate = $3, stand = $4, aircraft_type = $5, scheduled = $6,
		estimated = $7, actual = $8, passengers = $9, status = $10, source = $11, updated_at = now() WHERE id = $1`,
		cur.ID, next.Airline, next.Gate, next.Stand, next.AircraftType, next.Scheduled, next.Estimated, next.Actual, next.Passengers,
		next.Status, source)
	return "updated", err
}

// merge copies into f what the record carried.
func merge(f *Flight, in *FlightInput) {
	f.Scheduled = in.Scheduled
	if in.Set["estimated"] {
		f.Estimated = in.Estimated
	}
	if in.Set["actual"] {
		f.Actual = in.Actual
	}
	if in.Set[FGate] {
		f.Gate = in.Gate
	}
	if in.Set[FStand] {
		f.Stand = in.Stand
	}
	if in.Set[FAircraft] {
		f.AircraftType = in.AircraftType
	}
	if in.Set[FAirline] {
		f.Airline = in.Airline
	}
	if in.Set[FStatus] {
		f.Status = in.Status
	}
	if in.Set[FPassengers] {
		f.Passengers = in.Passengers
	}
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func same(a, b *Flight) bool {
	pax := func(p *int) int {
		if p == nil {
			return -1
		}
		return *p
	}
	return a.Scheduled.Equal(b.Scheduled) && sameTime(a.Estimated, b.Estimated) && sameTime(a.Actual, b.Actual) &&
		a.Gate == b.Gate && a.Stand == b.Stand && a.AircraftType == b.AircraftType && a.Airline == b.Airline &&
		a.Status == b.Status && pax(a.Passengers) == pax(b.Passengers)
}

// SetPassengers records a flight's passengers by hand.
func (st *Store) SetPassengers(ctx context.Context, org int, id int64, n int) error {
	if n < 0 || n > 2000 {
		return invalid("passengers is 0 to 2000")
	}
	res, err := st.DB.ExecContext(ctx, `UPDATE airport_flights SET passengers = $3, updated_at = now() WHERE id = $1 AND org_id = $2`, id, org, n)
	if err != nil {
		return err
	}
	if c, _ := res.RowsAffected(); c == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteFlight deletes a flight.
func (st *Store) DeleteFlight(ctx context.Context, org int, id int64) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM airport_flights WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if c, _ := res.RowsAffected(); c == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- HVAC actions -----------------------------------------------------------

// HVACAction is a command the pack sent to a gate's HVAC.
type HVACAction struct {
	ID       int64     `json:"id"`
	GateID   int       `json:"gate_id"`
	Gate     string    `json:"gate"`
	Action   string    `json:"action"`
	Reason   string    `json:"reason"`
	FlightID *int64    `json:"flight_id,omitempty"`
	OK       bool      `json:"ok"`
	Detail   string    `json:"detail"`
	At       time.Time `json:"at"`
}

// RecordAction logs a command and, when it was sent, the gate's state.
func (st *Store) RecordAction(ctx context.Context, org int, g *Gate, on bool, reason string, flight *int64, ok bool, detail string, at time.Time) error {
	action := ModeOff
	if on {
		action = ModeOn
	}
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO airport_hvac_actions (org_id, gate_id, action, reason, flight_id, ok, detail, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, org, g.ID, action, reason, flight, ok, truncate(detail, 500), at); err != nil {
		return err
	}
	if !ok {
		return nil
	}
	_, err := st.DB.ExecContext(ctx, `UPDATE airport_gates SET hvac_state = $3, hvac_changed_at = $4 WHERE id = $1 AND org_id = $2`,
		g.ID, org, action, at)
	return err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// ListActions lists a gate's (or every gate's) commands in [from, to).
func (st *Store) ListActions(ctx context.Context, org, gateID int, from, to time.Time) ([]HVACAction, error) {
	q := `SELECT a.id, a.gate_id, g.code, a.action, a.reason, a.flight_id, a.ok, a.detail, a.at FROM airport_hvac_actions a
		JOIN airport_gates g ON g.id = a.gate_id WHERE a.org_id = $1 AND a.at >= $2 AND a.at < $3`
	args := []interface{}{org, from, to}
	if gateID > 0 {
		q += ` AND a.gate_id = $4`
		args = append(args, gateID)
	}
	rows, err := st.DB.QueryContext(ctx, q+` ORDER BY a.at, a.id LIMIT 10000`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []HVACAction{}
	for rows.Next() {
		var a HVACAction
		var fl sql.NullInt64
		if err := rows.Scan(&a.ID, &a.GateID, &a.Gate, &a.Action, &a.Reason, &fl, &a.OK, &a.Detail, &a.At); err != nil {
			return nil, err
		}
		if fl.Valid {
			a.FlightID = &fl.Int64
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ---- the plan of a gate -----------------------------------------------------

// GatePlan is a gate's flights, its windows and its commands over a period.
type GatePlan struct {
	Gate    Gate         `json:"gate"`
	Flights []Flight     `json:"flights"`
	Windows []Window     `json:"windows"`
	Actions []HVACAction `json:"actions"`
	Desired string       `json:"desired"`
	Next    *Window      `json:"next,omitempty"`
}

// Plan is a gate's plan over [from, to): its flights (with a margin so a
// window that starts before from is whole), its windows, its commands.
func (st *Store) Plan(ctx context.Context, org int, g *Gate, s *Settings, from, to, now time.Time) (*GatePlan, error) {
	p := s.Params(g)
	margin := p.Lead + p.Boarding + p.ArrivalDwell + p.Lag + p.MergeGap + time.Hour
	flights, err := st.ListFlights(ctx, org, &FlightFilter{From: from.Add(-margin), To: to.Add(margin), Gate: g.Code})
	if err != nil {
		return nil, err
	}
	actions, err := st.ListActions(ctx, org, g.ID, from, to)
	if err != nil {
		return nil, err
	}
	ws := Windows(flights, p)
	plan := &GatePlan{Gate: *g, Flights: flights, Windows: ws, Actions: actions}
	plan.Desired = Desired(g, ws, now)
	plan.Next = Next(ws, now)
	return plan, nil
}

// Desired is the state a gate's HVAC should be in at now: the hand
// override while it lasts, else on within a window.
func Desired(g *Gate, ws []Window, now time.Time) string {
	if g.Mode == ModeOn || g.Mode == ModeOff {
		if g.ModeUntil == nil || now.Before(*g.ModeUntil) {
			return g.Mode
		}
	}
	if Due(ws, now) != nil {
		return ModeOn
	}
	return ModeOff
}
