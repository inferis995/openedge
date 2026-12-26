package cmms

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Maintenance plans: a work order every so many days (calendar), or every
// so many run hours or cycles counted by the asset's tags (condition based:
// a run hours counter is often a calculated tag integrating the running
// state). A plan never piles up: while its work order is open it makes no
// other; completing it restarts the count.

// Plan kinds.
const (
	PlanCalendar = "calendar"
	PlanRunHours = "run_hours"
	PlanCycles   = "cycles"
)

// Plan is a maintenance plan.
type Plan struct {
	ID            int        `json:"id"`
	AssetID       int        `json:"asset_id"`
	Asset         string     `json:"asset"`
	Title         string     `json:"title"`
	Kind          string     `json:"kind"`
	IntervalDays  *int       `json:"interval_days"`
	IntervalValue *float64   `json:"interval_value"`
	LastDoneAt    *time.Time `json:"last_done_at"`
	LastValue     *float64   `json:"last_value"`
	Priority      string     `json:"priority"`
	Checklist     []string   `json:"checklist"`
	Enabled       bool       `json:"enabled"`
	CreatedAt     time.Time  `json:"created_at"`
	// Due says the plan calls for its work order now; DueAt (calendar) and
	// Remaining (hours or cycles) say how far it is.
	Due       bool       `json:"due"`
	DueAt     *time.Time `json:"due_at,omitempty"`
	Reading   *float64   `json:"reading,omitempty"`
	Remaining *float64   `json:"remaining,omitempty"`
	OpenWO    *int64     `json:"open_work_order,omitempty"`
	orgID     int
	tagID     *int
}

const planCols = `p.id, p.org_id, p.asset_id, a.name, p.title, p.kind, p.interval_days, p.interval_value, p.last_done_at, p.last_value,
	p.priority, p.checklist, p.enabled, p.created_at,
	CASE p.kind WHEN 'run_hours' THEN a.run_hours_tag_id WHEN 'cycles' THEN a.cycles_tag_id END,
	(SELECT w.id FROM cmms_work_orders w WHERE w.plan_id = p.id AND w.status IN ('open','assigned','in_progress','on_hold') ORDER BY w.id LIMIT 1)`

func scanPlan(sc interface{ Scan(...interface{}) error }) (Plan, error) {
	var p Plan
	var days, tag, open sql.NullInt64
	var val, last sql.NullFloat64
	var done sql.NullTime
	var checklist []byte
	err := sc.Scan(&p.ID, &p.orgID, &p.AssetID, &p.Asset, &p.Title, &p.Kind, &days, &val, &done, &last, &p.Priority, &checklist,
		&p.Enabled, &p.CreatedAt, &tag, &open)
	p.IntervalDays, p.tagID, p.OpenWO = intPtr(days), intPtr(tag), int64Ptr(open)
	if val.Valid {
		p.IntervalValue = &val.Float64
	}
	if last.Valid {
		p.LastValue = &last.Float64
	}
	p.LastDoneAt = timePtr(done)
	_ = json.Unmarshal(checklist, &p.Checklist)
	if p.Checklist == nil {
		p.Checklist = []string{}
	}
	return p, err
}

// Evaluate fills Due, DueAt, Reading and Remaining at now, reading the
// counter through current.
func (p *Plan) Evaluate(now time.Time, current func(int) (float64, bool)) {
	p.Due = false
	switch p.Kind {
	case PlanCalendar:
		if p.IntervalDays == nil {
			return
		}
		base := p.CreatedAt
		if p.LastDoneAt != nil {
			base = *p.LastDoneAt
		}
		due := base.AddDate(0, 0, *p.IntervalDays)
		p.DueAt = &due
		p.Due = !now.Before(due)
	default:
		if p.tagID == nil || p.IntervalValue == nil || current == nil {
			return
		}
		v, ok := current(*p.tagID)
		if !ok {
			return
		}
		p.Reading = &v
		if p.LastValue == nil {
			// The count starts at the first reading.
			return
		}
		used := v - *p.LastValue
		if used < 0 {
			// The counter was reset: count from zero.
			used = v
		}
		rem := math.Round((*p.IntervalValue-used)*1000) / 1000
		p.Remaining = &rem
		p.Due = rem <= 0
	}
}

// ListPlans lists the plans with where each stands.
func (st *Store) ListPlans(ctx context.Context, org int) ([]Plan, error) {
	return st.plans(ctx, `WHERE p.org_id = $1`, org)
}

