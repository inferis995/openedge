package scheduling

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// testStore makes, in a schema of its own on OPENEDGE_TEST_DSN, the plant
// tables the scheduler reads, runs the MES and scheduling migrations
// (twice: idempotent). Organization 1 (Europe/Rome) has Pressa 1 and
// Pressa 2 and works 06–22 Monday to Friday; organization 2 has its own
// machine.
func testStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	must(t, err)
	schema := fmt.Sprintf("sched_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	conn, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	must(t, err)
	conn.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = conn.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT, timezone TEXT)`,
		`CREATE TABLE organization_modules (org_id INT, module_key TEXT, enabled BOOLEAN)`,
		`CREATE TABLE users (id SERIAL PRIMARY KEY, org_id INT, username TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT, timezone TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, eu_unit TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, name TEXT, line TEXT, area_id INT, equipment_type TEXT)`,
		`CREATE TABLE shifts (id SERIAL PRIMARY KEY, org_id INT, name TEXT, start_time TIME, end_time TIME, weekdays INT[], active BOOLEAN)`,
		`CREATE TABLE maintenance_windows (id SERIAL PRIMARY KEY, org_id INT, title TEXT, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ)`,
		`CREATE TABLE oee_loss_categories (id SERIAL PRIMARY KEY, code TEXT UNIQUE, loss_pillar TEXT, display_label TEXT, color TEXT)`,
		`CREATE TABLE oee_loss_events (id BIGSERIAL PRIMARY KEY, profile_id INT, category_id INT, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ,
			duration_min FLOAT8, source TEXT NOT NULL CHECK (source IN ('alarm','maintenance','no_run_tag')), source_ref BIGINT, notes TEXT)`,
		`INSERT INTO organizations (name, timezone) VALUES ('Acme', 'Europe/Rome'), ('Rival', NULL)`,
		`INSERT INTO users (org_id, username) VALUES (1, 'pianificatore'), (2, 'rivale')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'Plant'), (2, 'Plant')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Line'), (2, 'Line')`,
		`INSERT INTO assets (org_id, name, line, area_id) VALUES (1, 'Pressa 1', 'L1', 1), (1, 'Pressa 2', 'L1', 1), (2, 'Rival press', 'R', 2)`,
		`INSERT INTO shifts (org_id, name, start_time, end_time, weekdays, active) VALUES
			(1, 'Mattina', '06:00', '14:00', '{1,2,3,4,5}', true), (1, 'Pomeriggio', '14:00', '22:00', '{1,2,3,4,5}', true)`,
		// Monday 7 December 10:00–11:00 in Rome: a maintenance window of the plant.
		`INSERT INTO maintenance_windows (org_id, title, start_at, end_at) VALUES (1, 'Lubrificazione', '2026-12-07T09:00:00Z', '2026-12-07T10:00:00Z')`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for i := 0; i < 2; i++ {
		db.MigrateMES(ctx, conn)
		db.MigrateCustomFields(ctx, conn)
		db.MigrateScheduling(ctx, conn)
	}
	return &Store{DB: conn}, conn
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func exec(t *testing.T, c *sql.DB, q string, args ...interface{}) {
	t.Helper()
	if _, err := c.ExecContext(context.Background(), q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func id64(t *testing.T, c *sql.DB, q string, args ...interface{}) int64 {
	t.Helper()
	var id int64
	if err := c.QueryRowContext(context.Background(), q, args...).Scan(&id); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return id
}

func utc(s string) time.Time {
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return v
}

func opOf(v *PlanView, key string) OpView {
	for i := range v.Ops {
		if v.Ops[i].Key == key {
			return v.Ops[i]
		}
	}
	return OpView{}
}

//nolint:gocyclo // one scenario against Postgres, step by step
func TestPlanLifecycleAgainstPostgres(t *testing.T) {
	st, c := testStore(t)
	ctx := context.Background()
	// Monday 7 December 2026, 05:00 in Rome (04:00 UTC): before the shift.
	now := utc("2026-12-07T04:00:00Z")
	set := DefaultSettings()
	set.Holidays = reports.Holidays{Fixed: []string{"12-08"}} // the Immacolata, a Tuesday
	set.Planners = []int{1}
	_, err := st.SaveSettings(ctx, 1, &set)
	must(t, err)
	if _, err = st.SaveSettings(ctx, 1, &Settings{DefaultRule: "fifo"}); err == nil {
		t.Fatal("a rule that is not one must be refused")
	}
	if _, err = st.SaveSettings(ctx, 2, func() *Settings { s := DefaultSettings(); s.Planners = []int{1}; return &s }()); err == nil {
		t.Fatal("a planner of another organization must be refused")
	}
	if !st.IsPlanner(ctx, 1, 1) || st.IsPlanner(ctx, 2, 1) {
		t.Fatal("planners")
	}

	// Order A: a routing, cut on Pressa 1 then bend on Pressa 2 (or Pressa 1).
	// The ERP's planned end (no due date) is its due date.
	oa := id64(t, c, `INSERT INTO production_orders (org_id, code, item, quantity, status, planned_end, priority)
		VALUES (1, 'OP-A', 'ART-RED', 100, 'released', '2026-12-09T16:00:00Z', 5) RETURNING id`)
	a10 := id64(t, c, `INSERT INTO production_order_operations (org_id, order_id, position, seq, stage, name, asset_id, setup_time_s, run_time_s, quantity, status)
		VALUES (1, $1, 0, 10, 10, 'Taglio', 1, 600, 36, 100, 'ready') RETURNING id`, oa)
	a20 := id64(t, c, `INSERT INTO production_order_operations (org_id, order_id, position, seq, stage, name, asset_id, setup_time_s, run_time_s, quantity,
		status, alt_asset_ids, transfer_s) VALUES (1, $1, 1, 20, 20, 'Piega', 2, 0, 18, 100, 'pending', '{1}', 900) RETURNING id`, oa)
	// Order B: no routing, on Pressa 1, due Monday noon, top priority.
	ob := id64(t, c, `INSERT INTO production_orders (org_id, code, item, quantity, asset_id, ideal_cycle_s, status, due_at, priority)
		VALUES (1, 'OP-B', 'ART-BLUE', 50, 1, 72, 'planned', '2026-12-07T11:00:00Z', 1) RETURNING id`)
	// Order D: 20 h on Pressa 2: crosses Tuesday, a holiday.
	od := id64(t, c, `INSERT INTO production_orders (org_id, code, item, quantity, asset_id, ideal_cycle_s, status)
		VALUES (1, 'OP-D', 'ART-RED', 1000, 2, 72, 'planned') RETURNING id`)
	// The rival's order.
	rival := id64(t, c, `INSERT INTO production_orders (org_id, code, item, quantity, asset_id, ideal_cycle_s, status)
		VALUES (2, 'R-1', 'X', 10, 3, 60, 'planned') RETURNING id`)
	// Materials: B needs 10 of RM-1, 4 on hand.
	must(t, st.SetMaterials(ctx, 1, ob, []Material{{Item: "RM-1", Quantity: 10, UOM: "kg"}}))
	exec(t, c, `INSERT INTO lots (org_id, code, item, quantity, status) VALUES (1, 'L-1', 'RM-1', 4, 'available'), (2, 'L-R', 'RM-1', 100, 'available')`)
	if err = st.SetMaterials(ctx, 2, ob, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("materials of another organization's order: %v", err)
	}

	v, err := st.Create(ctx, 1, &CreateInput{Name: "Settimana 50", Rule: RuleEDD, Direction: Forward}, "planner", now)
	must(t, err)
	if v.Plan.Status != StatusDraft || v.KPI.Scheduled != 4 || v.KPI.Unscheduled != 0 {
		t.Fatalf("plan %+v kpi %+v conflicts %+v", v.Plan, v.KPI, v.Conflicts)
	}
	b := opOf(v, OrderKey(ob))
	// The shift starts at 06:00 in Rome (05:00 UTC): B (earliest due) first.
	if b.Resource != 1 || !b.Start.Equal(utc("2026-12-07T05:00:00Z")) || !b.End.Equal(utc("2026-12-07T06:00:00Z")) {
		t.Fatalf("B on Pressa 1 at the shift's start: %+v", b)
	}
	x10, x20 := opOf(v, OpKey(a10)), opOf(v, OpKey(a20))
	// A10 after B: 10 min setup + 1 h, ends 08:10 Rome (07:10Z).
	if x10.Resource != 1 || !x10.Start.Equal(utc("2026-12-07T06:00:00Z")) || !x10.End.Equal(utc("2026-12-07T07:10:00Z")) {
		t.Fatalf("A10: %+v", x10)
	}
	// D starts on Pressa 2 at 06:00; A20 waits for A10 + 15 min: Pressa 1 is free first.
	if x20.Start.Before(utc("2026-12-07T07:25:00Z")) {
		t.Fatalf("A20 before A10 + transfer: %+v", x20)
	}
	d := opOf(v, OrderKey(od))
	// 20 h: Monday 06–22 less the maintenance hour (15 h), Tuesday off,
	// Wednesday 5 h: ends Wednesday 11:00 Rome (10:00Z).
	if !d.End.Equal(utc("2026-12-09T10:00:00Z")) {
		t.Fatalf("D across the maintenance window and the holiday: %v → %v", d.Start, d.End)
	}
	var material bool
	for _, cf := range v.Conflicts {
		if cf.Kind == "material" && cf.OrderID == ob {
			material = true
		}
	}
	if !material {
		t.Fatalf("material warning missing: %+v", v.Conflicts)
	}
	for _, o := range v.Orders {
		if o.ID == rival {
			t.Fatal("the rival's order is in our plan")
		}
	}

	// Determinism: the same problem gives the same plan.
	v2, err := st.Create(ctx, 1, &CreateInput{Name: "copia"}, "planner", now)
	must(t, err)
	for _, o := range v.Ops {
		o2 := opOf(v2, o.Key)
		if o.Resource != o2.Resource || !o.Start.Equal(*o2.Start) {
			t.Fatalf("not deterministic: %s %+v vs %+v", o.Key, o, o2)
		}
	}
	must(t, st.Delete(ctx, 1, v2.Plan.ID))

	// Moves: onto B's time on Pressa 1 is refused, into the maintenance hour too.
	_, err = st.MoveOp(ctx, 1, v.Plan.ID, MoveInput{Move: Move{Key: OpKey(a20), Resource: 1, Start: utc("2026-12-07T05:30:00Z")}}, now)
	var ce *ConflictError
	if !errors.As(err, &ce) || !hasKind(ce.Conflicts, "capacity") || !hasKind(ce.Conflicts, "precedence") {
		t.Fatalf("move onto B refused: %v %+v", err, ce)
	}
	if _, err = st.MoveOp(ctx, 1, v.Plan.ID, MoveInput{Move: Move{Key: OrderKey(od), Resource: 2, Start: utc("2026-12-07T09:30:00Z")}}, now); !errors.As(err, &ce) || !hasKind(ce.Conflicts, "calendar") {
		t.Fatalf("move into maintenance refused: %v", err)
	}
	if _, err = st.MoveOp(ctx, 2, v.Plan.ID, MoveInput{Move: Move{Key: OpKey(a20), Resource: 1, Start: utc("2026-12-07T12:00:00Z")}}, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another organization moves our plan: %v", err)
	}
	// A valid move: A20 to Pressa 1 (its alternative), Monday 15:00 Rome.
	mv, err := st.MoveOp(ctx, 1, v.Plan.ID, MoveInput{Move: Move{Key: OpKey(a20), Resource: 1, Start: utc("2026-12-07T14:00:00Z")}}, now)
	must(t, err)
	if !mv.OK || !mv.End.Equal(utc("2026-12-07T14:30:00Z")) {
		t.Fatalf("move %+v", mv)
	}
	// Scheduled again: the moved operation stays where it was put.
	v, err = st.Rerun(ctx, 1, v.Plan.ID, RulePriority, "", now)
	must(t, err)
	if x := opOf(v, OpKey(a20)); x.Resource != 1 || !x.Start.Equal(utc("2026-12-07T14:00:00Z")) || !x.Pinned {
		t.Fatalf("pinned op moved by the scheduler: %+v", x)
	}
	if v.Plan.Rule != RulePriority {
		t.Fatalf("rule %s", v.Plan.Rule)
	}
	must(t, st.Pin(ctx, 1, v.Plan.ID, OpKey(a20), false, now))

	// Publish: the planned times reach the orders and operations.
	if _, err = st.Publish(ctx, 2, v.Plan.ID, "rivale", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another organization publishes our plan: %v", err)
	}
	var published int64
	st.Published = func(org int, id int64) { published = id }
	row, err := st.Publish(ctx, 1, v.Plan.ID, "planner", now)
	must(t, err)
	if row.Status != StatusPublished || published != v.Plan.ID {
		t.Fatalf("published %+v", row)
	}
	var ps, pe, due time.Time
	var asset int
	must(t, c.QueryRowContext(ctx, `SELECT planned_start, planned_end, asset_id FROM production_order_operations WHERE id = $1`, a20).Scan(&ps, &pe, &asset))
	if asset != 1 || !ps.Equal(utc("2026-12-07T14:00:00Z")) {
		t.Fatalf("A20 planned on Pressa 1 at 15:00: %v %d", ps, asset)
	}
	must(t, c.QueryRowContext(ctx, `SELECT planned_start, planned_end, due_at FROM production_orders WHERE id = $1`, oa).Scan(&ps, &pe, &due))
	if !ps.Equal(utc("2026-12-07T06:00:00Z")) || !pe.Equal(utc("2026-12-07T14:30:00Z")) || !due.Equal(utc("2026-12-09T16:00:00Z")) {
		t.Fatalf("order A planned %v–%v, due kept %v", ps, pe, due)
	}
	if _, err = st.Publish(ctx, 1, v.Plan.ID, "planner", now); err == nil {
		t.Fatal("publishing twice")
	}
	q, err := st.Queue(ctx, 1, 1, now, 0)
	if err != nil || len(q) != 3 || q[0].OrderCode != "OP-B" {
		t.Fatalf("queue of Pressa 1: %+v %v", q, err)
	}
	if q, _ := st.Queue(ctx, 2, 1, now, 0); len(q) != 0 {
		t.Fatalf("the rival reads our queue: %+v", q)
	}

	// Live: right after publishing the plan holds.
	h, err := st.Status(ctx, 1, now)
	must(t, err)
	if !h.Feasible || h.PlanID != v.Plan.ID {
		t.Fatalf("health right after publishing %+v", h)
	}
	// B starts on time and runs; two hours later A10 has not started: the
	// plan is behind (A10 and D), B overruns (5 of 50 made) into A10.
	exec(t, c, `UPDATE production_orders SET status = 'running', started_at = '2026-12-07T05:00:00Z', good_qty = 5 WHERE id = $1`, ob)
	later := utc("2026-12-07T07:00:00Z")
	h, err = st.Status(ctx, 1, later)
	must(t, err)
	if h.Feasible || h.Behind != 2 || h.Running != 1 || !hasKind(h.Issues, "behind") || !hasKind(h.Issues, "overrun") {
		t.Fatalf("health later %+v", h)
	}
	if h2, _ := st.Status(ctx, 2, later); h2.PlanID != 0 {
		t.Fatalf("the rival sees our plan's health %+v", h2)
	}
	// Replan from now: B keeps running on Pressa 1, the rest follows it.
	rp, err := st.Create(ctx, 1, &CreateInput{Replan: true}, "planner", later)
	must(t, err)
	nb, n10 := opOf(rp, OrderKey(ob)), opOf(rp, OpKey(a10))
	if !nb.Locked || nb.Resource != 1 || !n10.Start.After(later) || !n10.Start.Equal(*nb.End) {
		t.Fatalf("replan: B %+v A10 %+v", nb, n10)
	}
	if *rp.Plan.BasedOn != v.Plan.ID || !strings.HasPrefix(rp.Plan.Name, "Ripianificazione") {
		t.Fatalf("replan row %+v", rp.Plan)
	}
	cmp, err := st.Compare(ctx, 1, v.Plan.ID, rp.Plan.ID)
	must(t, err)
	if len(cmp.Orders) != 3 {
		t.Fatalf("compare %+v", cmp.Orders)
	}
	if _, err = st.Compare(ctx, 2, v.Plan.ID, rp.Plan.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the rival compares our plans: %v", err)
	}
	// The draft made at 06:00 cannot be published two hours later as is.
	old, err := st.Create(ctx, 1, &CreateInput{Name: "vecchio"}, "planner", now)
	must(t, err)
	if _, err = st.Publish(ctx, 1, old.Plan.ID, "planner", later.Add(2*time.Hour)); !errors.As(err, &ce) || !hasKind(ce.Conflicts, "behind") {
		t.Fatalf("stale draft published: %v", err)
	}
	if _, err = st.Publish(ctx, 1, rp.Plan.ID, "planner", later); err != nil {
		t.Fatalf("publish the replan: %v", err)
	}
	list, err := st.ListPlans(ctx, 1)
	must(t, err)
	if list[0].ID != rp.Plan.ID || list[0].Status != StatusPublished {
		t.Fatalf("list %+v", list)
	}
	var archived string
	must(t, c.QueryRowContext(ctx, `SELECT status FROM sched_plans WHERE id = $1`, v.Plan.ID).Scan(&archived))
	if archived != StatusArchived {
		t.Fatalf("the plan published before is %s", archived)
	}
	if err = st.Delete(ctx, 1, rp.Plan.ID); err == nil {
		t.Fatal("the published plan cannot be deleted")
	}
	if l, _ := st.ListPlans(ctx, 2); len(l) != 0 {
		t.Fatalf("the rival lists our plans: %+v", l)
	}

	// Terms and resources, scoped.
	p3 := 3
	must(t, st.SetOrderTerms(ctx, 1, od, OrderTerms{Priority: &p3}))
	if err = st.SetOrderTerms(ctx, 2, od, OrderTerms{Priority: &p3}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rival sets our terms: %v", err)
	}
	if err = st.SetOperationTerms(ctx, 1, a20, OperationTerms{AltAssetIDs: &[]int{3}}); err == nil {
		t.Fatal("a machine of another organization as alternative")
	}
	if err = st.SaveResource(ctx, 2, 1, ResourceInput{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rival configures our machine: %v", err)
	}
	must(t, st.SaveResource(ctx, 1, 2, ResourceInput{Calendar: "24x7", EfficiencyPct: 50, WorkCenter: "PIEGA"}))
	if _, err = st.AddBlock(ctx, 1, &Block{AssetID: &[]int{3}[0], StartAt: now, EndAt: now.Add(time.Hour)}, "x"); err == nil {
		t.Fatal("a block on another organization's machine")
	}
	must(t, st.ReplaceMatrix(ctx, 1, []MatrixEntry{{FromFamily: "ART-RED", ToFamily: "ART-BLUE", SetupS: 1200}}))
	if m, _ := st.Matrix(ctx, 2); len(m) != 0 {
		t.Fatal("the rival reads our matrix")
	}
	// Pressa 2 at half speed around the clock: D takes 40 h from Monday
	// 08:00 Rome, less the maintenance hour, Tuesday (a holiday) and its
	// planned end of the published plan is not a due date.
	v3, err := st.Create(ctx, 1, &CreateInput{Name: "24x7"}, "planner", later)
	must(t, err)
	if x := opOf(v3, OrderKey(od)); !x.Start.Equal(later) || !x.End.Equal(utc("2026-12-10T00:00:00Z")) || x.Late {
		t.Fatalf("efficiency and calendar of Pressa 2: %+v", x)
	}
}

func hasKind(list []Conflict, kind string) bool {
	for _, c := range list {
		if c.Kind == kind {
			return true
		}
	}
	return false
}
