package mes

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
	"github.com/ralph/industrial-edge-middleware/internal/shifts"
)

// What an order needs besides its life cycle when the day does not go as
// planned: cancelled and taken back, an operation completed too early, pieces
// put down to the quarter of an hour they were made in.

// machineTags gives an order that counts with nothing (an ERP's: it knows no
// tags) the counters of its machine, when it starts.
func machineTags(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE production_orders o SET good_tag_id = m.good_tag_id, total_tag_id = m.total_tag_id,
		scrap_tag_id = m.scrap_tag_id, counter_max = m.counter_max
		FROM machine_counters m WHERE o.id = $1 AND m.asset_id = o.asset_id AND m.org_id = o.org_id
		AND o.good_tag_id IS NULL AND o.total_tag_id IS NULL AND o.scrap_tag_id IS NULL`, id)
	return err
}

// activeOperations are the operations of an order in hand (running or
// paused), with their machine.
func activeOperations(ctx context.Context, tx *sql.Tx, order int64) (ids []int64, assets []sql.NullInt64, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, asset_id FROM production_order_operations
		WHERE order_id = $1 AND status IN ('running','paused') ORDER BY id`, order)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var asset sql.NullInt64
		if err = rows.Scan(&id, &asset); err != nil {
			return nil, nil, err
		}
		ids, assets = append(ids, id), append(assets, asset)
	}
	return ids, assets, rows.Err()
}

// operationsFree refuses to take back a cancelled order while another job is
// on the machine of one of its operations in hand.
func (s *Store) operationsFree(ctx context.Context, tx *sql.Tx, org int, order int64) error {
	ids, assets, err := activeOperations(ctx, tx, order)
	if err != nil {
		return err
	}
	for i, id := range ids {
		if !assets[i].Valid {
			continue
		}
		if err = operationMachineFree(ctx, tx, org, int(assets[i].Int64), order, id); err != nil {
			return err
		}
	}
	return nil
}

// cancelOperations stops the operations of a cancelled order. They keep where
// they were (paused, ready) for the order to be taken back; their machines are
// told that they are free.
func (s *Store) cancelOperations(ctx context.Context, tx *sql.Tx, org int, order int64, by, reason string, now time.Time) ([]opTransitionEvent, error) {
	if _, err := s.pauseOperations(ctx, tx, org, order, by, reason, now); err != nil {
		return nil, err
	}
	if err := unplanOperations(ctx, tx, order); err != nil {
		return nil, err
	}
	return tellOperations(ctx, tx, order, ActionCancel)
}

func tellOperations(ctx context.Context, tx *sql.Tx, order int64, event string) ([]opTransitionEvent, error) {
	ids, _, err := activeOperations(ctx, tx, order)
	out := make([]opTransitionEvent, len(ids))
	for i, id := range ids {
		out[i] = opTransitionEvent{op: id, from: OpPaused, to: OpPaused, event: event}
	}
	return out, err
}

// unplanOperations takes what an order has still to do out of the plans.
func unplanOperations(ctx context.Context, tx *sql.Tx, order int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM production_order_operations WHERE order_id = $1 AND status <> 'completed'`, order)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	_ = rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err = unplan(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// operationReopens checks that a completed operation may be taken back: the
// order is not closed, nothing after it has begun, and no message about it
// is waiting for the ERP's answer (what the ERP has already is corrected by
// the messages that follow).
func operationReopens(ctx context.Context, tx *sql.Tx, orderStatus string, order, op int64) error {
	if orderStatus == StatusClosed {
		return invalid("the order is closed: its quantities are final")
	}
	var next string
	err := tx.QueryRowContext(ctx, `SELECT n.name FROM production_order_operations o JOIN production_order_operations n
		ON n.order_id = o.order_id AND n.stage > o.stage AND n.status NOT IN ('pending','ready')
		WHERE o.id = $1 AND o.order_id = $2 ORDER BY n.position LIMIT 1`, op, order).Scan(&next)
	if err == nil {
		return &ConflictError{Msg: "operation " + next + " comes after it and has begun already"}
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var sent bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM erp_messages WHERE order_id = $2 AND COALESCE(operation_id, $1) = $1
		AND status IN ('sending','unknown'))`, op, order).Scan(&sent); err != nil {
		return err
	}
	if sent {
		return &ConflictError{Msg: "its quantities went to the ERP and no answer came: settle that message first (ERP exchange)"}
	}
	return nil
}

