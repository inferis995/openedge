package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateQualityLabor creates the tables of two modules (docs/modules/QUALITY_NC.md,
// docs/modules/LABOR.md):
//
//   - quality_nc: non-conformities with their defects, disposition lines,
//     attachments and history; the defect catalog; CAPA with their
//     non-conformities, root cause analysis (5 Whys, Ishikawa) and actions;
//     the people with a quality role.
//   - labor: operators (users or badge holders), roles with an hourly rate,
//     activities, the clock entries with the time each is credited under the
//     organization's split rule, and the corrections made by supervisors
//     (append-only).
//
// Every table carries org_id; every query of the stores filters on it.
// Idempotent: run at every start from runAutoMigrations, after the MES, the
// CMMS and the custom fields (NCs and CAPA carry custom fields; lots get the
// scrapped and returned states a disposition may leave them in).
func MigrateQualityLabor(ctx context.Context, db *sql.DB) {
	for _, q := range qualityTables {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: quality NC migration: %v", err)
		}
	}
	for _, q := range laborTables {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: labor migration: %v", err)
		}
	}
	// A lot scrapped or returned to its supplier by a disposition says so,
	// instead of a generic "blocked". The check is replaced only when it
	// lacks the two states (once).
	if _, err := db.ExecContext(ctx, `DO $$ BEGIN
		IF to_regclass('lots') IS NOT NULL AND NOT EXISTS (
			SELECT 1 FROM pg_constraint WHERE conrelid = 'lots'::regclass AND conname = 'lots_status_check'
			AND pg_get_constraintdef(oid) LIKE '%scrapped%') THEN
			ALTER TABLE lots DROP CONSTRAINT IF EXISTS lots_status_check;
			ALTER TABLE lots ADD CONSTRAINT lots_status_check
				CHECK (status IN ('available','consumed','quarantine','released','blocked','scrapped','returned'));
		END IF;
	END $$`); err != nil {
		log.Printf("Warning: lots states: %v", err)
	}
	// Custom fields on NCs and CAPA: the same column, index and trigger as
	// every record that carries them (MigrateCustomFields).
	for _, t := range []struct{ table, entity string }{{"quality_nc", "nonconformity"}, {"quality_capa", "capa"}} {
		var fn bool
		if err := db.QueryRowContext(ctx, `SELECT to_regproc('custom_field_values_sync') IS NOT NULL`).Scan(&fn); err != nil || !fn {
			break
		}
		for _, q := range []string{
			`CREATE INDEX IF NOT EXISTS idx_` + t.table + `_custom ON ` + t.table + ` USING GIN (custom jsonb_path_ops)`,
			`DO $$ BEGIN
				IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'trg_` + t.table + `_custom' AND tgrelid = '` + t.table + `'::regclass) THEN
					CREATE TRIGGER trg_` + t.table + `_custom AFTER INSERT OR DELETE OR UPDATE OF custom ON ` + t.table + `
						FOR EACH ROW EXECUTE FUNCTION custom_field_values_sync('` + t.entity + `');
				END IF;
			END $$`,
		} {
			if _, err := db.ExecContext(ctx, q); err != nil {
				log.Printf("Warning: custom fields on %s: %v", t.table, err)
			}
		}
	}
	// The record of corrections and an NC's history cannot be changed: a
	// correction of a correction is a new row. Rows go only with their
	// organization (its deletion cascades).
	for _, q := range []string{
		`CREATE OR REPLACE FUNCTION mes_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			RAISE EXCEPTION '% is append-only: % refused', TG_TABLE_NAME, TG_OP USING ERRCODE = '42501';
		END $$`,
		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'labor_entry_changes_append_only' AND tgrelid = 'labor_entry_changes'::regclass) THEN
				CREATE TRIGGER labor_entry_changes_append_only BEFORE UPDATE ON labor_entry_changes
					FOR EACH ROW EXECUTE FUNCTION mes_append_only();
			END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'quality_nc_events_append_only' AND tgrelid = 'quality_nc_events'::regclass) THEN
				CREATE TRIGGER quality_nc_events_append_only BEFORE UPDATE ON quality_nc_events
					FOR EACH ROW EXECUTE FUNCTION mes_append_only();
			END IF;
		END $$`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: labor corrections append-only: %v", err)
		}
	}
}

var qualityTables = []string{
	// Who has a role in these modules besides the administrators: a quality
	// manager (disposition, CAPA, the catalog) or a labor supervisor (the
	// entries of an area, or of the whole organization with no area).
	`CREATE TABLE IF NOT EXISTS mes_user_roles (
		id       SERIAL PRIMARY KEY,
		org_id   INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		user_id  INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		role     TEXT NOT NULL CHECK (role IN ('quality_manager','labor_supervisor')),
		area_id  INT REFERENCES areas(id) ON DELETE CASCADE,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_mes_user_roles ON mes_user_roles (org_id, user_id, role, COALESCE(area_id, 0))`,
	`CREATE TABLE IF NOT EXISTS quality_nc_settings (
		org_id     INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
		settings   JSONB NOT NULL DEFAULT '{}',
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	// The defect catalog: a code, a name and the 6M category it belongs to
	// (what the Ishikawa diagram and the Pareto group by).
	`CREATE TABLE IF NOT EXISTS quality_defect_codes (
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
	)`,
	`CREATE TABLE IF NOT EXISTS quality_nc (
		id               BIGSERIAL PRIMARY KEY,
		org_id           INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		number           TEXT NOT NULL,
		title            TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
		description      TEXT NOT NULL DEFAULT '',
		source           TEXT NOT NULL CHECK (source IN ('spc','sample_failed','lot_quarantine','operator','customer','supplier','audit','internal')),
		source_ref       TEXT NOT NULL DEFAULT '',
		dedupe_key       TEXT NOT NULL DEFAULT '',
		severity         TEXT NOT NULL DEFAULT 'major' CHECK (severity IN ('minor','major','critical')),
		status           TEXT NOT NULL DEFAULT 'open'
			CHECK (status IN ('open','investigating','disposition','approved','closed','cancelled')),
		order_id         BIGINT REFERENCES production_orders(id) ON DELETE SET NULL,
		operation_id     BIGINT REFERENCES production_order_operations(id) ON DELETE SET NULL,
		lot_id           BIGINT REFERENCES lots(id) ON DELETE SET NULL,
		asset_id         INT REFERENCES assets(id) ON DELETE SET NULL,
		characteristic_id INT REFERENCES quality_characteristics(id) ON DELETE SET NULL,
		sample_id        BIGINT,
		article          TEXT NOT NULL DEFAULT '',
		supplier         TEXT NOT NULL DEFAULT '',
		customer         TEXT NOT NULL DEFAULT '',
		qty_affected     DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (qty_affected >= 0),
		uom              TEXT NOT NULL DEFAULT 'pz',
		unit_cost        DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (unit_cost >= 0),
		other_cost       DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (other_cost >= 0),
		containment      TEXT NOT NULL DEFAULT '',
		owner_id         INT REFERENCES users(id) ON DELETE SET NULL,
		due_at           TIMESTAMPTZ,
		occurrences      INT NOT NULL DEFAULT 1,
		last_occurred_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		proposed_by_id   INT,
		approved_by      TEXT NOT NULL DEFAULT '',
		approved_at      TIMESTAMPTZ,
		approval_signature_id BIGINT,
		lot_effect       JSONB,
		closed_by        TEXT NOT NULL DEFAULT '',
		closed_at        TIMESTAMPTZ,
		notified_due_at  TIMESTAMPTZ,
		escalated_at     TIMESTAMPTZ,
		created_by       TEXT NOT NULL DEFAULT '',
		created_by_id    INT,
		created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		custom           JSONB NOT NULL DEFAULT '{}',
		UNIQUE (org_id, number)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_quality_nc_status ON quality_nc (org_id, status, created_at DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_quality_nc_lot ON quality_nc (lot_id) WHERE lot_id IS NOT NULL`,
	`CREATE INDEX IF NOT EXISTS idx_quality_nc_due ON quality_nc (due_at) WHERE status NOT IN ('closed','cancelled')`,
	// One open NC per cause: a characteristic out of control, a failed
	// sampling, a lot put in quarantine. A new occurrence adds to it.
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_quality_nc_dedupe ON quality_nc (org_id, dedupe_key)
		WHERE dedupe_key <> '' AND status NOT IN ('closed','cancelled')`,
	`CREATE TABLE IF NOT EXISTS quality_nc_defects (
		nc_id     BIGINT NOT NULL REFERENCES quality_nc(id) ON DELETE CASCADE,
		defect_id INT NOT NULL REFERENCES quality_defect_codes(id),
		qty       DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (qty >= 0),
		PRIMARY KEY (nc_id, defect_id)
	)`,
	`CREATE TABLE IF NOT EXISTS quality_nc_dispositions (
		id         BIGSERIAL PRIMARY KEY,
		nc_id      BIGINT NOT NULL REFERENCES quality_nc(id) ON DELETE CASCADE,
		org_id     INT NOT NULL,
		decision   TEXT NOT NULL CHECK (decision IN ('use_as_is','rework','repair','scrap','return_to_supplier')),
		qty        DOUBLE PRECISION NOT NULL CHECK (qty >= 0),
		cost       DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (cost >= 0),
		notes      TEXT NOT NULL DEFAULT '',
		created_by TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_quality_nc_dispositions ON quality_nc_dispositions (nc_id)`,
	// Photos and documents of an NC, a CAPA or a CAPA action.
	`CREATE TABLE IF NOT EXISTS quality_attachments (
		id           BIGSERIAL PRIMARY KEY,
		org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		entity       TEXT NOT NULL CHECK (entity IN ('nc','capa','action')),
		record_id    BIGINT NOT NULL,
		filename     TEXT NOT NULL DEFAULT '',
		content_type TEXT NOT NULL,
		size         INT NOT NULL,
		data         BYTEA NOT NULL,
		uploaded_by  TEXT NOT NULL DEFAULT '',
		uploaded_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_quality_attachments ON quality_attachments (org_id, entity, record_id)`,
	`CREATE TABLE IF NOT EXISTS quality_nc_events (
		id         BIGSERIAL PRIMARY KEY,
		nc_id      BIGINT NOT NULL REFERENCES quality_nc(id) ON DELETE CASCADE,
		org_id     INT NOT NULL,
		at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		by_user    TEXT NOT NULL DEFAULT '',
		action     TEXT NOT NULL,
		from_status TEXT NOT NULL DEFAULT '',
		to_status  TEXT NOT NULL DEFAULT '',
		note       TEXT NOT NULL DEFAULT '',
		details    JSONB
	)`,
	`CREATE INDEX IF NOT EXISTS idx_quality_nc_events ON quality_nc_events (nc_id, at)`,
	`CREATE TABLE IF NOT EXISTS quality_capa (
		id                   BIGSERIAL PRIMARY KEY,
		org_id               INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		number               TEXT NOT NULL,
		title                TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
		kind                 TEXT NOT NULL DEFAULT 'corrective' CHECK (kind IN ('corrective','preventive')),
		status               TEXT NOT NULL DEFAULT 'open'
			CHECK (status IN ('open','analysis','actions','verification','closed','cancelled')),
		problem              TEXT NOT NULL DEFAULT '',
		team                 JSONB NOT NULL DEFAULT '[]',
		containment          TEXT NOT NULL DEFAULT '',
		whys                 JSONB NOT NULL DEFAULT '[]',
		ishikawa             JSONB NOT NULL DEFAULT '{}',
		root_cause           TEXT NOT NULL DEFAULT '',
		owner_id             INT REFERENCES users(id) ON DELETE SET NULL,
		due_at               TIMESTAMPTZ,
		effectiveness_days   INT NOT NULL DEFAULT 30 CHECK (effectiveness_days BETWEEN 0 AND 730),
		effectiveness_due_at TIMESTAMPTZ,
		effectiveness_result TEXT NOT NULL DEFAULT '' CHECK (effectiveness_result IN ('','effective','not_effective')),
		effectiveness_notes  TEXT NOT NULL DEFAULT '',
		effectiveness_by     TEXT NOT NULL DEFAULT '',
		effectiveness_at     TIMESTAMPTZ,
		effectiveness_notified_at TIMESTAMPTZ,
		recognition          TEXT NOT NULL DEFAULT '',
		close_signature_id   BIGINT,
		closed_by            TEXT NOT NULL DEFAULT '',
		closed_at            TIMESTAMPTZ,
		notified_due_at      TIMESTAMPTZ,
		escalated_at         TIMESTAMPTZ,
		created_by           TEXT NOT NULL DEFAULT '',
		created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		custom               JSONB NOT NULL DEFAULT '{}',
		UNIQUE (org_id, number)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_quality_capa_status ON quality_capa (org_id, status, created_at DESC)`,
	`CREATE TABLE IF NOT EXISTS quality_capa_nc (
		capa_id BIGINT NOT NULL REFERENCES quality_capa(id) ON DELETE CASCADE,
		nc_id   BIGINT NOT NULL REFERENCES quality_nc(id) ON DELETE CASCADE,
		PRIMARY KEY (capa_id, nc_id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_quality_capa_nc_nc ON quality_capa_nc (nc_id)`,
	`CREATE TABLE IF NOT EXISTS quality_capa_actions (
		id              BIGSERIAL PRIMARY KEY,
		capa_id         BIGINT NOT NULL REFERENCES quality_capa(id) ON DELETE CASCADE,
		org_id          INT NOT NULL,
		kind            TEXT NOT NULL CHECK (kind IN ('containment','corrective','preventive')),
		description     TEXT NOT NULL CHECK (length(description) BETWEEN 1 AND 2000),
		owner_id        INT REFERENCES users(id) ON DELETE SET NULL,
		due_at          TIMESTAMPTZ,
		status          TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','done','cancelled')),
		evidence        TEXT NOT NULL DEFAULT '',
		done_by         TEXT NOT NULL DEFAULT '',
		done_at         TIMESTAMPTZ,
		notified_due_at TIMESTAMPTZ,
		escalated_at    TIMESTAMPTZ,
		created_by      TEXT NOT NULL DEFAULT '',
		created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_quality_capa_actions ON quality_capa_actions (capa_id)`,
}

var laborTables = []string{
	`CREATE TABLE IF NOT EXISTS labor_settings (
		org_id     INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
		settings   JSONB NOT NULL DEFAULT '{}',
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE TABLE IF NOT EXISTS labor_roles (
		id          SERIAL PRIMARY KEY,
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		key         TEXT NOT NULL CHECK (key ~ '^[a-z][a-z0-9_]{0,39}$'),
		name        TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
		hourly_rate DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (hourly_rate >= 0),
		UNIQUE (org_id, key)
	)`,
	// An operator is a user of the organization, or a person with a badge
	// and no login (clocked at a shared panel by the badge).
	`CREATE TABLE IF NOT EXISTS labor_operators (
		id          SERIAL PRIMARY KEY,
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		user_id     INT REFERENCES users(id) ON DELETE SET NULL,
		name        TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		badge       TEXT,
		role_id     INT REFERENCES labor_roles(id) ON DELETE SET NULL,
		area_id     INT REFERENCES areas(id) ON DELETE SET NULL,
		hourly_rate DOUBLE PRECISION CHECK (hourly_rate >= 0),
		active      BOOLEAN NOT NULL DEFAULT TRUE,
		created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_labor_operators_user ON labor_operators (org_id, user_id) WHERE user_id IS NOT NULL`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_labor_operators_badge ON labor_operators (org_id, badge) WHERE badge IS NOT NULL`,
	`CREATE TABLE IF NOT EXISTS labor_activities (
		id         SERIAL PRIMARY KEY,
		org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		code       TEXT NOT NULL CHECK (code ~ '^[a-z][a-z0-9_]{0,39}$'),
		name       TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
		kind       TEXT NOT NULL CHECK (kind IN ('direct','setup','indirect')),
		target     TEXT NOT NULL DEFAULT 'none' CHECK (target IN ('operation','order','work_order','none')),
		active     BOOLEAN NOT NULL DEFAULT TRUE,
		position   INT NOT NULL DEFAULT 0,
		UNIQUE (org_id, code)
	)`,
	`CREATE TABLE IF NOT EXISTS labor_entries (
		id           BIGSERIAL PRIMARY KEY,
		org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		operator_id  INT NOT NULL REFERENCES labor_operators(id),
		activity_id  INT NOT NULL REFERENCES labor_activities(id),
		kind         TEXT NOT NULL CHECK (kind IN ('direct','setup','indirect')),
		order_id     BIGINT REFERENCES production_orders(id) ON DELETE SET NULL,
		operation_id BIGINT REFERENCES production_order_operations(id) ON DELETE SET NULL,
		work_order_id BIGINT,
		asset_id     INT REFERENCES assets(id) ON DELETE SET NULL,
		area_id      INT REFERENCES areas(id) ON DELETE SET NULL,
		start_at     TIMESTAMPTZ NOT NULL,
		end_at       TIMESTAMPTZ,
		allocated_s  DOUBLE PRECISION,
		source       TEXT NOT NULL DEFAULT 'api',
		auto_stopped BOOLEAN NOT NULL DEFAULT FALSE,
		stop_reason  TEXT NOT NULL DEFAULT '',
		shift_id     INT,
		shift_end    TIMESTAMPTZ,
		warned_at    TIMESTAMPTZ,
		voided       BOOLEAN NOT NULL DEFAULT FALSE,
		corrected    BOOLEAN NOT NULL DEFAULT FALSE,
		note         TEXT NOT NULL DEFAULT '',
		created_by   TEXT NOT NULL DEFAULT '',
		created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		CHECK (end_at IS NULL OR end_at >= start_at)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_labor_entries_operator ON labor_entries (operator_id, start_at)`,
	`CREATE INDEX IF NOT EXISTS idx_labor_entries_org ON labor_entries (org_id, start_at)`,
	`CREATE INDEX IF NOT EXISTS idx_labor_entries_operation ON labor_entries (operation_id) WHERE operation_id IS NOT NULL`,
	`CREATE INDEX IF NOT EXISTS idx_labor_entries_order ON labor_entries (order_id) WHERE order_id IS NOT NULL`,
	`CREATE INDEX IF NOT EXISTS idx_labor_entries_open ON labor_entries (org_id) WHERE end_at IS NULL AND NOT voided`,
	// One open entry per operator and target: clocking twice on the same
	// operation is the same clocking.
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_labor_entries_one_open ON labor_entries
		(operator_id, activity_id, COALESCE(order_id, 0), COALESCE(operation_id, 0), COALESCE(work_order_id, 0))
		WHERE end_at IS NULL AND NOT voided`,
	`CREATE TABLE IF NOT EXISTS labor_entry_changes (
		id        BIGSERIAL PRIMARY KEY,
		org_id    INT NOT NULL,
		entry_id  BIGINT NOT NULL REFERENCES labor_entries(id) ON DELETE CASCADE,
		at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		by_user   TEXT NOT NULL DEFAULT '',
		action    TEXT NOT NULL CHECK (action IN ('create','correct','void')),
		reason    TEXT NOT NULL CHECK (length(reason) BETWEEN 3 AND 500),
		before    JSONB,
		after     JSONB
	)`,
	`CREATE INDEX IF NOT EXISTS idx_labor_entry_changes ON labor_entry_changes (entry_id, at)`,
}
