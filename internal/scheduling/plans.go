package scheduling

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/mes"
)

// Plan states.
const (
	StatusDraft     = "draft"
	StatusPublished = "published"
	StatusArchived  = "archived"
)

// PlanRow is a stored plan.
type PlanRow struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	Rule        Rule       `json:"rule"`
	Direction   Direction  `json:"direction"`
	HorizonFrom time.Time  `json:"horizon_from"`
	HorizonTo   time.Time  `json:"horizon_to"`
	KPI         KPI        `json:"kpi"`
	Errors      int        `json:"errors"`
	Warnings    int        `json:"warnings"`
	BasedOn     *int64     `json:"based_on,omitempty"`
	Notes       string     `json:"notes"`
	CreatedBy   string     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	PublishedBy string     `json:"published_by,omitempty"`
}

const planCols = `id, name, status, rule, direction, horizon_from, horizon_to, kpi, conflicts, based_on, notes, created_by,
	created_at, updated_at, published_at, published_by`

func scanPlan(sc interface{ Scan(...interface{}) error }) (PlanRow, []Conflict, error) {
	var p PlanRow
	var kpi, conf []byte
	var based sql.NullInt64
	var pub sql.NullTime
	var rule, dir string
	if err := sc.Scan(&p.ID, &p.Name, &p.Status, &rule, &dir, &p.HorizonFrom, &p.HorizonTo, &kpi, &conf, &based, &p.Notes,
		&p.CreatedBy, &p.CreatedAt, &p.UpdatedAt, &pub, &p.PublishedBy); err != nil {
		return p, nil, err
	}
	p.Rule, p.Direction = Rule(rule), Direction(dir)
	_ = json.Unmarshal(kpi, &p.KPI)
	if p.KPI.Resources == nil {
		p.KPI.Resources = []ResourceKPI{}
	}
	var cs []Conflict
	_ = json.Unmarshal(conf, &cs)
	for _, c := range cs {
		if c.Severity == SevError {
			p.Errors++
		} else {
			p.Warnings++
		}
	}
	if based.Valid {
		v := based.Int64
		p.BasedOn = &v
	}
	p.PublishedAt = tptr(pub)
	return p, cs, nil
}

