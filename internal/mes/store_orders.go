package mes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Order is a production order (ISA-95 job order).
type Order struct {
	ID              int64           `json:"id"`
	OrgID           int             `json:"org_id"`
	Code            string          `json:"code"`
	Item            string          `json:"item"`
	ItemDescription string          `json:"item_description"`
	Quantity        float64         `json:"quantity"`
	UOM             string          `json:"uom"`
	AssetID         *int            `json:"asset_id,omitempty"`
	AssetName       string          `json:"asset_name,omitempty"`
	Line            string          `json:"line"`
	Routing         json.RawMessage `json:"routing"`
	Status          string          `json:"status"`
	Good            float64         `json:"good_qty"`
	Scrap           float64         `json:"scrap_qty"`
	GoodTagID       *int            `json:"good_tag_id,omitempty"`
	TotalTagID      *int            `json:"total_tag_id,omitempty"`
	ScrapTagID      *int            `json:"scrap_tag_id,omitempty"`
	CounterMax      float64         `json:"counter_max"`
	IdealCycleS     float64         `json:"ideal_cycle_s"`
	PlannedStart    *time.Time      `json:"planned_start,omitempty"`
	PlannedEnd      *time.Time      `json:"planned_end,omitempty"`
	StartedAt       *time.Time      `json:"started_at,omitempty"`
	CompletedAt     *time.Time      `json:"completed_at,omitempty"`
	ClosedAt        *time.Time      `json:"closed_at,omitempty"`
	Source          string          `json:"source"`
	ConnectorID     *int            `json:"connector_id,omitempty"`
	ExternalRef     string          `json:"external_ref,omitempty"`
	Notes           string          `json:"notes"`
	CreatedBy       string          `json:"created_by,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
	// Progress is good over the ordered quantity, %.
	Progress float64 `json:"progress"`
	// Operations is how many operations its routing has: 0, the order runs
	// as a whole; more, it runs operation by operation (docs/modules/MES.md).
	Operations int `json:"operations"`
	// CurrentOperation is the operation the order is at (one order read).
	CurrentOperation *Operation `json:"current_operation,omitempty"`
	// Custom are the organization's own fields (docs/modules/CUSTOM_FIELDS.md):
	// every value stored; a handler keeps those the caller's role sees.
	Custom map[string]interface{} `json:"custom"`

	steps      []RoutingStep // a routing applyInput read, to execute
	routingSet bool
}

// OrderEvent is one line of an order's history.
type OrderEvent struct {
	ID         int64     `json:"id"`
	Kind       string    `json:"kind"`
	FromStatus string    `json:"from_status,omitempty"`
	ToStatus   string    `json:"to_status,omitempty"`
	GoodDelta  float64   `json:"good_delta,omitempty"`
	ScrapDelta float64   `json:"scrap_delta,omitempty"`
	Source     string    `json:"source"`
	Reason     string    `json:"reason,omitempty"`
	By         string    `json:"by,omitempty"`
	ShiftID    *int      `json:"shift_id,omitempty"`
	At         time.Time `json:"at"`
}

const orderCols = `o.id, o.org_id, o.code, o.item, o.item_description, o.quantity, o.uom, o.asset_id,
	COALESCE(a.name, ''), o.line, o.routing, o.status, o.good_qty, o.scrap_qty, o.good_tag_id, o.total_tag_id,
	o.scrap_tag_id, o.counter_max, o.ideal_cycle_s, o.planned_start, o.planned_end, o.started_at, o.completed_at,
	o.closed_at, o.source, o.connector_id, o.external_ref, o.notes, o.created_by, o.created_at, o.updated_at,
	(SELECT COUNT(*) FROM production_order_operations x WHERE x.order_id = o.id), o.custom`

const orderFrom = ` FROM production_orders o LEFT JOIN assets a ON a.id = o.asset_id `

func scanOrder(sc interface{ Scan(...interface{}) error }) (*Order, error) {
	var o Order
	var asset, good, total, scrap, conn sql.NullInt64
	var ps, pe, st, co, cl sql.NullTime
	var routing, custom []byte
	if err := sc.Scan(&o.ID, &o.OrgID, &o.Code, &o.Item, &o.ItemDescription, &o.Quantity, &o.UOM, &asset,
		&o.AssetName, &o.Line, &routing, &o.Status, &o.Good, &o.Scrap, &good, &total, &scrap, &o.CounterMax,
		&o.IdealCycleS, &ps, &pe, &st, &co, &cl, &o.Source, &conn, &o.ExternalRef, &o.Notes, &o.CreatedBy,
		&o.CreatedAt, &o.UpdatedAt, &o.Operations, &custom); err != nil {
		return nil, err
	}
	o.Custom = customfields.Decode(custom)
	o.AssetID, o.GoodTagID, o.TotalTagID, o.ScrapTagID, o.ConnectorID = intPtr(asset), intPtr(good), intPtr(total), intPtr(scrap), intPtr(conn)
	o.PlannedStart, o.PlannedEnd, o.StartedAt, o.CompletedAt, o.ClosedAt = timePtr(ps), timePtr(pe), timePtr(st), timePtr(co), timePtr(cl)
	o.Routing = json.RawMessage(routing)
	if len(o.Routing) == 0 {
		o.Routing = json.RawMessage("[]")
	}
	if o.Quantity > 0 {
		o.Progress = math.Min(100, 100*o.Good/o.Quantity)
	}
	return &o, nil
}

// OrderFilter narrows a list.
type OrderFilter struct {
	Status  []string
	AssetID int
	Query   string
	Limit   int
	// Custom filters and sorts by custom fields; Role is whose fields.
	Custom customfields.Query
	Role   string
	// Cursor continues a list where a page ended (the NextCursor of its last
	// order); the default order only.
	Cursor string
	// ActiveFrom and ActiveTo keep the orders that ran in a period (started
	// before its end, not completed before its start), by start: what a
	// report lists.
	ActiveFrom, ActiveTo time.Time
	// AssetIDs keeps the orders of these machines.
	AssetIDs []int
}

// orderRank is the default order of a list: what runs, what is paused,
// what is released, what is planned, then the rest, newest first in each.
// An index has the same expressions (db.MigrateMESPerformance), so a page
// is read from it, not sorted out of every order.
const (
	orderRank  = `(CASE o.status WHEN 'running' THEN 0 WHEN 'paused' THEN 1 WHEN 'released' THEN 2 WHEN 'planned' THEN 3 ELSE 4 END)`
	orderWhen  = `COALESCE(o.planned_start, o.created_at)`
	orderByDef = orderRank + `, ` + orderWhen + ` DESC, o.id DESC`
)

func statusRank(status string) int {
	switch status {
	case StatusRunning:
		return 0
	case StatusPaused:
		return 1
	case StatusReleased:
		return 2
	case StatusPlanned:
		return 3
	}
	return 4
}

// NextCursor is where a list in the default order continues after o.
func (o *Order) NextCursor() string {
	at := o.CreatedAt
	if o.PlannedStart != nil {
		at = *o.PlannedStart
	}
	return fmt.Sprintf("%d.%d.%d", statusRank(o.Status), at.UnixMicro(), o.ID)
}

func parseOrderCursor(c string) (rank int, at time.Time, id int64, ok bool) {
	p := strings.Split(c, ".")
	if len(p) != 3 {
		return 0, time.Time{}, 0, false
	}
	r, err1 := strconv.Atoi(p[0])
	us, err2 := strconv.ParseInt(p[1], 10, 64)
	n, err3 := strconv.ParseInt(p[2], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || r < 0 || r > 4 {
		return 0, time.Time{}, 0, false
	}
	return r, time.UnixMicro(us), n, true
}

// ListOrders lists the organization's orders: by default what runs first,
// then newest first, a page at a time (Cursor continues a list); by a
// custom field when the filter sorts by one; by start for a period
// (ActiveFrom/ActiveTo).
//
//nolint:gocyclo // one clause per filter
func (s *Store) ListOrders(ctx context.Context, org int, f OrderFilter) ([]Order, error) {
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 200
	}
	f.Custom.Search = strings.TrimSpace(f.Query)
	var cl customfields.Clause
	if !f.Custom.Empty() {
		defs, err := s.cf().Definitions(ctx, org, customfields.ProductionOrder, false)
		if err != nil {
			return nil, err
		}
		role := f.Role
		if role == "" {
			role = customfields.RoleAdmin
		}
		if cl, err = customfields.Build(defs, role, customfields.ProductionOrder, "o", "$1", 6, f.Custom); err != nil {
			return nil, err
		}
	}
	args := append([]interface{}{org, pq.Array(f.Status), f.AssetID, strings.TrimSpace(f.Query), f.Limit}, cl.Args...)
	arg := func(v interface{}) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	// Each filter is a clause only when it is given: the planner then sees
	// the index that answers the page.
	where := ` WHERE o.org_id = $1 AND ($2::text[] IS NULL OR $3::int IS NULL OR $4::text IS NULL OR TRUE)`
	if len(f.Status) > 0 {
		where += ` AND o.status = ANY($2)`
	}
	if f.AssetID > 0 {
		where += ` AND o.asset_id = $3`
	}
	if len(f.AssetIDs) > 0 {
		where += ` AND o.asset_id = ANY(` + arg(pq.Array(f.AssetIDs)) + `::int[])`
	}
	if strings.TrimSpace(f.Query) != "" {
		search := `o.code ILIKE '%' || $4 || '%' OR o.item ILIKE '%' || $4 || '%' OR o.item_description ILIKE '%' || $4 || '%'
			OR o.external_ref ILIKE '%' || $4 || '%'`
		if cl.Search != "" {
			search += ` OR ` + cl.Search
		}
		where += ` AND (` + search + `)`
	}
	where += cl.Where
	query := func(where, order string) ([]Order, error) {
		rows, err := s.DB.QueryContext(ctx, `SELECT `+orderCols+orderFrom+where+` ORDER BY `+order+` LIMIT $5`, args...)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		out := []Order{}
		for rows.Next() {
			o, err := scanOrder(rows)
			if err != nil {
				return nil, err
			}
			out = append(out, *o)
		}
		return out, rows.Err()
	}
	switch {
	case !f.ActiveFrom.IsZero() || !f.ActiveTo.IsZero():
		where += ` AND o.started_at IS NOT NULL`
		if !f.ActiveTo.IsZero() {
			where += ` AND o.started_at < ` + arg(f.ActiveTo)
		}
		if !f.ActiveFrom.IsZero() {
			where += ` AND (o.completed_at IS NULL OR o.completed_at >= ` + arg(f.ActiveFrom) + `)`
		}
		return query(where, `o.started_at, o.id`)
	case cl.Order != "":
		return query(where, cl.Order+`, o.id DESC`)
	case f.Cursor == "":
		return query(where, orderByDef)
	}
	// A page after a cursor: the rest of the cursor's rank, then the ranks
	// after it — each read in the index's order.
	rank, at, id, ok := parseOrderCursor(f.Cursor)
	if !ok {
		return nil, invalid("cursor: not one this list gave")
	}
	r, t, i := arg(rank), arg(at), arg(id)
	out, err := query(where+` AND `+orderRank+` = `+r+` AND (`+orderWhen+`, o.id) < (`+t+`::timestamptz, `+i+`::bigint)`, orderByDef)
	if err != nil || len(out) >= f.Limit {
		return out, err
	}
	more, err := query(where+` AND `+orderRank+` > `+r, orderByDef)
	if err != nil {
		return nil, err
	}
	out = append(out, more...)
	if len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

// GetOrder reads one order, with the operation it is at when it runs a
// routing.
func (s *Store) GetOrder(ctx context.Context, org int, id int64) (*Order, error) {
	o, err := scanOrder(s.DB.QueryRowContext(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.id = $1 AND o.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err == nil && o.Operations > 0 {
		o.CurrentOperation = s.currentOperation(ctx, org, o.ID)
	}
	return o, err
}

// OrderByCode reads one order by its code.
func (s *Store) OrderByCode(ctx context.Context, org int, code string) (*Order, error) {
	o, err := scanOrder(s.DB.QueryRowContext(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.code = $1 AND o.org_id = $2`, code, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return o, err
}

