package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateBatch creates the tables of ISA-88 batch control (docs/modules/BATCH.md):
// equipment classes and their units, master recipes and their versions
// with the workflow's history, batches with their parameters and phases,
// the electronic batch record (append-only, chained by hash), deviations
// and the materials recorded against lots. Every table carries org_id; the
// batch record has no foreign key on purpose: nothing deletes it.
// Idempotent: run at every start from runAutoMigrations, after the MES.
func MigrateBatch(ctx context.Context, db *sql.DB) {
	for _, q := range batchTables {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("[DB] batch: %v\n%s", err, firstLine(q))
		}
	}
}

var batchTables = []string{
	`CREATE TABLE IF NOT EXISTS batch_equipment_classes (
		id          SERIAL PRIMARY KEY,
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name        TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		description TEXT NOT NULL DEFAULT '',
		tag_keys    JSONB NOT NULL DEFAULT '[]',
		created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, name)
	)`,
	// A unit of a class: one of the organization's machines, with the tag
	// each of the class's keys means on it.
	`CREATE TABLE IF NOT EXISTS batch_equipment_units (
		class_id INT NOT NULL REFERENCES batch_equipment_classes(id) ON DELETE CASCADE,
		asset_id INT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
		org_id   INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		tags     JSONB NOT NULL DEFAULT '{}',
		PRIMARY KEY (class_id, asset_id)
	)`,
	`CREATE TABLE IF NOT EXISTS batch_recipes (
		id          SERIAL PRIMARY KEY,
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		code        TEXT NOT NULL CHECK (length(code) BETWEEN 1 AND 80),
		name        TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		product     TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL DEFAULT '',
		created_by  TEXT NOT NULL DEFAULT '',
		created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, code)
	)`,
	`CREATE TABLE IF NOT EXISTS batch_recipe_versions (
		id            BIGSERIAL PRIMARY KEY,
		org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		recipe_id     INT NOT NULL REFERENCES batch_recipes(id) ON DELETE CASCADE,
		version       INT NOT NULL CHECK (version > 0),
		status        TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','review','approved','obsolete')),
		procedure     JSONB NOT NULL DEFAULT '{}',
		batch_size    DOUBLE PRECISION NOT NULL DEFAULT 1 CHECK (batch_size > 0),
		uom           TEXT NOT NULL DEFAULT 'kg',
		notes         TEXT NOT NULL DEFAULT '',
		content_hash  TEXT NOT NULL DEFAULT '',
		created_by    TEXT NOT NULL DEFAULT '',
		author_id     INT,
		created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		submitted_by  TEXT NOT NULL DEFAULT '',
		submitted_at  TIMESTAMPTZ,
		approved_by   TEXT NOT NULL DEFAULT '',
		approved_at   TIMESTAMPTZ,
		signature_id  BIGINT,
		obsoleted_at  TIMESTAMPTZ,
		UNIQUE (recipe_id, version)
	)`,
	// One approved version per recipe at a time.
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_batch_recipe_versions_approved ON batch_recipe_versions (recipe_id) WHERE status = 'approved'`,
	`CREATE TABLE IF NOT EXISTS batch_recipe_history (
		id           BIGSERIAL PRIMARY KEY,
		org_id       INT NOT NULL,
		version_id   BIGINT NOT NULL,
		action       TEXT NOT NULL,
		from_status  TEXT NOT NULL DEFAULT '',
		to_status    TEXT NOT NULL DEFAULT '',
		comment      TEXT NOT NULL DEFAULT '',
		content_hash TEXT NOT NULL DEFAULT '',
		signature_id BIGINT,
		by_user      TEXT NOT NULL DEFAULT '',
		at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_batch_recipe_history_version ON batch_recipe_history (version_id, at)`,
	`CREATE TABLE IF NOT EXISTS batches (
		id                   BIGSERIAL PRIMARY KEY,
		org_id               INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		code                 TEXT NOT NULL CHECK (length(code) BETWEEN 1 AND 80),
		recipe_id            INT NOT NULL REFERENCES batch_recipes(id),
		version_id           BIGINT NOT NULL REFERENCES batch_recipe_versions(id),
		order_id             BIGINT REFERENCES production_orders(id) ON DELETE SET NULL,
		status               TEXT NOT NULL DEFAULT 'idle'
			CHECK (status IN ('idle','running','held','paused','stopping','aborting','complete','stopped','aborted')),
		size                 DOUBLE PRECISION NOT NULL CHECK (size > 0),
		uom                  TEXT NOT NULL DEFAULT '',
		control_recipe       JSONB NOT NULL DEFAULT '{}',
		units                JSONB NOT NULL DEFAULT '{}',
		planned_start        TIMESTAMPTZ,
		created_by           TEXT NOT NULL DEFAULT '',
		created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		started_by           TEXT NOT NULL DEFAULT '',
		started_by_id        INT,
		started_at           TIMESTAMPTZ,
		ended_at             TIMESTAMPTZ,
		released_by          TEXT NOT NULL DEFAULT '',
		released_at          TIMESTAMPTZ,
		release_signature_id BIGINT,
		ebr_seq              INT NOT NULL DEFAULT 0,
		ebr_hash             TEXT NOT NULL DEFAULT '',
		updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, code)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_batches_status ON batches (org_id, status)`,
	`CREATE INDEX IF NOT EXISTS idx_batches_order ON batches (order_id)`,
	`CREATE TABLE IF NOT EXISTS batch_parameters (
		batch_id  BIGINT NOT NULL REFERENCES batches(id) ON DELETE CASCADE,
		key       TEXT NOT NULL,
		name      TEXT NOT NULL DEFAULT '',
		unit      TEXT NOT NULL DEFAULT '',
		type      TEXT NOT NULL DEFAULT 'number',
		value     TEXT NOT NULL,
		default_value TEXT NOT NULL DEFAULT '',
		min_value DOUBLE PRECISION,
		max_value DOUBLE PRECISION,
		fixed     BOOLEAN NOT NULL DEFAULT false,
		source    TEXT NOT NULL DEFAULT 'default',
		PRIMARY KEY (batch_id, key)
	)`,
	`CREATE TABLE IF NOT EXISTS batch_phases (
		id               BIGSERIAL PRIMARY KEY,
		org_id           INT NOT NULL,
		batch_id         BIGINT NOT NULL REFERENCES batches(id) ON DELETE CASCADE,
		key              TEXT NOT NULL,
		name             TEXT NOT NULL,
		up_key           TEXT NOT NULL,
		up_name          TEXT NOT NULL,
		op_key           TEXT NOT NULL,
		op_name          TEXT NOT NULL,
		seq              INT NOT NULL,
		asset_id         INT,
		predecessors     TEXT[] NOT NULL DEFAULT '{}',
		definition       JSONB NOT NULL DEFAULT '{}',
		state            TEXT NOT NULL DEFAULT 'idle'
			CHECK (state IN ('idle','running','held','paused','stopping','aborting','complete','stopped','aborted')),
		download         TEXT NOT NULL DEFAULT 'none' CHECK (download IN ('none','pending','sending','done','failed')),
		download_claimed TIMESTAMPTZ,
		started_at       TIMESTAMPTZ,
		ended_at         TIMESTAMPTZ,
		run_since        TIMESTAMPTZ,
		run_seconds      DOUBLE PRECISION NOT NULL DEFAULT 0,
		timed_out        BOOLEAN NOT NULL DEFAULT false,
		records          JSONB NOT NULL DEFAULT '{}',
		confirmed_by     TEXT NOT NULL DEFAULT '',
		UNIQUE (batch_id, key)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_batch_phases_batch ON batch_phases (batch_id, seq)`,
	`CREATE TABLE IF NOT EXISTS batch_events (
		id         BIGSERIAL PRIMARY KEY,
		org_id     INT NOT NULL,
		batch_id   BIGINT NOT NULL,
		seq        INT NOT NULL,
		kind       TEXT NOT NULL,
		phase_key  TEXT NOT NULL DEFAULT '',
		by_user    TEXT NOT NULL DEFAULT '',
		at         TIMESTAMPTZ NOT NULL,
		data       JSONB NOT NULL DEFAULT '{}',
		prev_hash  TEXT NOT NULL,
		hash       TEXT NOT NULL,
		UNIQUE (batch_id, seq)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_batch_events_org ON batch_events (org_id, at)`,
	`CREATE OR REPLACE FUNCTION batch_record_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		RAISE EXCEPTION '% is append-only: % refused', TG_TABLE_NAME, TG_OP USING ERRCODE = '42501';
	END $$`,
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'batch_events_append_only' AND tgrelid = 'batch_events'::regclass) THEN
			CREATE TRIGGER batch_events_append_only BEFORE UPDATE OR DELETE ON batch_events
				FOR EACH ROW EXECUTE FUNCTION batch_record_append_only();
		END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'batch_recipe_history_append_only' AND tgrelid = 'batch_recipe_history'::regclass) THEN
			CREATE TRIGGER batch_recipe_history_append_only BEFORE UPDATE OR DELETE ON batch_recipe_history
				FOR EACH ROW EXECUTE FUNCTION batch_record_append_only();
		END IF;
	END $$`,
	`CREATE TABLE IF NOT EXISTS batch_deviations (
		id          BIGSERIAL PRIMARY KEY,
		org_id      INT NOT NULL,
		batch_id    BIGINT NOT NULL REFERENCES batches(id) ON DELETE CASCADE,
		phase_key   TEXT NOT NULL DEFAULT '',
		kind        TEXT NOT NULL,
		severity    TEXT NOT NULL DEFAULT 'minor' CHECK (severity IN ('minor','major','critical')),
		description TEXT NOT NULL,
		status      TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','closed')),
		opened_by   TEXT NOT NULL DEFAULT '',
		opened_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		closed_by   TEXT NOT NULL DEFAULT '',
		closed_at   TIMESTAMPTZ,
		resolution  TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_batch_deviations_batch ON batch_deviations (batch_id)`,
	`CREATE INDEX IF NOT EXISTS idx_batch_deviations_open ON batch_deviations (org_id) WHERE status = 'open'`,
	`CREATE TABLE IF NOT EXISTS batch_materials (
		id           BIGSERIAL PRIMARY KEY,
		org_id       INT NOT NULL,
		batch_id     BIGINT NOT NULL REFERENCES batches(id) ON DELETE CASCADE,
		material_key TEXT NOT NULL,
		direction    TEXT NOT NULL CHECK (direction IN ('input','output')),
		lot_id       BIGINT,
		lot_code     TEXT NOT NULL,
		article      TEXT NOT NULL DEFAULT '',
		quantity     DOUBLE PRECISION NOT NULL,
		uom          TEXT NOT NULL DEFAULT '',
		phase_key    TEXT NOT NULL DEFAULT '',
		link_id      BIGINT,
		by_user      TEXT NOT NULL DEFAULT '',
		at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_batch_materials_batch ON batch_materials (batch_id)`,
	`CREATE INDEX IF NOT EXISTS idx_batch_materials_lot ON batch_materials (lot_id)`,
}
