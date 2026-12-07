package cmms

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
)

// WorkOrder is a job of maintenance.
type WorkOrder struct {
	ID          int64      `json:"id"`
	OrgID       int        `json:"org_id"`
	Number      string     `json:"number"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	AssetID     *int       `json:"asset_id"`
	Asset       string     `json:"asset"`
	MachineID   *int       `json:"machine_id,omitempty"`
	Source      string     `json:"source"`
	SourceRef   *int64     `json:"source_ref,omitempty"`
	PlanID      *int       `json:"plan_id,omitempty"`
	Kind        string     `json:"kind"`
	Priority    string     `json:"priority"`
	Status      string     `json:"status"`
	Assignee    string     `json:"assignee"`
	DueAt       *time.Time `json:"due_at,omitempty"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	ClosedAt    *time.Time `json:"closed_at,omitempty"`
	Notes       string     `json:"notes"`
	LaborHours  float64    `json:"labor_hours"`
	LaborCost   float64    `json:"labor_cost"`
	PartsCost   float64    `json:"parts_cost"`
	TotalCost   float64    `json:"total_cost"`
	CreatedBy   string     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	Allowed     []string   `json:"allowed"`
	Photos      int        `json:"photos"`

	Checklist []CheckItem `json:"checklist,omitempty"`
	Parts     []PartUse   `json:"parts,omitempty"`
	Labor     []LaborLine `json:"labor,omitempty"`
	PhotoList []PhotoMeta `json:"photo_list,omitempty"`
	Events    []Event     `json:"events,omitempty"`

	// Custom are the work order's custom fields (every value stored; a
	// handler keeps those the caller sees).
	Custom map[string]interface{} `json:"custom"`
}

// CheckItem is a step of a work order's checklist.
type CheckItem struct {
	ID       int64      `json:"id"`
	Position int        `json:"position"`
	Text     string     `json:"text"`
	Done     bool       `json:"done"`
	DoneBy   string     `json:"done_by"`
	DoneAt   *time.Time `json:"done_at,omitempty"`
	Note     string     `json:"note"`
}

// PartUse is a spare part used on a work order.
type PartUse struct {
	ID       int64     `json:"id"`
	PartID   int       `json:"part_id"`
	Code     string    `json:"code"`
	Name     string    `json:"name"`
	Unit     string    `json:"unit"`
	Qty      float64   `json:"qty"`
	UnitCost float64   `json:"unit_cost"`
	By       string    `json:"by"`
	At       time.Time `json:"at"`
}

// LaborLine is time spent on a work order.
type LaborLine struct {
	ID    int64     `json:"id"`
	Who   string    `json:"who"`
	Hours float64   `json:"hours"`
	Rate  float64   `json:"rate"`
	Note  string    `json:"note"`
	At    time.Time `json:"at"`
}

