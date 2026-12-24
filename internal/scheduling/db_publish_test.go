package scheduling

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/mes"
)

func sp(s string) *string   { return &s }
func ip(i int) *int         { return &i }
func fp(f float64) *float64 { return &f }

// opState is where an operation is and what it counts with.
func opState(t *testing.T, c *sql.DB, op int64) string {
	t.Helper()
	var asset, good, total sql.NullInt64
	var alts pq.Int64Array
	must(t, c.QueryRowContext(context.Background(), `SELECT asset_id, good_tag_id, total_tag_id, alt_asset_ids
		FROM production_order_operations WHERE id = $1`, op).Scan(&asset, &good, &total, &alts))
	return fmt.Sprintf("machine %d good %d total %d alternatives %v", asset.Int64, good.Int64, total.Int64, []int64(alts))
}

// Published on its alternative, an operation can go back to its machine
// with the next plan, and counts with the machine it is on.
func TestPublishOnAnAlternative(t *testing.T) {
	st, c := testStore(t)
	ctx := context.Background()
	now := utc("2026-12-07T04:00:00Z")
	exec(t, c, `INSERT INTO gateways (area_id, name) VALUES (1, 'PLC')`)
	exec(t, c, `INSERT INTO tags (gateway_id, alias) VALUES (1, 'pressa1'), (1, 'pressa2')`)
	m := &mes.Store{DB: c}
	routing := json.RawMessage(`[{"operation":"stampo","asset_id":1,"run_s":60,"good_tag_id":1}]`)
	o, err := m.CreateOrder(ctx, 1, &mes.OrderInput{Code: sp("P"), Quantity: fp(10), Routing: &routing}, "t", "", 0, "")
	must(t, err)
	op := id64(t, c, `SELECT id FROM production_order_operations WHERE order_id = $1`, o.ID)
	must(t, st.SetOperationTerms(ctx, 1, op, OperationTerms{AltAssetIDs: &[]int{2}}))
	must(t, st.SaveResource(ctx, 1, 2, ResourceInput{Counters: &mes.MachineCounters{TotalTagID: ip(2)}}))

	publish := func(machine int, start string) {
		t.Helper()
		v, err := st.Create(ctx, 1, &CreateInput{Name: "p"}, "planner", now)
		must(t, err)
		_, err = st.MoveOp(ctx, 1, v.Plan.ID, MoveInput{Move: Move{Key: OpKey(op), Resource: machine, Start: utc(start)}}, now)
		must(t, err)
		_, err = st.Publish(ctx, 1, v.Plan.ID, "planner", now)
		must(t, err)
	}
	publish(2, "2026-12-07T12:00:00Z")
	if got := opState(t, c, op); got != "machine 2 good 0 total 2 alternatives [1]" {
		t.Errorf("on the alternative: %s", got)
	}
	publish(1, "2026-12-07T13:00:00Z")
	if got := opState(t, c, op); got != "machine 1 good 1 total 0 alternatives [2]" {
		t.Errorf("back on its machine: %s", got)
	}
}

// A counter reading that arrives while a plan is published waits for it:
// both take the order before its operations.
func TestPublishTakesTheOrdersFirst(t *testing.T) {
	st, c := testStore(t)
	ctx := context.Background()
	now := utc("2026-12-07T04:00:00Z")
	m := &mes.Store{DB: c}
	routing := json.RawMessage(`[{"operation":"stampo","asset_id":1,"run_s":60}]`)
	o, err := m.CreateOrder(ctx, 1, &mes.OrderInput{Code: sp("P"), Quantity: fp(10), Routing: &routing}, "t", "", 0, "")
	must(t, err)
	op := id64(t, c, `SELECT id FROM production_order_operations WHERE order_id = $1`, o.ID)
	v, err := st.Create(ctx, 1, &CreateInput{Name: "p"}, "planner", now)
	must(t, err)
	tx, err := c.BeginTx(ctx, nil)
	must(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `SELECT 1 FROM production_orders WHERE id = $1 FOR UPDATE`, o.ID)
	must(t, err)
	done := make(chan error, 1)
	go func() {
		_, failed := st.Publish(ctx, 1, v.Plan.ID, "planner", now)
		done <- failed
	}()
	time.Sleep(200 * time.Millisecond)
	if _, err = tx.ExecContext(ctx, `SELECT 1 FROM production_order_operations WHERE id = $1 FOR UPDATE NOWAIT`, op); err != nil {
		t.Errorf("publishing holds the operation while it waits for the order: %v", err)
	}
	must(t, tx.Rollback())
	must(t, <-done)
}

