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
	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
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

// orderDates are an order's start, end and due date: "07T05:00 07T05:10 -".
func orderDates(t *testing.T, c *sql.DB, order int64) string {
	t.Helper()
	var d [3]sql.NullTime
	must(t, c.QueryRowContext(context.Background(), `SELECT planned_start, planned_end, due_at FROM production_orders WHERE id = $1`, order).
		Scan(&d[0], &d[1], &d[2]))
	out := make([]string, 0, len(d))
	for _, x := range d {
		is := "-"
		if x.Valid {
			is = x.Time.UTC().Format("02T15:04")
		}
		out = append(out, is)
	}
	return strings.Join(out, " ")
}

// queues are how many jobs machines 1 and 2 have in the published plan.
func queues(t *testing.T, st *Store, now time.Time) string {
	t.Helper()
	var n [2]int
	for i := range n {
		q, err := st.Queue(context.Background(), 1, i+1, now, 10)
		must(t, err)
		n[i] = len(q)
	}
	return fmt.Sprint(n[0], " ", n[1])
}

func publishAll(t *testing.T, st *Store, now time.Time) int64 {
	t.Helper()
	v, err := st.Create(context.Background(), 1, &CreateInput{Name: "p"}, "planner", now)
	must(t, err)
	_, err = st.Publish(context.Background(), 1, v.Plan.ID, "planner", now)
	must(t, err)
	return v.Plan.ID
}

// An order without a routing is planned itself: given another machine, or a
// routing, it leaves the plan it is in.
func TestAnOrderWithoutARoutingLeavesThePlan(t *testing.T) {
	st, c := testStore(t)
	ctx := context.Background()
	now := utc("2026-12-07T04:00:00Z")
	m := &mes.Store{DB: c}
	routing := json.RawMessage(`[{"operation":"stampo","asset_id":2,"run_s":60}]`)
	for _, x := range []struct {
		name         string
		in           mes.OrderInput
		dates, where string
	}{
		{"another quantity", mes.OrderInput{Quantity: fp(20)}, "07T05:00 07T05:10 -", "1 0"},
		{"another machine", mes.OrderInput{AssetID: ip(2)}, "- - -", "0 0"},
		{"a routing", mes.OrderInput{Routing: &routing}, "- - -", "0 0"},
	} {
		o, err := m.CreateOrder(ctx, 1, &mes.OrderInput{Code: sp(x.name), Quantity: fp(10), AssetID: ip(1), IdealCycleS: fp(60)}, "t", "", 0, "")
		must(t, err)
		publishAll(t, st, now)
		if got := orderDates(t, c, o.ID) + ", " + queues(t, st, now); got != "07T05:00 07T05:10 -, 1 0" {
			t.Fatalf("%s: published %s", x.name, got)
		}
		_, err = m.UpdateOrder(ctx, 1, o.ID, &x.in)
		must(t, err)
		if got := orderDates(t, c, o.ID) + ", " + queues(t, st, now); got != x.dates+", "+x.where {
			t.Errorf("%s: %s, want %s, %s", x.name, got, x.dates, x.where)
		}
		must(t, m.DeleteOrder(ctx, 1, o.ID))
	}
}

// An order the new plan has no place for loses the dates of the one before.
func TestLeftOutOfTheNewPlan(t *testing.T) {
	st, c := testStore(t)
	ctx := context.Background()
	now := utc("2026-12-07T04:00:00Z")
	m := &mes.Store{DB: c}
	must(t, st.SaveResource(ctx, 1, 1, ResourceInput{}))
	must(t, st.SaveResource(ctx, 1, 2, ResourceInput{}))
	routing := json.RawMessage(`[{"operation":"stampo","asset_id":1,"run_s":60}]`)
	o, err := m.CreateOrder(ctx, 1, &mes.OrderInput{Code: sp("P"), Quantity: fp(10), Routing: &routing}, "t", "", 0, "")
	must(t, err)
	other, err := m.CreateOrder(ctx, 1, &mes.OrderInput{Code: sp("Q"), Quantity: fp(10), AssetID: ip(2), IdealCycleS: fp(60)}, "t", "", 0, "")
	must(t, err)
	first := publishAll(t, st, now)
	planned := orderDates(t, c, o.ID)
	inactive := false
	must(t, st.SaveResource(ctx, 1, 1, ResourceInput{Active: &inactive}))
	publishAll(t, st, now)
	if got := orderDates(t, c, o.ID); got != "- - -" {
		t.Errorf("left out: %s", got)
	}
	var op sql.NullTime
	must(t, c.QueryRowContext(ctx, `SELECT planned_start FROM production_order_operations WHERE order_id = $1`, o.ID).Scan(&op))
	if op.Valid {
		t.Errorf("its operation: %s", op.Time)
	}
	if got := orderDates(t, c, other.ID); got != "07T05:00 07T05:10 -" {
		t.Errorf("the one it has: %s", got)
	}
	// Nor is the end of a plan that is gone its due date.
	must(t, st.Delete(ctx, 1, first))
	active := true
	must(t, st.SaveResource(ctx, 1, 1, ResourceInput{Active: &active}))
	publishAll(t, st, now)
	if got := orderDates(t, c, o.ID); got != planned {
		t.Errorf("planned again: %s, want %s", got, planned)
	}
}

