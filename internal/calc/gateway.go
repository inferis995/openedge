package calc

import (
	"context"
	"database/sql"
	"errors"
)

// Gateway is the area's gateway for the tags no driver polls: the calculated
// ones, and the tags a function of the platform files its alarms under. It is
// made the first time; an advisory lock keeps two creations at once from
// making two.
func Gateway(ctx context.Context, tx *sql.Tx, areaID int) (int, error) {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('calc-gateway'), $1)`, areaID); err != nil {
		return 0, err
	}
	var gw int
	err := tx.QueryRowContext(ctx, `SELECT id FROM gateways WHERE area_id = $1 AND driver_type = $2 ORDER BY id LIMIT 1`,
		areaID, DriverType).Scan(&gw)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `
			INSERT INTO gateways (area_id, name, driver_type, connection_config, scan_rate_ms, enabled)
			VALUES ($1, 'calculated', $2, '{}', 1000, true) RETURNING id`, areaID, DriverType).Scan(&gw)
	}
	return gw, err
}
