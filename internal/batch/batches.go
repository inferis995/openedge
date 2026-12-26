package batch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// Batch is a batch: a control recipe (a copy of an approved master recipe
// version, with this batch's formula values and units) executed once.
type Batch struct {
	ID           int64             `json:"id"`
	OrgID        int               `json:"org_id"`
	Code         string            `json:"code"`
	RecipeID     int               `json:"recipe_id"`
	RecipeCode   string            `json:"recipe_code"`
	RecipeName   string            `json:"recipe_name"`
	Product      string            `json:"product"`
	VersionID    int64             `json:"version_id"`
	Version      int               `json:"version"`
	OrderID      *int64            `json:"order_id,omitempty"`
	OrderCode    string            `json:"order_code,omitempty"`
	Status       string            `json:"status"`
	Size         float64           `json:"size"`
	UOM          string            `json:"uom"`
	Units        map[string]int    `json:"units"`
	UnitNames    map[string]string `json:"unit_names"`
	PlannedStart *time.Time        `json:"planned_start,omitempty"`
	CreatedBy    string            `json:"created_by"`
	CreatedAt    time.Time         `json:"created_at"`
	StartedBy    string            `json:"started_by,omitempty"`
	StartedByID  *int              `json:"-"`
	StartedAt    *time.Time        `json:"started_at,omitempty"`
	EndedAt      *time.Time        `json:"ended_at,omitempty"`
	ReleasedBy   string            `json:"released_by,omitempty"`
	ReleasedAt   *time.Time        `json:"released_at,omitempty"`
	SignatureID  *int64            `json:"release_signature_id,omitempty"`
	EBRSeq       int               `json:"ebr_seq"`
	EBRHash      string            `json:"ebr_hash"`
	UpdatedAt    time.Time         `json:"updated_at"`
	// Allowed are the commands the batch accepts now.
	Allowed []string `json:"allowed"`
	// Phases done of all, and the share.
	PhasesDone  int     `json:"phases_done"`
	PhasesTotal int     `json:"phases_total"`
	Progress    float64 `json:"progress"`
	// OpenDeviations still to close.
	OpenDeviations int `json:"open_deviations"`
	// Prompts are the phases waiting for an operator's confirmation.
	Prompts int `json:"prompts"`

	// The detail (GetBatch).
	Phases     []PhaseRun     `json:"phases,omitempty"`
	Parameters []Parameter    `json:"parameters,omitempty"`
	Materials  []MaterialLine `json:"materials,omitempty"`
	Deviations []Deviation    `json:"deviations,omitempty"`
	Procedure  *Procedure     `json:"procedure,omitempty"`

	recipeBatchSize float64
}

