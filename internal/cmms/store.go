package cmms

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
)

// Store reads and writes the CMMS tables, every query scoped by the
// organization.
type Store struct {
	DB *sql.DB
	// Changed is told about every change of a work order (core-api: the
	// namespace event …/{machine}/_events/workorder); nil in tests.
	Changed func(org int, wo *WorkOrder, action, from string)
	// Current is a tag's live value (core-api: Redis), for the run hours
	// and cycles of condition-based plans.
	Current func(tagID int) (float64, bool)
	// CF checks the custom fields of assets and work orders (one made on
	// the database when nil).
	CF     *customfields.Service
	cfOnce sync.Once
}

// Fields is the custom fields service the store checks values with.
func (st *Store) Fields() *customfields.Service {
	st.cfOnce.Do(func() {
		if st.CF == nil {
			st.CF = customfields.For(st.DB)
		}
	})
	return st.CF
}

// actorOr is who writes custom values: an internal writer (a plan) acts as
// an administrator.
func actorOr(a customfields.Actor) customfields.Actor {
	if a.Role == "" {
		return customfields.SystemActor
	}
	return a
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

// ConflictError is a request the current state refuses (409).
type ConflictError struct {
	Msg string
	ID  int64
}

func (e *ConflictError) Error() string { return e.Msg }

func intPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	i := int(v.Int64)
	return &i
}

func int64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}

func timePtr(v sql.NullTime) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time
	return &t
}

func nullInt(p *int) interface{} {
	if p == nil || *p <= 0 {
		return nil
	}
	return *p
}

// ---- settings ---------------------------------------------------------------

// Settings are an organization's CMMS settings.
type Settings struct {
	LaborRate  float64 `json:"labor_rate"`
	Currency   string  `json:"currency"`
	PhotoMaxKB int     `json:"photo_max_kb"`
}

// DefaultSettings are the settings of an organization that saved none.
func DefaultSettings() Settings { return Settings{LaborRate: 45, Currency: "EUR", PhotoMaxKB: 5120} }

// GetSettings reads the settings.
func (st *Store) GetSettings(ctx context.Context, org int) (Settings, error) {
	s := DefaultSettings()
	err := st.DB.QueryRowContext(ctx, `SELECT labor_rate, currency, photo_max_kb FROM cmms_settings WHERE org_id = $1`, org).
		Scan(&s.LaborRate, &s.Currency, &s.PhotoMaxKB)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	return s, err
}

// PutSettings saves the settings.
func (st *Store) PutSettings(ctx context.Context, org int, s Settings) error {
	if s.LaborRate < 0 || s.LaborRate > 10000 || math.IsNaN(s.LaborRate) {
		return invalid("labor_rate is 0 to 10000")
	}
	if s.PhotoMaxKB < 64 || s.PhotoMaxKB > 20480 {
		return invalid("photo_max_kb is 64 to 20480")
	}
	if s.Currency == "" {
		s.Currency = "EUR"
	}
	_, err := st.DB.ExecContext(ctx, `INSERT INTO cmms_settings (org_id, labor_rate, currency, photo_max_kb, updated_at)
		VALUES ($1, $2, $3, $4, now()) ON CONFLICT (org_id) DO UPDATE SET labor_rate = $2, currency = $3, photo_max_kb = $4, updated_at = now()`,
		org, s.LaborRate, s.Currency, s.PhotoMaxKB)
	return err
}

// ---- assets -----------------------------------------------------------------

// Asset is a maintained asset.
type Asset struct {
	ID             int      `json:"id"`
	Code           string   `json:"code"`
	Name           string   `json:"name"`
	Kind           string   `json:"kind"`
	Location       string   `json:"location"`
	MachineID      *int     `json:"machine_id"`
	EquipmentID    *int     `json:"equipment_id"`
	ResourceID     *int     `json:"resource_id"`
	Manufacturer   string   `json:"manufacturer"`
	Model          string   `json:"model"`
	Serial         string   `json:"serial"`
	InstalledOn    string   `json:"installed_on"`
	Criticality    int      `json:"criticality"`
	RunHoursTagID  *int     `json:"run_hours_tag_id"`
	CyclesTagID    *int     `json:"cycles_tag_id"`
	Notes          string   `json:"notes"`
	OpenWorkOrders int      `json:"open_work_orders"`
	RunHours       *float64 `json:"run_hours,omitempty"`
	Cycles         *float64 `json:"cycles,omitempty"`
	// Custom are the asset's custom fields (docs/modules/CUSTOM_FIELDS.md): on a
	// write those to change, on a read every value stored (a handler keeps
	// those the caller sees).
	Custom map[string]interface{} `json:"custom"`
	// Actor is who writes the custom values (an internal writer when empty).
	Actor customfields.Actor `json:"-"`
}