// PhotoMeta describes a photo (the image is served on its own).
type PhotoMeta struct {
	ID          int64     `json:"id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	Size        int       `json:"size"`
	By          string    `json:"by"`
	At          time.Time `json:"at"`
}

// Event is a step of a work order's history.
type Event struct {
	From   string    `json:"from"`
	To     string    `json:"to"`
	Action string    `json:"action"`
	By     string    `json:"by"`
	Note   string    `json:"note"`
	At     time.Time `json:"at"`
}

const woCols = `w.id, w.org_id, w.number, w.title, w.description, w.asset_id, COALESCE(a.name, ''), a.machine_id, w.source, w.source_ref,
	w.plan_id, w.kind, w.priority, w.status, w.assignee, w.due_at, w.started_at, w.completed_at, w.closed_at, w.notes, w.labor_hours,
	w.labor_cost, w.parts_cost, w.created_by, w.created_at, w.updated_at,
	(SELECT count(*) FROM cmms_wo_photos p WHERE p.wo_id = w.id), w.custom`

const woFrom = ` FROM cmms_work_orders w LEFT JOIN cmms_assets a ON a.id = w.asset_id AND a.org_id = w.org_id`

func scanWO(sc interface{ Scan(...interface{}) error }) (WorkOrder, error) {
	var w WorkOrder
	var asset, machine, plan sql.NullInt64
	var ref sql.NullInt64
	var due, started, completed, closed sql.NullTime
	var custom []byte
	err := sc.Scan(&w.ID, &w.OrgID, &w.Number, &w.Title, &w.Description, &asset, &w.Asset, &machine, &w.Source, &ref, &plan, &w.Kind,
		&w.Priority, &w.Status, &w.Assignee, &due, &started, &completed, &closed, &w.Notes, &w.LaborHours, &w.LaborCost, &w.PartsCost,
		&w.CreatedBy, &w.CreatedAt, &w.UpdatedAt, &w.Photos, &custom)
	w.Custom = customfields.Decode(custom)
	w.AssetID, w.MachineID, w.PlanID, w.SourceRef = intPtr(asset), intPtr(machine), intPtr(plan), int64Ptr(ref)
	w.DueAt, w.StartedAt, w.CompletedAt, w.ClosedAt = timePtr(due), timePtr(started), timePtr(completed), timePtr(closed)
	w.TotalCost = round(w.LaborCost+w.PartsCost, 2)
	w.Allowed = Allowed(w.Status)
	if w.Allowed == nil {
		w.Allowed = []string{}
	}
	return w, err
}

// WOFilter narrows a list of work orders.
type WOFilter struct {
	Status   []string
	Assignee string
	AssetID  int
	Source   string
	Query    string
	Limit    int
	// Custom filters and sorts by custom fields; Role is whose fields.
	Custom customfields.Query
	Role   string
}

// ListWorkOrders lists work orders: active first by priority, then newest.
func (st *Store) ListWorkOrders(ctx context.Context, org int, f *WOFilter) ([]WorkOrder, error) {
	where := ""
	args := []interface{}{org}
	add := func(cond string, v interface{}) {
		args = append(args, v)
		where += fmt.Sprintf(cond, len(args))
	}
	if len(f.Status) > 0 {
		add(" AND w.status = ANY($%d)", pq.Array(f.Status))
	}
	if f.Assignee != "" {
		add(" AND w.assignee = $%d", f.Assignee)
	}
	if f.AssetID > 0 {
		add(" AND w.asset_id = $%d", f.AssetID)
	}
	if f.Source != "" {
		add(" AND w.source = $%d", f.Source)
	}
	cq := f.Custom
	cq.Search = strings.TrimSpace(f.Query)
	var cl customfields.Clause
	if !cq.Empty() {
		defs, err := st.Fields().Definitions(ctx, org, customfields.WorkOrder, false)
		if err != nil {
			return nil, err
		}
		role := f.Role
		if role == "" {
			role = customfields.RoleAdmin
		}
		if cl, err = customfields.Build(defs, role, customfields.WorkOrder, "w", "$1", len(args)+2, cq); err != nil {
			return nil, err
		}
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		search := ""
		if cl.Search != "" {
			search = " OR " + cl.Search
		}
		add(" AND (lower(w.title) LIKE $%[1]d OR lower(w.number) LIKE $%[1]d"+strings.ReplaceAll(search, "%", "%%")+")", "%"+strings.ToLower(q)+"%")
	} else {
		// No text: the placeholder the clause counted on stays empty.
		add(" AND $%d = ''", "")
	}
	args = append(args, cl.Args...)
	where += cl.Where
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 300
	}
	order := `(w.status IN ('open','assigned','in_progress','on_hold')) DESC,
			array_position(ARRAY['urgent','high','medium','low'], w.priority), w.created_at DESC`
	if cl.Order != "" {
		order = cl.Order + `, w.created_at DESC`
	}
	rows, err := st.DB.QueryContext(ctx, `SELECT `+woCols+woFrom+` WHERE w.org_id = $1`+where+fmt.Sprintf(`
		ORDER BY %s LIMIT %d`, order, limit), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []WorkOrder{}
	for rows.Next() {
		w, err := scanWO(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// GetWorkOrder reads a work order with its checklist, parts, labor, photos
// and history.
func (st *Store) GetWorkOrder(ctx context.Context, org int, id int64) (*WorkOrder, error) {
	w, err := scanWO(st.DB.QueryRowContext(ctx, `SELECT `+woCols+woFrom+` WHERE w.org_id = $1 AND w.id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := st.details(ctx, &w); err != nil {
		return nil, err
	}
	return &w, nil
}