// ListPlans lists the organization's plans, the published one first, then
// the drafts, then the archived (newest first).
func (s *Store) ListPlans(ctx context.Context, org int) ([]PlanRow, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+planCols+` FROM sched_plans WHERE org_id = $1
		ORDER BY CASE status WHEN 'published' THEN 0 WHEN 'draft' THEN 1 ELSE 2 END, created_at DESC, id DESC LIMIT 200`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []PlanRow{}
	for rows.Next() {
		p, _, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		p.KPI.OrdersDetail = nil
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) planRow(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...interface{}) *sql.Row
}, org int, id int64, lock bool) (PlanRow, error) {
	query := `SELECT ` + planCols + ` FROM sched_plans WHERE id = $1 AND org_id = $2`
	if lock {
		query += ` FOR UPDATE`
	}
	p, _, err := scanPlan(q.QueryRowContext(ctx, query, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// PublishedID is the organization's published plan (0 when none).
func (s *Store) PublishedID(ctx context.Context, org int) int64 {
	var id int64
	_ = s.DB.QueryRowContext(ctx, `SELECT id FROM sched_plans WHERE org_id = $1 AND status = 'published'`, org).Scan(&id)
	return id
}

func (s *Store) assignments(ctx context.Context, org int, plan int64) ([]Assignment, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT op_key, asset_id, start_at, end_at, setup_s, run_s, pinned, locked
		FROM sched_plan_ops WHERE plan_id = $1 AND org_id = $2 ORDER BY asset_id, start_at, op_key`, plan, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Assignment{}
	for rows.Next() {
		var a Assignment
		if err := rows.Scan(&a.Key, &a.Resource, &a.Start, &a.End, &a.SetupS, &a.RunS, &a.Pinned, &a.Locked); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CreateInput makes a plan.
type CreateInput struct {
	Name      string    `json:"name"`
	Rule      Rule      `json:"rule"`
	Direction Direction `json:"direction"`
	Notes     string    `json:"notes"`
	// Replan: start from the published plan, keeping its pinned
	// operations and those inside the freeze window, from now.
	Replan bool `json:"replan"`
	// BasedOn: keep the pinned operations of this plan.
	BasedOn int64 `json:"based_on"`
}

// keepOf is what a new run keeps of a plan: its pinned operations and,
// for a replan, those that start inside the freeze window.
func keepOf(asg []Assignment, freeze time.Time) map[string]Placement {
	keep := map[string]Placement{}
	for _, a := range asg {
		if a.Locked {
			continue
		}
		if a.Pinned || (!freeze.IsZero() && a.Start.Before(freeze)) {
			keep[a.Key] = a.Placement
		}
	}
	return keep
}

// Create runs the scheduler and stores the result as a draft.
//
//nolint:gocyclo // the three ways to start a plan, then the same run
func (s *Store) Create(ctx context.Context, org int, input *CreateInput, by string, now time.Time) (*PlanView, error) {
	in := *input
	in.Name = strings.TrimSpace(in.Name)
	if in.Rule != "" && !ValidRule(in.Rule) {
		return nil, invalid("rule must be edd, priority or setup")
	}
	if in.Direction != "" && !ValidDirection(in.Direction) {
		return nil, invalid("direction must be forward or backward")
	}
	if len(in.Name) > 120 || len(in.Notes) > 2000 {
		return nil, invalid("name or notes too long")
	}
	set, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	var keep map[string]Placement
	var based *int64
	var asg []Assignment
	switch {
	case in.Replan:
		id := s.PublishedID(ctx, org)
		if id == 0 {
			return nil, &ConflictError{Msg: "there is no published plan to replan"}
		}
		asg, err = s.assignments(ctx, org, id)
		if err != nil {
			return nil, err
		}
		var freeze time.Time
		if set.FreezeHours > 0 {
			freeze = now.Add(time.Duration(set.FreezeHours) * time.Hour)
		}
		keep, based = keepOf(asg, freeze), &id
		if in.Name == "" {
			in.Name = "Ripianificazione " + now.In(time.Local).Format("02/01 15:04")
		}
	case in.BasedOn > 0:
		if _, err = s.planRow(ctx, s.DB, org, in.BasedOn, false); err != nil {
			return nil, err
		}
		asg, err = s.assignments(ctx, org, in.BasedOn)
		if err != nil {
			return nil, err
		}
		keep, based = keepOf(asg, time.Time{}), &in.BasedOn
	}
	if in.Name == "" {
		in.Name = "Piano " + now.In(time.Local).Format("02/01 15:04")
	}
	m, err := s.Build(ctx, org, BuildOptions{Now: now, Rule: in.Rule, Direction: in.Direction, Keep: keep})
	if err != nil {
		return nil, err
	}
	res := Schedule(m.Problem)
	conf := s.allConflicts(ctx, m, res.Assignments, res.Conflicts)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	kpi, _ := json.Marshal(res.KPI)
	cj, _ := json.Marshal(conf)
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO sched_plans (org_id, name, status, rule, direction, horizon_from, horizon_to, kpi,
		conflicts, based_on, notes, created_by) VALUES ($1,$2,'draft',$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id`,
		org, in.Name, string(m.Problem.Rule), string(m.Problem.Direction), m.Problem.Now, m.To, kpi, cj, based, in.Notes, by).Scan(&id); err != nil {
		return nil, err
	}
	if err := s.writeOps(ctx, tx, org, id, m, res.Assignments); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.View(ctx, org, id, now)
}

// allConflicts adds to the scheduler's conflicts what the loading and the
// material check found.
func (s *Store) allConflicts(ctx context.Context, m *Model, asg []Assignment, conf []Conflict) []Conflict {
	out := append([]Conflict{}, conf...)
	out = append(out, m.Warnings...)
	out = append(out, s.materialWarnings(ctx, m, asg)...)
	return out
}

// writeOps replaces a plan's operations (in batches: thousands of rows).
func (s *Store) writeOps(ctx context.Context, tx *sql.Tx, org int, plan int64, m *Model, asg []Assignment) error {
	// Its orders first, as whoever publishes or changes them does.
	orders := make([]int64, 0, len(asg))
	for _, a := range asg {
		if oi := m.Ops[a.Key]; oi != nil {
			orders = append(orders, oi.OrderID)
		}
	}
	if _, err := tx.ExecContext(ctx, `SELECT id FROM production_orders WHERE id = ANY($1)
		OR id IN (SELECT order_id FROM sched_plan_ops WHERE plan_id = $2) ORDER BY id FOR KEY SHARE`, pq.Array(orders), plan); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sched_plan_ops WHERE plan_id = $1`, plan); err != nil {
		return err
	}
	const batch = 1000
	for i := 0; i < len(asg); i += batch {
		j := i + batch
		if j > len(asg) {
			j = len(asg)
		}
		var keys []string
		var orders, ops []int64
		var assets []int64
		var starts, ends []time.Time
		var setups, runs []float64
		var pinned, locked []bool
		for _, a := range asg[i:j] {
			oi := m.Ops[a.Key]
			if oi == nil {
				continue
			}
			keys = append(keys, a.Key)
			orders = append(orders, oi.OrderID)
			ops = append(ops, oi.OperationID)
			assets = append(assets, int64(a.Resource))
			starts, ends = append(starts, a.Start), append(ends, a.End)
			setups, runs = append(setups, a.SetupS), append(runs, a.RunS)
			pinned, locked = append(pinned, a.Pinned), append(locked, a.Locked)
		}
		if len(keys) == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO sched_plan_ops (plan_id, org_id, op_key, order_id, operation_id, asset_id,
			start_at, end_at, setup_s, run_s, pinned, locked)
			SELECT $1, $2, k, o, NULLIF(op, 0), a, st, en, su, ru, pi, lo
			FROM unnest($3::text[], $4::bigint[], $5::bigint[], $6::int[], $7::timestamptz[], $8::timestamptz[],
				$9::float8[], $10::float8[], $11::bool[], $12::bool[]) AS t(k, o, op, a, st, en, su, ru, pi, lo)`,
			plan, org, pq.Array(keys), pq.Array(orders), pq.Array(ops), pq.Array(assets), pq.Array(starts), pq.Array(ends),
			pq.Array(setups), pq.Array(runs), pq.Array(pinned), pq.Array(locked)); err != nil {
			return err
		}
	}
	return nil
}