// PhaseRun is a phase of a batch as it executes.
type PhaseRun struct {
	ID           int64      `json:"id"`
	Key          string     `json:"key"`
	Name         string     `json:"name"`
	UPKey        string     `json:"up_key"`
	UPName       string     `json:"up_name"`
	OpKey        string     `json:"op_key"`
	OpName       string     `json:"op_name"`
	Seq          int        `json:"seq"`
	AssetID      *int       `json:"asset_id,omitempty"`
	AssetName    string     `json:"asset_name,omitempty"`
	Predecessors []string   `json:"predecessors"`
	State        string     `json:"state"`
	Download     string     `json:"download"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
	RunSeconds   float64    `json:"run_seconds"`
	// Elapsed is how long it has run so far, held time left out.
	Elapsed     float64           `json:"elapsed"`
	TimedOut    bool              `json:"timed_out"`
	Records     map[string]string `json:"records"`
	ConfirmedBy string            `json:"confirmed_by,omitempty"`
	Def         Phase             `json:"definition"`
	// Waiting: running and waiting for the operator's confirmation.
	Waiting bool `json:"waiting"`

	runSince *time.Time
	claimed  *time.Time
}

// Parameter is a formula parameter of a batch with its value.
type Parameter struct {
	Key     string   `json:"key"`
	Name    string   `json:"name"`
	Unit    string   `json:"unit"`
	Type    string   `json:"type"`
	Value   string   `json:"value"`
	Default string   `json:"default"`
	Min     *float64 `json:"min,omitempty"`
	Max     *float64 `json:"max,omitempty"`
	Fixed   bool     `json:"fixed"`
	Source  string   `json:"source"` // default, override
}

// ControlRecipe is what a batch executes: the master recipe's procedure as
// approved, and the tags of each unit procedure's unit by key.
type ControlRecipe struct {
	VersionHash string                    `json:"version_hash"`
	BatchSize   float64                   `json:"batch_size"`
	Procedure   Procedure                 `json:"procedure"`
	UnitTags    map[string]map[string]int `json:"unit_tags"`
}

const batchCols = `b.id, b.org_id, b.code, b.recipe_id, r.code, r.name, r.product, b.version_id, v.version, v.batch_size, b.order_id,
	COALESCE(o.code, ''), b.status, b.size, b.uom, b.units, b.planned_start, b.created_by, b.created_at, b.started_by, b.started_by_id,
	b.started_at, b.ended_at, b.released_by, b.released_at, b.release_signature_id, b.ebr_seq, b.ebr_hash, b.updated_at,
	(SELECT count(*) FILTER (WHERE p.state = 'complete') FROM batch_phases p WHERE p.batch_id = b.id),
	(SELECT count(*) FROM batch_phases p WHERE p.batch_id = b.id),
	(SELECT count(*) FROM batch_deviations d WHERE d.batch_id = b.id AND d.status = 'open'),
	(SELECT count(*) FROM batch_phases p WHERE p.batch_id = b.id AND p.state = 'running' AND p.definition->'complete'->>'mode' = 'confirm'
		AND p.download IN ('none','done'))`

const batchFrom = ` FROM batches b JOIN batch_recipes r ON r.id = b.recipe_id JOIN batch_recipe_versions v ON v.id = b.version_id
	LEFT JOIN production_orders o ON o.id = b.order_id`

func scanBatch(sc interface{ Scan(...interface{}) error }) (*Batch, error) {
	var b Batch
	var order, startedBy, sig sql.NullInt64
	var units []byte
	var planned, started, ended, released sql.NullTime
	if err := sc.Scan(&b.ID, &b.OrgID, &b.Code, &b.RecipeID, &b.RecipeCode, &b.RecipeName, &b.Product, &b.VersionID, &b.Version,
		&b.recipeBatchSize, &order, &b.OrderCode, &b.Status, &b.Size, &b.UOM, &units, &planned, &b.CreatedBy, &b.CreatedAt,
		&b.StartedBy, &startedBy, &started, &ended, &b.ReleasedBy, &released, &sig, &b.EBRSeq, &b.EBRHash, &b.UpdatedAt,
		&b.PhasesDone, &b.PhasesTotal, &b.OpenDeviations, &b.Prompts); err != nil {
		return nil, err
	}
	if order.Valid {
		x := order.Int64
		b.OrderID = &x
	}
	if startedBy.Valid {
		x := int(startedBy.Int64)
		b.StartedByID = &x
	}
	if sig.Valid {
		x := sig.Int64
		b.SignatureID = &x
	}
	for _, p := range []struct {
		src sql.NullTime
		dst **time.Time
	}{{planned, &b.PlannedStart}, {started, &b.StartedAt}, {ended, &b.EndedAt}, {released, &b.ReleasedAt}} {
		if p.src.Valid {
			t := p.src.Time
			*p.dst = &t
		}
	}
	_ = json.Unmarshal(units, &b.Units)
	if b.Units == nil {
		b.Units = map[string]int{}
	}
	b.UnitNames = map[string]string{}
	b.Allowed = Allowed(b.Status)
	if b.PhasesTotal > 0 {
		b.Progress = math.Round(1000*float64(b.PhasesDone)/float64(b.PhasesTotal)) / 10
	}
	return &b, nil
}

// BatchFilter narrows a list of batches.
type BatchFilter struct {
	Status   []string
	RecipeID int
	AssetID  int
	OrderID  int64
	Q        string
	Limit    int
}

// ListBatches lists the organization's batches, the active ones first,
// then the newest.
func (s *Store) ListBatches(ctx context.Context, org int, f BatchFilter) ([]Batch, error) {
	q := `SELECT ` + batchCols + batchFrom + ` WHERE b.org_id = $1`
	args := []interface{}{org}
	add := func(cond string, v interface{}) {
		args = append(args, v)
		q += fmt.Sprintf(" AND "+cond, len(args))
	}
	if len(f.Status) > 0 {
		add("b.status = ANY($%d)", pq.Array(f.Status))
	}
	if f.RecipeID > 0 {
		add("b.recipe_id = $%d", f.RecipeID)
	}
	if f.OrderID > 0 {
		add("b.order_id = $%d", f.OrderID)
	}
	if f.AssetID > 0 {
		add("EXISTS (SELECT 1 FROM jsonb_each_text(b.units) e WHERE e.value = $%d::text)", strconv.Itoa(f.AssetID))
	}
	if t := strings.TrimSpace(f.Q); t != "" {
		add("(b.code ILIKE '%%' || $%[1]d || '%%' OR r.code ILIKE '%%' || $%[1]d || '%%' OR r.name ILIKE '%%' || $%[1]d || '%%')", t)
	}
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	q += ` ORDER BY (b.status IN ('running','held','paused','stopping','aborting')) DESC, (b.status = 'idle') DESC, b.created_at DESC LIMIT ` + strconv.Itoa(limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Batch{}
	for rows.Next() {
		b, err := scanBatch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()
	if err := s.unitNames(ctx, org, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) unitNames(ctx context.Context, org int, list []Batch) error {
	ids := map[int]bool{}
	for i := range list {
		for _, a := range list[i].Units {
			ids[a] = true
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var all []int
	for id := range ids {
		all = append(all, id)
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name FROM assets WHERE id = ANY($1) AND org_id = $2`, pq.Array(all), org)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	names := map[int]string{}
	for rows.Next() {
		var id int
		var n string
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		names[id] = n
	}
	for i := range list {
		for up, a := range list[i].Units {
			list[i].UnitNames[up] = names[a]
		}
	}
	return rows.Err()
}