func (st *Store) details(ctx context.Context, w *WorkOrder) error {
	w.Checklist, w.Parts, w.Labor, w.PhotoList, w.Events = []CheckItem{}, []PartUse{}, []LaborLine{}, []PhotoMeta{}, []Event{}
	rows, err := st.DB.QueryContext(ctx, `SELECT id, position, text, done, done_by, done_at, note FROM cmms_wo_checklist WHERE wo_id = $1 ORDER BY position, id`, w.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var c CheckItem
		var at sql.NullTime
		if err = rows.Scan(&c.ID, &c.Position, &c.Text, &c.Done, &c.DoneBy, &at, &c.Note); err != nil {
			_ = rows.Close()
			return err
		}
		c.DoneAt = timePtr(at)
		w.Checklist = append(w.Checklist, c)
	}
	_ = rows.Close()
	rows, err = st.DB.QueryContext(ctx, `SELECT u.id, u.part_id, p.code, p.name, p.unit, u.qty, u.unit_cost, u.by_user, u.at
		FROM cmms_wo_parts u JOIN cmms_parts p ON p.id = u.part_id WHERE u.wo_id = $1 ORDER BY u.at, u.id`, w.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var p PartUse
		if err = rows.Scan(&p.ID, &p.PartID, &p.Code, &p.Name, &p.Unit, &p.Qty, &p.UnitCost, &p.By, &p.At); err != nil {
			_ = rows.Close()
			return err
		}
		w.Parts = append(w.Parts, p)
	}
	_ = rows.Close()
	rows, err = st.DB.QueryContext(ctx, `SELECT id, who, hours, rate, note, at FROM cmms_wo_labor WHERE wo_id = $1 ORDER BY at, id`, w.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var l LaborLine
		if err = rows.Scan(&l.ID, &l.Who, &l.Hours, &l.Rate, &l.Note, &l.At); err != nil {
			_ = rows.Close()
			return err
		}
		w.Labor = append(w.Labor, l)
	}
	_ = rows.Close()
	rows, err = st.DB.QueryContext(ctx, `SELECT id, filename, content_type, size, by_user, at FROM cmms_wo_photos WHERE wo_id = $1 ORDER BY at, id`, w.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var p PhotoMeta
		if err = rows.Scan(&p.ID, &p.Filename, &p.ContentType, &p.Size, &p.By, &p.At); err != nil {
			_ = rows.Close()
			return err
		}
		w.PhotoList = append(w.PhotoList, p)
	}
	_ = rows.Close()
	rows, err = st.DB.QueryContext(ctx, `SELECT from_state, to_state, action, by_user, note, at FROM cmms_wo_events WHERE wo_id = $1 ORDER BY at, id`, w.ID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.From, &e.To, &e.Action, &e.By, &e.Note, &e.At); err != nil {
			return err
		}
		w.Events = append(w.Events, e)
	}
	return rows.Err()
}

// WOInput is a work order as created or changed.
type WOInput struct {
	Title       string     `json:"title"`
	Description string     `json:"description"`
	AssetID     *int       `json:"asset_id"`
	Source      string     `json:"source"`
	SourceRef   *int64     `json:"source_ref"`
	PlanID      *int       `json:"plan_id"`
	Kind        string     `json:"kind"`
	Priority    string     `json:"priority"`
	Assignee    string     `json:"assignee"`
	DueAt       *time.Time `json:"due_at"`
	Checklist   []string   `json:"checklist"`
	// Custom sets custom fields (null or "" clears one); Actor is who
	// writes them (a plan, an internal writer, when empty).
	Custom map[string]interface{} `json:"custom"`
	Actor  customfields.Actor     `json:"-"`
}

