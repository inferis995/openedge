package scheduling

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Store reads and writes the scheduling tables, always within one
// organization.
type Store struct {
	DB *sql.DB
	// Published is called after a plan is published (the namespace
	// publishes the machines' orders again with their planned times).
	Published func(org int, planID int64)
}

// ErrNotFound: no such record in the organization.
var ErrNotFound = errors.New("not found")

// ValidationError is a request the store refuses (400).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...interface{}) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

// ConflictError is a state the store refuses (409), with the conflicts.
type ConflictError struct {
	Msg       string
	Conflicts []Conflict
}

func (e *ConflictError) Error() string { return e.Msg }

// Settings are an organization's scheduling settings.
type Settings struct {
	Holidays           reports.Holidays `json:"holidays"`
	FamilySource       string           `json:"family_source"` // item, none, custom:<key>
	SameFamilyNoSetup  bool             `json:"same_family_no_setup"`
	DefaultRule        Rule             `json:"default_rule"`
	DefaultDirection   Direction        `json:"default_direction"`
	HorizonDays        int              `json:"horizon_days"`
	FreezeHours        int              `json:"freeze_hours"`
	MaintenanceMinutes int              `json:"maintenance_minutes"`
	StopMinutes        int              `json:"stop_minutes"`
	DefaultOpMinutes   int              `json:"default_op_minutes"`
	LateToleranceMin   int              `json:"late_tolerance_min"`
	MaterialCheck      bool             `json:"material_check"`
	Planners           []int            `json:"planners"`
}

// DefaultSettings are an organization's settings before it changes any.
func DefaultSettings() Settings {
	return Settings{FamilySource: "item", SameFamilyNoSetup: true, DefaultRule: RuleEDD, DefaultDirection: Forward,
		HorizonDays: 60, MaintenanceMinutes: 120, StopMinutes: 30, DefaultOpMinutes: 60, LateToleranceMin: 15,
		MaterialCheck: true, Planners: []int{}}
}

// Settings reads the organization's settings (the defaults when none).
func (s *Store) Settings(ctx context.Context, org int) (Settings, error) {
	set := DefaultSettings()
	var hol []byte
	var planners pq.Int64Array
	var rule, dir string
	err := s.DB.QueryRowContext(ctx, `SELECT holidays, family_source, same_family_no_setup, default_rule, default_direction,
		horizon_days, freeze_hours, maintenance_minutes, stop_minutes, default_op_minutes, late_tolerance_min, material_check, planners
		FROM sched_settings WHERE org_id = $1`, org).Scan(&hol, &set.FamilySource, &set.SameFamilyNoSetup, &rule, &dir,
		&set.HorizonDays, &set.FreezeHours, &set.MaintenanceMinutes, &set.StopMinutes, &set.DefaultOpMinutes, &set.LateToleranceMin,
		&set.MaterialCheck, &planners)
	if errors.Is(err, sql.ErrNoRows) {
		return set, nil
	}
	if err != nil {
		return set, err
	}
	_ = json.Unmarshal(hol, &set.Holidays)
	set.DefaultRule, set.DefaultDirection, set.Planners = Rule(rule), Direction(dir), ints(planners)
	return set, nil
}

func checkDate(s, layout string) bool {
	_, err := time.Parse(layout, s)
	return err == nil
}