// OrderInput is what a client may set on an order.
type OrderInput struct {
	Code            *string          `json:"code"`
	Item            *string          `json:"item"`
	ItemDescription *string          `json:"item_description"`
	Quantity        *float64         `json:"quantity"`
	UOM             *string          `json:"uom"`
	AssetID         *int             `json:"asset_id"`
	Line            *string          `json:"line"`
	Routing         *json.RawMessage `json:"routing"`
	GoodTagID       *int             `json:"good_tag_id"`
	TotalTagID      *int             `json:"total_tag_id"`
	ScrapTagID      *int             `json:"scrap_tag_id"`
	CounterMax      *float64         `json:"counter_max"`
	IdealCycleS     *float64         `json:"ideal_cycle_s"`
	PlannedStart    *time.Time       `json:"planned_start"`
	PlannedEnd      *time.Time       `json:"planned_end"`
	Notes           *string          `json:"notes"`
	// Custom sets custom fields (null or "" clears one); Actor is who
	// writes them (the handler's caller; an internal writer when empty).
	Custom map[string]interface{} `json:"custom"`
	Actor  customfields.Actor     `json:"-"`

	// lenientRouting: an ERP's routing, whose machines may be unknown here
	// (the operation then has none) instead of refused.
	lenientRouting bool
	// fromERP: an order an ERP sends: the defaults apply, the required
	// fields are left to fill here (the ERP does not know them).
	fromERP bool
	// Automatic: an order the platform makes for itself (a batch's,
	// docs/modules/BATCH.md): as an ERP's, the required fields are left to fill.
	Automatic bool `json:"-"`
}