func (in *WOInput) validate() error {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || len(in.Title) > 200 {
		return invalid("a work order needs a title of 1 to 200 characters")
	}
	if len(in.Description) > 10000 {
		return invalid("the description is at most 10000 characters")
	}
	if in.Source == "" {
		in.Source = SourceManual
	}
	switch in.Source {
	case SourceManual, SourceAlarm, SourceFDD, SourceSchedule, SourceCondition:
	default:
		return invalid("unknown source %q", in.Source)
	}
	if in.Kind == "" {
		in.Kind = "corrective"
		if in.Source == SourceSchedule || in.Source == SourceCondition {
			in.Kind = "preventive"
		}
	}
	if in.Kind != "corrective" && in.Kind != "preventive" {
		return invalid("kind is corrective or preventive")
	}
	if in.Priority == "" {
		in.Priority = "medium"
	}
	if !ValidPriority(in.Priority) {
		return invalid("priority is low, medium, high or urgent")
	}
	if len(in.Assignee) > 120 {
		return invalid("the assignee is at most 120 characters")
	}
	if len(in.Checklist) > 100 {
		return invalid("at most 100 checklist steps")
	}
	for _, c := range in.Checklist {
		if strings.TrimSpace(c) == "" || len(c) > 300 {
			return invalid("a checklist step is 1 to 300 characters")
		}
	}
	return nil
}

// CreateWorkOrder creates a work order. One active work order per alarm or
// fault: a second one is refused with the first one's id (ConflictError).
func (st *Store) CreateWorkOrder(ctx context.Context, org int, in *WOInput, by string) (*WorkOrder, error) {
	if err := in.validate(); err != nil {
		return nil, err
	}
	if err := st.checkCreate(ctx, org, in); err != nil {
		return nil, err
	}
	status := StatusOpen
	if in.Assignee != "" {
		status = StatusAssigned
	}
	// A plan's work order is the platform's: it gets the defaults, the
	// technician fills the required fields.
	custom, err := st.Fields().Check(ctx, org, customfields.WorkOrder, customfields.Write{Actor: actorOr(in.Actor), Creating: true,
		Automatic: in.Source == SourceSchedule || in.Source == SourceCondition, State: status, Input: in.Custom})
	if err != nil {
		return nil, err
	}
	for attempt := 0; attempt < 5; attempt++ {
		id, retry, err := st.insertWO(ctx, org, in, status, by, custom)
		if retry {
			continue // the number was taken meanwhile
		}
		if err != nil {
			return nil, err
		}
		w, err := st.GetWorkOrder(ctx, org, id)
		if err == nil && st.Changed != nil {
			st.Changed(org, w, "create", "")
		}
		return w, err
	}
	return nil, errors.New("could not number the work order")
}

// checkCreate checks the asset is the organization's and no work order is
// open for the same alarm or fault.
func (st *Store) checkCreate(ctx context.Context, org int, in *WOInput) error {
	if in.AssetID != nil && *in.AssetID > 0 {
		var one int
		if st.DB.QueryRowContext(ctx, `SELECT 1 FROM cmms_assets WHERE id = $1 AND org_id = $2`, *in.AssetID, org).Scan(&one) != nil {
			return invalid("asset %d is not one of this organization's", *in.AssetID)
		}
	}
	if (in.Source == SourceAlarm || in.Source == SourceFDD) && in.SourceRef != nil {
		var existing int64
		if st.DB.QueryRowContext(ctx, `SELECT id FROM cmms_work_orders WHERE org_id = $1 AND source = $2 AND source_ref = $3
			AND status NOT IN ('closed','cancelled')`, org, in.Source, *in.SourceRef).Scan(&existing) == nil {
			return &ConflictError{Msg: "a work order is already open for it", ID: existing}
		}
	}
	return nil
}

