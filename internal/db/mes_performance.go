package db

import (
	"context"
	"database/sql"
	"log"
	"time"
)

// MigrateMESPerformance adds the indexes that keep the MES's lists, details
// and dashboards fast in a large plant (docs/development/MES_PERFORMANCE.md: 50,000
// orders with 250,000 operations, a million genealogy links, 2 million SPC
// subgroups, 100,000 non-conformities, 500,000 labor entries). Each one
// answers a page of a list in the list's own order, so the database reads
// the page, not every row of the organization sorted. Idempotent; run after
// the modules' own tables exist. It has its own deadline: on a large
// existing database the first start builds them (seconds each).
func MigrateMESPerformance(db *sql.DB) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	for _, q := range []string{
		// Orders: the default list (what runs, then the newest first) and
		// its pages, the orders of a period (reports), what a machine
		// started last (scheduling's setup state), the ERP's pending
		// confirmations.
		`CREATE INDEX IF NOT EXISTS idx_production_orders_list ON production_orders (org_id,
			(CASE status WHEN 'running' THEN 0 WHEN 'paused' THEN 1 WHEN 'released' THEN 2 WHEN 'planned' THEN 3 ELSE 4 END),
			(COALESCE(planned_start, created_at)) DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_production_orders_started ON production_orders (org_id, started_at) WHERE started_at IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS idx_production_orders_asset_started ON production_orders (asset_id, started_at DESC)
			WHERE started_at IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS idx_production_orders_connector ON production_orders (connector_id, status) WHERE connector_id IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS idx_order_operations_asset_started ON production_order_operations (asset_id, started_at DESC)
			WHERE started_at IS NOT NULL`,
		// Lists in their newest-first order.
		`CREATE INDEX IF NOT EXISTS idx_lots_list ON lots (org_id, created_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_downtime_events_list ON downtime_events (org_id, start_at DESC)`,
		// The stops of a period (Pareto, MTBF/MTTR, reports): those that end
		// after its start (an open one never ended).
		`CREATE INDEX IF NOT EXISTS idx_downtime_events_ends ON downtime_events (org_id, (COALESCE(end_at, 'infinity'::timestamptz)))`,
		`CREATE INDEX IF NOT EXISTS idx_quality_nc_list ON quality_nc (org_id, created_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_quality_capa_list ON quality_capa (org_id, created_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_labor_entries_list ON labor_entries (org_id, start_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_batches_list ON batches (org_id, created_at DESC)`,
		// The SPC samples of an organization's characteristic in a period
		// (the chart, the reports): already (characteristic_id, taken_at).
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: MES index: %v", err)
		}
	}
	// Text search ("contains") on codes and names: trigram indexes, where
	// the extension is (MigrateCustomFields creates it when it can).
	var schema string
	if err := db.QueryRowContext(ctx, `SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace
		WHERE e.extname = 'pg_trgm'`).Scan(&schema); err != nil {
		return
	}
	ops := quoteIdent(schema) + `.gin_trgm_ops`
	for _, ix := range []struct{ name, table, col string }{
		{"idx_lots_code_trgm", "lots", "code"},
		{"idx_lots_item_trgm", "lots", "item"},
		{"idx_lots_supplier_trgm", "lots", "supplier"},
		{"idx_production_orders_code_trgm", "production_orders", "code"},
		{"idx_production_orders_item_trgm", "production_orders", "item"},
		{"idx_production_orders_item_desc_trgm", "production_orders", "item_description"},
		{"idx_production_orders_ext_trgm", "production_orders", "external_ref"},
		{"idx_quality_nc_number_trgm", "quality_nc", "number"},
		{"idx_quality_nc_title_trgm", "quality_nc", "title"},
	} {
		if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS `+ix.name+` ON `+ix.table+` USING GIN (`+ix.col+` `+ops+`)`); err != nil {
			log.Printf("Warning: MES trigram index %s: %v", ix.name, err)
		}
	}
}
