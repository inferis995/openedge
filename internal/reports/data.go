package reports

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/alarms/workflow"
)

// DBSource reads one organization's plant from the database. Every query
// joins tags up to sites and filters on the organization: a template naming
// another organization's tag gets nothing for it.
type DBSource struct {
	DB    *sql.DB
	OrgID int
	// Now is the clock (time.Now when nil): nothing is known after it.
	Now func() time.Time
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
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the alarms: %w", err)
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
		if err := trows.Err(); err != nil {
			return nil, fmt.Errorf("reading the alarms by tag: %w", err)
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