// insertWO numbers and inserts a work order with its checklist and first
// event, in one transaction; retry says the number was taken meanwhile.
func (st *Store) insertWO(ctx context.Context, org int, in *WOInput, status, by string, custom map[string]interface{}) (int64, bool, error) {
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = tx.Rollback() }()
	var next int
	prefix := fmt.Sprintf("WO-%d-", time.Now().Year())
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(max(substring(number from '[0-9]+$')::int), 0) + 1 FROM cmms_work_orders
		WHERE org_id = $1 AND number LIKE $2`, org, prefix+"%").Scan(&next); err != nil {
		return 0, false, err
	}
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO cmms_work_orders (org_id, number, title, description, asset_id, source, source_ref,
		plan_id, kind, priority, status, assignee, due_at, created_by, custom)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15) RETURNING id`,
		org, fmt.Sprintf("%s%05d", prefix, next), in.Title, in.Description, nullInt(in.AssetID), in.Source, in.SourceRef,
		nullInt(in.PlanID), in.Kind, in.Priority, status, in.Assignee, in.DueAt, by, customfields.Encode(custom)).Scan(&id)
	if pe, ok := err.(*pq.Error); ok && pe.Code == "23505" {
		if strings.Contains(pe.Constraint, "source") {
			return 0, false, &ConflictError{Msg: "a work order is already open for it"}
		}
		return 0, true, nil
	}
	if err != nil {
		return 0, false, err
	}
	for i, c := range in.Checklist {
		if _, err = tx.ExecContext(ctx, `INSERT INTO cmms_wo_checklist (wo_id, position, text) VALUES ($1, $2, $3)`, id, i+1, strings.TrimSpace(c)); err != nil {
			return 0, false, err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO cmms_wo_events (wo_id, from_state, to_state, action, by_user, note)
		VALUES ($1, '', $2, 'create', $3, $4)`, id, status, by, in.Source); err != nil {
		return 0, false, err
	}
	return id, false, tx.Commit()
}

// UpdateWorkOrder changes a work order's title, description, asset,
// priority, assignee and due date.
func (st *Store) UpdateWorkOrder(ctx context.Context, org int, id int64, in *WOInput) (*WorkOrder, error) {
	cur, err := st.GetWorkOrder(ctx, org, id)
	if err != nil {
		return nil, err
	}
	in.Source, in.Kind = cur.Source, cur.Kind
	if err := in.validate(); err != nil {
		return nil, err
	}
	if in.AssetID != nil && *in.AssetID > 0 {
		var one int
		if st.DB.QueryRowContext(ctx, `SELECT 1 FROM cmms_assets WHERE id = $1 AND org_id = $2`, *in.AssetID, org).Scan(&one) != nil {
			return nil, invalid("asset %d is not one of this organization's", *in.AssetID)
		}
	}
	status := cur.Status
	if status == StatusOpen && in.Assignee != "" {
		status = StatusAssigned
	}
	custom := cur.Custom
	if in.Custom != nil {
		// The state before the change locks a field.
		if custom, err = st.Fields().Check(ctx, org, customfields.WorkOrder, customfields.Write{Actor: actorOr(in.Actor),
			State: cur.Status, Current: cur.Custom, Input: in.Custom}); err != nil {
			return nil, err
		}
	}
	if _, err := st.DB.ExecContext(ctx, `UPDATE cmms_work_orders SET title = $3, description = $4, asset_id = $5, priority = $6,
		assignee = $7, due_at = $8, status = $9, custom = CASE WHEN $10 THEN $11::jsonb ELSE custom END, updated_at = now()
		WHERE id = $1 AND org_id = $2`,
		id, org, in.Title, in.Description, nullInt(in.AssetID), in.Priority, in.Assignee, in.DueAt, status,
		in.Custom != nil, customfields.Encode(custom)); err != nil {
		return nil, err
	}
	return st.GetWorkOrder(ctx, org, id)
}

// ActionInput is an action on a work order.
type ActionInput struct {
	Action   string `json:"action"`
	Assignee string `json:"assignee"`
	Notes    string `json:"notes"`
}

// Act moves a work order through its states. Completing needs every
// checklist step done.
func (st *Store) Act(ctx context.Context, org int, id int64, in ActionInput, by string) (*WorkOrder, error) {
	cur, err := st.GetWorkOrder(ctx, org, id)
	if err != nil {
		return nil, err
	}
	ch, err := prepare(cur, &in, by)
	if err != nil {
		return nil, err
	}
	if err = st.apply(ctx, org, cur, &in, &ch, by); err != nil {
		return nil, err
	}
	w, err := st.GetWorkOrder(ctx, org, id)
	if err == nil && st.Changed != nil {
		st.Changed(org, w, in.Action, cur.Status)
	}
	return w, err
}

// change is what an action does to a work order.
type change struct {
	to, assignee, notes string
	stamps              Stamps
	at                  time.Time
}

// prepare checks an action against the work order and works out its change.
func prepare(cur *WorkOrder, in *ActionInput, by string) (change, error) {
	to, err := Next(cur.Status, in.Action)
	if err != nil {
		var te *TransitionError
		if errors.As(err, &te) {
			return change{}, &ConflictError{Msg: err.Error()}
		}
		return change{}, invalid("%v", err)
	}
	if len(in.Notes) > 10000 {
		return change{}, invalid("the notes are at most 10000 characters")
	}
	ch := change{to: to, assignee: cur.Assignee, notes: cur.Notes, at: time.Now()}
	switch in.Action {
	case ActAssign:
		if strings.TrimSpace(in.Assignee) == "" {
			return change{}, invalid("assign needs the assignee")
		}
		ch.assignee = strings.TrimSpace(in.Assignee)
	case ActStart:
		if ch.assignee == "" {
			ch.assignee = by
		}
	case ActComplete:
		for _, c := range cur.Checklist {
			if !c.Done {
				return change{}, &ConflictError{Msg: fmt.Sprintf("checklist step %d (%s) is not done", c.Position, c.Text)}
			}
		}
	}
	ch.stamps = Stamps{StartedAt: cur.StartedAt, CompletedAt: cur.CompletedAt, ClosedAt: cur.ClosedAt}.Apply(in.Action, ch.at)
	if n := strings.TrimSpace(in.Notes); n != "" && (in.Action == ActComplete || in.Action == ActHold || in.Action == ActClose) {
		if ch.notes != "" {
			ch.notes += "\n"
		}
		ch.notes += n
	}
	return ch, nil
}

// apply writes a change, its event and, for a plan's work order completed,
// the plan's restart, in one transaction.
func (st *Store) apply(ctx context.Context, org int, cur *WorkOrder, in *ActionInput, ch *change, by string) error {
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE cmms_work_orders SET status = $4, assignee = $5, started_at = $6, completed_at = $7,
		closed_at = $8, notes = $9, updated_at = now() WHERE id = $1 AND org_id = $2 AND status = $3`,
		cur.ID, org, cur.Status, ch.to, ch.assignee, ch.stamps.StartedAt, ch.stamps.CompletedAt, ch.stamps.ClosedAt, ch.notes)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return &ConflictError{Msg: "the work order changed meanwhile: try again"}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO cmms_wo_events (wo_id, from_state, to_state, action, by_user, note) VALUES ($1, $2, $3, $4, $5, $6)`,
		cur.ID, cur.Status, ch.to, in.Action, by, strings.TrimSpace(in.Notes)); err != nil {
		return err
	}
	if in.Action == ActComplete && cur.PlanID != nil {
		// The plan restarts from now: its next due date, its run hours or
		// cycles counted from the reading at completion.
		var value interface{}
		if v, ok := st.planReading(ctx, org, *cur.PlanID); ok {
			value = v
		}
		if _, err = tx.ExecContext(ctx, `UPDATE cmms_plans SET last_done_at = $3, last_value = COALESCE($4, last_value) WHERE id = $1 AND org_id = $2`,
			*cur.PlanID, org, ch.at, value); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteWorkOrder deletes a work order, giving its parts back to stock.
func (st *Store) DeleteWorkOrder(ctx context.Context, org int, id int64) error {
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `UPDATE cmms_parts p SET stock = p.stock + u.qty FROM
		(SELECT part_id, sum(qty) AS qty FROM cmms_wo_parts WHERE wo_id = $1 GROUP BY part_id) u
		WHERE p.id = u.part_id AND p.org_id = $2 AND EXISTS (SELECT 1 FROM cmms_work_orders WHERE id = $1 AND org_id = $2)`, id, org); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM cmms_work_orders WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// own checks a work order is the organization's and still editable.
func (st *Store) own(ctx context.Context, org int, id int64) (string, error) {
	var status string
	err := st.DB.QueryRowContext(ctx, `SELECT status FROM cmms_work_orders WHERE id = $1 AND org_id = $2`, id, org).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err == nil && (status == StatusClosed || status == StatusCancelled) {
		return status, &ConflictError{Msg: "the work order is " + status}
	}
	return status, err
}

// AddCheckItem adds a step to the checklist.
func (st *Store) AddCheckItem(ctx context.Context, org int, id int64, text string) (*WorkOrder, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 300 {
		return nil, invalid("a checklist step is 1 to 300 characters")
	}
	if _, err := st.own(ctx, org, id); err != nil {
		return nil, err
	}
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO cmms_wo_checklist (wo_id, position, text)
		VALUES ($1, (SELECT COALESCE(max(position), 0) + 1 FROM cmms_wo_checklist WHERE wo_id = $1), $2)`, id, text); err != nil {
		return nil, err
	}
	return st.GetWorkOrder(ctx, org, id)
}