// Saving a draft takes its orders before its rows: whoever holds an order
// and takes it out of the plans does not wait for the draft.
func TestADraftTakesTheOrdersFirst(t *testing.T) {
	st, c := testStore(t)
	ctx := context.Background()
	now := utc("2026-12-07T04:00:00Z")
	m := &mes.Store{DB: c}
	var orders, ops []int64
	for i := 0; i < 3; i++ {
		routing := json.RawMessage(`[{"operation":"stampo","asset_id":1,"run_s":60}]`)
		o, err := m.CreateOrder(ctx, 1, &mes.OrderInput{Code: sp(fmt.Sprint("P", i)), Quantity: fp(10), Routing: &routing}, "t", "", 0, "")
		must(t, err)
		orders = append(orders, o.ID)
		ops = append(ops, id64(t, c, `SELECT id FROM production_order_operations WHERE order_id = $1`, o.ID))
	}
	v, err := st.Create(ctx, 1, &CreateInput{Name: "p"}, "planner", now)
	must(t, err)
	for name, save := range map[string]func() error{
		"pinned": func() error { return st.Pin(ctx, 1, v.Plan.ID, OpKey(ops[2]), true, now) },
		"another draft": func() error {
			_, failed := st.Create(ctx, 1, &CreateInput{Name: "q"}, "planner", now)
			return failed
		},
	} {
		tx, err := c.BeginTx(ctx, nil)
		must(t, err)
		_, err = tx.ExecContext(ctx, `SELECT 1 FROM production_orders WHERE id = $1 FOR UPDATE`, orders[0])
		must(t, err)
		done := make(chan error, 1)
		go func() { done <- save() }()
		time.Sleep(300 * time.Millisecond)
		// (Taken out of the plans, and another order: neither waits.)
		_, err = tx.ExecContext(ctx, `SELECT 1 FROM sched_plan_ops WHERE operation_id = $1 FOR UPDATE NOWAIT`, ops[0])
		if err == nil {
			_, err = tx.ExecContext(ctx, `SELECT 1 FROM production_orders WHERE id = $1 FOR UPDATE NOWAIT`, orders[2])
		}
		if err != nil {
			t.Errorf("%s: a row held while the order is waited for: %v", name, err)
		}
		must(t, tx.Rollback())
		must(t, <-done)
	}
}

// Taken out of the only plan it was in, an order does not get the plan's end
// as its due date.
func TestThePlansEndIsNoDueDate(t *testing.T) {
	st, c := testStore(t)
	ctx := context.Background()
	now := utc("2026-12-07T04:00:00Z")
	m := &mes.Store{DB: c}
	routing := func(asset int) *json.RawMessage {
		r := json.RawMessage(fmt.Sprintf(`[{"operation":"stampo","asset_id":%d,"run_s":60}]`, asset))
		return &r
	}
	o, err := m.CreateOrder(ctx, 1, &mes.OrderInput{Code: sp("P"), Quantity: fp(10), Routing: routing(1)}, "t", "", 0, "")
	must(t, err)
	v, err := st.Create(ctx, 1, &CreateInput{Name: "p"}, "planner", now)
	must(t, err)
	_, err = st.Publish(ctx, 1, v.Plan.ID, "planner", now)
	must(t, err)
	_, err = m.UpdateOrder(ctx, 1, o.ID, &mes.OrderInput{Routing: routing(2)})
	must(t, err)
	later := utc("2026-12-07T12:00:00Z")
	next, err := st.Create(ctx, 1, &CreateInput{Name: "q"}, "planner", later)
	must(t, err)
	_, err = st.Publish(ctx, 1, next.Plan.ID, "planner", later)
	must(t, err)
	var due sql.NullTime
	must(t, c.QueryRowContext(ctx, `SELECT due_at FROM production_orders WHERE id = $1`, o.ID).Scan(&due))
	if due.Valid {
		t.Errorf("due %s: nobody asked for it by then", due.Time)
	}
}

