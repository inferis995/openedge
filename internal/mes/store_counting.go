package mes

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"time"
)

// Counting: what the counter tags of a running order (or operation) add to
// it, and what the operators enter by hand. The same for both: an order
// without a routing counts on its own row, a routing's operations on theirs.
//
// Whoever needs several rows takes them in this order, so that nobody waits
// for somebody waiting for them: the order, its operation, the machine.

// counted is where one kind of job keeps its quantities and its counters.
type counted struct {
	owner    string // the table with its tags and quantities
	counters string // the table with its counters
	key      string // the job's id in counters and in order_events
}

var (
	countedOrder     = counted{"production_orders", "production_order_counters", "order_id"}
	countedOperation = counted{"production_order_operations", "production_operation_counters", "operation_id"}
)

// counterTags are a job's counter tags by role, and the counters' range.
type counterTags struct {
	good, total, scrap sql.NullInt64
	max                float64
}

func (t *counterTags) byRole() map[string]sql.NullInt64 {
	return map[string]sql.NullInt64{"good": t.good, "total": t.total, "scrap": t.scrap}
}

// totalOnly: the machine counts every piece and nothing says which are bad.
func (t *counterTags) totalOnly() bool { return t.total.Valid && !t.good.Valid && !t.scrap.Valid }

func (k counted) tags(ctx context.Context, q querier, id int64) (*counterTags, error) {
	var t counterTags
	err := q.QueryRowContext(ctx, `SELECT good_tag_id, total_tag_id, scrap_tag_id, counter_max FROM `+k.owner+` WHERE id = $1`, id).
		Scan(&t.good, &t.total, &t.scrap, &t.max)
	return &t, err
}