// AssetFilter narrows a list of assets.
type AssetFilter struct {
	Query string
	// Custom filters and sorts by custom fields; Role is whose fields.
	Custom customfields.Query
	Role   string
}

const assetCols = `a.id, a.code, a.name, a.kind, a.location, a.machine_id, a.equipment_id, a.resource_id, a.manufacturer, a.model, a.serial,
	COALESCE(to_char(a.installed_on, 'YYYY-MM-DD'), ''), a.criticality, a.run_hours_tag_id, a.cycles_tag_id, a.notes,
	(SELECT count(*) FROM cmms_work_orders w WHERE w.asset_id = a.id AND w.status IN ('open','assigned','in_progress','on_hold')), a.custom`

func scanAsset(sc interface{ Scan(...interface{}) error }) (Asset, error) {
	var a Asset
	var m, e, g, rh, cy sql.NullInt64
	var custom []byte
	err := sc.Scan(&a.ID, &a.Code, &a.Name, &a.Kind, &a.Location, &m, &e, &g, &a.Manufacturer, &a.Model, &a.Serial, &a.InstalledOn,
		&a.Criticality, &rh, &cy, &a.Notes, &a.OpenWorkOrders, &custom)
	a.Custom = customfields.Decode(custom)
	a.MachineID, a.EquipmentID, a.ResourceID, a.RunHoursTagID, a.CyclesTagID = intPtr(m), intPtr(e), intPtr(g), intPtr(rh), intPtr(cy)
	return a, err
}

func (st *Store) live(a *Asset) {
	if st.Current == nil {
		return
	}
	if a.RunHoursTagID != nil {
		if v, ok := st.Current(*a.RunHoursTagID); ok {
			a.RunHours = &v
		}
	}
	if a.CyclesTagID != nil {
		if v, ok := st.Current(*a.CyclesTagID); ok {
			a.Cycles = &v
		}
	}
}

// ListAssets lists the assets.
func (st *Store) ListAssets(ctx context.Context, org int, q string) ([]Asset, error) {
	return st.FindAssets(ctx, org, &AssetFilter{Query: q})
}

