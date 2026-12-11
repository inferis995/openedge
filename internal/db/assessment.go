package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateAssessment creates the tables of the Assessment module of the
// "Sicurezza OT" pack (docs/modules/ASSESSMENT.md):
//
//   - assessment_assignments: the organizations an assessor works in (a
//     user of any organization, or of none, with the role assessor);
//   - assessment_custom_questions: an organization's own questions, added
//     to a framework's copy when an assessment is created;
//   - assessments, their frameworks (a copy of the catalog as it was),
//     zones (with their target security level), answers, comments and
//     evidence files;
//   - assessment_snapshots: the frozen assessment, hash-chained per
//     organization and recorded in the audit trail; append-only;
//   - remediation_actions: what is done about a gap (owner, due date,
//     status). Generic: its source says where it comes from — an
//     assessment's gap now; a vulnerability or an incident in later blocks.
//
// The users' role gains "assessor". Every table carries org_id; every query
// of the store filters on it. A frozen assessment's answers, comments,
// evidence, zones and frameworks cannot be written (a trigger refuses it);
// they go only with the assessment or its organization. Idempotent.
func MigrateAssessment(ctx context.Context, db *sql.DB) {
	for _, q := range assessmentTables {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: assessment migration: %v", err)
		}
	}
	// The assessor role. The check is replaced only when it lacks it.
	if _, err := db.ExecContext(ctx, `DO $$ BEGIN
		IF to_regclass('users') IS NOT NULL AND NOT EXISTS (
			SELECT 1 FROM pg_constraint WHERE conrelid = 'users'::regclass AND contype = 'c'
			AND pg_get_constraintdef(oid) LIKE '%assessor%') THEN
			ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_check;
			ALTER TABLE users ADD CONSTRAINT users_role_check CHECK (role IN ('admin', 'user', 'assessor'));
		END IF;
	END $$`); err != nil {
		log.Printf("Warning: assessor role: %v", err)
	}
	for _, q := range assessmentGuards {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: assessment guards: %v", err)
		}
	}
}

