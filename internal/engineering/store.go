package engineering

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagsheet"
)

// The tables are in internal/db/engineering.go: eng_templates (the
// organization's point templates), eng_machines and eng_points (what bulk
// engineering knows of a machine and a tag beyond the core's columns: the
// template, the role, the Haystack markers), eng_haystack_map (the
// organization's overrides of the mapping) and eng_runs (each applied
// operation, for the report).

// ErrNotFound is a template, tag or machine the organization does not have.
var ErrNotFound = errors.New("not found")

// ---- Snapshot ------------------------------------------------------------------

// LoadSnapshot reads what exists in an organization: its gateways and areas,
// its machines, and the tags of the gateways named (with their labels,
// alarms, machines and engineering metadata).
func LoadSnapshot(ctx context.Context, db *sql.DB, org int, gateways []int) (*Snapshot, error) {
	s := &Snapshot{Gateways: map[int]*Gateway{}, Areas: map[int]*Area{}, Tags: map[int]map[string]*ExistingTag{},
		Machines: map[string]*ExistingMachine{}}
	if err := s.loadPlaces(ctx, db, org); err != nil {
		return nil, err
	}
	if err := s.loadMachines(ctx, db, org); err != nil {
		return nil, err
	}
	var ids []int
	for _, g := range gateways {
		if s.Gateways[g] != nil {
			ids = append(ids, g)
			s.Tags[g] = map[string]*ExistingTag{}
		}
	}
	if len(ids) == 0 {
		return s, nil
	}
	if err := s.loadTags(ctx, db, ids); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Snapshot) loadPlaces(ctx context.Context, db *sql.DB, org int) error {
	rows, err := db.QueryContext(ctx, `
		SELECT a.id, a.name, s.id, s.name FROM areas a JOIN sites s ON s.id = a.site_id WHERE s.org_id = $1`, org)
	if err != nil {
		return err
	}
	for rows.Next() {
		a := &Area{}
		if err = rows.Scan(&a.ID, &a.Name, &a.SiteID, &a.SiteName); err != nil {
			_ = rows.Close()
			return err
		}
		s.Areas[a.ID] = a
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	rows, err = db.QueryContext(ctx, `
		SELECT g.id, g.name, a.id, a.name, s.id, s.name, g.driver_type, COALESCE(g.connection_config::text, '{}')
		FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE s.org_id = $1`, org)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		g := &Gateway{DefaultDevice: bacnet.NoDevice}
		var cfg string
		if err = rows.Scan(&g.ID, &g.Name, &g.AreaID, &g.AreaName, &g.SiteID, &g.SiteName, &g.Driver, &cfg); err != nil {
			return err
		}
		if strings.EqualFold(g.Driver, "BACNET_IP") {
			var m map[string]interface{}
			if json.Unmarshal([]byte(cfg), &m) == nil {
				if c, perr := bacnet.ParseGatewayConfig(m); perr == nil {
					g.DefaultDevice = c.DefaultDevice
				}
			}
		}
		s.Gateways[g.ID] = g
	}
	return rows.Err()
}

func (s *Snapshot) loadMachines(ctx context.Context, db *sql.DB, org int) error {
	rows, err := db.QueryContext(ctx, `
		SELECT x.id, x.name, COALESCE(x.area_id, 0), x.line, x.equipment_type,
		       COALESCE(m.template, ''), COALESCE(m.haystack, '{}'), m.asset_id IS NOT NULL
		FROM assets x LEFT JOIN eng_machines m ON m.asset_id = x.id
		WHERE x.org_id = $1`, org)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		m := &ExistingMachine{}
		if err = rows.Scan(&m.ID, &m.Name, &m.AreaID, &m.LineName, &m.Type, &m.Template, pq.Array(&m.Haystack), &m.HasMeta); err != nil {
			return err
		}
		s.Machines[strings.ToLower(m.Name)] = m
	}
	return rows.Err()
}