// Its routing gives a planned operation another machine: it leaves the
// queue of the one it was planned on, and the next plan puts it on its own
// even if it was pinned.
func TestAnOperationGivenAnotherMachine(t *testing.T) {
	st, c := testStore(t)
	ctx := context.Background()
	now := utc("2026-12-07T04:00:00Z")
	m := &mes.Store{DB: c}
	must(t, st.SaveResource(ctx, 1, 1, ResourceInput{}))
	must(t, st.SaveResource(ctx, 1, 2, ResourceInput{}))
	routing := func(asset int) *json.RawMessage {
		r := json.RawMessage(fmt.Sprintf(`[{"operation":"stampo","asset_id":%d,"run_s":60}]`, asset))
		return &r
	}
	o, err := m.CreateOrder(ctx, 1, &mes.OrderInput{Code: sp("P"), Quantity: fp(10), Routing: routing(1)}, "t", "", 0, "")
	must(t, err)
	op := id64(t, c, `SELECT id FROM production_order_operations WHERE order_id = $1`, o.ID)
	v, err := st.Create(ctx, 1, &CreateInput{Name: "p"}, "planner", now)
	must(t, err)
	must(t, st.Pin(ctx, 1, v.Plan.ID, OpKey(op), true, now))
	_, err = st.Publish(ctx, 1, v.Plan.ID, "planner", now)
	must(t, err)
	_, err = m.UpdateOrder(ctx, 1, o.ID, &mes.OrderInput{Routing: routing(2)})
	must(t, err)
	if q, failed := st.Queue(ctx, 1, 1, now, 10); failed != nil || len(q) != 0 {
		t.Errorf("still in the queue of its old machine: %v %v", q, failed)
	}
	// (A row an earlier version left behind.)
	exec(t, c, `INSERT INTO sched_plan_ops (plan_id, org_id, op_key, order_id, operation_id, asset_id, start_at, end_at, pinned)
		VALUES ($1, 1, $2, $3, $4, 1, $5, $5::timestamptz + INTERVAL '10 minutes', true)`, v.Plan.ID, OpKey(op), o.ID, op, utc("2026-12-07T06:00:00Z"))
	next, err := st.Create(ctx, 1, &CreateInput{Name: "q", Replan: true}, "planner", now)
	must(t, err)
	if got := opOf(next, OpKey(op)); got.Resource != 2 {
		t.Errorf("planned again on machine %d", got.Resource)
	}
	_, err = st.Publish(ctx, 1, next.Plan.ID, "planner", now)
	must(t, err)
}

// The machine's counters are settings of it like the others; left out,
// they stay.
func TestResourceCounters(t *testing.T) {
	st, c := testStore(t)
	ctx := context.Background()
	exec(t, c, `INSERT INTO gateways (area_id, name) VALUES (1, 'PLC'), (2, 'PLC')`)
	exec(t, c, `INSERT INTO tags (gateway_id, alias) VALUES (1, 'pressa1'), (2, 'rival')`)
	must(t, st.SaveResource(ctx, 1, 1, ResourceInput{Counters: &mes.MachineCounters{GoodTagID: ip(1), CounterMax: 9999}}))
	must(t, st.SaveResource(ctx, 1, 1, ResourceInput{EfficiencyPct: 80}))
	if err := st.SaveResource(ctx, 1, 1, ResourceInput{EfficiencyPct: 50, Counters: &mes.MachineCounters{GoodTagID: ip(2)}}); err == nil {
		t.Error("the rival's tag accepted")
	}
	list, err := st.Machines(ctx, 1)
	must(t, err)
	if m := list[0]; m.EfficiencyPct != 80 || m.Counters.GoodTagID == nil || *m.Counters.GoodTagID != 1 || m.Counters.CounterMax != 9999 {
		t.Errorf("Pressa 1: %+v", m)
	}
}

// What an order has taken already is not asked of the warehouse again.
func TestMaterialsAlreadyTaken(t *testing.T) {
	st, c := testStore(t)
	ctx := context.Background()
	now := utc("2026-12-07T04:00:00Z")
	m := &mes.Store{DB: c}
	m.Now = func() time.Time { return now }
	o, err := m.CreateOrder(ctx, 1, &mes.OrderInput{Code: sp("M"), Quantity: fp(10), AssetID: ip(1), IdealCycleS: fp(60)}, "t", "", 0, "")
	must(t, err)
	must(t, st.SetMaterials(ctx, 1, o.ID, []Material{{Item: "RM", Quantity: 10, UOM: "kg"}}))
	lot, err := m.SaveLot(ctx, 1, 0, &mes.Lot{Code: "L", Item: "RM", Quantity: 10, UOM: "kg"})
	must(t, err)
	warning := func() string {
		t.Helper()
		v, failed := st.Create(ctx, 1, &CreateInput{Name: "p"}, "planner", now)
		must(t, failed)
		for _, x := range v.Conflicts {
			if x.Kind == "material" {
				return x.Message
			}
		}
		return ""
	}
	_, err = m.AddLink(ctx, 1, &mes.LinkInput{Kind: mes.LinkConsumed, OrderID: o.ID, LotID: lot.ID, Quantity: 6}, "op")
	must(t, err)
	if w := warning(); w != "" {
		t.Errorf("6 taken and 4 left of the 10 it needs: %s", w)
	}
	_, err = m.SaveLot(ctx, 1, lot.ID, &mes.Lot{Code: "L", Item: "RM", Quantity: 9, UOM: "kg"})
	must(t, err)
	if w := warning(); !strings.Contains(w, "needs 4 kg of RM, 3 on hand") {
		t.Errorf("6 taken and 3 left: %q", w)
	}
	// Expired, it cannot be taken: it is not on hand.
	past := "2026-12-06"
	_, err = m.SaveLot(ctx, 1, lot.ID, &mes.Lot{Code: "L", Item: "RM", Quantity: 10, UOM: "kg", ExpiryDate: &past})
	must(t, err)
	if w := warning(); !strings.Contains(w, "needs 4 kg of RM, 0 on hand") {
		t.Errorf("the rest expired: %q", w)
	}
}
