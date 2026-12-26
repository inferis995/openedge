package scheduling

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/intervals"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
	"github.com/ralph/industrial-edge-middleware/internal/shifts"
)

// Band is a stretch of a machine's time drawn on the Gantt: off shift, a
// holiday, maintenance, a block, a CMMS work order, an open stop.
type Band struct {
	From  time.Time `json:"from"`
	To    time.Time `json:"to"`
	Kind  string    `json:"kind"` // holiday, maintenance, block, cmms, downtime
	Title string    `json:"title,omitempty"`
	ID    int64     `json:"id,omitempty"`
}

// ResourceInfo is a machine of the plan.
type ResourceInfo struct {
	ID         int     `json:"id"`
	Name       string  `json:"name"`
	Line       string  `json:"line"`
	WorkCenter string  `json:"work_center"`
	Calendar   string  `json:"calendar"` // shifts, 24x7
	ShiftIDs   []int   `json:"shift_ids"`
	Efficiency float64 `json:"efficiency_pct"`
	Active     bool    `json:"active"`
	Configured bool    `json:"configured"`
	// Working are the machine's working spans in the plan's window.
	Working []intervals.Span `json:"working"`
	Bands   []Band           `json:"bands"`
	// Stopped is when the machine's open stop began (downtime).
	Stopped *time.Time `json:"stopped_since,omitempty"`
}

// OrderInfo is an order of the plan.
type OrderInfo struct {
	ID       int64                  `json:"id"`
	Code     string                 `json:"code"`
	Item     string                 `json:"item"`
	Status   string                 `json:"status"`
	Family   string                 `json:"family"`
	Quantity float64                `json:"quantity"`
	Good     float64                `json:"good"`
	UOM      string                 `json:"uom"`
	Priority int                    `json:"priority"`
	Due      *time.Time             `json:"due_at,omitempty"`
	Release  *time.Time             `json:"release_at,omitempty"`
	AssetID  *int                   `json:"asset_id,omitempty"`
	Custom   map[string]interface{} `json:"custom"`
	Routing  bool                   `json:"routing"`
}

