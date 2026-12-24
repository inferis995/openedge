package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateNIS2Incidents creates the tables of the NIS2 incident module of
// the "Sicurezza OT" pack (docs/modules/NIS2_INCIDENTS.md):
//
//   - nis2_settings: the organization's identity as the notifications name
//     it (NIS2 entity type, sector, ACN registration code), who is warned
//     before a deadline and how, the incident taxonomy when the
//     organization changes the shipped one;
//   - nis2_team: the organization's security officers (who manage the
//     incidents) and the security contacts warned of the deadlines;
//   - incidents, their affected assets (a nullable reference to the OT
//     asset inventory when that module exists), timeline, evidence files;
//   - incident_reports: what was sent to the CSIRT at each stage, frozen
//     (canonical JSON, SHA-256, the audit record that names it);
//     append-only;
//   - incident_deadline_alerts: the deadline warnings already sent, so a
//     warning goes out once whichever server sends it.
//
// Containment, eradication and recovery actions are remediation_actions
// rows with source 'incident' (the table the assessment module made
// generic). Every table carries org_id; every query filters on it.
// Idempotent.
func MigrateNIS2Incidents(ctx context.Context, db *sql.DB) {
	for _, q := range nis2Tables {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: nis2 incidents migration: %v", err)
		}
	}
}

