package db

import (
	"context"
	"log"
)

// MigrateCustomKPIs brings the table of the custom KPIs up to date: the
// period of a KPI (a rolling window, or the day, the week or the month up to
// now), the functions for counters and rates, and names that are one KPI's
// within an organization, not in the whole installation.
func MigrateCustomKPIs(ctx context.Context, db Execer) {
	for _, stmt := range []string{
		`ALTER TABLE custom_kpis ADD COLUMN IF NOT EXISTS period TEXT NOT NULL DEFAULT 'rolling'
			CHECK (period IN ('rolling', 'day', 'week', 'month'))`,
		`ALTER TABLE custom_kpis DROP CONSTRAINT IF EXISTS custom_kpis_name_key`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			log.Printf("Warning: custom KPIs migration: %v", err)
		}
	}
	widenCheck(ctx, db, "custom_kpis", "custom_kpis_aggregation_check", "increase",
		`CHECK (aggregation IN ('avg', 'sum', 'min', 'max', 'last', 'delta', 'count', 'increase', 'integral'))`)
}