// An order in the published plan is given another end by its ERP, or an end
// alone: it is when it is due, its dates are the plan's.
func TestAnEndGivenToAPlannedOrderIsItsDueDate(t *testing.T) {
	st, c := testStore(t)
	ctx := context.Background()
	now := utc("2026-12-07T04:00:00Z")
	m := &mes.Store{DB: c}
	day := func(d string) *time.Time { x := utc("2026-12-" + d + "T00:00:00Z"); return &x }
	routing := json.RawMessage(`[{"operation":"stampo","asset_id":1,"run_s":60}]`)
	elsewhere := json.RawMessage(`[{"operation":"stampo","asset_id":2,"run_s":60}]`)
	order := func(code string, end *time.Time) int64 {
		o, err := m.CreateOrder(ctx, 1, &mes.OrderInput{Code: &code, Quantity: fp(10), Routing: &routing, PlannedEnd: end}, "t", "", 0, "")
		must(t, err)
		return o.ID
	}
	late := order("P", day("05"))
	publishAll(t, st, now)
	for _, x := range []struct {
		name string
		in   mes.OrderInput
		want string
		bad  bool
	}{
		{"the same end", mes.OrderInput{Quantity: fp(20), PlannedEnd: day("05")}, "07T05:00 07T05:10 05T00:00", false},
		{"another end", mes.OrderInput{PlannedEnd: day("06")}, "07T05:00 07T05:10 06T00:00", false},
		{"both", mes.OrderInput{PlannedStart: day("08"), PlannedEnd: day("09")}, "08T00:00 09T00:00 06T00:00", false},
		{"both, the wrong way round", mes.OrderInput{PlannedStart: day("09"), PlannedEnd: day("08")}, "08T00:00 09T00:00 06T00:00", true},
		{"an end, out of the plan", mes.OrderInput{Routing: &elsewhere, PlannedEnd: day("04")}, "- 04T00:00 04T00:00", false},
		{"an end, in no plan now", mes.OrderInput{PlannedEnd: day("10")}, "- 10T00:00 10T00:00", false},
		{"the same, due since when the planner said", mes.OrderInput{PlannedEnd: day("10")}, "- 10T00:00 12T00:00", false},
	} {
		if strings.HasPrefix(x.name, "the same, due") {
			must(t, st.SetOrderTerms(ctx, 1, late, OrderTerms{DueAt: day("12")}))
		}
		if _, err := m.UpdateOrder(ctx, 1, late, &x.in); mes.IsValidation(err) != x.bad || (err != nil && !x.bad) {
			t.Errorf("%s: %v", x.name, err)
		}
		if got := orderDates(t, c, late); got != x.want {
			t.Errorf("%s: %s, want %s", x.name, got, x.want)
		}
	}
	// The ERP sends the order again, with both its dates.
	cc, err := m.SaveConnector(ctx, 1, 0, &mes.Connector{Name: "Gestionale", Kind: "csv", Enabled: true, Mapping: erp.Mapping{Orders: map[string]string{
		"code": "code", "quantity": "quantity", "planned_start": "from", "planned_end": "to"}}})
	must(t, err)
	csv := func(quantity string) *mes.RunResult {
		r, failed := m.ImportCSV(ctx, 1, cc, strings.NewReader("code;quantity;from;to\nE;"+quantity+";2026-12-03T00:00:00Z;2026-12-20T00:00:00Z\n"), "erp")
		must(t, failed)
		return r
	}
	if r := csv("10"); r.Created != 1 || r.Errors != 0 {
		t.Fatalf("imported: %+v", r)
	}
	exec(t, c, `UPDATE production_orders SET asset_id = 2, ideal_cycle_s = 60 WHERE code = 'E'`)
	must(t, m.DeleteOrder(ctx, 1, late))
	publishAll(t, st, now)
	sent := id64(t, c, `SELECT id FROM production_orders WHERE code = 'E'`)
	if got := orderDates(t, c, sent); got != "07T05:00 07T05:10 20T00:00" {
		t.Fatalf("published: %s", got)
	}
	if r := csv("20"); r.Updated != 1 || r.Errors != 0 {
		t.Fatalf("imported again: %+v", r)
	}
	if got := orderDates(t, c, sent); got != "07T05:00 07T05:10 20T00:00" {
		t.Errorf("sent again: %s", got)
	}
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