func (s *Snapshot) loadTags(ctx context.Context, db *sql.DB, ids []int) error {
	byID := map[int]*ExistingTag{}
	rows, err := db.QueryContext(ctx, `
		SELECT t.id, t.gateway_id, t.code, t.alias, t.data_type, COALESCE(t.historize, false), COALESCE(t.historize_deadband, 0),
		       t.historize_mode, t.historize_min_interval_ms, t.historize_max_interval_s, t.trend_line,
		       t.eu_unit, t.eu_decimals, t.scaling_enabled, t.scaling_raw_min, t.scaling_raw_max,
		       t.scaling_eu_min, t.scaling_eu_max, t.scaling_clamp, t.invert, COALESCE(t.json_path, ''), t.value_labels,
		       COALESCE(p.role, ''), COALESCE(p.writable, false), COALESCE(p.haystack, '{}'), p.tag_id IS NOT NULL
		FROM tags t LEFT JOIN eng_points p ON p.tag_id = t.id
		WHERE t.gateway_id = ANY($1)`, pq.Array(ids))
	if err != nil {
		return err
	}
	for rows.Next() {
		e := &ExistingTag{}
		t := &e.Tag
		var labels models.ValueLabels
		if err = rows.Scan(&e.ID, &e.GatewayID, &t.Address, &t.Alias, &t.DataType, &t.Historize, &t.Deadband,
			&t.Mode, &t.MinIntervalMs, &t.MaxIntervalS, &t.TrendLine,
			&t.Unit, &t.Decimals, &t.Scaling, &t.RawMin, &t.RawMax, &t.EuMin, &t.EuMax, &t.Clamp, &t.Invert,
			&t.JSONPath, &labels, &e.Role, &e.Writable, pq.Array(&e.Haystack), &e.HasMeta); err != nil {
			_ = rows.Close()
			return err
		}
		e.Labels = labels
		byID[e.ID] = e
		g := s.Gateways[e.GatewayID]
		s.Tags[e.GatewayID][g.Key(t.Address, t.JSONPath)] = e
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	if err = s.loadAlarms(ctx, db, ids, byID); err != nil {
		return err
	}
	rows, err = db.QueryContext(ctx, `
		SELECT at.tag_id, at.asset_id FROM asset_tags at JOIN tags t ON t.id = at.tag_id WHERE t.gateway_id = ANY($1)`, pq.Array(ids))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var tag, asset int
		if err = rows.Scan(&tag, &asset); err != nil {
			return err
		}
		if e := byID[tag]; e != nil {
			e.Machines = append(e.Machines, asset)
		}
	}
	return rows.Err()
}

func (s *Snapshot) loadAlarms(ctx context.Context, db *sql.DB, ids []int, byID map[int]*ExistingTag) error {
	rows, err := db.QueryContext(ctx, `
		SELECT d.id, d.tag_id, d.alarm_type, d.threshold, COALESCE(d.severity, 'warning'), COALESCE(d.delay_seconds, 0),
		       COALESCE(d.deadband, 0), COALESCE(d.message, '')
		FROM alarm_definitions d JOIN tags t ON t.id = d.tag_id WHERE t.gateway_id = ANY($1) ORDER BY d.id`, pq.Array(ids))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var a ExistingAlarm
		var tag int
		var th sql.NullFloat64
		if err = rows.Scan(&a.ID, &tag, &a.Type, &th, &a.Severity, &a.DelayS, &a.Deadband, &a.Message); err != nil {
			return err
		}
		if th.Valid {
			v := th.Float64
			a.Threshold = &v
		}
		if e := byID[tag]; e != nil {
			e.Alarms = append(e.Alarms, a)
		}
	}
	return rows.Err()
}