// FindAssets lists the assets matching a text (their code, name, place and
// text fields), filtered and sorted by custom fields.
func (st *Store) FindAssets(ctx context.Context, org int, f *AssetFilter) ([]Asset, error) {
	q := strings.TrimSpace(f.Query)
	cq := f.Custom
	cq.Search = q
	var cl customfields.Clause
	if !cq.Empty() {
		defs, err := st.Fields().Definitions(ctx, org, customfields.CMMSAsset, false)
		if err != nil {
			return nil, err
		}
		role := f.Role
		if role == "" {
			role = customfields.RoleAdmin
		}
		if cl, err = customfields.Build(defs, role, customfields.CMMSAsset, "a", "$1", 3, cq); err != nil {
			return nil, err
		}
	}
	search := `$2 = '' OR lower(a.code) LIKE $2 OR lower(a.name) LIKE $2 OR lower(a.location) LIKE $2`
	if cl.Search != "" {
		search += ` OR ` + cl.Search
	}
	like := ""
	if q != "" {
		like = "%" + strings.ToLower(q) + "%"
	}
	order := `a.code`
	if cl.Order != "" {
		order = cl.Order + `, a.code`
	}
	args := append([]interface{}{org, like}, cl.Args...)
	rows, err := st.DB.QueryContext(ctx, `SELECT `+assetCols+` FROM cmms_assets a WHERE a.org_id = $1 AND (`+search+`)`+cl.Where+
		` ORDER BY `+order, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Asset{}
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, err
		}
		st.live(&a)
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAsset reads one asset.
func (st *Store) GetAsset(ctx context.Context, org, id int) (*Asset, error) {
	a, err := scanAsset(st.DB.QueryRowContext(ctx, `SELECT `+assetCols+` FROM cmms_assets a WHERE a.id = $1 AND a.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	st.live(&a)
	return &a, nil
}

// checkRefs checks what an asset points at is the organization's.
func (st *Store) checkRefs(ctx context.Context, org int, a *Asset) error {
	for _, c := range []struct {
		id    *int
		query string
		what  string
	}{
		{a.MachineID, `SELECT 1 FROM assets WHERE id = $1 AND org_id = $2`, "machine"},
		{a.EquipmentID, `SELECT 1 FROM fdd_equipment WHERE id = $1 AND org_id = $2`, "HVAC unit"},
		{a.ResourceID, `SELECT 1 FROM resources WHERE id = $1 AND org_id = $2`, "resource"},
		{a.RunHoursTagID, tagOfOrg, "run hours tag"},
		{a.CyclesTagID, tagOfOrg, "cycles tag"},
	} {
		if c.id == nil || *c.id <= 0 {
			continue
		}
		var one int
		if err := st.DB.QueryRowContext(ctx, c.query, *c.id, org).Scan(&one); err != nil {
			return invalid("%s %d is not one of this organization's", c.what, *c.id)
		}
	}
	return nil
}

const tagOfOrg = `SELECT 1 FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
	JOIN sites s ON s.id = a.site_id WHERE t.id = $1 AND s.org_id = $2`

// SaveAsset creates (id 0) or replaces an asset.
func (st *Store) SaveAsset(ctx context.Context, org, id int, a *Asset) (*Asset, error) {
	a.Code, a.Name = strings.TrimSpace(a.Code), strings.TrimSpace(a.Name)
	if a.Code == "" || len(a.Code) > 64 || a.Name == "" || len(a.Name) > 160 {
		return nil, invalid("an asset needs a code (1–64 characters) and a name (1–160)")
	}
	if a.Criticality == 0 {
		a.Criticality = 3
	}
	if a.Criticality < 1 || a.Criticality > 5 {
		return nil, invalid("criticality is 1 to 5")
	}
	var installed interface{}
	if a.InstalledOn != "" {
		if _, err := time.Parse("2006-01-02", a.InstalledOn); err != nil {
			return nil, invalid("installed_on is YYYY-MM-DD")
		}
		installed = a.InstalledOn
	}
	if err := st.checkRefs(ctx, org, a); err != nil {
		return nil, err
	}
	w := customfields.Write{Actor: actorOr(a.Actor), Creating: id == 0, Input: a.Custom}
	if id != 0 {
		cur, err := st.GetAsset(ctx, org, id)
		if err != nil {
			return nil, err
		}
		w.Current = cur.Custom
	}
	custom, err := st.Fields().Check(ctx, org, customfields.CMMSAsset, w)
	if err != nil {
		return nil, err
	}
	args := []interface{}{org, a.Code, a.Name, a.Kind, a.Location, nullInt(a.MachineID), nullInt(a.EquipmentID), nullInt(a.ResourceID),
		a.Manufacturer, a.Model, a.Serial, installed, a.Criticality, nullInt(a.RunHoursTagID), nullInt(a.CyclesTagID), a.Notes,
		customfields.Encode(custom)}
	if id == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO cmms_assets (org_id, code, name, kind, location, machine_id, equipment_id, resource_id,
			manufacturer, model, serial, installed_on, criticality, run_hours_tag_id, cycles_tag_id, notes, custom)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17) RETURNING id`, args...).Scan(&id)
	} else {
		var res sql.Result
		res, err = st.DB.ExecContext(ctx, `UPDATE cmms_assets SET code = $2, name = $3, kind = $4, location = $5, machine_id = $6,
			equipment_id = $7, resource_id = $8, manufacturer = $9, model = $10, serial = $11, installed_on = $12, criticality = $13,
			run_hours_tag_id = $14, cycles_tag_id = $15, notes = $16, custom = $17, updated_at = now() WHERE org_id = $1 AND id = $18`,
			append(args, id)...)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if pe, ok := err.(*pq.Error); ok && pe.Code == "23505" {
			return nil, invalid("an asset with code %q exists already", a.Code)
		}
		return nil, err
	}
	return st.GetAsset(ctx, org, id)
}

// DeleteAsset deletes an asset (its work orders stay, without it).
func (st *Store) DeleteAsset(ctx context.Context, org, id int) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM cmms_assets WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AssetFor finds the asset of an HVAC unit, a machine or a resource (the first
// that matches, in that order); nil when none.
func (st *Store) AssetFor(ctx context.Context, org int, equipmentID, machineID, resourceID *int) *int {
	for _, c := range []struct {
		id  *int
		col string
	}{{equipmentID, "equipment_id"}, {machineID, "machine_id"}, {resourceID, "resource_id"}} {
		if c.id == nil || *c.id <= 0 {
			continue
		}
		var id int
		if st.DB.QueryRowContext(ctx, `SELECT id FROM cmms_assets WHERE org_id = $1 AND `+c.col+` = $2 ORDER BY id LIMIT 1`, org, *c.id).Scan(&id) == nil {
			return &id
		}
	}
	return nil
}

// ---- parts ------------------------------------------------------------------

// Part is a spare part with its stock.
type Part struct {
	ID       int     `json:"id"`
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Unit     string  `json:"unit"`
	Stock    float64 `json:"stock"`
	MinStock float64 `json:"min_stock"`
	UnitCost float64 `json:"unit_cost"`
	Location string  `json:"location"`
	Low      bool    `json:"low"`
}

// ListParts lists the parts (low: only those at or under their minimum).
func (st *Store) ListParts(ctx context.Context, org int, low bool) ([]Part, error) {
	q := `SELECT id, code, name, unit, stock, min_stock, unit_cost, location FROM cmms_parts WHERE org_id = $1`
	if low {
		q += ` AND stock <= min_stock`
	}
	rows, err := st.DB.QueryContext(ctx, q+` ORDER BY code`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Part{}
	for rows.Next() {
		var p Part
		if err := rows.Scan(&p.ID, &p.Code, &p.Name, &p.Unit, &p.Stock, &p.MinStock, &p.UnitCost, &p.Location); err != nil {
			return nil, err
		}
		p.Low = p.Stock <= p.MinStock
		out = append(out, p)
	}
	return out, rows.Err()
}

// SavePart creates (id 0) or replaces a part.
func (st *Store) SavePart(ctx context.Context, org, id int, p *Part) (*Part, error) {
	p.Code, p.Name = strings.TrimSpace(p.Code), strings.TrimSpace(p.Name)
	if p.Code == "" || len(p.Code) > 64 || p.Name == "" || len(p.Name) > 160 {
		return nil, invalid("a part needs a code (1–64 characters) and a name (1–160)")
	}
	if p.Unit == "" {
		p.Unit = "pz"
	}
	for _, v := range []float64{p.MinStock, p.UnitCost} {
		if v < 0 || math.IsNaN(v) {
			return nil, invalid("min_stock and unit_cost are 0 or more")
		}
	}
	if math.IsNaN(p.Stock) || math.IsInf(p.Stock, 0) {
		return nil, invalid("stock is a number")
	}
	var err error
	if id == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO cmms_parts (org_id, code, name, unit, stock, min_stock, unit_cost, location)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`, org, p.Code, p.Name, p.Unit, p.Stock, p.MinStock, p.UnitCost, p.Location).Scan(&id)
	} else {
		var res sql.Result
		res, err = st.DB.ExecContext(ctx, `UPDATE cmms_parts SET code = $3, name = $4, unit = $5, stock = $6, min_stock = $7, unit_cost = $8,
			location = $9 WHERE id = $1 AND org_id = $2`, id, org, p.Code, p.Name, p.Unit, p.Stock, p.MinStock, p.UnitCost, p.Location)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		if pe, ok := err.(*pq.Error); ok && pe.Code == "23505" {
			return nil, invalid("a part with code %q exists already", p.Code)
		}
		return nil, err
	}
	p.ID = id
	p.Low = p.Stock <= p.MinStock
	return p, nil
}

// DeletePart deletes a part no work order used.
func (st *Store) DeletePart(ctx context.Context, org, id int) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM cmms_parts WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		if pe, ok := err.(*pq.Error); ok && pe.Code == "23503" {
			return &ConflictError{Msg: "the part was used by work orders: set its stock to zero instead"}
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AdjustStock adds (or, negative, takes) a quantity to a part's stock: a
// delivery, an inventory correction.
func (st *Store) AdjustStock(ctx context.Context, org, id int, delta float64) (*Part, error) {
	if delta == 0 || math.IsNaN(delta) || math.IsInf(delta, 0) {
		return nil, invalid("give the quantity to add or take")
	}
	var p Part
	err := st.DB.QueryRowContext(ctx, `UPDATE cmms_parts SET stock = stock + $3 WHERE id = $1 AND org_id = $2
		RETURNING id, code, name, unit, stock, min_stock, unit_cost, location`, id, org, delta).
		Scan(&p.ID, &p.Code, &p.Name, &p.Unit, &p.Stock, &p.MinStock, &p.UnitCost, &p.Location)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	p.Low = p.Stock <= p.MinStock
	return &p, err
}
