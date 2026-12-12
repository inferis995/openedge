package automation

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

	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
)

// ErrNotFound: no such calendar, schedule or scene in the organization.
var ErrNotFound = errors.New("not found")

// ConflictError is a change refused because of what refers to the record.
type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string { return e.Msg }

// Store reads and writes the module's tables. Every query is scoped by
// the organization.
type Store struct {
	DB *sql.DB
	// Writable says whether a tag's gateway accepts writes (the platform's
	// check); nil accepts every tag.
	Writable func(ctx context.Context, gatewayID int, code string) error
}

// TagInfo is what the module needs of a tag.
type TagInfo struct {
	ID        int
	Alias     string
	DataType  string
	GatewayID int
	Code      string
}

// tagKind is how a tag's type takes values: bool, text or number.
func tagKind(dataType string) string {
	t := strings.ToUpper(dataType)
	switch {
	case t == "BOOL":
		return TypeBool
	case strings.Contains(t, "STRING"):
		return TypeText
	}
	return TypeNumber
}

// Tags reads tags of the organization by id.
func (s *Store) Tags(ctx context.Context, org int, ids []int) (map[int]TagInfo, error) {
	out := map[int]TagInfo{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT t.id, t.alias, t.data_type, t.gateway_id, t.code
		FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites si ON si.id = a.site_id
		WHERE t.id = ANY($1) AND si.org_id = $2`, pq.Array(ids), org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var t TagInfo
		if err := rows.Scan(&t.ID, &t.Alias, &t.DataType, &t.GatewayID, &t.Code); err != nil {
			return nil, err
		}
		out[t.ID] = t
	}
	return out, rows.Err()
}

// checkTag: the tag is the organization's, can be written, and takes
// values of kind.
func (s *Store) checkTag(ctx context.Context, tags map[int]TagInfo, id int, kind string) error {
	t, ok := tags[id]
	if !ok {
		return validation("tag %d is not a tag of this organization", id)
	}
	tk := tagKind(t.DataType)
	switch {
	case kind == TypeBool && tk == TypeText, kind == TypeText && tk != TypeText, kind != TypeText && kind != TypeBool && tk != TypeNumber:
		return validation("tag %s (%s) does not take %s values", t.Alias, t.DataType, kind)
	}
	if s.Writable != nil {
		if err := s.Writable(ctx, t.GatewayID, t.Code); err != nil {
			return validation("tag %s cannot be written: %v", t.Alias, err)
		}
	}
	return nil
}

// ValueFor turns a program or scene value into what a tag of dataType
// takes: on/off as 1/0 for a numeric tag, a number as text for a text tag.
func ValueFor(dataType string, v interface{}) interface{} {
	switch tagKind(dataType) {
	case TypeNumber:
		if b, ok := v.(bool); ok {
			if b {
				return 1.0
			}
			return 0.0
		}
	case TypeText:
		if f, ok := v.(float64); ok {
			return strconv.FormatFloat(f, 'f', -1, 64)
		}
	}
	return v
}

// Location is the zone a schedule's times are in: its own, its site's,
// the organization's, the server's.
func (s *Store) Location(ctx context.Context, sc *Schedule) *time.Location {
	if sc.Timezone != "" {
		if loc, err := time.LoadLocation(sc.Timezone); err == nil {
			return loc
		}
	}
	site := 0
	if sc.SiteID != nil {
		site = *sc.SiteID
	}
	return orgzone.Load(ctx, s.DB, sc.OrgID).Location(site, time.Local)
}

// ---- calendars -------------------------------------------------------------

const calendarCols = `c.id, c.org_id, c.name, c.description, c.entries, c.created_at, c.updated_at,
	(SELECT count(*) FROM automation_schedules s WHERE s.org_id = c.org_id
	   AND s.program->'exceptions' @> jsonb_build_array(jsonb_build_object('calendar_id', c.id)))`

func scanCalendar(row interface{ Scan(...interface{}) error }) (*Calendar, error) {
	var c Calendar
	var entries []byte
	if err := row.Scan(&c.ID, &c.OrgID, &c.Name, &c.Description, &entries, &c.CreatedAt, &c.UpdatedAt, &c.UsedBy); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(entries, &c.Entries); err != nil || c.Entries == nil {
		c.Entries = []CalendarEntry{}
	}
	return &c, nil
}

// ListCalendars lists the organization's calendars.
func (s *Store) ListCalendars(ctx context.Context, org int) ([]Calendar, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+calendarCols+` FROM automation_calendars c WHERE c.org_id = $1 ORDER BY c.name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Calendar{}
	for rows.Next() {
		c, err := scanCalendar(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// CalendarMap is the organization's calendars by id.
func (s *Store) CalendarMap(ctx context.Context, org int) (Calendars, error) {
	list, err := s.ListCalendars(ctx, org)
	if err != nil {
		return nil, err
	}
	out := Calendars{}
	for i := range list {
		out[list[i].ID] = &list[i]
	}
	return out, nil
}

// GetCalendar reads one calendar.
func (s *Store) GetCalendar(ctx context.Context, org, id int) (*Calendar, error) {
	c, err := scanCalendar(s.DB.QueryRowContext(ctx, `SELECT `+calendarCols+` FROM automation_calendars c WHERE c.id = $1 AND c.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

// SaveCalendar creates (ID 0) or replaces a calendar.
func (s *Store) SaveCalendar(ctx context.Context, org int, c *Calendar) (*Calendar, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	entries, _ := json.Marshal(c.Entries)
	var id int
	var err error
	if c.ID == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO automation_calendars (org_id, name, description, entries)
			VALUES ($1, $2, $3, $4) RETURNING id`, org, c.Name, strings.TrimSpace(c.Description), entries).Scan(&id)
	} else {
		err = s.DB.QueryRowContext(ctx, `UPDATE automation_calendars SET name = $3, description = $4, entries = $5, updated_at = now()
			WHERE id = $1 AND org_id = $2 RETURNING id`, c.ID, org, c.Name, strings.TrimSpace(c.Description), entries).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		if isUnique(err) {
			return nil, validation("a calendar named %q exists already", c.Name)
		}
		return nil, err
	}
	return s.GetCalendar(ctx, org, id)
}

// DeleteCalendar deletes a calendar no schedule refers to.
func (s *Store) DeleteCalendar(ctx context.Context, org, id int) error {
	c, err := s.GetCalendar(ctx, org, id)
	if err != nil {
		return err
	}
	if c.UsedBy > 0 {
		return &ConflictError{Msg: fmt.Sprintf("calendar %q is used by %d schedule(s): remove it from their exceptions first", c.Name, c.UsedBy)}
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM automation_calendars WHERE id = $1 AND org_id = $2`, id, org)
	return err
}

func isUnique(err error) bool {
	var pe *pq.Error
	return errors.As(err, &pe) && pe.Code == "23505"
}

// ---- schedules ---------------------------------------------------------------

const scheduleCols = `id, org_id, name, description, enabled, site_id, timezone, tag_ids, scene_id, resync_on_start,
	program, override, last_fired_at, last_value, last_run_at, last_status, created_by, created_at, updated_at`

func scanSchedule(row interface{ Scan(...interface{}) error }) (*Schedule, error) {
	var s Schedule
	var site, scene sql.NullInt64
	var tags pq.Int64Array
	var program, override, lastValue []byte
	var lastRun sql.NullTime
	if err := row.Scan(&s.ID, &s.OrgID, &s.Name, &s.Description, &s.Enabled, &site, &s.Timezone, &tags, &scene, &s.ResyncOnStart,
		&program, &override, &s.LastFiredAt, &lastValue, &lastRun, &s.LastStatus, &s.CreatedBy, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return nil, err
	}
	if site.Valid {
		v := int(site.Int64)
		s.SiteID = &v
	}
	if scene.Valid {
		v := int(scene.Int64)
		s.SceneID = &v
	}
	s.TagIDs = make([]int, len(tags))
	for i, t := range tags {
		s.TagIDs[i] = int(t)
	}
	if err := json.Unmarshal(program, &s.Program); err != nil {
		return nil, fmt.Errorf("schedule %d: program: %w", s.ID, err)
	}
	for d := range s.Weekly {
		if s.Weekly[d] == nil {
			s.Weekly[d] = []Event{}
		}
	}
	if s.Exceptions == nil {
		s.Exceptions = []Exception{}
	}
	if len(override) > 0 && string(override) != "null" {
		var o Override
		if json.Unmarshal(override, &o) == nil {
			s.Override = &o
		}
	}
	if len(lastValue) > 0 {
		_ = json.Unmarshal(lastValue, &s.LastValue)
	}
	if lastRun.Valid {
		t := lastRun.Time
		s.LastRunAt = &t
	}
	return &s, nil
}

func (s *Store) querySchedules(ctx context.Context, where string, args ...interface{}) ([]Schedule, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+scheduleCols+` FROM automation_schedules WHERE `+where+` ORDER BY name, id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Schedule{}
	for rows.Next() {
		sc, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sc)
	}
	return out, rows.Err()
}

// ListSchedules lists the organization's schedules.
func (s *Store) ListSchedules(ctx context.Context, org int) ([]Schedule, error) {
	return s.querySchedules(ctx, `org_id = $1`, org)
}

// EnabledSchedules are every organization's enabled schedules (the engine).
func (s *Store) EnabledSchedules(ctx context.Context) ([]Schedule, error) {
	return s.querySchedules(ctx, `enabled`)
}

// GetSchedule reads one schedule.
func (s *Store) GetSchedule(ctx context.Context, org, id int) (*Schedule, error) {
	sc, err := scanSchedule(s.DB.QueryRowContext(ctx, `SELECT `+scheduleCols+` FROM automation_schedules WHERE id = $1 AND org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return sc, err
}

// validateSchedule checks a schedule against the organization: its
// program, its tags and their types, its scene, its site and zone.
func (s *Store) validateSchedule(ctx context.Context, org int, sc *Schedule) error {
	sc.Name = strings.TrimSpace(sc.Name)
	if sc.Name == "" || len(sc.Name) > 120 {
		return validation("a schedule needs a name (at most 120 characters)")
	}
	tz, err := orgzone.Normalize(sc.Timezone)
	if err != nil {
		return validation("%v", err)
	}
	sc.Timezone = tz
	cals, err := s.CalendarMap(ctx, org)
	if err != nil {
		return err
	}
	if verr := sc.Validate(func(id int) bool { return cals[id] != nil }); verr != nil {
		return verr
	}
	if len(sc.TagIDs) == 0 && sc.SceneID == nil {
		return validation("a schedule drives at least one tag or a scene")
	}
	if err := s.checkScheduleTags(ctx, org, sc); err != nil {
		return err
	}
	if sc.SceneID != nil {
		if sc.ValueType != TypeBool {
			return validation("a schedule that drives a scene has on/off (bool) values")
		}
		if _, err := s.GetScene(ctx, org, *sc.SceneID); err != nil {
			return validation("scene %d is not a scene of this organization", *sc.SceneID)
		}
	}
	if sc.SiteID != nil {
		var o int
		if err := s.DB.QueryRowContext(ctx, `SELECT org_id FROM sites WHERE id = $1`, *sc.SiteID).Scan(&o); err != nil || o != org {
			return validation("site %d is not a site of this organization", *sc.SiteID)
		}
	}
	return nil
}

// checkScheduleTags: at most 100 distinct tags of the organization, each
// writable and of the program's kind.
func (s *Store) checkScheduleTags(ctx context.Context, org int, sc *Schedule) error {
	if len(sc.TagIDs) > 100 {
		return validation("a schedule drives at most 100 tags")
	}
	seen := map[int]bool{}
	ids := make([]int, 0, len(sc.TagIDs))
	for _, id := range sc.TagIDs {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sc.TagIDs = ids
	tags, err := s.Tags(ctx, org, sc.TagIDs)
	if err != nil {
		return err
	}
	kind := sc.ValueType
	if kind == TypeEnum {
		kind = TypeNumber
	}
	for _, id := range sc.TagIDs {
		if err := s.checkTag(ctx, tags, id, kind); err != nil {
			return err
		}
	}
	return nil
}

// SaveSchedule creates (ID 0) or replaces a schedule. The events up to now
// count as done: a new or changed program writes from its next event on
// (POST …/apply writes the value in force at once).
func (s *Store) SaveSchedule(ctx context.Context, org int, sc *Schedule, by string) (*Schedule, error) {
	if err := s.validateSchedule(ctx, org, sc); err != nil {
		return nil, err
	}
	program, _ := json.Marshal(sc.Program)
	tags := make(pq.Int64Array, len(sc.TagIDs))
	for i, t := range sc.TagIDs {
		tags[i] = int64(t)
	}
	var id int
	var err error
	if sc.ID == 0 {
		err = s.DB.QueryRowContext(ctx, `
			INSERT INTO automation_schedules (org_id, name, description, enabled, site_id, timezone, tag_ids, scene_id, resync_on_start, program, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`,
			org, sc.Name, strings.TrimSpace(sc.Description), sc.Enabled, sc.SiteID, sc.Timezone, tags, sc.SceneID, sc.ResyncOnStart, program, by).Scan(&id)
	} else {
		err = s.DB.QueryRowContext(ctx, `
			UPDATE automation_schedules SET name = $3, description = $4, enabled = $5, site_id = $6, timezone = $7, tag_ids = $8,
				scene_id = $9, resync_on_start = $10, program = $11, last_fired_at = now(), updated_at = now()
			WHERE id = $1 AND org_id = $2 RETURNING id`,
			sc.ID, org, sc.Name, strings.TrimSpace(sc.Description), sc.Enabled, sc.SiteID, sc.Timezone, tags, sc.SceneID, sc.ResyncOnStart, program).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		if isUnique(err) {
			return nil, validation("a schedule named %q exists already", sc.Name)
		}
		return nil, err
	}
	return s.GetSchedule(ctx, org, id)
}

// DeleteSchedule deletes a schedule (its log stays).
func (s *Store) DeleteSchedule(ctx context.Context, org, id int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM automation_schedules WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ClaimFire moves a schedule's last handled instant from prev to to. It
// succeeds on one server only: whoever moves it carries out the events in
// between, exactly once, however many servers tick.
func (s *Store) ClaimFire(ctx context.Context, id int, prev, to time.Time) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE automation_schedules SET last_fired_at = $3 WHERE id = $1 AND last_fired_at = $2`, id, prev, to)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ClaimResync claims the write of the value in force at start or failover
// (at most once a minute per schedule, whichever server does it), and
// counts the events up to now as handled.
func (s *Store) ClaimResync(ctx context.Context, id int, now time.Time) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE automation_schedules SET resynced_at = $2, last_fired_at = $2
		WHERE id = $1 AND enabled AND (resynced_at IS NULL OR resynced_at < $2::timestamptz - interval '1 minute')`, id, now)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// SetOverride stores an operator's override.
func (s *Store) SetOverride(ctx context.Context, org, id int, o *Override) error {
	b, _ := json.Marshal(o)
	res, err := s.DB.ExecContext(ctx, `UPDATE automation_schedules SET override = $3 WHERE id = $1 AND org_id = $2`, id, org, b)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TakeOverride removes a schedule's override, if it still has the one
// given (by its start), and reports whether this call removed it: an
// override ends once, by the operator or by its time.
func (s *Store) TakeOverride(ctx context.Context, org, id int, at time.Time) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE automation_schedules SET override = NULL, last_fired_at = now()
		WHERE id = $1 AND org_id = $2 AND override IS NOT NULL AND (override->>'at')::timestamptz = $3`, id, org, at)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// RecordOutcome keeps the last value written and the last run's status.
func (s *Store) RecordOutcome(ctx context.Context, id int, value interface{}, status string, at time.Time) {
	b, _ := json.Marshal(value)
	_, _ = s.DB.ExecContext(ctx, `UPDATE automation_schedules SET last_value = $2, last_status = $3, last_run_at = $4 WHERE id = $1`, id, b, status, at)
}

// ---- scenes ------------------------------------------------------------------

const sceneCols = `id, org_id, name, description, steps, restore_on_deactivate, active, activated_at, activated_by, saved_values, created_at, updated_at`

func scanScene(row interface{ Scan(...interface{}) error }) (*Scene, error) {
	var sc Scene
	var steps, saved []byte
	var at sql.NullTime
	if err := row.Scan(&sc.ID, &sc.OrgID, &sc.Name, &sc.Description, &steps, &sc.RestoreOnDeactivate, &sc.Active, &at, &sc.ActivatedBy,
		&saved, &sc.CreatedAt, &sc.UpdatedAt); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(steps, &sc.Steps); err != nil || sc.Steps == nil {
		sc.Steps = []SceneStep{}
	}
	if at.Valid {
		t := at.Time
		sc.ActivatedAt = &t
	}
	if len(saved) > 0 {
		var m map[string]interface{}
		if json.Unmarshal(saved, &m) == nil && len(m) > 0 {
			sc.SavedValues = map[int]interface{}{}
			for k, v := range m {
				if id, err := strconv.Atoi(k); err == nil {
					sc.SavedValues[id] = v
				}
			}
		}
	}
	return &sc, nil
}

// fillSteps adds each step's tag alias and type.
func (s *Store) fillSteps(ctx context.Context, org int, list []Scene) error {
	var ids []int
	for i := range list {
		for _, st := range list[i].Steps {
			ids = append(ids, st.TagID)
		}
	}
	tags, err := s.Tags(ctx, org, ids)
	if err != nil {
		return err
	}
	for i := range list {
		for j := range list[i].Steps {
			t := tags[list[i].Steps[j].TagID]
			list[i].Steps[j].Alias, list[i].Steps[j].DataType = t.Alias, t.DataType
		}
	}
	return nil
}

// ListScenes lists the organization's scenes.
func (s *Store) ListScenes(ctx context.Context, org int) ([]Scene, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+sceneCols+` FROM automation_scenes WHERE org_id = $1 ORDER BY name`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Scene{}
	for rows.Next() {
		sc, err := scanScene(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sc)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.fillSteps(ctx, org, out)
}

// GetScene reads one scene.
func (s *Store) GetScene(ctx context.Context, org, id int) (*Scene, error) {
	sc, err := scanScene(s.DB.QueryRowContext(ctx, `SELECT `+sceneCols+` FROM automation_scenes WHERE id = $1 AND org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	list := []Scene{*sc}
	if err := s.fillSteps(ctx, org, list); err != nil {
		return nil, err
	}
	return &list[0], nil
}

// validateScene checks the steps: tags of the organization that can be
// written, values of their type, delays within bounds.
func (s *Store) validateScene(ctx context.Context, org int, sc *Scene) error {
	sc.Name = strings.TrimSpace(sc.Name)
	if sc.Name == "" || len(sc.Name) > 120 {
		return validation("a scene needs a name (at most 120 characters)")
	}
	if len(sc.Steps) == 0 || len(sc.Steps) > MaxSceneSteps {
		return validation("a scene has 1 to %d steps", MaxSceneSteps)
	}
	ids := make([]int, len(sc.Steps))
	for i := range sc.Steps {
		ids[i] = sc.Steps[i].TagID
	}
	tags, err := s.Tags(ctx, org, ids)
	if err != nil {
		return err
	}
	total := 0
	for i := range sc.Steps {
		st := &sc.Steps[i]
		st.Alias, st.DataType = "", ""
		if st.DelayMs < 0 || st.DelayMs > MaxStepDelayMs {
			return validation("step %d: a delay is 0 to %d ms", i+1, MaxStepDelayMs)
		}
		total += st.DelayMs
		t, ok := tags[st.TagID]
		if !ok {
			return validation("step %d: tag %d is not a tag of this organization", i+1, st.TagID)
		}
		p := Program{ValueType: tagKind(t.DataType)}
		v, err := p.CheckValue(st.Value)
		if err != nil {
			return validation("step %d (%s): %v", i+1, t.Alias, err)
		}
		st.Value = v
		if err := s.checkTag(ctx, tags, st.TagID, p.ValueType); err != nil {
			return validation("step %d: %v", i+1, err)
		}
	}
	if time.Duration(total)*time.Millisecond > MaxSceneTotal {
		return validation("a scene's delays add up to at most an hour")
	}
	return nil
}

// SaveScene creates (ID 0) or replaces a scene.
func (s *Store) SaveScene(ctx context.Context, org int, sc *Scene) (*Scene, error) {
	if err := s.validateScene(ctx, org, sc); err != nil {
		return nil, err
	}
	steps, _ := json.Marshal(sc.Steps)
	var id int
	var err error
	if sc.ID == 0 {
		err = s.DB.QueryRowContext(ctx, `INSERT INTO automation_scenes (org_id, name, description, steps, restore_on_deactivate)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`, org, sc.Name, strings.TrimSpace(sc.Description), steps, sc.RestoreOnDeactivate).Scan(&id)
	} else {
		err = s.DB.QueryRowContext(ctx, `UPDATE automation_scenes SET name = $3, description = $4, steps = $5, restore_on_deactivate = $6, updated_at = now()
			WHERE id = $1 AND org_id = $2 RETURNING id`, sc.ID, org, sc.Name, strings.TrimSpace(sc.Description), steps, sc.RestoreOnDeactivate).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		if isUnique(err) {
			return nil, validation("a scene named %q exists already", sc.Name)
		}
		return nil, err
	}
	return s.GetScene(ctx, org, id)
}

// DeleteScene deletes a scene that no schedule and no rule uses.
func (s *Store) DeleteScene(ctx context.Context, org, id int) error {
	sc, err := s.GetScene(ctx, org, id)
	if err != nil {
		return err
	}
	var schedules, rules int
	if err = s.DB.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM automation_schedules WHERE org_id = $1 AND scene_id = $2),
		(SELECT count(*) FROM automation_rules WHERE org_id = $1 AND actions @> jsonb_build_array(jsonb_build_object('type', 'scene', 'scene_id', $2::int)))`,
		org, id).Scan(&schedules, &rules); err != nil {
		return err
	}
	if schedules+rules > 0 {
		return &ConflictError{Msg: fmt.Sprintf("scene %q is used by %d schedule(s) and %d rule(s)", sc.Name, schedules, rules)}
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM automation_scenes WHERE id = $1 AND org_id = $2`, id, org)
	return err
}

// SceneOfOrg reports whether a scene is the organization's (the rules'
// check).
func SceneOfOrg(ctx context.Context, db *sql.DB, org, id int) bool {
	var o int
	return db.QueryRowContext(ctx, `SELECT org_id FROM automation_scenes WHERE id = $1`, id).Scan(&o) == nil && o == org
}

// setSceneState records an activation or a deactivation.
func (s *Store) setSceneState(ctx context.Context, org, id int, active bool, by string, saved map[int]interface{}) error {
	var b []byte
	if saved != nil {
		b, _ = json.Marshal(saved)
	}
	var at interface{}
	if active {
		at = time.Now()
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE automation_scenes SET active = $3, activated_at = COALESCE($4, activated_at), activated_by = $5,
		saved_values = CASE WHEN $3 THEN $6::jsonb ELSE NULL END WHERE id = $1 AND org_id = $2`, id, org, active, at, by, b)
	return err
}

// ---- log ---------------------------------------------------------------------

// AddRun writes an entry of the log and returns its id.
func (s *Store) AddRun(ctx context.Context, r *Run) (int64, error) {
	results, _ := json.Marshal(r.Results)
	if r.Results == nil {
		results = []byte("[]")
	}
	var value []byte
	if r.Value != nil {
		value, _ = json.Marshal(r.Value)
	}
	err := s.DB.QueryRowContext(ctx, `INSERT INTO automation_runs (org_id, kind, ref_id, ref_name, trigger, actor, scheduled_at, status, value, results, detail)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id, at`,
		r.OrgID, r.Kind, r.RefID, r.RefName, r.Trigger, r.Actor, r.ScheduledAt, r.Status, value, results, r.Detail).Scan(&r.ID, &r.At)
	return r.ID, err
}

// FinishRun stores a run's results once its writes are done.
func (s *Store) FinishRun(ctx context.Context, r *Run) error {
	results, _ := json.Marshal(r.Results)
	_, err := s.DB.ExecContext(ctx, `UPDATE automation_runs SET status = $2, results = $3, detail = $4 WHERE id = $1`, r.ID, r.Status, results, r.Detail)
	return err
}

// RunFilter selects entries of the log.
type RunFilter struct {
	Kind  string
	RefID int
	Limit int
}

// ListRuns lists the organization's log, newest first.
func (s *Store) ListRuns(ctx context.Context, org int, f RunFilter) ([]Run, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	q := `SELECT id, org_id, kind, ref_id, ref_name, trigger, actor, at, scheduled_at, status, value, results, detail
		FROM automation_runs WHERE org_id = $1`
	args := []interface{}{org}
	if f.Kind != "" {
		args = append(args, f.Kind)
		q += fmt.Sprintf(" AND kind = $%d", len(args))
	}
	if f.RefID > 0 {
		args = append(args, f.RefID)
		q += fmt.Sprintf(" AND ref_id = $%d", len(args))
	}
	args = append(args, f.Limit)
	q += fmt.Sprintf(" ORDER BY at DESC, id DESC LIMIT $%d", len(args))
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Run{}
	for rows.Next() {
		var r Run
		var sched sql.NullTime
		var value, results []byte
		if err := rows.Scan(&r.ID, &r.OrgID, &r.Kind, &r.RefID, &r.RefName, &r.Trigger, &r.Actor, &r.At, &sched, &r.Status, &value, &results, &r.Detail); err != nil {
			return nil, err
		}
		if sched.Valid {
			t := sched.Time
			r.ScheduledAt = &t
		}
		if len(value) > 0 {
			_ = json.Unmarshal(value, &r.Value)
		}
		_ = json.Unmarshal(results, &r.Results)
		if r.Results == nil {
			r.Results = []WriteResult{}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PruneRuns deletes the log older than keep.
func (s *Store) PruneRuns(ctx context.Context, keep time.Duration) {
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM automation_runs WHERE at < $1`, time.Now().Add(-keep))
}

// Heartbeat records a tick of the engine and returns the previous one
// (zero the first time): a gap longer than the grace means no server was
// running the schedules.
func (s *Store) Heartbeat(ctx context.Context, now time.Time) (time.Time, error) {
	var prev sql.NullTime
	if err := s.DB.QueryRowContext(ctx, `SELECT last_tick FROM automation_engine WHERE id = 1`).Scan(&prev); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, err
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO automation_engine (id, last_tick) VALUES (1, $1)
		ON CONFLICT (id) DO UPDATE SET last_tick = EXCLUDED.last_tick`, now)
	return prev.Time, err
}