// Rerun schedules a draft again, keeping its pinned operations.
func (s *Store) Rerun(ctx context.Context, org int, id int64, rule Rule, dir Direction, now time.Time) (*PlanView, error) {
	if rule != "" && !ValidRule(rule) {
		return nil, invalid("rule must be edd, priority or setup")
	}
	if dir != "" && !ValidDirection(dir) {
		return nil, invalid("direction must be forward or backward")
	}
	if now.IsZero() {
		now = time.Now()
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	p, err := s.planRow(ctx, tx, org, id, true)
	if err != nil {
		return nil, err
	}
	if p.Status != StatusDraft {
		return nil, &ConflictError{Msg: "only a draft can be scheduled again: replan the published plan instead"}
	}
	if rule == "" {
		rule = p.Rule
	}
	if dir == "" {
		dir = p.Direction
	}
	asg, err := s.assignments(ctx, org, id)
	if err != nil {
		return nil, err
	}
	m, err := s.Build(ctx, org, BuildOptions{Now: now, Rule: rule, Direction: dir, Keep: keepOf(asg, time.Time{})})
	if err != nil {
		return nil, err
	}
	res := Schedule(m.Problem)
	if err := s.saveResult(ctx, tx, org, id, m, res.Assignments, s.allConflicts(ctx, m, res.Assignments, res.Conflicts), &res.KPI); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sched_plans SET rule = $3, direction = $4, horizon_from = $5, horizon_to = $6
		WHERE id = $1 AND org_id = $2`, id, org, string(m.Problem.Rule), string(m.Problem.Direction), m.Problem.Now, m.To); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.View(ctx, org, id, now)
}

func (s *Store) saveResult(ctx context.Context, tx *sql.Tx, org int, id int64, m *Model, asg []Assignment, conf []Conflict, kpi *KPI) error {
	if err := s.writeOps(ctx, tx, org, id, m, asg); err != nil {
		return err
	}
	kj, _ := json.Marshal(kpi)
	cj, _ := json.Marshal(conf)
	_, err := tx.ExecContext(ctx, `UPDATE sched_plans SET kpi = $3, conflicts = $4, updated_at = NOW() WHERE id = $1 AND org_id = $2`,
		id, org, kj, cj)
	return err
}

// OpView is an operation in a plan's view: what the MES knows of it and
// where the plan puts it.
type OpView struct {
	OpInfo
	Placed     bool       `json:"placed"`
	Resource   int        `json:"resource,omitempty"`
	Start      *time.Time `json:"start,omitempty"`
	End        *time.Time `json:"end,omitempty"`
	PlanSetupS float64    `json:"plan_setup_s"`
	PlanRunS   float64    `json:"plan_run_s"`
	Pinned     bool       `json:"pinned"`
	Locked     bool       `json:"locked"`
	Late       bool       `json:"late"`
	Reason     string     `json:"unscheduled_reason,omitempty"`
}

// PlanView is everything the Gantt needs of a plan.
type PlanView struct {
	Plan      PlanRow        `json:"plan"`
	Now       time.Time      `json:"now"`
	From      time.Time      `json:"from"`
	To        time.Time      `json:"to"`
	Resources []ResourceInfo `json:"resources"`
	Orders    []OrderInfo    `json:"orders"`
	Ops       []OpView       `json:"ops"`
	Conflicts []Conflict     `json:"conflicts"`
	KPI       KPI            `json:"kpi"`
	Settings  Settings       `json:"settings"`
}

// loaded is a stored plan rebuilt on the live problem.
type loaded struct {
	row   PlanRow
	model *Model
	plan  *Plan
	asg   []Assignment // as stored
	done  map[string]bool
}

func (s *Store) load(ctx context.Context, org int, id int64, now time.Time) (*loaded, error) {
	row, err := s.planRow(ctx, s.DB, org, id, false)
	if err != nil {
		return nil, err
	}
	asg, err := s.assignments(ctx, org, id)
	if err != nil {
		return nil, err
	}
	m, err := s.Build(ctx, org, BuildOptions{Now: now, Rule: row.Rule, Direction: row.Direction})
	if err != nil {
		return nil, err
	}
	// The machines of the stored plan stay on the Gantt even when nothing
	// open is planned on them any more.
	l := &loaded{row: row, model: m, asg: asg, done: map[string]bool{}}
	byKey := map[string]*Op{}
	for i := range m.Problem.Ops {
		byKey[m.Problem.Ops[i].Key] = &m.Problem.Ops[i]
	}
	var live []Assignment
	for _, a := range asg {
		op := byKey[a.Key]
		if op == nil {
			continue
		}
		if op.Done {
			l.done[a.Key] = true
			continue
		}
		// As stored: the plan's own pins and locks (a running operation
		// keeps its place in the view of the plan).
		op.Pinned = a.Pinned
		live = append(live, a)
	}
	l.plan = NewPlan(m.Problem, live)
	return l, nil
}

// View is a plan with its operations, machines, orders, conflicts and
// KPIs, the operations' live state from the MES.
//
//nolint:gocyclo // the view assembled field by field
func (s *Store) View(ctx context.Context, org int, id int64, now time.Time) (*PlanView, error) {
	if now.IsZero() {
		now = time.Now()
	}
	l, err := s.load(ctx, org, id, now)
	if err != nil {
		return nil, err
	}
	m := l.model
	v := &PlanView{Plan: l.row, Now: m.Problem.Now, Resources: m.Resources, Settings: m.Settings}
	if v.Resources == nil {
		v.Resources = []ResourceInfo{}
	}
	conf := l.plan.Conflicts()
	if l.row.Status == StatusDraft || l.row.Status == StatusPublished {
		conf = s.allConflicts(ctx, m, l.plan.Assignments(), conf)
	}
	v.Conflicts = conf
	v.KPI = l.plan.KPI()
	lateOrder := map[int64]bool{}
	for _, o := range v.KPI.OrdersDetail {
		if o.Late {
			lateOrder[o.OrderID] = true
		}
	}
	placed := map[string]Assignment{}
	for _, a := range l.asg {
		placed[a.Key] = a
	}
	from, to := m.Problem.Now.Add(-12*time.Hour), m.Problem.Now.Add(7*24*time.Hour)
	keys := make([]string, 0, len(m.Ops))
	for k := range m.Ops {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	unsched := map[string]string{}
	for _, c := range conf {
		if c.Kind == "unscheduled" && len(c.Keys) > 0 {
			unsched[c.Keys[0]] = "unscheduled"
		}
	}
	for _, k := range keys {
		oi := m.Ops[k]
		ov := OpView{OpInfo: *oi}
		if a, ok := placed[k]; ok {
			st, en := a.Start, a.End
			ov.Placed, ov.Resource, ov.Start, ov.End = true, a.Resource, &st, &en
			ov.PlanSetupS, ov.PlanRunS, ov.Pinned, ov.Locked = a.SetupS, a.RunS, a.Pinned, a.Locked
			ov.Late = lateOrder[oi.OrderID]
			if st.Before(from) {
				from = st
			}
			if en.After(to) {
				to = en
			}
		} else if oi.Status != "completed" {
			ov.Reason = unsched[k]
		}
		v.Ops = append(v.Ops, ov)
	}
	if v.Ops == nil {
		v.Ops = []OpView{}
	}
	ids := make([]int64, 0, len(m.Orders))
	for id := range m.Orders {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(a, b int) bool { return m.Orders[ids[a]].Code < m.Orders[ids[b]].Code })
	for _, id := range ids {
		v.Orders = append(v.Orders, *m.Orders[id])
	}
	if v.Orders == nil {
		v.Orders = []OrderInfo{}
	}
	v.From, v.To = from, to.Add(24*time.Hour)
	return v, nil
}

// MoveInput moves an operation in a draft.
type MoveInput struct {
	Move
	DryRun bool `json:"dry_run"`
}

// MoveOp validates a move and, unless dry, makes it: the operation is
// pinned there. A move with errors is refused (ConflictError).
func (s *Store) MoveOp(ctx context.Context, org int, id int64, in MoveInput, now time.Time) (MoveResult, error) {
	if now.IsZero() {
		now = time.Now()
	}
	in.Start = in.Start.UTC().Truncate(time.Second)
	row, err := s.planRow(ctx, s.DB, org, id, false)
	if err != nil {
		return MoveResult{}, err
	}
	if row.Status != StatusDraft && !in.DryRun {
		return MoveResult{}, &ConflictError{Msg: "only a draft can be changed: replan the published plan to change it"}
	}
	l, err := s.load(ctx, org, id, now)
	if err != nil {
		return MoveResult{}, err
	}
	if in.DryRun {
		return l.plan.Validate(in.Move), nil
	}
	v := l.plan.Apply(in.Move)
	if !v.OK {
		return v, &ConflictError{Msg: "the move conflicts with the plan", Conflicts: v.Conflicts}
	}
	if err := s.persist(ctx, org, id, l); err != nil {
		return v, err
	}
	return v, nil
}

// persist stores a loaded plan's assignments again (after a move or a pin).
func (s *Store) persist(ctx context.Context, org int, id int64, l *loaded) error {
	asg := l.plan.Assignments()
	// The completed operations stay as they were stored.
	for _, a := range l.asg {
		if l.done[a.Key] {
			asg = append(asg, a)
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := s.planRow(ctx, tx, org, id, true); err != nil {
		return err
	}
	conf := s.allConflicts(ctx, l.model, asg, l.plan.Conflicts())
	kpi := l.plan.KPI()
	if err := s.saveResult(ctx, tx, org, id, l.model, asg, conf, &kpi); err != nil {
		return err
	}
	return tx.Commit()
}

// Pin pins or unpins an operation of a draft.
func (s *Store) Pin(ctx context.Context, org int, id int64, key string, pinned bool, now time.Time) error {
	row, err := s.planRow(ctx, s.DB, org, id, false)
	if err != nil {
		return err
	}
	if row.Status != StatusDraft {
		return &ConflictError{Msg: "only a draft can be changed"}
	}
	l, err := s.load(ctx, org, id, now)
	if err != nil {
		return err
	}
	if !l.plan.SetPinned(key, pinned) {
		return ErrNotFound
	}
	return s.persist(ctx, org, id, l)
}

// Rename changes a plan's name and notes.
func (s *Store) Rename(ctx context.Context, org int, id int64, name, notes *string) error {
	if name != nil {
		*name = strings.TrimSpace(*name)
		if *name == "" || len(*name) > 120 {
			return invalid("name must be 1 to 120 characters")
		}
	}
	if notes != nil && len(*notes) > 2000 {
		return invalid("notes too long")
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE sched_plans SET name = COALESCE($3, name), notes = COALESCE($4, notes), updated_at = NOW()
		WHERE id = $1 AND org_id = $2`, id, org, name, notes)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete removes a draft or an archived plan (never the published one).
func (s *Store) Delete(ctx context.Context, org int, id int64) error {
	row, err := s.planRow(ctx, s.DB, org, id, false)
	if err != nil {
		return err
	}
	if row.Status == StatusPublished {
		return &ConflictError{Msg: "the published plan cannot be deleted: publish another one first"}
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM sched_plans WHERE id = $1 AND org_id = $2`, id, org)
	return err
}

// Publish makes a draft the plan: the one published before is archived,
// the operations and orders get their planned start and end (and an
// operation not yet started the machine the plan chose), the due date the
// ERP gave an order is kept as its due date. A plan with errors is refused.
func (s *Store) Publish(ctx context.Context, org int, id int64, by string, now time.Time) (*PlanRow, error) {
	if now.IsZero() {
		now = time.Now()
	}
	l, err := s.load(ctx, org, id, now)
	if err != nil {
		return nil, err
	}
	if l.row.Status != StatusDraft {
		return nil, &ConflictError{Msg: "only a draft can be published"}
	}
	conf := l.plan.Conflicts()
	if HasErrors(conf) {
		var errs []Conflict
		for _, c := range conf {
			if c.Severity == SevError {
				errs = append(errs, c)
			}
		}
		return nil, &ConflictError{Msg: "the plan has conflicts: solve them before publishing", Conflicts: errs}
	}
	// A draft made a while ago may plan work in what is now the past.
	tol := time.Duration(l.model.Settings.LateToleranceMin) * time.Minute
	var stale []Conflict
	for _, a := range l.plan.Assignments() {
		if !a.Locked && a.Start.Before(l.model.Problem.Now.Add(-tol)) {
			stale = append(stale, Conflict{Kind: "behind", Severity: SevError, Keys: []string{a.Key}, Resource: a.Resource,
				Minutes: mins(l.model.Problem.Now.Sub(a.Start)), Message: fmt.Sprintf("%s is planned in the past: schedule the draft again", a.Key)})
		}
	}
	if len(stale) > 0 {
		return nil, &ConflictError{Msg: "the draft is out of date: schedule it again before publishing", Conflicts: stale}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = s.planRow(ctx, tx, org, id, true); err != nil {
		return nil, err
	}
	var last int64 // the plan it takes the place of
	if err = tx.QueryRowContext(ctx, `UPDATE sched_plans SET status = 'archived', updated_at = NOW()
		WHERE org_id = $1 AND status = 'published' RETURNING id`, org).Scan(&last); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	// The orders of both before their operations, as whatever counts or
	// changes them does.
	if _, err = tx.ExecContext(ctx, `SELECT id FROM production_orders WHERE org_id = $1
		AND id IN (SELECT order_id FROM sched_plan_ops WHERE plan_id IN ($2, $3)) ORDER BY id FOR UPDATE`, org, id, last); err != nil {
		return nil, err
	}
	// The ERP's due date survives the planned end the plan writes.
	// (only an order no plan was published with before: after that its
	// planned end is the plan's own).
	if _, err = tx.ExecContext(ctx, `UPDATE production_orders o SET due_at = o.planned_end
		WHERE o.org_id = $1 AND o.due_at IS NULL AND o.planned_end IS NOT NULL
		  AND o.id IN (SELECT order_id FROM sched_plan_ops WHERE plan_id = $2)
		  AND NOT EXISTS (SELECT 1 FROM sched_plan_ops p JOIN sched_plans s ON s.id = p.plan_id AND s.status <> 'draft'
		      WHERE p.order_id = o.id AND p.plan_id <> $2)`, org, id); err != nil {
		return nil, err
	}
	if err = leavePlan(ctx, tx, last, id); err != nil {
		return nil, err
	}
	if err = moveToPlan(ctx, tx, org, id); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE production_order_operations op SET planned_start = p.start_at, planned_end = p.end_at, updated_at = NOW()
		FROM sched_plan_ops p WHERE p.plan_id = $1 AND p.operation_id = op.id AND op.org_id = $2`, id, org); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE production_orders o SET planned_start = x.s, planned_end = x.e, updated_at = NOW()
		FROM (SELECT order_id, MIN(start_at) AS s, MAX(end_at) AS e FROM sched_plan_ops WHERE plan_id = $1 GROUP BY order_id) x
		WHERE x.order_id = o.id AND o.org_id = $2`, id, org); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE sched_plans SET status = 'published', published_at = NOW(), published_by = $3, updated_at = NOW()
		WHERE id = $1 AND org_id = $2`, id, org, by); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if s.Published != nil {
		s.Published(org, id)
	}
	row, err := s.planRow(ctx, s.DB, org, id, false)
	return &row, err
}

