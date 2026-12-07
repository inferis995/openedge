package mes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
)

// Operation is one operation of an order's routing, as it is executed.
type Operation struct {
	ID          int64      `json:"id"`
	OrderID     int64      `json:"order_id"`
	OrderCode   string     `json:"order_code,omitempty"`
	Position    int        `json:"position"`
	Seq         int        `json:"seq"`
	Stage       int        `json:"stage"`
	Name        string     `json:"name"`
	WorkCenter  string     `json:"work_center,omitempty"`
	AssetID     *int       `json:"asset_id,omitempty"`
	AssetName   string     `json:"asset_name,omitempty"`
	SetupS      float64    `json:"setup_s"`
	RunS        float64    `json:"run_s"`
	Quantity    float64    `json:"quantity"`
	Status      string     `json:"status"`
	Good        float64    `json:"good_qty"`
	Scrap       float64    `json:"scrap_qty"`
	GoodTagID   *int       `json:"good_tag_id,omitempty"`
	TotalTagID  *int       `json:"total_tag_id,omitempty"`
	ScrapTagID  *int       `json:"scrap_tag_id,omitempty"`
	CounterMax  float64    `json:"counter_max"`
	ExternalRef string     `json:"external_ref,omitempty"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	// Progress is good over the operation's quantity, %.
	Progress float64 `json:"progress"`
	// Last: the operation is of the routing's last stage (its completion
	// completes the order).
	Last bool `json:"last"`
	// Custom are the operation's custom fields (every value stored; a
	// handler keeps those the caller's role sees).
	Custom map[string]interface{} `json:"custom"`
}

const opCols = `op.id, op.order_id, o.code, op.position, op.seq, op.stage, op.name, op.work_center, op.asset_id, COALESCE(a.name, ''),
	op.setup_time_s, op.run_time_s, op.quantity, op.status, op.good_qty, op.scrap_qty, op.good_tag_id, op.total_tag_id,
	op.scrap_tag_id, op.counter_max, op.external_ref, op.started_at, op.completed_at,
	op.stage = (SELECT MAX(x.stage) FROM production_order_operations x WHERE x.order_id = op.order_id), op.custom`

const opFrom = ` FROM production_order_operations op JOIN production_orders o ON o.id = op.order_id
	LEFT JOIN assets a ON a.id = op.asset_id `

func scanOperation(sc interface{ Scan(...interface{}) error }) (*Operation, error) {
	var op Operation
	var asset, good, total, scrap sql.NullInt64
	var st, co sql.NullTime
	var custom []byte
	if err := sc.Scan(&op.ID, &op.OrderID, &op.OrderCode, &op.Position, &op.Seq, &op.Stage, &op.Name, &op.WorkCenter, &asset,
		&op.AssetName, &op.SetupS, &op.RunS, &op.Quantity, &op.Status, &op.Good, &op.Scrap, &good, &total, &scrap, &op.CounterMax,
		&op.ExternalRef, &st, &co, &op.Last, &custom); err != nil {
		return nil, err
	}
	op.Custom = customfields.Decode(custom)
	op.AssetID, op.GoodTagID, op.TotalTagID, op.ScrapTagID = intPtr(asset), intPtr(good), intPtr(total), intPtr(scrap)
	op.StartedAt, op.CompletedAt = timePtr(st), timePtr(co)
	if op.Quantity > 0 {
		op.Progress = math.Min(100, 100*op.Good/op.Quantity)
	}
	return &op, nil
}

// Operations lists an order's operations in routing order.
func (s *Store) Operations(ctx context.Context, org int, orderID int64) ([]Operation, error) {
	return s.queryOperations(ctx, s.DB, `WHERE op.order_id = $1 AND op.org_id = $2 ORDER BY op.position`, orderID, org)
}

type querier interface {
	QueryContext(ctx context.Context, q string, args ...interface{}) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, q string, args ...interface{}) *sql.Row
	ExecContext(ctx context.Context, q string, args ...interface{}) (sql.Result, error)
}

func (s *Store) queryOperations(ctx context.Context, q querier, where string, args ...interface{}) ([]Operation, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+opCols+opFrom+where, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Operation{}
	for rows.Next() {
		op, err := scanOperation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *op)
	}
	return out, rows.Err()
}

// GetOperation reads one operation of an order.
func (s *Store) GetOperation(ctx context.Context, org int, orderID, opID int64) (*Operation, error) {
	op, err := scanOperation(s.DB.QueryRowContext(ctx, `SELECT `+opCols+opFrom+` WHERE op.id = $1 AND op.order_id = $2 AND op.org_id = $3`,
		opID, orderID, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return op, err
}

// currentOperation is the operation an order is at: the first running, else
// paused, else ready one; nil when none.
func (s *Store) currentOperation(ctx context.Context, org int, orderID int64) *Operation {
	list, err := s.queryOperations(ctx, s.DB, `WHERE op.order_id = $1 AND op.org_id = $2 AND op.status IN ('running','paused','ready')
		ORDER BY CASE op.status WHEN 'running' THEN 0 WHEN 'paused' THEN 1 ELSE 2 END, op.position LIMIT 1`, orderID, org)
	if err != nil || len(list) == 0 {
		return nil
	}
	return &list[0]
}

// OperationOn is a machine's active operation (running or paused, the
// running first), nil for none.
func (s *Store) OperationOn(ctx context.Context, org, asset int) (*Operation, error) {
	list, err := s.queryOperations(ctx, s.DB, `WHERE op.org_id = $1 AND op.asset_id = $2 AND op.status IN ('running','paused')
		ORDER BY CASE op.status WHEN 'running' THEN 0 ELSE 1 END, op.id DESC LIMIT 1`, org, asset)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// ReadyOperationsOn are the operations a machine may start: ready, of
// orders not completed, oldest order first.
func (s *Store) ReadyOperationsOn(ctx context.Context, org, asset int) ([]Operation, error) {
	return s.queryOperations(ctx, s.DB, `WHERE op.org_id = $1 AND op.asset_id = $2 AND op.status = 'ready'
		AND o.status IN ('planned','released','running','paused') ORDER BY COALESCE(o.planned_start, o.created_at), o.id, op.position LIMIT 50`,
		org, asset)
}

// resolveRouting checks a routing's machines and tags against the
// organization and resolves machines named instead of given by id. With
// lenient (an ERP's routing) a machine nobody recognizes leaves the
// operation without one instead of refusing it.
func (s *Store) resolveRouting(ctx context.Context, org int, steps []RoutingStep, lenient bool) error {
	var assets map[string]int
	for i := range steps {
		st := &steps[i]
		if st.AssetID != nil && *st.AssetID <= 0 {
			st.AssetID = nil
		}
		if st.AssetID == nil && (st.Machine != "" || (lenient && st.WorkCenter != "")) {
			if assets == nil {
				assets = s.assetNames(ctx, org)
			}
			for _, name := range []string{st.Machine, st.WorkCenter} {
				if id, ok := assets[strings.ToLower(name)]; ok && name != "" {
					id := id
					st.AssetID = &id
					break
				}
			}
			if st.AssetID == nil && !lenient && st.Machine != "" {
				return invalid("routing step %d: no machine named %q", st.Step, st.Machine)
			}
		}
		if st.AssetID != nil {
			if err := s.assetOf(ctx, org, *st.AssetID); err != nil {
				if lenient {
					st.AssetID = nil
				} else {
					return invalid("routing step %d: %v", st.Step, err)
				}
			}
		}
		if err := s.stepTags(ctx, org, st); err != nil {
			return err
		}
	}
	return nil
}

// stepTags checks a step's counter tags are the organization's.
func (s *Store) stepTags(ctx context.Context, org int, st *RoutingStep) error {
	for _, tag := range []**int{&st.GoodTagID, &st.TotalTagID, &st.ScrapTagID} {
		if *tag == nil {
			continue
		}
		if **tag <= 0 {
			*tag = nil
			continue
		}
		if err := s.tagOf(ctx, org, **tag); err != nil {
			return invalid("routing step %d: %v", st.Step, err)
		}
	}
	return nil
}

// orderHasOperations reports whether an order runs a routing.
func orderHasOperations(ctx context.Context, q querier, orderID int64) bool {
	var one int
	return q.QueryRowContext(ctx, `SELECT 1 FROM production_order_operations WHERE order_id = $1 LIMIT 1`, orderID).Scan(&one) == nil
}

// replaceOperations makes an order's operations from its routing (the
// order has not started): the previous ones are dropped. An operation on
// the order's machine without counter tags of its own reads the order's.
func replaceOperations(ctx context.Context, q querier, o *Order, steps []RoutingStep) error {
	// The custom values an operation was given since (the values routes)
	// stay with its position when the step brings none.
	kept := map[int][]byte{}
	if rows, err := q.QueryContext(ctx, `SELECT position, custom FROM production_order_operations WHERE order_id = $1 AND custom <> '{}'`, o.ID); err == nil {
		for rows.Next() {
			var pos int
			var raw []byte
			if rows.Scan(&pos, &raw) == nil {
				kept[pos] = raw
			}
		}
		_ = rows.Close()
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM production_order_operations WHERE order_id = $1`, o.ID); err != nil {
		return err
	}
	stages := Stages(steps)
	for i := range steps {
		st := &steps[i]
		qty := o.Quantity
		if st.Quantity != nil {
			qty = *st.Quantity
		}
		good, total, scrap, max := st.GoodTagID, st.TotalTagID, st.ScrapTagID, st.CounterMax
		if good == nil && total == nil && scrap == nil && st.AssetID != nil && o.AssetID != nil && *st.AssetID == *o.AssetID {
			good, total, scrap = o.GoodTagID, o.TotalTagID, o.ScrapTagID
			if max == 0 {
				max = o.CounterMax
			}
		}
		custom := customfields.Encode(st.Custom)
		if len(st.Custom) == 0 && kept[i+1] != nil {
			custom = kept[i+1]
		}
		if _, err := q.ExecContext(ctx, `INSERT INTO production_order_operations (org_id, order_id, position, seq, stage, name, work_center,
			asset_id, setup_time_s, run_time_s, quantity, good_tag_id, total_tag_id, scrap_tag_id, counter_max, external_ref, custom)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
			o.OrgID, o.ID, i+1, st.Step, stages[i], st.Operation, st.WorkCenter, nullInt(st.AssetID), st.SetupS, st.RunS, qty,
			nullInt(good), nullInt(total), nullInt(scrap), max, st.ExternalRef, custom); err != nil {
			return err
		}
	}
	return nil
}

// opStates reads the stage logic's view of an order's operations.
func opStates(ctx context.Context, q querier, orderID int64) ([]OpState, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, stage, status, good_qty, scrap_qty FROM production_order_operations
		WHERE order_id = $1 ORDER BY position`, orderID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []OpState
	for rows.Next() {
		var o OpState
		if err := rows.Scan(&o.ID, &o.Stage, &o.Status, &o.Good, &o.Scrap); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// opTransitionEvent is an operation moving, for the hooks.
type opTransitionEvent struct {
	op         int64
	from, to   string
	event      string
	orderEvent string // the order moved too ("start", "complete", …)
	orderFrom  string
}

// advanceOperations makes the next stage's pending operations ready, and
// records it. It answers the operations it made ready.
func (s *Store) advanceOperations(ctx context.Context, tx *sql.Tx, org int, orderID int64, by string, at time.Time) ([]opTransitionEvent, error) {
	ops, err := opStates(ctx, tx, orderID)
	if err != nil {
		return nil, err
	}
	var out []opTransitionEvent
	for _, id := range ToMakeReady(ops) {
		if _, err := tx.ExecContext(ctx, `UPDATE production_order_operations SET status = 'ready', updated_at = NOW() WHERE id = $1`, id); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO order_events (org_id, order_id, operation_id, kind, from_status, to_status, source, by_user, at)
			VALUES ($1, $2, $3, 'operation', 'pending', 'ready', 'routing', $4, $5)`, org, orderID, id, by, at); err != nil {
			return nil, err
		}
		out = append(out, opTransitionEvent{op: id, from: OpPending, to: OpReady, event: "ready"})
	}
	return out, nil
}

// syncOrderQuantities sets an order's good and scrap from its operations.
func syncOrderQuantities(ctx context.Context, q querier, orderID int64) error {
	ops, err := opStates(ctx, q, orderID)
	if err != nil || len(ops) == 0 {
		return err
	}
	qty := OrderFromOperations(ops)
	_, err = q.ExecContext(ctx, `UPDATE production_orders SET good_qty = $2, scrap_qty = $3, updated_at = NOW() WHERE id = $1`,
		orderID, qty.Good, qty.Scrap)
	return err
}

// operationMachineFree refuses a second active operation, or an active
// order without a routing, on an operation's machine.
func operationMachineFree(ctx context.Context, tx *sql.Tx, org, asset int, orderID, opID int64) error {
	var other string
	err := tx.QueryRowContext(ctx, `SELECT o.code || ' ' || op.name FROM production_order_operations op JOIN production_orders o ON o.id = op.order_id
		WHERE op.asset_id = $1 AND op.org_id = $2 AND op.id <> $3 AND op.status IN ('running','paused') LIMIT 1`, asset, org, opID).Scan(&other)
	if err == nil {
		return &ConflictError{Msg: "operation " + other + " is active on this machine: pause or complete it first"}
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	err = tx.QueryRowContext(ctx, `SELECT code FROM production_orders o WHERE asset_id = $1 AND org_id = $2 AND id <> $3
		AND status IN ('running','paused') AND NOT EXISTS (SELECT 1 FROM production_order_operations x WHERE x.order_id = o.id) LIMIT 1`,
		asset, org, orderID).Scan(&other)
	if err == nil {
		return &ConflictError{Msg: "order " + other + " is active on this machine: pause and complete it first"}
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

// baselineOpCounters sets where each counter of an operation starts
// counting (its start and every resume), as for an order.
func (s *Store) baselineOpCounters(ctx context.Context, tx *sql.Tx, opID int64) error {
	return s.baseline(ctx, tx, "production_order_operations", "production_operation_counters", "operation_id", opID)
}

// ApplyOperationAction moves an operation: start (a ready one), pause,
// resume, complete. Starting the first operation starts the order (or
// resumes it when paused); completing the last stage's last operation
// completes it; completing a stage makes the next one ready. One
// operation is active on a machine at a time.
func (s *Store) ApplyOperationAction(ctx context.Context, org int, orderID, opID int64, action, by, reason string) (*Operation, error) {
	action = strings.ToLower(strings.TrimSpace(action))
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	orderStatus, from, to, err := s.lockOperation(ctx, tx, org, orderID, opID, action)
	if err != nil {
		return nil, err
	}
	now := s.now()
	if err = s.moveOperation(ctx, tx, org, orderID, opID, from, to, by, reason, now); err != nil {
		return nil, err
	}
	events := []opTransitionEvent{{op: opID, from: from, to: to, event: action}}
	more, orderAction, err := s.followRouting(ctx, tx, org, orderID, orderStatus, to, by, now)
	if err != nil {
		return nil, err
	}
	events = append(events, more...)
	if err = syncOrderQuantities(ctx, tx, orderID); err != nil {
		return nil, err
	}
	if orderAction != "" {
		ofrom, _, _, oerr := s.orderTransition(ctx, tx, org, orderID, orderAction, by, "operation "+opName(ctx, tx, opID), "routing", now)
		if oerr != nil {
			return nil, oerr
		}
		events[0].orderEvent, events[0].orderFrom = orderAction, ofrom
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.afterOperations(ctx, org, orderID, events)
	s.kick()
	return s.GetOperation(ctx, org, orderID, opID)
}

// lockOperation locks an operation and its order and checks the action:
// the state it leads to, a machine free for a start.
func (s *Store) lockOperation(ctx context.Context, tx *sql.Tx, org int, orderID, opID int64, action string) (orderStatus, from, to string, err error) {
	notFound := func(e error) error {
		if errors.Is(e, sql.ErrNoRows) {
			return ErrNotFound
		}
		return e
	}
	if err = tx.QueryRowContext(ctx, `SELECT status FROM production_orders WHERE id = $1 AND org_id = $2 FOR UPDATE`, orderID, org).
		Scan(&orderStatus); err != nil {
		return "", "", "", notFound(err)
	}
	var asset sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT status, asset_id FROM production_order_operations WHERE id = $1 AND order_id = $2 AND org_id = $3 FOR UPDATE`,
		opID, orderID, org).Scan(&from, &asset); err != nil {
		return "", "", "", notFound(err)
	}
	if to, err = OpTransition(from, action); err != nil {
		return "", "", "", invalid("%s", err.Error())
	}
	if to == OpRunning && (orderStatus == StatusCompleted || orderStatus == StatusClosed) {
		return "", "", "", invalid("the order is %s: reopen it first", orderStatus)
	}
	if to == OpRunning && !OpActive(from) && asset.Valid {
		if err = operationMachineFree(ctx, tx, org, int(asset.Int64), orderID, opID); err != nil {
			return "", "", "", err
		}
	}
	return orderStatus, from, to, nil
}

// moveOperation writes an operation's new state and its event; a start or
// resume counts from the counters' value now.
func (s *Store) moveOperation(ctx context.Context, tx *sql.Tx, org int, orderID, opID int64, from, to, by, reason string, now time.Time) error {
	set := ""
	switch to {
	case OpRunning:
		set = ", started_at = COALESCE(started_at, $2)"
	case OpCompleted:
		set = ", completed_at = $2"
	}
	args := []interface{}{opID}
	if set != "" {
		args = append(args, now)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE production_order_operations SET status = '`+to+`', updated_at = NOW()`+set+` WHERE id = $1`, args...); err != nil {
		return err
	}
	if to == OpRunning {
		if err := s.baselineOpCounters(ctx, tx, opID); err != nil {
			return err
		}
	}
	shift, _ := s.shiftAt(ctx, org, now)
	_, err := tx.ExecContext(ctx, `INSERT INTO order_events (org_id, order_id, operation_id, kind, from_status, to_status, source, reason, by_user, shift_id, at)
		VALUES ($1, $2, $3, 'operation', $4, $5, 'manual', $6, $7, $8, $9)`, org, orderID, opID, from, to, reason, by, nullInt(&shift), now)
	return err
}

// followRouting is what an operation's move does to the rest: a completed
// stage makes the next ready; the order starts (or resumes) with its first
// running operation and completes with its last (the action it answers).
func (s *Store) followRouting(ctx context.Context, tx *sql.Tx, org int, orderID int64, orderStatus, to, by string,
	now time.Time) ([]opTransitionEvent, string, error) {
	switch {
	case to == OpRunning && (orderStatus == StatusPlanned || orderStatus == StatusReleased):
		return nil, ActionStart, nil
	case to == OpRunning && orderStatus == StatusPaused:
		return nil, ActionResume, nil
	case to != OpCompleted:
		return nil, "", nil
	}
	more, err := s.advanceOperations(ctx, tx, org, orderID, by, now)
	if err != nil {
		return nil, "", err
	}
	ops, err := opStates(ctx, tx, orderID)
	if err != nil {
		return nil, "", err
	}
	if AllCompleted(ops) && Active(orderStatus) {
		return more, ActionComplete, nil
	}
	return more, "", nil
}

func opName(ctx context.Context, q querier, opID int64) string {
	var name string
	_ = q.QueryRowContext(ctx, `SELECT name FROM production_order_operations WHERE id = $1`, opID).Scan(&name)
	return name
}

// afterOperations tells the hooks: the operations that moved, the order
// when it moved too.
func (s *Store) afterOperations(ctx context.Context, org int, orderID int64, events []opTransitionEvent) {
	if s.Hooks.OperationChanged == nil && s.Hooks.OrderChanged == nil {
		return
	}
	o, err := s.GetOrder(ctx, org, orderID)
	if err != nil {
		return
	}
	for _, ev := range events {
		if ev.orderEvent != "" && s.Hooks.OrderChanged != nil {
			s.Hooks.OrderChanged(org, o, ev.orderEvent, ev.orderFrom)
		}
		if s.Hooks.OperationChanged != nil {
			if op, err := s.GetOperation(ctx, org, orderID, ev.op); err == nil {
				s.Hooks.OperationChanged(org, o, op, ev.event, ev.from)
			}
		}
	}
}

// AddOperationQuantity records good and scrap pieces of an operation by
// hand (negative to correct); the order's quantities follow.
func (s *Store) AddOperationQuantity(ctx context.Context, org int, orderID, opID int64, good, scrap float64, reason, by string) (*Operation, error) {
	if math.IsNaN(good) || math.IsNaN(scrap) || math.IsInf(good, 0) || math.IsInf(scrap, 0) || (good == 0 && scrap == 0) {
		return nil, invalid("give good and/or scrap pieces")
	}
	op, err := s.GetOperation(ctx, org, orderID, opID)
	if err != nil {
		return nil, err
	}
	o, err := s.GetOrder(ctx, org, orderID)
	if err != nil {
		return nil, err
	}
	if o.Status == StatusClosed {
		return nil, invalid("the order is closed: its quantities are final")
	}
	if op.Status == OpPending || op.Status == OpReady {
		return nil, invalid("quantities are recorded on a running, paused or completed operation")
	}
	if op.Good+good < 0 || op.Scrap+scrap < 0 {
		return nil, invalid("the correction would take the quantities below zero")
	}
	now := s.now()
	shift, _ := s.shiftAt(ctx, org, now)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `UPDATE production_order_operations SET good_qty = good_qty + $2, scrap_qty = scrap_qty + $3, updated_at = NOW()
		WHERE id = $1`, opID, good, scrap); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO order_events (org_id, order_id, operation_id, kind, good_delta, scrap_delta, source, reason, by_user, shift_id, at)
		VALUES ($1, $2, $3, 'quantity', $4, $5, 'manual', $6, $7, $8, $9)`, org, orderID, opID, good, scrap, reason, by, nullInt(&shift), now); err != nil {
		return nil, err
	}
	if err = syncOrderQuantities(ctx, tx, orderID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.afterOperations(ctx, org, orderID, []opTransitionEvent{{op: opID, from: op.Status, event: "quantity"}})
	return s.GetOperation(ctx, org, orderID, opID)
}

// quantityTarget is the operation a quantity entered on a routed order goes
// to: its only active operation, or — the order completed — its last one.
func (s *Store) quantityTarget(ctx context.Context, org int, o *Order) (int64, error) {
	ops, err := s.Operations(ctx, org, o.ID)
	if err != nil {
		return 0, err
	}
	var active, last []int64
	for i := range ops {
		if OpActive(ops[i].Status) {
			active = append(active, ops[i].ID)
		}
		if ops[i].Last {
			last = append(last, ops[i].ID)
		}
	}
	switch {
	case len(active) == 1:
		return active[0], nil
	case len(active) == 0 && o.Status == StatusCompleted && len(last) == 1:
		return last[0], nil
	}
	return 0, invalid("the order runs a routing: record the quantities on one of its operations")
}

// OperationCounterReading is a value of one of a running operation's
// counter tags.
type OperationCounterReading struct {
	OperationID int64
	Role        string
	TagID       int
	Value       float64
}

// ApplyOperationCounter adds what a counter advanced to its running
// operation, under the operation's row lock (two core-api count each piece
// once), and the order's quantities follow.
func (s *Store) ApplyOperationCounter(ctx context.Context, r OperationCounterReading) (int64, bool, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = tx.Rollback() }()
	var orderID int64
	var status string
	var max float64
	var good, total, scrap sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT order_id, status, counter_max, good_tag_id, total_tag_id, scrap_tag_id
		FROM production_order_operations WHERE id = $1 FOR UPDATE`, r.OperationID).Scan(&orderID, &status, &max, &good, &total, &scrap); err != nil {
		return 0, false, err
	}
	tags := map[string]sql.NullInt64{"good": good, "total": total, "scrap": scrap}
	role := tags[r.Role]
	if status != OpRunning || !role.Valid || int(role.Int64) != r.TagID {
		return orderID, false, nil
	}
	var last sql.NullFloat64
	err = tx.QueryRowContext(ctx, `SELECT last_value FROM production_operation_counters WHERE operation_id = $1 AND role = $2`,
		r.OperationID, r.Role).Scan(&last)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err = tx.ExecContext(ctx, `INSERT INTO production_operation_counters (operation_id, role, tag_id, last_value) VALUES ($1, $2, $3, $4)`,
			r.OperationID, r.Role, r.TagID, r.Value); err != nil {
			return orderID, false, err
		}
		return orderID, false, tx.Commit()
	}
	if err != nil {
		return orderID, false, err
	}
	prev := math.NaN()
	if last.Valid {
		prev = last.Float64
	}
	delta, reset := CounterDelta(prev, r.Value, max)
	resets := 0
	if reset {
		resets = 1
	}
	if _, err = tx.ExecContext(ctx, `UPDATE production_operation_counters SET last_value = $3, accumulated = accumulated + $4,
		resets = resets + $5, tag_id = $6, updated_at = NOW() WHERE operation_id = $1 AND role = $2`,
		r.OperationID, r.Role, r.Value, delta, resets, r.TagID); err != nil {
		return orderID, false, err
	}
	if delta == 0 {
		return orderID, false, tx.Commit()
	}
	if err = syncOperationQuantities(ctx, tx, r.OperationID, tags); err != nil {
		return orderID, false, err
	}
	if err = syncOrderQuantities(ctx, tx, orderID); err != nil {
		return orderID, false, err
	}
	return orderID, true, tx.Commit()
}

// syncOperationQuantities sets an operation's good and scrap from what its
// counters accumulated (two give the third) and what was entered by hand.
func syncOperationQuantities(ctx context.Context, tx *sql.Tx, opID int64, tags map[string]sql.NullInt64) error {
	acc := map[string]*float64{}
	rows, err := tx.QueryContext(ctx, `SELECT role, accumulated FROM production_operation_counters WHERE operation_id = $1`, opID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k string
		var v float64
		if rows.Scan(&k, &v) == nil {
			v := v
			acc[k] = &v
		}
	}
	_ = rows.Close()
	for k, v := range tags {
		if v.Valid && acc[k] == nil {
			zero := 0.0
			acc[k] = &zero
		}
	}
	q := FromCounters(acc["good"], acc["total"], acc["scrap"])
	var manualGood, manualScrap float64
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(good_delta), 0), COALESCE(SUM(scrap_delta), 0) FROM order_events
		WHERE operation_id = $1 AND kind = 'quantity' AND source = 'manual'`, opID).Scan(&manualGood, &manualScrap)
	_, err = tx.ExecContext(ctx, `UPDATE production_order_operations SET good_qty = $2, scrap_qty = $3, updated_at = NOW() WHERE id = $1`,
		opID, q.Good+manualGood, q.Scrap+manualScrap)
	return err
}

// OperationSummary is an operation with what happened while it ran.
type OperationSummary struct {
	Operation
	ActiveSeconds float64         `json:"active_seconds"`
	OEE           OrderOEE        `json:"oee"`
	Downtime      []DowntimeEvent `json:"downtime"`
}

// operationIntervals are the stretches each operation of an order ran,
// from its events.
func (s *Store) operationIntervals(ctx context.Context, org int, orderID int64, now time.Time) (map[int64][]Interval, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT operation_id, to_status, at FROM order_events
		WHERE order_id = $1 AND org_id = $2 AND kind = 'operation' AND operation_id IS NOT NULL ORDER BY at, id`, orderID, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ev := map[int64][]StatusChange{}
	for rows.Next() {
		var id int64
		var to string
		var at time.Time
		if err := rows.Scan(&id, &to, &at); err != nil {
			return nil, err
		}
		ev[id] = append(ev[id], StatusChange{To: to, At: unix(at)})
	}
	out := map[int64][]Interval{}
	for id, list := range ev {
		out[id] = ActiveIntervals(list, unix(now))
	}
	return out, rows.Err()
}

// operationSummaries computes each operation's OEE over the time it ran on
// its machine: the machine's stops in that time (planned ones leave the
// planned time, the others are the availability loss), the run time per
// unit as the ideal cycle, its own good and scrap.
func (s *Store) operationSummaries(ctx context.Context, org int, orderID int64) ([]OperationSummary, error) {
	ops, err := s.Operations(ctx, org, orderID)
	if err != nil || len(ops) == 0 {
		return nil, err
	}
	now := s.now()
	ivs, err := s.operationIntervals(ctx, org, orderID, now)
	if err != nil {
		return nil, err
	}
	out := make([]OperationSummary, len(ops))
	for i := range ops {
		sum := OperationSummary{Operation: ops[i], Downtime: []DowntimeEvent{}}
		list := ivs[ops[i].ID]
		for _, iv := range list {
			sum.ActiveSeconds += iv.To - iv.From
		}
		var planned, unplanned float64
		if ops[i].AssetID != nil && len(list) > 0 {
			evs, err := s.ListDowntime(ctx, org, &DowntimeFilter{AssetID: *ops[i].AssetID, From: fromUnix(list[0].From),
				To: fromUnix(list[len(list)-1].To), Limit: 1000, IncludeUnplannedTime: true})
			if err != nil {
				return nil, err
			}
			for j := range evs {
				in := stopOverlap(&evs[j], list, now)
				if in <= 0 {
					continue
				}
				sum.Downtime = append(sum.Downtime, evs[j])
				if evs[j].Category == CategoryPlanned {
					planned += in
				} else {
					unplanned += in
				}
			}
		}
		sum.OEE = ComputeOrderOEE(sum.ActiveSeconds, planned, unplanned, ops[i].RunS,
			Quantities{Good: ops[i].Good, Scrap: ops[i].Scrap, Total: ops[i].Good + ops[i].Scrap})
		out[i] = sum
	}
	return out, nil
}

// stopOverlap is how long a stop lies inside the given stretches.
func stopOverlap(e *DowntimeEvent, ivs []Interval, now time.Time) float64 {
	end := now
	if e.EndAt != nil {
		end = *e.EndAt
	}
	stop := Interval{From: unix(e.StartAt), To: unix(end)}
	var in float64
	for _, iv := range ivs {
		in += Overlap(stop, iv)
	}
	return in
}

// routingOEE is an order's OEE from its operations: their run times, stops
// and ideal times added up; quality from the order's own pieces.
func routingOEE(ops []OperationSummary, q Quantities) OrderOEE {
	var active, planned, unplanned, ideal float64
	withIdeal := true
	for i := range ops {
		op := &ops[i]
		active += op.ActiveSeconds
		planned += op.ActiveSeconds - op.OEE.PlannedSeconds
		unplanned += op.OEE.DowntimeSeconds
		if op.RunS <= 0 && op.ActiveSeconds > 0 {
			withIdeal = false
		}
		ideal += op.RunS * (op.Good + op.Scrap)
	}
	if !withIdeal {
		ideal = 0
	}
	return ComputeOEEIdeal(active, planned, unplanned, ideal, q)
}

// routingJSON is a routing written back with what was resolved (machines
// by id, numbered steps), as the order keeps it.
// checkStepCustom checks the custom values each step of a routing gives
// its operation, and puts them in their stored form.
func (s *Store) checkStepCustom(ctx context.Context, org int, steps []RoutingStep, actor customfields.Actor) error {
	for i := range steps {
		if len(steps[i].Custom) == 0 {
			continue
		}
		vals, err := s.cf().Check(ctx, org, customfields.OrderOperation, customfields.Write{Actor: actorOr(actor), Creating: true,
			State: OpPending, Input: steps[i].Custom})
		if err != nil {
			var fe customfields.Errors
			if errors.As(err, &fe) {
				for j := range fe {
					fe[j].Key = fmt.Sprintf("routing[%d].%s", i, fe[j].Key)
				}
				return fe
			}
			return err
		}
		steps[i].Custom = vals
	}
	return nil
}

func routingJSON(steps []RoutingStep) json.RawMessage {
	if len(steps) == 0 {
		return json.RawMessage("[]")
	}
	b, _ := json.Marshal(steps)
	return b
}
