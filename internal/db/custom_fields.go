package db

import (
	"context"
	"fmt"
	"log"
	"strings"
)

// customFieldTables are the tables whose records carry custom fields
// (internal/customfields: the entity registry), with their entity key.
var customFieldTables = []struct{ table, entity string }{
	{"production_orders", "production_order"},
	{"production_order_operations", "order_operation"},
	{"lots", "lot"},
	{"assets", "machine"},
	{"articles", "article"},
	{"cmms_assets", "cmms_asset"},
	{"cmms_work_orders", "work_order"},
	{"downtime_events", "downtime_event"},
	{"quality_samples", "quality_sample"},
}

// MigrateCustomFields creates the custom fields engine (docs/modules/CUSTOM_FIELDS.md):
// the item master (articles), the definitions with their versions, the
// `custom` JSONB column on every record that can carry fields with a GIN
// index (equality and containment filters), and custom_field_values, a
// typed copy of the scalar values kept by a trigger, whose B-tree and
// trigram indexes serve range filters, sorting and search. Idempotent; run
// after the MES and the CMMS tables exist.
func MigrateCustomFields(ctx context.Context, db Execer) {
	for _, q := range []string{
		// A minimal item master: the MES had only item codes on orders and
		// lots. Generic on purpose: what a company needs beyond code, name
		// and unit it adds as custom fields.
		`CREATE TABLE IF NOT EXISTS articles (
			id          SERIAL PRIMARY KEY,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			code        TEXT NOT NULL CHECK (length(code) BETWEEN 1 AND 80),
			name        TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			uom         TEXT NOT NULL DEFAULT 'pz',
			active      BOOLEAN NOT NULL DEFAULT TRUE,
			custom      JSONB NOT NULL DEFAULT '{}',
			created_by  TEXT NOT NULL DEFAULT '',
			created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, code)
		)`,
		// The article's GTIN on 14 digits (docs/modules/GS1.md), unique in the
		// organization.
		`ALTER TABLE articles ADD COLUMN IF NOT EXISTS gtin TEXT NOT NULL DEFAULT ''`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_articles_gtin ON articles (org_id, gtin) WHERE gtin <> ''`,
		// One row per field of an organization's entity type. The key is
		// what the values are stored under and never changes; the rest of
		// the definition (labels, rules, options) is the JSON document.
		// A deleted field keeps its row (deleted_at): its key cannot be
		// taken again, and restoring it brings its values back.
		`CREATE TABLE IF NOT EXISTS custom_field_definitions (
			id          BIGSERIAL PRIMARY KEY,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			entity      TEXT NOT NULL,
			key         TEXT NOT NULL CHECK (key ~ '^[a-z][a-z0-9_]{0,39}$'),
			label       TEXT NOT NULL,
			type        TEXT NOT NULL,
			definition  JSONB NOT NULL DEFAULT '{}',
			position    INT NOT NULL DEFAULT 0,
			version     INT NOT NULL DEFAULT 1,
			created_by  TEXT NOT NULL DEFAULT '',
			created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			deleted_at  TIMESTAMPTZ,
			deleted_by  TEXT NOT NULL DEFAULT '',
			UNIQUE (org_id, entity, key)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_cf_definitions_active ON custom_field_definitions (org_id, entity, position) WHERE deleted_at IS NULL`,
		// Every change of a definition, as it was after the change.
		`CREATE TABLE IF NOT EXISTS custom_field_definition_versions (
			definition_id BIGINT NOT NULL REFERENCES custom_field_definitions(id) ON DELETE CASCADE,
			version       INT NOT NULL,
			org_id        INT NOT NULL,
			action        TEXT NOT NULL CHECK (action IN ('create','update','delete','restore')),
			snapshot      JSONB NOT NULL,
			changed_by    TEXT NOT NULL DEFAULT '',
			changed_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (definition_id, version)
		)`,
		// The scalar values, typed, one row per record and key (one per
		// option of a multiple choice): kept by the trigger below, never
		// written by the application.
		`CREATE TABLE IF NOT EXISTS custom_field_values (
			org_id    INT NOT NULL,
			entity    TEXT NOT NULL,
			record_id BIGINT NOT NULL,
			key       TEXT NOT NULL,
			num       DOUBLE PRECISION,
			txt       TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_cf_values_num ON custom_field_values (org_id, entity, key, num) WHERE num IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS idx_cf_values_txt ON custom_field_values (org_id, entity, key, txt) WHERE txt IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS idx_cf_values_record ON custom_field_values (entity, record_id)`,
		`CREATE OR REPLACE FUNCTION custom_field_values_sync() RETURNS trigger LANGUAGE plpgsql AS $$
		DECLARE
			ent TEXT := TG_ARGV[0];
		BEGIN
			IF TG_OP = 'DELETE' THEN
				DELETE FROM custom_field_values WHERE entity = ent AND record_id = OLD.id;
				RETURN OLD;
			END IF;
			IF TG_OP = 'UPDATE' THEN
				IF NEW.custom IS NOT DISTINCT FROM OLD.custom THEN
					RETURN NEW;
				END IF;
				DELETE FROM custom_field_values WHERE entity = ent AND record_id = NEW.id;
			END IF;
			IF NEW.custom IS NULL OR NEW.custom = '{}'::jsonb THEN
				RETURN NEW;
			END IF;
			INSERT INTO custom_field_values (org_id, entity, record_id, key, num, txt)
			SELECT NEW.org_id, ent, NEW.id, e.key,
				CASE jsonb_typeof(e.value) WHEN 'number' THEN (e.value #>> '{}')::double precision END,
				CASE jsonb_typeof(e.value) WHEN 'string' THEN left(e.value #>> '{}', 500)
					WHEN 'boolean' THEN e.value #>> '{}' END
			FROM jsonb_each(NEW.custom) e
			WHERE jsonb_typeof(e.value) IN ('number', 'string', 'boolean')
			UNION ALL
			SELECT NEW.org_id, ent, NEW.id, e.key, NULL, left(a.v, 500)
			FROM jsonb_each(NEW.custom) e CROSS JOIN LATERAL jsonb_array_elements_text(e.value) a(v)
			WHERE jsonb_typeof(e.value) = 'array';
			RETURN NEW;
		END $$`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: custom fields migration: %v", err)
		}
	}
	for _, t := range customFieldTables {
		// A table of a part not migrated here (a test's schema) is skipped.
		var exists bool
		if err := db.QueryRowContext(ctx, `SELECT to_regclass($1) IS NOT NULL`, t.table).Scan(&exists); err != nil || !exists {
			continue
		}
		for _, q := range []string{
			`ALTER TABLE ` + t.table + ` ADD COLUMN IF NOT EXISTS custom JSONB NOT NULL DEFAULT '{}'`,
			`CREATE INDEX IF NOT EXISTS idx_` + t.table + `_custom ON ` + t.table + ` USING GIN (custom jsonb_path_ops)`,
			fmt.Sprintf(`DO $$ BEGIN
				IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'trg_%[1]s_custom' AND tgrelid = '%[1]s'::regclass) THEN
					CREATE TRIGGER trg_%[1]s_custom AFTER INSERT OR DELETE OR UPDATE OF custom ON %[1]s
						FOR EACH ROW EXECUTE FUNCTION custom_field_values_sync('%[2]s');
				END IF;
			END $$`, t.table, t.entity),
		} {
			if _, err := db.ExecContext(ctx, q); err != nil {
				log.Printf("Warning: custom fields on %s: %v", t.table, err)
			}
		}
	}
	// Search inside text fields: a trigram index when the extension is
	// there (the TimescaleDB image and the PostgreSQL packages ship it);
	// without it the search still works, scanning the organization's values.
	if _, err := optional(db, "the search in custom fields works without it, reading the values one by one").
		ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS pg_trgm SCHEMA public`); err != nil {
		log.Printf("[DB] custom fields: pg_trgm not available, text search without an index: %v", err)
		return
	}
	// The operator class where the extension lives (public, unless an
	// administrator installed it elsewhere).
	var schema string
	if err := db.QueryRowContext(ctx, `SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace
		WHERE e.extname = 'pg_trgm'`).Scan(&schema); err != nil {
		return
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_cf_values_trgm ON custom_field_values USING GIN (txt `+
		quoteIdent(schema)+`.gin_trgm_ops) WHERE txt IS NOT NULL`); err != nil {
		log.Printf("Warning: custom fields trigram index: %v", err)
	}
}

func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}