// CheckItem ticks (or unticks) a checklist step.
func (st *Store) CheckItem(ctx context.Context, org int, id, itemID int64, done bool, note, by string) (*WorkOrder, error) {
	if len(note) > 1000 {
		return nil, invalid("the note is at most 1000 characters")
	}
	if _, err := st.own(ctx, org, id); err != nil {
		return nil, err
	}
	var at interface{}
	who := ""
	if done {
		at, who = time.Now(), by
	}
	res, err := st.DB.ExecContext(ctx, `UPDATE cmms_wo_checklist SET done = $3, done_by = $4, done_at = $5, note = $6 WHERE id = $2 AND wo_id = $1`,
		id, itemID, done, who, at, note)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return st.GetWorkOrder(ctx, org, id)
}

// UsePart records a part used on a work order and takes it from stock. A
// quantity above the stock is refused unless force (stock goes negative:
// the part was there but not recorded).
func (st *Store) UsePart(ctx context.Context, org int, id int64, partID int, qty float64, force bool, by string) (*WorkOrder, error) {
	if qty <= 0 || qty > 1e6 || math.IsNaN(qty) {
		return nil, invalid("the quantity must be greater than zero")
	}
	if _, err := st.own(ctx, org, id); err != nil {
		return nil, err
	}
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var stock, cost float64
	if err = tx.QueryRowContext(ctx, `SELECT stock, unit_cost FROM cmms_parts WHERE id = $1 AND org_id = $2 FOR UPDATE`, partID, org).Scan(&stock, &cost); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, invalid("part %d is not one of this organization's", partID)
		}
		return nil, err
	}
	if qty > stock+1e-9 && !force {
		return nil, &ConflictError{Msg: fmt.Sprintf("only %g in stock", stock)}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE cmms_parts SET stock = stock - $2 WHERE id = $1`, partID, qty); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO cmms_wo_parts (wo_id, part_id, qty, unit_cost, by_user) VALUES ($1, $2, $3, $4, $5)`,
		id, partID, qty, cost, by); err != nil {
		return nil, err
	}
	if err = recost(ctx, tx, id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return st.GetWorkOrder(ctx, org, id)
}

