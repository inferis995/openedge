package handlers

import (
	"context"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// plannedDowntimeMinutes is the downtime of the profile's machines in
// [start, end] that an operator justified with a planned reason (a
// changeover, a cleaning, a break): like a maintenance window, it is not
// planned production time, so a profile that respects maintenance leaves it
// out of the availability (docs/MES.md). A stop not justified, or justified
// as unplanned, stays a loss. The machines are those the profile's tags are
// bound to; an organization without the downtime module has none.
func (h *OEEHandler) plannedDowntimeMinutes(start, end time.Time, cfg *oeeConfig) float64 {
	if cfg.OrgID <= 0 || !modules.Enabled(context.Background(), h.db, cfg.OrgID, modules.Downtime) {
		return 0
	}
	tags := []int{}
	for _, id := range []int{cfg.RunTimeTagID, cfg.ProducedTagID, cfg.GoodTagID} {
		if id > 0 {
			tags = append(tags, id)
		}
	}
	if len(tags) == 0 {
		return 0
	}
	var sec float64
	_ = h.db.QueryRowContext(context.Background(), `
		SELECT COALESCE(SUM(EXTRACT(EPOCH FROM (LEAST(COALESCE(e.end_at, NOW()), $2) - GREATEST(e.start_at, $1)))), 0)::float8
		FROM downtime_events e JOIN downtime_reasons r ON r.id = e.reason_id AND r.category = 'planned'
		WHERE e.org_id = $3 AND e.start_at < $2 AND COALESCE(e.end_at, NOW()) > $1
		  AND e.asset_id IN (SELECT asset_id FROM asset_tags WHERE tag_id = ANY($4::int[]))`,
		start, end, cfg.OrgID, pq.Array(tags)).Scan(&sec)
	if sec < 0 {
		return 0
	}
	return sec / 60
}
