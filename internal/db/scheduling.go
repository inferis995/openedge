package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateScheduling creates what the production scheduler needs
// (docs/modules/SCHEDULING.md): the scheduling terms of orders and operations
// (priority, due and release dates, alternative machines, transfer times,
// the planned start and end a published plan writes), the organization's
// scheduling settings, the machines' calendars, the setup matrix, the
// planner's blocks, the material an order needs, and the plans (drafts and
// the published one) with their operations. Every table carries org_id.
// Idempotent: run at every start from runAutoMigrations, after the MES.
func MigrateScheduling(ctx context.Context, db *sql.DB) {
	for _, q := range []string{
		`ALTER TABLE production_orders ADD COLUMN IF NOT EXISTS priority INT NOT NULL DEFAULT 5 CHECK (priority BETWEEN 1 AND 9)`,
		`ALTER TABLE production_orders ADD COLUMN IF NOT EXISTS due_at TIMESTAMPTZ`,
		`ALTER TABLE production_orders ADD COLUMN IF NOT EXISTS release_at TIMESTAMPTZ`,
		`ALTER TABLE production_order_operations ADD COLUMN IF NOT EXISTS planned_start TIMESTAMPTZ`,
		`ALTER TABLE production_order_operations ADD COLUMN IF NOT EXISTS planned_end TIMESTAMPTZ`,
		`ALTER TABLE production_order_operations ADD COLUMN IF NOT EXISTS alt_asset_ids INT[] NOT NULL DEFAULT '{}'`,
		`ALTER TABLE production_order_operations ADD COLUMN IF NOT EXISTS transfer_s DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (transfer_s >= 0)`,

		`CREATE TABLE IF NOT EXISTS sched_settings (
			org_id               INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
			holidays             JSONB NOT NULL DEFAULT '{}',
			family_source        TEXT NOT NULL DEFAULT 'item',
			same_family_no_setup BOOLEAN NOT NULL DEFAULT TRUE,
			default_rule         TEXT NOT NULL DEFAULT 'edd' CHECK (default_rule IN ('edd','priority','setup')),
			default_direction    TEXT NOT NULL DEFAULT 'forward' CHECK (default_direction IN ('forward','backward')),
			horizon_days         INT NOT NULL DEFAULT 60 CHECK (horizon_days BETWEEN 1 AND 365),
			freeze_hours         INT NOT NULL DEFAULT 0 CHECK (freeze_hours BETWEEN 0 AND 720),
			maintenance_minutes  INT NOT NULL DEFAULT 120 CHECK (maintenance_minutes BETWEEN 0 AND 10080),
			stop_minutes         INT NOT NULL DEFAULT 30 CHECK (stop_minutes BETWEEN 0 AND 10080),
			default_op_minutes   INT NOT NULL DEFAULT 60 CHECK (default_op_minutes BETWEEN 0 AND 10080),
			late_tolerance_min   INT NOT NULL DEFAULT 15 CHECK (late_tolerance_min BETWEEN 0 AND 1440),
			material_check       BOOLEAN NOT NULL DEFAULT TRUE,
			planners             INT[] NOT NULL DEFAULT '{}',
			updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		// A machine as the scheduler sees it: its calendar (the shifts, a
		// subset of them, or around the clock), how fast it runs against
		// the standard, its work center, whether it is planned at all.
		`CREATE TABLE IF NOT EXISTS sched_resources (
			asset_id       INT PRIMARY KEY REFERENCES assets(id) ON DELETE CASCADE,
			org_id         INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			calendar       TEXT NOT NULL DEFAULT 'shifts' CHECK (calendar IN ('shifts','24x7')),
			shift_ids      INT[] NOT NULL DEFAULT '{}',
			efficiency_pct DOUBLE PRECISION NOT NULL DEFAULT 100 CHECK (efficiency_pct > 0 AND efficiency_pct <= 1000),
			work_center    TEXT NOT NULL DEFAULT '',
			active         BOOLEAN NOT NULL DEFAULT TRUE,
			updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sched_resources_org ON sched_resources (org_id)`,
		// Sequence-dependent setup: from a family to another, on one
		// machine or (asset_id NULL) on any.
		`CREATE TABLE IF NOT EXISTS sched_setup_matrix (
			id          SERIAL PRIMARY KEY,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			asset_id    INT REFERENCES assets(id) ON DELETE CASCADE,
			from_family TEXT NOT NULL CHECK (length(from_family) <= 120),
			to_family   TEXT NOT NULL CHECK (length(to_family) <= 120),
			setup_s     DOUBLE PRECISION NOT NULL CHECK (setup_s >= 0)
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_sched_setup_matrix_key ON sched_setup_matrix (org_id, COALESCE(asset_id, 0), from_family, to_family)`,
		// Time a machine (or, asset_id NULL, the whole plant) is not
		// available: planned maintenance, a trial, a cleaning.
		`CREATE TABLE IF NOT EXISTS sched_blocks (
			id         SERIAL PRIMARY KEY,
			org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			asset_id   INT REFERENCES assets(id) ON DELETE CASCADE,
			start_at   TIMESTAMPTZ NOT NULL,
			end_at     TIMESTAMPTZ NOT NULL,
			title      TEXT NOT NULL DEFAULT '' CHECK (length(title) <= 200),
			kind       TEXT NOT NULL DEFAULT 'maintenance' CHECK (kind IN ('maintenance','other')),
			created_by TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			CHECK (end_at > start_at)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sched_blocks_org ON sched_blocks (org_id, end_at)`,
		// What an order needs of an item: the material check compares it
		// with the lots on hand (a warning, never a block).
		`CREATE TABLE IF NOT EXISTS sched_order_materials (
			id         BIGSERIAL PRIMARY KEY,
			org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			order_id   BIGINT NOT NULL REFERENCES production_orders(id) ON DELETE CASCADE,
			item       TEXT NOT NULL CHECK (length(item) BETWEEN 1 AND 120),
			quantity   DOUBLE PRECISION NOT NULL CHECK (quantity > 0),
			uom        TEXT NOT NULL DEFAULT '',
			UNIQUE (order_id, item)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sched_order_materials_org ON sched_order_materials (org_id, item)`,
		// Plans: drafts (scenarios to compare), the published one (at most
		// one per organization), the ones published before (archived).
		`CREATE TABLE IF NOT EXISTS sched_plans (
			id           BIGSERIAL PRIMARY KEY,
			org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name         TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
			status       TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','published','archived')),
			rule         TEXT NOT NULL DEFAULT 'edd',
			direction    TEXT NOT NULL DEFAULT 'forward',
			horizon_from TIMESTAMPTZ NOT NULL,
			horizon_to   TIMESTAMPTZ NOT NULL,
			kpi          JSONB NOT NULL DEFAULT '{}',
			conflicts    JSONB NOT NULL DEFAULT '[]',
			based_on     BIGINT,
			notes        TEXT NOT NULL DEFAULT '',
			created_by   TEXT NOT NULL DEFAULT '',
			created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			published_at TIMESTAMPTZ,
			published_by TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sched_plans_org ON sched_plans (org_id, status, created_at DESC)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_sched_plans_one_published ON sched_plans (org_id) WHERE status = 'published'`,
		`CREATE TABLE IF NOT EXISTS sched_plan_ops (
			plan_id      BIGINT NOT NULL REFERENCES sched_plans(id) ON DELETE CASCADE,
			org_id       INT NOT NULL,
			op_key       TEXT NOT NULL,
			order_id     BIGINT NOT NULL REFERENCES production_orders(id) ON DELETE CASCADE,
			operation_id BIGINT REFERENCES production_order_operations(id) ON DELETE CASCADE,
			asset_id     INT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
			start_at     TIMESTAMPTZ NOT NULL,
			end_at       TIMESTAMPTZ NOT NULL,
			setup_s      DOUBLE PRECISION NOT NULL DEFAULT 0,
			run_s        DOUBLE PRECISION NOT NULL DEFAULT 0,
			pinned       BOOLEAN NOT NULL DEFAULT FALSE,
			locked       BOOLEAN NOT NULL DEFAULT FALSE,
			PRIMARY KEY (plan_id, op_key)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sched_plan_ops_asset ON sched_plan_ops (asset_id, start_at)`,
		`CREATE INDEX IF NOT EXISTS idx_sched_plan_ops_order ON sched_plan_ops (order_id)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: scheduling migration: %v", err)
		}
	}
}