// stageBack is what taking an operation back does to the rest: what was made
// ready by its completion waits again, and a completed order is open again.
func (s *Store) stageBack(ctx context.Context, tx *sql.Tx, org int, order, op int64, orderStatus, by string, now time.Time) ([]opTransitionEvent, string, error) {
	rows, err := tx.QueryContext(ctx, `UPDATE production_order_operations n SET status = 'pending', updated_at = NOW()
		FROM production_order_operations o WHERE o.id = $1 AND n.order_id = o.order_id AND n.stage > o.stage AND n.status = 'ready' RETURNING n.id`, op)
	if err != nil {
		return nil, "", err
	}
	var out []opTransitionEvent
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			break
		}
		out = append(out, opTransitionEvent{op: id, from: OpReady, to: OpPending, event: "waits"})
	}
	_ = rows.Close()
	if err != nil {
		return nil, "", err
	}
	for i := range out {
		if _, err = tx.ExecContext(ctx, `INSERT INTO order_events (org_id, order_id, operation_id, kind, from_status, to_status, source, by_user, at)
			VALUES ($1, $2, $3, 'operation', 'ready', 'pending', 'routing', $4, $5)`, org, order, out[i].op, by, now); err != nil {
			return nil, "", err
		}
	}
	if orderStatus == StatusCompleted {
		return out, ActionReopen, nil
	}
	return out, "", nil
}

// countSlot is how finely the pieces made are kept: a shift begins at a
// quarter of an hour, and an hour is four of them.
const countSlot = 15 * time.Minute

// setQuantities sets the good and scrap pieces of a job (its row locked) and
// adds rework to its reworked ones; the difference goes to the production of
// this quarter of an hour.
func (s *Store) setQuantities(ctx context.Context, tx *sql.Tx, k counted, id int64, good, scrap, rework float64) error {
	var dGood, dScrap float64
	//nolint:gosec // G202: the names of tables and columns are this package's constants
	err := tx.QueryRowContext(ctx, `UPDATE `+k.owner+` t SET good_qty = $2, scrap_qty = $3, rework_qty = t.rework_qty + $4, updated_at = NOW()
		FROM (SELECT good_qty AS good, scrap_qty AS scrap FROM `+k.owner+` WHERE id = $1) was
		WHERE t.id = $1 RETURNING t.good_qty - was.good, t.scrap_qty - was.scrap`, id, good, scrap, rework).Scan(&dGood, &dScrap)
	if err != nil || (dGood == 0 && dScrap == 0 && rework == 0) {
		return err
	}
	return s.addCount(ctx, tx, k, id, dGood, dScrap, rework)
}

func (s *Store) addCount(ctx context.Context, tx *sql.Tx, k counted, id int64, good, scrap, rework float64) error {
	at := s.now().UTC().Truncate(countSlot)
	owner := `SELECT o.org_id, o.id AS order_id, NULL::bigint AS operation_id, o.asset_id, TRUE AS last FROM production_orders o WHERE o.id = $1`
	if k == countedOperation {
		owner = `SELECT p.org_id, p.order_id, p.id AS operation_id, p.asset_id, p.stage = (SELECT MAX(x.stage) FROM production_order_operations x
			WHERE x.order_id = p.order_id) AS last FROM production_order_operations p WHERE p.id = $1`
	}
	var org int
	//nolint:gosec // G202: owner is one of the two constants above
	if err := tx.QueryRowContext(ctx, `SELECT org_id FROM (`+owner+`) w`, id).Scan(&org); err != nil {
		return err
	}
	shift, day := s.shiftDay(ctx, org, s.now())
	//nolint:gosec // G202: owner is one of the two constants above
	_, err := tx.ExecContext(ctx, `INSERT INTO production_counts AS c (org_id, order_id, operation_id, asset_id, last, at, shift_id, shift_day, good, scrap, rework)
		SELECT w.org_id, w.order_id, w.operation_id, w.asset_id, w.last, $2::timestamptz, $3::int, $4::date, $5::float8, $6::float8, $7::float8 FROM (`+owner+`) w
		ON CONFLICT (order_id, COALESCE(operation_id, 0), at, COALESCE(shift_id, 0)) DO UPDATE
		SET good = c.good + EXCLUDED.good, scrap = c.scrap + EXCLUDED.scrap, rework = c.rework + EXCLUDED.rework`,
		id, at, nullInt(&shift), day, good, scrap, rework)
	return err
}

// shiftDay is the shift running at a time (0 for none) and the day it began:
// what a night shift makes after midnight is of the day before.
func (s *Store) shiftDay(ctx context.Context, org int, at time.Time) (int, string) {
	zone := s.zone(ctx, org)
	day := at.In(zone).Format(time.DateOnly)
	list, err := shifts.Load(ctx, s.DB, shifts.Scope{OrgID: org})
	if err != nil || len(list) == 0 || shifts.FactoryDefault(list) {
		return 0, day
	}
	sh, start, _ := shifts.ActiveAtIn(list, at, zone)
	if sh == nil {
		return 0, day
	}
	return sh.ID, start.In(zone).Format(time.DateOnly)
}