var nis2Tables = []string{
	`CREATE TABLE IF NOT EXISTS nis2_settings (
		org_id            INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
		legal_name        TEXT NOT NULL DEFAULT '',
		entity_type       TEXT NOT NULL DEFAULT '' CHECK (entity_type IN ('','essential','important','not_in_scope')),
		sector            TEXT NOT NULL DEFAULT '',
		subsector         TEXT NOT NULL DEFAULT '',
		acn_code          TEXT NOT NULL DEFAULT '',
		vat_number        TEXT NOT NULL DEFAULT '',
		contact_name      TEXT NOT NULL DEFAULT '',
		contact_email     TEXT NOT NULL DEFAULT '',
		contact_phone     TEXT NOT NULL DEFAULT '',
		language          TEXT NOT NULL DEFAULT 'it' CHECK (language IN ('it','en')),
		alert_hours       INT[] NOT NULL DEFAULT '{6,1}',
		alert_channels    TEXT[] NOT NULL DEFAULT '{email,push}',
		alert_overdue     BOOLEAN NOT NULL DEFAULT TRUE,
		taxonomy          JSONB,
		updated_by        TEXT NOT NULL DEFAULT '',
		updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE TABLE IF NOT EXISTS nis2_team (
		org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		user_id    INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		officer    BOOLEAN NOT NULL DEFAULT TRUE,
		contact    BOOLEAN NOT NULL DEFAULT TRUE,
		created_by TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (org_id, user_id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_nis2_team_user ON nis2_team (user_id)`,
	`CREATE TABLE IF NOT EXISTS incidents (
		id                BIGSERIAL PRIMARY KEY,
		org_id            INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		number            TEXT NOT NULL,
		title             TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
		description       TEXT NOT NULL DEFAULT '',
		status            TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','investigating','contained','recovered','closed','dismissed')),
		severity          TEXT NOT NULL DEFAULT 'medium' CHECK (severity IN ('low','medium','high','critical')),
		category          TEXT NOT NULL DEFAULT '',
		subcategory       TEXT NOT NULL DEFAULT '',
		root_cause        TEXT NOT NULL DEFAULT '',
		significant       BOOLEAN,
		significance      JSONB NOT NULL DEFAULT '{}',
		significance_by   TEXT NOT NULL DEFAULT '',
		significance_at   TIMESTAMPTZ,
		drill             BOOLEAN NOT NULL DEFAULT FALSE,
		occurred_at       TIMESTAMPTZ,
		detected_at       TIMESTAMPTZ NOT NULL,
		aware_at          TIMESTAMPTZ NOT NULL,
		resolved_at       TIMESTAMPTZ,
		closed_at         TIMESTAMPTZ,
		intermediate_requested_at TIMESTAMPTZ,
		intermediate_due_at       TIMESTAMPTZ,
		reporter_user_id  INT REFERENCES users(id) ON DELETE SET NULL,
		reporter_name     TEXT NOT NULL DEFAULT '',
		reporter_contact  TEXT NOT NULL DEFAULT '',
		handler_user_id   INT REFERENCES users(id) ON DELETE SET NULL,
		affected          JSONB NOT NULL DEFAULT '{}',
		impact            JSONB NOT NULL DEFAULT '{}',
		iocs              JSONB NOT NULL DEFAULT '[]',
		lessons           JSONB NOT NULL DEFAULT '{}',
		source            TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual','alarm','event','siem','ot_finding')),
		source_ref        JSONB NOT NULL DEFAULT '{}',
		alarm_event_id    BIGINT,
		assessment_id     BIGINT REFERENCES assessments(id) ON DELETE SET NULL,
		created_by        TEXT NOT NULL DEFAULT '',
		created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, number)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_incidents_org ON incidents (org_id, created_at DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_incidents_open ON incidents (org_id, status) WHERE status NOT IN ('closed','dismissed')`,
	// An alarm opens one incident: asking again finds it.
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_incidents_alarm ON incidents (org_id, alarm_event_id) WHERE alarm_event_id IS NOT NULL AND status <> 'dismissed'`,
	// What the incident touched. asset_id is the OT asset inventory's
	// asset once that module exists (no foreign key yet: it is another
	// module's table); label is what the user wrote.
	`CREATE TABLE IF NOT EXISTS incident_assets (
		id          BIGSERIAL PRIMARY KEY,
		incident_id BIGINT NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
		org_id      INT NOT NULL,
		kind        TEXT NOT NULL DEFAULT 'asset' CHECK (kind IN ('service','site','asset','system')),
		label       TEXT NOT NULL CHECK (length(label) BETWEEN 1 AND 200),
		site_id     INT,
		asset_id    BIGINT,
		note        TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_incident_assets ON incident_assets (incident_id)`,
	`CREATE TABLE IF NOT EXISTS incident_timeline (
		id          BIGSERIAL PRIMARY KEY,
		incident_id BIGINT NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
		org_id      INT NOT NULL,
		at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		kind        TEXT NOT NULL DEFAULT 'note',
		text        TEXT NOT NULL DEFAULT '' CHECK (length(text) <= 4000),
		details     JSONB NOT NULL DEFAULT '{}',
		by_user_id  INT,
		by_name     TEXT NOT NULL DEFAULT '',
		created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_incident_timeline ON incident_timeline (incident_id, at)`,
	`CREATE TABLE IF NOT EXISTS incident_evidence (
		id           BIGSERIAL PRIMARY KEY,
		incident_id  BIGINT NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
		org_id       INT NOT NULL,
		filename     TEXT NOT NULL DEFAULT '',
		content_type TEXT NOT NULL,
		size         INT NOT NULL,
		sha256       TEXT NOT NULL,
		data         BYTEA NOT NULL,
		note         TEXT NOT NULL DEFAULT '',
		client_id    TEXT,
		uploaded_by  TEXT NOT NULL DEFAULT '',
		uploaded_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (incident_id, client_id)
	)`,
	`CREATE TABLE IF NOT EXISTS incident_reports (
		id           BIGSERIAL PRIMARY KEY,
		incident_id  BIGINT NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
		org_id       INT NOT NULL,
		stage        TEXT NOT NULL CHECK (stage IN ('early_warning','notification','intermediate','final','progress')),
		language     TEXT NOT NULL DEFAULT 'it',
		content      TEXT NOT NULL,
		sha256       TEXT NOT NULL,
		submitted_at TIMESTAMPTZ NOT NULL,
		submitted_by TEXT NOT NULL DEFAULT '',
		channel      TEXT NOT NULL DEFAULT '',
		protocol     TEXT NOT NULL DEFAULT '',
		recipient    TEXT NOT NULL DEFAULT '',
		note         TEXT NOT NULL DEFAULT '',
		drill        BOOLEAN NOT NULL DEFAULT FALSE,
		audit_seq    BIGINT,
		audit_hash   TEXT,
		created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_incident_reports ON incident_reports (incident_id, stage, submitted_at)`,
	`CREATE OR REPLACE FUNCTION incident_reports_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		RAISE EXCEPTION 'incident_reports is append-only: % refused', TG_OP USING ERRCODE = '42501';
	END $$`,
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'incident_reports_append_only' AND tgrelid = 'incident_reports'::regclass) THEN
			CREATE TRIGGER incident_reports_append_only BEFORE UPDATE ON incident_reports
				FOR EACH ROW EXECUTE FUNCTION incident_reports_append_only();
		END IF;
	END $$`,
	`CREATE TABLE IF NOT EXISTS incident_deadline_alerts (
		incident_id BIGINT NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
		stage       TEXT NOT NULL,
		due_at      TIMESTAMPTZ NOT NULL,
		threshold   INT NOT NULL,
		sent_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		result      TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (incident_id, stage, due_at, threshold)
	)`,
	// The CSIRT referent, the DPO, and the thresholds that say when a service
	// or an access is out of the ordinary (measure DE.CM-01).
	`ALTER TABLE nis2_settings
		ADD COLUMN IF NOT EXISTS csirt_name        TEXT NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS csirt_email       TEXT NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS csirt_phone       TEXT NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS csirt_substitutes TEXT NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS dpo_contact       TEXT NOT NULL DEFAULT '',
		ADD COLUMN IF NOT EXISTS service_levels    JSONB NOT NULL DEFAULT '[]'`,
	// The notices that are not the CSIRT's (personal data, recipients).
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'incident_reports'::regclass AND contype = 'c'
			AND pg_get_constraintdef(oid) LIKE '%stage%' AND pg_get_constraintdef(oid) LIKE '%''gdpr''%') THEN
			ALTER TABLE incident_reports DROP CONSTRAINT IF EXISTS incident_reports_stage_check;
			ALTER TABLE incident_reports ADD CONSTRAINT incident_reports_stage_check
				CHECK (stage IN ('early_warning','notification','intermediate','final','progress','gdpr','recipients'));
		END IF;
	END $$`,
	// Containment, eradication, recovery and lessons-learned actions live
	// in the generic remediation_actions table (source 'incident'). The
	// source check is widened once, for the sources of the pack's modules.
	`ALTER TABLE remediation_actions ADD COLUMN IF NOT EXISTS incident_id BIGINT REFERENCES incidents(id) ON DELETE SET NULL`,
	`ALTER TABLE remediation_actions ADD COLUMN IF NOT EXISTS phase TEXT NOT NULL DEFAULT ''`,
	`CREATE INDEX IF NOT EXISTS idx_remediation_actions_incident ON remediation_actions (incident_id) WHERE incident_id IS NOT NULL`,
	// Keeps the values other blocks allowed (vulnerability…) and adds
	// incident, whichever migration ran first.
	`DO $$
	DECLARE def TEXT; vals TEXT[];
	BEGIN
		IF to_regclass('remediation_actions') IS NULL THEN RETURN; END IF;
		SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
			WHERE conrelid = 'remediation_actions'::regclass AND contype = 'c' AND pg_get_constraintdef(oid) LIKE '%source%' LIMIT 1;
		IF def IS NOT NULL AND def LIKE '%''incident''%' THEN RETURN; END IF;
		SELECT COALESCE(array_agg(DISTINCT v), ARRAY[]::TEXT[]) INTO vals FROM (
			SELECT m[1] AS v FROM regexp_matches(COALESCE(def, ''), '''([a-z_]+)''', 'g') AS m
			UNION SELECT unnest(string_to_array(m[1], ',')) FROM regexp_matches(COALESCE(def, ''), '\{([a-z_,]+)\}', 'g') AS m) x;
		vals := array(SELECT DISTINCT unnest(vals || ARRAY['assessment','manual','incident']) ORDER BY 1);
		EXECUTE 'ALTER TABLE remediation_actions DROP CONSTRAINT IF EXISTS remediation_actions_source_check';
		EXECUTE format('ALTER TABLE remediation_actions ADD CONSTRAINT remediation_actions_source_check CHECK (source IN (%s))',
			(SELECT string_agg(quote_literal(v), ', ') FROM unnest(vals) v));
	END $$`,
	// An incident's asset refers to the OT asset inventory (module
	// ot_assets) once that table exists; an asset removed leaves the label.
	`DO $$ BEGIN
		IF to_regclass('ot_assets') IS NOT NULL AND NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'incident_assets_asset_fk') THEN
			UPDATE incident_assets x SET asset_id = NULL WHERE asset_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM ot_assets a WHERE a.id = x.asset_id);
			ALTER TABLE incident_assets ADD CONSTRAINT incident_assets_asset_fk FOREIGN KEY (asset_id) REFERENCES ot_assets(id) ON DELETE SET NULL;
		END IF;
	END $$`,
}
