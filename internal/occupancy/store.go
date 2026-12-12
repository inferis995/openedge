package occupancy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/lib/pq"
)

// Store reads and writes the module's tables, every query scoped by the
// organization.
type Store struct {
	DB *sql.DB
}

func intPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	x := int(v.Int64)
	return &x
}

func nullInt(p *int) interface{} {
	if p == nil {
		return nil
	}
	return *p
}

const spaceCols = `s.id, s.org_id, s.site_id, s.name, s.floor, s.capacity, s.area_m2, s.on_delay_s, s.off_delay_s, s.count_mode, s.sources,
	s.scene_occupied_id, s.scene_vacant_id, s.schedule_id, s.override_value, s.override_max_min, s.energy_meter_id, s.underused_pct,
	s.enabled, s.notes, st.occupied, st.count, st.booked, st.raw, st.raw_since, st.since, st.stale, st.updated_at`

func scanSpace(row interface{ Scan(...interface{}) error }) (*Space, error) {
	var s Space
	var sources, override []byte
	var sceneOn, sceneOff, sched, meter sql.NullInt64
	var occ, booked, raw, stale sql.NullBool
	var count sql.NullInt64
	var rawSince, since, upd sql.NullTime
	if err := row.Scan(&s.ID, &s.OrgID, &s.SiteID, &s.Name, &s.Floor, &s.Capacity, &s.AreaM2, &s.OnDelayS, &s.OffDelayS, &s.CountMode,
		&sources, &sceneOn, &sceneOff, &sched, &override, &s.OverrideMaxMin, &meter, &s.UnderusedPct, &s.Enabled, &s.Notes,
		&occ, &count, &booked, &raw, &rawSince, &since, &stale, &upd); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(sources, &s.Sources)
	if s.Sources == nil {
		s.Sources = []Source{}
	}
	if len(override) > 0 {
		s.OverrideValue = override
	}
	s.SceneOccupiedID, s.SceneVacantID, s.ScheduleID, s.EnergyMeterID = intPtr(sceneOn), intPtr(sceneOff), intPtr(sched), intPtr(meter)
	if upd.Valid {
		s.State = &State{Occupied: occ.Bool, Count: int(count.Int64), Booked: booked.Bool, Raw: raw.Bool, RawSince: rawSince.Time,
			Since: since.Time, Stale: stale.Bool, UpdatedAt: upd.Time}
	}
	return &s, nil
}

const spaceFrom = ` FROM occupancy_spaces s LEFT JOIN occupancy_state st ON st.space_id = s.id`