func (s *Store) checkDefect(ctx context.Context, q querier, org, id int) error {
	if id == 0 {
		return nil
	}
	var active bool
	err := q.QueryRowContext(ctx, `SELECT active FROM quality_defect_codes WHERE id = $1 AND org_id = $2`, id, org).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !active) {
		return invalid("defect_id %d is not a scrap reason in use", id)
	}
	return err
}

// ProductionQuery is what a production report adds up, and by what.
type ProductionQuery struct {
	// GroupBy: shift (default: each shift of each day), hour, day, order,
	// item, machine, operator, reason.
	GroupBy  string
	From, To time.Time
	AssetIDs []int
	OrderID  int64
	// Plant narrows the report to the machines an account may see.
	Plant *plantscope.Scope
}

// ProductionRow is one line of the report.
type ProductionRow struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Day is the day of a shift, of a day, or the hour's beginning.
	Day     string  `json:"day,omitempty"`
	AssetID *int    `json:"asset_id,omitempty"`
	Good    float64 `json:"good"`
	Scrap   float64 `json:"scrap"`
	Rework  float64 `json:"rework"`
	// Quality is good over all, FirstPass good without rework over all, %.
	Quality   *float64 `json:"quality,omitempty"`
	FirstPass *float64 `json:"first_pass,omitempty"`
	// Planned is the quantity ordered, Made what is good of it so far, in the
	// period or before: by order and by item.
	Planned *float64 `json:"planned,omitempty"`
	Made    *float64 `json:"made,omitempty"`
}

// ProductionReport is the pieces made in a period.
type ProductionReport struct {
	GroupBy string          `json:"group_by"`
	From    time.Time       `json:"from"`
	To      time.Time       `json:"to"`
	Rows    []ProductionRow `json:"rows"`
	Total   ProductionRow   `json:"total"`
	// Truncated: there are more rows than these.
	Truncated bool `json:"truncated,omitempty"`
}

// maxProductionRows is how many rows a report has at most.
const maxProductionRows = 2000

func (r *ProductionRow) rates() {
	if all := r.Good + r.Scrap; all > 0 {
		q, f := 100*r.Good/all, 100*(r.Good-r.Rework)/all
		if f < 0 {
			f = 0
		}
		r.Quality, r.FirstPass = &q, &f
	}
}