// leavePlan takes the dates a plan gave from what did not start and has no
// place in the next one.
func leavePlan(ctx context.Context, tx *sql.Tx, last, next int64) error {
	for _, q := range []string{
		`UPDATE production_order_operations op SET planned_start = NULL, planned_end = NULL, updated_at = NOW()
			WHERE op.status IN ('pending','ready') AND op.id IN (SELECT operation_id FROM sched_plan_ops WHERE plan_id = $1)
			AND NOT EXISTS (SELECT 1 FROM sched_plan_ops p WHERE p.plan_id = $2 AND p.operation_id = op.id)`,
		`UPDATE production_orders o SET planned_start = NULL, planned_end = NULL, updated_at = NOW()
			WHERE o.status IN ('planned','released') AND o.id IN (SELECT order_id FROM sched_plan_ops WHERE plan_id = $1)
			AND NOT EXISTS (SELECT 1 FROM sched_plan_ops p WHERE p.plan_id = $2 AND p.order_id = o.id)`,
	} {
		if _, err := tx.ExecContext(ctx, q, last, next); err != nil {
			return err
		}
	}
	return nil
}

// moveToPlan puts the operations not yet started on the machines the plan
// chose. The machine one leaves becomes an alternative of it (the next plan
// may bring it back), and it counts with those of the machine it goes to.
func moveToPlan(ctx context.Context, tx *sql.Tx, org int, plan int64) error {
	if _, err := tx.ExecContext(ctx, `UPDATE production_order_operations op SET alt_asset_ids =
			CASE WHEN op.asset_id IS NULL THEN array_remove(op.alt_asset_ids, p.asset_id)
			ELSE array_append(array_remove(array_remove(op.alt_asset_ids, p.asset_id), op.asset_id), op.asset_id) END
		FROM sched_plan_ops p WHERE p.plan_id = $1 AND p.operation_id = op.id AND op.org_id = $2
		  AND op.status IN ('pending','ready') AND op.asset_id IS DISTINCT FROM p.asset_id`, plan, org); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT op.id, p.asset_id FROM sched_plan_ops p JOIN production_order_operations op ON op.id = p.operation_id
		WHERE p.plan_id = $1 AND op.org_id = $2 AND op.status IN ('pending','ready')`, plan, org)
	if err != nil {
		return err
	}
	to := map[int64]int{}
	for rows.Next() {
		var op int64
		var asset int
		if err = rows.Scan(&op, &asset); err != nil {
			_ = rows.Close()
			return err
		}
		to[op] = asset
	}
	if err = rows.Err(); err != nil || len(to) == 0 {
		return err
	}
	return mes.MoveOperations(ctx, tx, org, to)
}

// Comparison is two plans side by side.
type Comparison struct {
	A      PlanRow        `json:"a"`
	B      PlanRow        `json:"b"`
	Orders []OrderCompare `json:"orders"`
}

// OrderCompare is an order's end in two plans.
type OrderCompare struct {
	OrderID int64      `json:"order_id"`
	Code    string     `json:"code"`
	Due     *time.Time `json:"due_at,omitempty"`
	EndA    *time.Time `json:"end_a,omitempty"`
	EndB    *time.Time `json:"end_b,omitempty"`
	LateA   bool       `json:"late_a"`
	LateB   bool       `json:"late_b"`
	DeltaH  float64    `json:"delta_h"` // B − A: negative, B ends it sooner
}

// Compare puts two plans side by side ("what if").
func (s *Store) Compare(ctx context.Context, org int, a, b int64) (*Comparison, error) {
	pa, err := s.planRow(ctx, s.DB, org, a, false)
	if err != nil {
		return nil, err
	}
	pb, err := s.planRow(ctx, s.DB, org, b, false)
	if err != nil {
		return nil, err
	}
	c := &Comparison{A: pa, B: pb, Orders: []OrderCompare{}}
	idx := map[int64]*OrderCompare{}
	var ids []int64
	get := func(o OrderKPI) *OrderCompare {
		x := idx[o.OrderID]
		if x == nil {
			x = &OrderCompare{OrderID: o.OrderID, Code: o.Code, Due: o.Due}
			idx[o.OrderID] = x
			ids = append(ids, o.OrderID)
		}
		return x
	}
	for _, o := range pa.KPI.OrdersDetail {
		x := get(o)
		x.EndA, x.LateA = o.End, o.Late
	}
	for _, o := range pb.KPI.OrdersDetail {
		x := get(o)
		x.EndB, x.LateB = o.End, o.Late
	}
	sort.Slice(ids, func(i, j int) bool { return idx[ids[i]].Code < idx[ids[j]].Code })
	for _, id := range ids {
		x := idx[id]
		if x.EndA != nil && x.EndB != nil {
			x.DeltaH = round2(x.EndB.Sub(*x.EndA).Hours())
		}
		c.Orders = append(c.Orders, *x)
	}
	c.A.KPI.OrdersDetail, c.B.KPI.OrdersDetail = nil, nil
	return c, nil
}

// Health is how the published plan stands against what the plant does.
type Health struct {
	PlanID      int64      `json:"plan_id"`
	Name        string     `json:"name,omitempty"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	Feasible    bool       `json:"feasible"`
	Issues      []Conflict `json:"issues"`
	CheckedAt   time.Time  `json:"checked_at"`
	Running     int        `json:"running"`
	Completed   int        `json:"completed"`
	Behind      int        `json:"behind"`
	NewWork     int        `json:"new_work"`
}