// apply sets the given fields on o, checking them.
func (s *Store) applyInput(ctx context.Context, org int, o *Order, in *OrderInput) error {
	if err := applyText(o, in); err != nil {
		return err
	}
	if err := applyNumbers(o, in); err != nil {
		return err
	}
	if in.AssetID != nil {
		o.AssetID = nil
		if *in.AssetID > 0 {
			if err := s.assetOf(ctx, org, *in.AssetID); err != nil {
				return err
			}
			id := *in.AssetID
			o.AssetID = &id
		}
	}
	for _, t := range []struct {
		in  *int
		dst **int
	}{{in.GoodTagID, &o.GoodTagID}, {in.TotalTagID, &o.TotalTagID}, {in.ScrapTagID, &o.ScrapTagID}} {
		if t.in == nil {
			continue
		}
		*t.dst = nil
		if *t.in > 0 {
			if err := s.tagOf(ctx, org, *t.in); err != nil {
				return err
			}
			id := *t.in
			*t.dst = &id
		}
	}
	if in.Routing != nil {
		steps, err := ParseRouting(*in.Routing)
		if err != nil {
			return invalid("%v", err)
		}
		if err := s.resolveRouting(ctx, org, steps, in.lenientRouting); err != nil {
			return err
		}
		if err := s.checkStepCustom(ctx, org, steps, in.Actor); err != nil {
			return err
		}
		o.steps, o.routingSet = steps, true
		o.Routing = routingJSON(steps)
	}
	return applyPlan(o, in)
}

// applyText sets the order's words.
func applyText(o *Order, in *OrderInput) error {
	for _, f := range []struct {
		p   *string
		d   *string
		max int
		w   string
	}{{in.Code, &o.Code, 80, "code"}, {in.Item, &o.Item, 120, "item"}, {in.ItemDescription, &o.ItemDescription, 500, "item_description"},
		{in.UOM, &o.UOM, 20, "uom"}, {in.Line, &o.Line, 120, "line"}, {in.Notes, &o.Notes, 2000, "notes"}} {
		if f.p == nil {
			continue
		}
		v := strings.TrimSpace(*f.p)
		if len(v) > f.max {
			return invalid("%s: at most %d characters", f.w, f.max)
		}
		*f.d = v
	}
	if o.Code == "" {
		return invalid("an order needs a code")
	}
	return nil
}

// applyNumbers sets the order's quantities, zero or more.
func applyNumbers(o *Order, in *OrderInput) error {
	for _, f := range []struct {
		p *float64
		d *float64
		w string
	}{{in.Quantity, &o.Quantity, "quantity"}, {in.CounterMax, &o.CounterMax, "counter_max"}, {in.IdealCycleS, &o.IdealCycleS, "ideal_cycle_s"}} {
		if f.p == nil {
			continue
		}
		if *f.p < 0 || math.IsNaN(*f.p) || math.IsInf(*f.p, 0) {
			return invalid("%s must be zero or more", f.w)
		}
		*f.d = *f.p
	}
	return nil
}

// applyPlan sets the planned dates.
func applyPlan(o *Order, in *OrderInput) error {
	if in.PlannedStart != nil {
		t := *in.PlannedStart
		o.PlannedStart = &t
	}
	if in.PlannedEnd != nil {
		t := *in.PlannedEnd
		o.PlannedEnd = &t
	}
	if o.PlannedStart != nil && o.PlannedEnd != nil && o.PlannedEnd.Before(*o.PlannedStart) {
		return invalid("planned_end is before planned_start")
	}
	return nil
}