// ReturnPart removes a part line and gives the quantity back to stock.
func (st *Store) ReturnPart(ctx context.Context, org int, id, lineID int64) (*WorkOrder, error) {
	if _, err := st.own(ctx, org, id); err != nil {
		return nil, err
	}
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var part int
	var qty float64
	if err = tx.QueryRowContext(ctx, `DELETE FROM cmms_wo_parts WHERE id = $2 AND wo_id = $1 RETURNING part_id, qty`, id, lineID).Scan(&part, &qty); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE cmms_parts SET stock = stock + $2 WHERE id = $1`, part, qty); err != nil {
		return nil, err
	}
	if err = recost(ctx, tx, id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return st.GetWorkOrder(ctx, org, id)
}

// AddLabor records hours spent (at rate, or the settings' rate).
func (st *Store) AddLabor(ctx context.Context, org int, id int64, who string, hours float64, rate *float64, note string) (*WorkOrder, error) {
	if hours <= 0 || hours > 24 || math.IsNaN(hours) {
		return nil, invalid("hours are more than 0 and at most 24 per line")
	}
	if len(who) > 120 || len(note) > 1000 {
		return nil, invalid("who is at most 120 characters, the note 1000")
	}
	if _, err := st.own(ctx, org, id); err != nil {
		return nil, err
	}
	r := 0.0
	if rate != nil {
		if *rate < 0 || *rate > 10000 {
			return nil, invalid("rate is 0 to 10000")
		}
		r = *rate
	} else {
		s, err := st.GetSettings(ctx, org)
		if err != nil {
			return nil, err
		}
		r = s.LaborRate
	}
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `INSERT INTO cmms_wo_labor (wo_id, who, hours, rate, note) VALUES ($1, $2, $3, $4, $5)`,
		id, who, hours, r, note); err != nil {
		return nil, err
	}
	if err = recost(ctx, tx, id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return st.GetWorkOrder(ctx, org, id)
}

// recost sums a work order's labor and parts.
func recost(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE cmms_work_orders SET
		labor_hours = (SELECT COALESCE(sum(hours), 0) FROM cmms_wo_labor WHERE wo_id = $1),
		labor_cost = (SELECT COALESCE(round(sum(hours * rate)::numeric, 2), 0) FROM cmms_wo_labor WHERE wo_id = $1),
		parts_cost = (SELECT COALESCE(round(sum(qty * unit_cost)::numeric, 2), 0) FROM cmms_wo_parts WHERE wo_id = $1),
		updated_at = now() WHERE id = $1`, id)
	return err
}

