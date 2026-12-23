package mes

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
)

// What an order's operations are while it has not started: made from its
// routing, changed in place when the order or its routing changes (the
// plan, the alternatives, the custom values stay with an operation that
// stays), and moved to the machine the published plan chose.

// MachineCounters are the counters of a machine: what an operation counts
// with when neither its routing nor its order gives it some.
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
// on it that count with the ones it had, or with none, take the new ones.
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
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `UPDATE production_order_operations op SET good_tag_id = $3, total_tag_id = $4, scrap_tag_id = $5,
			counter_max = $6, updated_at = NOW()
		WHERE op.org_id = $1 AND op.asset_id = $2 AND op.status IN ('pending','ready')
		  AND ((op.good_tag_id IS NULL AND op.total_tag_id IS NULL AND op.scrap_tag_id IS NULL)
		    OR EXISTS (SELECT 1 FROM machine_counters m WHERE m.asset_id = $2 AND m.good_tag_id IS NOT DISTINCT FROM op.good_tag_id
		      AND m.total_tag_id IS NOT DISTINCT FROM op.total_tag_id AND m.scrap_tag_id IS NOT DISTINCT FROM op.scrap_tag_id))`,
		org, asset, nullInt(c.GoodTagID), nullInt(c.TotalTagID), nullInt(c.ScrapTagID), c.CounterMax); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO machine_counters (asset_id, org_id, good_tag_id, total_tag_id, scrap_tag_id, counter_max)
		VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (asset_id) DO UPDATE SET good_tag_id = $3, total_tag_id = $4, scrap_tag_id = $5,
		counter_max = $6, updated_at = NOW()`,
		asset, org, nullInt(c.GoodTagID), nullInt(c.TotalTagID), nullInt(c.ScrapTagID), c.CounterMax); err != nil {
		return err
	}
	return tx.Commit()
}

// MoveOperations puts operations that have not started on the machines a
// published plan chose, in its transaction: each counts with the counters
// of where it goes, not of where it was.
func MoveOperations(ctx context.Context, tx *sql.Tx, org int, to map[int64]int) error {
	ids := make([]int64, 0, len(to))
	for id := range to {
		ids = append(ids, id)
	}
	rows, err := tx.QueryContext(ctx, `SELECT op.id, op.position, op.asset_id, o.id, o.asset_id, o.good_tag_id, o.total_tag_id, o.scrap_tag_id,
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
		var from, asset, good, total, scrap sql.NullInt64
		if err = rows.Scan(&m.op, &m.pos, &from, &o.ID, &asset, &good, &total, &scrap, &o.CounterMax, &o.Routing); err != nil {
			_ = rows.Close()
			return err
		}
		if from.Valid && int(from.Int64) == to[m.op] {
			continue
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
	machines, err := machineCounters(ctx, tx, org)
	if err != nil {
		return err
	}
	for _, m := range list {
		asset := to[m.op]
		st := &RoutingStep{}
		if m.pos >= 1 && m.pos <= len(m.order.steps) {
			st = &m.order.steps[m.pos-1]
		}
		c := countersOn(m.order, st, &asset, machines)
		if _, err = tx.ExecContext(ctx, `UPDATE production_order_operations SET asset_id = $2, good_tag_id = $3, total_tag_id = $4,
			scrap_tag_id = $5, counter_max = $6, updated_at = NOW() WHERE id = $1`,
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
// unless the step asks for another, the machine the plan chose.
func makeOperations(ctx context.Context, q querier, o *Order, steps, before []RoutingStep) error {
	made, err := madeOperations(ctx, q, o.ID)
	if err != nil {
		return err
	}
	machines, err := machineCounters(ctx, q, o.OrgID)
	if err != nil {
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
		if m != nil && m.position <= len(before) {
			if was := &before[m.position-1]; sameInt(st.AssetID, was.AssetID) && st.WorkCenter == was.WorkCenter {
				asset = m.asset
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

// holdOrder locks an order whose change was prepared on what it was: one
// that started (or ended) meanwhile is not changed.
func holdOrder(ctx context.Context, tx *sql.Tx, o *Order) error {
	var status string
	err := tx.QueryRowContext(ctx, `SELECT status FROM production_orders WHERE id = $1 AND org_id = $2 FOR UPDATE`, o.ID, o.OrgID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if waiting(status) != waiting(o.Status) {
		return &ConflictError{Msg: "order " + o.Code + " is " + status + " now: read it again"}
	}
	o.Status = status // released meanwhile, its first stage is to be ready
	return nil
}

// waiting: an order in this state has not started.
func waiting(status string) bool { return status == StatusPlanned || status == StatusReleased }
