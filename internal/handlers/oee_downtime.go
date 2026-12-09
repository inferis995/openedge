package handlers

import (
	"context"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/intervals"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// plannedStopSpans are the stops of the profile's machines in [start, end]
// that an operator justified with a planned reason (a changeover, a
// cleaning, a break): like a maintenance window, they are not planned
// production time, so a profile that respects maintenance leaves them out
// of the availability (docs/modules/MES.md) — through the union with the windows
// and the time outside the shifts (computePPT), so a planned stop inside a
// maintenance window is left out once. A stop not justified, or justified
// as unplanned, stays a loss. The machines are those the profile's tags are
// bound to; an organization without the downtime module has none.
func (h *OEEHandler) plannedStopSpans(start, end time.Time, cfg *oeeConfig) []intervals.Span {
	if cfg.OrgID <= 0 || !modules.Enabled(context.Background(), h.db, cfg.OrgID, modules.Downtime) {
		return nil
	}
	tags := []int{}
	for _, id := range []int{cfg.RunTimeTagID, cfg.ProducedTagID, cfg.GoodTagID} {
		if id > 0 {
			tags = append(tags, id)
		}
	}
	if len(tags) == 0 {
		return nil
	}
	rows, err := h.db.QueryContext(context.Background(), `
		SELECT e.start_at, COALESCE(e.end_at, NOW())
		FROM downtime_events e JOIN downtime_reasons r ON r.id = e.reason_id AND r.category = 'planned'
		WHERE e.org_id = $3 AND e.start_at < $2 AND COALESCE(e.end_at, NOW()) > $1
		  AND e.asset_id IN (SELECT asset_id FROM asset_tags WHERE tag_id = ANY($4::int[]))`,
		start, end, cfg.OrgID, pq.Array(tags))
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []intervals.Span
	for rows.Next() {
		var s intervals.Span
		if rows.Scan(&s.From, &s.To) == nil {
			out = append(out, s)
		}
	}
	return out
}
