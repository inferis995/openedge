package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateNIS2Registers creates the tables of the NIS2 registers of the
// "Sicurezza OT" pack (docs/modules/NIS2_REGISTERS.md): the records an entity
// shows to the authority (ACN).
//
//   - nis2_register_settings: the day of the listing notice (the start of the
//     one-off terms), the categorisation model, the reminders;
//   - nis2_custom_duties and nis2_duty_records: the organization's own
//     duties, and what it recorded on each occurrence of a duty (the ACN
//     calendar itself is data of the binary, not a table);
//   - nis2_documents and nis2_document_versions: the documents the management
//     bodies approve. A version that was approved no longer changes and is
//     not deleted (trigger): the next change is a new version;
//   - nis2_suppliers with their reviews and OT assets;
//   - nis2_training: the training log;
//   - nis2_services with their sites: activities and services with their category;
//   - nis2_register_files: receipts, documents, certificates, each owned by
//     one row;
//   - nis2_register_alerts: the reminders already sent.
//
// Every table carries org_id and every query filters on it. Nothing deletes
// these rows on a schedule. Idempotent.
func MigrateNIS2Registers(ctx context.Context, db interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}) {
	for _, q := range nis2RegisterTables {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: nis2 registers migration: %v", err)
		}
	}
}

