package forecast

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
)

// The predictions nobody has to ask for: what other modules already know
// (a plan's interval, a stock, an order's quantity, a meter) is enough to ask
// the question for them.

// Sources of a prediction.
const (
	SourceMaintenance = "maintenance" // a plan by run hours or cycles comes due
	SourcePart        = "part"        // a spare part goes under its minimum
	SourceOrder       = "order"       // a running production order is finished
	SourceEnergy      = "energy"      // a main meter's total at the end of the month
)

// Prediction is one of them, with its answer.
type Prediction struct {
	Source  string `json:"source"`
	RefID   int64  `json:"ref_id"`
	Title   string `json:"title"`
	Subject string `json:"subject,omitempty"`
	Unit    string `json:"unit,omitempty"`
	// Facts are the numbers it came from, by source.
	Facts      map[string]any `json:"facts,omitempty"`
	Answer     Outlook        `json:"answer"`
	ComputedAt time.Time      `json:"computed_at"`
}

const (
	// perSource bounds how many plans, parts, orders and meters of an
	// organization are followed.
	perSource = 100
	// minWithdrawals of a part before its consumption means anything.
	minWithdrawals = 5
)

// source is one kind of automatic prediction.
type source struct {
	name   string
	module string
	find   func(ctx context.Context, org int) ([]Prediction, error)
}

func (a *Outlooks) sources() []source {
	return []source{
		{SourceMaintenance, modules.CMMS, a.maintenance},
		{SourcePart, modules.CMMS, a.parts},
		{SourceOrder, modules.ProductionOrders, a.orders},
		{SourceEnergy, modules.Energy, a.energy},
	}
}

// RunAutomatic works out the predictions of every organization but the ones in
// off. A source whose module an organization switched off has none.
func (a *Outlooks) RunAutomatic(ctx context.Context, off map[int]bool) error {
	orgs, err := a.organizations(ctx)
	if err != nil {
		return err
	}
	for _, s := range a.sources() {
		without := modules.OrgsWithout(ctx, a.DB, s.module)
		for _, org := range orgs {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var found []Prediction
			if !off[org] && !without[org] {
				if found, err = s.find(ctx, org); err != nil {
					logOutlooks(s.name, err)
					continue
				}
			}
			if err := a.keep(ctx, org, s.name, found); err != nil {
				logOutlooks(s.name, err)
			}
		}
	}
	return nil
}