// Status checks the published plan against the MES now: operations
// started elsewhere, running longer than planned, not started when they
// should have, machines stopped, work that is not in the plan. A plan that
// can no longer be kept (an operation's start missed, an overrun into the
// next one) is not feasible: replan from now.
//
//nolint:gocyclo // one check per issue of the published plan
func (s *Store) Status(ctx context.Context, org int, now time.Time) (*Health, error) {
	if now.IsZero() {
		now = time.Now()
	}
	h := &Health{Feasible: true, Issues: []Conflict{}, CheckedAt: now.UTC()}
	id := s.PublishedID(ctx, org)
	if id == 0 {
		return h, nil
	}
	row, err := s.planRow(ctx, s.DB, org, id, false)
	if err != nil {
		return nil, err
	}
	h.PlanID, h.Name, h.PublishedAt = id, row.Name, row.PublishedAt
	asg, err := s.assignments(ctx, org, id)
	if err != nil {
		return nil, err
	}
	m, err := s.Build(ctx, org, BuildOptions{Now: now, Rule: row.Rule, Direction: row.Direction})
	if err != nil {
		return nil, err
	}
	tol := time.Duration(m.Settings.LateToleranceMin) * time.Minute
	byKey := map[string]*Op{}
	for i := range m.Problem.Ops {
		byKey[m.Problem.Ops[i].Key] = &m.Problem.Ops[i]
	}
	res := map[int]*Resource{}
	for i := range m.Problem.Resources {
		res[m.Problem.Resources[i].ID] = &m.Problem.Resources[i]
	}
	in := map[string]bool{}
	var live []Assignment
	for _, a := range asg {
		in[a.Key] = true
		op := byKey[a.Key]
		if op == nil {
			continue
		}
		oi := m.Ops[a.Key]
		switch {
		case op.Done:
			h.Completed++
			continue
		case op.Locked:
			h.Running++
			r := res[op.Fixed.Resource]
			if op.Fixed.Resource != a.Resource {
				h.Issues = append(h.Issues, Conflict{Kind: "deviation", Severity: SevWarning, Keys: []string{a.Key}, OrderID: op.JobID,
					Resource: op.Fixed.Resource, Message: fmt.Sprintf("%s runs on another machine than planned", a.Key)})
			}
			// Its end from the work left, as the scheduler would see it.
			from := op.Fixed.Start
			if from.Before(m.Problem.Now) {
				from = m.Problem.Now
			}
			end := from
			if r != nil {
				w := op.RunS / r.Efficiency
				if _, e, ok := r.Calendar.AddWork(from, w); ok {
					end = e
				} else {
					end = from.Add(time.Duration(w * float64(time.Second)))
				}
			}
			// Within the tolerance it keeps its planned end: without
			// counters the work left does not shrink as it runs.
			if end.After(a.End.Add(tol)) {
				h.Issues = append(h.Issues, Conflict{Kind: "overrun", Severity: SevWarning, Keys: []string{a.Key}, OrderID: op.JobID,
					Resource: op.Fixed.Resource, Minutes: mins(end.Sub(a.End)),
					Message: fmt.Sprintf("%s will end later than planned", a.Key)})
				a.End = end
			}
			a.Resource, a.Start, a.Locked = op.Fixed.Resource, op.Fixed.Start, true
		default:
			if a.Start.Before(m.Problem.Now.Add(-tol)) {
				h.Behind++
				h.Issues = append(h.Issues, Conflict{Kind: "behind", Severity: SevError, Keys: []string{a.Key}, OrderID: op.JobID,
					Resource: a.Resource, Minutes: mins(m.Problem.Now.Sub(a.Start)),
					Message: fmt.Sprintf("%s should have started (%s)", a.Key, oi.Name)})
			}
		}
		live = append(live, a)
	}
	// What runs now off the plan (started on a machine where the plan has
	// something else) still holds the machine.
	for i := range m.Problem.Ops {
		op := &m.Problem.Ops[i]
		if op.Done {
			continue
		}
		if !in[op.Key] {
			h.NewWork++
		}
	}
	if h.NewWork > 0 {
		h.Issues = append(h.Issues, Conflict{Kind: "new_work", Severity: SevWarning, Minutes: float64(h.NewWork),
			Message: fmt.Sprintf("%d operations are not in the published plan", h.NewWork)})
	}
	for i := range m.Resources {
		r := &m.Resources[i]
		if r.Stopped == nil {
			continue
		}
		for _, a := range live {
			if a.Resource == r.ID && a.End.After(m.Problem.Now) && a.Start.Before(m.Problem.Now.Add(4*time.Hour)) {
				h.Issues = append(h.Issues, Conflict{Kind: "downtime", Severity: SevWarning, Resource: r.ID, Keys: []string{a.Key},
					Message: fmt.Sprintf("%s is stopped: %s is planned on it", r.Name, a.Key)})
				break
			}
		}
	}
	pl := NewPlan(m.Problem, live)
	for _, c := range pl.Conflicts() {
		if c.Kind == "capacity" || c.Kind == "precedence" {
			h.Issues = append(h.Issues, c)
		}
	}
	h.Feasible = !HasErrors(h.Issues)
	return h, nil
}

