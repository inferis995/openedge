package mes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// planStore is testStore with the scheduling tables, and a published plan.
func planStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	st, conn := testStore(t)
	db.MigrateScheduling(context.Background(), conn)
	dbExec(t, conn, `INSERT INTO sched_plans (org_id, name, status, horizon_from, horizon_to) VALUES (1, 'piano', 'published', NOW(), NOW())`)
	return st, conn
}

func dbExec(t *testing.T, conn *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := conn.ExecContext(context.Background(), q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// planned is what planning gave an operation.
func planned(t *testing.T, conn *sql.DB, op int64) string {
	t.Helper()
	var asset sql.NullInt64
	var start sql.NullTime
	var alts pq.Int64Array
	var transfer float64
	var rows int
	must(t, conn.QueryRowContext(context.Background(), `SELECT asset_id, planned_start, alt_asset_ids, transfer_s,
		(SELECT COUNT(*) FROM sched_plan_ops p WHERE p.operation_id = op.id) FROM production_order_operations op WHERE id = $1`, op).
		Scan(&asset, &start, &alts, &transfer, &rows))
	at := "-"
	if start.Valid {
		at = start.Time.UTC().Format("02T15")
	}
	return fmt.Sprintf("machine %d at %s alternatives %v transfer %g rows %d", asset.Int64, at, []int64(alts), transfer, rows)
}

// plan places an operation on a machine as publishing a plan does.
func plan(t *testing.T, conn *sql.DB, op Operation, asset int) { //nolint:gocritic // hugeParam: a test
	t.Helper()
	dbExec(t, conn, `UPDATE production_order_operations SET planned_start = '2026-12-07T10:00:00Z', planned_end = '2026-12-07T12:00:00Z',
		alt_asset_ids = '{1,2}', transfer_s = 60 WHERE id = $1`, op.ID)
	dbExec(t, conn, `INSERT INTO sched_plan_ops (plan_id, org_id, op_key, order_id, operation_id, asset_id, start_at, end_at)
		VALUES (1, 1, $1, $2, $3, $4, '2026-12-07T10:00:00Z', '2026-12-07T12:00:00Z')`, fmt.Sprintf("op:%d", op.ID), op.OrderID, op.ID, asset)
	move(t, conn, map[int64]int{op.ID: asset})
}

func move(t *testing.T, conn *sql.DB, to map[int64]int) {
	t.Helper()
	tx, err := conn.BeginTx(context.Background(), nil)
	must(t, err)
	defer func() { _ = tx.Rollback() }()
	must(t, MoveOperations(context.Background(), tx, 1, to))
	must(t, tx.Commit())
}

// A released order whose quantity changes keeps its plan: the operations
// are the same, where and when they were put.
func TestAQuantityChangeKeepsThePlan(t *testing.T) {
	st, conn := planStore(t)
	ctx := context.Background()
	o, ops := routedOrder(t, st, &OrderInput{Code: strp("P"), Quantity: floatp(100)},
		`[{"step":10,"operation":"taglio","asset_id":1,"custom":{}},{"step":20,"operation":"piega","asset_id":2}]`)
	plan(t, conn, ops[0], 2)
	dbExec(t, conn, `UPDATE production_order_operations SET custom = '{"attrezzo":"A7"}' WHERE id = $1`, ops[0].ID)
	want := "machine 2 at 07T10 alternatives [1 2] transfer 60 rows 1"
	_, err := st.UpdateOrder(ctx, 1, o.ID, &OrderInput{Quantity: floatp(150)})
	must(t, err)
	now, err := st.Operations(ctx, 1, o.ID)
	must(t, err)
	if len(now) != 2 || now[0].ID != ops[0].ID || now[1].ID != ops[1].ID || now[0].Quantity != 150 || now[0].Status != OpReady ||
		now[1].Status != OpPending || now[0].Custom["attrezzo"] != "A7" {
		t.Errorf("the operations after the change: %+v", now)
	}
	if got := planned(t, conn, ops[0].ID); got != want {
		t.Errorf("the plan of taglio: %s\nwant %s", got, want)
	}
	var n int
	must(t, conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM order_events WHERE order_id = $1 AND to_status = 'ready'`, o.ID).Scan(&n))
	if n != 1 {
		t.Errorf("taglio made ready %d times", n)
	}
}

// The ERP sends the order again with another routing: what stays of it
// stays planned, what is new is new, what is gone is gone.
func TestARoutingChangeKeepsWhatStays(t *testing.T) {
	st, conn := planStore(t)
	ctx := context.Background()
	o, ops := routedOrder(t, st, &OrderInput{Code: strp("P"), Quantity: floatp(100)}, `[{"step":10,"operation":"taglio","asset_id":1},
		{"step":20,"operation":"piega","asset_id":1},{"step":30,"operation":"collaudo","asset_id":1},{"step":40,"operation":"imballo"}]`)
	for i := range ops {
		plan(t, conn, ops[i], 2)
	}
	kept := planned(t, conn, ops[0].ID)
	change := func(routing string) []Operation {
		t.Helper()
		raw := json.RawMessage(routing)
		_, err := st.UpdateOrder(ctx, 1, o.ID, &OrderInput{Routing: &raw})
		must(t, err)
		now, err := st.Operations(ctx, 1, o.ID)
		must(t, err)
		return now
	}
	// sbavatura goes before taglio, foratura takes the number of piega,
	// which goes on with another; collaudo is given to machine 2 and then
	// renamed; imballo is dropped.
	now := change(`[{"step":5,"operation":"sbavatura","asset_id":2},{"step":10,"operation":"taglio","asset_id":1},
		{"step":20,"operation":"foratura","asset_id":1},{"step":25,"operation":"piega","asset_id":1},{"step":30,"operation":"verifica","asset_id":2}]`)
	if len(now) != 5 || now[1].ID != ops[0].ID || now[3].ID != ops[1].ID || now[4].ID != ops[2].ID {
		t.Fatalf("the operations: %+v", now)
	}
	for _, i := range []int{1, 3} {
		if got := planned(t, conn, now[i].ID); got != kept {
			t.Errorf("%s: %s, want %s", now[i].Name, got, kept)
		}
	}
	for _, i := range []int{0, 2} {
		if got := planned(t, conn, now[i].ID); got != fmt.Sprintf("machine %d at - alternatives [] transfer 0 rows 0", []int{2, 0, 1}[i]) {
			t.Errorf("%s is new: %s", now[i].Name, got)
		}
	}
	for i, want := range []string{OpReady, OpPending, OpPending, OpPending, OpPending} {
		if now[i].Status != want {
			t.Errorf("%s is %s, want %s", now[i].Name, now[i].Status, want)
		}
	}
	// The routing gives taglio another machine: the plan's no longer holds,
	// and the machine is no longer an alternative of itself.
	if now = change(`[{"step":10,"operation":"taglio","work_center":"LASER","asset_id":1}]`); now[0].AssetID == nil || *now[0].AssetID != 1 || len(now) != 1 {
		t.Errorf("another work center: %+v", now)
	}
	if got := planned(t, conn, now[0].ID); got != "machine 1 at - alternatives [2] transfer 60 rows 0" {
		t.Errorf("taglio taken away from its plan: %s", got)
	}
}

// What an archived plan had stays, for who compares plans.
func TestAnArchivedPlanKeepsItsRows(t *testing.T) {
	st, conn := planStore(t)
	o, ops := routedOrder(t, st, &OrderInput{Code: strp("P")}, `[{"operation":"taglio","asset_id":1}]`)
	plan(t, conn, ops[0], 1)
	dbExec(t, conn, `UPDATE sched_plans SET status = 'archived'`)
	raw := json.RawMessage(`[{"operation":"taglio","asset_id":2}]`)
	_, err := st.UpdateOrder(context.Background(), 1, o.ID, &OrderInput{Routing: &raw})
	must(t, err)
	if got := planned(t, conn, ops[0].ID); got != "machine 2 at - alternatives [] transfer 60 rows 1" {
		t.Errorf("taglio: %s", got)
	}
}

// A tag a step counts with was deleted (its gateway was replaced): the
// order can still be planned and changed, it counts with what is left.
func TestCountersThatWereDeleted(t *testing.T) {
	st, conn := planStore(t)
	ctx := context.Background()
	o, ops := routedOrder(t, st, &OrderInput{Code: strp("P"), Quantity: floatp(100)}, `[{"operation":"taglio","asset_id":1,"good_tag_id":1,"scrap_tag_id":2},
		{"operation":"piega","asset_id":1,"total_tag_id":1}]`)
	must(t, st.SetMachineCounters(ctx, 1, 1, MachineCounters{TotalTagID: intp(3)}))
	dbExec(t, conn, `DELETE FROM tags WHERE id = 1`)
	counters := func(when string) {
		t.Helper()
		now, err := st.Operations(ctx, 1, o.ID)
		must(t, err)
		if now[0].GoodTagID != nil || now[0].ScrapTagID == nil || *now[0].ScrapTagID != 2 || now[1].TotalTagID == nil || *now[1].TotalTagID != 3 {
			t.Errorf("%s: taglio %v/%v, piega %v", when, now[0].GoodTagID, now[0].ScrapTagID, now[1].TotalTagID)
		}
	}
	move(t, conn, map[int64]int{ops[0].ID: 1, ops[1].ID: 1})
	counters("planned")
	_, err := st.UpdateOrder(ctx, 1, o.ID, &OrderInput{Quantity: floatp(120)})
	must(t, err)
	counters("changed")
}

// An operation counts with the counters of the machine it is on, never
// with those of the machine it was moved from.
func TestCountersFollowTheMachine(t *testing.T) {
	st, conn := planStore(t)
	ctx := context.Background()
	o, ops := routedOrder(t, st, &OrderInput{Code: strp("P"), Quantity: floatp(100), AssetID: intp(1), GoodTagID: intp(1), CounterMax: floatp(999)},
		`[{"operation":"taglio","asset_id":1},{"operation":"piega","asset_id":1,"total_tag_id":4,"counter_max":50},
		{"operation":"imballo","total_tag_id":3},{"operation":"etichetta"}]`)
	tags := func(when string, want ...string) {
		t.Helper()
		now, err := st.Operations(ctx, 1, o.ID)
		must(t, err)
		for i := range now {
			g, tot, s := 0, 0, 0
			for _, x := range []struct {
				from *int
				to   *int
			}{{now[i].GoodTagID, &g}, {now[i].TotalTagID, &tot}, {now[i].ScrapTagID, &s}} {
				if x.from != nil {
					*x.to = *x.from
				}
			}
			if got := fmt.Sprintf("%d/%d/%d max %g", g, tot, s, now[i].CounterMax); got != want[i] {
				t.Errorf("%s, %s counts with %s, want %s", when, now[i].Name, got, want[i])
			}
		}
	}
	all := func(asset int) map[int64]int {
		m := map[int64]int{}
		for i := range ops {
			m[ops[i].ID] = asset
		}
		return m
	}
	none := "0/0/0 max 0"
	tags("made", "1/0/0 max 999", "0/4/0 max 50", "0/3/0 max 0", none)
	move(t, conn, all(2))
	tags("on a machine without counters", none, none, "0/3/0 max 0", none)
	// Given to the machine later, they reach what waits on it.
	c := MachineCounters{GoodTagID: intp(2), CounterMax: 10}
	must(t, st.SetMachineCounters(ctx, 1, 2, c))
	tags("the machine's counters set", "2/0/0 max 10", "2/0/0 max 10", "0/3/0 max 0", "2/0/0 max 10")
	_, err := st.UpdateOrder(ctx, 1, o.ID, &OrderInput{Quantity: floatp(120)})
	must(t, err)
	tags("after a change of quantity", "2/0/0 max 10", "2/0/0 max 10", "0/3/0 max 0", "2/0/0 max 10")
	// Moved before counters followed the machine, an operation counts with
	// those of where it was: planned again, or its machine's set, it is put
	// right.
	stale := func() {
		dbExec(t, conn, `UPDATE production_order_operations SET good_tag_id = 4, counter_max = 7 WHERE id = $1`, ops[1].ID)
	}
	stale()
	move(t, conn, all(2))
	tags("published again", "2/0/0 max 10", "2/0/0 max 10", "0/3/0 max 0", "2/0/0 max 10")
	stale()
	must(t, st.SetMachineCounters(ctx, 1, 2, c))
	tags("the counters set again", "2/0/0 max 10", "2/0/0 max 10", "0/3/0 max 0", "2/0/0 max 10")
	move(t, conn, all(1))
	tags("back", "1/0/0 max 999", "0/4/0 max 50", "0/3/0 max 0", "1/0/0 max 999")

	for name, err := range map[string]error{
		"another organization's machine": st.SetMachineCounters(ctx, 1, 3, c),
		"another organization's tag":     st.SetMachineCounters(ctx, 1, 2, MachineCounters{GoodTagID: intp(5)}),
		"a negative rollover":            st.SetMachineCounters(ctx, 1, 2, MachineCounters{CounterMax: -1}),
	} {
		if err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// A change waits for the plan being published and is made on what it finds:
// the dates the plan wrote, and what else was written, stay.
func TestAChangeKeepsWhatItDoesNotName(t *testing.T) {
	st, conn := planStore(t)
	ctx := context.Background()
	o, _ := routedOrder(t, st, &OrderInput{Code: strp("P"), Quantity: floatp(100), Item: strp("A")}, `[{"operation":"taglio","asset_id":1}]`)
	err := whileUncommitted(t, conn, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE production_orders SET planned_start = '2026-12-07T10:00:00Z', planned_end = '2026-12-07T12:00:00Z',
			item = 'B', line = 'L2', quantity = 80 WHERE id = $1`, o.ID)
		return err
	}, func() error {
		_, err := st.UpdateOrder(ctx, 1, o.ID, &OrderInput{Notes: strp("urgente"), IdealCycleS: floatp(5)})
		return err
	})
	must(t, err)
	got, err := st.GetOrder(ctx, 1, o.ID)
	must(t, err)
	if got.PlannedStart == nil || got.PlannedEnd == nil || got.Item != "B" || got.Line != "L2" || got.Quantity != 80 || got.Notes != "urgente" ||
		got.IdealCycleS != 5 {
		t.Errorf("a note over another change: %+v", got)
	}
	// Checked on what it finds too.
	early, _ := time.Parse(time.RFC3339, "2026-12-07T09:00:00Z")
	if _, err = st.UpdateOrder(ctx, 1, o.ID, &OrderInput{PlannedEnd: &early}); !IsValidation(err) {
		t.Errorf("an end before the start the plan gave: %v", err)
	}
}