func (a *Outlooks) organizations(ctx context.Context) ([]int, error) {
	rows, err := a.DB.QueryContext(ctx, `SELECT id FROM organizations ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// keep replaces an organization's predictions of one source.
func (a *Outlooks) keep(ctx context.Context, org int, name string, found []Prediction) error {
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	ids := make([]int64, 0, len(found))
	for i := range found {
		p := &found[i]
		// The chart is drawn for questions only: these are many and are listed.
		p.Answer.Past, p.Answer.Ahead = nil, nil
		answer, err := json.Marshal(p.Answer)
		if err != nil {
			return err
		}
		if p.Facts == nil {
			p.Facts = map[string]any{}
		}
		facts, err := json.Marshal(p.Facts)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO forecast_outlooks (org_id, source, ref_id, title, subject, unit, facts, answer, computed_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8::jsonb, $9)
			ON CONFLICT (org_id, source, ref_id) DO UPDATE SET title = EXCLUDED.title, subject = EXCLUDED.subject,
				unit = EXCLUDED.unit, facts = EXCLUDED.facts, answer = EXCLUDED.answer, computed_at = EXCLUDED.computed_at`,
			org, name, p.RefID, p.Title, p.Subject, p.Unit, string(facts), string(answer), a.now()); err != nil {
			return err
		}
		ids = append(ids, p.RefID)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM forecast_outlooks WHERE org_id = $1 AND source = $2 AND NOT (ref_id = ANY($3))`,
		org, name, pq.Array(ids)); err != nil {
		return err
	}
	return tx.Commit()
}

// Predictions are the organization's latest, less the ones whose reason is gone
// since (a plan switched off, an order closed).
func (a *Outlooks) Predictions(ctx context.Context, org int) ([]Prediction, error) {
	rows, err := a.DB.QueryContext(ctx, `
		SELECT o.source, o.ref_id, o.title, o.subject, o.unit, o.facts, o.answer, o.computed_at
		FROM forecast_outlooks o
		WHERE o.org_id = $1 AND CASE o.source
			WHEN 'maintenance' THEN EXISTS (SELECT 1 FROM cmms_plans p WHERE p.id = o.ref_id AND p.org_id = o.org_id AND p.enabled)
			WHEN 'part' THEN EXISTS (SELECT 1 FROM cmms_parts p WHERE p.id = o.ref_id AND p.org_id = o.org_id)
			WHEN 'order' THEN EXISTS (SELECT 1 FROM production_orders p WHERE p.id = o.ref_id AND p.org_id = o.org_id
			                          AND p.status IN ('running', 'paused'))
			WHEN 'energy' THEN EXISTS (SELECT 1 FROM energy_meters m WHERE m.id = o.ref_id AND m.org_id = o.org_id AND m.enabled)
			ELSE FALSE END
		ORDER BY o.source, o.ref_id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Prediction{}
	for rows.Next() {
		var p Prediction
		var facts, answer []byte
		if err := rows.Scan(&p.Source, &p.RefID, &p.Title, &p.Subject, &p.Unit, &facts, &answer, &p.ComputedAt); err != nil {
			return nil, err
		}
		if json.Unmarshal(facts, &p.Facts) != nil || json.Unmarshal(answer, &p.Answer) != nil {
			continue
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// maintenance: the plans counted in run hours or cycles, whose date depends on
// how much the machine works. One already due has its work order.
func (a *Outlooks) maintenance(ctx context.Context, org int) ([]Prediction, error) {
	rows, err := a.DB.QueryContext(ctx, `
		SELECT p.id, p.title, p.kind, c.name, p.interval_value, COALESCE(p.last_value, 0), t.id, COALESCE(t.eu_unit, ''), s.id
		FROM cmms_plans p JOIN cmms_assets c ON c.id = p.asset_id
		JOIN tags t ON t.id = CASE p.kind WHEN 'run_hours' THEN c.run_hours_tag_id WHEN 'cycles' THEN c.cycles_tag_id END
		JOIN gateways g ON g.id = t.gateway_id JOIN areas ar ON ar.id = g.area_id JOIN sites s ON s.id = ar.site_id
		WHERE p.org_id = $1 AND p.enabled AND p.interval_value > 0 AND s.org_id = $1
		ORDER BY p.id LIMIT $2`, org, perSource)
	if err != nil {
		return nil, err
	}
	type plan struct {
		p              Prediction
		tag, site      int
		interval, last float64
	}
	var plans []plan
	for rows.Next() {
		var x plan
		var kind string
		if err := rows.Scan(&x.p.RefID, &x.p.Title, &kind, &x.p.Subject, &x.interval, &x.last, &x.tag, &x.p.Unit, &x.site); err != nil {
			_ = rows.Close()
			return nil, err
		}
		x.p.Source = SourceMaintenance
		if x.p.Unit == "" && kind == "run_hours" {
			x.p.Unit = "h"
		}
		x.p.Facts = map[string]any{"kind": kind, "interval": x.interval, "last": x.last}
		plans = append(plans, x)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	zones := orgzone.Load(ctx, a.DB, org)
	var out []Prediction
	for i := range plans {
		x := &plans[i]
		h, err := a.hours(ctx, x.tag, a.now().AddDate(0, 0, -MaxOutlookDays), zones.Location(x.site, time.Local))
		if err != nil {
			return nil, err
		}
		h.Counter = true
		x.p.Answer = h.Reach(ReachQuery{Target: x.last + x.interval, Direction: Up})
		if s := x.p.Answer.State; s == OutlookReached || s == OutlookLearning || s == OutlookNotExpected {
			continue // it has its work order, or there is no date to give
		}
		if c := x.p.Answer.Current; c != nil {
			x.p.Facts["remaining"] = x.last + x.interval - *c
		}
		out = append(out, x.p)
	}
	return out, nil
}

// parts: when what the work orders take brings a spare part to its minimum.
func (a *Outlooks) parts(ctx context.Context, org int) ([]Prediction, error) {
	now := a.now()
	loc := orgzone.Load(ctx, a.DB, org).Location(0, time.Local)
	lt := now.In(loc)
	today := time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, loc)
	rows, err := a.DB.QueryContext(ctx, `
		SELECT p.id, p.name, p.code, p.unit, p.stock, p.min_stock, w.at, w.qty
		FROM cmms_parts p JOIN cmms_wo_parts w ON w.part_id = p.id
		WHERE p.org_id = $1 AND p.stock > p.min_stock AND w.at > $2 AND w.at <= $3
		ORDER BY p.id, w.at`, org, today.AddDate(0, 0, -MaxLookAheadDays), now)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	type part struct {
		p          Prediction
		stock, low float64
		times      int
		d          Days
	}
	var parts []*part
	for rows.Next() {
		var (
			x         part
			code      string
			at        time.Time
			qty       float64
			stock, lo float64
		)
		if err := rows.Scan(&x.p.RefID, &x.p.Title, &code, &x.p.Unit, &stock, &lo, &at, &qty); err != nil {
			return nil, err
		}
		if n := len(parts); n == 0 || parts[n-1].p.RefID != x.p.RefID {
			x.p.Source, x.p.Subject, x.stock, x.low = SourcePart, code, stock, lo
			// Every day after the first withdrawal counts, most of them empty:
			// the first one only says since when the part is used.
			first := at.In(loc)
			x.d = Days{First: time.Date(first.Year(), first.Month(), first.Day()+1, 0, 0, 0, 0, loc), Loc: loc, Now: now}
			x.d.Totals = make([]float64, max(0, int(math.Round(today.Sub(x.d.First).Hours()/hoursPerDay))))
			parts = append(parts, &x)
		}
		cur := parts[len(parts)-1]
		cur.times++
		if i := int(math.Floor(at.Sub(cur.d.First).Hours() / hoursPerDay)); i >= 0 && i < len(cur.d.Totals) {
			cur.d.Totals[i] += qty
		}
		// Today's are out of the stock already: nothing to add.
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []Prediction
	for _, x := range parts {
		if x.times < minWithdrawals || len(out) >= perSource {
			continue
		}
		o := x.d.Reach(ReachQuery{Target: x.stock - x.low})
		if o.State == OutlookNotExpected || o.State == OutlookLearning {
			continue
		}
		o.Current, o.Target, o.Direction = &x.stock, &x.low, Down
		x.p.Answer = o
		x.p.Facts = map[string]any{"stock": x.stock, "min_stock": x.low, "withdrawals": x.times}
		out = append(out, x.p)
	}
	return out, nil
}

// energy: what each main meter (one not under another) will have measured, and
// cost, by the end of the month.
func (a *Outlooks) energy(ctx context.Context, org int) ([]Prediction, error) {
	rows, err := a.DB.QueryContext(ctx, `
		SELECT m.id, m.name, s.name, s.id, m.carrier, COALESCE((SELECT e.currency FROM energy_tariffs e
			WHERE e.org_id = m.org_id AND e.carrier = m.carrier ORDER BY e.valid_from DESC NULLS LAST LIMIT 1), 'EUR')
		FROM energy_meters m JOIN sites s ON s.id = m.site_id
		WHERE m.org_id = $1 AND m.enabled AND m.parent_id IS NULL AND m.tag_id IS NOT NULL
		ORDER BY m.id LIMIT $2`, org, perSource)
	if err != nil {
		return nil, err
	}
	type meter struct {
		p        Prediction
		site     int
		currency string
	}
	var meters []meter
	for rows.Next() {
		var x meter
		var carrier string
		if err := rows.Scan(&x.p.RefID, &x.p.Title, &x.p.Subject, &x.site, &carrier, &x.currency); err != nil {
			_ = rows.Close()
			return nil, err
		}
		x.p.Source, x.p.Unit = SourceEnergy, carrierUnit(carrier)
		x.p.Facts = map[string]any{"carrier": carrier}
		meters = append(meters, x)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	zones := orgzone.Load(ctx, a.DB, org)
	var out []Prediction
	for i := range meters {
		x := &meters[i]
		loc := zones.Location(x.site, time.Local)
		month := Question{Period: PeriodMonth}
		from, to := month.window(a.now(), loc)
		for _, metric := range []string{MetricQuantity, MetricCost} {
			d, err := a.meterDays(ctx, int(x.p.RefID), metric, a.now(), loc)
			if err != nil {
				return nil, err
			}
			o := d.Total(TotalQuery{From: from, To: to})
			if metric == MetricQuantity {
				x.p.Answer = o
			} else if o.Q50 != nil && *o.Q50 > 0 {
				x.p.Facts["currency"] = x.currency
				x.p.Facts["cost"] = map[string]any{"current": o.Current, "q10": o.Q10, "q50": o.Q50, "q90": o.Q90, "previous": o.Previous}
			}
		}
		if x.p.Answer.State != OutlookLearning {
			out = append(out, x.p)
		}
	}
	return out, nil
}

// nullTime reads an optional time.
func nullTime(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}