type queryer interface {
	QueryRowContext(context.Context, string, ...interface{}) *sql.Row
	QueryContext(context.Context, string, ...interface{}) (*sql.Rows, error)
}

func (s *Store) batchRow(ctx context.Context, q queryer, org int, id int64) (*Batch, error) {
	b, err := scanBatch(q.QueryRowContext(ctx, `SELECT `+batchCols+batchFrom+` WHERE b.id = $1 AND b.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return b, err
}

// GetBatch returns a batch with its phases, parameters, materials and
// deviations.
func (s *Store) GetBatch(ctx context.Context, org int, id int64) (*Batch, error) {
	b, err := s.batchRow(ctx, s.DB, org, id)
	if err != nil {
		return nil, err
	}
	list := []Batch{*b}
	if err = s.unitNames(ctx, org, list); err != nil {
		return nil, err
	}
	b = &list[0]
	if b.Phases, err = s.phases(ctx, s.DB, id); err != nil {
		return nil, err
	}
	now := s.now()
	for i := range b.Phases {
		b.Phases[i].Elapsed = round(b.Phases[i].elapsed(now))
	}
	if err = s.assetNames(ctx, org, b.Phases); err != nil {
		return nil, err
	}
	if b.Parameters, err = s.parameters(ctx, s.DB, id); err != nil {
		return nil, err
	}
	cr, err := s.controlRecipe(ctx, s.DB, id)
	if err != nil {
		return nil, err
	}
	b.Procedure = &cr.Procedure
	if b.Materials, err = s.materialLines(ctx, b, cr); err != nil {
		return nil, err
	}
	if b.Deviations, err = s.Deviations(ctx, org, id); err != nil {
		return nil, err
	}
	return b, nil
}

func (s *Store) assetNames(ctx context.Context, org int, phases []PhaseRun) error {
	var ids []int
	for i := range phases {
		if phases[i].AssetID != nil {
			ids = append(ids, *phases[i].AssetID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name FROM assets WHERE id = ANY($1) AND org_id = $2`, pq.Array(ids), org)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	names := map[int]string{}
	for rows.Next() {
		var id int
		var n string
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		names[id] = n
	}
	for i := range phases {
		if phases[i].AssetID != nil {
			phases[i].AssetName = names[*phases[i].AssetID]
		}
	}
	return rows.Err()
}

const phaseCols = `id, key, name, up_key, up_name, op_key, op_name, seq, asset_id, predecessors, definition, state, download,
	download_claimed, started_at, ended_at, run_since, run_seconds, timed_out, records, confirmed_by`

func scanPhase(sc interface{ Scan(...interface{}) error }) (*PhaseRun, error) {
	var p PhaseRun
	var asset sql.NullInt64
	var def, records []byte
	var claimed, started, ended, since sql.NullTime
	if err := sc.Scan(&p.ID, &p.Key, &p.Name, &p.UPKey, &p.UPName, &p.OpKey, &p.OpName, &p.Seq, &asset, pq.Array(&p.Predecessors),
		&def, &p.State, &p.Download, &claimed, &started, &ended, &since, &p.RunSeconds, &p.TimedOut, &records, &p.ConfirmedBy); err != nil {
		return nil, err
	}
	if asset.Valid {
		a := int(asset.Int64)
		p.AssetID = &a
	}
	if p.Predecessors == nil {
		p.Predecessors = []string{}
	}
	_ = json.Unmarshal(def, &p.Def)
	_ = json.Unmarshal(records, &p.Records)
	if p.Records == nil {
		p.Records = map[string]string{}
	}
	for _, x := range []struct {
		src sql.NullTime
		dst **time.Time
	}{{claimed, &p.claimed}, {started, &p.StartedAt}, {ended, &p.EndedAt}, {since, &p.runSince}} {
		if x.src.Valid {
			t := x.src.Time
			*x.dst = &t
		}
	}
	p.Waiting = p.State == StateRunning && p.Def.Complete.Mode == CompleteConfirm && (p.Download == "none" || p.Download == "done")
	return &p, nil
}

func (s *Store) phases(ctx context.Context, q queryer, batch int64) ([]PhaseRun, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+phaseCols+` FROM batch_phases WHERE batch_id = $1 ORDER BY seq`, batch)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []PhaseRun{}
	for rows.Next() {
		p, err := scanPhase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// elapsed is how long a phase has run (held time left out).
func (p *PhaseRun) elapsed(now time.Time) float64 {
	e := p.RunSeconds
	if p.runSince != nil {
		e += now.Sub(*p.runSince).Seconds()
	}
	return e
}

func (s *Store) parameters(ctx context.Context, q queryer, batch int64) ([]Parameter, error) {
	rows, err := q.QueryContext(ctx, `SELECT key, name, unit, type, value, default_value, min_value, max_value, fixed, source
		FROM batch_parameters WHERE batch_id = $1 ORDER BY key`, batch)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Parameter{}
	for rows.Next() {
		var p Parameter
		var mn, mx sql.NullFloat64
		if err := rows.Scan(&p.Key, &p.Name, &p.Unit, &p.Type, &p.Value, &p.Default, &mn, &mx, &p.Fixed, &p.Source); err != nil {
			return nil, err
		}
		if mn.Valid {
			x := mn.Float64
			p.Min = &x
		}
		if mx.Valid {
			x := mx.Float64
			p.Max = &x
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func paramValues(list []Parameter) map[string]string {
	out := map[string]string{}
	for i := range list {
		p := &list[i]
		out[p.Key] = p.Value
	}
	return out
}

func (s *Store) controlRecipe(ctx context.Context, q queryer, batch int64) (*ControlRecipe, error) {
	var raw []byte
	if err := q.QueryRowContext(ctx, `SELECT control_recipe FROM batches WHERE id = $1`, batch).Scan(&raw); err != nil {
		return nil, err
	}
	var cr ControlRecipe
	if err := json.Unmarshal(raw, &cr); err != nil {
		return nil, err
	}
	normalize(&cr.Procedure)
	return &cr, nil
}

// BatchInput creates a batch.
type BatchInput struct {
	RecipeID int `json:"recipe_id"`
	// Version is the version's number; 0: the approved one.
	Version int    `json:"version"`
	Code    string `json:"code"`
	// OrderID is the production order the batch makes; none: an order is
	// made for the batch (genealogy goes through orders).
	OrderID *int64  `json:"order_id"`
	Size    float64 `json:"size"`
	// Units: the unit (machine) of each unit procedure, by its key; a class
	// with one unit needs none.
	Units map[string]int `json:"units"`
	// Parameters: values of the formula other than the defaults.
	Parameters   map[string]string `json:"parameters"`
	PlannedStart *time.Time        `json:"planned_start"`
	// Plant is what the account making it may see: a unit elsewhere is not
	// chosen, and refused when it is asked for.
	Plant *plantscope.Scope `json:"-"`
}

// CreateBatch makes a batch of an approved recipe version: its control
// recipe (the procedure with the tags of the units chosen), its formula
// values, its phases, its order, and the first record of its EBR.
func (s *Store) CreateBatch(ctx context.Context, org int, in *BatchInput, by Actor) (*Batch, error) { //nolint:gocyclo // each part of the control recipe checked, then one transaction
	r, err := s.GetRecipe(ctx, org, in.RecipeID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, invalid("recipe %d is not a recipe of this organization", in.RecipeID)
		}
		return nil, err
	}
	ver := in.Version
	if ver == 0 {
		if r.Approved == nil {
			return nil, conflict("no_approved_version", "recipe %s has no approved version", r.Code)
		}
		ver = r.Approved.Version
	}
	v, err := s.GetVersion(ctx, org, r.ID, ver)
	if err != nil {
		return nil, err
	}
	if v.Status != VersionApproved {
		return nil, conflict("version_not_approved", "version %d of %s is %s: only the approved version runs", v.Version, r.Code, v.Status)
	}
	if len(v.Problems) > 0 {
		return nil, &InvalidError{Msg: "the recipe no longer fits the plant: " + v.Problems[0], Code: "recipe_invalid", Problems: v.Problems}
	}
	size := in.Size
	if size == 0 {
		size = v.BatchSize
	}
	if err = checkSize(size, v.UOM); err != nil {
		return nil, err
	}
	units, unitTags, err := s.bindUnits(ctx, org, &v.Procedure, in.Units, in.Plant)
	if err != nil {
		return nil, err
	}
	params, err := formulaValues(&v.Procedure, in.Parameters)
	if err != nil {
		return nil, err
	}
	flat, err := v.Procedure.Flatten()
	if err != nil {
		return nil, invalid("%s", err.Error())
	}
	code := strings.TrimSpace(in.Code)
	if len(code) > 80 {
		return nil, invalid("code: at most 80 characters")
	}
	if code == "" {
		if code, err = s.nextCode(ctx, org, r.Code); err != nil {
			return nil, err
		}
	}
	var dupe int
	_ = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM batches WHERE org_id = $1 AND code = $2`, org, code).Scan(&dupe)
	if dupe > 0 {
		return nil, invalidCode("duplicate_code", "a batch with code %q exists", code)
	}
	orderID, err := s.orderFor(ctx, org, in.OrderID, code, r, size, v.UOM, by)
	if err != nil {
		return nil, err
	}
	cr := ControlRecipe{VersionHash: v.ContentHash, BatchSize: v.BatchSize, Procedure: v.Procedure, UnitTags: unitTags}
	crRaw, _ := json.Marshal(cr)
	unitsRaw, _ := json.Marshal(units)

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	if err = tx.QueryRowContext(ctx, `INSERT INTO batches (org_id, code, recipe_id, version_id, order_id, size, uom, control_recipe, units,
			planned_start, created_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id`,
		org, code, r.ID, v.ID, orderID, size, v.UOM, crRaw, unitsRaw, in.PlannedStart, by.Name).Scan(&id); err != nil {
		if pqUnique(err) {
			return nil, invalidCode("duplicate_code", "a batch with code %q exists", code)
		}
		return nil, err
	}
	for i := range params {
		p := &params[i]
		if _, err = tx.ExecContext(ctx, `INSERT INTO batch_parameters (batch_id, key, name, unit, type, value, default_value, min_value,
			max_value, fixed, source) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, id, p.Key, p.Name, p.Unit, p.Type, p.Value, p.Default,
			p.Min, p.Max, p.Fixed, p.Source); err != nil {
			return nil, err
		}
	}
	for i := range flat {
		f := &flat[i]
		def := resolveTags(f.Phase, unitTags[f.UPKey])
		raw, _ := json.Marshal(def)
		asset := units[f.UPKey]
		preds := f.Predecessors
		if preds == nil {
			preds = []string{}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO batch_phases (org_id, batch_id, key, name, up_key, up_name, op_key, op_name, seq, asset_id,
			predecessors, definition) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, org, id, f.Key, f.Name, f.UPKey, f.UPName, f.OpKey,
			f.OpName, f.Seq, asset, pq.Array(preds), raw); err != nil {
			return nil, err
		}
	}
	overrides := map[string]string{}
	for i := range params {
		p := &params[i]
		if p.Source == "override" {
			overrides[p.Key] = p.Value
		}
	}
	data := map[string]interface{}{"code": code, "recipe": r.Code, "recipe_name": r.Name, "version": v.Version,
		"version_hash": v.ContentHash, "size": size, "uom": v.UOM, "units": units, "parameters": paramValues(params),
		"overrides": overrides, "order_id": orderID}
	if _, err = record(ctx, tx, org, id, EvCreated, "", by, s.now(), data); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	b, err := s.GetBatch(ctx, org, id)
	if err == nil {
		s.changed(org, b, EvCreated, nil, "")
	}
	return b, err
}

func (s *Store) changed(org int, b *Batch, ev string, ph *PhaseRun, previous string) {
	if s.Hooks.Changed != nil && b != nil {
		s.Hooks.Changed(org, b, ev, ph, previous)
	}
}

// keepUnits leaves in a class the units an account may see: the machine's
// area and every tag of the unit are the account's.
func keepUnits(ctx context.Context, c *EquipmentClass, plant *plantscope.Scope) error {
	kept := c.Units[:0]
	for _, u := range c.Units {
		tags := make([]int, 0, len(u.Tags))
		for _, id := range u.Tags {
			tags = append(tags, id)
		}
		out, err := plant.Outside(ctx, tags...)
		if err != nil {
			return err
		}
		mine, err := plant.MaySee(ctx, "assets", u.AssetID)
		if err != nil {
			return err
		}
		if mine && len(out) == 0 {
			kept = append(kept, u)
		}
	}
	c.Units = kept
	return nil
}

// bindUnits chooses the unit of each unit procedure: the one asked, or the
// class's only unit; it must be a unit of the class with a tag for every key
// the unit procedure uses.
func (s *Store) bindUnits(ctx context.Context, org int, p *Procedure, asked map[string]int, plant *plantscope.Scope) (map[string]int, map[string]map[string]int, error) {
	classes, err := s.ListClasses(ctx, org)
	if err != nil {
		return nil, nil, err
	}
	byID := map[int]*EquipmentClass{}
	for i := range classes {
		if plant.Limited() {
			if err = keepUnits(ctx, &classes[i], plant); err != nil {
				return nil, nil, err
			}
		}
		byID[classes[i].ID] = &classes[i]
	}
	for k := range asked {
		found := false
		for i := range p.UnitProcedures {
			found = found || p.UnitProcedures[i].Key == k
		}
		if !found {
			return nil, nil, invalid("units: %q is not a unit procedure of the recipe", k)
		}
	}
	units := map[string]int{}
	tags := map[string]map[string]int{}
	for i := range p.UnitProcedures {
		up := &p.UnitProcedures[i]
		c := byID[up.EquipmentClassID]
		if c == nil {
			return nil, nil, invalid("unit procedure %s: its equipment class no longer exists", up.Name)
		}
		asset, given := asked[up.Key]
		if !given {
			if len(c.Units) != 1 {
				return nil, nil, invalidCode("unit_required", "unit procedure %s: choose its unit among the %d of class %s", up.Name, len(c.Units), c.Name)
			}
			asset = c.Units[0].AssetID
		}
		u, ok := unitOf(c, asset)
		if !ok {
			return nil, nil, invalidCode("unit_not_in_class", "unit procedure %s: machine %d is not a unit of class %s", up.Name, asset, c.Name)
		}
		if miss := missingTags(up, u); len(miss) > 0 {
			return nil, nil, invalidCode("unit_tags_missing", "unit %s has no tag for %s (class %s)", describeUnit(u), strings.Join(miss, ", "), c.Name)
		}
		units[up.Key] = asset
		tags[up.Key] = map[string]int{}
		for _, k := range up.TagKeys() {
			tags[up.Key][k] = u.Tags[k]
		}
	}
	return units, tags, nil
}

// resolveTags is a phase with the tags of its unit in place of their keys
// (the keys stay, for the record).
func resolveTags(ph *Phase, tags map[string]int) Phase {
	out := *ph
	fix := func(l []Write) []Write {
		c := make([]Write, len(l))
		for i, w := range l {
			if w.Tag != "" {
				w.TagID = tags[w.Tag]
			}
			c[i] = w
		}
		return c
	}
	out.Parameters, out.OnHold, out.OnRestart, out.OnStop, out.OnAbort = fix(ph.Parameters), fix(ph.OnHold), fix(ph.OnRestart),
		fix(ph.OnStop), fix(ph.OnAbort)
	cond := func(c *Condition) *Condition {
		if c == nil {
			return nil
		}
		x := *c
		if x.Tag != "" {
			x.TagID = tags[x.Tag]
		}
		return &x
	}
	out.Condition = cond(ph.Condition)
	out.Complete.Condition = cond(ph.Complete.Condition)
	return out
}

// formulaValues is the batch's formula: each parameter's default, or the
// value given, checked against its type and limits.
func formulaValues(p *Procedure, given map[string]string) ([]Parameter, error) {
	for k := range given {
		if _, ok := p.Param(k); !ok {
			return nil, invalid("parameters: %q is not a parameter of the formula", k)
		}
	}
	out := make([]Parameter, 0, len(p.Formula))
	for i := range p.Formula {
		f := &p.Formula[i]
		par := Parameter{Key: f.Key, Name: f.Name, Unit: f.Unit, Type: f.Type, Value: strings.TrimSpace(f.Default), Default: f.Default,
			Min: f.Min, Max: f.Max, Fixed: f.Fixed, Source: "default"}
		if par.Type == "" {
			par.Type = "number"
		}
		if v, ok := given[f.Key]; ok && strings.TrimSpace(v) != strings.TrimSpace(f.Default) {
			if f.Fixed {
				return nil, invalidCode("parameter_fixed", "parameter %s is fixed by the recipe", f.Name)
			}
			if err := f.check(v); err != nil {
				return nil, invalidCode("parameter_out_of_limits", "parameter %s: %v", f.Name, err)
			}
			par.Value, par.Source = strings.TrimSpace(v), "override"
		}
		out = append(out, par)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (s *Store) nextCode(ctx context.Context, org int, recipe string) (string, error) {
	prefix := fmt.Sprintf("%s-%s-", recipe, s.now().Format("060102"))
	if len(prefix) > 70 {
		prefix = prefix[len(prefix)-70:]
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM batches WHERE org_id = $1 AND code LIKE $2 || '%'`, org, prefix).Scan(&n); err != nil {
		return "", err
	}
	for i := n + 1; i < n+1000; i++ {
		code := fmt.Sprintf("%s%03d", prefix, i)
		var dupe int
		if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM batches WHERE org_id = $1 AND code = $2`, org, code).Scan(&dupe); err != nil {
			return "", err
		}
		if dupe == 0 {
			return code, nil
		}
	}
	return "", conflict("code_exhausted", "give the batch a code")
}

// orderFor is the production order a batch makes: the one given (the
// organization's, not closed), or a new one for the batch.
func (s *Store) orderFor(ctx context.Context, org int, given *int64, code string, r *Recipe, size float64, uom string, by Actor) (int64, error) {
	if s.MES == nil {
		return 0, errors.New("batch: no MES store")
	}
	if given != nil && *given > 0 {
		o, err := s.MES.GetOrder(ctx, org, *given)
		if err != nil {
			if errors.Is(err, mes.ErrNotFound) {
				return 0, invalid("order %d is not an order of this organization", *given)
			}
			return 0, err
		}
		if o.Status == mes.StatusClosed {
			return 0, conflict("order_closed", "order %s is closed", o.Code)
		}
		return o.ID, nil
	}
	if _, err := s.MES.OrderByCode(ctx, org, code); err == nil {
		return 0, conflict("order_exists", "an order %s exists: name it (order_id) or give the batch another code", code)
	}
	item, qty, notes := r.Product, size, "Batch "+code+" ("+r.Code+")"
	o, err := s.MES.CreateOrder(ctx, org, &mes.OrderInput{Code: &code, Item: &item, Quantity: &qty, UOM: &uom, Notes: &notes, Automatic: true}, by.Name, "batch", 0, "")
	if err != nil {
		if mes.IsValidation(err) {
			return 0, invalid("the batch's production order: %v", err)
		}
		return 0, err
	}
	return o.ID, nil
}

// SetParameters changes formula values of a batch that has not started, or
// is held or paused (the phases that have not started use them), within
// their limits.
func (s *Store) SetParameters(ctx context.Context, org int, id int64, values map[string]string, reason string, by Actor) (*Batch, error) {
	if len(values) == 0 {
		return nil, invalid("no parameter given")
	}
	reason, err := trimmed(reason, maxText, "reason")
	if err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	b, err := s.lock(ctx, tx, org, id)
	if err != nil {
		return nil, err
	}
	switch b.Status {
	case StateIdle, StateHeld, StatePaused:
	default:
		return nil, conflict("batch_state", "parameters change while the batch is idle, held or paused (it is %s)", b.Status)
	}
	if !b.isUnreleased() {
		return nil, conflict("batch_released", "the batch record is released")
	}
	cr, err := s.controlRecipe(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	cur, err := s.parameters(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	old := paramValues(cur)
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	now := s.now()
	for _, k := range keys {
		f, ok := cr.Procedure.Param(k)
		if !ok {
			return nil, invalid("%q is not a parameter of the formula", k)
		}
		v := strings.TrimSpace(values[k])
		if f.Fixed {
			return nil, invalidCode("parameter_fixed", "parameter %s is fixed by the recipe", f.Name)
		}
		if cerr := f.check(v); cerr != nil {
			return nil, invalidCode("parameter_out_of_limits", "parameter %s: %v", f.Name, cerr)
		}
		if v == old[k] {
			continue
		}
		src := "override"
		if v == strings.TrimSpace(f.Default) {
			src = "default"
		}
		if _, err = tx.ExecContext(ctx, `UPDATE batch_parameters SET value = $3, source = $4 WHERE batch_id = $1 AND key = $2`, id, k, v, src); err != nil {
			return nil, err
		}
		if _, err = record(ctx, tx, org, id, EvParameter, "", by, now, map[string]interface{}{"key": k, "name": f.Name, "from": old[k],
			"to": v, "unit": f.Unit, "reason": reason}); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetBatch(ctx, org, id)
}

func (b *Batch) isUnreleased() bool { return b.ReleasedAt == nil }

// lock reads a batch and locks its row for the transaction.
func (s *Store) lock(ctx context.Context, tx *sql.Tx, org int, id int64) (*Batch, error) {
	var got int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM batches WHERE id = $1 AND org_id = $2 FOR UPDATE`, id, org).Scan(&got); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return s.batchRow(ctx, tx, org, id)
}

// AddComment records an operator's note in the batch record.
func (s *Store) AddComment(ctx context.Context, org int, id int64, text, phase string, by Actor) (*Event, error) {
	text, err := trimmed(text, maxText, "comment")
	if err != nil {
		return nil, err
	}
	if text == "" {
		return nil, invalid("a comment")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	b, err := s.lock(ctx, tx, org, id)
	if err != nil {
		return nil, err
	}
	if !b.isUnreleased() {
		return nil, conflict("batch_released", "the batch record is released")
	}
	if phase != "" {
		var n int
		_ = tx.QueryRowContext(ctx, `SELECT count(*) FROM batch_phases WHERE batch_id = $1 AND key = $2`, id, phase).Scan(&n)
		if n == 0 {
			return nil, invalid("%q is not a phase of the batch", phase)
		}
	}
	ev, err := record(ctx, tx, org, id, EvComment, phase, by, s.now(), map[string]interface{}{"text": text})
	if err != nil {
		return nil, err
	}
	return ev, tx.Commit()
}