// SaveSettings checks and stores the settings.
//
//nolint:gocyclo // one check per setting
func (s *Store) SaveSettings(ctx context.Context, org int, in *Settings) (Settings, error) {
	set := *in
	switch {
	case !ValidRule(set.DefaultRule):
		return set, invalid("default_rule must be edd, priority or setup")
	case !ValidDirection(set.DefaultDirection):
		return set, invalid("default_direction must be forward or backward")
	case set.HorizonDays < 1 || set.HorizonDays > 365:
		return set, invalid("horizon_days must be between 1 and 365")
	case set.FreezeHours < 0 || set.FreezeHours > 720:
		return set, invalid("freeze_hours must be between 0 and 720")
	case set.MaintenanceMinutes < 0 || set.MaintenanceMinutes > 10080, set.StopMinutes < 0 || set.StopMinutes > 10080,
		set.DefaultOpMinutes < 0 || set.DefaultOpMinutes > 10080:
		return set, invalid("minutes must be between 0 and 10080")
	case set.LateToleranceMin < 0 || set.LateToleranceMin > 1440:
		return set, invalid("late_tolerance_min must be between 0 and 1440")
	}
	set.FamilySource = strings.TrimSpace(set.FamilySource)
	if set.FamilySource == "" {
		set.FamilySource = "item"
	}
	if set.FamilySource != "item" && set.FamilySource != "none" &&
		(!strings.HasPrefix(set.FamilySource, "custom:") || len(set.FamilySource) <= len("custom:")) {
		return set, invalid("family_source must be item, none or custom:<field key>")
	}
	for _, f := range set.Holidays.Fixed {
		if !checkDate("2000-"+f, "2006-01-02") {
			return set, invalid("holiday %q is not MM-DD", f)
		}
	}
	for _, d := range set.Holidays.Dates {
		if !checkDate(d, "2006-01-02") {
			return set, invalid("holiday %q is not YYYY-MM-DD", d)
		}
	}
	if set.Planners == nil {
		set.Planners = []int{}
	}
	// Planners are users of the organization.
	if len(set.Planners) > 0 {
		var n int
		if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE org_id = $1 AND id = ANY($2)`, org, pq.Array(set.Planners)).Scan(&n); err != nil {
			return set, err
		}
		if n != len(uniq(set.Planners)) {
			return set, invalid("planners must be users of the organization")
		}
		set.Planners = uniq(set.Planners)
	}
	hol, _ := json.Marshal(set.Holidays)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO sched_settings (org_id, holidays, family_source, same_family_no_setup, default_rule,
		default_direction, horizon_days, freeze_hours, maintenance_minutes, stop_minutes, default_op_minutes, late_tolerance_min,
		material_check, planners, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,NOW())
		ON CONFLICT (org_id) DO UPDATE SET holidays=$2, family_source=$3, same_family_no_setup=$4, default_rule=$5,
		default_direction=$6, horizon_days=$7, freeze_hours=$8, maintenance_minutes=$9, stop_minutes=$10, default_op_minutes=$11,
		late_tolerance_min=$12, material_check=$13, planners=$14, updated_at=NOW()`,
		org, hol, set.FamilySource, set.SameFamilyNoSetup, string(set.DefaultRule), string(set.DefaultDirection), set.HorizonDays,
		set.FreezeHours, set.MaintenanceMinutes, set.StopMinutes, set.DefaultOpMinutes, set.LateToleranceMin, set.MaterialCheck,
		pq.Array(set.Planners))
	return set, err
}