// CreateOrder creates an order in state planned.
func (s *Store) CreateOrder(ctx context.Context, org int, in *OrderInput, by, source string, connector int, extRef string) (*Order, error) {
	o := &Order{OrgID: org, UOM: "pz", Routing: json.RawMessage("[]"), Status: StatusPlanned}
	if err := s.applyInput(ctx, org, o, in); err != nil {
		return nil, err
	}
	custom, err := s.cf().Check(ctx, org, customfields.ProductionOrder, customfields.Write{Actor: actorOr(in.Actor), Creating: true,
		Automatic: in.fromERP || in.Automatic, State: StatusPlanned, Input: in.Custom})
	if err != nil {
		return nil, err
	}
	if source == "" {
		source = "manual"
	}
	var id int64
	err = s.DB.QueryRowContext(ctx, `
		INSERT INTO production_orders (org_id, code, item, item_description, quantity, uom, asset_id, line, routing,
			good_tag_id, total_tag_id, scrap_tag_id, counter_max, ideal_cycle_s, planned_start, planned_end, notes,
			created_by, source, connector_id, external_ref, custom)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22) RETURNING id`,
		org, o.Code, o.Item, o.ItemDescription, o.Quantity, o.UOM, nullInt(o.AssetID), o.Line, []byte(o.Routing),
		nullInt(o.GoodTagID), nullInt(o.TotalTagID), nullInt(o.ScrapTagID), o.CounterMax, o.IdealCycleS,
		o.PlannedStart, o.PlannedEnd, o.Notes, by, source, nullInt(&connector), extRef, customfields.Encode(custom)).Scan(&id)
	if err != nil {
		if pqUnique(err) {
			return nil, invalid("an order with code %q exists already", o.Code)
		}
		return nil, err
	}
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO order_events (org_id, order_id, kind, to_status, source, by_user)
		VALUES ($1, $2, 'status', 'planned', $3, $4)`, org, id, source, by)
	if len(o.steps) > 0 {
		o.ID = id
		if err := replaceOperations(ctx, s.DB, o, o.steps); err != nil {
			_, _ = s.DB.ExecContext(ctx, `DELETE FROM production_orders WHERE id = $1`, id)
			return nil, err
		}
	}
	return s.GetOrder(ctx, org, id)
}

func pqUnique(err error) bool {
	var pe *pq.Error
	return errors.As(err, &pe) && pe.Code == "23505"
}

// UpdateOrder changes an order's fields. Once it has started, only the
// notes, the ideal cycle and the planned dates may change: what it is and
// where it runs are history.
func (s *Store) UpdateOrder(ctx context.Context, org int, id int64, in *OrderInput) (*Order, error) {
	o, err := s.GetOrder(ctx, org, id)
	if err != nil {
		return nil, err
	}
	notStarted := o.Status == StatusPlanned || o.Status == StatusReleased
	if !notStarted {
		if in.Code != nil || in.Item != nil || in.AssetID != nil || in.GoodTagID != nil || in.TotalTagID != nil ||
			in.ScrapTagID != nil || in.CounterMax != nil || in.UOM != nil {
			return nil, invalid("the order has started: only notes, quantity, ideal cycle and planned dates may change")
		}
		if in.Routing != nil {
			return nil, invalid("the order has started: its routing is being executed and cannot change")
		}
	}
	if err = s.applyInput(ctx, org, o, in); err != nil {
		return nil, err
	}
	custom := o.Custom
	if in.Custom != nil {
		if custom, err = s.cf().Check(ctx, org, customfields.ProductionOrder, customfields.Write{Actor: actorOr(in.Actor),
			State: o.Status, Current: o.Custom, Input: in.Custom}); err != nil {
			return nil, err
		}
	}
	// The custom values are written only when given: a write that does
	// not name them never overwrites one made meanwhile.
	_, err = s.DB.ExecContext(ctx, `
		UPDATE production_orders SET code=$3, item=$4, item_description=$5, quantity=$6, uom=$7, asset_id=$8, line=$9,
			routing=$10, good_tag_id=$11, total_tag_id=$12, scrap_tag_id=$13, counter_max=$14, ideal_cycle_s=$15,
			planned_start=$16, planned_end=$17, notes=$18, custom = CASE WHEN $19 THEN $20::jsonb ELSE custom END, updated_at=NOW()
		WHERE id = $1 AND org_id = $2`,
		id, org, o.Code, o.Item, o.ItemDescription, o.Quantity, o.UOM, nullInt(o.AssetID), o.Line, []byte(o.Routing),
		nullInt(o.GoodTagID), nullInt(o.TotalTagID), nullInt(o.ScrapTagID), o.CounterMax, o.IdealCycleS,
		o.PlannedStart, o.PlannedEnd, o.Notes, in.Custom != nil, customfields.Encode(custom))
	if err != nil {
		if pqUnique(err) {
			return nil, invalid("an order with code %q exists already", o.Code)
		}
		return nil, err
	}
	// The operations follow the routing (the quantity, the machine and its
	// counters) while the order has not started.
	if notStarted && (o.routingSet || in.Quantity != nil || in.AssetID != nil || in.GoodTagID != nil || in.TotalTagID != nil ||
		in.ScrapTagID != nil || in.CounterMax != nil) {
		steps := o.steps
		if !o.routingSet {
			steps, _ = ParseRouting(o.Routing)
		}
		if o.routingSet || len(steps) > 0 {
			if err = s.rebuildOperations(ctx, org, o, steps); err != nil {
				return nil, err
			}
		}
	}
	s.kick()
	return s.GetOrder(ctx, org, id)
}

// rebuildOperations makes a not-started order's operations again; a
// released order's first stage is ready at once.
func (s *Store) rebuildOperations(ctx context.Context, org int, o *Order, steps []RoutingStep) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = replaceOperations(ctx, tx, o, steps); err != nil {
		return err
	}
	if o.Status == StatusReleased {
		if _, err = s.advanceOperations(ctx, tx, org, o.ID, "routing", s.now()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteOrder deletes an order that never ran.
func (s *Store) DeleteOrder(ctx context.Context, org int, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM production_orders WHERE id = $1 AND org_id = $2 AND status IN ('planned','released')`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.GetOrder(ctx, org, id); err != nil {
			return err
		}
		return invalid("only a planned or released order can be deleted; close it instead")
	}
	return nil
}

