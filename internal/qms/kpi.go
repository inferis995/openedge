package qms

import (
	"context"
	"database/sql"
	"sort"
	"time"
)

// ParetoBar is one group of a Pareto.
type ParetoBar struct {
	Key        string  `json:"key"`
	Label      string  `json:"label"`
	Count      int     `json:"count"`
	Qty        float64 `json:"qty"`
	Cost       float64 `json:"cost"`
	Share      float64 `json:"share"`
	Cumulative float64 `json:"cumulative"`
}

// Pareto groups.
var ParetoGroups = []string{"defect", "machine", "article", "supplier", "source", "category"}

// Pareto groups the NCs opened in [from, to) and sorts them by a metric
// (count, qty or cost), with each group's share and the cumulative curve.
func (s *Store) Pareto(ctx context.Context, org int, group, metric string, from, to time.Time) ([]ParetoBar, error) {
	var q string
	// The cost of an NC: its disposition lines and its other cost.
	const cost = `(COALESCE((SELECT SUM(d.cost) FROM quality_nc_dispositions d WHERE d.nc_id = n.id), 0) + n.other_cost)`
	switch group {
	case "defect", "category":
		key, label := "c.code", "c.name"
		if group == "category" {
			key, label = "c.category", "c.category"
		}
		// A defect's quantity is its own; the NC's cost is shared among its
		// defects by quantity.
		q = `SELECT ` + key + `, MIN(` + label + `), COUNT(DISTINCT n.id), SUM(d.qty),
			SUM(` + cost + ` * CASE WHEN t.total > 0 THEN d.qty / t.total ELSE 1.0 / t.n END)
			FROM quality_nc n JOIN quality_nc_defects d ON d.nc_id = n.id JOIN quality_defect_codes c ON c.id = d.defect_id
			JOIN (SELECT nc_id, SUM(qty) total, COUNT(*) n FROM quality_nc_defects GROUP BY nc_id) t ON t.nc_id = n.id
			WHERE n.org_id = $1 AND n.created_at >= $2 AND n.created_at < $3 AND n.status <> 'cancelled' GROUP BY 1`
	case "machine":
		q = `SELECT COALESCE(n.asset_id::text, ''), COALESCE(MIN(a.name), ''), COUNT(*), SUM(n.qty_affected), SUM(` + cost + `)
			FROM quality_nc n LEFT JOIN assets a ON a.id = n.asset_id
			WHERE n.org_id = $1 AND n.created_at >= $2 AND n.created_at < $3 AND n.status <> 'cancelled' GROUP BY 1`
	case "article", "supplier", "source":
		col := map[string]string{"article": "n.article", "supplier": "n.supplier", "source": "n.source"}[group]
		q = `SELECT ` + col + `, ` + col + `, COUNT(*), SUM(n.qty_affected), SUM(` + cost + `)
			FROM quality_nc n WHERE n.org_id = $1 AND n.created_at >= $2 AND n.created_at < $3 AND n.status <> 'cancelled' GROUP BY 1`
	default:
		return nil, invalid("group_by: defect, machine, article, supplier, source or category")
	}
	if metric == "" {
		metric = "count"
	}
	if metric != "count" && metric != "qty" && metric != "cost" {
		return nil, invalid("metric: count, qty or cost")
	}
	rows, err := s.DB.QueryContext(ctx, q, org, from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ParetoBar{}
	for rows.Next() {
		var b ParetoBar
		var qty, c sql.NullFloat64
		if err := rows.Scan(&b.Key, &b.Label, &b.Count, &qty, &c); err != nil {
			return nil, err
		}
		b.Qty, b.Cost = qty.Float64, round2(c.Float64)
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ParetoOf(out, metric), nil
}

// ParetoOf sorts bars by a metric, largest first (a group without a name
// last), and works out shares and the cumulative curve.
func ParetoOf(bars []ParetoBar, metric string) []ParetoBar {
	val := func(b *ParetoBar) float64 {
		switch metric {
		case "qty":
			return b.Qty
		case "cost":
			return b.Cost
		}
		return float64(b.Count)
	}
	sort.SliceStable(bars, func(i, j int) bool {
		if (bars[i].Key == "") != (bars[j].Key == "") {
			return bars[j].Key == ""
		}
		vi, vj := val(&bars[i]), val(&bars[j])
		if vi != vj {
			return vi > vj
		}
		return bars[i].Label < bars[j].Label
	})
	var total float64
	for i := range bars {
		total += val(&bars[i])
	}
	var cum float64
	for i := range bars {
		if total > 0 {
			bars[i].Share = val(&bars[i]) / total * 100
			cum += bars[i].Share
		}
		bars[i].Cumulative = cum
	}
	return bars
}

// KPIs are the quality figures of a period.
type KPIs struct {
	From              time.Time      `json:"from"`
	To                time.Time      `json:"to"`
	Currency          string         `json:"currency"`
	Opened            int            `json:"opened"`
	Closed            int            `json:"closed"`
	OpenNow           int            `json:"open_now"`
	OverdueNow        int            `json:"overdue_now"`
	BySource          map[string]int `json:"by_source"`
	BySeverity        map[string]int `json:"by_severity"`
	AvgDaysToClose    *float64       `json:"avg_days_to_close"`
	QtyAffected       float64        `json:"qty_affected"`
	COPQ              Cost           `json:"copq"`
	COPQByMonth       []MonthCost    `json:"copq_by_month"`
	CAPAOpened        int            `json:"capa_opened"`
	CAPAClosed        int            `json:"capa_closed"`
	CAPAOpenNow       int            `json:"capa_open_now"`
	CAPAOverdueNow    int            `json:"capa_overdue_now"`
	CAPAOnTime        int            `json:"capa_on_time"`
	CAPAOnTimeRate    *float64       `json:"capa_on_time_rate"`
	ActionsDone       int            `json:"actions_done"`
	ActionsOnTime     int            `json:"actions_on_time"`
	ActionsOnTimeRate *float64       `json:"actions_on_time_rate"`
	Effective         int            `json:"effective"`
	Checked           int            `json:"checked"`
	EffectivenessRate *float64       `json:"effectiveness_rate"`
}

// MonthCost is the cost of poor quality of a month.
type MonthCost struct {
	Month string  `json:"month"`
	Cost  Cost    `json:"cost"`
	NCs   int     `json:"ncs"`
	Qty   float64 `json:"qty"`
}

func rate(n, of int) *float64 {
	if of == 0 {
		return nil
	}
	v := float64(n) / float64(of) * 100
	return &v
}

// KPIsOver works the figures out over [from, to).
func (s *Store) KPIsOver(ctx context.Context, org int, from, to time.Time) (*KPIs, error) {
	st, err := s.GetSettings(ctx, org)
	if err != nil {
		return nil, err
	}
	now := s.now()
	k := &KPIs{From: from, To: to, Currency: st.Currency, BySource: map[string]int{}, BySeverity: map[string]int{}, COPQByMonth: []MonthCost{}}
	var avg sql.NullFloat64
	if err = s.DB.QueryRowContext(ctx, `SELECT
		COUNT(*) FILTER (WHERE created_at >= $2 AND created_at < $3 AND status <> 'cancelled'),
		COUNT(*) FILTER (WHERE closed_at >= $2 AND closed_at < $3 AND status = 'closed'),
		COUNT(*) FILTER (WHERE status NOT IN ('closed','cancelled')),
		COUNT(*) FILTER (WHERE status NOT IN ('closed','cancelled') AND due_at < $4),
		AVG(EXTRACT(EPOCH FROM closed_at - created_at) / 86400) FILTER (WHERE closed_at >= $2 AND closed_at < $3 AND status = 'closed'),
		COALESCE(SUM(qty_affected) FILTER (WHERE created_at >= $2 AND created_at < $3 AND status <> 'cancelled'), 0)
		FROM quality_nc WHERE org_id = $1`, org, from, to, now).Scan(&k.Opened, &k.Closed, &k.OpenNow, &k.OverdueNow, &avg, &k.QtyAffected); err != nil {
		return nil, err
	}
	if avg.Valid {
		v := avg.Float64
		k.AvgDaysToClose = &v
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT source, severity, COUNT(*) FROM quality_nc WHERE org_id = $1 AND created_at >= $2 AND created_at < $3
		AND status <> 'cancelled' GROUP BY 1, 2`, org, from, to)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var src, sev string
		var n int
		if err = rows.Scan(&src, &sev, &n); err != nil {
			_ = rows.Close()
			return nil, err
		}
		k.BySource[src] += n
		k.BySeverity[sev] += n
	}
	_ = rows.Close()
	// The cost of poor quality, month by month, of the NCs opened in the
	// period (the month in the server's zone).
	rows, err = s.DB.QueryContext(ctx, `SELECT to_char(n.created_at, 'YYYY-MM'), COUNT(DISTINCT n.id),
		COALESCE(SUM(d.cost) FILTER (WHERE d.decision = 'scrap'), 0),
		COALESCE(SUM(d.cost) FILTER (WHERE d.decision IN ('rework','repair')), 0),
		COALESCE(SUM(d.cost) FILTER (WHERE d.decision = 'return_to_supplier'), 0),
		COALESCE(SUM(d.cost) FILTER (WHERE d.decision = 'use_as_is'), 0)
		FROM quality_nc n LEFT JOIN quality_nc_dispositions d ON d.nc_id = n.id
		WHERE n.org_id = $1 AND n.created_at >= $2 AND n.created_at < $3 AND n.status <> 'cancelled' GROUP BY 1 ORDER BY 1`, org, from, to)
	if err != nil {
		return nil, err
	}
	byMonth := map[string]*MonthCost{}
	for rows.Next() {
		var m MonthCost
		var asis float64
		if err = rows.Scan(&m.Month, &m.NCs, &m.Cost.Scrap, &m.Cost.Rework, &m.Cost.Return, &asis); err != nil {
			_ = rows.Close()
			return nil, err
		}
		m.Cost.Other = asis
		k.COPQByMonth = append(k.COPQByMonth, m)
		byMonth[m.Month] = &k.COPQByMonth[len(k.COPQByMonth)-1]
	}
	_ = rows.Close()
	// Other costs and quantities, by month.
	rows, err = s.DB.QueryContext(ctx, `SELECT to_char(created_at, 'YYYY-MM'), SUM(other_cost), SUM(qty_affected) FROM quality_nc
		WHERE org_id = $1 AND created_at >= $2 AND created_at < $3 AND status <> 'cancelled' GROUP BY 1`, org, from, to)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var month string
		var other, qty float64
		if err = rows.Scan(&month, &other, &qty); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if m := byMonth[month]; m != nil {
			m.Cost.Other += other
			m.Qty = qty
		}
	}
	_ = rows.Close()
	for i := range k.COPQByMonth {
		c := &k.COPQByMonth[i].Cost
		c.Scrap, c.Rework, c.Return, c.Other = round2(c.Scrap), round2(c.Rework), round2(c.Return), round2(c.Other)
		c.Total = round2(c.Scrap + c.Rework + c.Return + c.Other)
		k.COPQ.Scrap += c.Scrap
		k.COPQ.Rework += c.Rework
		k.COPQ.Return += c.Return
		k.COPQ.Other += c.Other
	}
	k.COPQ.Total = round2(k.COPQ.Scrap + k.COPQ.Rework + k.COPQ.Return + k.COPQ.Other)
	// CAPA: closed on time (by their due date), actions done on time,
	// effectiveness.
	if err = s.DB.QueryRowContext(ctx, `SELECT
		COUNT(*) FILTER (WHERE created_at >= $2 AND created_at < $3 AND status <> 'cancelled'),
		COUNT(*) FILTER (WHERE closed_at >= $2 AND closed_at < $3),
		COUNT(*) FILTER (WHERE closed_at >= $2 AND closed_at < $3 AND (due_at IS NULL OR closed_at <= due_at)),
		COUNT(*) FILTER (WHERE status NOT IN ('closed','cancelled')),
		COUNT(*) FILTER (WHERE status NOT IN ('closed','cancelled') AND due_at < $4),
		COUNT(*) FILTER (WHERE effectiveness_at >= $2 AND effectiveness_at < $3),
		COUNT(*) FILTER (WHERE effectiveness_at >= $2 AND effectiveness_at < $3 AND effectiveness_result = 'effective')
		FROM quality_capa WHERE org_id = $1`, org, from, to, now).
		Scan(&k.CAPAOpened, &k.CAPAClosed, &k.CAPAOnTime, &k.CAPAOpenNow, &k.CAPAOverdueNow, &k.Checked, &k.Effective); err != nil {
		return nil, err
	}
	if err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE due_at IS NULL OR done_at <= due_at)
		FROM quality_capa_actions WHERE org_id = $1 AND status = 'done' AND done_at >= $2 AND done_at < $3`, org, from, to).
		Scan(&k.ActionsDone, &k.ActionsOnTime); err != nil {
		return nil, err
	}
	k.CAPAOnTimeRate = rate(k.CAPAOnTime, k.CAPAClosed)
	k.ActionsOnTimeRate = rate(k.ActionsOnTime, k.ActionsDone)
	k.EffectivenessRate = rate(k.Effective, k.Checked)
	return k, nil
}

// MonthsBack is [first of the month n months ago, now).
func MonthsBack(now time.Time, n int) (time.Time, time.Time) {
	y, m, _ := now.Date()
	return time.Date(y, m, 1, 0, 0, 0, 0, now.Location()).AddDate(0, -n+1, 0), now
}