// An order that leaves the plan loses the dates the plan gave it: its end is
// not a due date. What it is given with the change stays.
func TestOutOfThePlanWithoutItsDates(t *testing.T) {
	st, conn := planStore(t)
	ctx := context.Background()
	on := func(asset int, name string) *json.RawMessage {
		r := json.RawMessage(fmt.Sprintf(`[{"step":%d,"operation":%q,"asset_id":%d}]`, len(name), name, asset))
		return &r
	}
	due, _ := time.Parse(time.RFC3339, "2026-12-20T00:00:00Z")
	for _, c := range []struct {
		name string
		in   OrderInput
		plan string // where it is planned, "" nowhere
		want string
	}{
		{"another machine", OrderInput{Routing: on(2, "taglio")}, "published", "- -"},
		{"another operation", OrderInput{Routing: on(1, "piega")}, "published", "- -"},
		{"another machine and its end", OrderInput{Routing: on(2, "taglio"), PlannedEnd: &due}, "published", "- 20"},
		{"the same machine", OrderInput{Routing: on(1, "taglio")}, "published", "07 07"},
		{"in a draft only: the dates are not a plan's", OrderInput{Routing: on(2, "taglio")}, "draft", "07 07"},
		{"in no plan", OrderInput{Routing: on(2, "taglio")}, "", "07 07"},
	} {
		dbExec(t, conn, `UPDATE sched_plans SET status = $1`, map[bool]string{true: "draft", false: "published"}[c.plan == "draft"])
		o, ops := routedOrder(t, st, &OrderInput{Code: strp(c.name)}, string(*on(1, "taglio")))
		if c.plan != "" {
			plan(t, conn, ops[0], 1)
		}
		dbExec(t, conn, `UPDATE production_orders SET planned_start = '2026-12-07T10:00:00Z', planned_end = '2026-12-07T12:00:00Z' WHERE id = $1`, o.ID)
		got, err := st.UpdateOrder(ctx, 1, o.ID, &c.in)
		must(t, err)
		day := func(d *time.Time) string {
			if d == nil {
				return "-"
			}
			return d.UTC().Format("02")
		}
		if is := day(got.PlannedStart) + " " + day(got.PlannedEnd); is != c.want {
			t.Errorf("%s: %s, want %s", c.name, is, c.want)
		}
	}
}

