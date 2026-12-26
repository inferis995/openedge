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
// (docs/modules/MES.md). A stop not justified, or justified as unplanned,
// stays a loss. The machines are those the profile's tags are bound to; an
// organization without the downtime module has none.
func (h *OEEHandler) plannedStopSpans(ctx context.Context, start, end time.Time, cfg *oeeConfig) ([]intervals.Span, error) {
	if cfg.OrgID <= 0 || !modules.Enabled(ctx, h.db, cfg.OrgID, modules.Downtime) {
		return nil, nil
	}
	tags := []int{}
	for _, id := range []int{cfg.RunTimeTagID, cfg.ProducedTagID, cfg.GoodTagID} {
		if id > 0 {
			tags = append(tags, id)
		}
	}
	if len(tags) == 0 {
		return nil, nil
	}
	rows, err := h.db.QueryContext(ctx, `
		SELECT e.start_at, COALESCE(e.end_at, NOW())
		FROM downtime_events e JOIN downtime_reasons r ON r.id = e.reason_id AND r.category = 'planned'
		WHERE e.org_id = $3 AND e.start_at < $2 AND COALESCE(e.end_at, NOW()) > $1
		  AND e.asset_id IN (SELECT asset_id FROM asset_tags WHERE tag_id = ANY($4::int[]))`,
		start, end, cfg.OrgID, pq.Array(tags))
	if err != nil {
		return nil, err
	}
	return scanSpans(rows)
}