// ListSpaces lists an organization's spaces with their state (org 0: every
// organization's enabled spaces, for the engine; site 0: every site).
func (st *Store) ListSpaces(ctx context.Context, org, site int) ([]Space, error) {
	q := `SELECT ` + spaceCols + spaceFrom + ` WHERE `
	var args []interface{}
	if org > 0 {
		q += `s.org_id = $1 AND ($2 = 0 OR s.site_id = $2)`
		args = []interface{}{org, site}
	} else {
		q += `s.enabled`
	}
	rows, err := st.DB.QueryContext(ctx, q+` ORDER BY s.name, s.id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Space{}
	for rows.Next() {
		s, serr := scanSpace(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *s)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if org > 0 {
		st.fillAliases(ctx, out)
	}
	return out, nil
}

// fillAliases names the sources' tags.
func (st *Store) fillAliases(ctx context.Context, list []Space) {
	var ids []int64
	for i := range list {
		for _, s := range list[i].Sources {
			ids = append(ids, int64(s.TagID))
		}
	}
	if len(ids) == 0 {
		return
	}
	rows, err := st.DB.QueryContext(ctx, `SELECT id, alias FROM tags WHERE id = ANY($1)`, pq.Int64Array(ids))
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	alias := map[int]string{}
	for rows.Next() {
		var id int
		var a string
		if rows.Scan(&id, &a) == nil {
			alias[id] = a
		}
	}
	for i := range list {
		for j := range list[i].Sources {
			list[i].Sources[j].Alias = alias[list[i].Sources[j].TagID]
		}
	}
}

// GetSpace reads one space.
func (st *Store) GetSpace(ctx context.Context, org, id int) (*Space, error) {
	s, err := scanSpace(st.DB.QueryRowContext(ctx, `SELECT `+spaceCols+spaceFrom+` WHERE s.org_id = $1 AND s.id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	list := []Space{*s}
	st.fillAliases(ctx, list)
	return &list[0], nil
}

// checkRefs checks what a space points at is the organization's.
func (st *Store) checkRefs(ctx context.Context, org int, s *Space) error {
	exists := func(q string, args ...interface{}) bool {
		var ok bool
		return st.DB.QueryRowContext(ctx, q, args...).Scan(&ok) == nil && ok
	}
	if !exists(`SELECT EXISTS (SELECT 1 FROM sites WHERE id = $1 AND org_id = $2)`, s.SiteID, org) {
		return invalid("site %d is not a site of this organization", s.SiteID)
	}
	for _, src := range s.Sources {
		if !exists(`SELECT EXISTS (SELECT 1 FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
			JOIN sites si ON si.id = a.site_id WHERE t.id = $1 AND si.org_id = $2)`, src.TagID, org) {
			return invalid("tag %d is not a tag of this organization", src.TagID)
		}
	}
	for name, id := range map[string]*int{"scene_occupied_id": s.SceneOccupiedID, "scene_vacant_id": s.SceneVacantID} {
		if id != nil && !exists(`SELECT EXISTS (SELECT 1 FROM automation_scenes WHERE id = $1 AND org_id = $2)`, *id, org) {
			return invalid("%s: scene %d is not a scene of this organization", name, *id)
		}
	}
	if s.ScheduleID != nil && !exists(`SELECT EXISTS (SELECT 1 FROM automation_schedules WHERE id = $1 AND org_id = $2)`, *s.ScheduleID, org) {
		return invalid("schedule %d is not a time program of this organization", *s.ScheduleID)
	}
	if s.EnergyMeterID != nil && !exists(`SELECT EXISTS (SELECT 1 FROM energy_meters WHERE id = $1 AND org_id = $2)`, *s.EnergyMeterID, org) {
		return invalid("meter %d is not an energy meter of this organization", *s.EnergyMeterID)
	}
	return nil
}

// SaveSpace creates (ID 0) or replaces a space.
func (st *Store) SaveSpace(ctx context.Context, org int, s *Space) (*Space, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if err := st.checkRefs(ctx, org, s); err != nil {
		return nil, err
	}
	sources, _ := json.Marshal(s.Sources)
	var override interface{}
	if len(s.OverrideValue) > 0 {
		override = []byte(s.OverrideValue)
	}
	args := []interface{}{org, s.SiteID, s.Name, s.Floor, s.Capacity, s.AreaM2, s.OnDelayS, s.OffDelayS, s.CountMode, sources,
		nullInt(s.SceneOccupiedID), nullInt(s.SceneVacantID), nullInt(s.ScheduleID), override, s.OverrideMaxMin, nullInt(s.EnergyMeterID),
		s.UnderusedPct, s.Enabled, s.Notes}
	var err error
	id := s.ID
	if id == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO occupancy_spaces (org_id, site_id, name, floor, capacity, area_m2, on_delay_s, off_delay_s,
			count_mode, sources, scene_occupied_id, scene_vacant_id, schedule_id, override_value, override_max_min, energy_meter_id,
			underused_pct, enabled, notes) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19) RETURNING id`, args...).Scan(&id)
	} else {
		var res sql.Result
		res, err = st.DB.ExecContext(ctx, `UPDATE occupancy_spaces SET site_id = $2, name = $3, floor = $4, capacity = $5, area_m2 = $6,
			on_delay_s = $7, off_delay_s = $8, count_mode = $9, sources = $10, scene_occupied_id = $11, scene_vacant_id = $12,
			schedule_id = $13, override_value = $14, override_max_min = $15, energy_meter_id = $16, underused_pct = $17, enabled = $18,
			notes = $19 WHERE org_id = $1 AND id = $20`, append(args, id)...)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	var pe *pq.Error
	if errors.As(err, &pe) && pe.Code == "23505" {
		return nil, invalid("a space named %q exists already on this site", s.Name)
	}
	if err != nil {
		return nil, err
	}
	return st.GetSpace(ctx, org, id)
}

// DeleteSpace deletes a space with its history.
func (st *Store) DeleteSpace(ctx context.Context, org, id int) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM occupancy_spaces WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- state, hours, events ---------------------------------------------------

// SaveState stores a space's state.
func (st *Store) SaveState(ctx context.Context, org, space int, s *State) error {
	_, err := st.DB.ExecContext(ctx, `INSERT INTO occupancy_state (space_id, org_id, occupied, count, booked, raw, raw_since, since, stale, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT (space_id) DO UPDATE SET occupied = EXCLUDED.occupied, count = EXCLUDED.count,
		booked = EXCLUDED.booked, raw = EXCLUDED.raw, raw_since = EXCLUDED.raw_since, since = EXCLUDED.since, stale = EXCLUDED.stale,
		updated_at = EXCLUDED.updated_at`, space, org, s.Occupied, s.Count, s.Booked, s.Raw, s.RawSince, s.Since, s.Stale, s.UpdatedAt)
	return err
}

// AddHour adds seconds of state to a space's hour.
func (st *Store) AddHour(ctx context.Context, org, space int, r *HourRow) error {
	_, err := st.DB.ExecContext(ctx, `INSERT INTO occupancy_hourly (space_id, org_id, hour, observed_s, occupied_s, count_s, booked_s,
		booked_vacant_s, max_count) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT (space_id, hour) DO UPDATE SET
		observed_s = occupancy_hourly.observed_s + EXCLUDED.observed_s, occupied_s = occupancy_hourly.occupied_s + EXCLUDED.occupied_s,
		count_s = occupancy_hourly.count_s + EXCLUDED.count_s, booked_s = occupancy_hourly.booked_s + EXCLUDED.booked_s,
		booked_vacant_s = occupancy_hourly.booked_vacant_s + EXCLUDED.booked_vacant_s,
		max_count = GREATEST(occupancy_hourly.max_count, EXCLUDED.max_count)`,
		space, org, r.Hour, r.ObservedS, r.OccupiedS, r.CountS, r.BookedS, r.BookedVacantS, r.MaxCount)
	return err
}

// Hours reads a space's hours in [from, to).
func (st *Store) Hours(ctx context.Context, org int, spaces []int, from, to time.Time) (map[int][]HourRow, error) {
	ids := make(pq.Int64Array, len(spaces))
	for i, v := range spaces {
		ids[i] = int64(v)
	}
	rows, err := st.DB.QueryContext(ctx, `SELECT space_id, hour, observed_s, occupied_s, count_s, booked_s, booked_vacant_s, max_count
		FROM occupancy_hourly WHERE org_id = $1 AND space_id = ANY($2) AND hour >= $3 AND hour < $4 ORDER BY hour`, org, ids, from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int][]HourRow{}
	for rows.Next() {
		var id int
		var r HourRow
		if err := rows.Scan(&id, &r.Hour, &r.ObservedS, &r.OccupiedS, &r.CountS, &r.BookedS, &r.BookedVacantS, &r.MaxCount); err != nil {
			return nil, err
		}
		out[id] = append(out[id], r)
	}
	return out, rows.Err()
}

// Event is a change of a space's state with what the hooks did.
type Event struct {
	ID       int64     `json:"id"`
	SpaceID  int       `json:"space_id"`
	Space    string    `json:"space"`
	At       time.Time `json:"at"`
	Occupied bool      `json:"occupied"`
	Count    int       `json:"count"`
	Detail   string    `json:"detail"`
}

// AddEvent logs a change of state.
func (st *Store) AddEvent(ctx context.Context, org int, e *Event) error {
	_, err := st.DB.ExecContext(ctx, `INSERT INTO occupancy_events (org_id, space_id, at, occupied, count, detail) VALUES ($1,$2,$3,$4,$5,$6)`,
		org, e.SpaceID, e.At, e.Occupied, e.Count, e.Detail)
	return err
}

// Events lists the latest changes (space 0: every space).
func (st *Store) Events(ctx context.Context, org, space, limit int) ([]Event, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := st.DB.QueryContext(ctx, `SELECT e.id, e.space_id, s.name, e.at, e.occupied, e.count, e.detail FROM occupancy_events e
		JOIN occupancy_spaces s ON s.id = e.space_id WHERE e.org_id = $1 AND ($2 = 0 OR e.space_id = $2) ORDER BY e.at DESC, e.id DESC LIMIT $3`,
		org, space, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.SpaceID, &e.Space, &e.At, &e.Occupied, &e.Count, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---- bookings --------------------------------------------------------------

const bookingCols = `id, org_id, space_id, external_id, title, organizer, starts_at, ends_at, attendees, cancelled, source`

// SaveBooking creates a booking, or updates the one with the same source
// and external id (a calendar pushing the same meeting again).
func (st *Store) SaveBooking(ctx context.Context, org int, b *Booking) (*Booking, error) {
	if b.Source == "" {
		b.Source = "api"
	}
	if err := b.Validate(); err != nil {
		return nil, err
	}
	var ok bool
	if err := st.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM occupancy_spaces WHERE id = $1 AND org_id = $2)`, b.SpaceID, org).Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return nil, invalid("space %d is not a space of this organization", b.SpaceID)
	}
	args := []interface{}{org, b.SpaceID, b.ExternalID, b.Title, b.Organizer, b.StartsAt, b.EndsAt, b.Attendees, b.Cancelled, b.Source}
	var err error
	if b.ExternalID != "" {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO occupancy_bookings (org_id, space_id, external_id, title, organizer, starts_at, ends_at,
			attendees, cancelled, source) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
			ON CONFLICT (org_id, source, external_id) WHERE external_id <> '' DO UPDATE SET space_id = EXCLUDED.space_id, title = EXCLUDED.title,
			organizer = EXCLUDED.organizer, starts_at = EXCLUDED.starts_at, ends_at = EXCLUDED.ends_at, attendees = EXCLUDED.attendees,
			cancelled = EXCLUDED.cancelled RETURNING id`, args...).Scan(&b.ID)
	} else {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO occupancy_bookings (org_id, space_id, external_id, title, organizer, starts_at, ends_at,
			attendees, cancelled, source) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, args...).Scan(&b.ID)
	}
	b.OrgID = org
	return b, err
}

// Bookings lists bookings overlapping [from, to) (space 0: every space).
func (st *Store) Bookings(ctx context.Context, org, space int, from, to time.Time) ([]Booking, error) {
	q := `SELECT ` + bookingCols + ` FROM occupancy_bookings WHERE ends_at > $3 AND starts_at < $4`
	args := []interface{}{org, space, from, to}
	if org > 0 {
		q += ` AND org_id = $1 AND ($2 = 0 OR space_id = $2)`
	} else {
		q += ` AND $1 = 0 AND $2 = 0 AND NOT cancelled`
	}
	rows, err := st.DB.QueryContext(ctx, q+` ORDER BY starts_at LIMIT 5000`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Booking{}
	for rows.Next() {
		var b Booking
		if err := rows.Scan(&b.ID, &b.OrgID, &b.SpaceID, &b.ExternalID, &b.Title, &b.Organizer, &b.StartsAt, &b.EndsAt, &b.Attendees,
			&b.Cancelled, &b.Source); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// DeleteBooking deletes a booking.
func (st *Store) DeleteBooking(ctx context.Context, org, id int) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM occupancy_bookings WHERE org_id = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