// baseline sets where each counter starts counting: the tag's current
// value, or the next reading without one. A job that counted before and
// finds its counter far below where it was keeps that value too: the
// readings to come say whether the counter started again or was misread.
func (s *Store) baseline(ctx context.Context, tx *sql.Tx, k counted, id int64) error {
	tags, err := k.tags(ctx, tx, id)
	if err != nil {
		return err
	}
	for role, tag := range tags.byRole() {
		if !tag.Valid {
			continue
		}
		var last interface{}
		if v := s.currentValue(int(tag.Int64)); v != nil {
			last = *v
		}
		//nolint:gosec // G202: the names of tables and columns are this file's constants
		if _, err := tx.ExecContext(ctx, `INSERT INTO `+k.counters+` AS c (`+k.key+`, role, tag_id, last_value) VALUES ($1, $2, $3, $4)
			ON CONFLICT (`+k.key+`, role) DO UPDATE SET tag_id = EXCLUDED.tag_id, last_value = EXCLUDED.last_value, suspect_value = NULL,
			before_value = CASE WHEN c.tag_id = EXCLUDED.tag_id AND (EXCLUDED.last_value IS NULL
				OR EXCLUDED.last_value < 0.9 * COALESCE(c.before_value, c.last_value)) THEN COALESCE(c.before_value, c.last_value) END,
			updated_at = NOW()`, id, role, tag.Int64, last); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) currentValue(tag int) *float64 {
	if s.Hooks.CurrentValue == nil {
		return nil
	}
	if v, ok := s.Hooks.CurrentValue(tag); ok {
		return &v
	}
	return nil
}

// advance applies a counter's reading to a job (its row locked) and reports
// whether it counted pieces: the job's quantities are to be synced then.
func (k counted) advance(ctx context.Context, tx *sql.Tx, id int64, role string, tag int, value, max float64) (bool, error) {
	var last, suspect, before sql.NullFloat64
	err := tx.QueryRowContext(ctx, `SELECT last_value, suspect_value, before_value FROM `+k.counters+` WHERE `+k.key+` = $1 AND role = $2`, id, role).
		Scan(&last, &suspect, &before)
	if errors.Is(err, sql.ErrNoRows) {
		//nolint:gosec // G202: the names of tables and columns are this file's constants
		_, err = tx.ExecContext(ctx, `INSERT INTO `+k.counters+` (`+k.key+`, role, tag_id, last_value) VALUES ($1, $2, $3, $4)`,
			id, role, tag, value)
		return false, err
	}
	if err != nil {
		return false, err
	}
	next, delta, reset := counterState(last, suspect, before).Next(value, max)
	return delta != 0, k.store(ctx, tx, id, role, tag, next, delta, reset)
}

func counterState(last, suspect, before sql.NullFloat64) CounterState {
	c := CounterState{Last: math.NaN(), Suspect: floatPtr(suspect), Before: floatPtr(before)}
	if last.Valid {
		c.Last = last.Float64
	}
	return c
}

func (k counted) store(ctx context.Context, tx *sql.Tx, id int64, role string, tag int, c CounterState, delta float64, reset bool) error {
	var last interface{}
	if !math.IsNaN(c.Last) {
		last = c.Last
	}
	resets := 0
	if reset {
		resets = 1
	}
	//nolint:gosec // G202: the names of tables and columns are this file's constants
	_, err := tx.ExecContext(ctx, `UPDATE `+k.counters+` SET last_value = $3, suspect_value = $4, accumulated = accumulated + $5,
		resets = resets + $6, tag_id = $7, before_value = $8, updated_at = NOW() WHERE `+k.key+` = $1 AND role = $2`,
		id, role, last, c.Suspect, delta, resets, tag, c.Before)
	return err
}

// settle decides, for a job that stops counting, the drops of its counters
// no later reading explained, and syncs its quantities.
func (s *Store) settle(ctx context.Context, tx *sql.Tx, k counted, id int64) error {
	tags, err := k.tags(ctx, tx, id)
	if err != nil {
		return err
	}
	type pending struct {
		role string
		tag  int
		c    CounterState
	}
	//nolint:gosec // G202: the names of tables and columns are this file's constants
	rows, err := tx.QueryContext(ctx, `SELECT role, tag_id, last_value, suspect_value, before_value FROM `+k.counters+`
		WHERE `+k.key+` = $1 AND suspect_value IS NOT NULL`, id)
	if err != nil {
		return err
	}
	var list []pending
	for rows.Next() {
		var p pending
		var last, suspect, before sql.NullFloat64
		if err = rows.Scan(&p.role, &p.tag, &last, &suspect, &before); err != nil {
			break
		}
		p.c = counterState(last, suspect, before)
		list = append(list, p)
	}
	_ = rows.Close()
	if err != nil || len(list) == 0 {
		return err
	}
	for _, p := range list {
		next, delta, reset := p.c.Settle(s.currentValue(p.tag), tags.max)
		if err = k.store(ctx, tx, id, p.role, p.tag, next, delta, reset); err != nil {
			return err
		}
	}
	return s.sync(ctx, tx, k, id, tags)
}

// sync sets a job's good and scrap to its sums: more scrap than pieces
// counted yet leaves no good piece. What changed goes to the quarter of an
// hour it was made in.
func (s *Store) sync(ctx context.Context, tx *sql.Tx, k counted, id int64, tags *counterTags) error {
	good, scrap, err := k.sums(ctx, tx, id, tags)
	if err != nil {
		return err
	}
	return s.setQuantities(ctx, tx, k, id, math.Max(0, good), math.Max(0, scrap), 0)
}

// sums adds what a job's counters accumulated (two counters give the third,
// FromCounters) to what was entered by hand. The good is below zero while
// more was scrapped than counted.
func (k counted) sums(ctx context.Context, tx *sql.Tx, id int64, tags *counterTags) (good, scrap float64, err error) {
	acc := map[string]*float64{}
	for role, tag := range tags.byRole() {
		if tag.Valid {
			acc[role] = new(float64)
		}
	}
	//nolint:gosec // G202: the names of tables and columns are this file's constants
	rows, err := tx.QueryContext(ctx, `SELECT role, accumulated FROM `+k.counters+` WHERE `+k.key+` = $1`, id)
	if err != nil {
		return 0, 0, err
	}
	for rows.Next() {
		var role string
		var v float64
		if err = rows.Scan(&role, &v); err != nil {
			break
		}
		acc[role] = &v
	}
	_ = rows.Close()
	if err != nil {
		return 0, 0, err
	}
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(good_delta), 0), COALESCE(SUM(scrap_delta), 0) FROM order_events
		WHERE `+k.key+` = $1 AND kind = 'quantity' AND source = 'manual'`, id).Scan(&good, &scrap)
	q := FromCounters(acc["good"], acc["total"], acc["scrap"])
	return q.Good + good, q.Scrap + scrap, err
}

// CounterReading is a value of one of a running order's counter tags.
type CounterReading struct {
	OrderID int64
	Role    string // good | total | scrap
	TagID   int
	Value   float64
}

// ApplyCounter adds what a counter advanced to its running order. It reads
// and writes the counter's row under a lock, so two core-api reading the
// same values (high availability) count every piece once.
func (s *Store) ApplyCounter(ctx context.Context, r CounterReading) (bool, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var status string
	if err = tx.QueryRowContext(ctx, `SELECT status FROM production_orders WHERE id = $1 FOR UPDATE`, r.OrderID).Scan(&status); err != nil {
		return false, err
	}
	if !Counting(status) {
		return false, nil
	}
	changed, err := s.count(ctx, tx, countedOrder, r.OrderID, r.Role, r.TagID, r.Value)
	if err != nil {
		return false, err
	}
	return changed, tx.Commit()
}

// count applies a reading to a counting job and syncs its quantities. A tag
// that is not the role's (any more) counts nothing.
func (s *Store) count(ctx context.Context, tx *sql.Tx, k counted, id int64, role string, tag int, value float64) (bool, error) {
	tags, err := k.tags(ctx, tx, id)
	if err != nil {
		return false, err
	}
	if t := tags.byRole()[role]; !t.Valid || int(t.Int64) != tag {
		return false, nil
	}
	changed, err := k.advance(ctx, tx, id, role, tag, value, tags.max)
	if err != nil || !changed {
		return false, err
	}
	return true, s.sync(ctx, tx, k, id, tags)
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
// operation, under the order's and the operation's row locks (two core-api
// count each piece once), and the order's quantities follow.
func (s *Store) ApplyOperationCounter(ctx context.Context, r OperationCounterReading) (int64, bool, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = tx.Rollback() }()
	var orderID int64
	if err = tx.QueryRowContext(ctx, `SELECT o.id FROM production_orders o
		WHERE o.id = (SELECT order_id FROM production_order_operations WHERE id = $1) FOR UPDATE`, r.OperationID).Scan(&orderID); err != nil {
		return 0, false, err
	}
	var status string
	if err = tx.QueryRowContext(ctx, `SELECT status FROM production_order_operations WHERE id = $1 FOR UPDATE`, r.OperationID).
		Scan(&status); err != nil {
		return orderID, false, err
	}
	if status != OpRunning {
		return orderID, false, nil
	}
	changed, err := s.count(ctx, tx, countedOperation, r.OperationID, r.Role, r.TagID, r.Value)
	if err != nil {
		return orderID, false, err
	}
	if changed {
		if err = syncOrderQuantities(ctx, tx, orderID); err != nil {
			return orderID, false, err
		}
	}
	return orderID, changed, tx.Commit()
}

// QuantityInput is what an operator enters: pieces made, good and scrap
// (negative to correct a mistake; the totals never go below zero).
type QuantityInput struct {
	Good   float64 `json:"good"`
	Scrap  float64 `json:"scrap"`
	Reason string  `json:"reason"`
	// Rework: how many of the good pieces were good only after being worked
	// again. Alone (good and scrap 0) it is about pieces already counted.
	Rework float64 `json:"rework"`
	// DefectID is why the pieces were scrapped: a code of the quality
	// catalog (ScrapReasons).
	DefectID int `json:"defect_id"`
	// ClientID names the entry (optional): sent again with the same id,
	// because the answer was lost, it is recorded once.
	ClientID string `json:"client_id"`
}

func (in *QuantityInput) check() error {
	for _, v := range []float64{in.Good, in.Scrap, in.Rework} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return invalid("give good and/or scrap pieces")
		}
	}
	if in.Good == 0 && in.Scrap == 0 && in.Rework == 0 {
		return invalid("give good and/or scrap pieces")
	}
	if in.DefectID != 0 && in.Scrap == 0 {
		return invalid("defect_id says why pieces were scrapped: give the scrap")
	}
	in.ClientID = strings.TrimSpace(in.ClientID)
	if len(in.ClientID) > 100 {
		return invalid("client_id: at most 100 characters")
	}
	return nil
}

// AddQuantity is RecordQuantity for an entry without a client id.
func (s *Store) AddQuantity(ctx context.Context, org int, id int64, good, scrap float64, reason, by string) (*Order, error) {
	return s.RecordQuantity(ctx, org, id, &QuantityInput{Good: good, Scrap: scrap, Reason: reason}, by)
}

// RecordQuantity records pieces entered by hand on an order; on one that
// runs a routing they go to its active operation.
func (s *Store) RecordQuantity(ctx context.Context, org int, id int64, in *QuantityInput, by string) (*Order, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	o, err := s.GetOrder(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if o.Operations > 0 {
		return s.recordRouted(ctx, org, o, in, by)
	}
	recorded, err := s.enter(ctx, org, id, 0, in, by)
	if err != nil {
		return nil, err
	}
	return s.afterQuantity(ctx, org, id, recorded)
}

// recordRouted records a quantity given on an order that runs a routing: its
// quantities are its operations', the one active now.
func (s *Store) recordRouted(ctx context.Context, org int, o *Order, in *QuantityInput, by string) (*Order, error) {
	// Sent again, it may find another operation active, or the order closed:
	// it stays where it was recorded.
	op, err := s.recordedOn(ctx, org, o.ID, in)
	if err != nil {
		return nil, err
	}
	if op == 0 {
		if o.Status == StatusClosed || o.Status == StatusCancelled {
			return nil, errNotCounting
		}
		if op, err = s.quantityTarget(ctx, org, o); err != nil {
			return nil, err
		}
	}
	recorded, err := s.enter(ctx, org, o.ID, op, in, by)
	if err != nil {
		return nil, err
	}
	if recorded {
		s.afterOperations(ctx, org, o.ID, []opTransitionEvent{{op: op, event: "quantity"}})
	}
	return s.afterQuantity(ctx, org, o.ID, recorded)
}

// recordedOn is the operation an entry was recorded on, 0 when it was not.
func (s *Store) recordedOn(ctx context.Context, org int, order int64, in *QuantityInput) (int64, error) {
	if in.ClientID == "" {
		return 0, nil
	}
	var op sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT operation_id FROM order_events WHERE org_id = $1 AND client_id = $2 AND order_id = $3`,
		org, in.ClientID, order).Scan(&op)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return op.Int64, err
}

