package reports

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/alarms/workflow"
	"github.com/ralph/industrial-edge-middleware/internal/utility"
)

// DBSource reads one organization's plant from the database. Every query
// joins tags up to sites and filters on the organization: a template naming
// another organization's tag gets nothing for it.
type DBSource struct {
	DB    *sql.DB
	OrgID int
}

const orgTagJoin = `
	JOIN gateways g ON g.id = t.gateway_id
	JOIN areas a ON a.id = g.area_id
	JOIN sites s ON s.id = a.site_id`

// Tags implements DataSource.
func (d *DBSource) Tags(ctx context.Context, ids []int) (map[int]TagInfo, error) {
	out := map[int]TagInfo{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.DB.QueryContext(ctx, `
		SELECT t.id, t.alias, COALESCE(t.eu_unit, ''), COALESCE(t.eu_decimals, 2),
		       s.name || ' / ' || a.name || ' / ' || g.name
		FROM tags t`+orgTagJoin+`
		WHERE s.org_id = $1 AND t.id = ANY($2)`, d.OrgID, pq.Array(ids))
	if err != nil {
		return nil, fmt.Errorf("reading the tags: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var t TagInfo
		if err := rows.Scan(&t.ID, &t.Alias, &t.Unit, &t.Decimals, &t.Path); err != nil {
			return nil, err
		}
		out[t.ID] = t
	}
	return out, rows.Err()
}

// The historian's continuous aggregates exist on TimescaleDB and not on a
// plain Postgres (the acceptance run, an edge box without the extension).
// Which ones exist does not change while the process runs.
var (
	aggOnce  sync.Once
	aggViews = map[time.Duration]string{}
)

func (d *DBSource) aggregateView(ctx context.Context, width time.Duration) string {
	aggOnce.Do(func() {
		for w, name := range map[time.Duration]string{time.Hour: "tag_history_1h", time.Minute: "tag_history_1m"} {
			var reg sql.NullString
			if err := d.DB.QueryRowContext(ctx, `SELECT to_regclass($1)::text`, name).Scan(&reg); err == nil && reg.Valid {
				aggViews[w] = name
			}
		}
	})
	return aggViews[width]
}

// Series implements DataSource: buckets of the given width (an hour or a
// minute) from the continuous aggregate when there is one, else straight
// from tag_history. Both give the same numbers: the aggregates are made of
// the same AVG/MIN/MAX/LAST over the same buckets.
func (d *DBSource) Series(ctx context.Context, ids []int, from, to time.Time, width time.Duration) (map[int]*Series, error) {
	out := map[int]*Series{}
	if len(ids) == 0 {
		return out, nil
	}
	var q string
	if view := d.aggregateView(ctx, width); view != "" {
		q = `SELECT h.tag_id, h.bucket, h.avg_value, h.min_value, h.max_value, h.last_value, h.sample_count
			FROM ` + view + ` h
			JOIN tags t ON t.id = h.tag_id` + orgTagJoin + `
			WHERE s.org_id = $1 AND h.tag_id = ANY($2) AND h.bucket >= $3 AND h.bucket < $4
			  AND h.avg_value IS NOT NULL
			ORDER BY h.tag_id, h.bucket`
	} else {
		step := "1 hour"
		if width == time.Minute {
			step = "1 minute"
		}
		// NULL readings are the historian's offline markers: not a value.
		q = `SELECT h.tag_id, date_bin('` + step + `', h.time, TIMESTAMPTZ '2000-01-01 00:00:00+00') AS b,
			       AVG(h.value), MIN(h.value), MAX(h.value),
			       (ARRAY_AGG(h.value ORDER BY h.time DESC))[1], COUNT(h.value)
			FROM tag_history h
			JOIN tags t ON t.id = h.tag_id` + orgTagJoin + `
			WHERE s.org_id = $1 AND h.tag_id = ANY($2) AND h.time >= $3 AND h.time < $4
			  AND h.value IS NOT NULL
			GROUP BY h.tag_id, b
			ORDER BY h.tag_id, b`
	}
	rows, err := d.DB.QueryContext(ctx, q, d.OrgID, pq.Array(ids), from, to)
	if err != nil {
		return nil, fmt.Errorf("reading the history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			id                int
			b                 Bucket
			avg, mn, mx, last sql.NullFloat64
		)
		if serr := rows.Scan(&id, &b.Start, &avg, &mn, &mx, &last, &b.Count); serr != nil {
			return nil, serr
		}
		if !avg.Valid {
			continue
		}
		b.Avg, b.Min, b.Max, b.Last = avg.Float64, mn.Float64, mx.Float64, last.Float64
		if !last.Valid {
			b.Last = b.Avg
		}
		s := out[id]
		if s == nil {
			s = &Series{Width: width}
			out[id] = s
		}
		s.Buckets = append(s.Buckets, b)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	// The reading before the period, for counters. Looked up within 35 days:
	// a counter silent for longer starts from its first reading instead.
	brows, err := d.DB.QueryContext(ctx, `
		SELECT x.id, b.value
		FROM unnest($1::int[]) AS x(id)
		CROSS JOIN LATERAL (
			SELECT h.value FROM tag_history h
			WHERE h.tag_id = x.id AND h.time < $2 AND h.time >= $2 - INTERVAL '35 days' AND h.value IS NOT NULL
			ORDER BY h.time DESC LIMIT 1) b
		WHERE x.id IN (SELECT t.id FROM tags t`+orgTagJoin+` WHERE s.org_id = $3)`,
		pq.Array(ids), from, d.OrgID)
	if err != nil {
		return nil, fmt.Errorf("reading the counters' start: %w", err)
	}
	defer func() { _ = brows.Close() }()
	for brows.Next() {
		var id int
		var v float64
		if err := brows.Scan(&id, &v); err != nil {
			return nil, err
		}
		s := out[id]
		if s == nil {
			s = &Series{Width: width}
			out[id] = s
		}
		vv := v
		s.Baseline = &vv
	}
	return out, brows.Err()
}

// ErrNoPlant is a plant that is not the organization's.
var ErrNoPlant = errors.New("pv_performance: the plant is not one of this organization's")

// PVPerformance implements DataSource.
func (d *DBSource) PVPerformance(ctx context.Context, plantID int, from, to time.Time, loc *time.Location) (*PVReport, error) {
	p, err := utility.LoadPlant(ctx, d.DB, d.OrgID, plantID)
	if err != nil || d.OrgID <= 0 {
		return nil, ErrNoPlant
	}
	total, err := p.Performance(ctx, d.DB, from, to)
	if err != nil {
		return nil, err
	}
	days, err := p.Days(ctx, d.DB, from, to, loc)
	if err != nil {
		return nil, err
	}
	return &PVReport{Plant: p.Name, PeakKWp: p.PeakKWp, Total: total, Days: days}, nil
}

// AlarmKPI implements DataSource: the figures of the alarm workflow
// (internal/alarms/workflow), for the organization.
func (d *DBSource) AlarmKPI(ctx context.Context, from, to time.Time) (*alarms.KPIReport, error) {
	return workflow.New(d.DB).KPI(ctx, d.OrgID, from, to, workflow.KPIFilter{})
}

// Alarms implements DataSource.
func (d *DBSource) Alarms(ctx context.Context, from, to time.Time, severities []string, top, limit int) (*AlarmData, error) {
	ad := &AlarmData{BySeverity: map[string]int{}}
	sevFilter := ""
	args := []interface{}{d.OrgID, from, to}
	if len(severities) > 0 {
		sevFilter = " AND e.severity = ANY($4)"
		args = append(args, pq.Array(severities))
	}
	base := `FROM alarm_events e JOIN tags t ON t.id = e.tag_id` + orgTagJoin + `
		WHERE s.org_id = $1 AND e.trigger_time >= $2 AND e.trigger_time < $3` + sevFilter
	rows, err := d.DB.QueryContext(ctx, `
		SELECT e.severity, COUNT(*),
		       COUNT(*) FILTER (WHERE e.clear_time IS NULL),
		       COUNT(*) FILTER (WHERE e.ack_time IS NOT NULL) `+base+` GROUP BY e.severity`, args...)
	if err != nil {
		return nil, fmt.Errorf("reading the alarms: %w", err)
	}
	for rows.Next() {
		var sev string
		var n, open, acked int
		if err := rows.Scan(&sev, &n, &open, &acked); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ad.BySeverity[strings.ToLower(sev)] += n
		ad.Total += n
		ad.StillOpen += open
		ad.Acked += acked
	}
	_ = rows.Close()
	if top > 0 {
		trows, err := d.DB.QueryContext(ctx, `SELECT t.alias, COUNT(*) AS n `+base+`
			GROUP BY t.alias ORDER BY n DESC, t.alias LIMIT `+fmt.Sprint(top), args...)
		if err != nil {
			return nil, fmt.Errorf("reading the alarms by tag: %w", err)
		}
		for trows.Next() {
			var a AlarmTagCount
			if err := trows.Scan(&a.Alias, &a.Count); err != nil {
				_ = trows.Close()
				return nil, err
			}
			ad.TopTags = append(ad.TopTags, a)
		}
		_ = trows.Close()
	}
	if limit > 0 {
		ad.List = []AlarmRow{}
		lrows, err := d.DB.QueryContext(ctx, `
			SELECT e.trigger_time, e.clear_time, e.severity, t.alias, COALESCE(e.message, ''), e.value_at_trigger `+base+`
			ORDER BY e.trigger_time LIMIT `+fmt.Sprint(limit), args...)
		if err != nil {
			return nil, fmt.Errorf("reading the alarm list: %w", err)
		}
		defer func() { _ = lrows.Close() }()
		for lrows.Next() {
			var r AlarmRow
			var cleared sql.NullTime
			var v sql.NullFloat64
			if err := lrows.Scan(&r.Time, &cleared, &r.Severity, &r.Tag, &r.Message, &v); err != nil {
				return nil, err
			}
			if cleared.Valid {
				c := cleared.Time
				r.Cleared = &c
			}
			if v.Valid {
				x := v.Float64
				r.Value = &x
			}
			ad.List = append(ad.List, r)
		}
		if err := lrows.Err(); err != nil {
			return nil, err
		}
	}
	return ad, nil
}