var assessmentTables = []string{
	`CREATE TABLE IF NOT EXISTS assessment_assignments (
		org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		user_id    INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_by TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (org_id, user_id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_assessment_assignments_user ON assessment_assignments (user_id)`,
	`CREATE TABLE IF NOT EXISTS assessment_custom_questions (
		id          SERIAL PRIMARY KEY,
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		framework   TEXT NOT NULL,
		qid         TEXT NOT NULL,
		definition  JSONB NOT NULL,
		active      BOOLEAN NOT NULL DEFAULT TRUE,
		created_by  TEXT NOT NULL DEFAULT '',
		created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, framework, qid)
	)`,
	`CREATE TABLE IF NOT EXISTS assessments (
		id            BIGSERIAL PRIMARY KEY,
		org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		number        TEXT NOT NULL,
		title         TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
		status        TEXT NOT NULL DEFAULT 'in_progress' CHECK (status IN ('in_progress','review','frozen')),
		scope         JSONB NOT NULL DEFAULT '{}',
		method        TEXT NOT NULL DEFAULT '',
		language      TEXT NOT NULL DEFAULT 'it' CHECK (language IN ('it','en')),
		lead_user_id  INT REFERENCES users(id) ON DELETE SET NULL,
		lead_name     TEXT NOT NULL DEFAULT '',
		assessors     JSONB NOT NULL DEFAULT '[]',
		previous_id   BIGINT REFERENCES assessments(id) ON DELETE SET NULL,
		started_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		submitted_at  TIMESTAMPTZ,
		submitted_by  TEXT NOT NULL DEFAULT '',
		frozen_at     TIMESTAMPTZ,
		frozen_by     TEXT NOT NULL DEFAULT '',
		approval      JSONB,
		snapshot_id   BIGINT,
		summary       JSONB NOT NULL DEFAULT '{}',
		created_by    TEXT NOT NULL DEFAULT '',
		created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, number)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_assessments_org ON assessments (org_id, created_at DESC)`,
	`CREATE TABLE IF NOT EXISTS assessment_frameworks (
		assessment_id BIGINT NOT NULL REFERENCES assessments(id) ON DELETE CASCADE,
		org_id        INT NOT NULL,
		framework     TEXT NOT NULL,
		version       TEXT NOT NULL,
		catalog       JSONB NOT NULL,
		position      INT NOT NULL DEFAULT 0,
		PRIMARY KEY (assessment_id, framework)
	)`,
	`CREATE TABLE IF NOT EXISTS assessment_zones (
		id            BIGSERIAL PRIMARY KEY,
		assessment_id BIGINT NOT NULL REFERENCES assessments(id) ON DELETE CASCADE,
		org_id        INT NOT NULL,
		name          TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		description   TEXT NOT NULL DEFAULT '',
		sl_target     INT NOT NULL CHECK (sl_target BETWEEN 1 AND 4),
		scope         JSONB NOT NULL DEFAULT '{}',
		zone_ref      BIGINT,
		position      INT NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX IF NOT EXISTS idx_assessment_zones ON assessment_zones (assessment_id)`,
	`CREATE TABLE IF NOT EXISTS assessment_answers (
		id            BIGSERIAL PRIMARY KEY,
		assessment_id BIGINT NOT NULL REFERENCES assessments(id) ON DELETE CASCADE,
		org_id        INT NOT NULL,
		framework     TEXT NOT NULL,
		question_id   TEXT NOT NULL,
		zone_id       BIGINT NOT NULL DEFAULT 0,
		value         TEXT NOT NULL DEFAULT '' CHECK (value IN ('','yes','partial','no','na')),
		maturity      SMALLINT CHECK (maturity BETWEEN 0 AND 5),
		notes         TEXT NOT NULL DEFAULT '',
		flagged       BOOLEAN NOT NULL DEFAULT FALSE,
		skipped       BOOLEAN NOT NULL DEFAULT FALSE,
		carried       BOOLEAN NOT NULL DEFAULT FALSE,
		links         JSONB NOT NULL DEFAULT '{}',
		answered_by   TEXT NOT NULL DEFAULT '',
		answered_at   TIMESTAMPTZ,
		client_at     TIMESTAMPTZ,
		version       INT NOT NULL DEFAULT 1,
		UNIQUE (assessment_id, framework, question_id, zone_id)
	)`,
	`CREATE TABLE IF NOT EXISTS assessment_comments (
		id            BIGSERIAL PRIMARY KEY,
		assessment_id BIGINT NOT NULL REFERENCES assessments(id) ON DELETE CASCADE,
		org_id        INT NOT NULL,
		framework     TEXT NOT NULL DEFAULT '',
		question_id   TEXT NOT NULL DEFAULT '',
		zone_id       BIGINT NOT NULL DEFAULT 0,
		body          TEXT NOT NULL CHECK (length(body) BETWEEN 1 AND 4000),
		by_user_id    INT,
		by_name       TEXT NOT NULL DEFAULT '',
		at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_assessment_comments ON assessment_comments (assessment_id, framework, question_id, zone_id)`,
	`CREATE TABLE IF NOT EXISTS assessment_evidence (
		id            BIGSERIAL PRIMARY KEY,
		assessment_id BIGINT NOT NULL REFERENCES assessments(id) ON DELETE CASCADE,
		org_id        INT NOT NULL,
		framework     TEXT NOT NULL DEFAULT '',
		question_id   TEXT NOT NULL DEFAULT '',
		zone_id       BIGINT NOT NULL DEFAULT 0,
		filename      TEXT NOT NULL DEFAULT '',
		content_type  TEXT NOT NULL,
		size          INT NOT NULL,
		sha256        TEXT NOT NULL,
		data          BYTEA NOT NULL,
		note          TEXT NOT NULL DEFAULT '',
		client_id     TEXT,
		uploaded_by   TEXT NOT NULL DEFAULT '',
		uploaded_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (assessment_id, client_id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_assessment_evidence ON assessment_evidence (assessment_id, framework, question_id, zone_id)`,
	`CREATE TABLE IF NOT EXISTS assessment_snapshots (
		id            BIGSERIAL PRIMARY KEY,
		assessment_id BIGINT NOT NULL REFERENCES assessments(id) ON DELETE CASCADE,
		org_id        INT NOT NULL,
		content       TEXT NOT NULL,
		hash          TEXT NOT NULL,
		prev_hash     TEXT NOT NULL,
		audit_seq     BIGINT,
		audit_hash    TEXT,
		created_by    TEXT NOT NULL DEFAULT '',
		created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (assessment_id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_assessment_snapshots_org ON assessment_snapshots (org_id, id)`,
	`CREATE TABLE IF NOT EXISTS remediation_actions (
		id            BIGSERIAL PRIMARY KEY,
		org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		source        TEXT NOT NULL DEFAULT 'assessment' CHECK (source IN ('assessment','manual')),
		assessment_id BIGINT REFERENCES assessments(id) ON DELETE SET NULL,
		framework     TEXT NOT NULL DEFAULT '',
		question_id   TEXT NOT NULL DEFAULT '',
		zone_name     TEXT NOT NULL DEFAULT '',
		title         TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 300),
		description   TEXT NOT NULL DEFAULT '',
		owner_id      INT REFERENCES users(id) ON DELETE SET NULL,
		owner_name    TEXT NOT NULL DEFAULT '',
		due_at        DATE,
		status        TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','in_progress','done','cancelled')),
		horizon       TEXT NOT NULL DEFAULT '' CHECK (horizon IN ('','quick_win','3_months','12_months')),
		risk          DOUBLE PRECISION NOT NULL DEFAULT 0,
		effort_days   DOUBLE PRECISION NOT NULL DEFAULT 0,
		notes         TEXT NOT NULL DEFAULT '',
		created_by    TEXT NOT NULL DEFAULT '',
		created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		done_at       TIMESTAMPTZ
	)`,
	`CREATE INDEX IF NOT EXISTS idx_remediation_actions_org ON remediation_actions (org_id, status, due_at)`,
	// One action per gap of an assessment: a second "make an action" finds it.
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_remediation_actions_gap ON remediation_actions (assessment_id, framework, question_id, zone_name)
		WHERE assessment_id IS NOT NULL AND status <> 'cancelled'`,
}

var assessmentGuards = []string{
	// Nothing of a frozen assessment changes: its snapshot names it. The
	// rows go only with the assessment (whose deletion the API refuses
	// once frozen) or the organization.
	`CREATE OR REPLACE FUNCTION assessment_frozen_guard() RETURNS trigger LANGUAGE plpgsql AS $$
	DECLARE st TEXT;
	BEGIN
		SELECT status INTO st FROM assessments WHERE id = COALESCE(NEW.assessment_id, OLD.assessment_id);
		IF st = 'frozen' THEN
			RAISE EXCEPTION 'assessment % is frozen: % on % refused', COALESCE(NEW.assessment_id, OLD.assessment_id), TG_OP, TG_TABLE_NAME
				USING ERRCODE = '42501';
		END IF;
		IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
		RETURN NEW;
	END $$`,
	`DO $$
	DECLARE t TEXT;
	BEGIN
		FOREACH t IN ARRAY ARRAY['assessment_answers','assessment_comments','assessment_evidence','assessment_zones','assessment_frameworks'] LOOP
			IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = t || '_frozen' AND tgrelid = t::regclass) THEN
				EXECUTE format('CREATE TRIGGER %I BEFORE INSERT OR UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION assessment_frozen_guard()', t || '_frozen', t);
			END IF;
		END LOOP;
	END $$`,
	// A frozen assessment's own row keeps its content: only its snapshot
	// link may be filled in.
	`CREATE OR REPLACE FUNCTION assessment_row_guard() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		IF OLD.status = 'frozen' AND (NEW.status <> 'frozen' OR NEW.title <> OLD.title OR NEW.scope <> OLD.scope
			OR NEW.method <> OLD.method OR NEW.number <> OLD.number OR NEW.frozen_at IS DISTINCT FROM OLD.frozen_at) THEN
			RAISE EXCEPTION 'assessment % is frozen: UPDATE refused', OLD.id USING ERRCODE = '42501';
		END IF;
		RETURN NEW;
	END $$`,
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'assessments_frozen' AND tgrelid = 'assessments'::regclass) THEN
			CREATE TRIGGER assessments_frozen BEFORE UPDATE ON assessments FOR EACH ROW EXECUTE FUNCTION assessment_row_guard();
		END IF;
	END $$`,
	// Snapshots are never changed.
	`CREATE OR REPLACE FUNCTION assessment_snapshot_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		RAISE EXCEPTION 'assessment_snapshots is append-only: % refused', TG_OP USING ERRCODE = '42501';
	END $$`,
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'assessment_snapshots_append_only' AND tgrelid = 'assessment_snapshots'::regclass) THEN
			CREATE TRIGGER assessment_snapshots_append_only BEFORE UPDATE ON assessment_snapshots
				FOR EACH ROW EXECUTE FUNCTION assessment_snapshot_append_only();
		END IF;
	END $$`,
}