func (s *Store) afterQuantity(ctx context.Context, org int, id int64, recorded bool) (*Order, error) {
	o, err := s.GetOrder(ctx, org, id)
	if err == nil && recorded && s.Hooks.OrderChanged != nil {
		s.Hooks.OrderChanged(org, o, "quantity", o.Status)
	}
	return o, err
}

// AddOperationQuantity is RecordOperationQuantity for an entry without a
// client id.
func (s *Store) AddOperationQuantity(ctx context.Context, org int, orderID, opID int64, good, scrap float64, reason, by string) (*Operation, error) {
	return s.RecordOperationQuantity(ctx, org, orderID, opID, &QuantityInput{Good: good, Scrap: scrap, Reason: reason}, by)
}

// RecordOperationQuantity records pieces entered by hand on an operation;
// the order's quantities follow.
func (s *Store) RecordOperationQuantity(ctx context.Context, org int, orderID, opID int64, in *QuantityInput, by string) (*Operation, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	if _, err := s.GetOperation(ctx, org, orderID, opID); err != nil {
		return nil, err
	}
	recorded, err := s.enter(ctx, org, orderID, opID, in, by)
	if err != nil {
		return nil, err
	}
	if recorded {
		s.afterOperations(ctx, org, orderID, []opTransitionEvent{{op: opID, event: "quantity"}})
	}
	return s.GetOperation(ctx, org, orderID, opID)
}

