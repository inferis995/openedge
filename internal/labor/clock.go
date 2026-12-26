package labor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/pagecursor"
	"github.com/ralph/industrial-edge-middleware/internal/shifts"
)

// Entry is a stretch of an operator's time on something.
type Entry struct {
	ID            int64      `json:"id"`
	OperatorID    int        `json:"operator_id"`
	Operator      string     `json:"operator"`
	OperatorUser  *int       `json:"-"`
	ActivityID    int        `json:"activity_id"`
	Activity      string     `json:"activity"`
	ActivityName  string     `json:"activity_name"`
	Kind          string     `json:"kind"`
	OrderID       *int64     `json:"order_id,omitempty"`
	OrderCode     string     `json:"order_code,omitempty"`
	OperationID   *int64     `json:"operation_id,omitempty"`
	OperationName string     `json:"operation_name,omitempty"`
	WorkOrderID   *int64     `json:"work_order_id,omitempty"`
	WorkOrder     string     `json:"work_order,omitempty"`
	AssetID       *int       `json:"asset_id,omitempty"`
	Asset         string     `json:"asset,omitempty"`
	AreaID        *int       `json:"area_id,omitempty"`
	Area          string     `json:"area,omitempty"`
	StartAt       time.Time  `json:"start_at"`
	EndAt         *time.Time `json:"end_at,omitempty"`
	Open          bool       `json:"open"`
	// ElapsedS is the clock time; CreditedS the time credited under the
	// split rule (the elapsed time while open).
	ElapsedS    float64    `json:"elapsed_s"`
	CreditedS   float64    `json:"credited_s"`
	Source      string     `json:"source"`
	AutoStopped bool       `json:"auto_stopped"`
	StopReason  string     `json:"stop_reason,omitempty"`
	ShiftEnd    *time.Time `json:"shift_end,omitempty"`
	Voided      bool       `json:"voided"`
	Corrected   bool       `json:"corrected"`
	Note        string     `json:"note,omitempty"`
	CreatedBy   string     `json:"created_by"`
	// Cost of the credited time at the operator's rate (administrators).
	Cost *float64 `json:"cost,omitempty"`
	rate float64
}

const entryCols = `e.id, e.operator_id, o.name, o.user_id, e.activity_id, act.code, act.name, e.kind, e.order_id, COALESCE(po.code, ''),
	e.operation_id, COALESCE(op.name, ''), e.work_order_id, COALESCE(wo.number, ''), e.asset_id, COALESCE(a.name, ''),
	e.area_id, COALESCE(ar.name, ''), e.start_at, e.end_at, e.allocated_s, e.source, e.auto_stopped, e.stop_reason, e.shift_end,
	e.voided, e.corrected, e.note, e.created_by, COALESCE(o.hourly_rate, NULLIF(r.hourly_rate, 0), -1)`

const entryFrom = ` FROM labor_entries e JOIN labor_operators o ON o.id = e.operator_id JOIN labor_activities act ON act.id = e.activity_id
	LEFT JOIN labor_roles r ON r.id = o.role_id
	LEFT JOIN production_orders po ON po.id = e.order_id LEFT JOIN production_order_operations op ON op.id = e.operation_id
	LEFT JOIN cmms_work_orders wo ON wo.id = e.work_order_id AND wo.org_id = e.org_id
	LEFT JOIN assets a ON a.id = e.asset_id LEFT JOIN areas ar ON ar.id = e.area_id`

func (s *Store) scanEntry(sc interface{ Scan(...interface{}) error }, now time.Time) (*Entry, error) {
	var e Entry
	var user, order, op, wo, asset, area sql.NullInt64
	var end, shiftEnd sql.NullTime
	var alloc sql.NullFloat64
	if err := sc.Scan(&e.ID, &e.OperatorID, &e.Operator, &user, &e.ActivityID, &e.Activity, &e.ActivityName, &e.Kind, &order, &e.OrderCode,
		&op, &e.OperationName, &wo, &e.WorkOrder, &asset, &e.Asset, &area, &e.Area, &e.StartAt, &end, &alloc, &e.Source, &e.AutoStopped,
		&e.StopReason, &shiftEnd, &e.Voided, &e.Corrected, &e.Note, &e.CreatedBy, &e.rate); err != nil {
		return nil, err
	}
	if user.Valid {
		v := int(user.Int64)
		e.OperatorUser = &v
	}
	ip := func(v sql.NullInt64) *int64 {
		if !v.Valid {
			return nil
		}
		x := v.Int64
		return &x
	}
	e.OrderID, e.OperationID, e.WorkOrderID = ip(order), ip(op), ip(wo)
	if asset.Valid {
		v := int(asset.Int64)
		e.AssetID = &v
	}
	if area.Valid {
		v := int(area.Int64)
		e.AreaID = &v
	}
	if end.Valid {
		t := end.Time
		e.EndAt = &t
		e.ElapsedS = t.Sub(e.StartAt).Seconds()
	} else {
		e.Open = true
		e.ElapsedS = now.Sub(e.StartAt).Seconds()
	}
	if shiftEnd.Valid {
		t := shiftEnd.Time
		e.ShiftEnd = &t
	}
	e.CreditedS = e.ElapsedS
	if alloc.Valid && !e.Open {
		e.CreditedS = alloc.Float64
	}
	if e.Voided {
		e.CreditedS = 0
	}
	if e.ElapsedS < 0 {
		e.ElapsedS = 0
	}
	return &e, nil
}

