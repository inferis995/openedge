package mes

import (
	"context"
	"database/sql"
	"math"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
)

// What an order's operations are while it has not started: made from its
// routing, changed in place when the order or its routing changes (the
// plan, the alternatives, the custom values stay with an operation that
// stays), and moved to the machine the published plan chose.

// MachineCounters are the counters of a machine: what an operation the plan
// moved there counts with (its routing's are of the routing's machine, its
// order's of the order's), or one that has none of its own.
type MachineCounters struct {
	GoodTagID  *int    `json:"good_tag_id"`
	TotalTagID *int    `json:"total_tag_id"`
	ScrapTagID *int    `json:"scrap_tag_id"`
	CounterMax float64 `json:"counter_max"`
}

func (c *MachineCounters) any() bool {
	return c.GoodTagID != nil || c.TotalTagID != nil || c.ScrapTagID != nil
}

// countersOn are the counters of a step on a machine (nil: none chosen
// yet): the step's own, unless it was moved away from the machine they are
// of; the order's on the order's machine; the machine's.
func countersOn(o *Order, st *RoutingStep, asset *int, machines map[int]MachineCounters) MachineCounters {
	own := MachineCounters{st.GoodTagID, st.TotalTagID, st.ScrapTagID, st.CounterMax}
	moved := st.AssetID != nil && !sameInt(asset, st.AssetID)
	if own.any() && !moved {
		return own
	}
	if asset == nil {
		return MachineCounters{}
	}
	if order := (MachineCounters{o.GoodTagID, o.TotalTagID, o.ScrapTagID, o.CounterMax}); order.any() && sameInt(asset, o.AssetID) {
		if !moved && st.CounterMax > 0 {
			order.CounterMax = st.CounterMax
		}
		return order
	}
	return machines[*asset]
}

