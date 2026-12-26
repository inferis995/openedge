package db

import (
	"context"
	"log"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// MigrateTags gives the tags table the columns of a complete tag
// (docs/modules/TAGS.md), the data types of internal/models, and the history
// of every change to a tag's configuration. Idempotent: run at every start
// from runAutoMigrations. The columns are listed for the code in
// internal/models/tagcolumns.go.
func MigrateTags(ctx context.Context, db Execer) {
	for _, q := range tagStatements {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("[DB] tags: %v\n%s", err, firstLine(q))
		}
	}
}

var tagStatements = []string{
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS description TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS byte_order TEXT NOT NULL DEFAULT ''`,

	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS enabled BOOLEAN NOT NULL DEFAULT true`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS scan_rate_ms INT`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS stale_after_s INT`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS publish_deadband DOUBLE PRECISION NOT NULL DEFAULT 0`,

	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS scaling_mode TEXT NOT NULL DEFAULT 'linear'`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS scaling_cutoff DOUBLE PRECISION NOT NULL DEFAULT 0`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS scaling_table JSONB`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS raw_fault_low DOUBLE PRECISION`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS raw_fault_high DOUBLE PRECISION`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS filter_s DOUBLE PRECISION NOT NULL DEFAULT 0`,

	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS write_access TEXT NOT NULL DEFAULT 'operate'`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS write_min DOUBLE PRECISION`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS write_max DOUBLE PRECISION`,

	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS forced_value TEXT`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS forced_until TIMESTAMPTZ`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS forced_by TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS forced_reason TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS forced_at TIMESTAMPTZ`,

	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS rev INT NOT NULL DEFAULT 1`,

	// A new tag asks its gateway for a free name and for the last place in the
	// list: without these each answer read the whole gateway, and importing
	// thousands of tags took minutes.
	`CREATE INDEX IF NOT EXISTS idx_tags_gateway_alias ON tags (gateway_id, lower(alias))`,
	`CREATE INDEX IF NOT EXISTS idx_tags_gateway_order ON tags (gateway_id, sort_order)`,

	// The types a tag can hold are internal/models' to say.
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'tags'::regclass AND conname = 'tags_data_type_check'
		               AND pg_get_constraintdef(oid) LIKE '%ULINT%') THEN
			ALTER TABLE tags DROP CONSTRAINT IF EXISTS tags_data_type_check;
			ALTER TABLE tags ADD CONSTRAINT tags_data_type_check CHECK (data_type IN (` + models.SQLList(models.DataTypeNames()) + `));
		END IF;
	END $$`,

	// The history of a tag's configuration: the whole row after each change,
	// and which columns changed. Written by a trigger, so that every way of
	// changing a tag leaves its trace: the form, the spreadsheet, a template, a
	// scan, SQL. No foreign key: the history outlives the tag.
	`CREATE TABLE IF NOT EXISTS tag_revisions (
		id       BIGSERIAL PRIMARY KEY,
		org_id   INT,
		tag_id   INT NOT NULL,
		rev      INT NOT NULL,
		action   TEXT NOT NULL CHECK (action IN ('created', 'updated', 'deleted')),
		changed  TEXT[] NOT NULL DEFAULT '{}',
		data     JSONB NOT NULL,
		username TEXT NOT NULL DEFAULT '',
		source   TEXT NOT NULL DEFAULT '',
		at       TIMESTAMPTZ NOT NULL DEFAULT now()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_tag_revisions_tag ON tag_revisions (tag_id, id DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_tag_revisions_org ON tag_revisions (org_id, id DESC)`,
	// The order in the list is not the tag's configuration.
	`CREATE OR REPLACE FUNCTION tag_changed_columns(o tags, n tags) RETURNS TEXT[] LANGUAGE sql STABLE AS $$
		SELECT array_agg(a.key ORDER BY a.key)
		FROM jsonb_each(to_jsonb(n) - 'rev' - 'sort_order') a
		JOIN jsonb_each(to_jsonb(o)) b ON b.key = a.key
		WHERE a.value IS DISTINCT FROM b.value
	$$`,
	`CREATE OR REPLACE FUNCTION tag_next_rev() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		NEW.rev := OLD.rev + CASE WHEN tag_changed_columns(OLD, NEW) IS NULL THEN 0 ELSE 1 END;
		RETURN NEW;
	END $$`,
	// The author is what the transaction says of itself (internal/tagstore).
	`CREATE OR REPLACE FUNCTION tag_write_revision() RETURNS trigger LANGUAGE plpgsql AS $$
	DECLARE
		t tags; cols TEXT[] := '{}'; org INT;
	BEGIN
		IF TG_OP = 'DELETE' THEN t := OLD; ELSE t := NEW; END IF;
		IF TG_OP = 'UPDATE' THEN
			cols := tag_changed_columns(OLD, NEW);
			IF cols IS NULL THEN RETURN NULL; END IF;
		END IF;
		SELECT s.org_id INTO org FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
			WHERE g.id = t.gateway_id;
		IF org IS NULL THEN
			SELECT r.org_id INTO org FROM tag_revisions r WHERE r.tag_id = t.id ORDER BY r.id DESC LIMIT 1;
		END IF;
		INSERT INTO tag_revisions (org_id, tag_id, rev, action, changed, data, username, source)
		VALUES (org, t.id, t.rev, CASE TG_OP WHEN 'INSERT' THEN 'created' WHEN 'UPDATE' THEN 'updated' ELSE 'deleted' END,
		        cols, to_jsonb(t), COALESCE(current_setting('openedge.user', true), ''),
		        COALESCE(current_setting('openedge.source', true), ''));
		RETURN NULL;
	END $$`,
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'tags_next_rev' AND tgrelid = 'tags'::regclass) THEN
			CREATE TRIGGER tags_next_rev BEFORE UPDATE ON tags FOR EACH ROW EXECUTE FUNCTION tag_next_rev();
		END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'tags_write_revision' AND tgrelid = 'tags'::regclass) THEN
			CREATE TRIGGER tags_write_revision AFTER INSERT OR UPDATE OR DELETE ON tags
				FOR EACH ROW EXECUTE FUNCTION tag_write_revision();
		END IF;
	END $$`,
}