// QueueItem is an operation planned on a machine.
type QueueItem struct {
	Key       string    `json:"key"`
	OrderID   int64     `json:"order_id"`
	OrderCode string    `json:"order_code"`
	Item      string    `json:"item"`
	Name      string    `json:"name"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Status    string    `json:"status"`
	Quantity  float64   `json:"quantity"`
	Good      float64   `json:"good"`
}

// Queue is what the published plan has on a machine from now on: what
// the operator panel shows next.
func (s *Store) Queue(ctx context.Context, org, asset int, now time.Time, limit int) ([]QueueItem, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT p.op_key, p.order_id, o.code, o.item, COALESCE(op.name, o.item), p.start_at, p.end_at,
		       COALESCE(op.status, o.status), COALESCE(NULLIF(op.quantity, 0), o.quantity), COALESCE(op.good_qty, o.good_qty)
		FROM sched_plan_ops p
		JOIN sched_plans pl ON pl.id = p.plan_id AND pl.status = 'published'
		JOIN production_orders o ON o.id = p.order_id
		LEFT JOIN production_order_operations op ON op.id = p.operation_id
		WHERE p.org_id = $1 AND p.asset_id = $2 AND p.end_at > $3
		  AND COALESCE(op.status, o.status) NOT IN ('completed','closed') AND o.status <> 'cancelled'
		ORDER BY p.start_at, p.op_key LIMIT $4`, org, asset, now, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []QueueItem{}
	for rows.Next() {
		var q QueueItem
		if err := rows.Scan(&q.Key, &q.OrderID, &q.OrderCode, &q.Item, &q.Name, &q.Start, &q.End, &q.Status, &q.Quantity, &q.Good); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// PlannedOperations are the planned start and end of the operations of
// the published plan (for the namespace's …/_order).
func (s *Store) PlannedOperations(ctx context.Context) (map[int64][2]time.Time, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT p.operation_id, p.start_at, p.end_at FROM sched_plan_ops p
		JOIN sched_plans pl ON pl.id = p.plan_id AND pl.status = 'published' WHERE p.operation_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64][2]time.Time{}
	for rows.Next() {
		var id int64
		var a, b time.Time
		if rows.Scan(&id, &a, &b) == nil {
			out[id] = [2]time.Time{a, b}
		}
	}
	return out, rows.Err()
}