// ApplyAction moves an order through its lifecycle. At most one order is
// active (running or paused) on a machine: starting a second one is a
// conflict. An order that runs a routing makes its first operations ready
// when released or started, pauses its running operations with it, and is
// completed by its last operation (completing it by hand is refused while
// an operation is not completed).
func (s *Store) ApplyAction(ctx context.Context, org int, id int64, action, by, reason string) (*Order, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	from, _, opEvents, err := s.orderTransition(ctx, tx, org, id, action, by, reason, "manual", s.now())
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	o, err := s.GetOrder(ctx, org, id)
	if err == nil && s.Hooks.OrderChanged != nil {
		s.Hooks.OrderChanged(org, o, action, from)
	}
	if err == nil && len(opEvents) > 0 {
		s.afterOperations(ctx, org, id, opEvents)
	}
	s.kick()
	return o, err
}

// orderTransition moves an order in a transaction (its row locked) and
// records the event; with a routing its operations follow (the events of
// those that moved are returned).
func (s *Store) orderTransition(ctx context.Context, tx *sql.Tx, org int, id int64, action, by, reason, source string,
	now time.Time) (string, string, []opTransitionEvent, error) {
	var from string
	var asset sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT status, asset_id FROM production_orders WHERE id = $1 AND org_id = $2 FOR UPDATE`,
		id, org).Scan(&from, &asset); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", nil, ErrNotFound
		}
		return "", "", nil, err
	}
	to, err := Transition(from, action)
	if err != nil {
		return "", "", nil, invalid("%s", err.Error())
	}
	if action == ActionComplete || action == ActionClose {
		// An order a batch runs (docs/modules/BATCH.md) ends with its batch: the
		// engine completes it once the batch has ended.
		// (No batches table: a database the batch module never touched.)
		var batch string
		var hasBatches bool
		if herr := tx.QueryRowContext(ctx, `SELECT to_regclass('batches') IS NOT NULL`).Scan(&hasBatches); herr != nil {
			return "", "", nil, herr
		}
		berr := sql.ErrNoRows
		if hasBatches {
			berr = tx.QueryRowContext(ctx, `SELECT code FROM batches WHERE order_id = $1 AND org_id = $2
				AND status NOT IN ('complete','stopped','aborted') LIMIT 1`, id, org).Scan(&batch)
		}
		if berr == nil {
			return "", "", nil, &ConflictError{Msg: fmt.Sprintf("batch %s of this order has not ended: the order completes with it", batch)}
		}
		if !errors.Is(berr, sql.ErrNoRows) {
			return "", "", nil, berr
		}
	}
	routed := orderHasOperations(ctx, tx, id)
	if routed && action == ActionComplete {
		if err = operationsCompleted(ctx, tx, id); err != nil {
			return "", "", nil, err
		}
	}
	// A routing's operations check their own machines when they start.
	if Active(to) && !Active(from) && asset.Valid && !routed {
		if err = machineFree(ctx, tx, org, int(asset.Int64), id); err != nil {
			return "", "", nil, err
		}
	}
	set, withTime := statusColumns(to, action)
	args := []interface{}{id, to}
	if withTime {
		args = append(args, now)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE production_orders SET status = $2, updated_at = NOW()`+set+` WHERE id = $1`, args...); err != nil {
		return "", "", nil, err
	}
	if to == StatusRunning && !routed {
		// Each start (and resume) counts from the counters' value now: what
		// the machine counted before, or while the order was paused, is not
		// the order's. Without a current value the next reading is the start.
		if err = s.baselineCounters(ctx, tx, id); err != nil {
			return "", "", nil, err
		}
	}
	shift, _ := s.shiftAt(ctx, org, now)
	if _, err = tx.ExecContext(ctx, `INSERT INTO order_events (org_id, order_id, kind, from_status, to_status, source, reason, by_user, shift_id, at)
		VALUES ($1, $2, 'status', $3, $4, $5, $6, $7, $8, $9)`, org, id, from, to, source, reason, by, nullInt(&shift), now); err != nil {
		return "", "", nil, err
	}
	var events []opTransitionEvent
	if routed {
		if events, err = s.operationsFollow(ctx, tx, org, id, action, to, by, reason, now); err != nil {
			return "", "", nil, err
		}
	}
	return from, to, events, nil
}

// operationsCompleted refuses to complete by hand an order whose routing
// has an operation not completed.
func operationsCompleted(ctx context.Context, tx *sql.Tx, id int64) error {
	ops, err := opStates(ctx, tx, id)
	if err != nil {
		return err
	}
	if !AllCompleted(ops) {
		return invalid("the order runs a routing: complete its operations (the last one completes the order)")
	}
	return nil
}

// operationsFollow is what an order's move does to its routing: released or
// started, its first stage is ready; paused, its running operations pause.
func (s *Store) operationsFollow(ctx context.Context, tx *sql.Tx, org int, id int64, action, to, by, reason string,
	now time.Time) ([]opTransitionEvent, error) {
	switch {
	case to == StatusReleased || (to == StatusRunning && action == ActionStart):
		return s.advanceOperations(ctx, tx, org, id, by, now)
	case action == ActionPause:
		return s.pauseOperations(ctx, tx, org, id, by, reason, now)
	}
	return nil, nil
}