func (st *Store) plans(ctx context.Context, where string, args ...interface{}) ([]Plan, error) {
	rows, err := st.DB.QueryContext(ctx, `SELECT `+planCols+` FROM cmms_plans p JOIN cmms_assets a ON a.id = p.asset_id `+where+` ORDER BY p.id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Plan{}
	now := time.Now()
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		p.Evaluate(now, st.Current)
		out = append(out, p)
	}
	return out, rows.Err()
}

// planReading is the current reading of a plan's counter.
func (st *Store) planReading(ctx context.Context, org, planID int) (float64, bool) {
	list, err := st.plans(ctx, `WHERE p.org_id = $1 AND p.id = $2`, org, planID)
	if err != nil || len(list) == 0 || list[0].Reading == nil {
		return 0, false
	}
	return *list[0].Reading, true
}

// validate checks a plan alone (its asset is the store's).
func (p *Plan) validate() error {
	p.Title = strings.TrimSpace(p.Title)
	if p.Title == "" || len(p.Title) > 200 {
		return invalid("a plan needs a title of 1 to 200 characters")
	}
	switch p.Kind {
	case PlanCalendar:
		if p.IntervalDays == nil || *p.IntervalDays < 1 || *p.IntervalDays > 3660 {
			return invalid("a calendar plan needs interval_days (1 to 3660)")
		}
		p.IntervalValue = nil
	case PlanRunHours, PlanCycles:
		if p.IntervalValue == nil || *p.IntervalValue <= 0 || math.IsNaN(*p.IntervalValue) {
			return invalid("a %s plan needs interval_value greater than zero", p.Kind)
		}
		p.IntervalDays = nil
	default:
		return invalid("kind is calendar, run_hours or cycles")
	}
	if p.Priority == "" {
		p.Priority = "medium"
	}
	if !ValidPriority(p.Priority) {
		return invalid("priority is low, medium, high or urgent")
	}
	if len(p.Checklist) > 100 {
		return invalid("at most 100 checklist steps")
	}
	return nil
}

// SavePlan creates (id 0) or replaces a plan.
func (st *Store) SavePlan(ctx context.Context, org, id int, p *Plan) (*Plan, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	a, err := st.GetAsset(ctx, org, p.AssetID)
	if err != nil {
		return nil, invalid("asset %d is not one of this organization's", p.AssetID)
	}
	if p.Kind == PlanRunHours && a.RunHoursTagID == nil || p.Kind == PlanCycles && a.CyclesTagID == nil {
		return nil, invalid("the asset has no %s tag", strings.ReplaceAll(p.Kind, "_", " "))
	}
	checklist, _ := json.Marshal(p.Checklist)
	if id == 0 {
		err = st.DB.QueryRowContext(ctx, `INSERT INTO cmms_plans (org_id, asset_id, title, kind, interval_days, interval_value, priority, checklist, enabled)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`, org, p.AssetID, p.Title, p.Kind, p.IntervalDays, p.IntervalValue,
			p.Priority, checklist, p.Enabled).Scan(&id)
	} else {
		var res sql.Result
		res, err = st.DB.ExecContext(ctx, `UPDATE cmms_plans SET asset_id = $3, title = $4, kind = $5, interval_days = $6, interval_value = $7,
			priority = $8, checklist = $9, enabled = $10 WHERE id = $1 AND org_id = $2`, id, org, p.AssetID, p.Title, p.Kind, p.IntervalDays,
			p.IntervalValue, p.Priority, checklist, p.Enabled)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, ErrNotFound
			}
		}
	}
	if err != nil {
		return nil, err
	}
	list, err := st.plans(ctx, `WHERE p.org_id = $1 AND p.id = $2`, org, id)
	if err != nil || len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

// DeletePlan deletes a plan (its work orders stay).
func (st *Store) DeletePlan(ctx context.Context, org, id int) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM cmms_plans WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RunPlans makes the work orders of the plans due, for every organization
// not in skip (those that switched the module off). It answers the work
// orders made.
func (st *Store) RunPlans(ctx context.Context, skip map[int]bool, now time.Time) ([]WorkOrder, error) {
	list, err := st.plans(ctx, `WHERE p.enabled`)
	if err != nil {
		return nil, err
	}
	var made []WorkOrder
	for i := range list {
		p := &list[i]
		if skip[p.orgID] {
			continue
		}
		p.Evaluate(now, st.Current)
		if p.Kind != PlanCalendar && p.LastValue == nil && p.Reading != nil {
			// The first reading starts the count.
			_, _ = st.DB.ExecContext(ctx, `UPDATE cmms_plans SET last_value = $2 WHERE id = $1 AND last_value IS NULL`, p.ID, *p.Reading)
			continue
		}
		if !p.Due || p.OpenWO != nil {
			continue
		}
		source := SourceSchedule
		desc := fmt.Sprintf("Piano: %s", p.Title)
		if p.Kind != PlanCalendar {
			source = SourceCondition
			desc = fmt.Sprintf("Piano su condizione: %s (lettura %s, intervallo %s)", p.Title,
				reports.FormatNumber(*p.Reading, 1, "it"), reports.FormatNumber(*p.IntervalValue, 1, "it"))
		}
		asset, planID := p.AssetID, p.ID
		w, err := st.CreateWorkOrder(ctx, p.orgID, &WOInput{Title: p.Title, Description: desc, AssetID: &asset, Source: source,
			PlanID: &planID, Priority: p.Priority, Checklist: p.Checklist}, "plan")
		if err != nil {
			var ce *ConflictError
			if errors.As(err, &ce) {
				continue
			}
			return made, err
		}
		made = append(made, *w)
	}
	return made, nil
}

// ---- KPIs -------------------------------------------------------------------

// KPIs are the maintenance figures over a period.
type KPIs struct {
	From        time.Time     `json:"from"`
	To          time.Time     `json:"to"`
	Created     int           `json:"created"`
	Completed   int           `json:"completed"`
	Corrective  int           `json:"corrective"`
	Preventive  int           `json:"preventive"`
	LaborHours  float64       `json:"labor_hours"`
	LaborCost   float64       `json:"labor_cost"`
	PartsCost   float64       `json:"parts_cost"`
	Backlog     Backlog       `json:"backlog"`
	Reliability []Reliability `json:"reliability"`
	// PreventiveShare is the preventive work orders' share of those
	// completed (%).
	PreventiveShare float64 `json:"preventive_share"`
}

// KPIsOver works out the figures over [from, to).
func (st *Store) KPIsOver(ctx context.Context, org int, from, to time.Time) (*KPIs, error) {
	k := &KPIs{From: from, To: to, Reliability: []Reliability{}}
	if err := st.DB.QueryRowContext(ctx, `SELECT
		count(*) FILTER (WHERE created_at >= $2 AND created_at < $3),
		count(*) FILTER (WHERE completed_at >= $2 AND completed_at < $3),
		count(*) FILTER (WHERE completed_at >= $2 AND completed_at < $3 AND kind = 'corrective'),
		count(*) FILTER (WHERE completed_at >= $2 AND completed_at < $3 AND kind = 'preventive'),
		COALESCE(sum(labor_hours) FILTER (WHERE completed_at >= $2 AND completed_at < $3), 0),
		COALESCE(sum(labor_cost) FILTER (WHERE completed_at >= $2 AND completed_at < $3), 0),
		COALESCE(sum(parts_cost) FILTER (WHERE completed_at >= $2 AND completed_at < $3), 0)
		FROM cmms_work_orders WHERE org_id = $1`, org, from, to).
		Scan(&k.Created, &k.Completed, &k.Corrective, &k.Preventive, &k.LaborHours, &k.LaborCost, &k.PartsCost); err != nil {
		return nil, err
	}
	k.LaborHours, k.LaborCost, k.PartsCost = round(k.LaborHours, 2), round(k.LaborCost, 2), round(k.PartsCost, 2)
	if k.Completed > 0 {
		k.PreventiveShare = round(100*float64(k.Preventive)/float64(k.Completed), 1)
	}
	rows, err := st.DB.QueryContext(ctx, `SELECT status, priority, created_at, due_at FROM cmms_work_orders
		WHERE org_id = $1 AND status IN ('open','assigned','in_progress','on_hold')`, org)
	if err != nil {
		return nil, err
	}
	var items []BacklogItem
	for rows.Next() {
		var it BacklogItem
		var due sql.NullTime
		if err = rows.Scan(&it.Status, &it.Priority, &it.Created, &due); err != nil {
			_ = rows.Close()
			return nil, err
		}
		it.Due = timePtr(due)
		items = append(items, it)
	}
	_ = rows.Close()
	k.Backlog = BacklogOf(items, time.Now())
	rows, err = st.DB.QueryContext(ctx, `SELECT w.asset_id, a.name, w.created_at, w.started_at, w.completed_at FROM cmms_work_orders w
		JOIN cmms_assets a ON a.id = w.asset_id WHERE w.org_id = $1 AND w.kind = 'corrective' AND w.completed_at >= $2 AND w.completed_at < $3`,
		org, from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var repairs []Repair
	for rows.Next() {
		var r Repair
		var started sql.NullTime
		if err := rows.Scan(&r.AssetID, &r.Asset, &r.Opened, &started, &r.Completed); err != nil {
			return nil, err
		}
		r.Started = timePtr(started)
		repairs = append(repairs, r)
	}
	k.Reliability = ReliabilityOf(repairs, from, to)
	return k, rows.Err()
}