// The routing takes the machine the plan had chosen: the plan stays, the
// machine left is no alternative any more.
func TestTheRoutingAgreesWithThePlan(t *testing.T) {
	st, conn := planStore(t)
	o, ops := routedOrder(t, st, &OrderInput{Code: strp("P")}, `[{"operation":"taglio","asset_id":1}]`)
	plan(t, conn, ops[0], 2)
	dbExec(t, conn, `UPDATE production_order_operations SET alt_asset_ids = '{1}'`)
	raw := json.RawMessage(`[{"operation":"taglio","asset_id":2}]`)
	_, err := st.UpdateOrder(context.Background(), 1, o.ID, &OrderInput{Routing: &raw})
	must(t, err)
	if got := planned(t, conn, ops[0].ID); got != "machine 2 at 07T10 alternatives [] transfer 60 rows 1" {
		t.Errorf("taglio: %s", got)
	}
}

// Counters given to a machine while operations go to it reach them.
func TestCountersGivenWhileOperationsMove(t *testing.T) {
	st, conn := planStore(t)
	ctx := context.Background()
	routing := func(asset int) *json.RawMessage {
		r := json.RawMessage(fmt.Sprintf(`[{"operation":"taglio","asset_id":%d}]`, asset))
		return &r
	}
	o, ops := routedOrder(t, st, &OrderInput{Code: strp("P")}, string(*routing(1)))
	counts := func(when string, order int64, want int) {
		t.Helper()
		now, err := st.Operations(ctx, 1, order)
		must(t, err)
		got := 0
		if now[0].TotalTagID != nil {
			got = *now[0].TotalTagID
		}
		if got != want {
			t.Errorf("%s: counts with %d, want %d", when, got, want)
		}
	}
	// A plan being published puts it there.
	err := whileUncommitted(t, conn, func(tx *sql.Tx) error {
		return MoveOperations(ctx, tx, 1, map[int64]int{ops[0].ID: 2})
	}, func() error { return st.SetMachineCounters(ctx, 1, 2, MachineCounters{TotalTagID: intp(3)}) })
	must(t, err)
	counts("published there meanwhile", o.ID, 3)
	// An order is changed, or made, while the counters are being given.
	give := func(tx *sql.Tx) error {
		if err := lockMachine(ctx, tx, 1); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO machine_counters (asset_id, org_id, total_tag_id) VALUES (1, 1, 4)`)
		return err
	}
	other, _ := routedOrder(t, st, &OrderInput{Code: strp("O")}, string(*routing(2)))
	must(t, whileUncommitted(t, conn, give, func() error {
		_, err := st.UpdateOrder(ctx, 1, other.ID, &OrderInput{Routing: routing(1)})
		return err
	}))
	counts("given to it meanwhile", other.ID, 4)
	dbExec(t, conn, `DELETE FROM machine_counters WHERE asset_id = 1`)
	var made *Order
	must(t, whileUncommitted(t, conn, give, func() (err error) {
		made, err = st.CreateOrder(ctx, 1, &OrderInput{Code: strp("N"), Routing: routing(1)}, "t", "", 0, "")
		return err
	}))
	counts("made meanwhile", made.ID, 4)
}

// The counters of a machine wait for the plan that puts an operation there,
// and the operator who starts it does not find them in the way.
func TestCountersGivenWhileAnOperationArrivesAndStarts(t *testing.T) {
	st, conn := planStore(t)
	ctx := context.Background()
	o, ops := routedOrder(t, st, &OrderInput{Code: strp("P")}, `[{"operation":"taglio","asset_id":1}]`)
	_, _ = routedOrder(t, st, &OrderInput{Code: strp("O")}, `[{"operation":"taglio","asset_id":2}]`)
	tx, err := conn.BeginTx(ctx, nil)
	must(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `SELECT 1 FROM production_orders ORDER BY id FOR UPDATE`)
	must(t, err)
	must(t, MoveOperations(ctx, tx, 1, map[int64]int{ops[0].ID: 2}))
	counters, start := make(chan error, 1), make(chan error, 1)
	go func() { counters <- st.SetMachineCounters(ctx, 1, 2, MachineCounters{TotalTagID: intp(3)}) }()
	time.Sleep(200 * time.Millisecond)
	go func() {
		_, failed := st.ApplyOperationAction(ctx, 1, o.ID, ops[0].ID, ActionStart, "op", "")
		start <- failed
	}()
	time.Sleep(200 * time.Millisecond)
	must(t, tx.Commit())
	must(t, <-counters)
	must(t, <-start)
}

// Two custom fields written on an order (or a lot) at the same time are both
// there.
func TestCustomFieldsWrittenTogether(t *testing.T) {
	st, conn := planStore(t)
	ctx := context.Background()
	for _, k := range []string{"commessa", "stampo", "nota"} {
		for _, entity := range []string{customfields.ProductionOrder, customfields.Lot} {
			cfDefine(t, st, 1, customfields.Definition{Entity: entity, Key: k, Label: k, Type: customfields.TypeText})
		}
	}
	o, err := st.CreateOrder(ctx, 1, &OrderInput{Code: strp("P"), Custom: map[string]interface{}{"nota": "x", "commessa": "C0"}}, "t", "", 0, "")
	must(t, err)
	l, err := st.SaveLot(ctx, 1, 0, &Lot{Code: "L", Custom: map[string]interface{}{"nota": "x", "commessa": "C0"}})
	must(t, err)
	change := map[string]interface{}{"stampo": "S1", "nota": nil}
	for table, write := range map[string]func() error{
		"production_orders": func() error { _, werr := st.UpdateOrder(ctx, 1, o.ID, &OrderInput{Custom: change}); return werr },
		"lots": func() error {
			_, _, werr := st.ChangeLot(ctx, 1, l.ID, &Lot{Custom: change, given: map[string]bool{"custom": true}}, false)
			return werr
		},
	} {
		must(t, whileUncommitted(t, conn, func(tx *sql.Tx) error {
			_, werr := tx.ExecContext(ctx, `UPDATE `+table+` SET custom = custom || '{"commessa":"C1"}'`)
			return werr
		}, write))
		var got string
		must(t, conn.QueryRowContext(ctx, `SELECT custom::text FROM `+table).Scan(&got))
		if got != `{"stampo": "S1", "commessa": "C1"}` {
			t.Errorf("%s: %s", table, got)
		}
	}
}

// An order started while its change was being saved: the change is
// refused, what runs is not made again.
func TestAChangeDoesNotUndoAStart(t *testing.T) {
	st, conn := planStore(t)
	ctx := context.Background()
	o, ops := routedOrder(t, st, &OrderInput{Code: strp("P"), Quantity: floatp(100)}, `[{"operation":"taglio","asset_id":1}]`)
	err := whileUncommitted(t, conn, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE production_orders SET status = 'running' WHERE id = $1`, o.ID)
		return err
	}, func() error {
		_, err := st.UpdateOrder(ctx, 1, o.ID, &OrderInput{Item: strp("ALTRO"), Quantity: floatp(5)})
		return err
	})
	var conflict *ConflictError
	if !errors.As(err, &conflict) {
		t.Errorf("changed while it started: %v", err)
	}
	got, err := st.GetOrder(ctx, 1, o.ID)
	must(t, err)
	now, err := st.Operations(ctx, 1, o.ID)
	must(t, err)
	if got.Item != "" || got.Quantity != 100 || len(now) != 1 || now[0].ID != ops[0].ID {
		t.Errorf("the order after a refused change: %q %v, operations %+v", got.Item, got.Quantity, now)
	}
}