// pauseOperations pauses an order's running operations (the order paused).
func (s *Store) pauseOperations(ctx context.Context, tx *sql.Tx, org int, id int64, by, reason string, now time.Time) ([]opTransitionEvent, error) {
	rows, err := tx.QueryContext(ctx, `UPDATE production_order_operations SET status = 'paused', updated_at = NOW()
		WHERE order_id = $1 AND status = 'running' RETURNING id`, id)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var op int64
		if rows.Scan(&op) == nil {
			ids = append(ids, op)
		}
	}
	_ = rows.Close()
	var out []opTransitionEvent
	for _, op := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT INTO order_events (org_id, order_id, operation_id, kind, from_status, to_status, source, reason, by_user, at)
			VALUES ($1, $2, $3, 'operation', 'running', 'paused', 'order', $4, $5, $6)`, org, id, op, reason, by, now); err != nil {
			return nil, err
		}
		out = append(out, opTransitionEvent{op: op, from: OpRunning, to: OpPaused, event: ActionPause})
	}
	return out, nil
}

// machineFree refuses a second active order on a machine, and an order
// while an operation of another order's routing is active on it.
func machineFree(ctx context.Context, tx *sql.Tx, org, asset int, id int64) error {
	var other string
	err := tx.QueryRowContext(ctx, `SELECT code FROM production_orders o WHERE asset_id = $1 AND org_id = $2 AND id <> $3
		AND status IN ('running','paused') AND NOT EXISTS (SELECT 1 FROM production_order_operations x WHERE x.order_id = o.id) LIMIT 1`,
		asset, org, id).Scan(&other)
	if err == nil {
		return &ConflictError{Msg: "order " + other + " is active on this machine: pause and complete it first"}
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	err = tx.QueryRowContext(ctx, `SELECT o.code || ' ' || op.name FROM production_order_operations op JOIN production_orders o ON o.id = op.order_id
		WHERE op.asset_id = $1 AND op.org_id = $2 AND op.order_id <> $3 AND op.status IN ('running','paused') LIMIT 1`, asset, org, id).Scan(&other)
	if err == nil {
		return &ConflictError{Msg: "operation " + other + " is active on this machine: pause or complete it first"}
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

// statusColumns is what else a move to a state sets, and whether it takes
// the time ($3).
func statusColumns(to, action string) (string, bool) {
	switch to {
	case StatusRunning:
		return ", started_at = COALESCE(started_at, $3)", true
	case StatusCompleted:
		return ", completed_at = $3", true
	case StatusClosed:
		return ", closed_at = $3", true
	case StatusPaused:
		if action == ActionReopen {
			return ", completed_at = NULL", false
		}
	}
	return "", false
}

// baselineCounters sets where each counter of an order starts counting.
func (s *Store) baselineCounters(ctx context.Context, tx *sql.Tx, id int64) error {
	return s.baseline(ctx, tx, "production_orders", "production_order_counters", "order_id", id)
}

// baseline sets where each counter tag of an order or an operation (the
// row id of table) starts counting: the tag's current value, or the next
// reading without one. The counters live in counters, keyed by col.
func (s *Store) baseline(ctx context.Context, tx *sql.Tx, table, counters, col string, id int64) error {
	var good, total, scrap sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT good_tag_id, total_tag_id, scrap_tag_id FROM `+table+` WHERE id = $1`, id).
		Scan(&good, &total, &scrap); err != nil {
		return err
	}
	for role, tag := range map[string]sql.NullInt64{"good": good, "total": total, "scrap": scrap} {
		if !tag.Valid {
			continue
		}
		var last interface{}
		if s.Hooks.CurrentValue != nil {
			if v, ok := s.Hooks.CurrentValue(int(tag.Int64)); ok {
				last = v
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO `+counters+` (`+col+`, role, tag_id, last_value) VALUES ($1, $2, $3, $4)
			ON CONFLICT (`+col+`, role) DO UPDATE SET tag_id = EXCLUDED.tag_id, last_value = EXCLUDED.last_value, updated_at = NOW()`,
			id, role, tag.Int64, last); err != nil {
			return err
		}
	}
	return nil
}

// ConflictError is a request that clashes with the state (409).
type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string { return e.Msg }

// AddQuantity records good and scrap pieces entered by hand (negative to
// correct a mistake; the totals never go below zero).
func (s *Store) AddQuantity(ctx context.Context, org int, id int64, good, scrap float64, reason, by string) (*Order, error) {
	if math.IsNaN(good) || math.IsNaN(scrap) || math.IsInf(good, 0) || math.IsInf(scrap, 0) || (good == 0 && scrap == 0) {
		return nil, invalid("give good and/or scrap pieces")
	}
	o, err := s.GetOrder(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if o.Operations > 0 {
		// A routing's quantities are its operations': the one active now.
		if o.Status == StatusClosed {
			return nil, invalid("quantities are recorded on a running, paused or completed order")
		}
		op, qerr := s.quantityTarget(ctx, org, o)
		if qerr != nil {
			return nil, qerr
		}
		if _, err = s.AddOperationQuantity(ctx, org, id, op, good, scrap, reason, by); err != nil {
			return nil, err
		}
		o, err = s.GetOrder(ctx, org, id)
		if err == nil && s.Hooks.OrderChanged != nil {
			s.Hooks.OrderChanged(org, o, "quantity", o.Status)
		}
		return o, err
	}
	if o.Status == StatusClosed || o.Status == StatusPlanned || o.Status == StatusReleased {
		return nil, invalid("quantities are recorded on a running, paused or completed order")
	}
	if o.Good+good < 0 || o.Scrap+scrap < 0 {
		return nil, invalid("the correction would take the quantities below zero")
	}
	now := s.now()
	shift, _ := s.shiftAt(ctx, org, now)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `UPDATE production_orders SET good_qty = good_qty + $3, scrap_qty = scrap_qty + $4, updated_at = NOW()
		WHERE id = $1 AND org_id = $2`, id, org, good, scrap); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO order_events (org_id, order_id, kind, good_delta, scrap_delta, source, reason, by_user, shift_id, at)
		VALUES ($1, $2, 'quantity', $3, $4, 'manual', $5, $6, $7, $8)`, org, id, good, scrap, reason, by, nullInt(&shift), now); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	o, err = s.GetOrder(ctx, org, id)
	if err == nil && s.Hooks.OrderChanged != nil {
		s.Hooks.OrderChanged(org, o, "quantity", o.Status)
	}
	return o, err
}

// OrderEvents lists an order's history, oldest first.
func (s *Store) OrderEvents(ctx context.Context, org int, id int64) ([]OrderEvent, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, kind, from_status, to_status, good_delta, scrap_delta, source, reason, by_user, shift_id, at
		FROM order_events WHERE order_id = $1 AND org_id = $2 ORDER BY at, id`, id, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []OrderEvent{}
	for rows.Next() {
		var e OrderEvent
		var sh sql.NullInt64
		if err := rows.Scan(&e.ID, &e.Kind, &e.FromStatus, &e.ToStatus, &e.GoodDelta, &e.ScrapDelta, &e.Source, &e.Reason, &e.By, &sh, &e.At); err != nil {
			return nil, err
		}
		e.ShiftID = intPtr(sh)
		out = append(out, e)
	}
	return out, rows.Err()
}

// OrderSummary is an order with what happened while it ran.
type OrderSummary struct {
	Order    *Order          `json:"order"`
	Events   []OrderEvent    `json:"events"`
	Downtime []DowntimeEvent `json:"downtime"`
	OEE      OrderOEE        `json:"oee"`
	// ActiveSeconds is the time the order was running.
	ActiveSeconds float64 `json:"active_seconds"`
	// ProcessValues: the machine's tags over the time the order ran.
	ProcessValues []ProcessValue `json:"process_values"`
	Lots          []LotLinkView  `json:"lots,omitempty"`
	// Operations: the routing as executed, each with its OEE and stops.
	Operations []OperationSummary `json:"operations,omitempty"`
}

// ProcessValue is one tag's statistics over an order's run: the value in force
// when the order started counts, and the average is over time. A setpoint
// nobody touched has its value and no samples.
type ProcessValue struct {
	TagID int    `json:"tag_id"`
	Alias string `json:"alias"`
	Unit  string `json:"unit"`
	// Samples are the good readings taken while the order ran.
	Samples int      `json:"samples"`
	Min     *float64 `json:"min,omitempty"`
	Avg     *float64 `json:"avg,omitempty"`
	Max     *float64 `json:"max,omitempty"`
	// Coverage is the part of the run, 0 to 1, over which the value is known.
	Coverage float64 `json:"coverage"`
}

// activeIntervals reads an order's running stretches from its events.
func (s *Store) activeIntervals(ctx context.Context, org int, id int64, now time.Time) ([]Interval, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT to_status, at FROM order_events WHERE order_id = $1 AND org_id = $2 AND kind = 'status' ORDER BY at, id`, id, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ev []StatusChange
	for rows.Next() {
		var to string
		var at time.Time
		if err := rows.Scan(&to, &at); err != nil {
			return nil, err
		}
		ev = append(ev, StatusChange{To: to, At: unix(at)})
	}
	return ActiveIntervals(ev, unix(now)), rows.Err()
}

func unix(t time.Time) float64 { return float64(t.UnixNano()) / 1e9 }

func fromUnix(f float64) time.Time {
	sec, frac := math.Modf(f)
	return time.Unix(int64(sec), int64(frac*1e9)).UTC()
}

// Summary computes an order's OEE, its downtime and its process values.
func (s *Store) Summary(ctx context.Context, org int, id int64) (*OrderSummary, error) {
	return s.summary(ctx, org, id, true)
}

// SummaryOEE is Summary without what only the order's page shows (its
// events, the process values from the history, its lots): what the
// operator panel polls every few seconds and a report reads per order.
func (s *Store) SummaryOEE(ctx context.Context, org int, id int64) (*OrderSummary, error) {
	return s.summary(ctx, org, id, false)
}

//nolint:gocyclo // the order's figures, then its routing's
func (s *Store) summary(ctx context.Context, org int, id int64, full bool) (*OrderSummary, error) {
	o, err := s.GetOrder(ctx, org, id)
	if err != nil {
		return nil, err
	}
	out := &OrderSummary{Order: o, Events: []OrderEvent{}, ProcessValues: []ProcessValue{}}
	if full {
		if out.Events, err = s.OrderEvents(ctx, org, id); err != nil {
			return nil, err
		}
	}
	now := s.now()
	ivs, err := s.activeIntervals(ctx, org, id, now)
	if err != nil {
		return nil, err
	}
	for _, iv := range ivs {
		out.ActiveSeconds += iv.To - iv.From
	}
	out.Downtime = []DowntimeEvent{}
	var planned, unplanned float64
	if o.AssetID != nil && len(ivs) > 0 {
		from, to := fromUnix(ivs[0].From), fromUnix(ivs[len(ivs)-1].To)
		evs, err := s.ListDowntime(ctx, org, &DowntimeFilter{AssetID: *o.AssetID, From: from, To: to, Limit: 1000})
		if err != nil {
			return nil, err
		}
		for i := range evs {
			e := &evs[i]
			end := now
			if e.EndAt != nil {
				end = *e.EndAt
			}
			stop := Interval{From: unix(e.StartAt), To: unix(end)}
			var in float64
			for _, iv := range ivs {
				in += Overlap(stop, iv)
			}
			if in <= 0 {
				continue
			}
			out.Downtime = append(out.Downtime, *e)
			if e.Category == CategoryPlanned {
				planned += in
			} else {
				unplanned += in
			}
		}
		if full {
			out.ProcessValues, err = s.processValues(ctx, org, *o.AssetID, from, to)
			if err != nil {
				return nil, err
			}
		}
	}
	q := Quantities{Good: o.Good, Scrap: o.Scrap, Total: o.Good + o.Scrap}
	out.OEE = ComputeOrderOEE(out.ActiveSeconds, planned, unplanned, o.IdealCycleS, q)
	if o.Operations > 0 {
		// A routing: each operation over the time it ran on its machine,
		// the order's OEE their sum, its stops theirs.
		if out.Operations, err = s.operationSummaries(ctx, org, id); err != nil {
			return nil, err
		}
		out.OEE = routingOEE(out.Operations, q)
		seen := map[int64]bool{}
		for i := range out.Downtime {
			seen[out.Downtime[i].ID] = true
		}
		for i := range out.Operations {
			for j := range out.Operations[i].Downtime {
				if e := &out.Operations[i].Downtime[j]; !seen[e.ID] {
					seen[e.ID] = true
					out.Downtime = append(out.Downtime, *e)
				}
			}
		}
	}
	if full {
		out.Lots, _ = s.orderLots(ctx, org, id)
	}
	return out, nil
}

// processValues are the statistics of a machine's tags over a stretch of
// history. A text has no figures, only its samples.
func (s *Store) processValues(ctx context.Context, org, asset int, from, to time.Time) ([]ProcessValue, error) {
	var ids pq.Int64Array
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(array_agg(x.id ORDER BY x.alias, x.id), '{}') FROM (
		SELECT DISTINCT t.id, t.alias FROM asset_tags at JOIN assets a ON a.id = at.asset_id AND a.org_id = $1
		JOIN tags t ON t.id = at.tag_id WHERE at.asset_id = $2 ORDER BY t.alias, t.id LIMIT 100) x`, org, asset).Scan(&ids)
	if err != nil {
		return nil, fmt.Errorf("reading the tags of the machine: %w", err)
	}
	of := make([]int, len(ids))
	for i, id := range ids {
		of[i] = int(id)
	}
	hist := history.NewAt(s.DB, s.now)
	tags, _, err := hist.Tags(ctx, history.Caller{Org: org}, of)
	if err != nil {
		return nil, fmt.Errorf("reading the tags of the machine: %w", err)
	}
	if to.Sub(from) < time.Millisecond { // an order started this instant
		to = from.Add(time.Millisecond)
	}
	runs, err := hist.Windows(ctx, tags, []history.Window{{From: from, To: to}}, nil)
	if err != nil {
		return nil, err
	}
	out := make([]ProcessValue, len(tags))
	for i, t := range tags {
		b := &runs[i][0]
		known := reports.Coverage(time.Duration(b.GoodMs)*time.Millisecond, to.Sub(from))
		p := ProcessValue{TagID: t.ID, Alias: t.Name, Unit: t.Unit, Samples: int(b.Count), Coverage: math.Round(known*1e4) / 1e4}
		if !t.Text() {
			p.Min, p.Avg, p.Max = figure(history.Min.Of(b)), figure(history.Average.Of(b)), figure(history.Max.Of(b))
		}
		out[i] = p
	}
	return out, nil
}

// figure is a number of the history, nil when nothing is known.
func figure(v float64) *float64 {
	if math.IsNaN(v) {
		return nil
	}
	return &v
}

// ActiveOrderOn is the running or paused order of a machine, nil for none:
// the order whose operation is active on it first (a routing runs on
// several machines), then the order of the machine.
func (s *Store) ActiveOrderOn(ctx context.Context, org, asset int) (*Order, error) {
	o, err := scanOrder(s.DB.QueryRowContext(ctx, `SELECT `+orderCols+orderFrom+`
		WHERE o.org_id = $1 AND o.status IN ('running','paused') AND (o.asset_id = $2 OR EXISTS (SELECT 1 FROM production_order_operations x
			WHERE x.order_id = o.id AND x.asset_id = $2 AND x.status IN ('running','paused')))
		ORDER BY EXISTS (SELECT 1 FROM production_order_operations x WHERE x.order_id = o.id AND x.asset_id = $2
			AND x.status IN ('running','paused')) DESC, o.id DESC LIMIT 1`, org, asset))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil && o.Operations > 0 {
		o.CurrentOperation = s.currentOperation(ctx, org, o.ID)
	}
	return o, err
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
	var org int
	var status string
	var max float64
	var good, total, scrap sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT org_id, status, counter_max, good_tag_id, total_tag_id, scrap_tag_id
		FROM production_orders WHERE id = $1 FOR UPDATE`, r.OrderID).Scan(&org, &status, &max, &good, &total, &scrap); err != nil {
		return false, err
	}
	role := map[string]sql.NullInt64{"good": good, "total": total, "scrap": scrap}[r.Role]
	if !Counting(status) || !role.Valid || int(role.Int64) != r.TagID {
		return false, nil
	}
	var last sql.NullFloat64
	err = tx.QueryRowContext(ctx, `SELECT last_value FROM production_order_counters WHERE order_id = $1 AND role = $2`, r.OrderID, r.Role).Scan(&last)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, `INSERT INTO production_order_counters (order_id, role, tag_id, last_value) VALUES ($1, $2, $3, $4)`,
			r.OrderID, r.Role, r.TagID, r.Value)
		if err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	if err != nil {
		return false, err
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
	if _, err = tx.ExecContext(ctx, `UPDATE production_order_counters SET last_value = $3, accumulated = accumulated + $4,
		resets = resets + $5, tag_id = $6, updated_at = NOW() WHERE order_id = $1 AND role = $2`,
		r.OrderID, r.Role, r.Value, delta, resets, r.TagID); err != nil {
		return false, err
	}
	if delta == 0 {
		return false, tx.Commit()
	}
	// The order's quantities: two counters give the third (FromCounters);
	// what was entered by hand stays on top.
	acc := map[string]*float64{}
	rows, err := tx.QueryContext(ctx, `SELECT role, accumulated FROM production_order_counters WHERE order_id = $1`, r.OrderID)
	if err != nil {
		return false, err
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
	for k, v := range map[string]sql.NullInt64{"good": good, "total": total, "scrap": scrap} {
		if v.Valid && acc[k] == nil {
			zero := 0.0
			acc[k] = &zero
		}
	}
	q := FromCounters(acc["good"], acc["total"], acc["scrap"])
	var manualGood, manualScrap float64
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(good_delta), 0), COALESCE(SUM(scrap_delta), 0) FROM order_events
		WHERE order_id = $1 AND kind = 'quantity' AND source = 'manual'`, r.OrderID).Scan(&manualGood, &manualScrap)
	if _, err := tx.ExecContext(ctx, `UPDATE production_orders SET good_qty = $2, scrap_qty = $3, updated_at = NOW() WHERE id = $1`,
		r.OrderID, q.Good+manualGood, q.Scrap+manualScrap); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