// withLiveTags are the steps without the tags that were deleted since: a
// routing keeps their numbers, no foreign key clears them there.
func withLiveTags(ctx context.Context, q querier, steps []RoutingStep) ([]RoutingStep, error) {
	named := []int{}
	for i := range steps {
		for _, tag := range []*int{steps[i].GoodTagID, steps[i].TotalTagID, steps[i].ScrapTagID} {
			if tag != nil {
				named = append(named, *tag)
			}
		}
	}
	if len(named) == 0 {
		return steps, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT id FROM tags WHERE id = ANY($1)`, pq.Array(named))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	live := map[int]bool{}
	for rows.Next() {
		var id int
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		live[id] = true
	}
	out := append([]RoutingStep(nil), steps...)
	for i := range out {
		for _, tag := range []**int{&out[i].GoodTagID, &out[i].TotalTagID, &out[i].ScrapTagID} {
			if *tag != nil && !live[**tag] {
				*tag = nil
			}
		}
	}
	return out, rows.Err()
}

// machineCounters reads the counters of the organization's machines.
func machineCounters(ctx context.Context, q querier, org int) (map[int]MachineCounters, error) {
	rows, err := q.QueryContext(ctx, `SELECT asset_id, good_tag_id, total_tag_id, scrap_tag_id, counter_max FROM machine_counters WHERE org_id = $1`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int]MachineCounters{}
	for rows.Next() {
		var asset int
		var good, total, scrap sql.NullInt64
		var c MachineCounters
		if err := rows.Scan(&asset, &good, &total, &scrap, &c.CounterMax); err != nil {
			return nil, err
		}
		c.GoodTagID, c.TotalTagID, c.ScrapTagID = intPtr(good), intPtr(total), intPtr(scrap)
		out[asset] = c
	}
	return out, rows.Err()
}

// MachineCounters lists the counters given to the organization's machines.
func (s *Store) MachineCounters(ctx context.Context, org int) (map[int]MachineCounters, error) {
	return machineCounters(ctx, s.DB, org)
}

// SetMachineCounters gives a machine its counters. The operations waiting
// on it that count with the machine's take the new ones.
func (s *Store) SetMachineCounters(ctx context.Context, org, asset int, c MachineCounters) error {
	if err := s.assetOf(ctx, org, asset); err != nil {
		return err
	}
	if c.CounterMax < 0 || math.IsNaN(c.CounterMax) || math.IsInf(c.CounterMax, 0) {
		return invalid("counter_max must be zero or more")
	}
	for _, tag := range []**int{&c.GoodTagID, &c.TotalTagID, &c.ScrapTagID} {
		if *tag != nil && **tag <= 0 {
			*tag = nil
		}
		if *tag != nil {
			if err := s.tagOf(ctx, org, **tag); err != nil {
				return err
			}
		}
	}
	for range 10 {
		if done, err := s.setMachineCounters(ctx, org, asset, &c); err != nil || done {
			return err
		}
	}
	return &ConflictError{Msg: "operations keep arriving on the machine: try again"}
}

// setMachineCounters is false when operations of orders it did not hold
// arrived on the machine while it waited: whoever starts one holds its order
// and waits for the machine, so nothing is written and it is to be done again.
func (s *Store) setMachineCounters(ctx context.Context, org, asset int, c *MachineCounters) (bool, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	// Orders, then operations, as everywhere.
	const waitingThere = ` FROM production_order_operations WHERE org_id = $1 AND asset_id = $2 AND status IN ('pending','ready')`
	held, err := intSet(tx.QueryContext(ctx, `SELECT id FROM production_orders WHERE id IN (SELECT order_id`+waitingThere+`) ORDER BY id FOR UPDATE`,
		org, asset))
	if err != nil {
		return false, err
	}
	// Then the machine: who is putting operations on it (holdMachines) has
	// put them there, and those take the new ones too.
	if err = lockMachine(ctx, tx, asset); err != nil {
		return false, err
	}
	orders, err := intSet(tx.QueryContext(ctx, `SELECT order_id`+waitingThere, org, asset))
	if err != nil {
		return false, err
	}
	for id := range orders {
		if !held[id] {
			return false, nil
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO machine_counters (asset_id, org_id, good_tag_id, total_tag_id, scrap_tag_id, counter_max)
		VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (asset_id) DO UPDATE SET good_tag_id = $3, total_tag_id = $4, scrap_tag_id = $5,
		counter_max = $6, updated_at = NOW()`,
		asset, org, nullInt(c.GoodTagID), nullInt(c.TotalTagID), nullInt(c.ScrapTagID), c.CounterMax); err != nil {
		return false, err
	}
	ops, err := intSet(tx.QueryContext(ctx, `SELECT id`+waitingThere, org, asset))
	if err != nil {
		return false, err
	}
	there := map[int64]int{}
	for op := range ops {
		there[op] = asset
	}
	if err = MoveOperations(ctx, tx, org, there); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// intSet reads a query of ids.
func intSet(rows *sql.Rows, err error) (map[int64]bool, error) {
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// holdMachines keeps the counters of the machines operations are about to go
// to as they are until those are there.
func holdMachines(ctx context.Context, q querier, assets []int) error {
	_, err := q.ExecContext(ctx, `SELECT 1 FROM assets WHERE id = ANY($1) ORDER BY id FOR SHARE`, pq.Array(assets))
	return err
}

// MoveOperations puts operations that have not started on the machines a
// published plan chose, in its transaction: each counts with the counters
// of where it goes, not of where it was. One that is there already gets
// them again: it may have been moved, or its tags deleted, before.
func MoveOperations(ctx context.Context, tx *sql.Tx, org int, to map[int64]int) error {
	ids := make([]int64, 0, len(to))
	for id := range to {
		ids = append(ids, id)
	}
	rows, err := tx.QueryContext(ctx, `SELECT op.id, op.position, o.id, o.asset_id, o.good_tag_id, o.total_tag_id, o.scrap_tag_id,
			o.counter_max, o.routing
		FROM production_order_operations op JOIN production_orders o ON o.id = op.order_id
		WHERE op.org_id = $1 AND op.id = ANY($2) AND op.status IN ('pending','ready') ORDER BY op.id`, org, pq.Array(ids))
	if err != nil {
		return err
	}
	type moving struct {
		op    int64
		pos   int
		order *Order
	}
	var list []moving
	orders := map[int64]*Order{}
	for rows.Next() {
		var m moving
		var o Order
		var asset, good, total, scrap sql.NullInt64
		if err = rows.Scan(&m.op, &m.pos, &o.ID, &asset, &good, &total, &scrap, &o.CounterMax, &o.Routing); err != nil {
			_ = rows.Close()
			return err
		}
		if orders[o.ID] == nil {
			o.AssetID, o.GoodTagID, o.TotalTagID, o.ScrapTagID = intPtr(asset), intPtr(good), intPtr(total), intPtr(scrap)
			o.steps, _ = ParseRouting(o.Routing)
			orders[o.ID] = &o
		}
		m.order = orders[o.ID]
		list = append(list, m)
	}
	if err = rows.Err(); err != nil || len(list) == 0 {
		return err
	}
	assets := make([]int, 0, len(to))
	for _, asset := range to {
		assets = append(assets, asset)
	}
	if err = holdMachines(ctx, tx, assets); err != nil {
		return err
	}
	machines, err := machineCounters(ctx, tx, org)
	if err != nil {
		return err
	}
	for _, o := range orders {
		if o.steps, err = withLiveTags(ctx, tx, o.steps); err != nil {
			return err
		}
	}
	for _, m := range list {
		asset := to[m.op]
		st := &RoutingStep{}
		if m.pos >= 1 && m.pos <= len(m.order.steps) {
			st = &m.order.steps[m.pos-1]
		}
		c := countersOn(m.order, st, &asset, machines)
		if _, err = tx.ExecContext(ctx, `UPDATE production_order_operations SET asset_id = $2, good_tag_id = $3, total_tag_id = $4,
			scrap_tag_id = $5, counter_max = $6, updated_at = NOW()
			WHERE id = $1 AND (asset_id, good_tag_id, total_tag_id, scrap_tag_id, counter_max) IS DISTINCT FROM ($2::int, $3::int, $4::int, $5::int, $6::float8)`,
			m.op, asset, nullInt(c.GoodTagID), nullInt(c.TotalTagID), nullInt(c.ScrapTagID), c.CounterMax); err != nil {
			return err
		}
	}
	return nil
}

// madeOperation is an operation as it is before its order changes.
type madeOperation struct {
	id       int64
	position int
	seq      int
	name     string
	asset    *int
	taken    bool
}

// matchOperations finds, for each step, the operation it already is: the
// one with its number and name, else with its name, else with its number;
// nil for a new one.
func matchOperations(made []*madeOperation, steps []RoutingStep) []*madeOperation {
	out := make([]*madeOperation, len(steps))
	for _, same := range []func(*madeOperation, *RoutingStep) bool{
		func(m *madeOperation, st *RoutingStep) bool { return m.seq == st.Step && m.name == st.Operation },
		func(m *madeOperation, st *RoutingStep) bool { return m.name == st.Operation },
		func(m *madeOperation, st *RoutingStep) bool { return m.seq == st.Step },
	} {
		for i := range steps {
			if out[i] != nil {
				continue
			}
			for _, m := range made {
				if !m.taken && same(m, &steps[i]) {
					m.taken, out[i] = true, m
					break
				}
			}
		}
	}
	return out
}

func madeOperations(ctx context.Context, q querier, order int64) ([]*madeOperation, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, position, seq, name, asset_id FROM production_order_operations
		WHERE order_id = $1 ORDER BY position`, order)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []*madeOperation
	for rows.Next() {
		var m madeOperation
		var asset sql.NullInt64
		if err := rows.Scan(&m.id, &m.position, &m.seq, &m.name, &asset); err != nil {
			return nil, err
		}
		m.asset = intPtr(asset)
		out = append(out, &m)
	}
	return out, rows.Err()
}

// makeOperations brings the operations of an order that has not started to
// its routing (steps; before is what the routing was). An operation that
// stays is changed in place: it keeps its plan, its alternatives and,
// unless the step asks for another, the machine the plan chose. One that
// gets another machine is to be planned again.
func makeOperations(ctx context.Context, q querier, o *Order, steps, before []RoutingStep) error {
	made, err := madeOperations(ctx, q, o.ID)
	if err != nil {
		return err
	}
	var assets []int
	for i := range steps {
		if steps[i].AssetID != nil {
			assets = append(assets, *steps[i].AssetID)
		}
	}
	for _, m := range made {
		if m.asset != nil {
			assets = append(assets, *m.asset)
		}
	}
	if err = holdMachines(ctx, q, assets); err != nil {
		return err
	}
	machines, err := machineCounters(ctx, q, o.OrgID)
	if err != nil {
		return err
	}
	if steps, err = withLiveTags(ctx, q, steps); err != nil {
		return err
	}
	match := matchOperations(made, steps)
	if err = clearOperations(ctx, q, o.ID, made); err != nil {
		return err
	}
	stages := Stages(steps)
	for i := range steps {
		st, m := &steps[i], match[i]
		asset := st.AssetID
		if m != nil {
			if asset, err = keepMachine(ctx, q, m, st, before); err != nil {
				return err
			}
		}
		qty := o.Quantity
		if st.Quantity != nil {
			qty = *st.Quantity
		}
		c := countersOn(o, st, asset, machines)
		args := []interface{}{i + 1, st.Step, stages[i], st.Operation, st.WorkCenter, nullInt(asset), st.SetupS, st.RunS, qty,
			nullInt(c.GoodTagID), nullInt(c.TotalTagID), nullInt(c.ScrapTagID), c.CounterMax, st.ExternalRef,
			customfields.Encode(st.Custom)}
		if m == nil {
			_, err = q.ExecContext(ctx, `INSERT INTO production_order_operations (position, seq, stage, name, work_center, asset_id,
				setup_time_s, run_time_s, quantity, good_tag_id, total_tag_id, scrap_tag_id, counter_max, external_ref, custom, org_id, order_id)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`, append(args, o.OrgID, o.ID)...)
		} else {
			// The custom values given to it since stay, unless the routing
			// just given brings its own.
			_, err = q.ExecContext(ctx, `UPDATE production_order_operations SET position = $1, seq = $2, stage = $3, name = $4, work_center = $5,
				asset_id = $6, setup_time_s = $7, run_time_s = $8, quantity = $9, good_tag_id = $10, total_tag_id = $11, scrap_tag_id = $12,
				counter_max = $13, external_ref = $14, custom = CASE WHEN $16 THEN $15::jsonb ELSE custom END,
				status = CASE WHEN $17 THEN status ELSE 'pending' END, updated_at = NOW() WHERE id = $18`,
				append(args, o.routingSet && len(st.Custom) > 0, stages[i] == stages[0], m.id)...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// unplan takes an operation that goes to another machine out of the plans
// that are not history: they have it where it cannot be done any more.
func unplan(ctx context.Context, q querier, op int64) error {
	if _, err := q.ExecContext(ctx, `UPDATE production_order_operations SET planned_start = NULL, planned_end = NULL WHERE id = $1`, op); err != nil {
		return err
	}
	if plans, err := havePlans(ctx, q); err != nil || !plans {
		return err
	}
	_, err := q.ExecContext(ctx, `DELETE FROM sched_plan_ops WHERE operation_id = $1
		AND plan_id IN (SELECT id FROM sched_plans WHERE status <> 'archived')`, op)
	return err
}

// havePlans: false on a database the scheduling module never touched.
func havePlans(ctx context.Context, q querier) (plans bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT to_regclass('sched_plan_ops') IS NOT NULL`).Scan(&plans)
	return plans, err
}

// unplanOrder takes an order without a routing, which is planned itself, out
// of the plans that are not history, as unplan does an operation.
func unplanOrder(ctx context.Context, q querier, order int64) error {
	if plans, err := havePlans(ctx, q); err != nil || !plans {
		return err
	}
	_, err := q.ExecContext(ctx, `DELETE FROM sched_plan_ops WHERE order_id = $1 AND operation_id IS NULL
		AND plan_id IN (SELECT id FROM sched_plans WHERE status <> 'archived')`, order)
	return err
}

// planning is what plans have of an order: now, the published one has
// something of it and gave it its dates; due, when it is due is written apart
// from them (due_at), as it is once a plan is published with it.
type planning struct{ now, due bool }

func plansOf(ctx context.Context, q querier, order int64) (p planning, err error) {
	if plans, perr := havePlans(ctx, q); perr != nil || !plans {
		return p, perr
	}
	err = q.QueryRowContext(ctx, `SELECT COALESCE(BOOL_OR(s.status = 'published'), FALSE), COUNT(s.id) > 0 OR BOOL_OR(o.due_at IS NOT NULL)
		FROM production_orders o LEFT JOIN sched_plan_ops p ON p.order_id = o.id
		LEFT JOIN sched_plans s ON s.id = p.plan_id AND s.status <> 'draft' WHERE o.id = $1 GROUP BY o.id`, order).Scan(&p.now, &p.due)
	return p, err
}

// clearPlan clears the dates the published plan gave an order, when a change
// has left nothing of it there: its end would be read as a due date. The
// dates the change gives stay.
func clearPlan(ctx context.Context, q querier, order int64, in *OrderInput) error {
	if p, err := plansOf(ctx, q, order); err != nil || p.now {
		return err
	}
	_, err := q.ExecContext(ctx, `UPDATE production_orders SET planned_start = $2, planned_end = $3 WHERE id = $1`,
		order, in.PlannedStart, in.PlannedEnd)
	return err
}

// keepMachine answers the machine an operation is on after its step changed
// (before is what the routing was): the one the plan chose, unless the step
// asks for another; then it leaves the plan.
func keepMachine(ctx context.Context, q querier, m *madeOperation, st *RoutingStep, before []RoutingStep) (*int, error) {
	asset, was := st.AssetID, &RoutingStep{}
	if m.position <= len(before) {
		was = &before[m.position-1]
		if sameInt(st.AssetID, was.AssetID) && st.WorkCenter == was.WorkCenter {
			asset = m.asset
		}
	}
	if !sameInt(asset, m.asset) || (asset == nil && st.WorkCenter != was.WorkCenter) {
		if err := unplan(ctx, q, m.id); err != nil {
			return nil, err
		}
	}
	if sameInt(asset, m.asset) && sameInt(st.AssetID, was.AssetID) {
		return asset, nil
	}
	// Neither its machine nor the one its routing named is an alternative of it.
	_, err := q.ExecContext(ctx, `UPDATE production_order_operations SET
		alt_asset_ids = array_remove(array_remove(alt_asset_ids, $2::int), $3::int) WHERE id = $1`, m.id, nullInt(asset), nullInt(was.AssetID))
	return asset, err
}

// clearOperations removes the operations no step is, and frees the
// positions of the others.
func clearOperations(ctx context.Context, q querier, order int64, made []*madeOperation) error {
	if len(made) == 0 {
		return nil
	}
	kept := []int64{}
	for _, m := range made {
		if m.taken {
			kept = append(kept, m.id)
		}
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM production_order_operations WHERE order_id = $1 AND id <> ALL($2)`, order, pq.Array(kept)); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `UPDATE production_order_operations SET position = -position WHERE order_id = $1`, order)
	return err
}

// holdOrder locks an order whose change was prepared on what it was (o) and
// answers what it is: one that started (or ended) meanwhile is not changed.
func holdOrder(ctx context.Context, tx *sql.Tx, o *Order) (*Order, error) {
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM production_orders WHERE id = $1 FOR UPDATE`, o.ID); err != nil {
		return nil, err
	}
	now, err := scanOrder(tx.QueryRowContext(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.id = $1 AND o.org_id = $2`, o.ID, o.OrgID))
	if err != nil {
		return nil, notFound(err)
	}
	if waiting(now.Status) != waiting(o.Status) {
		return nil, &ConflictError{Msg: "order " + o.Code + " is " + now.Status + " now: read it again"}
	}
	now.plans, err = plansOf(ctx, tx, o.ID)
	return now, err // released meanwhile, its first stage is to be ready
}

// waiting: an order in this state has not started.
func waiting(status string) bool { return status == StatusPlanned || status == StatusReleased }