var nis2RegisterTables = []string{
	`CREATE TABLE IF NOT EXISTS nis2_register_settings (
		org_id        INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
		listed_on     DATE,
		acn_model     INT NOT NULL DEFAULT 0 CHECK (acn_model IN (0,1,2)),
		reminders     BOOLEAN,
		alert_days    INT[] NOT NULL DEFAULT '{30,7,1}',
		alert_overdue BOOLEAN NOT NULL DEFAULT TRUE,
		started_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		last_run_on   DATE,
		updated_by    TEXT NOT NULL DEFAULT '',
		updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE TABLE IF NOT EXISTS nis2_custom_duties (
		id            BIGSERIAL PRIMARY KEY,
		org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		title         TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
		description   TEXT NOT NULL DEFAULT '',
		reference     TEXT NOT NULL DEFAULT '',
		recurrence    TEXT NOT NULL CHECK (recurrence IN ('once','yearly')),
		start_on      DATE NOT NULL,
		due_on        DATE NOT NULL,
		owner_user_id INT REFERENCES users(id) ON DELETE SET NULL,
		ended         BOOLEAN NOT NULL DEFAULT FALSE,
		created_by    TEXT NOT NULL DEFAULT '',
		created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		CHECK (due_on >= start_on)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_nis2_custom_duties_org ON nis2_custom_duties (org_id)`,
	`CREATE TABLE IF NOT EXISTS nis2_duty_records (
		id            BIGSERIAL PRIMARY KEY,
		org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		duty_key      TEXT NOT NULL,
		occurrence    TEXT NOT NULL,
		event_on      DATE,
		event_note    TEXT NOT NULL DEFAULT '',
		status        TEXT NOT NULL DEFAULT 'todo' CHECK (status IN ('todo','done','not_applicable')),
		reason        TEXT NOT NULL DEFAULT '',
		owner_user_id INT REFERENCES users(id) ON DELETE SET NULL,
		done_on       DATE,
		done_by       TEXT NOT NULL DEFAULT '',
		note          TEXT NOT NULL DEFAULT '',
		reference     TEXT NOT NULL DEFAULT '',
		updated_by    TEXT NOT NULL DEFAULT '',
		updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, duty_key, occurrence)
	)`,

	`CREATE TABLE IF NOT EXISTS nis2_documents (
		id             BIGSERIAL PRIMARY KEY,
		org_id         INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		doc_type       TEXT NOT NULL,
		type_label     TEXT NOT NULL DEFAULT '',
		title          TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
		owner_user_id  INT REFERENCES users(id) ON DELETE SET NULL,
		measure_codes  TEXT[] NOT NULL DEFAULT '{}',
		next_review_on DATE,
		note           TEXT NOT NULL DEFAULT '',
		retired        BOOLEAN NOT NULL DEFAULT FALSE,
		created_by     TEXT NOT NULL DEFAULT '',
		created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_by     TEXT NOT NULL DEFAULT '',
		updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_nis2_documents_org ON nis2_documents (org_id)`,
	// title is written at the approval: the document may be renamed later,
	// what was approved (and signed) may not.
	`CREATE TABLE IF NOT EXISTS nis2_document_versions (
		id               BIGSERIAL PRIMARY KEY,
		org_id           INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		document_id      BIGINT NOT NULL REFERENCES nis2_documents(id) ON DELETE CASCADE,
		version          TEXT NOT NULL CHECK (length(version) BETWEEN 1 AND 40),
		state            TEXT NOT NULL DEFAULT 'draft' CHECK (state IN ('draft','approved','superseded')),
		title            TEXT NOT NULL DEFAULT '',
		location         TEXT NOT NULL DEFAULT '',
		change_note      TEXT NOT NULL DEFAULT '',
		created_by_id    INT REFERENCES users(id) ON DELETE SET NULL,
		created_by       TEXT NOT NULL DEFAULT '',
		created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		approver_name    TEXT NOT NULL DEFAULT '',
		approver_role    TEXT NOT NULL DEFAULT '',
		approved_on      DATE,
		approval_note    TEXT NOT NULL DEFAULT '',
		approval_kind    TEXT NOT NULL DEFAULT '' CHECK (approval_kind IN ('','approval','signature')),
		signature_id     BIGINT,
		signature_name   TEXT NOT NULL DEFAULT '',
		signature_meaning TEXT NOT NULL DEFAULT '',
		recorded_by      TEXT NOT NULL DEFAULT '',
		recorded_at      TIMESTAMPTZ,
		UNIQUE (document_id, version)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_nis2_document_versions_org ON nis2_document_versions (org_id, document_id)`,
	// One draft and one version in force per document, whoever writes.
	`CREATE UNIQUE INDEX IF NOT EXISTS uq_nis2_document_draft ON nis2_document_versions (document_id) WHERE state = 'draft'`,
	`CREATE UNIQUE INDEX IF NOT EXISTS uq_nis2_document_approved ON nis2_document_versions (document_id) WHERE state = 'approved'`,

	`CREATE TABLE IF NOT EXISTS nis2_suppliers (
		id               BIGSERIAL PRIMARY KEY,
		org_id           INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name             TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
		tax_code         TEXT NOT NULL DEFAULT '',
		vat_number       TEXT NOT NULL DEFAULT '',
		country          TEXT NOT NULL DEFAULT '',
		cpv_codes        TEXT[] NOT NULL DEFAULT '{}',
		relevance        TEXT NOT NULL DEFAULT '' CHECK (relevance IN ('','ict','non_fungible','none')),
		relevance_reason TEXT NOT NULL DEFAULT '',
		services         TEXT NOT NULL DEFAULT '',
		remote_access    BOOLEAN NOT NULL DEFAULT FALSE,
		remote_note      TEXT NOT NULL DEFAULT '',
		contact_name     TEXT NOT NULL DEFAULT '',
		contact_email    TEXT NOT NULL DEFAULT '',
		contact_phone    TEXT NOT NULL DEFAULT '',
		contract_ref     TEXT NOT NULL DEFAULT '',
		contract_end     DATE,
		clauses          JSONB NOT NULL DEFAULT '{}',
		owner_user_id    INT REFERENCES users(id) ON DELETE SET NULL,
		next_review_on   DATE,
		note             TEXT NOT NULL DEFAULT '',
		ended            BOOLEAN NOT NULL DEFAULT FALSE,
		created_by       TEXT NOT NULL DEFAULT '',
		created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_by       TEXT NOT NULL DEFAULT '',
		updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_nis2_suppliers_org ON nis2_suppliers (org_id, name)`,
	`CREATE TABLE IF NOT EXISTS nis2_supplier_reviews (
		id          BIGSERIAL PRIMARY KEY,
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		supplier_id BIGINT NOT NULL REFERENCES nis2_suppliers(id) ON DELETE CASCADE,
		reviewed_on DATE NOT NULL,
		outcome     TEXT NOT NULL CHECK (outcome IN ('acceptable','actions','not_acceptable')),
		note        TEXT NOT NULL DEFAULT '',
		reviewed_by TEXT NOT NULL DEFAULT '',
		created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_nis2_supplier_reviews ON nis2_supplier_reviews (supplier_id, reviewed_on DESC)`,
	`CREATE TABLE IF NOT EXISTS nis2_supplier_assets (
		supplier_id BIGINT NOT NULL REFERENCES nis2_suppliers(id) ON DELETE CASCADE,
		asset_id    BIGINT NOT NULL,
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		PRIMARY KEY (supplier_id, asset_id)
	)`,
	// The inventory's table exists before this migration runs; a database
	// without it (a partial restore) keeps the column and has no key.
	`DO $$ BEGIN
		IF to_regclass('ot_assets') IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'nis2_supplier_assets_asset_fk' AND conrelid = 'nis2_supplier_assets'::regclass) THEN
			ALTER TABLE nis2_supplier_assets ADD CONSTRAINT nis2_supplier_assets_asset_fk
				FOREIGN KEY (asset_id) REFERENCES ot_assets(id) ON DELETE CASCADE;
		END IF;
	END $$`,

	`CREATE TABLE IF NOT EXISTS nis2_training (
		id          BIGSERIAL PRIMARY KEY,
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		user_id     INT REFERENCES users(id) ON DELETE SET NULL,
		person_name TEXT NOT NULL CHECK (length(person_name) BETWEEN 1 AND 200),
		role_group  TEXT NOT NULL CHECK (role_group IN ('management','staff','specialist')),
		course      TEXT NOT NULL CHECK (length(course) BETWEEN 1 AND 300),
		provider    TEXT NOT NULL DEFAULT '',
		held_on     DATE NOT NULL,
		expires_on  DATE,
		hours       NUMERIC(6,2) CHECK (hours IS NULL OR hours >= 0),
		verified    TEXT NOT NULL DEFAULT '',
		note        TEXT NOT NULL DEFAULT '',
		left_org    BOOLEAN NOT NULL DEFAULT FALSE,
		created_by  TEXT NOT NULL DEFAULT '',
		created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_by  TEXT NOT NULL DEFAULT '',
		updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		CHECK (expires_on IS NULL OR expires_on >= held_on)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_nis2_training_org ON nis2_training (org_id, held_on DESC)`,

	`CREATE TABLE IF NOT EXISTS nis2_services (
		id              BIGSERIAL PRIMARY KEY,
		org_id          INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name            TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
		description     TEXT NOT NULL DEFAULT '',
		macro_area      TEXT NOT NULL,
		category        TEXT NOT NULL CHECK (category IN ('high','medium','low','minimal')),
		category_reason TEXT NOT NULL DEFAULT '',
		rto_hours       NUMERIC(8,2) CHECK (rto_hours IS NULL OR rto_hours >= 0),
		rpo_hours       NUMERIC(8,2) CHECK (rpo_hours IS NULL OR rpo_hours >= 0),
		level_name      TEXT NOT NULL DEFAULT '',
		note            TEXT NOT NULL DEFAULT '',
		created_by      TEXT NOT NULL DEFAULT '',
		created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_by      TEXT NOT NULL DEFAULT '',
		updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_nis2_services_org ON nis2_services (org_id, name)`,
	`CREATE TABLE IF NOT EXISTS nis2_service_sites (
		service_id BIGINT NOT NULL REFERENCES nis2_services(id) ON DELETE CASCADE,
		site_id    INT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		PRIMARY KEY (service_id, site_id)
	)`,

	`CREATE TABLE IF NOT EXISTS nis2_register_files (
		id           BIGSERIAL PRIMARY KEY,
		org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		duty_id      BIGINT REFERENCES nis2_duty_records(id) ON DELETE CASCADE,
		version_id   BIGINT UNIQUE REFERENCES nis2_document_versions(id) ON DELETE CASCADE,
		training_id  BIGINT REFERENCES nis2_training(id) ON DELETE CASCADE,
		filename     TEXT NOT NULL,
		content_type TEXT NOT NULL,
		size         INT NOT NULL,
		sha256       TEXT NOT NULL,
		data         BYTEA NOT NULL,
		uploaded_by  TEXT NOT NULL DEFAULT '',
		uploaded_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		CHECK (num_nonnulls(duty_id, version_id, training_id) = 1)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_nis2_register_files_duty ON nis2_register_files (duty_id) WHERE duty_id IS NOT NULL`,
	`CREATE INDEX IF NOT EXISTS idx_nis2_register_files_training ON nis2_register_files (training_id) WHERE training_id IS NOT NULL`,

	// One row per item, end of term and threshold in days (0: overdue): a
	// term that moves is reminded again, the same one never twice.
	`CREATE TABLE IF NOT EXISTS nis2_register_alerts (
		org_id    INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		item      TEXT NOT NULL,
		due_on    DATE NOT NULL,
		threshold INT NOT NULL,
		sent_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		result    TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (org_id, item, due_on, threshold)
	)`,

	// What was approved stays as approved: of a version out of draft only the
	// step from approved to superseded is accepted, and its file does not
	// change. The organization's removal still cascades (the parent is gone
	// by the time the row's trigger runs).
	`CREATE OR REPLACE FUNCTION nis2_version_guard() RETURNS trigger LANGUAGE plpgsql AS $$
	DECLARE frozen BOOLEAN;
	BEGIN
		IF TG_TABLE_NAME = 'nis2_document_versions' THEN
			IF OLD.state = 'draft' THEN
				IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
				RETURN NEW;
			END IF;
			IF TG_OP = 'DELETE' THEN
				IF EXISTS (SELECT 1 FROM organizations WHERE id = OLD.org_id) THEN
					RAISE EXCEPTION 'an approved document version is kept: % refused', TG_OP USING ERRCODE = '42501';
				END IF;
				RETURN OLD;
			END IF;
			-- A deleted user leaves created_by_id empty: the name stays.
			IF (to_jsonb(NEW) - 'state' - 'created_by_id') = (to_jsonb(OLD) - 'state' - 'created_by_id')
				AND (NEW.state = OLD.state OR (OLD.state = 'approved' AND NEW.state = 'superseded')) THEN
				RETURN NEW;
			END IF;
			RAISE EXCEPTION 'an approved document version does not change: make a new version' USING ERRCODE = '42501';
		END IF;
		IF OLD.version_id IS NOT NULL THEN
			SELECT state <> 'draft' INTO frozen FROM nis2_document_versions WHERE id = OLD.version_id;
			IF COALESCE(frozen, FALSE) AND EXISTS (SELECT 1 FROM organizations WHERE id = OLD.org_id) THEN
				RAISE EXCEPTION 'the file of an approved document version does not change' USING ERRCODE = '42501';
			END IF;
		END IF;
		IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
		RETURN NEW;
	END $$`,
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'nis2_version_guard' AND tgrelid = 'nis2_document_versions'::regclass) THEN
			CREATE TRIGGER nis2_version_guard BEFORE UPDATE OR DELETE ON nis2_document_versions
				FOR EACH ROW EXECUTE FUNCTION nis2_version_guard();
		END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'nis2_version_file_guard' AND tgrelid = 'nis2_register_files'::regclass) THEN
			CREATE TRIGGER nis2_version_file_guard BEFORE UPDATE OR DELETE ON nis2_register_files
				FOR EACH ROW EXECUTE FUNCTION nis2_version_guard();
		END IF;
	END $$`,
}