// enter records an entry on an order (opID 0) or on one of its operations,
// with their rows locked: what it checks is what it changes. False for an
// entry that was recorded before (the same client id).
func (s *Store) enter(ctx context.Context, org int, orderID, opID int64, in *QuantityInput, by string) (bool, error) {
	now := s.now()
	shift, _ := s.shiftAt(ctx, org, now)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	k, id := countedOrder, orderID
	if opID > 0 {
		k, id = countedOperation, opID
	}
	if err = s.checkDefect(ctx, tx, org, in.DefectID); err != nil {
		return false, err
	}
	haveGood, haveScrap, refused, err := lockQuantities(ctx, tx, org, orderID, opID)
	if err != nil {
		return false, err
	}
	tags, err := k.tags(ctx, tx, id)
	if err != nil {
		return false, err
	}
	if done, derr := entryRecorded(ctx, tx, org, orderID, opID, in, tags.totalOnly()); done || derr != nil {
		return false, derr
	}
	if refused != nil {
		return false, refused
	}
	good, scrap := in.Good, in.Scrap
	if haveGood+good < 0 || haveScrap+scrap < 0 {
		return false, invalid("the correction would take the quantities below zero")
	}
	if tags.totalOnly() && (good != 0 || scrap != 0) {
		if good == 0 {
			// The pieces are counted as good: the scrap is out of them, also
			// of those the counter has still to show.
			good = -scrap
		} else if sum, _, serr := k.sums(ctx, tx, id, tags); serr != nil {
			return false, serr
		} else if sum < 0 {
			// Good pieces are given over the ones shown, none: not over what
			// the scrap took beyond them.
			good -= sum
		}
	}
	if err = recordEntry(ctx, tx, org, orderID, opID, good, scrap, in, by, shift, now); err != nil {
		return false, err
	}
	if tags.totalOnly() {
		if err = s.setQuantities(ctx, tx, k, id, haveGood, haveScrap, in.Rework); err == nil {
			err = s.sync(ctx, tx, k, id, tags)
		}
	} else {
		err = s.setQuantities(ctx, tx, k, id, haveGood+good, haveScrap+scrap, in.Rework)
	}
	if err != nil {
		return false, err
	}
	if opID > 0 {
		if err = syncOrderQuantities(ctx, tx, orderID); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

var errNotCounting = invalid("quantities are recorded on a running, paused or completed order")

// lockQuantities locks an order (and its operation) and answers the pieces
// it has, and why it takes no more (refused), if it does not.
func lockQuantities(ctx context.Context, tx *sql.Tx, org int, orderID, opID int64) (good, scrap float64, refused, err error) {
	var status string
	err = tx.QueryRowContext(ctx, `SELECT status, good_qty, scrap_qty FROM production_orders WHERE id = $1 AND org_id = $2 FOR UPDATE`,
		orderID, org).Scan(&status, &good, &scrap)
	if err != nil {
		return 0, 0, nil, notFound(err)
	}
	if opID == 0 {
		if status == StatusClosed || status == StatusCancelled || waiting(status) {
			refused = errNotCounting
		}
		return good, scrap, refused, nil
	}
	if status == StatusClosed {
		refused = invalid("the order is closed: its quantities are final")
	}
	if status == StatusCancelled {
		refused = invalid("the order is cancelled")
	}
	err = tx.QueryRowContext(ctx, `SELECT status, good_qty, scrap_qty FROM production_order_operations WHERE id = $1 AND order_id = $2 FOR UPDATE`,
		opID, orderID).Scan(&status, &good, &scrap)
	if err != nil {
		return 0, 0, nil, notFound(err)
	}
	if refused == nil && (status == OpPending || status == OpReady) {
		refused = invalid("quantities are recorded on a running, paused or completed operation")
	}
	return good, scrap, refused, nil
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// entryRecorded reports an entry sent again. The id of an entry that said
// something else is a conflict: answering "done" would lose this one.
// workedOut: enter may have recorded more good pieces than those given.
func entryRecorded(ctx context.Context, tx *sql.Tx, org int, orderID, opID int64, in *QuantityInput, workedOut bool) (bool, error) {
	if in.ClientID == "" {
		return false, nil
	}
	var order int64
	var op sql.NullInt64
	var good, scrap, rework float64
	var defect sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT order_id, operation_id, good_delta, scrap_delta, rework_delta, defect_id FROM order_events WHERE org_id = $1 AND client_id = $2`,
		org, in.ClientID).Scan(&order, &op, &good, &scrap, &rework, &defect)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	same := in.Good == 0 || good == in.Good || (workedOut && good > in.Good)
	if order != orderID || op.Int64 != opID || scrap != in.Scrap || rework != in.Rework || int(defect.Int64) != in.DefectID || !same {
		return false, &ConflictError{Msg: "client_id " + in.ClientID + " is of another entry: give each entry its own"}
	}
	return true, nil
}

func recordEntry(ctx context.Context, tx *sql.Tx, org int, orderID, opID int64, good, scrap float64, in *QuantityInput, by string,
	shift int, at time.Time) error {
	var op, client, defect interface{}
	if in.DefectID > 0 {
		defect = in.DefectID
	}
	if opID > 0 {
		op = opID
	}
	if in.ClientID != "" {
		client = in.ClientID
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO order_events (org_id, order_id, operation_id, kind, good_delta, scrap_delta, source, reason, by_user,
		shift_id, at, client_id, rework_delta, defect_id) VALUES ($1,$2,$3,'quantity',$4,$5,'manual',$6,$7,$8,$9,$10,$11,$12)`,
		org, orderID, op, good, scrap, in.Reason, by, nullInt(&shift), at, client, in.Rework, defect)
	if pqUnique(err) {
		// The same entry on another order at the same moment.
		return &ConflictError{Msg: "client_id " + in.ClientID + " is of another entry: give each entry its own"}
	}
	return err
}
