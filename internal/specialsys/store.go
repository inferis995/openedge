package specialsys

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/lib/pq"
)

// Alarms opens and clears the ISA-18.2 alarms of the points (core-api sends
// each change through the path every alarm takes: notifications, the
// namespace, the workflow).
type Alarms interface {
	Open(ctx context.Context, tagID int, alarmType, severity, message string, at time.Time) (int, error)
	Clear(ctx context.Context, eventID int, message string, at time.Time) error
}

// Store reads and writes the module's tables, every query scoped by the
// organization.
type Store struct {
	DB     *sql.DB
	Alarms Alarms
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

func isUnique(err error) bool {
	var pe *pq.Error
	return errors.As(err, &pe) && pe.Code == "23505"
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (st *Store) exists(ctx context.Context, q string, args ...interface{}) bool {
	var ok bool
	return st.DB.QueryRowContext(ctx, q, args...).Scan(&ok) == nil && ok
}

func (st *Store) tagOfOrg(ctx context.Context, org, tag int) bool {
	return st.exists(ctx, `SELECT EXISTS (SELECT 1 FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id WHERE t.id = $1 AND s.org_id = $2)`, tag, org)
}

// ---- systems ---------------------------------------------------------------

const systemCols = `s.id, s.org_id, s.site_id, s.kind, s.name, s.vendor, s.model, s.notes, COALESCE(s.ingest_key, ''), s.mapping, s.auto_create,
	s.commands_enabled, s.commands, s.enabled, s.alarm_tag_id`

func scanSystem(row interface{ Scan(...interface{}) error }) (*System, error) {
	var s System
	var mapping, commands []byte
	var tag sql.NullInt64
	if err := row.Scan(&s.ID, &s.OrgID, &s.SiteID, &s.Kind, &s.Name, &s.Vendor, &s.Model, &s.Notes, &s.IngestKey, &mapping, &s.AutoCreate,
		&s.CommandsEnabled, &commands, &s.Enabled, &tag); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(mapping, &s.Mapping)
	_ = json.Unmarshal(commands, &s.Commands)
	if s.Mapping.StateMap == nil {
		s.Mapping.StateMap = []StateRule{}
	}
	if s.Commands == nil {
		s.Commands = []Command{}
	}
	s.AlarmTagID = intPtr(tag)
	return &s, nil
}

// ListSystems lists the organization's systems with their counts by state
// (site 0: every site).
func (st *Store) ListSystems(ctx context.Context, org, site int) ([]System, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+systemCols+` FROM special_systems s WHERE s.org_id = $1 AND ($2 = 0 OR s.site_id = $2)
		ORDER BY s.name, s.id`, org, site)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []System{}
	idx := map[int]int{}
	for rows.Next() {
		s, serr := scanSystem(rows)
		if serr != nil {
			return nil, serr
		}
		s.Counts = map[string]int{}
		idx[s.ID] = len(out)
		out = append(out, *s)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	crows, err := st.DB.QueryContext(ctx, `SELECT system_id, state, COUNT(*) FROM special_points WHERE org_id = $1 GROUP BY system_id, state`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = crows.Close() }()
	for crows.Next() {
		var id, n int
		var state string
		if err := crows.Scan(&id, &state, &n); err != nil {
			return nil, err
		}
		if i, ok := idx[id]; ok {
			out[i].Counts[state] = n
		}
	}
	return out, crows.Err()
}

// GetSystem reads one system.
func (st *Store) GetSystem(ctx context.Context, org, id int) (*System, error) {
	s, err := scanSystem(st.DB.QueryRowContext(ctx, `SELECT `+systemCols+` FROM special_systems s WHERE s.org_id = $1 AND s.id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return s, err
}

// SystemByKey reads the system of an ingest key.
func (st *Store) SystemByKey(ctx context.Context, org int, key string) (*System, error) {
	s, err := scanSystem(st.DB.QueryRowContext(ctx, `SELECT `+systemCols+` FROM special_systems s WHERE s.org_id = $1 AND s.ingest_key = $2`, org, key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return s, err
}

// SaveSystem creates (ID 0) or replaces a system. Enabling its commands is
// the caller's to audit.
func (st *Store) SaveSystem(ctx context.Context, org int, s *System) (*System, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if !st.exists(ctx, `SELECT EXISTS (SELECT 1 FROM sites WHERE id = $1 AND org_id = $2)`, s.SiteID, org) {
		return nil, invalid("site %d is not a site of this organization", s.SiteID)
	}
	for _, c := range s.Commands {
		if !st.tagOfOrg(ctx, org, c.TagID) {
			return nil, invalid("command %s: tag %d is not a tag of this organization", c.Key, c.TagID)
		}
	}
	mapping, _ := json.Marshal(s.Mapping)
	commands, _ := json.Marshal(s.Commands)
	var key interface{}
	if s.IngestKey != "" {
		key = s.IngestKey
	}
	args := []interface{}{org, s.SiteID, s.Kind, s.Name, s.Vendor, s.Model, s.Notes, key, mapping, s.AutoCreate, s.CommandsEnabled, commands, s.Enabled}
	var err error
	id := s.ID
	if id == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO special_systems (org_id, site_id, kind, name, vendor, model, notes, ingest_key, mapping,
			auto_create, commands_enabled, commands, enabled) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING id`, args...).Scan(&id)
	} else {
		err = affected(st.DB.ExecContext(ctx, `UPDATE special_systems SET site_id = $2, kind = $3, name = $4, vendor = $5, model = $6, notes = $7,
			ingest_key = $8, mapping = $9, auto_create = $10, commands_enabled = $11, commands = $12, enabled = $13 WHERE org_id = $1 AND id = $14`,
			append(args, id)...))
	}
	if isUnique(err) {
		return nil, invalid("a system with that name or ingest key exists already")
	}
	if err != nil {
		return nil, err
	}
	return st.GetSystem(ctx, org, id)
}

// DeleteSystem deletes a system, clearing the alarms its points hold.
func (st *Store) DeleteSystem(ctx context.Context, org, id int) error {
	points, err := st.ListPoints(ctx, org, id)
	if err != nil {
		return err
	}
	if err := affected(st.DB.ExecContext(ctx, `DELETE FROM special_systems WHERE org_id = $1 AND id = $2`, org, id)); err != nil {
		return err
	}
	st.clearAlarms(ctx, points, "system removed")
	return nil
}

func (st *Store) clearAlarms(ctx context.Context, points []Point, why string) {
	if st.Alarms == nil {
		return
	}
	for i := range points {
		if points[i].AlarmEventID != nil {
			_ = st.Alarms.Clear(ctx, *points[i].AlarmEventID, points[i].Name+": "+why, time.Now())
		}
	}
}

// ---- points ----------------------------------------------------------------

const pointCols = `p.id, p.org_id, p.system_id, p.kind, p.code, p.name, p.location, p.tag_id, p.state_map, p.camera_id, p.state, p.state_text,
	p.since, p.alarm_event_id, p.last_value`

func scanPoint(row interface{ Scan(...interface{}) error }) (*Point, error) {
	var p Point
	var tag, cam, alarm sql.NullInt64
	var rules []byte
	var since sql.NullTime
	if err := row.Scan(&p.ID, &p.OrgID, &p.SystemID, &p.Kind, &p.Code, &p.Name, &p.Location, &tag, &rules, &cam, &p.State, &p.StateText,
		&since, &alarm, &p.LastValue); err != nil {
		return nil, err
	}
	p.TagID, p.CameraID, p.AlarmEventID = intPtr(tag), intPtr(cam), intPtr(alarm)
	_ = json.Unmarshal(rules, &p.StateMap)
	if p.StateMap == nil {
		p.StateMap = []StateRule{}
	}
	if since.Valid {
		t := since.Time
		p.Since = &t
	}
	return &p, nil
}

func (st *Store) queryPoints(ctx context.Context, where string, args ...interface{}) ([]Point, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+pointCols+` FROM special_points p WHERE `+where+` ORDER BY p.name, p.id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Point{}
	for rows.Next() {
		p, err := scanPoint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// ListPoints lists a system's points (system 0: every point of the
// organization).
func (st *Store) ListPoints(ctx context.Context, org, system int) ([]Point, error) {
	return st.queryPoints(ctx, `p.org_id = $1 AND ($2 = 0 OR p.system_id = $2)`, org, system)
}

// GetPoint reads one point.
func (st *Store) GetPoint(ctx context.Context, org, id int) (*Point, error) {
	list, err := st.queryPoints(ctx, `p.org_id = $1 AND p.id = $2`, org, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

// SavePoint creates (ID 0) or replaces a point (its live state stays).
func (st *Store) SavePoint(ctx context.Context, org int, p *Point) (*Point, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if !st.exists(ctx, `SELECT EXISTS (SELECT 1 FROM special_systems WHERE id = $1 AND org_id = $2)`, p.SystemID, org) {
		return nil, invalid("system %d is not a system of this organization", p.SystemID)
	}
	if p.TagID != nil && !st.tagOfOrg(ctx, org, *p.TagID) {
		return nil, invalid("tag %d is not a tag of this organization", *p.TagID)
	}
	if p.CameraID != nil && !st.exists(ctx, `SELECT EXISTS (SELECT 1 FROM special_cameras WHERE id = $1 AND org_id = $2)`, *p.CameraID, org) {
		return nil, invalid("camera %d is not a camera of this organization", *p.CameraID)
	}
	rules, _ := json.Marshal(p.StateMap)
	var err error
	id := p.ID
	if id == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO special_points (org_id, system_id, kind, code, name, location, tag_id, state_map, camera_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, org, p.SystemID, p.Kind, p.Code, p.Name, p.Location, nullInt(p.TagID), rules,
			nullInt(p.CameraID)).Scan(&id)
	} else {
		err = affected(st.DB.ExecContext(ctx, `UPDATE special_points SET system_id = $3, kind = $4, code = $5, name = $6, location = $7, tag_id = $8,
			state_map = $9, camera_id = $10 WHERE org_id = $1 AND id = $2`, org, id, p.SystemID, p.Kind, p.Code, p.Name, p.Location,
			nullInt(p.TagID), rules, nullInt(p.CameraID)))
	}
	if isUnique(err) {
		return nil, invalid("the system has a point with code %q already", p.Code)
	}
	if err != nil {
		return nil, err
	}
	return st.GetPoint(ctx, org, id)
}

// DeletePoint deletes a point, clearing its alarm.
func (st *Store) DeletePoint(ctx context.Context, org, id int) error {
	p, err := st.GetPoint(ctx, org, id)
	if err != nil {
		return err
	}
	if err := affected(st.DB.ExecContext(ctx, `DELETE FROM special_points WHERE org_id = $1 AND id = $2`, org, id)); err != nil {
		return err
	}
	st.clearAlarms(ctx, []Point{*p}, "point removed")
	return nil
}

// TagPoints lists every point read from a tag, of every organization (for
// the watcher).
func (st *Store) TagPoints(ctx context.Context) ([]Point, error) {
	return st.queryPoints(ctx, `p.tag_id IS NOT NULL AND EXISTS (SELECT 1 FROM special_systems s WHERE s.id = p.system_id AND s.enabled)`)
}

// ---- cameras ---------------------------------------------------------------

// ListCameras lists the organization's cameras (site 0: every site).
func (st *Store) ListCameras(ctx context.Context, org, site int) ([]Camera, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT id, org_id, site_id, name, snapshot_url, stream_url, vms_url, notes FROM special_cameras
		WHERE org_id = $1 AND ($2 = 0 OR site_id = $2) ORDER BY name, id`, org, site)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Camera{}
	for rows.Next() {
		var c Camera
		if err := rows.Scan(&c.ID, &c.OrgID, &c.SiteID, &c.Name, &c.SnapshotURL, &c.StreamURL, &c.VMSURL, &c.Notes); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SaveCamera creates (ID 0) or replaces a camera.
func (st *Store) SaveCamera(ctx context.Context, org int, c *Camera) (*Camera, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if !st.exists(ctx, `SELECT EXISTS (SELECT 1 FROM sites WHERE id = $1 AND org_id = $2)`, c.SiteID, org) {
		return nil, invalid("site %d is not a site of this organization", c.SiteID)
	}
	var err error
	if c.ID == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO special_cameras (org_id, site_id, name, snapshot_url, stream_url, vms_url, notes)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, org, c.SiteID, c.Name, c.SnapshotURL, c.StreamURL, c.VMSURL, c.Notes).Scan(&c.ID)
	} else {
		err = affected(st.DB.ExecContext(ctx, `UPDATE special_cameras SET site_id = $3, name = $4, snapshot_url = $5, stream_url = $6, vms_url = $7,
			notes = $8 WHERE org_id = $1 AND id = $2`, org, c.ID, c.SiteID, c.Name, c.SnapshotURL, c.StreamURL, c.VMSURL, c.Notes))
	}
	if isUnique(err) {
		return nil, invalid("a camera named %q exists already", c.Name)
	}
	c.OrgID = org
	return c, err
}

// DeleteCamera deletes a camera (its points keep no camera).
func (st *Store) DeleteCamera(ctx context.Context, org, id int) error {
	return affected(st.DB.ExecContext(ctx, `DELETE FROM special_cameras WHERE org_id = $1 AND id = $2`, org, id))
}

// ---- events ----------------------------------------------------------------

// EventFilter narrows the log.
type EventFilter struct {
	SiteID, SystemID, PointID int
	State                     string
	Since                     *time.Time
	Limit                     int
}

// Events lists state changes, newest first, with the camera of each point.
func (st *Store) Events(ctx context.Context, org int, f *EventFilter) ([]Event, error) {
	q := `SELECT e.id, e.org_id, e.system_id, s.name, s.kind, e.point_id, p.name, p.code, e.state, e.prev, e.text, e.at, e.source, e.severity,
		e.alarm_event_id, c.id, c.name, c.snapshot_url, c.stream_url, c.vms_url
		FROM special_events e JOIN special_systems s ON s.id = e.system_id JOIN special_points p ON p.id = e.point_id
		LEFT JOIN special_cameras c ON c.id = p.camera_id WHERE e.org_id = $1`
	args := []interface{}{org}
	add := func(cond string, v interface{}) {
		args = append(args, v)
		q += fmt.Sprintf(" AND "+cond, len(args))
	}
	if f.SiteID > 0 {
		add("s.site_id = $%d", f.SiteID)
	}
	if f.SystemID > 0 {
		add("e.system_id = $%d", f.SystemID)
	}
	if f.PointID > 0 {
		add("e.point_id = $%d", f.PointID)
	}
	if f.State != "" {
		add("e.state = $%d", f.State)
	}
	if f.Since != nil {
		add("e.at >= $%d", *f.Since)
	}
	limit := f.Limit
	if limit <= 0 || limit > 2000 {
		limit = 200
	}
	rows, err := st.DB.QueryContext(ctx, q+fmt.Sprintf(" ORDER BY e.at DESC, e.id DESC LIMIT %d", limit), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Event{}
	for rows.Next() {
		var e Event
		var alarm, camID sql.NullInt64
		var camName, snap, stream, vms sql.NullString
		if err := rows.Scan(&e.ID, &e.OrgID, &e.SystemID, &e.System, &e.Kind, &e.PointID, &e.Point, &e.Code, &e.State, &e.Prev, &e.Text, &e.At,
			&e.Source, &e.Severity, &alarm, &camID, &camName, &snap, &stream, &vms); err != nil {
			return nil, err
		}
		e.AlarmEventID = intPtr(alarm)
		if camID.Valid {
			e.Camera = &Camera{ID: int(camID.Int64), Name: camName.String, SnapshotURL: snap.String, StreamURL: stream.String, VMSURL: vms.String}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