// Production adds up the pieces made in a period. Good pieces of an order
// that runs a routing are those of its last stage, scrap and rework every
// stage's; by machine, each machine has all of its own. By operator and by
// reason it reads what was entered by hand: a counter says neither.
func (s *Store) Production(ctx context.Context, org int, q *ProductionQuery) (*ProductionReport, error) {
	if q.GroupBy == "" {
		q.GroupBy = "shift"
	}
	zone := s.zone(ctx, org).String()
	if zone == time.Local.String() {
		zone = "UTC" // the server's, without a name the database knows
	}
	const good = `SUM(CASE WHEN c.last THEN c.good ELSE 0 END)`
	type shape struct{ key, label, day, asset, good, plan, order string }
	shapes := map[string]shape{
		"shift": {key: `c.shift_day::text || ' ' || COALESCE(c.shift_id, 0)::text`, label: `COALESCE(MAX(sh.name), '')`, day: `MAX(c.shift_day)::text`,
			order: `MAX(c.shift_day), MIN(c.at)`},
		"hour":    {key: `to_char(date_trunc('hour', c.at AT TIME ZONE $6), 'YYYY-MM-DD"T"HH24:MI')`, order: `1`},
		"day":     {key: `to_char(c.at AT TIME ZONE $6, 'YYYY-MM-DD')`, order: `1`},
		"order":   {key: `o.id::text`, label: `MAX(o.code)`, plan: `MAX(o.quantity), MAX(o.good_qty)`, order: `MAX(o.code), 1`},
		"machine": {key: `COALESCE(c.asset_id, 0)::text`, label: `COALESCE(MAX(a.name), '')`, asset: `MAX(c.asset_id)`, good: `SUM(c.good)`, order: `2, 1`},
		"item":    {key: `o.item`, label: `MAX(o.item_description)`, order: `1`},
	}
	args := []interface{}{org, q.From, q.To, pq.Array(q.AssetIDs), q.OrderID, zone}
	where := `c.org_id = $1 AND c.at >= $2 AND c.at < $3 AND (COALESCE(cardinality($4::int[]), 0) = 0 OR c.asset_id = ANY($4)) AND ($5::bigint = 0 OR c.order_id = $5) AND $6 <> '' AND ` + q.Plant.Areas("a.area_id")
	from := ` FROM production_counts c JOIN production_orders o ON o.id = c.order_id LEFT JOIN assets a ON a.id = c.asset_id LEFT JOIN shifts sh ON sh.id = c.shift_id WHERE ` + where
	rep := &ProductionReport{GroupBy: q.GroupBy, From: q.From, To: q.To, Rows: []ProductionRow{}}
	if err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(`+good+`, 0), COALESCE(SUM(c.scrap), 0), COALESCE(SUM(c.rework), 0)`+from, args...).
		Scan(&rep.Total.Good, &rep.Total.Scrap, &rep.Total.Rework); err != nil {
		return nil, err
	}
	rep.Total.rates()
	var query string
	sh, ok := shapes[q.GroupBy]
	switch {
	case ok:
		orElse := func(v, def string) string {
			if v == "" {
				return def
			}
			return v
		}
		query = `SELECT ` + sh.key + `, ` + orElse(sh.label, `''`) + `, ` + orElse(sh.day, `''`) + `, ` + orElse(sh.asset, `NULL::int`) + `, ` +
			orElse(sh.good, good) + `, SUM(c.scrap), SUM(c.rework), ` + orElse(sh.plan, `NULL::float8, NULL::float8`) + from +
			` GROUP BY 1 ORDER BY ` + sh.order
		if q.GroupBy == "item" {
			// Each order once, however many quarters of an hour it took.
			query = `SELECT x.item, MAX(x.label), '', NULL::int, SUM(x.good), SUM(x.scrap), SUM(x.rework), SUM(x.quantity), SUM(x.made) FROM (
				SELECT o.item, MAX(o.item_description) AS label, ` + good + ` AS good, SUM(c.scrap) AS scrap, SUM(c.rework) AS rework,
				MAX(o.quantity) AS quantity, MAX(o.good_qty) AS made` + from + ` GROUP BY o.id, o.item) x GROUP BY 1 ORDER BY 1`
		}
	case q.GroupBy == "operator" || q.GroupBy == "reason":
		key, label, only := `e.by_user`, `''`, ``
		if q.GroupBy == "reason" {
			key, label, only = `COALESCE(d.code, '')`, `COALESCE(MAX(d.name), '')`, ` AND e.scrap_delta <> 0`
		}
		query = `SELECT ` + key + `, ` + label + `, '', NULL::int, SUM(CASE WHEN p.id IS NULL OR p.stage = (SELECT MAX(x.stage) FROM production_order_operations x
				WHERE x.order_id = e.order_id) THEN e.good_delta ELSE 0 END), SUM(e.scrap_delta), SUM(e.rework_delta), NULL::float8, NULL::float8
			FROM order_events e JOIN production_orders o ON o.id = e.order_id LEFT JOIN production_order_operations p ON p.id = e.operation_id
			LEFT JOIN quality_defect_codes d ON d.id = e.defect_id LEFT JOIN assets a ON a.id = COALESCE(p.asset_id, o.asset_id)
			WHERE e.org_id = $1 AND e.kind = 'quantity' AND e.at >= $2 AND e.at < $3
			AND (COALESCE(cardinality($4::int[]), 0) = 0 OR COALESCE(p.asset_id, o.asset_id) = ANY($4))
			AND ($5::bigint = 0 OR e.order_id = $5) AND $6 <> '' AND ` + q.Plant.Areas("a.area_id") + only + ` GROUP BY 1 ORDER BY 6 DESC, 1`
	default:
		return nil, invalid("group_by: shift, hour, day, order, item, machine, operator or reason")
	}
	rows, err := s.DB.QueryContext(ctx, query+` LIMIT `+strconv.Itoa(maxProductionRows+1), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	given := 0.0
	for rows.Next() {
		var r ProductionRow
		var asset sql.NullInt64
		var planned, made sql.NullFloat64
		if err = rows.Scan(&r.Key, &r.Label, &r.Day, &asset, &r.Good, &r.Scrap, &r.Rework, &planned, &made); err != nil {
			return nil, err
		}
		if len(rep.Rows) == maxProductionRows {
			rep.Truncated = true
			break
		}
		r.AssetID, r.Planned, r.Made = intPtr(asset), floatPtr(planned), floatPtr(made)
		if q.GroupBy == "reason" {
			r.Good, r.Rework = 0, 0
			if r.Key == "" {
				continue // with the scrap the counters saw, below
			}
			given += r.Scrap
		} else {
			r.rates()
		}
		rep.Rows = append(rep.Rows, r)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if rest := rep.Total.Scrap - given; q.GroupBy == "reason" && rest > 1e-9 {
		rep.Rows = append(rep.Rows, ProductionRow{Scrap: rest})
	}
	return rep, nil
}
