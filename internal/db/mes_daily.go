package db

import (
	"context"
	"log"
)

// defectCodes is the defect catalog: a code, a name and the 6M category it
// belongs to (what the Ishikawa diagram and the Pareto group by). It is the
// quality pack's and also what the operators give a scrap: MigrateMES makes it
// too, for a plant without the other.
const defectCodes = `CREATE TABLE IF NOT EXISTS quality_defect_codes (
	id          SERIAL PRIMARY KEY,
	org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
	code        TEXT NOT NULL CHECK (length(code) BETWEEN 1 AND 40),
	name        TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
	category    TEXT NOT NULL DEFAULT 'method'
		CHECK (category IN ('man','machine','method','material','measurement','environment')),
	severity    TEXT NOT NULL DEFAULT 'major' CHECK (severity IN ('minor','major','critical')),
	active      BOOLEAN NOT NULL DEFAULT TRUE,
	created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	UNIQUE (org_id, code)
)`

// migrateMESDaily adds what the plant does with the MES every day: orders
// cancelled, the reason of a scrap, pieces reworked, what was made in each
// quarter of an hour, stops corrected. Idempotent; MigrateMES runs it.
func migrateMESDaily(ctx context.Context, db Execer) {
	widenCheck(ctx, db, "production_orders", "production_orders_status_check", "'cancelled'",
		`CHECK (status IN ('planned','released','running','paused','completed','closed','cancelled'))`)
	for _, q := range []string{
		defectCodes,
		// Pieces good only after being worked again: part of the good ones.
		`ALTER TABLE production_orders ADD COLUMN IF NOT EXISTS rework_qty DOUBLE PRECISION NOT NULL DEFAULT 0`,
		`ALTER TABLE production_order_operations ADD COLUMN IF NOT EXISTS rework_qty DOUBLE PRECISION NOT NULL DEFAULT 0`,
		`ALTER TABLE order_events ADD COLUMN IF NOT EXISTS rework_delta DOUBLE PRECISION NOT NULL DEFAULT 0`,
		`ALTER TABLE order_events ADD COLUMN IF NOT EXISTS defect_id INT REFERENCES quality_defect_codes(id) ON DELETE SET NULL`,
		`CREATE INDEX IF NOT EXISTS idx_order_events_quantity ON order_events (org_id, at) WHERE kind = 'quantity'`,
		// What an order (or an operation) made in each quarter of an hour,
		// whoever counted it: the production report adds these up. last: it is
		// what the order made, not a step on the way to it.
		`CREATE TABLE IF NOT EXISTS production_counts (
			id           BIGSERIAL PRIMARY KEY,
			org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			order_id     BIGINT NOT NULL REFERENCES production_orders(id) ON DELETE CASCADE,
			operation_id BIGINT REFERENCES production_order_operations(id) ON DELETE CASCADE,
			asset_id     INT REFERENCES assets(id) ON DELETE SET NULL,
			last         BOOLEAN NOT NULL DEFAULT TRUE,
			at           TIMESTAMPTZ NOT NULL,
			shift_id     INT,
			shift_day    DATE NOT NULL,
			good         DOUBLE PRECISION NOT NULL DEFAULT 0,
			scrap        DOUBLE PRECISION NOT NULL DEFAULT 0,
			rework       DOUBLE PRECISION NOT NULL DEFAULT 0
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_production_counts_slot ON production_counts (order_id, COALESCE(operation_id, 0), at, COALESCE(shift_id, 0))`,
		`CREATE INDEX IF NOT EXISTS idx_production_counts_period ON production_counts (org_id, at)`,
		// Every change to a stop, with the stop as it was before and after:
		// also of one that was deleted, so no reference to it.
		`CREATE TABLE IF NOT EXISTS downtime_changes (
			id       BIGSERIAL PRIMARY KEY,
			org_id   INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			event_id BIGINT NOT NULL,
			asset_id INT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
			action   TEXT NOT NULL CHECK (action IN ('justify','correct','split','void')),
			before   JSONB NOT NULL,
			after    JSONB,
			reason   TEXT NOT NULL DEFAULT '',
			by_user  TEXT NOT NULL DEFAULT '',
			at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_downtime_changes_event ON downtime_changes (event_id)`,
		`CREATE INDEX IF NOT EXISTS idx_downtime_changes_list ON downtime_changes (org_id, at DESC)`,
		// The stops too short to be one, by machine and hour. last_start: the
		// last one counted, so that two core-api count each once.
		`CREATE TABLE IF NOT EXISTS downtime_micro_stops (
			org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			asset_id   INT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
			hour       TIMESTAMPTZ NOT NULL,
			stops      INT NOT NULL DEFAULT 0,
			seconds    DOUBLE PRECISION NOT NULL DEFAULT 0,
			last_start TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (asset_id, hour)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_downtime_micro_period ON downtime_micro_stops (org_id, hour)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: MES migration: %v", err)
		}
	}
}