// OpInfo is an operation of the plan as the MES knows it.
type OpInfo struct {
	Key          string     `json:"key"`
	OrderID      int64      `json:"order_id"`
	OperationID  int64      `json:"operation_id,omitempty"`
	Name         string     `json:"name"`
	Seq          int        `json:"seq"`
	Stage        int        `json:"stage"`
	WorkCenter   string     `json:"work_center"`
	Status       string     `json:"status"`
	Quantity     float64    `json:"quantity"`
	Good         float64    `json:"good"`
	Progress     float64    `json:"progress"`
	AssetID      *int       `json:"asset_id,omitempty"`
	AltAssetIDs  []int      `json:"alt_asset_ids"`
	Candidates   []int      `json:"candidates"`
	SetupS       float64    `json:"setup_s"`
	RunS         float64    `json:"run_s"` // the work left, at the standard
	TransferS    float64    `json:"transfer_s"`
	NoStandard   bool       `json:"no_standard,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	CompletedAt  *time.Time `json:"completed_at,omitempty"`
	PlannedStart *time.Time `json:"planned_start,omitempty"`
	PlannedEnd   *time.Time `json:"planned_end,omitempty"`
	Family       string     `json:"family"`
}

// Model is a scheduling problem loaded from the database with what the
// pages show around it.
type Model struct {
	Org       int
	Settings  Settings
	Problem   *Problem
	From, To  time.Time
	Resources []ResourceInfo
	Orders    map[int64]*OrderInfo
	Ops       map[string]*OpInfo
	// Warnings found while loading: operations without a standard time or
	// a machine.
	Warnings []Conflict
	resIdx   map[int]int
}

// BuildOptions say how to build the problem.
type BuildOptions struct {
	Now       time.Time
	Rule      Rule
	Direction Direction
	// Keep are the placements of pinned operations (by key) to keep.
	Keep map[string]Placement
}

// OpKey is the key of a routing's operation; OrderKey that of an order
// without a routing (it is its own single operation).
func OpKey(operationID int64) string { return "op:" + strconv.FormatInt(operationID, 10) }

// OrderKey is the key of an order without a routing.
func OrderKey(orderID int64) string { return "ord:" + strconv.FormatInt(orderID, 10) }

type matrixMap map[string]float64

func mkey(r int, from, to string) string { return fmt.Sprintf("%d\x00%s\x00%s", r, from, to) }

func (m matrixMap) Lookup(r int, from, to string) (float64, bool) {
	for _, k := range []string{mkey(r, from, to), mkey(r, "*", to), mkey(r, from, "*")} {
		if v, ok := m[k]; ok {
			return v, true
		}
	}
	return 0, false
}

func tptr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

// familyOf is an order's setup family by the organization's setting.
func familyOf(source, item string, custom map[string]interface{}) string {
	switch {
	case source == "none":
		return ""
	case strings.HasPrefix(source, "custom:"):
		v, ok := custom[strings.TrimPrefix(source, "custom:")]
		if !ok || v == nil {
			return ""
		}
		if s, ok := v.(string); ok {
			return s
		}
		b, _ := json.Marshal(v)
		return string(b)
	default:
		return item
	}
}

// mach is a machine of the organization as loaded.
type mach struct {
	info   ResourceInfo
	siteID int
}

// ordRow is an open order as loaded.
type ordRow struct {
	info    OrderInfo
	cycle   float64
	started sql.NullTime
}

// builder carries what Build loads from one step to the next.
type builder struct {
	s          *Store
	m          *Model
	machines   map[int]*mach
	byName     map[string][]int
	workCenter map[string][]int
	used       map[int]bool
	orders     []*ordRow
	hasRouting map[int64]bool
	defaultRun float64
}

func (b *builder) usable(id int) bool {
	x := b.machines[id]
	return x != nil && x.info.Active
}

// Build loads the organization's open orders and machines into a problem.
func (s *Store) Build(ctx context.Context, org int, opt BuildOptions) (*Model, error) {
	set, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	now := opt.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC().Truncate(time.Second)
	m := &Model{Org: org, Settings: set, From: now.Add(-24 * time.Hour), To: now.AddDate(0, 0, set.HorizonDays),
		Orders: map[int64]*OrderInfo{}, Ops: map[string]*OpInfo{}, resIdx: map[int]int{}}
	rule, dir := opt.Rule, opt.Direction
	if !ValidRule(rule) {
		rule = set.DefaultRule
	}
	if !ValidDirection(dir) {
		dir = set.DefaultDirection
	}
	m.Problem = &Problem{Now: now, Rule: rule, Direction: dir, SameFamilyNoSetup: set.SameFamilyNoSetup}
	b := &builder{s: s, m: m, used: map[int]bool{}, hasRouting: map[int64]bool{}, defaultRun: float64(set.DefaultOpMinutes) * 60}
	for _, step := range []func(context.Context) error{b.loadMachines, b.loadOrders, b.loadOperations} {
		if err = step(ctx); err != nil {
			return nil, err
		}
	}
	b.ordersWithoutRouting()
	b.placeResources()
	if err = s.calendars(ctx, m, func(id int) int { return b.machines[id].siteID }); err != nil {
		return nil, err
	}
	b.problemOps(opt.Keep)
	if err = s.loadMatrix(ctx, m); err != nil {
		return nil, err
	}
	if err = s.initialFamilies(ctx, m); err != nil {
		return nil, err
	}
	return m, nil
}

// loadMachines reads every machine of the organization, with its
// scheduling settings when it has some.
func (b *builder) loadMachines(ctx context.Context) error {
	b.machines, b.byName, b.workCenter = map[int]*mach{}, map[string][]int{}, map[string][]int{}
	rows, err := b.s.DB.QueryContext(ctx, `
		SELECT a.id, a.name, COALESCE(a.line, ''), COALESCE(ar.site_id, 0),
		       r.asset_id IS NOT NULL, COALESCE(r.calendar, 'shifts'), COALESCE(r.shift_ids, '{}'),
		       COALESCE(r.efficiency_pct, 100), COALESCE(r.work_center, ''), COALESCE(r.active, TRUE)
		FROM assets a
		LEFT JOIN areas ar ON ar.id = a.area_id
		LEFT JOIN sched_resources r ON r.asset_id = a.id AND r.org_id = a.org_id
		WHERE a.org_id = $1 ORDER BY a.name, a.id`, b.m.Org)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var x mach
		var shiftIDs pq.Int64Array
		if err = rows.Scan(&x.info.ID, &x.info.Name, &x.info.Line, &x.siteID, &x.info.Configured, &x.info.Calendar,
			&shiftIDs, &x.info.Efficiency, &x.info.WorkCenter, &x.info.Active); err != nil {
			return err
		}
		x.info.ShiftIDs = ints(shiftIDs)
		b.machines[x.info.ID] = &x
		name := strings.ToLower(x.info.Name)
		b.byName[name] = append(b.byName[name], x.info.ID)
		if wc := strings.ToLower(strings.TrimSpace(x.info.WorkCenter)); wc != "" && x.info.Active {
			b.workCenter[wc] = append(b.workCenter[wc], x.info.ID)
		}
		if x.info.Configured && x.info.Active {
			b.used[x.info.ID] = true
		}
	}
	return rows.Err()
}

// loadOrders reads the open orders: the jobs of the problem.
func (b *builder) loadOrders(ctx context.Context) error {
	set := b.m.Settings
	rows, err := b.s.DB.QueryContext(ctx, `
		SELECT id, code, item, quantity, good_qty, uom, asset_id, ideal_cycle_s, status, priority,
		       -- The ERP's planned end is the due date of an order no plan
		       -- was published with yet (publishing keeps it in due_at).
		       CASE WHEN due_at IS NULL AND NOT EXISTS (SELECT 1 FROM sched_plan_ops p JOIN sched_plans s
		            ON s.id = p.plan_id AND s.status <> 'draft' WHERE p.order_id = o.id) THEN planned_end ELSE due_at END,
		       release_at, started_at, custom
		FROM production_orders o
		WHERE org_id = $1 AND status IN ('planned','released','running','paused')
		ORDER BY id`, b.m.Org)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var o ordRow
		var asset sql.NullInt64
		var due, rel sql.NullTime
		var custom []byte
		if err = rows.Scan(&o.info.ID, &o.info.Code, &o.info.Item, &o.info.Quantity, &o.info.Good, &o.info.UOM, &asset,
			&o.cycle, &o.info.Status, &o.info.Priority, &due, &rel, &o.started, &custom); err != nil {
			return err
		}
		if asset.Valid {
			a := int(asset.Int64)
			o.info.AssetID = &a
		}
		o.info.Due, o.info.Release = tptr(due), tptr(rel)
		o.info.Custom = map[string]interface{}{}
		_ = json.Unmarshal(custom, &o.info.Custom)
		o.info.Family = familyOf(set.FamilySource, o.info.Item, o.info.Custom)
		b.orders = append(b.orders, &o)
		info := o.info
		b.m.Orders[info.ID] = &info
		j := Job{ID: info.ID, Code: info.Code, Priority: info.Priority, Family: info.Family}
		if info.Due != nil {
			j.Due = *info.Due
		}
		if info.Release != nil {
			j.Release = *info.Release
		}
		b.m.Problem.Jobs = append(b.m.Problem.Jobs, j)
	}
	return rows.Err()
}

// loadOperations reads the operations of the orders' routings.
func (b *builder) loadOperations(ctx context.Context) error {
	if len(b.orders) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(b.orders))
	for _, o := range b.orders {
		ids = append(ids, o.info.ID)
	}
	rows, err := b.s.DB.QueryContext(ctx, `
		SELECT id, order_id, seq, stage, name, work_center, asset_id, setup_time_s, run_time_s, quantity, status,
		       good_qty, started_at, completed_at, alt_asset_ids, transfer_s, planned_start, planned_end
		FROM production_order_operations
		WHERE org_id = $1 AND order_id = ANY($2)
		ORDER BY order_id, position`, b.m.Org, pq.Array(ids))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var oi OpInfo
		var asset sql.NullInt64
		var started, completed, ps, pe sql.NullTime
		var alts pq.Int64Array
		var setup, run float64
		if err = rows.Scan(&oi.OperationID, &oi.OrderID, &oi.Seq, &oi.Stage, &oi.Name, &oi.WorkCenter, &asset, &setup, &run,
			&oi.Quantity, &oi.Status, &oi.Good, &started, &completed, &alts, &oi.TransferS, &ps, &pe); err != nil {
			return err
		}
		if asset.Valid {
			a := int(asset.Int64)
			oi.AssetID = &a
		}
		oi.AltAssetIDs = ints(alts)
		oi.StartedAt, oi.CompletedAt, oi.PlannedStart, oi.PlannedEnd = tptr(started), tptr(completed), tptr(ps), tptr(pe)
		b.addOperation(&oi, setup, run)
	}
	return rows.Err()
}

// addOperation completes an operation of a routing: its quantity, the
// work left, its family and its candidate machines.
func (b *builder) addOperation(oi *OpInfo, setup, run float64) {
	b.hasRouting[oi.OrderID] = true
	ord := b.m.Orders[oi.OrderID]
	if oi.Quantity <= 0 && ord != nil {
		oi.Quantity = ord.Quantity
	}
	oi.Key = OpKey(oi.OperationID)
	oi.SetupS = setup
	oi.RunS = run * math.Max(0, oi.Quantity-oi.Good)
	if run <= 0 && setup <= 0 {
		oi.RunS, oi.NoStandard = b.defaultRun, true
	}
	if oi.Quantity > 0 {
		oi.Progress = round1(100 * oi.Good / oi.Quantity)
	}
	if ord != nil {
		oi.Family = ord.Family
	}
	// Candidates: its machine, its alternatives, the machines of its work
	// center (or named after it).
	oi.Candidates = []int{}
	seen := map[int]bool{}
	add := func(id int) {
		if !seen[id] && b.usable(id) {
			seen[id] = true
			oi.Candidates = append(oi.Candidates, id)
			b.used[id] = true
		}
	}
	if oi.AssetID != nil {
		add(*oi.AssetID)
	}
	for _, a := range oi.AltAssetIDs {
		add(a)
	}
	if wc := strings.ToLower(strings.TrimSpace(oi.WorkCenter)); wc != "" {
		for _, id := range b.workCenter[wc] {
			add(id)
		}
		for _, id := range b.byName[wc] {
			add(id)
		}
	}
	b.m.Ops[oi.Key] = oi
}

// ordersWithoutRouting makes each order without a routing one operation
// on its machine.
func (b *builder) ordersWithoutRouting() {
	for _, o := range b.orders {
		if b.hasRouting[o.info.ID] {
			b.m.Orders[o.info.ID].Routing = true
			continue
		}
		oi := OpInfo{Key: OrderKey(o.info.ID), OrderID: o.info.ID, Name: o.info.Item, Seq: 10, Stage: 10, Quantity: o.info.Quantity,
			Good: o.info.Good, AssetID: o.info.AssetID, AltAssetIDs: []int{}, Candidates: []int{}, Family: o.info.Family}
		switch o.info.Status {
		case "running", "paused":
			oi.Status = o.info.Status
			oi.StartedAt = tptr(o.started)
		case "released":
			oi.Status = "ready"
		default:
			oi.Status = "pending"
		}
		oi.RunS = o.cycle * math.Max(0, o.info.Quantity-o.info.Good)
		if o.cycle <= 0 {
			oi.RunS, oi.NoStandard = b.defaultRun, true
		}
		if o.info.Quantity > 0 {
			oi.Progress = round1(100 * o.info.Good / o.info.Quantity)
		}
		if o.info.AssetID != nil && b.usable(*o.info.AssetID) {
			oi.Candidates = []int{*o.info.AssetID}
			b.used[*o.info.AssetID] = true
		}
		b.m.Ops[oi.Key] = &oi
	}
}

// placeResources lists the machines of the plan: configured, candidates,
// or running something (even one left out of planning), by line and name.
func (b *builder) placeResources() {
	for _, oi := range b.m.Ops {
		if (oi.Status == "running" || oi.Status == "paused") && oi.AssetID != nil && b.machines[*oi.AssetID] != nil {
			b.used[*oi.AssetID] = true
		}
	}
	ids := make([]int, 0, len(b.used))
	for id := range b.used {
		if b.machines[id] != nil {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		x, y := &b.machines[ids[i]].info, &b.machines[ids[j]].info
		if x.Line != y.Line {
			return x.Line < y.Line
		}
		if x.Name != y.Name {
			return x.Name < y.Name
		}
		return x.ID < y.ID
	})
	for _, id := range ids {
		b.m.resIdx[id] = len(b.m.Resources)
		b.m.Resources = append(b.m.Resources, b.machines[id].info)
	}
}

// problemOps turns the operations into the scheduler's: completed ones
// done, running ones locked on their machine, the pinned kept.
func (b *builder) problemOps(keep map[string]Placement) {
	m := b.m
	keys := make([]string, 0, len(m.Ops))
	for k := range m.Ops {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		oi := m.Ops[k]
		op := Op{Key: oi.Key, JobID: oi.OrderID, OperationID: oi.OperationID, Stage: oi.Stage, Seq: oi.Seq, Name: oi.Name,
			Resources: oi.Candidates, SetupS: oi.SetupS, RunS: oi.RunS, TransferS: oi.TransferS}
		switch oi.Status {
		case "completed":
			op.Done = true
			if oi.CompletedAt != nil {
				op.DoneAt = *oi.CompletedAt
			}
		case "running", "paused":
			if _, ok := m.resIdx[derefInt(oi.AssetID)]; ok && oi.AssetID != nil {
				op.Locked = true
				op.Fixed = Placement{Resource: *oi.AssetID, Start: m.Problem.Now}
				if oi.StartedAt != nil {
					op.Fixed.Start = *oi.StartedAt
				}
			}
		}
		if pl, ok := keep[oi.Key]; ok && !op.Locked && !op.Done && usableIn(m, pl.Resource) && slices.Contains(oi.Candidates, pl.Resource) {
			op.Pinned, op.Fixed = true, pl
		}
		if oi.NoStandard && !op.Done {
			m.Warnings = append(m.Warnings, Conflict{Kind: "standard", Severity: SevWarning, Keys: []string{oi.Key}, OrderID: oi.OrderID,
				Message: fmt.Sprintf("%s has no standard time: planned with the default (%d min)", oi.Key, m.Settings.DefaultOpMinutes)})
		}
		m.Problem.Ops = append(m.Problem.Ops, op)
	}
}

// loadMatrix reads the organization's setup matrix.
func (s *Store) loadMatrix(ctx context.Context, m *Model) error {
	rows, err := s.DB.QueryContext(ctx, `SELECT COALESCE(asset_id, 0), from_family, to_family, setup_s FROM sched_setup_matrix WHERE org_id = $1`, m.Org)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	mx := matrixMap{}
	for rows.Next() {
		var r int
		var f, t string
		var v float64
		if err = rows.Scan(&r, &f, &t, &v); err != nil {
			return err
		}
		mx[mkey(r, f, t)] = v
	}
	if len(mx) > 0 {
		m.Problem.Matrix = mx
	}
	return rows.Err()
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func usableIn(m *Model, id int) bool {
	i, ok := m.resIdx[id]
	return ok && m.Resources[i].Active
}

func ints(a pq.Int64Array) []int {
	out := make([]int, 0, len(a))
	for _, v := range a {
		out = append(out, int(v))
	}
	return out
}

// calendars works out each machine's working time over the window: its
// shifts (on the clock of its site), less the holidays, the maintenance
// windows, the planner's blocks, the CMMS work orders due and the open
// stops; and the bands the Gantt draws.
//
//nolint:gocyclo // one source of unavailable time per block
func (s *Store) calendars(ctx context.Context, m *Model, siteOf func(int) int) error {
	org, from, to, now := m.Org, m.From, m.To, m.Problem.Now
	set := m.Settings
	zones := orgzone.Load(ctx, s.DB, org)
	var shiftList []shifts.Shift
	if modules.Enabled(ctx, s.DB, org, modules.Shifts) {
		list, err := shifts.Load(ctx, s.DB, shifts.Scope{OrgID: org})
		if err != nil {
			return err
		}
		shiftList = list
	}
	// Bands that apply to every machine, and to some.
	var common []Band
	perMachine := map[int][]Band{}
	if modules.Enabled(ctx, s.DB, org, modules.Maintenance) {
		rows, err := s.DB.QueryContext(ctx, `SELECT id, title, start_at, end_at FROM maintenance_windows
			WHERE (org_id = $1 OR org_id IS NULL) AND end_at > $2 AND start_at < $3 ORDER BY start_at`, org, from, to)
		if err != nil {
			return err
		}
		for rows.Next() {
			var b Band
			if rows.Scan(&b.ID, &b.Title, &b.From, &b.To) == nil {
				b.Kind = "maintenance"
				common = append(common, b)
			}
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, asset_id, title, kind, start_at, end_at FROM sched_blocks
		WHERE org_id = $1 AND end_at > $2 AND start_at < $3 ORDER BY start_at, id`, org, from, to)
	if err != nil {
		return err
	}
	for rows.Next() {
		var b Band
		var asset sql.NullInt64
		var kind string
		if rows.Scan(&b.ID, &asset, &b.Title, &kind, &b.From, &b.To) != nil {
			continue
		}
		b.Kind = "block"
		if kind == "maintenance" {
			b.Kind = "block_maintenance"
		}
		if asset.Valid {
			perMachine[int(asset.Int64)] = append(perMachine[int(asset.Int64)], b)
		} else {
			common = append(common, b)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_ = rows.Close()
	// CMMS work orders on a machine, due within the window: the machine is
	// kept for them before they are due; one in progress holds it now.
	if set.MaintenanceMinutes > 0 && modules.Enabled(ctx, s.DB, org, modules.CMMS) {
		d := time.Duration(set.MaintenanceMinutes) * time.Minute
		rows, err := s.DB.QueryContext(ctx, `
			SELECT w.id, ca.machine_id, w.number || ' ' || w.title, w.status, w.due_at
			FROM cmms_work_orders w JOIN cmms_assets ca ON ca.id = w.asset_id AND ca.org_id = w.org_id
			WHERE w.org_id = $1 AND ca.machine_id IS NOT NULL
			  AND (w.status = 'in_progress' OR (w.status IN ('open','assigned','on_hold') AND w.due_at > $2 AND w.due_at < $3))`, org, now, to)
		if err == nil {
			for rows.Next() {
				var b Band
				var machine int
				var status string
				var due sql.NullTime
				if rows.Scan(&b.ID, &machine, &b.Title, &status, &due) != nil {
					continue
				}
				b.Kind = "cmms"
				if status == "in_progress" || !due.Valid {
					b.From, b.To = now, now.Add(d)
				} else {
					b.From, b.To = due.Time.Add(-d), due.Time
					if b.From.Before(now) {
						b.From = now
					}
				}
				if b.To.After(b.From) {
					perMachine[machine] = append(perMachine[machine], b)
				}
			}
			_ = rows.Close()
		}
	}
	// A machine stopped now is taken as stopped a while longer.
	stopped := map[int]time.Time{}
	if modules.Enabled(ctx, s.DB, org, modules.Downtime) {
		rows, err := s.DB.QueryContext(ctx, `SELECT asset_id, start_at FROM downtime_events WHERE org_id = $1 AND end_at IS NULL`, org)
		if err == nil {
			for rows.Next() {
				var a int
				var at time.Time
				if rows.Scan(&a, &at) == nil {
					stopped[a] = at
					if set.StopMinutes > 0 {
						perMachine[a] = append(perMachine[a], Band{From: now, To: now.Add(time.Duration(set.StopMinutes) * time.Minute),
							Kind: "downtime", Title: "stop since " + at.UTC().Format(time.RFC3339)})
					}
				}
			}
			_ = rows.Close()
		}
	}
	hcal := reports.Calendar{Holidays: set.Holidays}
	for i := range m.Resources {
		r := &m.Resources[i]
		loc := zones.Location(siteOf(r.ID), time.Local)
		var work []intervals.Span
		list := shiftList
		if len(r.ShiftIDs) > 0 {
			list = nil
			for _, sh := range shiftList {
				for _, id := range r.ShiftIDs {
					if sh.ID == id {
						list = append(list, sh)
					}
				}
			}
		}
		if r.Calendar == "24x7" || len(shiftList) == 0 {
			work = []intervals.Span{{From: from, To: to}}
		} else {
			for _, sp := range shifts.SpansIn(list, from, to, loc) {
				work = append(work, intervals.Span{From: sp.From, To: sp.To})
			}
		}
		var bands []Band
		// Holidays, whole local days.
		day := time.Date(from.In(loc).Year(), from.In(loc).Month(), from.In(loc).Day(), 0, 0, 0, 0, loc)
		for !day.After(to) {
			next := day.AddDate(0, 0, 1)
			if hcal.IsHoliday(day.Year(), day.Month(), day.Day()) {
				bands = append(bands, Band{From: day, To: next, Kind: "holiday", Title: day.Format("2006-01-02")})
			}
			day = next
		}
		bands = append(bands, common...)
		bands = append(bands, perMachine[r.ID]...)
		off := intervals.Complement(work, from, to)
		for _, b := range bands {
			off = append(off, intervals.Span{From: b.From, To: b.To})
		}
		r.Working = intervals.Complement(off, from, to)
		if r.Working == nil {
			r.Working = []intervals.Span{}
		}
		sort.SliceStable(bands, func(a, b int) bool { return bands[a].From.Before(bands[b].From) })
		r.Bands = bands
		if r.Bands == nil {
			r.Bands = []Band{}
		}
		if at, ok := stopped[r.ID]; ok {
			t := at
			r.Stopped = &t
		}
		m.Problem.Resources = append(m.Problem.Resources, Resource{ID: r.ID, Name: r.Name, Calendar: NewCalendar(r.Working),
			Efficiency: r.Efficiency / 100})
	}
	return nil
}

// initialFamilies reads the family of what each machine made last: its
// setup state when the plan starts.
func (s *Store) initialFamilies(ctx context.Context, m *Model) error {
	if len(m.Resources) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(m.Resources))
	for i := range m.Resources {
		ids = append(ids, int64(m.Resources[i].ID))
	}
	rows, err := s.DB.QueryContext(ctx, `
		-- Per machine, the last thing it started (an operation, or an order
		-- without a routing): two index lookups each, not a sort of the
		-- organization's whole history.
		SELECT a.id, t.item, t.custom FROM unnest($2::int[]) a(id)
		CROSS JOIN LATERAL (
			SELECT item, custom FROM (
				(SELECT o.item, o.custom, op.started_at AS at
				FROM production_order_operations op JOIN production_orders o ON o.id = op.order_id
				WHERE op.org_id = $1 AND op.asset_id = a.id AND op.started_at IS NOT NULL
				ORDER BY op.started_at DESC LIMIT 1)
				UNION ALL
				(SELECT o.item, o.custom, o.started_at
				FROM production_orders o
				WHERE o.org_id = $1 AND o.asset_id = a.id AND o.started_at IS NOT NULL
				  AND NOT EXISTS (SELECT 1 FROM production_order_operations x WHERE x.order_id = o.id)
				ORDER BY o.started_at DESC LIMIT 1)
			) u ORDER BY at DESC LIMIT 1
		) t`, m.Org, pq.Array(ids))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	fam := map[int]string{}
	for rows.Next() {
		var a int
		var item string
		var raw []byte
		if rows.Scan(&a, &item, &raw) != nil {
			continue
		}
		custom := map[string]interface{}{}
		_ = json.Unmarshal(raw, &custom)
		fam[a] = familyOf(m.Settings.FamilySource, item, custom)
	}
	for i := range m.Problem.Resources {
		m.Problem.Resources[i].InitialFamily = fam[m.Problem.Resources[i].ID]
	}
	return rows.Err()
}
