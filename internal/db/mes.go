package db

import (
	"context"
	"database/sql"
	"log"
	"strings"
)

// MigrateMES creates the tables of the MES-lite (docs/modules/MES.md): production
// orders and their events, downtime reasons, detectors and events, SPC
// characteristics and samples, lots and their links, ERP connectors with the
// records that make their runs idempotent. Every table carries org_id.
// Idempotent: run at every start from runAutoMigrations.
func MigrateMES(ctx context.Context, db *sql.DB) {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS production_orders (
			id               BIGSERIAL PRIMARY KEY,
			org_id           INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			code             TEXT NOT NULL CHECK (length(code) BETWEEN 1 AND 80),
			item             TEXT NOT NULL DEFAULT '',
			item_description TEXT NOT NULL DEFAULT '',
			quantity         DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (quantity >= 0),
			uom              TEXT NOT NULL DEFAULT 'pz',
			asset_id         INT REFERENCES assets(id) ON DELETE SET NULL,
			line             TEXT NOT NULL DEFAULT '',
			routing          JSONB NOT NULL DEFAULT '[]',
			status           TEXT NOT NULL DEFAULT 'planned'
				CHECK (status IN ('planned','released','running','paused','completed','closed')),
			good_qty         DOUBLE PRECISION NOT NULL DEFAULT 0,
			scrap_qty        DOUBLE PRECISION NOT NULL DEFAULT 0,
			good_tag_id      INT REFERENCES tags(id) ON DELETE SET NULL,
			total_tag_id     INT REFERENCES tags(id) ON DELETE SET NULL,
			scrap_tag_id     INT REFERENCES tags(id) ON DELETE SET NULL,
			counter_max      DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (counter_max >= 0),
			ideal_cycle_s    DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (ideal_cycle_s >= 0),
			planned_start    TIMESTAMPTZ,
			planned_end      TIMESTAMPTZ,
			started_at       TIMESTAMPTZ,
			completed_at     TIMESTAMPTZ,
			closed_at        TIMESTAMPTZ,
			source           TEXT NOT NULL DEFAULT 'manual',
			connector_id     INT,
			external_ref     TEXT NOT NULL DEFAULT '',
			notes            TEXT NOT NULL DEFAULT '',
			created_by       TEXT NOT NULL DEFAULT '',
			created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, code)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_production_orders_status ON production_orders (org_id, status)`,
		`CREATE INDEX IF NOT EXISTS idx_production_orders_asset ON production_orders (asset_id, status)`,
		// The counters an order reads while it runs: the last value seen and
		// what it added, so a counter reset or rollover never subtracts.
		`CREATE TABLE IF NOT EXISTS production_order_counters (
			order_id    BIGINT NOT NULL REFERENCES production_orders(id) ON DELETE CASCADE,
			role        TEXT NOT NULL CHECK (role IN ('good','total','scrap')),
			tag_id      INT NOT NULL,
			last_value  DOUBLE PRECISION,
			accumulated DOUBLE PRECISION NOT NULL DEFAULT 0,
			resets      INT NOT NULL DEFAULT 0,
			updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (order_id, role)
		)`,
		`CREATE TABLE IF NOT EXISTS order_events (
			id          BIGSERIAL PRIMARY KEY,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			order_id    BIGINT NOT NULL REFERENCES production_orders(id) ON DELETE CASCADE,
			kind        TEXT NOT NULL CHECK (kind IN ('status','quantity','note')),
			from_status TEXT NOT NULL DEFAULT '',
			to_status   TEXT NOT NULL DEFAULT '',
			good_delta  DOUBLE PRECISION NOT NULL DEFAULT 0,
			scrap_delta DOUBLE PRECISION NOT NULL DEFAULT 0,
			source      TEXT NOT NULL DEFAULT 'manual',
			reason      TEXT NOT NULL DEFAULT '',
			by_user     TEXT NOT NULL DEFAULT '',
			shift_id    INT,
			at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_order_events_order ON order_events (order_id, at)`,

		`CREATE TABLE IF NOT EXISTS downtime_reasons (
			id         SERIAL PRIMARY KEY,
			org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			parent_id  INT REFERENCES downtime_reasons(id) ON DELETE CASCADE,
			code       TEXT NOT NULL CHECK (length(code) BETWEEN 1 AND 40),
			name       TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
			category   TEXT NOT NULL DEFAULT 'unplanned' CHECK (category IN ('planned','unplanned')),
			oee_loss   TEXT NOT NULL DEFAULT '',
			color      TEXT NOT NULL DEFAULT '',
			sort_order INT NOT NULL DEFAULT 0,
			active     BOOLEAN NOT NULL DEFAULT TRUE,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, code)
		)`,
		`CREATE TABLE IF NOT EXISTS downtime_detectors (
			id          SERIAL PRIMARY KEY,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			asset_id    INT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
			source      TEXT NOT NULL DEFAULT 'state' CHECK (source IN ('state','run_tag')),
			run_tag_id  INT REFERENCES tags(id) ON DELETE CASCADE,
			min_seconds INT NOT NULL DEFAULT 60 CHECK (min_seconds >= 0),
			enabled     BOOLEAN NOT NULL DEFAULT TRUE,
			created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (asset_id)
		)`,
		`CREATE TABLE IF NOT EXISTS downtime_events (
			id            BIGSERIAL PRIMARY KEY,
			org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			asset_id      INT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
			order_id      BIGINT REFERENCES production_orders(id) ON DELETE SET NULL,
			shift_id      INT,
			start_at      TIMESTAMPTZ NOT NULL,
			end_at        TIMESTAMPTZ,
			reason_id     INT REFERENCES downtime_reasons(id) ON DELETE SET NULL,
			state         TEXT NOT NULL DEFAULT '',
			comment       TEXT NOT NULL DEFAULT '',
			justified_by  TEXT NOT NULL DEFAULT '',
			justified_at  TIMESTAMPTZ,
			source        TEXT NOT NULL DEFAULT 'auto' CHECK (source IN ('auto','manual')),
			planned_time  BOOLEAN NOT NULL DEFAULT TRUE,
			created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_downtime_events_asset ON downtime_events (org_id, asset_id, start_at DESC)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_downtime_events_one_open ON downtime_events (asset_id) WHERE end_at IS NULL`,

		`CREATE TABLE IF NOT EXISTS quality_characteristics (
			id                SERIAL PRIMARY KEY,
			org_id            INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name              TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
			description       TEXT NOT NULL DEFAULT '',
			asset_id          INT REFERENCES assets(id) ON DELETE SET NULL,
			chart             TEXT NOT NULL DEFAULT 'xbar_r' CHECK (chart IN ('xbar_r','xbar_s','imr','p','np','c')),
			subgroup_size     INT NOT NULL DEFAULT 5 CHECK (subgroup_size BETWEEN 1 AND 25),
			sampling          TEXT NOT NULL DEFAULT 'manual' CHECK (sampling IN ('manual','auto')),
			tag_id            INT REFERENCES tags(id) ON DELETE SET NULL,
			size_tag_id       INT REFERENCES tags(id) ON DELETE SET NULL,
			interval_s        INT NOT NULL DEFAULT 0 CHECK (interval_s >= 0),
			lsl               DOUBLE PRECISION,
			usl               DOUBLE PRECISION,
			target            DOUBLE PRECISION,
			unit              TEXT NOT NULL DEFAULT '',
			decimals          INT NOT NULL DEFAULT 3,
			baseline_from     TIMESTAMPTZ,
			baseline_to       TIMESTAMPTZ,
			limits            JSONB,
			rules             INT[] NOT NULL DEFAULT '{1,2,3,4,5,6,7,8}',
			rule_set          TEXT NOT NULL DEFAULT 'nelson' CHECK (rule_set IN ('nelson','western_electric')),
			alarm_severity    TEXT NOT NULL DEFAULT 'warning' CHECK (alarm_severity IN ('info','warning','critical')),
			alarm_event_id    INT,
			enabled           BOOLEAN NOT NULL DEFAULT TRUE,
			last_sampled_at   TIMESTAMPTZ,
			created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS quality_samples (
			id                BIGSERIAL PRIMARY KEY,
			org_id            INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			characteristic_id INT NOT NULL REFERENCES quality_characteristics(id) ON DELETE CASCADE,
			taken_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			vals              DOUBLE PRECISION[] NOT NULL DEFAULT '{}',
			sample_size       INT NOT NULL DEFAULT 0,
			defects           DOUBLE PRECISION NOT NULL DEFAULT 0,
			order_id          BIGINT REFERENCES production_orders(id) ON DELETE SET NULL,
			lot_id            BIGINT,
			source            TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual','auto')),
			by_user           TEXT NOT NULL DEFAULT '',
			violations        INT[] NOT NULL DEFAULT '{}',
			note              TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_quality_samples_char ON quality_samples (characteristic_id, taken_at)`,
		// An automatic sample's sampling slot: one per characteristic and
		// slot, whichever core-api stores it first (high availability).
		`ALTER TABLE quality_samples ADD COLUMN IF NOT EXISTS slot BIGINT`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_quality_samples_slot ON quality_samples (characteristic_id, slot) WHERE slot IS NOT NULL`,

		`CREATE TABLE IF NOT EXISTS lots (
			id          BIGSERIAL PRIMARY KEY,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			code        TEXT NOT NULL CHECK (length(code) BETWEEN 1 AND 80),
			item        TEXT NOT NULL DEFAULT '',
			kind        TEXT NOT NULL DEFAULT 'raw' CHECK (kind IN ('raw','intermediate','finished')),
			quantity    DOUBLE PRECISION NOT NULL DEFAULT 0,
			uom         TEXT NOT NULL DEFAULT '',
			supplier    TEXT NOT NULL DEFAULT '',
			status      TEXT NOT NULL DEFAULT 'available' CHECK (status IN ('available','consumed','quarantine','released','blocked')),
			notes       TEXT NOT NULL DEFAULT '',
			created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, code)
		)`,
		// A lot consumed by an order (kind consumed: lot_id → order_id) or
		// produced by it (kind produced: order_id → lot_id). Lots and orders
		// make a bipartite graph the trace walks.
		`CREATE TABLE IF NOT EXISTS lot_links (
			id        BIGSERIAL PRIMARY KEY,
			org_id    INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			kind      TEXT NOT NULL CHECK (kind IN ('consumed','produced')),
			lot_id    BIGINT NOT NULL REFERENCES lots(id) ON DELETE CASCADE,
			order_id  BIGINT NOT NULL REFERENCES production_orders(id) ON DELETE CASCADE,
			quantity  DOUBLE PRECISION NOT NULL DEFAULT 0,
			uom       TEXT NOT NULL DEFAULT '',
			by_user   TEXT NOT NULL DEFAULT '',
			at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		// The dates a lot's GS1 label carries as AI (11) and (17) (docs/modules/GS1.md).
		`ALTER TABLE lots ADD COLUMN IF NOT EXISTS production_date DATE`,
		`ALTER TABLE lots ADD COLUMN IF NOT EXISTS expiry_date DATE`,
		// Why quality had a lot consumed that the checks refuse.
		`ALTER TABLE lot_links ADD COLUMN IF NOT EXISTS override_reason TEXT NOT NULL DEFAULT ''`,
		// The quantity a lot was registered with: what is made fills it first,
		// then adds to the lot. With the column, once, the lots made on the
		// way before it, whose quantity was what their first movement said:
		// they hold all that was produced into them, or nobody knows (0).
		// (Such a lot is written milliseconds before that movement, with
		// nothing a person or a delivery would say of it.)
		`DO $$
		BEGIN
			IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema()
				AND table_name = 'lots' AND column_name = 'registered') THEN
				RETURN;
			END IF;
			ALTER TABLE lots ADD COLUMN registered DOUBLE PRECISION NOT NULL DEFAULT 0;
			UPDATE lots SET registered = quantity WHERE quantity <> 0;
			UPDATE lots l SET registered = 0, quantity = f.produced
			FROM (SELECT DISTINCT ON (k.lot_id) k.lot_id, k.quantity, k.uom, k.at,
				COALESCE((SELECT SUM(p.quantity) FROM lot_links p WHERE p.lot_id = k.lot_id AND p.kind = 'produced'
					AND (p.uom = '' OR k.uom = '' OR LOWER(p.uom) = LOWER(k.uom))), 0) AS produced
				FROM lot_links k ORDER BY k.lot_id, k.id) f
			WHERE f.lot_id = l.id AND l.quantity = f.quantity AND l.uom = f.uom AND l.supplier = '' AND l.notes = ''
				AND l.production_date IS NULL AND l.expiry_date IS NULL
				AND f.at BETWEEN l.created_at AND l.created_at + INTERVAL '500 milliseconds';
		END $$`,
		`CREATE INDEX IF NOT EXISTS idx_lot_links_lot ON lot_links (lot_id)`,
		`CREATE INDEX IF NOT EXISTS idx_lot_links_order ON lot_links (order_id)`,

		`CREATE TABLE IF NOT EXISTS erp_connectors (
			id           SERIAL PRIMARY KEY,
			org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name         TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
			kind         TEXT NOT NULL CHECK (kind IN ('rest','csv')),
			config       JSONB NOT NULL DEFAULT '{}',
			secret       TEXT NOT NULL DEFAULT '',
			mapping      JSONB NOT NULL DEFAULT '{}',
			interval_s   INT NOT NULL DEFAULT 0 CHECK (interval_s = 0 OR interval_s >= 60),
			enabled      BOOLEAN NOT NULL DEFAULT TRUE,
			last_run_at  TIMESTAMPTZ,
			last_status  TEXT NOT NULL DEFAULT '',
			last_error   TEXT NOT NULL DEFAULT '',
			created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`,
		// What a connector imported: the same external record imported twice
		// is recognized by its reference and its content hash.
		`CREATE TABLE IF NOT EXISTS erp_imports (
			connector_id INT NOT NULL REFERENCES erp_connectors(id) ON DELETE CASCADE,
			external_ref TEXT NOT NULL,
			org_id       INT NOT NULL,
			order_id     BIGINT REFERENCES production_orders(id) ON DELETE SET NULL,
			hash         TEXT NOT NULL,
			imported_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (connector_id, external_ref)
		)`,
		// The confirmations a connector sent or exported: once per order.
		`CREATE TABLE IF NOT EXISTS erp_confirmations (
			connector_id INT NOT NULL REFERENCES erp_connectors(id) ON DELETE CASCADE,
			order_id     BIGINT NOT NULL REFERENCES production_orders(id) ON DELETE CASCADE,
			org_id       INT NOT NULL,
			payload      JSONB NOT NULL DEFAULT '{}',
			sent_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (connector_id, order_id)
		)`,
		`CREATE TABLE IF NOT EXISTS erp_runs (
			id           BIGSERIAL PRIMARY KEY,
			org_id       INT NOT NULL,
			connector_id INT NOT NULL REFERENCES erp_connectors(id) ON DELETE CASCADE,
			direction    TEXT NOT NULL CHECK (direction IN ('import','export')),
			started_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			created      INT NOT NULL DEFAULT 0,
			updated      INT NOT NULL DEFAULT 0,
			skipped      INT NOT NULL DEFAULT 0,
			errors       INT NOT NULL DEFAULT 0,
			detail       TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_erp_runs_connector ON erp_runs (connector_id, started_at DESC)`,

		// A routing executed step by step: one row per operation of an
		// order, with its machine, standards, state and quantities.
		`CREATE TABLE IF NOT EXISTS production_order_operations (
			id           BIGSERIAL PRIMARY KEY,
			org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			order_id     BIGINT NOT NULL REFERENCES production_orders(id) ON DELETE CASCADE,
			position     INT NOT NULL,
			seq          INT NOT NULL,
			stage        INT NOT NULL,
			name         TEXT NOT NULL DEFAULT '',
			work_center  TEXT NOT NULL DEFAULT '',
			asset_id     INT REFERENCES assets(id) ON DELETE SET NULL,
			setup_time_s DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (setup_time_s >= 0),
			run_time_s   DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (run_time_s >= 0),
			quantity     DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (quantity >= 0),
			status       TEXT NOT NULL DEFAULT 'pending'
				CHECK (status IN ('pending','ready','running','paused','completed')),
			good_qty     DOUBLE PRECISION NOT NULL DEFAULT 0,
			scrap_qty    DOUBLE PRECISION NOT NULL DEFAULT 0,
			good_tag_id  INT REFERENCES tags(id) ON DELETE SET NULL,
			total_tag_id INT REFERENCES tags(id) ON DELETE SET NULL,
			scrap_tag_id INT REFERENCES tags(id) ON DELETE SET NULL,
			counter_max  DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (counter_max >= 0),
			external_ref TEXT NOT NULL DEFAULT '',
			started_at   TIMESTAMPTZ,
			completed_at TIMESTAMPTZ,
			created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (order_id, position)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_order_operations_org ON production_order_operations (org_id, order_id)`,
		`CREATE INDEX IF NOT EXISTS idx_order_operations_asset ON production_order_operations (asset_id, status)`,
		`CREATE TABLE IF NOT EXISTS production_operation_counters (
			operation_id BIGINT NOT NULL REFERENCES production_order_operations(id) ON DELETE CASCADE,
			role         TEXT NOT NULL CHECK (role IN ('good','total','scrap')),
			tag_id       INT NOT NULL,
			last_value   DOUBLE PRECISION,
			accumulated  DOUBLE PRECISION NOT NULL DEFAULT 0,
			resets       INT NOT NULL DEFAULT 0,
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (operation_id, role)
		)`,
		// The counters of a machine: what an operation counts with there
		// when its routing and its order give none (a plan moved it).
		`CREATE TABLE IF NOT EXISTS machine_counters (
			asset_id     INT PRIMARY KEY REFERENCES assets(id) ON DELETE CASCADE,
			org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			good_tag_id  INT REFERENCES tags(id) ON DELETE SET NULL,
			total_tag_id INT REFERENCES tags(id) ON DELETE SET NULL,
			scrap_tag_id INT REFERENCES tags(id) ON DELETE SET NULL,
			counter_max  DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (counter_max >= 0),
			updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_machine_counters_org ON machine_counters (org_id)`,
		`ALTER TABLE order_events ADD COLUMN IF NOT EXISTS operation_id BIGINT REFERENCES production_order_operations(id) ON DELETE CASCADE`,
		// A counter that went down, waiting for the reading that says
		// whether it was reset or misread (mes.CounterState).
		`ALTER TABLE production_order_counters ADD COLUMN IF NOT EXISTS suspect_value DOUBLE PRECISION`,
		`ALTER TABLE production_operation_counters ADD COLUMN IF NOT EXISTS suspect_value DOUBLE PRECISION`,
		`ALTER TABLE production_order_counters ADD COLUMN IF NOT EXISTS before_value DOUBLE PRECISION`,
		`ALTER TABLE production_operation_counters ADD COLUMN IF NOT EXISTS before_value DOUBLE PRECISION`,
		// The id a client gave a quantity entered by hand: sent again (the
		// answer was lost), it is recorded once.
		`ALTER TABLE order_events ADD COLUMN IF NOT EXISTS client_id TEXT`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_order_events_client ON order_events (org_id, client_id) WHERE client_id IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS idx_order_events_operation ON order_events (operation_id, at) WHERE operation_id IS NOT NULL`,
		`ALTER TABLE downtime_events ADD COLUMN IF NOT EXISTS operation_id BIGINT REFERENCES production_order_operations(id) ON DELETE SET NULL`,
		// The confirmations of single operations (once per operation), and
		// the id the ERP gave each confirmation (SAP: the confirmation
		// group and counter).
		`CREATE TABLE IF NOT EXISTS erp_operation_confirmations (
			connector_id INT NOT NULL REFERENCES erp_connectors(id) ON DELETE CASCADE,
			operation_id BIGINT NOT NULL REFERENCES production_order_operations(id) ON DELETE CASCADE,
			org_id       INT NOT NULL,
			payload      JSONB NOT NULL DEFAULT '{}',
			external_id  TEXT NOT NULL DEFAULT '',
			sent_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (connector_id, operation_id)
		)`,
		`ALTER TABLE erp_confirmations ADD COLUMN IF NOT EXISTS external_id TEXT NOT NULL DEFAULT ''`,
		// Where a claimed confirmation is: being sent, sent (the ERP said
		// so), or unknown (the request may have reached the ERP and no
		// answer came back). Only "sent" and "unknown" rows survive a run;
		// neither is sent again on its own (at most once): an unknown one is
		// checked in the ERP and requeued by hand (docs/modules/MES.md).
		`ALTER TABLE erp_confirmations ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'sent'
			CHECK (status IN ('sending','sent','unknown'))`,
		`ALTER TABLE erp_operation_confirmations ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'sent'
			CHECK (status IN ('sending','sent','unknown'))`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: MES migration: %v", err)
		}
	}
	// Widened checks: order events of operations, SAP, Dynamics and Odoo connectors.
	widenCheck(ctx, db, "order_events", "order_events_kind_check", "'operation'",
		`CHECK (kind IN ('status','quantity','note','operation'))`)
	widenCheck(ctx, db, "erp_connectors", "erp_connectors_kind_check", "'odoo'",
		`CHECK (kind IN ('rest','csv','sap','dynamics','odoo'))`)
	// A connector's second secret (an API key header, the password of an
	// OAuth2 password grant), encrypted as the first.
	if _, err := db.ExecContext(ctx, `ALTER TABLE erp_connectors ADD COLUMN IF NOT EXISTS secret2 TEXT NOT NULL DEFAULT ''`); err != nil {
		log.Printf("Warning: MES migration erp_connectors.secret2: %v", err)
	}
	// Downtime nobody justified is a loss of its own in the OEE loss tree.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO oee_loss_categories (code, loss_pillar, display_label, color)
		VALUES ('unjustified_stop', 'availability', 'Fermi non giustificati', '#64748b')
		ON CONFLICT (code) DO NOTHING`); err != nil {
		log.Printf("Warning: MES loss category: %v", err)
	}
	// Downtime events feed the OEE loss tree as their own kind of record.
	var def string
	_ = db.QueryRowContext(ctx, `
		SELECT COALESCE(pg_get_constraintdef(oid), '') FROM pg_constraint
		WHERE conrelid = 'oee_loss_events'::regclass AND conname = 'oee_loss_events_source_check'`).Scan(&def)
	if def != "" && !strings.Contains(def, "downtime") {
		if _, err := db.ExecContext(ctx, `ALTER TABLE oee_loss_events DROP CONSTRAINT oee_loss_events_source_check,
			ADD CONSTRAINT oee_loss_events_source_check CHECK (source IN ('alarm','maintenance','no_run_tag','downtime'))`); err != nil {
			log.Printf("Warning: MES loss events kind: %v", err)
		}
	}
}

// widenCheck replaces a CHECK constraint that does not contain want yet:
// idempotent, a no-op once done (and on a table without the constraint).
func widenCheck(ctx context.Context, db *sql.DB, table, name, want, check string) {
	var def string
	_ = db.QueryRowContext(ctx, `SELECT COALESCE(pg_get_constraintdef(oid), '') FROM pg_constraint
		WHERE conrelid = $1::regclass AND conname = $2`, table, name).Scan(&def)
	if def == "" || strings.Contains(def, want) {
		return
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE `+table+` DROP CONSTRAINT `+name+`, ADD CONSTRAINT `+name+` `+check); err != nil {
		log.Printf("Warning: MES migration %s: %v", name, err)
	}
}