// withCost fills the cost of the credited time, for administrators.
func (e *Entry) withCost(def float64) {
	r := e.rate
	if r < 0 {
		r = def
	}
	c := round2(e.CreditedS / 3600 * r)
	e.Cost = &c
}

func round2(v float64) float64 {
	if v < 0 {
		return -float64(int64(-v*100+0.5)) / 100
	}
	return float64(int64(v*100+0.5)) / 100
}

// GetEntry reads one entry.
func (s *Store) GetEntry(ctx context.Context, org int, id int64) (*Entry, error) {
	e, err := s.scanEntry(s.DB.QueryRowContext(ctx, `SELECT `+entryCols+entryFrom+` WHERE e.id = $1 AND e.org_id = $2`, id, org), s.now())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return e, err
}

// EntryFilter narrows a list of entries.
type EntryFilter struct {
	From, To    time.Time
	OperatorID  int
	OrderID     int64
	OperationID int64
	WorkOrderID int64
	AssetID     int
	OpenOnly    bool
	Voided      bool
	Limit       int
	// Cursor continues the list after a page.
	Cursor string
}

// ListEntries lists the entries a viewer sees, newest first.
func (s *Store) ListEntries(ctx context.Context, org int, f *EntryFilter, v *Viewer) ([]Entry, error) {
	limit := f.Limit
	if limit <= 0 || limit > 20000 {
		limit = 2000
	}
	args := []interface{}{org}
	where := []string{"e.org_id = $1"}
	add := func(cond string, x interface{}) {
		args = append(args, x)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if !f.Voided {
		where = append(where, "NOT e.voided")
	}
	if !f.From.IsZero() {
		add("COALESCE(e.end_at, 'infinity') > ?", f.From)
	}
	if !f.To.IsZero() {
		add("e.start_at < ?", f.To)
	}
	if f.OperatorID > 0 {
		add("e.operator_id = ?", f.OperatorID)
	}
	if f.OrderID > 0 {
		add("e.order_id = ?", f.OrderID)
	}
	if f.OperationID > 0 {
		add("e.operation_id = ?", f.OperationID)
	}
	if f.WorkOrderID > 0 {
		add("e.work_order_id = ?", f.WorkOrderID)
	}
	if f.AssetID > 0 {
		add("e.asset_id = ?", f.AssetID)
	}
	if f.OpenOnly {
		where = append(where, "e.end_at IS NULL")
	}
	if !v.SeesAll() {
		args = append(args, v.OperatorID, pq.Array(v.Supervisor.Areas))
		n := len(args)
		where = append(where, fmt.Sprintf("(e.operator_id = $%d OR e.area_id = ANY($%d))", n-1, n))
	}
	if f.Cursor != "" {
		at, id, ok := pagecursor.Decode(f.Cursor)
		if !ok {
			return nil, invalid("cursor: not one this list gave")
		}
		args = append(args, at, id)
		where = append(where, fmt.Sprintf("(e.start_at, e.id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, `SELECT `+entryCols+entryFrom+` WHERE `+strings.Join(where, " AND ")+
		` ORDER BY e.start_at DESC, e.id DESC LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	now := s.now()
	out := []Entry{}
	for rows.Next() {
		e, err := s.scanEntry(rows, now)
		if err != nil {
			return nil, err
		}
		if v.Admin {
			e.withCost(st.DefaultRate)
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// ClockInput clocks an operator in or out.
type ClockInput struct {
	// Action: in, out (one entry, or what matches, or all the operator's
	// open entries), switch (out of everything, in on this).
	Action string `json:"action"`
	// Who: the operator by id or badge; nobody is the caller.
	OperatorID int    `json:"operator_id"`
	Badge      string `json:"badge"`
	// What: an activity (id or code; production by default) and what it
	// is clocked on.
	ActivityID  int    `json:"activity_id"`
	Activity    string `json:"activity"`
	OrderID     *int64 `json:"order_id"`
	OperationID *int64 `json:"operation_id"`
	WorkOrderID *int64 `json:"work_order_id"`
	AssetID     *int   `json:"asset_id"`
	// EntryID: the entry to clock out of.
	EntryID int64  `json:"entry_id"`
	Source  string `json:"source"`
	Note    string `json:"note"`
}

// Caller is who clocks: a user (their own operator unless they name
// another), from which device.
type Caller struct {
	UserID int
	Name   string
	Viewer *Viewer
}

// ClockResult is what a clocking changed.
type ClockResult struct {
	Operator *Operator `json:"operator"`
	Started  []Entry   `json:"started"`
	Stopped  []Entry   `json:"stopped"`
	// Warning: something the operator should know (the shift ends soon).
	Warning string `json:"warning,omitempty"`
}

// resolveOperator: the badge's (at a shared panel), the one named (the
// caller's own, or a supervisor's area), or the caller's own.
func (s *Store) resolveOperator(ctx context.Context, org int, in *ClockInput, c *Caller, st *Settings) (*Operator, error) {
	switch {
	case strings.TrimSpace(in.Badge) != "":
		op, err := s.OperatorByBadge(ctx, org, in.Badge)
		if err != nil {
			return nil, err
		}
		if !st.AllowKiosk && (op.UserID == nil || *op.UserID != c.UserID) && !c.Viewer.CanCorrect(op.AreaID) {
			return nil, &ValidationError{Msg: "this organization does not clock by badge at a shared panel"}
		}
		return op, nil
	case in.OperatorID > 0:
		op, err := s.GetOperator(ctx, org, in.OperatorID, false)
		if err != nil {
			return nil, err
		}
		if (op.UserID == nil || *op.UserID != c.UserID) && !c.Viewer.CanCorrect(op.AreaID) {
			return nil, ErrForbidden
		}
		return op, nil
	}
	if c.UserID <= 0 {
		return nil, invalid("name the operator (operator_id or badge)")
	}
	return s.OperatorOfUser(ctx, org, c.UserID, true)
}

// target is what an entry is on, checked and completed: the operation's
// order and machine, the machine's area.
type target struct {
	order, op, wo *int64
	asset, area   *int
}

//nolint:gocyclo // one check per kind of target, each refused with its reason
func (s *Store) checkTarget(ctx context.Context, org int, a *Activity, in *ClockInput, op *Operator) (*target, error) {
	t := &target{order: in.OrderID, op: in.OperationID, wo: in.WorkOrderID, asset: in.AssetID}
	switch a.Target {
	case "operation":
		if t.op == nil && t.order == nil {
			return nil, invalid("%s is clocked on an operation (operation_id) or an order (order_id)", a.Name)
		}
	case "order":
		if t.order == nil && t.op == nil {
			return nil, invalid("%s is clocked on an order (order_id)", a.Name)
		}
	case "work_order":
		if t.wo == nil {
			return nil, invalid("%s is clocked on a work order (work_order_id)", a.Name)
		}
	}
	if t.op != nil {
		var order int64
		var asset sql.NullInt64
		var status, ostatus string
		if err := s.DB.QueryRowContext(ctx, `SELECT op.order_id, op.asset_id, op.status, o.status FROM production_order_operations op
			JOIN production_orders o ON o.id = op.order_id WHERE op.id = $1 AND op.org_id = $2`, *t.op, org).Scan(&order, &asset, &status, &ostatus); err != nil {
			return nil, invalid("operation %d is not an operation of this organization", *t.op)
		}
		if status == "completed" || ostatus == "completed" || ostatus == "closed" || ostatus == "cancelled" {
			return nil, invalid("the operation is %s: nothing is clocked on it any more", map[bool]string{true: "completed", false: ostatus}[status == "completed"])
		}
		if t.order != nil && *t.order != order {
			return nil, invalid("operation %d is not an operation of order %d", *t.op, *t.order)
		}
		t.order = &order
		if t.asset == nil && asset.Valid {
			v := int(asset.Int64)
			t.asset = &v
		}
	}
	if t.order != nil {
		var asset sql.NullInt64
		var status string
		if err := s.DB.QueryRowContext(ctx, `SELECT asset_id, status FROM production_orders WHERE id = $1 AND org_id = $2`, *t.order, org).
			Scan(&asset, &status); err != nil {
			return nil, invalid("order %d is not an order of this organization", *t.order)
		}
		if t.op == nil && (status == "completed" || status == "closed" || status == "cancelled") {
			return nil, invalid("the order is %s: nothing is clocked on it any more", status)
		}
		if t.asset == nil && asset.Valid {
			v := int(asset.Int64)
			t.asset = &v
		}
	}
	if t.wo != nil {
		var status string
		var machine sql.NullInt64
		if err := s.DB.QueryRowContext(ctx, `SELECT w.status, ca.machine_id FROM cmms_work_orders w LEFT JOIN cmms_assets ca ON ca.id = w.asset_id
			WHERE w.id = $1 AND w.org_id = $2`, *t.wo, org).Scan(&status, &machine); err != nil {
			return nil, invalid("work order %d is not a work order of this organization", *t.wo)
		}
		if status == "closed" || status == "cancelled" {
			return nil, invalid("the work order is %s", status)
		}
		if t.asset == nil && machine.Valid {
			v := int(machine.Int64)
			t.asset = &v
		}
	}
	if t.asset != nil {
		var area sql.NullInt64
		if err := s.DB.QueryRowContext(ctx, `SELECT area_id FROM assets WHERE id = $1 AND org_id = $2`, *t.asset, org).Scan(&area); err != nil {
			return nil, invalid("machine %d is not a machine of this organization", *t.asset)
		}
		if area.Valid {
			v := int(area.Int64)
			t.area = &v
		}
	}
	if t.area == nil {
		t.area = op.AreaID
	}
	return t, nil
}

// shiftEnd is when the shift running at a time ends (nil without shifts).
func (s *Store) shiftEnd(ctx context.Context, org int, at time.Time) (*int, *time.Time) {
	list, err := shifts.Load(ctx, s.DB, shifts.Scope{OrgID: org})
	if err != nil || len(list) == 0 || shifts.FactoryDefault(list) {
		return nil, nil
	}
	sh, _, end := shifts.ActiveAtIn(list, at, orgzone.Load(ctx, s.DB, org).Location(0, time.Local))
	if sh == nil {
		return nil, nil
	}
	id := sh.ID
	return &id, &end
}

// Clock clocks an operator in or out.
//
//nolint:gocyclo // who, what, the split rule and the shift, each checked in turn
func (s *Store) Clock(ctx context.Context, org int, in *ClockInput, c *Caller) (*ClockResult, error) {
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	if in.Source == "" {
		in.Source = "api"
	}
	if len(in.Source) > 20 || len(in.Note) > 500 {
		return nil, invalid("source: at most 20 characters, note 500")
	}
	if in.Action == "" {
		in.Action = "in"
	}
	if in.Action != "in" && in.Action != "out" && in.Action != "switch" {
		return nil, invalid("action: in, out or switch")
	}
	op, err := s.resolveOperator(ctx, org, in, c, &st)
	if err != nil {
		return nil, err
	}
	if !op.Active {
		return nil, invalid("operator %s is not active", op.Name)
	}
	res := &ClockResult{Operator: op, Started: []Entry{}, Stopped: []Entry{}}
	now := s.now()
	if in.Action == "out" {
		stopped, serr := s.stop(ctx, org, op.ID, in, now, "", c.Name)
		if serr != nil {
			return nil, serr
		}
		if len(stopped) == 0 {
			return nil, invalid("%s is not clocked on that", op.Name)
		}
		res.Stopped = stopped
		return res, nil
	}
	a, err := s.activity(ctx, org, in.ActivityID, firstNonEmpty(in.Activity, "production"))
	if err != nil {
		return nil, err
	}
	if !a.Active {
		return nil, invalid("activity %s is not active", a.Name)
	}
	t, err := s.checkTarget(ctx, org, a, in, op)
	if err != nil {
		return nil, err
	}
	if in.Action == "switch" || st.SplitRule == RuleExclusive {
		stopped, serr := s.stop(ctx, org, op.ID, &ClockInput{}, now, "", c.Name)
		if serr != nil {
			return nil, serr
		}
		res.Stopped = stopped
	}
	shiftID, end := s.shiftEnd(ctx, org, now)
	var id int64
	err = s.DB.QueryRowContext(ctx, `INSERT INTO labor_entries (org_id, operator_id, activity_id, kind, order_id, operation_id, work_order_id,
		asset_id, area_id, start_at, source, shift_id, shift_end, note, created_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		ON CONFLICT (operator_id, activity_id, COALESCE(order_id, 0), COALESCE(operation_id, 0), COALESCE(work_order_id, 0))
		WHERE end_at IS NULL AND NOT voided DO NOTHING RETURNING id`,
		org, op.ID, a.ID, a.Kind, t.order, t.op, t.wo, t.asset, t.area, now, in.Source, shiftID, nullTime(end), strings.TrimSpace(in.Note), c.Name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		// Clocked on it already: the open entry is the answer.
		err = s.DB.QueryRowContext(ctx, `SELECT id FROM labor_entries WHERE operator_id = $1 AND activity_id = $2 AND end_at IS NULL AND NOT voided
			AND COALESCE(order_id, 0) = COALESCE($3, 0) AND COALESCE(operation_id, 0) = COALESCE($4, 0) AND COALESCE(work_order_id, 0) = COALESCE($5, 0)`,
			op.ID, a.ID, t.order, t.op, t.wo).Scan(&id)
	}
	if err != nil {
		return nil, err
	}
	e, err := s.GetEntry(ctx, org, id)
	if err != nil {
		return nil, err
	}
	res.Started = append(res.Started, *e)
	if e.ShiftEnd != nil && st.ShiftEndStop && e.ShiftEnd.Sub(now) <= time.Duration(st.WarnBeforeMin)*time.Minute {
		res.Warning = fmt.Sprintf("shift_end:%s", e.ShiftEnd.UTC().Format(time.RFC3339))
	}
	if s.Hooks.Changed != nil {
		s.Hooks.Changed(org, e, "clock_in")
	}
	return res, nil
}

func nullTime(t *time.Time) interface{} {
	if t == nil || t.IsZero() {
		return nil
	}
	return *t
}

// stop closes an operator's open entries: the one named, those matching
// what is named, or all of them; at a time, for a reason ("" by hand).
func (s *Store) stop(ctx context.Context, org, operator int, in *ClockInput, at time.Time, reason, by string) ([]Entry, error) {
	args := []interface{}{org, operator, at, reason != "", reason}
	where := ""
	if in.EntryID > 0 {
		args = append(args, in.EntryID)
		where += fmt.Sprintf(" AND id = $%d", len(args))
	}
	if in.OperationID != nil {
		args = append(args, *in.OperationID)
		where += fmt.Sprintf(" AND operation_id = $%d", len(args))
	}
	if in.OrderID != nil {
		args = append(args, *in.OrderID)
		where += fmt.Sprintf(" AND order_id = $%d", len(args))
	}
	if in.WorkOrderID != nil {
		args = append(args, *in.WorkOrderID)
		where += fmt.Sprintf(" AND work_order_id = $%d", len(args))
	}
	if in.Activity != "" || in.ActivityID > 0 {
		args = append(args, in.ActivityID, in.Activity)
		where += fmt.Sprintf(" AND activity_id IN (SELECT id FROM labor_activities WHERE org_id = $1 AND (id = $%d OR code = $%d))", len(args)-1, len(args))
	}
	rows, err := s.DB.QueryContext(ctx, `UPDATE labor_entries SET end_at = GREATEST($3, start_at), auto_stopped = $4, stop_reason = $5, updated_at = NOW()
		WHERE org_id = $1 AND operator_id = $2 AND end_at IS NULL AND NOT voided`+where+` RETURNING id`, args...)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []Entry{}, nil
	}
	if err = s.reallocate(ctx, org, operator, ids); err != nil {
		return nil, err
	}
	st, _ := s.GetSettings(ctx, org)
	out := []Entry{}
	event := "clock_out"
	if reason != "" {
		event = "auto_stop"
	}
	for _, id := range ids {
		e, err := s.GetEntry(ctx, org, id)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
		if s.Hooks.Closed != nil {
			s.Hooks.Closed(ctx, org, e, &st)
		}
		if s.Hooks.Changed != nil {
			s.Hooks.Changed(org, e, event)
		}
	}
	_ = by
	return out, nil
}

// reallocate works out again the credited time of an operator's closed
// entries around some entries: every entry overlapping them, against every
// entry overlapping those (an open one counts until now).
func (s *Store) reallocate(ctx context.Context, org, operator int, ids []int64) error {
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return err
	}
	now := s.now()
	var nlo, nhi sql.NullTime
	if err = s.DB.QueryRowContext(ctx, `SELECT MIN(e.start_at), MAX(COALESCE(e.end_at, $3)) FROM labor_entries e
		WHERE e.operator_id = $1 AND NOT e.voided AND EXISTS (SELECT 1 FROM labor_entries x WHERE x.id = ANY($2) AND x.org_id = e.org_id
		AND e.start_at < COALESCE(x.end_at, $3) AND COALESCE(e.end_at, $3) > x.start_at)`, operator, pq.Array(ids), now).Scan(&nlo, &nhi); err != nil {
		return err
	}
	if !nlo.Valid || !nhi.Valid {
		// Nothing left around them (a voided entry alone).
		return nil
	}
	lo, hi := nlo.Time, nhi.Time
	rows, err := s.DB.QueryContext(ctx, `SELECT id, start_at, COALESCE(end_at, $4), end_at IS NOT NULL FROM labor_entries
		WHERE org_id = $1 AND operator_id = $2 AND NOT voided AND start_at < $5 AND COALESCE(end_at, $4) > $3`, org, operator, lo, now, hi)
	if err != nil {
		return err
	}
	var spans []Span
	closed := map[int64]bool{}
	for rows.Next() {
		var sp Span
		var isClosed bool
		if err = rows.Scan(&sp.ID, &sp.Start, &sp.End, &isClosed); err != nil {
			_ = rows.Close()
			return err
		}
		spans = append(spans, sp)
		closed[sp.ID] = isClosed
	}
	_ = rows.Close()
	alloc := Allocate(spans, st.SplitRule)
	for id, secs := range alloc {
		if !closed[id] {
			continue
		}
		if _, err = s.DB.ExecContext(ctx, `UPDATE labor_entries SET allocated_s = $2 WHERE id = $1`, id, secs); err != nil {
			return err
		}
	}
	return nil
}

// CorrectInput is a supervisor's correction of an entry.
type CorrectInput struct {
	StartAt     *time.Time `json:"start_at"`
	EndAt       *time.Time `json:"end_at"`
	ActivityID  int        `json:"activity_id"`
	Activity    string     `json:"activity"`
	OrderID     *int64     `json:"order_id"`
	OperationID *int64     `json:"operation_id"`
	WorkOrderID *int64     `json:"work_order_id"`
	AssetID     *int       `json:"asset_id"`
	Note        *string    `json:"note"`
	// Void: the entry did not happen (it is kept, voided).
	Void bool `json:"void"`
	// Reason is required: it goes with the correction for good.
	Reason string `json:"reason"`
	// For a new entry: whose.
	OperatorID int `json:"operator_id"`
}

func snapshot(e *Entry) json.RawMessage {
	m := map[string]interface{}{"start_at": e.StartAt, "end_at": e.EndAt, "activity": e.Activity, "order_id": e.OrderID,
		"operation_id": e.OperationID, "work_order_id": e.WorkOrderID, "asset_id": e.AssetID, "voided": e.Voided, "note": e.Note,
		"credited_s": e.CreditedS}
	b, _ := json.Marshal(m)
	return b
}

func checkReason(r string) (string, error) {
	r = strings.TrimSpace(r)
	if len(r) < 3 || len(r) > 500 {
		return "", invalid("reason: why the entry is corrected, 3 to 500 characters")
	}
	return r, nil
}

// Correct changes an entry, by a supervisor of its area or an
// administrator, with a reason kept with the before and after.
//
//nolint:gocyclo // every field of a correction checked against what the entry was
func (s *Store) Correct(ctx context.Context, org int, id int64, in *CorrectInput, c *Caller) (*Entry, error) {
	reason, err := checkReason(in.Reason)
	if err != nil {
		return nil, err
	}
	cur, err := s.GetEntry(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if !c.Viewer.CanCorrect(cur.AreaID) {
		return nil, ErrForbidden
	}
	if cur.Voided {
		return nil, invalid("a voided entry is not corrected")
	}
	start, end := cur.StartAt, cur.EndAt
	if in.StartAt != nil {
		start = *in.StartAt
	}
	if in.EndAt != nil {
		end = in.EndAt
	}
	now := s.now()
	if start.After(now) || (end != nil && (end.Before(start) || end.After(now.Add(time.Minute)))) {
		return nil, invalid("times: the start before the end, neither in the future")
	}
	if end != nil && end.Sub(start) > 24*time.Hour {
		return nil, invalid("an entry lasts at most 24 hours")
	}
	ci := &ClockInput{OrderID: cur.OrderID, OperationID: cur.OperationID, WorkOrderID: cur.WorkOrderID, AssetID: cur.AssetID}
	if in.OrderID != nil || in.OperationID != nil || in.WorkOrderID != nil || in.AssetID != nil || in.ActivityID > 0 || in.Activity != "" {
		ci = &ClockInput{OrderID: in.OrderID, OperationID: in.OperationID, WorkOrderID: in.WorkOrderID, AssetID: in.AssetID}
	}
	a, err := s.activity(ctx, org, firstPositive(in.ActivityID, 0), firstNonEmpty(in.Activity, cur.Activity))
	if err != nil {
		return nil, err
	}
	actID, kind := a.ID, a.Kind
	op, err := s.GetOperator(ctx, org, cur.OperatorID, false)
	if err != nil {
		return nil, err
	}
	t, err := s.correctTarget(ctx, org, a, ci, op)
	if err != nil {
		return nil, err
	}
	note := cur.Note
	if in.Note != nil {
		note = strings.TrimSpace(*in.Note)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if in.Void {
		_, err = tx.ExecContext(ctx, `UPDATE labor_entries SET voided = true, corrected = true, end_at = COALESCE(end_at, $2), updated_at = NOW()
			WHERE id = $1`, id, now)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE labor_entries SET start_at=$2, end_at=$3, activity_id=$4, kind=$5, order_id=$6, operation_id=$7,
			work_order_id=$8, asset_id=$9, area_id=$10, note=$11, corrected=true, updated_at=NOW() WHERE id = $1`,
			id, start, nullTime(end), actID, kind, t.order, t.op, t.wo, t.asset, t.area, note)
	}
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, invalid("the operator is clocked on that already")
		}
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	// The credited time of the entries around the old and the new times.
	if err = s.reallocate(ctx, org, cur.OperatorID, []int64{id}); err != nil {
		return nil, err
	}
	after, err := s.GetEntry(ctx, org, id)
	if err != nil {
		return nil, err
	}
	action := "correct"
	if in.Void {
		action = "void"
		_, _ = s.DB.ExecContext(ctx, `UPDATE labor_entries SET allocated_s = 0 WHERE id = $1`, id)
	}
	if _, err = s.DB.ExecContext(ctx, `INSERT INTO labor_entry_changes (org_id, entry_id, by_user, action, reason, before, after)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, org, id, c.Name, action, reason, snapshot(cur), snapshot(after)); err != nil {
		return nil, err
	}
	if s.Hooks.Changed != nil {
		s.Hooks.Changed(org, after, action)
	}
	return after, nil
}

func firstPositive(xs ...int) int {
	for _, x := range xs {
		if x > 0 {
			return x
		}
	}
	return 0
}

// correctTarget checks a corrected entry's target: as at clock-in, except
// that a completed operation or order may be named (the time was spent).
//
//nolint:gocyclo // one check per kind of target
func (s *Store) correctTarget(ctx context.Context, org int, a *Activity, in *ClockInput, op *Operator) (*target, error) {
	t := &target{order: in.OrderID, op: in.OperationID, wo: in.WorkOrderID, asset: in.AssetID}
	if t.op != nil {
		var order int64
		var asset sql.NullInt64
		if err := s.DB.QueryRowContext(ctx, `SELECT order_id, asset_id FROM production_order_operations WHERE id = $1 AND org_id = $2`, *t.op, org).
			Scan(&order, &asset); err != nil {
			return nil, invalid("operation %d is not an operation of this organization", *t.op)
		}
		t.order = &order
		if t.asset == nil && asset.Valid {
			v := int(asset.Int64)
			t.asset = &v
		}
	} else if t.order != nil {
		var asset sql.NullInt64
		if err := s.DB.QueryRowContext(ctx, `SELECT asset_id FROM production_orders WHERE id = $1 AND org_id = $2`, *t.order, org).Scan(&asset); err != nil {
			return nil, invalid("order %d is not an order of this organization", *t.order)
		}
		if t.asset == nil && asset.Valid {
			v := int(asset.Int64)
			t.asset = &v
		}
	}
	if a.Target == "operation" && t.op == nil && t.order == nil || a.Target == "order" && t.order == nil || a.Target == "work_order" && t.wo == nil {
		return nil, invalid("%s needs its %s", a.Name, a.Target)
	}
	if t.wo != nil {
		var ok bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM cmms_work_orders WHERE id = $1 AND org_id = $2)`, *t.wo, org).Scan(&ok); err != nil || !ok {
			return nil, invalid("work order %d is not a work order of this organization", *t.wo)
		}
	}
	if t.asset != nil {
		var area sql.NullInt64
		if err := s.DB.QueryRowContext(ctx, `SELECT area_id FROM assets WHERE id = $1 AND org_id = $2`, *t.asset, org).Scan(&area); err != nil {
			return nil, invalid("machine %d is not a machine of this organization", *t.asset)
		}
		if area.Valid {
			v := int(area.Int64)
			t.area = &v
		}
	}
	if t.area == nil {
		t.area = op.AreaID
	}
	return t, nil
}

// AddEntry records an entry nobody clocked (a forgotten clocking), by a
// supervisor or an administrator, with a reason.
func (s *Store) AddEntry(ctx context.Context, org int, in *CorrectInput, c *Caller) (*Entry, error) {
	reason, err := checkReason(in.Reason)
	if err != nil {
		return nil, err
	}
	if in.StartAt == nil || in.EndAt == nil {
		return nil, invalid("start_at and end_at are needed")
	}
	op, err := s.GetOperator(ctx, org, in.OperatorID, false)
	if err != nil {
		return nil, err
	}
	a, err := s.activity(ctx, org, in.ActivityID, firstNonEmpty(in.Activity, "production"))
	if err != nil {
		return nil, err
	}
	t, err := s.correctTarget(ctx, org, a, &ClockInput{OrderID: in.OrderID, OperationID: in.OperationID, WorkOrderID: in.WorkOrderID, AssetID: in.AssetID}, op)
	if err != nil {
		return nil, err
	}
	if !c.Viewer.CanCorrect(t.area) {
		return nil, ErrForbidden
	}
	now := s.now()
	if in.EndAt.Before(*in.StartAt) || in.EndAt.After(now.Add(time.Minute)) || in.EndAt.Sub(*in.StartAt) > 24*time.Hour {
		return nil, invalid("times: the start before the end, not in the future, at most 24 hours")
	}
	note := ""
	if in.Note != nil {
		note = strings.TrimSpace(*in.Note)
	}
	var id int64
	if err = s.DB.QueryRowContext(ctx, `INSERT INTO labor_entries (org_id, operator_id, activity_id, kind, order_id, operation_id, work_order_id,
		asset_id, area_id, start_at, end_at, source, note, created_by, corrected) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'supervisor',$12,$13,true)
		RETURNING id`, org, op.ID, a.ID, a.Kind, t.order, t.op, t.wo, t.asset, t.area, *in.StartAt, *in.EndAt, note, c.Name).Scan(&id); err != nil {
		return nil, err
	}
	if err = s.reallocate(ctx, org, op.ID, []int64{id}); err != nil {
		return nil, err
	}
	e, err := s.GetEntry(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if _, err = s.DB.ExecContext(ctx, `INSERT INTO labor_entry_changes (org_id, entry_id, by_user, action, reason, after)
		VALUES ($1,$2,$3,'create',$4,$5)`, org, id, c.Name, reason, snapshot(e)); err != nil {
		return nil, err
	}
	if s.Hooks.Changed != nil {
		s.Hooks.Changed(org, e, "correct")
	}
	return e, nil
}

// Change is a correction of an entry, as recorded.
type Change struct {
	At     time.Time       `json:"at"`
	By     string          `json:"by"`
	Action string          `json:"action"`
	Reason string          `json:"reason"`
	Before json.RawMessage `json:"before,omitempty"`
	After  json.RawMessage `json:"after,omitempty"`
}

// Changes lists an entry's corrections.
func (s *Store) Changes(ctx context.Context, org int, id int64) ([]Change, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT at, by_user, action, reason, before, after FROM labor_entry_changes
		WHERE org_id = $1 AND entry_id = $2 ORDER BY at, id`, org, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Change{}
	for rows.Next() {
		var c Change
		var before, after []byte
		if err := rows.Scan(&c.At, &c.By, &c.Action, &c.Reason, &before, &after); err != nil {
			return nil, err
		}
		if len(before) > 0 {
			c.Before = before
		}
		if len(after) > 0 {
			c.After = after
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AutoReport is what one run of the shift-end job did.
type AutoReport struct {
	Stopped int `json:"stopped"`
	Warned  int `json:"warned"`
}

// Why the platform stopped an entry when its work ended.
const (
	StopOrderEnded     = "order_completed"
	StopOperationEnded = "operation_completed"
)

// StopOnWork stops the entries still open on an order that was completed
// or closed (operationID 0: every entry on the order, its operations'
// included) or on one of its operations that was completed: nobody is left
// clocked on work that is over, its time running on and the efficiency of
// the order with it. Each is stopped as the operator would have, now, and
// answers how many.
func (s *Store) StopOnWork(ctx context.Context, org int, orderID, operationID int64) (int, error) {
	q := `SELECT id, operator_id FROM labor_entries WHERE org_id = $1 AND order_id = $2 AND end_at IS NULL AND NOT voided`
	args := []interface{}{org, orderID}
	reason := StopOrderEnded
	if operationID > 0 {
		q += ` AND operation_id = $3`
		args = append(args, operationID)
		reason = StopOperationEnded
	}
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	type open struct {
		id int64
		op int
	}
	var list []open
	for rows.Next() {
		var o open
		if err = rows.Scan(&o.id, &o.op); err != nil {
			_ = rows.Close()
			return 0, err
		}
		list = append(list, o)
	}
	_ = rows.Close()
	n := 0
	now := s.now()
	for _, o := range list {
		stopped, err := s.stop(ctx, org, o.op, &ClockInput{EntryID: o.id}, now, reason, "system")
		if err != nil {
			return n, err
		}
		n += len(stopped)
	}
	return n, nil
}

// RunShiftEnd stops the entries still open at the end of their shift (or
// open longer than max_open_hours) and warns their operators before.
// skip: the organizations without the module.
//
//nolint:gocyclo // stop or warn, per organization's settings
func (s *Store) RunShiftEnd(ctx context.Context, skip map[int]bool) (AutoReport, error) {
	var r AutoReport
	now := s.now()
	rows, err := s.DB.QueryContext(ctx, `SELECT e.id, e.org_id, e.operator_id, o.user_id, e.start_at, e.shift_end, e.warned_at IS NOT NULL
		FROM labor_entries e JOIN labor_operators o ON o.id = e.operator_id WHERE e.end_at IS NULL AND NOT e.voided`)
	if err != nil {
		return r, err
	}
	type open struct {
		id       int64
		org, op  int
		user     sql.NullInt64
		start    time.Time
		shiftEnd sql.NullTime
		warned   bool
	}
	var list []open
	for rows.Next() {
		var o open
		if err = rows.Scan(&o.id, &o.org, &o.op, &o.user, &o.start, &o.shiftEnd, &o.warned); err != nil {
			_ = rows.Close()
			return r, err
		}
		list = append(list, o)
	}
	_ = rows.Close()
	settings := map[int]Settings{}
	for _, o := range list {
		if skip[o.org] {
			continue
		}
		st, ok := settings[o.org]
		if !ok {
			if st, err = s.GetSettings(ctx, o.org); err != nil {
				continue
			}
			settings[o.org] = st
		}
		limit := o.start.Add(time.Duration(st.MaxOpenHours * float64(time.Hour)))
		at, reason := time.Time{}, ""
		switch {
		case st.ShiftEndStop && o.shiftEnd.Valid && !now.Before(o.shiftEnd.Time):
			at, reason = o.shiftEnd.Time, "shift_end"
		case !now.Before(limit):
			at, reason = limit, "max_open_hours"
		}
		if reason != "" {
			stopped, err := s.stop(ctx, o.org, o.op, &ClockInput{EntryID: o.id}, at, reason, "system")
			if err == nil {
				r.Stopped += len(stopped)
			}
			continue
		}
		if st.ShiftEndStop && o.shiftEnd.Valid && !o.warned && o.user.Valid &&
			!now.Before(o.shiftEnd.Time.Add(-time.Duration(st.WarnBeforeMin)*time.Minute)) {
			res, err := s.DB.ExecContext(ctx, `UPDATE labor_entries SET warned_at = $2 WHERE id = $1 AND warned_at IS NULL`, o.id, now)
			if err != nil {
				continue
			}
			if n, _ := res.RowsAffected(); n > 0 && s.Hooks.Notify != nil {
				left := int(o.shiftEnd.Time.Sub(now).Round(time.Minute).Minutes())
				s.Hooks.Notify(ctx, o.org, []int{int(o.user.Int64)}, "Fine turno",
					fmt.Sprintf("Il turno finisce fra %d minuti: le tue timbrature aperte si fermeranno alle %s.", left,
						o.shiftEnd.Time.In(orgzone.Load(ctx, s.DB, o.org).Location(0, time.Local)).Format("15:04")), "/m/labor")
				r.Warned++
			}
		}
	}
	return r, nil
}

// Crew is who is clocked on a machine now.
type Crew struct {
	OperatorID int        `json:"operator_id"`
	Operator   string     `json:"operator"`
	EntryID    int64      `json:"entry_id"`
	Activity   string     `json:"activity"`
	Operation  string     `json:"operation,omitempty"`
	OrderCode  string     `json:"order_code,omitempty"`
	Since      time.Time  `json:"since"`
	ShiftEnd   *time.Time `json:"shift_end,omitempty"`
	Mine       bool       `json:"mine"`
}

// CrewOn lists who is clocked on a machine now: the panel at the machine
// shows them (names and since when, nothing else).
func (s *Store) CrewOn(ctx context.Context, org, asset, myOperator int) ([]Crew, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT e.operator_id, o.name, e.id, act.name, COALESCE(op.name, ''), COALESCE(po.code, ''), e.start_at, e.shift_end
		FROM labor_entries e JOIN labor_operators o ON o.id = e.operator_id JOIN labor_activities act ON act.id = e.activity_id
		LEFT JOIN production_order_operations op ON op.id = e.operation_id LEFT JOIN production_orders po ON po.id = e.order_id
		WHERE e.org_id = $1 AND e.asset_id = $2 AND e.end_at IS NULL AND NOT e.voided ORDER BY e.start_at`, org, asset)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Crew{}
	for rows.Next() {
		var c Crew
		var end sql.NullTime
		if err := rows.Scan(&c.OperatorID, &c.Operator, &c.EntryID, &c.Activity, &c.Operation, &c.OrderCode, &c.Since, &end); err != nil {
			return nil, err
		}
		if end.Valid {
			t := end.Time
			c.ShiftEnd = &t
		}
		c.Mine = myOperator > 0 && c.OperatorID == myOperator
		out = append(out, c)
	}
	return out, rows.Err()
}