// Photo content types accepted.
var PhotoTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true, "image/heic": true}

// MaxPhotos is the most photos a work order keeps.
const MaxPhotos = 20

// AddPhoto stores a photo of a work order (server side, in the database),
// within the organization's size limit.
func (st *Store) AddPhoto(ctx context.Context, org int, id int64, filename, contentType string, data []byte, by string) (*PhotoMeta, error) {
	if !PhotoTypes[contentType] {
		return nil, invalid("a photo is JPEG, PNG, WebP or HEIC")
	}
	s, err := st.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > s.PhotoMaxKB*1024 {
		return nil, invalid("a photo is at most %d KB", s.PhotoMaxKB)
	}
	if _, err = st.own(ctx, org, id); err != nil {
		return nil, err
	}
	var n int
	_ = st.DB.QueryRowContext(ctx, `SELECT count(*) FROM cmms_wo_photos WHERE wo_id = $1`, id).Scan(&n)
	if n >= MaxPhotos {
		return nil, &ConflictError{Msg: fmt.Sprintf("a work order keeps at most %d photos", MaxPhotos)}
	}
	if len(filename) > 200 {
		filename = filename[:200]
	}
	p := &PhotoMeta{Filename: filename, ContentType: contentType, Size: len(data), By: by}
	err = st.DB.QueryRowContext(ctx, `INSERT INTO cmms_wo_photos (wo_id, org_id, filename, content_type, size, data, by_user)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id, at`, id, org, filename, contentType, len(data), data, by).Scan(&p.ID, &p.At)
	return p, err
}

// Photo reads a photo.
func (st *Store) Photo(ctx context.Context, org int, id, photoID int64) (string, []byte, error) {
	var ct string
	var data []byte
	err := st.DB.QueryRowContext(ctx, `SELECT content_type, data FROM cmms_wo_photos WHERE id = $3 AND wo_id = $2 AND org_id = $1`,
		org, id, photoID).Scan(&ct, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, ErrNotFound
	}
	return ct, data, err
}

// DeletePhoto deletes a photo.
func (st *Store) DeletePhoto(ctx context.Context, org int, id, photoID int64) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM cmms_wo_photos WHERE id = $3 AND wo_id = $2 AND org_id = $1`, org, id, photoID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