func uniq(a []int) []int {
	seen := map[int]bool{}
	out := make([]int, 0, len(a))
	for _, v := range a {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Ints(out)
	return out
}

// IsPlanner reports whether a user (not an administrator: they always
// plan) is one of the organization's planners.
func (s *Store) IsPlanner(ctx context.Context, org, userID int) bool {
	if userID <= 0 {
		return false
	}
	var ok bool
	_ = s.DB.QueryRowContext(ctx, `SELECT $2 = ANY(planners) FROM sched_settings WHERE org_id = $1`, org, userID).Scan(&ok)
	return ok
}

// ResourceInput is a machine's scheduling settings.
type ResourceInput struct {
	Calendar      string  `json:"calendar"`
	ShiftIDs      []int   `json:"shift_ids"`
	EfficiencyPct float64 `json:"efficiency_pct"`
	WorkCenter    string  `json:"work_center"`
	Active        *bool   `json:"active"`
	// Counters are the machine's (nil: as they are): what an operation the
	// plan moves there counts with.
	Counters *mes.MachineCounters `json:"counters"`
}

// SaveResource stores a machine's scheduling settings.
func (s *Store) SaveResource(ctx context.Context, org, asset int, in ResourceInput) error {
	if in.Calendar == "" {
		in.Calendar = "shifts"
	}
	if in.Calendar != "shifts" && in.Calendar != "24x7" {
		return invalid("calendar must be shifts or 24x7")
	}
	if in.EfficiencyPct == 0 {
		in.EfficiencyPct = 100
	}
	if in.EfficiencyPct < 1 || in.EfficiencyPct > 1000 {
		return invalid("efficiency_pct must be between 1 and 1000")
	}
	if len(in.WorkCenter) > 80 {
		return invalid("work_center is too long")
	}
	active := true
	if in.Active != nil {
		active = *in.Active
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM assets WHERE id = $1 AND org_id = $2`, asset, org).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	if in.ShiftIDs == nil {
		in.ShiftIDs = []int{}
	}
	if len(in.ShiftIDs) > 0 {
		var k int
		if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM shifts WHERE id = ANY($1) AND (org_id = $2 OR org_id IS NULL)`,
			pq.Array(in.ShiftIDs), org).Scan(&k); err != nil {
			return err
		}
		if k != len(uniq(in.ShiftIDs)) {
			return invalid("shift_ids must be shifts of the organization")
		}
	}
	if in.Counters != nil {
		if err := (&mes.Store{DB: s.DB}).SetMachineCounters(ctx, org, asset, *in.Counters); err != nil {
			if mes.IsValidation(err) {
				return invalid("%v", err)
			}
			return err
		}
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO sched_resources (asset_id, org_id, calendar, shift_ids, efficiency_pct, work_center, active, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,NOW()) ON CONFLICT (asset_id) DO UPDATE SET calendar=$3, shift_ids=$4, efficiency_pct=$5,
		work_center=$6, active=$7, updated_at=NOW()`, asset, org, in.Calendar, pq.Array(uniq(in.ShiftIDs)), in.EfficiencyPct,
		strings.TrimSpace(in.WorkCenter), active)
	return err
}

// MachineRow is a machine of the organization with its scheduling settings.
type MachineRow struct {
	ID            int     `json:"id"`
	Name          string  `json:"name"`
	Line          string  `json:"line"`
	Calendar      string  `json:"calendar"`
	ShiftIDs      []int   `json:"shift_ids"`
	EfficiencyPct float64 `json:"efficiency_pct"`
	WorkCenter    string  `json:"work_center"`
	Active        bool    `json:"active"`
	Configured    bool    `json:"configured"`
	// Counters of the machine, for the operations a plan moves there.
	Counters mes.MachineCounters `json:"counters"`
}

// Machines lists the organization's machines with their settings.
func (s *Store) Machines(ctx context.Context, org int) ([]MachineRow, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT a.id, a.name, COALESCE(a.line, ''), r.asset_id IS NOT NULL, COALESCE(r.calendar, 'shifts'),
		COALESCE(r.shift_ids, '{}'), COALESCE(r.efficiency_pct, 100), COALESCE(r.work_center, ''), COALESCE(r.active, TRUE)
		FROM assets a LEFT JOIN sched_resources r ON r.asset_id = a.id AND r.org_id = a.org_id
		WHERE a.org_id = $1 ORDER BY COALESCE(a.line, ''), a.name, a.id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	counters, err := (&mes.Store{DB: s.DB}).MachineCounters(ctx, org)
	if err != nil {
		return nil, err
	}
	out := []MachineRow{}
	for rows.Next() {
		var m MachineRow
		var sh pq.Int64Array
		if err := rows.Scan(&m.ID, &m.Name, &m.Line, &m.Configured, &m.Calendar, &sh, &m.EfficiencyPct, &m.WorkCenter, &m.Active); err != nil {
			return nil, err
		}
		m.ShiftIDs, m.Counters = ints(sh), counters[m.ID]
		out = append(out, m)
	}
	return out, rows.Err()
}

// MatrixEntry is a setup of a family change.
type MatrixEntry struct {
	ID         int     `json:"id"`
	AssetID    *int    `json:"asset_id"`
	FromFamily string  `json:"from_family"`
	ToFamily   string  `json:"to_family"`
	SetupS     float64 `json:"setup_s"`
}

// Matrix lists the organization's setup matrix.
func (s *Store) Matrix(ctx context.Context, org int) ([]MatrixEntry, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, asset_id, from_family, to_family, setup_s FROM sched_setup_matrix
		WHERE org_id = $1 ORDER BY COALESCE(asset_id, 0), from_family, to_family`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []MatrixEntry{}
	for rows.Next() {
		var e MatrixEntry
		var a sql.NullInt64
		if err := rows.Scan(&e.ID, &a, &e.FromFamily, &e.ToFamily, &e.SetupS); err != nil {
			return nil, err
		}
		if a.Valid {
			v := int(a.Int64)
			e.AssetID = &v
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ReplaceMatrix replaces the whole setup matrix.
func (s *Store) ReplaceMatrix(ctx context.Context, org int, list []MatrixEntry) error {
	if len(list) > 10000 {
		return invalid("at most 10000 entries")
	}
	assets := map[int]bool{}
	for i := range list {
		e := &list[i]
		e.FromFamily, e.ToFamily = strings.TrimSpace(e.FromFamily), strings.TrimSpace(e.ToFamily)
		if e.FromFamily == "" || e.ToFamily == "" || len(e.FromFamily) > 120 || len(e.ToFamily) > 120 {
			return invalid("entry %d: from_family and to_family are required (\"*\" for any)", i+1)
		}
		if e.SetupS < 0 || e.SetupS > 7*86400 {
			return invalid("entry %d: setup_s must be between 0 and 604800", i+1)
		}
		if e.AssetID != nil {
			assets[*e.AssetID] = true
		}
	}
	if err := s.checkAssets(ctx, org, assets); err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM sched_setup_matrix WHERE org_id = $1`, org); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i, e := range list {
		a := 0
		if e.AssetID != nil {
			a = *e.AssetID
		}
		k := mkey(a, e.FromFamily, e.ToFamily)
		if seen[k] {
			return invalid("entry %d: the same change twice", i+1)
		}
		seen[k] = true
		if _, err := tx.ExecContext(ctx, `INSERT INTO sched_setup_matrix (org_id, asset_id, from_family, to_family, setup_s)
			VALUES ($1,$2,$3,$4,$5)`, org, e.AssetID, e.FromFamily, e.ToFamily, e.SetupS); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) checkAssets(ctx context.Context, org int, set map[int]bool) error {
	if len(set) == 0 {
		return nil
	}
	ids := make([]int, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM assets WHERE org_id = $1 AND id = ANY($2)`, org, pq.Array(ids)).Scan(&n); err != nil {
		return err
	}
	if n != len(ids) {
		return invalid("machines must be machines of the organization")
	}
	return nil
}

// Block is a stretch a machine (or the plant) is not available.
type Block struct {
	ID        int       `json:"id"`
	AssetID   *int      `json:"asset_id"`
	StartAt   time.Time `json:"start_at"`
	EndAt     time.Time `json:"end_at"`
	Title     string    `json:"title"`
	Kind      string    `json:"kind"`
	CreatedBy string    `json:"created_by"`
}

// Blocks lists the blocks that end after from.
func (s *Store) Blocks(ctx context.Context, org int, from time.Time) ([]Block, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, asset_id, start_at, end_at, title, kind, created_by FROM sched_blocks
		WHERE org_id = $1 AND end_at > $2 ORDER BY start_at, id`, org, from)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Block{}
	for rows.Next() {
		var b Block
		var a sql.NullInt64
		if err := rows.Scan(&b.ID, &a, &b.StartAt, &b.EndAt, &b.Title, &b.Kind, &b.CreatedBy); err != nil {
			return nil, err
		}
		if a.Valid {
			v := int(a.Int64)
			b.AssetID = &v
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// AddBlock stores a block.
func (s *Store) AddBlock(ctx context.Context, org int, in *Block, by string) (Block, error) {
	b := *in
	b.Title = strings.TrimSpace(b.Title)
	if b.Kind == "" {
		b.Kind = "maintenance"
	}
	switch {
	case b.Kind != "maintenance" && b.Kind != "other":
		return b, invalid("kind must be maintenance or other")
	case b.StartAt.IsZero() || !b.EndAt.After(b.StartAt):
		return b, invalid("end_at must be after start_at")
	case b.EndAt.Sub(b.StartAt) > 366*24*time.Hour:
		return b, invalid("a block lasts at most a year")
	case len(b.Title) > 200:
		return b, invalid("title is too long")
	}
	if b.AssetID != nil {
		if err := s.checkAssets(ctx, org, map[int]bool{*b.AssetID: true}); err != nil {
			return b, err
		}
	}
	b.CreatedBy = by
	err := s.DB.QueryRowContext(ctx, `INSERT INTO sched_blocks (org_id, asset_id, start_at, end_at, title, kind, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, org, b.AssetID, b.StartAt, b.EndAt, b.Title, b.Kind, by).Scan(&b.ID)
	return b, err
}

// DeleteBlock removes a block.
func (s *Store) DeleteBlock(ctx context.Context, org, id int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM sched_blocks WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// OrderTerms are an order's scheduling terms.
type OrderTerms struct {
	Priority  *int       `json:"priority"`
	DueAt     *time.Time `json:"due_at"`
	ReleaseAt *time.Time `json:"release_at"`
	// ClearDue / ClearRelease remove the date.
	ClearDue     bool `json:"clear_due"`
	ClearRelease bool `json:"clear_release"`
}

// SetOrderTerms changes an order's priority, due and release dates.
func (s *Store) SetOrderTerms(ctx context.Context, org int, order int64, in OrderTerms) error {
	if in.Priority != nil && (*in.Priority < 1 || *in.Priority > 9) {
		return invalid("priority must be between 1 (highest) and 9 (lowest)")
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE production_orders SET
		priority = COALESCE($3, priority),
		due_at = CASE WHEN $5 THEN NULL ELSE COALESCE($4, due_at) END,
		release_at = CASE WHEN $7 THEN NULL ELSE COALESCE($6, release_at) END,
		updated_at = NOW()
		WHERE id = $1 AND org_id = $2`, order, org, in.Priority, in.DueAt, in.ClearDue, in.ReleaseAt, in.ClearRelease)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// OperationTerms are an operation's scheduling terms.
type OperationTerms struct {
	AltAssetIDs *[]int   `json:"alt_asset_ids"`
	TransferS   *float64 `json:"transfer_s"`
}

// SetOperationTerms changes an operation's alternative machines and transfer time.
func (s *Store) SetOperationTerms(ctx context.Context, org int, op int64, in OperationTerms) error {
	if in.TransferS != nil && (*in.TransferS < 0 || *in.TransferS > 30*86400) {
		return invalid("transfer_s must be between 0 and 2592000")
	}
	var alts interface{}
	if in.AltAssetIDs != nil {
		set := map[int]bool{}
		for _, a := range *in.AltAssetIDs {
			set[a] = true
		}
		if err := s.checkAssets(ctx, org, set); err != nil {
			return err
		}
		alts = pq.Array(uniq(*in.AltAssetIDs))
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE production_order_operations SET
		alt_asset_ids = COALESCE($3::int[], alt_asset_ids), transfer_s = COALESCE($4, transfer_s), updated_at = NOW()
		WHERE id = $1 AND org_id = $2`, op, org, alts, in.TransferS)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Material is what an order needs of an item.
type Material struct {
	Item     string  `json:"item"`
	Quantity float64 `json:"quantity"`
	UOM      string  `json:"uom"`
}

// Materials lists an order's materials.
func (s *Store) Materials(ctx context.Context, org int, order int64) ([]Material, error) {
	if err := s.orderExists(ctx, org, order); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT item, quantity, uom FROM sched_order_materials WHERE org_id = $1 AND order_id = $2 ORDER BY item`, org, order)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Material{}
	for rows.Next() {
		var m Material
		if err := rows.Scan(&m.Item, &m.Quantity, &m.UOM); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) orderExists(ctx context.Context, org int, order int64) error {
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM production_orders WHERE id = $1 AND org_id = $2`, order, org).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetMaterials replaces an order's materials.
func (s *Store) SetMaterials(ctx context.Context, org int, order int64, list []Material) error {
	if err := s.orderExists(ctx, org, order); err != nil {
		return err
	}
	if len(list) > 500 {
		return invalid("at most 500 materials")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM sched_order_materials WHERE order_id = $1 AND org_id = $2`, order, org); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i, m := range list {
		m.Item = strings.TrimSpace(m.Item)
		if m.Item == "" || len(m.Item) > 120 || m.Quantity <= 0 {
			return invalid("material %d: item and a positive quantity are required", i+1)
		}
		if seen[m.Item] {
			return invalid("material %d: %s twice", i+1, m.Item)
		}
		seen[m.Item] = true
		if _, err := tx.ExecContext(ctx, `INSERT INTO sched_order_materials (org_id, order_id, item, quantity, uom) VALUES ($1,$2,$3,$4,$5)`,
			org, order, m.Item, m.Quantity, strings.TrimSpace(m.UOM)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// materialWarnings checks, in the order the plan starts the orders, the
// materials they need against the lots on hand (available or released,
// not expired, less what was consumed): a warning for each order that
// would run short. What an order took already is no longer needed.
//
//nolint:gocyclo // read, allocate in start order, warn
func (s *Store) materialWarnings(ctx context.Context, m *Model, asg []Assignment) []Conflict {
	if !m.Settings.MaterialCheck {
		return nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT order_id, item, quantity, uom FROM sched_order_materials WHERE org_id = $1`, m.Org)
	if err != nil {
		return nil
	}
	need := map[int64][]Material{}
	items := map[string]bool{}
	for rows.Next() {
		var o int64
		var x Material
		if rows.Scan(&o, &x.Item, &x.Quantity, &x.UOM) == nil {
			if _, ok := m.Orders[o]; ok {
				need[o] = append(need[o], x)
				items[x.Item] = true
			}
		}
	}
	_ = rows.Close()
	if len(need) == 0 {
		return nil
	}
	list := make([]string, 0, len(items))
	for it := range items {
		list = append(list, it)
	}
	taken := s.materialsTaken(ctx, m.Org, list)
	onHand := map[string]float64{}
	rows, err = s.DB.QueryContext(ctx, `
		SELECT l.item, SUM(GREATEST(l.quantity - COALESCE((SELECT SUM(k.quantity) FROM lot_links k
			WHERE k.lot_id = l.id AND k.kind = 'consumed'), 0), 0))
		FROM lots l WHERE l.org_id = $1 AND l.item = ANY($2) AND l.status IN ('available','released')
		  AND (l.expiry_date IS NULL OR l.expiry_date >= $3::date) GROUP BY l.item`, m.Org, pq.Array(list), m.Problem.Now.Format("2006-01-02"))
	if err == nil {
		for rows.Next() {
			var it string
			var q float64
			if rows.Scan(&it, &q) == nil {
				onHand[it] = q
			}
		}
		_ = rows.Close()
	}
	start := map[int64]time.Time{}
	for _, a := range asg {
		if oi := m.Ops[a.Key]; oi != nil {
			if t, ok := start[oi.OrderID]; !ok || a.Start.Before(t) {
				start[oi.OrderID] = a.Start
			}
		}
	}
	ids := make([]int64, 0, len(need))
	for o := range need {
		ids = append(ids, o)
	}
	sort.Slice(ids, func(a, b int) bool {
		ta, okA := start[ids[a]]
		tb, okB := start[ids[b]]
		if okA != okB {
			return okA
		}
		if !ta.Equal(tb) {
			return ta.Before(tb)
		}
		return ids[a] < ids[b]
	})
	var out []Conflict
	for _, o := range ids {
		for _, x := range need[o] {
			if x.Quantity -= taken[takenKey{o, x.Item}]; x.Quantity <= 1e-9 {
				continue
			}
			left := onHand[x.Item]
			if left+1e-9 < x.Quantity {
				code := ""
				if oi := m.Orders[o]; oi != nil {
					code = oi.Code
				}
				out = append(out, Conflict{Kind: "material", Severity: SevWarning, OrderID: o,
					Message: fmt.Sprintf("order %s needs %g %s of %s, %g on hand when it starts", code, x.Quantity, x.UOM, x.Item, maxF(left, 0))})
			}
			onHand[x.Item] = left - x.Quantity
		}
	}
	return out
}

type takenKey struct {
	order int64
	item  string
}

// materialsTaken is what each order consumed of the items.
func (s *Store) materialsTaken(ctx context.Context, org int, items []string) map[takenKey]float64 {
	out := map[takenKey]float64{}
	rows, err := s.DB.QueryContext(ctx, `SELECT k.order_id, l.item, SUM(k.quantity) FROM lot_links k JOIN lots l ON l.id = k.lot_id
		WHERE k.org_id = $1 AND k.kind = 'consumed' AND l.item = ANY($2) GROUP BY k.order_id, l.item`, org, pq.Array(items))
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k takenKey
		var q float64
		if rows.Scan(&k.order, &k.item, &q) == nil {
			out[k] = q
		}
	}
	return out
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