// Gateways lists the gateways a desired state writes to.
func (d *Desired) Gateways() []int {
	seen := map[int]bool{}
	var out []int
	for i := range d.Points {
		if g := d.Points[i].GatewayID; g != 0 && !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	return out
}

// ---- Apply -----------------------------------------------------------------------

// Result is what an apply did.
type Result struct {
	RunID    int64 `json:"run_id"`
	Machines int   `json:"machines"`
	Created  int   `json:"created"`
	Updated  int   `json:"updated"`
	Alarms   int   `json:"alarms"`
}

// Apply writes a plan in one transaction: nothing when it is blocking, all
// of it or none of it otherwise. The caller tells the drivers of
// Plan.Summary.Gateways to reload once it returns.
func Apply(ctx context.Context, db *sql.DB, org int, p *Plan, user string) (*Result, error) {
	if p.Blocking() {
		return nil, errors.New("the plan has invalid rows: nothing was applied")
	}
	d := p.desired
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	res := &Result{}
	machineIDs := make([]int, len(d.Machines))
	for i := range d.Machines {
		id, werr := writeMachine(ctx, tx, org, d.Source, &d.Machines[i], &p.Machines[i])
		if werr != nil {
			return nil, fmt.Errorf("machine %q: %w", d.Machines[i].Name, werr)
		}
		machineIDs[i] = id
		if p.Machines[i].Action == ActCreate || p.Machines[i].Action == ActUpdate {
			res.Machines++
		}
	}
	for i := range d.Points {
		dp, pp := &d.Points[i], &p.Points[i]
		if pp.Action != ActCreate && pp.Action != ActUpdate {
			continue
		}
		machine := 0
		if dp.Machine >= 0 {
			machine = machineIDs[dp.Machine]
		}
		n, werr := writePoint(ctx, tx, org, d, dp, pp, machine)
		if werr != nil {
			return nil, fmt.Errorf("line %d (%s): %w", dp.Line, dp.Row.Address, werr)
		}
		res.Alarms += n
		if pp.Action == ActCreate {
			res.Created++
		} else {
			res.Updated++
		}
	}
	summary, _ := json.Marshal(p.Summary)
	if err = tx.QueryRowContext(ctx, `INSERT INTO eng_runs (org_id, kind, source, template, summary, username)
		VALUES ($1, 'apply', $2, $3, $4, $5) RETURNING id`, org, d.Source, d.Template, summary, user).Scan(&res.RunID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	p.Applied = true
	return res, nil
}

func writeMachine(ctx context.Context, tx *sql.Tx, org int, source string, m *Machine, mp *MachinePlan) (int, error) {
	id := mp.id
	var area interface{}
	if m.AreaID != 0 {
		area = m.AreaID
	}
	switch mp.Action {
	case ActCreate:
		if err := tx.QueryRowContext(ctx, `INSERT INTO assets (org_id, name, description, area_id, line, equipment_type)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, org, m.Name, m.Description, area, m.LineName, m.Type).Scan(&id); err != nil {
			return 0, err
		}
	case ActUpdate:
		if _, err := tx.ExecContext(ctx, `UPDATE assets SET name = $1, area_id = COALESCE($2, area_id),
				line = CASE WHEN $3 = '' THEN line ELSE $3 END,
				equipment_type = CASE WHEN $4 = '' THEN equipment_type ELSE $4 END, updated_at = NOW()
			WHERE id = $5 AND org_id = $6`, m.Name, area, m.LineName, m.Type, id, org); err != nil {
			return 0, err
		}
	case ActUnchanged:
	default:
		return 0, errors.New("invalid")
	}
	if mp.Action == ActUnchanged && m.Haystack == nil && m.Template == "" {
		return id, nil
	}
	vars, _ := json.Marshal(m.Vars)
	if m.Vars == nil {
		vars = []byte("{}")
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO eng_machines (asset_id, org_id, template, source, vars, haystack)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (asset_id) DO UPDATE SET template = CASE WHEN EXCLUDED.template = '' THEN eng_machines.template ELSE EXCLUDED.template END,
			source = EXCLUDED.source, vars = EXCLUDED.vars,
			haystack = CASE WHEN $7 THEN EXCLUDED.haystack ELSE eng_machines.haystack END, updated_at = NOW()`,
		id, org, m.Template, source, vars, pq.Array(orEmpty(m.Haystack)), m.Haystack != nil)
	return id, err
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// writePoint writes one tag, its labels, its machine, its metadata and its
// alarms; it returns the alarms written.
func writePoint(ctx context.Context, tx *sql.Tx, org int, d *Desired, dp *DPoint, pp *PointPlan, machine int) (int, error) {
	row := dp.Row
	row.DataType = pp.DataType // settled by the plan
	id := pp.TagID
	var err error
	if pp.Action == ActCreate {
		if row.Historize == nil {
			// A point engineered for a building is worth keeping.
			yes := true
			row.Historize = &yes
		}
		if id, err = tagsheet.InsertRow(ctx, tx, dp.GatewayID, &row); err != nil {
			return 0, err
		}
		pp.TagID = id
	} else if err = tagsheet.UpdateRow(ctx, tx, id, &row, map[tagsheet.Field]bool{tagsheet.FJSONPath: row.JSONPath != nil}); err != nil {
		return 0, err
	}
	if dp.States != nil {
		if _, err = tx.ExecContext(ctx, `UPDATE tags SET value_labels = $1 WHERE id = $2`, models.ValueLabels(dp.States), id); err != nil {
			return 0, err
		}
	}
	if machine != 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO asset_tags (asset_id, tag_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, machine, id); err != nil {
			return 0, err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO eng_points (tag_id, org_id, role, template, source, writable, description, haystack)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (tag_id) DO UPDATE SET role = CASE WHEN EXCLUDED.role = '' THEN eng_points.role ELSE EXCLUDED.role END,
			template = CASE WHEN EXCLUDED.template = '' THEN eng_points.template ELSE EXCLUDED.template END,
			source = EXCLUDED.source, writable = EXCLUDED.writable,
			description = CASE WHEN EXCLUDED.description = '' THEN eng_points.description ELSE EXCLUDED.description END,
			haystack = CASE WHEN $9 THEN EXCLUDED.haystack ELSE eng_points.haystack END, updated_at = NOW()`,
		id, org, dp.Role, d.Template, d.Source, dp.Writable, dp.Description, pq.Array(orEmpty(dp.Haystack)), dp.Haystack != nil); err != nil {
		return 0, err
	}
	return writeAlarms(ctx, tx, id, dp.Alarms)
}

func writeAlarms(ctx context.Context, tx *sql.Tx, tag int, alarms []Alarm) (int, error) {
	n := 0
	for i := range alarms {
		a := &alarms[i]
		var existing int
		var th sql.NullFloat64
		var sev, msg string
		var delay int
		var db float64
		err := tx.QueryRowContext(ctx, `SELECT id, threshold, COALESCE(severity, 'warning'), COALESCE(delay_seconds, 0),
				COALESCE(deadband, 0), COALESCE(message, '')
			FROM alarm_definitions WHERE tag_id = $1 AND alarm_type = $2 ORDER BY id LIMIT 1`, tag, a.Type).
			Scan(&existing, &th, &sev, &delay, &db, &msg)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			_, err = tx.ExecContext(ctx, `INSERT INTO alarm_definitions (tag_id, alarm_type, threshold, deadband, delay_seconds, severity, message, enabled)
				VALUES ($1, $2, $3, $4, $5, $6, $7, TRUE)`, tag, a.Type, a.Threshold, a.Deadband, a.DelayS, a.Severity, a.Message)
			n++
		case err != nil:
		default:
			e := ExistingAlarm{Type: a.Type, Severity: sev, DelayS: delay, Deadband: db, Message: msg}
			if th.Valid {
				v := th.Float64
				e.Threshold = &v
			}
			if sameAlarm(a, &e) {
				continue
			}
			msgNew := a.Message
			if msgNew == "" {
				msgNew = msg
			}
			_, err = tx.ExecContext(ctx, `UPDATE alarm_definitions SET threshold = $1, deadband = $2, delay_seconds = $3, severity = $4,
				message = $5, updated_at = NOW() WHERE id = $6`, a.Threshold, a.Deadband, a.DelayS, a.Severity, msgNew, existing)
			n++
		}
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// ---- Templates ---------------------------------------------------------------------

// ListTemplates lists an organization's templates.
func ListTemplates(ctx context.Context, db *sql.DB, org int) ([]Template, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, definition FROM eng_templates WHERE org_id = $1 ORDER BY key`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Template{}
	for rows.Next() {
		var id int
		var raw []byte
		if err = rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var t Template
		if json.Unmarshal(raw, &t) == nil {
			t.ID = id
			out = append(out, t)
		}
	}
	return out, rows.Err()
}

// GetTemplate reads a template by key or id.
func GetTemplate(ctx context.Context, db *sql.DB, org int, ref string) (*Template, error) {
	var id int
	var raw []byte
	err := db.QueryRowContext(ctx, `SELECT id, definition FROM eng_templates
		WHERE org_id = $1 AND (key = lower($2) OR id::text = $2)`, org, strings.TrimSpace(ref)).Scan(&id, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var t Template
	if err = json.Unmarshal(raw, &t); err != nil {
		return nil, err
	}
	t.ID = id
	return &t, nil
}

// SaveTemplate creates or replaces a template by its key.
func SaveTemplate(ctx context.Context, db *sql.DB, org int, t *Template) error {
	t.ID = 0
	raw, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return db.QueryRowContext(ctx, `INSERT INTO eng_templates (org_id, key, name, equipment, protocol, definition)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (org_id, key) DO UPDATE SET name = EXCLUDED.name, equipment = EXCLUDED.equipment,
			protocol = EXCLUDED.protocol, definition = EXCLUDED.definition, updated_at = NOW()
		RETURNING id`, org, t.Key, t.Name, t.Equipment, t.Protocol, raw).Scan(&t.ID)
}

// DeleteTemplate removes a template; the machines and tags made from it stay.
func DeleteTemplate(ctx context.Context, db *sql.DB, org int, key string) error {
	res, err := db.ExecContext(ctx, `DELETE FROM eng_templates WHERE org_id = $1 AND key = lower($2)`, org, key)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- Haystack mapping and markers -------------------------------------------------

// LoadMapping is the mapping in force for an organization.
func LoadMapping(ctx context.Context, db *sql.DB, org int) (*Mapping, error) {
	rows, err := db.QueryContext(ctx, `SELECT scope, markers FROM eng_haystack_map WHERE org_id = $1`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	over := map[string][]string{}
	for rows.Next() {
		var scope string
		var ms []string
		if err = rows.Scan(&scope, pq.Array(&ms)); err != nil {
			return nil, err
		}
		over[scope] = ms
	}
	return NewMapping(over), rows.Err()
}

// SaveMappingEntry overrides one scope of the mapping; markers nil resets it
// to the default.
func SaveMappingEntry(ctx context.Context, db *sql.DB, org int, scope string, ms []string) error {
	if ms == nil {
		_, err := db.ExecContext(ctx, `DELETE FROM eng_haystack_map WHERE org_id = $1 AND scope = $2`, org, scope)
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO eng_haystack_map (org_id, scope, markers) VALUES ($1, $2, $3)
		ON CONFLICT (org_id, scope) DO UPDATE SET markers = EXCLUDED.markers, updated_at = NOW()`, org, scope, pq.Array(ms))
	return err
}

// SetPointMarkers sets a tag's own markers ("-name" removes a mapped one).
func SetPointMarkers(ctx context.Context, db *sql.DB, org, tag int, ms []string) error {
	var ok bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE t.id = $1 AND s.org_id = $2)`, tag, org).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	_, err := db.ExecContext(ctx, `INSERT INTO eng_points (tag_id, org_id, haystack) VALUES ($1, $2, $3)
		ON CONFLICT (tag_id) DO UPDATE SET haystack = EXCLUDED.haystack, updated_at = NOW()`, tag, org, pq.Array(orEmpty(ms)))
	return err
}

// SetMachineMarkers sets a machine's own markers.
func SetMachineMarkers(ctx context.Context, db *sql.DB, org, asset int, ms []string) error {
	var ok bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM assets WHERE id = $1 AND org_id = $2)`, asset, org).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	_, err := db.ExecContext(ctx, `INSERT INTO eng_machines (asset_id, org_id, haystack) VALUES ($1, $2, $3)
		ON CONFLICT (asset_id) DO UPDATE SET haystack = EXCLUDED.haystack, updated_at = NOW()`, asset, org, pq.Array(orEmpty(ms)))
	return err
}

// Scope narrows an export, a selection or a Haystack read.
type Scope struct {
	SiteID    int `json:"site_id,omitempty"`
	GatewayID int `json:"gateway_id,omitempty"`
	MachineID int `json:"machine_id,omitempty"`
}

// LoadInventory reads an organization's sites, machines and tags for a
// Haystack export.
func LoadInventory(ctx context.Context, db *sql.DB, org int, sc Scope) (*Inventory, error) {
	inv := &Inventory{}
	rows, err := db.QueryContext(ctx, `SELECT id, name FROM sites WHERE org_id = $1 AND ($2 = 0 OR id = $2) ORDER BY id`, org, sc.SiteID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var s HSite
		if err = rows.Scan(&s.ID, &s.Name); err != nil {
			_ = rows.Close()
			return nil, err
		}
		inv.Sites = append(inv.Sites, s)
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = inv.loadMachines(ctx, db, org, sc); err != nil {
		return nil, err
	}
	if err = inv.loadPoints(ctx, db, org, sc); err != nil {
		return nil, err
	}
	return inv, nil
}

func (inv *Inventory) loadMachines(ctx context.Context, db *sql.DB, org int, sc Scope) error {
	rows, err := db.QueryContext(ctx, `
		SELECT x.id, x.name, COALESCE(s.id, 0), x.equipment_type, COALESCE(m.template, ''), COALESCE(m.haystack, '{}')
		FROM assets x LEFT JOIN eng_machines m ON m.asset_id = x.id
		LEFT JOIN areas a ON a.id = x.area_id LEFT JOIN sites s ON s.id = a.site_id
		WHERE x.org_id = $1 AND ($2 = 0 OR s.id = $2) AND ($3 = 0 OR x.id = $3)
		  AND ($4 = 0 OR EXISTS (SELECT 1 FROM asset_tags at JOIN tags t ON t.id = at.tag_id WHERE at.asset_id = x.id AND t.gateway_id = $4))
		ORDER BY x.id`, org, sc.SiteID, sc.MachineID, sc.GatewayID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var m HMachine
		if err = rows.Scan(&m.ID, &m.Name, &m.SiteID, &m.Type, &m.Template, pq.Array(&m.Haystack)); err != nil {
			return err
		}
		inv.Machines = append(inv.Machines, m)
	}
	return rows.Err()
}

func (inv *Inventory) loadPoints(ctx context.Context, db *sql.DB, org int, sc Scope) error {
	rows, err := db.QueryContext(ctx, `
		SELECT t.id, t.alias, t.code, t.data_type, COALESCE(t.eu_unit, ''), COALESCE(t.historize, false), t.value_labels,
		       g.id, g.name, g.driver_type, s.id, COALESCE(eq.id, 0), COALESCE(eq.equipment_type, ''),
		       COALESCE(p.role, ''), COALESCE(p.writable, false), COALESCE(p.haystack, '{}')
		FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		LEFT JOIN eng_points p ON p.tag_id = t.id
		LEFT JOIN LATERAL (SELECT x.id, x.equipment_type FROM asset_tags at JOIN assets x ON x.id = at.asset_id
			WHERE at.tag_id = t.id AND x.org_id = s.org_id ORDER BY x.id LIMIT 1) eq ON true
		WHERE s.org_id = $1 AND ($2 = 0 OR s.id = $2) AND ($3 = 0 OR g.id = $3) AND ($4 = 0 OR eq.id = $4)
		ORDER BY t.id`, org, sc.SiteID, sc.GatewayID, sc.MachineID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p HPoint
		var labels models.ValueLabels
		if err = rows.Scan(&p.TagID, &p.Alias, &p.Code, &p.DataType, &p.Unit, &p.Historize, &labels,
			&p.GatewayID, &p.Gateway, &p.Driver, &p.SiteID, &p.MachineID, &p.MachineType,
			&p.Role, &p.Writable, pq.Array(&p.Haystack)); err != nil {
			return err
		}
		p.Labels = labels
		inv.Points = append(inv.Points, p)
	}
	return rows.Err()
}

// ---- Runs --------------------------------------------------------------------------

// Run is one applied operation.
type Run struct {
	ID        int64           `json:"id"`
	Kind      string          `json:"kind"`
	Source    string          `json:"source"`
	Template  string          `json:"template,omitempty"`
	Summary   json.RawMessage `json:"summary" swaggertype:"object"`
	Username  string          `json:"username"`
	CreatedAt string          `json:"created_at"`
}

// ListRuns lists the last operations applied in an organization.
func ListRuns(ctx context.Context, db *sql.DB, org, limit int) ([]Run, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, kind, source, template, summary, username, to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		FROM eng_runs WHERE org_id = $1 ORDER BY id DESC LIMIT $2`, org, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Run{}
	for rows.Next() {
		var r Run
		var raw []byte
		if err = rows.Scan(&r.ID, &r.Kind, &r.Source, &r.Template, &raw, &r.Username, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Summary = raw
		out = append(out, r)
	}
	return out, rows.Err()
}

func recordRun(ctx context.Context, tx *sql.Tx, org int, kind string, summary interface{}, user string) (int64, error) {
	raw, _ := json.Marshal(summary)
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO eng_runs (org_id, kind, source, summary, username)
		VALUES ($1, $2, 'bulk', $3, $4) RETURNING id`, org, kind, raw, user).Scan(&id)
	return id, err
}

// ---- A gateway's own BACnet scan as a source ----------------------------------------

// EDEFromScan reads the last scan of a BACnet gateway (bacnet_devices,
// bacnet_objects) as an EDE export, so that it is imported the same way.
func EDEFromScan(ctx context.Context, db *sql.DB, gateway int) (*EDE, error) {
	e := &EDE{StateTexts: map[int][]string{}, Units: map[int]string{}}
	rows, err := db.QueryContext(ctx, `SELECT device_instance, name FROM bacnet_devices WHERE gateway_id = $1 ORDER BY device_instance`, gateway)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var o EDEObject
		var dev int64
		if err = rows.Scan(&dev, &o.Name); err != nil {
			_ = rows.Close()
			return nil, err
		}
		o.Device, o.Type, o.Instance = uint32(dev), bacnet.ObjectDevice, uint32(dev)
		e.Objects = append(e.Objects, o)
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows, err = db.QueryContext(ctx, `SELECT device_instance, object_type, object_instance, name, description, units, state_texts
		FROM bacnet_objects WHERE gateway_id = $1 ORDER BY device_instance, object_type, object_instance`, gateway)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var o EDEObject
		var dev, inst int64
		var typ int
		var units sql.NullInt64
		var labels models.ValueLabels
		if err = rows.Scan(&dev, &typ, &inst, &o.Name, &o.Description, &units, &labels); err != nil {
			return nil, err
		}
		o.Device, o.Type, o.Instance = uint32(dev), uint16(typ), uint32(inst)
		o.Line = len(e.Objects) + 1
		if units.Valid {
			u := int(units.Int64)
			o.UnitCode = &u
		}
		switch o.Type {
		case bacnet.ObjectAnalogOutput, bacnet.ObjectAnalogValue, bacnet.ObjectBinaryOutput, bacnet.ObjectBinaryValue,
			bacnet.ObjectMultiStateOutput, bacnet.ObjectMultiStateValue:
			o.Settable = true
		}
		if len(labels) > 0 {
			o.StateRef = len(e.StateTexts) + 1
			e.StateTexts[o.StateRef] = labelsToTexts(labels, bacnet.DataTypeFor(o.Type) == "BOOL")
		}
		e.Objects = append(e.Objects, o)
	}
	return e, rows.Err()
}

// labelsToTexts turns value labels back into EDE state texts: inactive and
// active for a binary point, states 1…n for a multi-state one.
func labelsToTexts(l models.ValueLabels, binary bool) []string {
	if binary {
		return []string{l["0"], l["1"]}
	}
	maxState := 0
	for k := range l {
		if n, err := strconv.Atoi(k); err == nil && n > maxState && n <= 1024 {
			maxState = n
		}
	}
	out := make([]string, maxState)
	for i := range out {
		out[i] = l[strconv.Itoa(i+1)]
	}
	return out
}
