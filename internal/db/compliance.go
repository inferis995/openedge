package db

import (
	"context"
	"database/sql"
	"log"
)

// AuditGenesisHash is the prev_hash of the first record of every chain.
const AuditGenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

// MigrateCompliance makes audit_logs a tamper-evident trail and creates the
// tables of the Compliance pack (docs/modules/COMPLIANCE.md). Idempotent: run at
// every start from runAutoMigrations.
//
// The audit trail is chained by the database itself, whoever writes it (the
// API, the drivers' own INSERTs, a server of an older version during a
// rolling upgrade): a BEFORE INSERT trigger stamps each row with its
// organization's next sequence number, the previous record's hash and
// sha256(prev_hash || canonical record), and another trigger refuses UPDATE,
// DELETE and TRUNCATE. The canonical form is written once, here, in SQL;
// internal/compliance/chain recomputes it in Go from the stored values to
// verify a chain.
//
// Rows written before this migration are sealed once, in id order, after a
// genesis record of their organization marked "pre-existing", in the same
// transaction that installs the triggers, with the table locked so that no
// row slips in between.
func MigrateCompliance(ctx context.Context, db *sql.DB) {
	if err := migrateAuditChain(ctx, db); err != nil {
		log.Printf("[DB] compliance: audit chain: %v", err)
	}
	for _, q := range complianceTables {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("[DB] compliance: %v\n%s", err, firstLine(q))
		}
	}
	// Append-only records: signatures, HACCP records, corrective actions and
	// verifications are never changed nor removed; a correction is a new
	// record. A database owner can still bypass this (docs/modules/COMPLIANCE.md).
	for _, t := range []string{"esign_signatures", "haccp_records", "haccp_corrective_actions", "haccp_verifications", "audit_anchors"} {
		q := `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = '` + t + `_append_only' AND tgrelid = '` + t + `'::regclass) THEN
				CREATE TRIGGER ` + t + `_append_only BEFORE UPDATE OR DELETE ON ` + t + `
					FOR EACH ROW EXECUTE FUNCTION compliance_append_only();
			END IF;
		END $$`
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("[DB] compliance: append-only %s: %v", t, err)
		}
	}
}

func firstLine(s string) string {
	for i, r := range s {
		if r == '\n' {
			return s[:i]
		}
	}
	return s
}

// auditChainDDL creates the columns, the functions and the head table. It
// runs inside the sealing transaction.
var auditChainDDL = []string{
	`ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS org_id INT`,
	`ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS chain_seq BIGINT`,
	`ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS prev_hash TEXT`,
	`ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS hash TEXT`,
	`ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS pre_existing BOOLEAN NOT NULL DEFAULT false`,
	// A record keeps the id of the user who acted after the user is deleted:
	// the foreign key would rewrite it to NULL, which is an UPDATE of the trail.
	`ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS audit_logs_user_id_fkey`,
	`CREATE TABLE IF NOT EXISTS audit_chain_heads (
		chain_org           INT PRIMARY KEY,
		seq                 BIGINT NOT NULL,
		hash                TEXT NOT NULL,
		purged_through_seq  BIGINT NOT NULL DEFAULT 0,
		purged_through_hash TEXT NOT NULL DEFAULT '',
		updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	// One field of the canonical form: name=length:value, or name=- for NULL.
	`CREATE OR REPLACE FUNCTION audit_field(k text, v text) RETURNS text LANGUAGE sql IMMUTABLE AS $$
		SELECT k || '=' || CASE WHEN v IS NULL THEN '-' ELSE octet_length(v)::text || ':' || v END || chr(10)
	$$`,
	// The canonical form of a record (internal/compliance/chain.Canonical).
	`CREATE OR REPLACE FUNCTION audit_canonical(r audit_logs) RETURNS text LANGUAGE sql STABLE AS $$
		SELECT 'openedge-audit-v1' || chr(10)
			|| audit_field('org', COALESCE(r.org_id, 0)::text)
			|| audit_field('seq', r.chain_seq::text)
			|| audit_field('id', r.id::text)
			|| audit_field('time', to_char(r.created_at, 'YYYY-MM-DD"T"HH24:MI:SS.US'))
			|| audit_field('user_id', r.user_id::text)
			|| audit_field('username', r.username::text)
			|| audit_field('action', r.action::text)
			|| audit_field('ip', r.ip_address::text)
			|| audit_field('user_agent', r.user_agent)
			|| audit_field('success', CASE r.success WHEN true THEN 'true' WHEN false THEN 'false' END)
			|| audit_field('pre_existing', CASE WHEN r.pre_existing THEN 'true' ELSE 'false' END)
			|| audit_field('details', r.details::text)
	$$`,
	`CREATE OR REPLACE FUNCTION audit_hash(r audit_logs) RETURNS text LANGUAGE sql STABLE AS $$
		SELECT encode(sha256(convert_to(r.prev_hash || audit_canonical(r), 'UTF8')), 'hex')
	$$`,
	// The organization of a record written without one: the details' org_id
	// (the handlers put the organization they acted on there), the user's
	// organization, a source named "…:org-N", a driver named by its gateway.
	`CREATE OR REPLACE FUNCTION audit_infer_org(p_user int, p_username text, p_details jsonb) RETURNS int LANGUAGE plpgsql STABLE AS $$
	DECLARE o int; m text[];
	BEGIN
		IF p_details IS NOT NULL AND jsonb_typeof(p_details) = 'object' AND jsonb_typeof(p_details->'org_id') = 'number' THEN
			RETURN (p_details->>'org_id')::numeric::int;
		END IF;
		IF p_user IS NOT NULL THEN
			SELECT org_id INTO o FROM users WHERE id = p_user;
			IF o IS NOT NULL THEN RETURN o; END IF;
		END IF;
		m := regexp_match(COALESCE(p_username, ''), ':org-([0-9]+)$');
		IF m IS NOT NULL THEN RETURN m[1]::int; END IF;
		m := regexp_match(COALESCE(p_username, ''), '^driver-[a-z0-9]+:([0-9]+)$');
		IF m IS NOT NULL THEN
			SELECT s.org_id INTO o FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
			WHERE g.id = m[1]::int;
			RETURN o;
		END IF;
		RETURN NULL;
	EXCEPTION WHEN OTHERS THEN
		RETURN NULL;
	END $$`,
	`CREATE OR REPLACE FUNCTION audit_chain_insert() RETURNS trigger LANGUAGE plpgsql AS $$
	DECLARE k int; h_seq bigint; h_hash text;
	BEGIN
		IF NEW.org_id IS NULL THEN
			NEW.org_id := audit_infer_org(NEW.user_id, NEW.username, NEW.details);
		END IF;
		IF NEW.created_at IS NULL THEN NEW.created_at := CURRENT_TIMESTAMP; END IF;
		NEW.pre_existing := COALESCE(NEW.pre_existing, false);
		k := COALESCE(NEW.org_id, 0);
		INSERT INTO audit_chain_heads (chain_org, seq, hash) VALUES (k, 0, repeat('0', 64)) ON CONFLICT DO NOTHING;
		SELECT seq, hash INTO h_seq, h_hash FROM audit_chain_heads WHERE chain_org = k FOR UPDATE;
		NEW.chain_seq := h_seq + 1;
		NEW.prev_hash := h_hash;
		NEW.hash := audit_hash(NEW);
		UPDATE audit_chain_heads SET seq = NEW.chain_seq, hash = NEW.hash, updated_at = NOW() WHERE chain_org = k;
		RETURN NEW;
	END $$`,
	// UPDATE is refused, except sealing a row written before the chain
	// existed (once, by this migration). DELETE is refused, except the purge
	// of an archived prefix of a chain (internal/compliance/retention), which
	// moves purged_through_seq first and leaves its own record behind.
	`CREATE OR REPLACE FUNCTION audit_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		IF TG_OP = 'UPDATE' THEN
			IF OLD.hash IS NULL AND current_setting('openedge.audit_seal', true) = 'on' THEN
				RETURN NEW;
			END IF;
			RAISE EXCEPTION 'audit_logs is append-only: UPDATE refused (record %)', OLD.id USING ERRCODE = '42501';
		END IF;
		IF current_setting('openedge.audit_purge', true) = 'on' AND OLD.chain_seq IS NOT NULL
			AND OLD.chain_seq <= (SELECT purged_through_seq FROM audit_chain_heads WHERE chain_org = COALESCE(OLD.org_id, 0)) THEN
			RETURN OLD;
		END IF;
		RAISE EXCEPTION 'audit_logs is append-only: DELETE refused (record %)', OLD.id USING ERRCODE = '42501';
	END $$`,
	`CREATE OR REPLACE FUNCTION audit_no_truncate() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		RAISE EXCEPTION '% is append-only: TRUNCATE refused', TG_TABLE_NAME USING ERRCODE = '42501';
	END $$`,
	`CREATE OR REPLACE FUNCTION compliance_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		RAISE EXCEPTION '% is append-only: % refused', TG_TABLE_NAME, TG_OP USING ERRCODE = '42501';
	END $$`,
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'audit_logs_chain' AND tgrelid = 'audit_logs'::regclass) THEN
			CREATE TRIGGER audit_logs_chain BEFORE INSERT ON audit_logs FOR EACH ROW EXECUTE FUNCTION audit_chain_insert();
		END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'audit_logs_immutable' AND tgrelid = 'audit_logs'::regclass) THEN
			CREATE TRIGGER audit_logs_immutable BEFORE UPDATE OR DELETE ON audit_logs FOR EACH ROW EXECUTE FUNCTION audit_immutable();
		END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'audit_logs_no_truncate' AND tgrelid = 'audit_logs'::regclass) THEN
			CREATE TRIGGER audit_logs_no_truncate BEFORE TRUNCATE ON audit_logs FOR EACH STATEMENT EXECUTE FUNCTION audit_no_truncate();
		END IF;
	END $$`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_audit_logs_chain ON audit_logs ((COALESCE(org_id, 0)), chain_seq)`,
	`CREATE INDEX IF NOT EXISTS idx_audit_logs_org_time ON audit_logs (org_id, created_at DESC)`,
	// Seals the rows written before the chain: per organization a genesis
	// record marked pre-existing, then the old rows in id order.
	`CREATE OR REPLACE FUNCTION audit_seal_legacy() RETURNS bigint LANGUAGE plpgsql AS $$
	DECLARE k int; cnt bigint; r audit_logs%ROWTYPE; h_seq bigint; h_hash text; n bigint := 0;
	BEGIN
		PERFORM set_config('openedge.audit_seal', 'on', true);
		UPDATE audit_logs SET org_id = audit_infer_org(user_id, username, details) WHERE hash IS NULL AND org_id IS NULL;
		FOR k, cnt IN SELECT COALESCE(org_id, 0), count(*) FROM audit_logs WHERE hash IS NULL GROUP BY 1 ORDER BY 1 LOOP
			IF NOT EXISTS (SELECT 1 FROM audit_chain_heads WHERE chain_org = k) THEN
				INSERT INTO audit_logs (org_id, username, action, ip_address, user_agent, details, success)
				VALUES (NULLIF(k, 0), 'system', 'audit.genesis', '0.0.0.0', 'openedge/migration',
					jsonb_build_object('note', 'pre-existing', 'pre_existing_rows', cnt), true);
			END IF;
			FOR r IN SELECT * FROM audit_logs WHERE hash IS NULL AND COALESCE(org_id, 0) = k ORDER BY id LOOP
				SELECT seq, hash INTO h_seq, h_hash FROM audit_chain_heads WHERE chain_org = k FOR UPDATE;
				r.pre_existing := true;
				r.chain_seq := h_seq + 1;
				r.prev_hash := h_hash;
				r.hash := audit_hash(r);
				UPDATE audit_logs SET pre_existing = true, chain_seq = r.chain_seq, prev_hash = r.prev_hash, hash = r.hash
				WHERE id = r.id;
				UPDATE audit_chain_heads SET seq = r.chain_seq, hash = r.hash, updated_at = NOW() WHERE chain_org = k;
				n := n + 1;
			END LOOP;
		END LOOP;
		RETURN n;
	END $$`,
}

func migrateAuditChain(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// No row may be written between installing the triggers and sealing the
	// old rows; a few milliseconds at every start once the trail is sealed.
	if _, err := tx.ExecContext(ctx, `LOCK TABLE audit_logs IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return err
	}
	for _, q := range auditChainDDL {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	var sealed int64
	if err := tx.QueryRowContext(ctx, `SELECT audit_seal_legacy()`).Scan(&sealed); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if sealed > 0 {
		log.Printf("[DB] compliance: %d pre-existing audit records sealed into the hash chain", sealed)
	}
	// A server role that is not a superuser also gives up UPDATE and
	// TRUNCATE on the table (DELETE stays, for the archived purge): the
	// triggers are the protection, the privileges a second one. The owner
	// or a superuser can grant them back, which is what the external
	// anchoring is for (docs/modules/COMPLIANCE.md).
	if _, err := db.ExecContext(ctx, `DO $$ BEGIN
		IF NOT (SELECT rolsuper FROM pg_roles WHERE rolname = current_user) THEN
			EXECUTE 'REVOKE UPDATE, TRUNCATE ON audit_logs FROM ' || quote_ident(current_user);
		END IF;
	END $$`); err != nil {
		log.Printf("[DB] compliance: revoking UPDATE on audit_logs: %v", err)
	}
	return nil
}

var complianceTables = []string{
	// ---- data integrity ----------------------------------------------------
	// The daily signed digest of each chain's head, also written outside the
	// database when OPENEDGE_AUDIT_ANCHOR_DIR is set.
	`CREATE TABLE IF NOT EXISTS audit_anchors (
		id          BIGSERIAL PRIMARY KEY,
		chain_org   INT NOT NULL,
		seq         BIGINT NOT NULL,
		hash        TEXT NOT NULL,
		digest      JSONB NOT NULL,
		signature   TEXT NOT NULL,
		public_key  TEXT NOT NULL,
		exported_to TEXT NOT NULL DEFAULT '',
		anchored_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_audit_anchors_org ON audit_anchors (chain_org, anchored_at DESC)`,
	`CREATE TABLE IF NOT EXISTS audit_verifications (
		id               BIGSERIAL PRIMARY KEY,
		chain_org        INT NOT NULL,
		verified_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		ok               BOOLEAN NOT NULL,
		checked          BIGINT NOT NULL DEFAULT 0,
		head_seq         BIGINT NOT NULL DEFAULT 0,
		first_broken_seq BIGINT,
		first_broken_id  BIGINT,
		reason           TEXT NOT NULL DEFAULT '',
		trigger          TEXT NOT NULL DEFAULT 'api'
	)`,
	`CREATE INDEX IF NOT EXISTS idx_audit_verifications_org ON audit_verifications (chain_org, verified_at DESC)`,
	`CREATE TABLE IF NOT EXISTS compliance_tag_groups (
		id      SERIAL PRIMARY KEY,
		org_id  INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name    TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		tag_ids INT[] NOT NULL DEFAULT '{}',
		UNIQUE (org_id, name)
	)`,
	`CREATE TABLE IF NOT EXISTS retention_policies (
		id            SERIAL PRIMARY KEY,
		org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name          TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		data_class    TEXT NOT NULL CHECK (data_class IN ('history','audit','reports')),
		tag_group_id  INT REFERENCES compliance_tag_groups(id) ON DELETE RESTRICT,
		retain_days   INT NOT NULL CHECK (retain_days BETWEEN 1 AND 36500),
		enabled       BOOLEAN NOT NULL DEFAULT true,
		last_run_at   TIMESTAMPTZ,
		last_result   JSONB NOT NULL DEFAULT '{}',
		created_by    TEXT NOT NULL DEFAULT '',
		created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, name)
	)`,
	`CREATE TABLE IF NOT EXISTS legal_holds (
		id          SERIAL PRIMARY KEY,
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name        TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
		data_class  TEXT NOT NULL CHECK (data_class IN ('history','audit','reports','all')),
		tag_ids     INT[] NOT NULL DEFAULT '{}',
		from_time   TIMESTAMPTZ,
		to_time     TIMESTAMPTZ,
		reason      TEXT NOT NULL DEFAULT '',
		created_by  TEXT NOT NULL DEFAULT '',
		created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		released_at TIMESTAMPTZ,
		released_by TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_legal_holds_org ON legal_holds (org_id) WHERE released_at IS NULL`,
	`CREATE TABLE IF NOT EXISTS compliance_archives (
		id           BIGSERIAL PRIMARY KEY,
		org_id       INT NOT NULL,
		policy_id    INT,
		data_class   TEXT NOT NULL,
		created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		range_to     TIMESTAMPTZ,
		rows         BIGINT NOT NULL DEFAULT 0,
		deleted_rows BIGINT NOT NULL DEFAULT 0,
		manifest     JSONB NOT NULL,
		signature    TEXT NOT NULL,
		sha256       TEXT NOT NULL,
		size_bytes   BIGINT NOT NULL DEFAULT 0,
		content      BYTEA,
		path         TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_compliance_archives_org ON compliance_archives (org_id, created_at DESC)`,
	`CREATE TABLE IF NOT EXISTS history_integrity_proofs (
		id          BIGSERIAL PRIMARY KEY,
		org_id      INT NOT NULL,
		group_key   TEXT NOT NULL,
		day         DATE NOT NULL,
		tags        INT NOT NULL,
		rows        BIGINT NOT NULL,
		digest      TEXT NOT NULL,
		per_tag     JSONB NOT NULL DEFAULT '{}',
		signature   TEXT NOT NULL,
		computed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, group_key, day)
	)`,
	// ---- electronic signatures ---------------------------------------------
	`CREATE TABLE IF NOT EXISTS esign_action_settings (
		org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		action     TEXT NOT NULL,
		required   BOOLEAN NOT NULL DEFAULT false,
		two_person BOOLEAN NOT NULL DEFAULT false,
		meanings   TEXT[] NOT NULL DEFAULT '{}',
		scope      JSONB NOT NULL DEFAULT '{}',
		updated_by TEXT NOT NULL DEFAULT '',
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (org_id, action)
	)`,
	// A signature: who (and the name printed with it), when (UTC and the
	// signer's local time), what it means, on which record (and that
	// record's hash at the time). No foreign keys: it outlives what it signed.
	`CREATE TABLE IF NOT EXISTS esign_signatures (
		id             BIGSERIAL PRIMARY KEY,
		org_id         INT NOT NULL,
		user_id        INT NOT NULL,
		username       TEXT NOT NULL,
		printed_name   TEXT NOT NULL,
		action         TEXT NOT NULL,
		record_type    TEXT NOT NULL,
		record_id      TEXT NOT NULL,
		record_hash    TEXT NOT NULL,
		meaning        TEXT NOT NULL,
		reason         TEXT NOT NULL DEFAULT '',
		signed_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		time_zone      TEXT NOT NULL DEFAULT 'UTC',
		local_time     TEXT NOT NULL DEFAULT '',
		author_user_id INT,
		mfa            BOOLEAN NOT NULL DEFAULT false,
		ip_address     TEXT NOT NULL DEFAULT '',
		user_agent     TEXT NOT NULL DEFAULT '',
		manifest_hash  TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_esign_signatures_record ON esign_signatures (org_id, record_type, record_id)`,
	`CREATE INDEX IF NOT EXISTS idx_esign_signatures_time ON esign_signatures (org_id, signed_at DESC)`,
	`CREATE TABLE IF NOT EXISTS compliance_account_policy (
		org_id                  INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
		min_password_length     INT NOT NULL DEFAULT 12 CHECK (min_password_length BETWEEN 8 AND 128),
		password_classes        INT NOT NULL DEFAULT 0 CHECK (password_classes BETWEEN 0 AND 4),
		password_max_age_days   INT NOT NULL DEFAULT 0 CHECK (password_max_age_days BETWEEN 0 AND 3650),
		session_idle_minutes    INT NOT NULL DEFAULT 0 CHECK (session_idle_minutes BETWEEN 0 AND 1440),
		reauth_interval_minutes INT NOT NULL DEFAULT 0 CHECK (reauth_interval_minutes BETWEEN 0 AND 10080),
		access_review_days      INT NOT NULL DEFAULT 90 CHECK (access_review_days BETWEEN 0 AND 3650),
		forbid_shared_accounts  BOOLEAN NOT NULL DEFAULT true,
		updated_by              TEXT NOT NULL DEFAULT '',
		updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`ALTER TABLE users ADD COLUMN IF NOT EXISTS shared_account BOOLEAN NOT NULL DEFAULT false`,
	`ALTER TABLE users ADD COLUMN IF NOT EXISTS password_changed_at TIMESTAMPTZ`,
	// When the password was last set, for the policy's maximum age: stamped
	// by the database whichever path sets it.
	`CREATE OR REPLACE FUNCTION users_password_changed() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		IF TG_OP = 'INSERT' OR NEW.password_hash IS DISTINCT FROM OLD.password_hash THEN
			NEW.password_changed_at := NOW();
		END IF;
		RETURN NEW;
	END $$`,
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'users_password_changed' AND tgrelid = 'users'::regclass) THEN
			CREATE TRIGGER users_password_changed BEFORE INSERT OR UPDATE OF password_hash ON users
				FOR EACH ROW EXECUTE FUNCTION users_password_changed();
		END IF;
	END $$`,
	`ALTER TABLE recipes ADD COLUMN IF NOT EXISTS updated_by INT`,
	`CREATE TABLE IF NOT EXISTS compliance_access_reviews (
		id            SERIAL PRIMARY KEY,
		org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		due_at        TIMESTAMPTZ NOT NULL,
		status        TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','completed')),
		snapshot      JSONB NOT NULL,
		snapshot_hash TEXT NOT NULL,
		notes         TEXT NOT NULL DEFAULT '',
		completed_at  TIMESTAMPTZ,
		completed_by  TEXT NOT NULL DEFAULT '',
		signature_id  BIGINT
	)`,
	`CREATE INDEX IF NOT EXISTS idx_access_reviews_org ON compliance_access_reviews (org_id, created_at DESC)`,
	// ---- HACCP -------------------------------------------------------------
	`CREATE TABLE IF NOT EXISTS haccp_ccps (
		id                 SERIAL PRIMARY KEY,
		org_id             INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name               TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		kind               TEXT NOT NULL DEFAULT 'other'
			CHECK (kind IN ('cold_room','freezer','blast_chiller','cooking','hot_holding','other')),
		hazard             TEXT NOT NULL DEFAULT '',
		location           TEXT NOT NULL DEFAULT '',
		tag_id             INT REFERENCES tags(id) ON DELETE SET NULL,
		unit               TEXT NOT NULL DEFAULT '°C',
		limit_min          DOUBLE PRECISION,
		limit_max          DOUBLE PRECISION,
		interval_minutes   INT NOT NULL DEFAULT 60 CHECK (interval_minutes BETWEEN 1 AND 10080),
		deviation_delay_s  INT NOT NULL DEFAULT 0 CHECK (deviation_delay_s BETWEEN 0 AND 86400),
		monitoring         TEXT NOT NULL DEFAULT '',
		corrective_plan    TEXT NOT NULL DEFAULT '',
		enabled            BOOLEAN NOT NULL DEFAULT true,
		out_since          TIMESTAMPTZ,
		created_by         TEXT NOT NULL DEFAULT '',
		created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		CHECK (limit_min IS NOT NULL OR limit_max IS NOT NULL),
		CHECK (limit_min IS NULL OR limit_max IS NULL OR limit_min <= limit_max),
		UNIQUE (org_id, name)
	)`,
	`CREATE TABLE IF NOT EXISTS haccp_records (
		id           BIGSERIAL PRIMARY KEY,
		org_id       INT NOT NULL,
		ccp_id       INT NOT NULL,
		at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		value        DOUBLE PRECISION NOT NULL,
		limit_min    DOUBLE PRECISION,
		limit_max    DOUBLE PRECISION,
		within       BOOLEAN NOT NULL,
		source       TEXT NOT NULL CHECK (source IN ('auto','manual')),
		recorded_by  TEXT NOT NULL DEFAULT '',
		note         TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_haccp_records_ccp ON haccp_records (ccp_id, at DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_haccp_records_org ON haccp_records (org_id, at DESC)`,
	`CREATE TABLE IF NOT EXISTS haccp_deviations (
		id             BIGSERIAL PRIMARY KEY,
		org_id         INT NOT NULL,
		ccp_id         INT NOT NULL,
		started_at     TIMESTAMPTZ NOT NULL,
		ended_at       TIMESTAMPTZ,
		first_value    DOUBLE PRECISION NOT NULL,
		peak_value     DOUBLE PRECISION NOT NULL,
		limit_min      DOUBLE PRECISION,
		limit_max      DOUBLE PRECISION,
		source         TEXT NOT NULL DEFAULT 'auto',
		alarm_event_id INT,
		status         TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','action_recorded','closed')),
		closed_at      TIMESTAMPTZ
	)`,
	`CREATE INDEX IF NOT EXISTS idx_haccp_deviations_org ON haccp_deviations (org_id, started_at DESC)`,
	`CREATE TABLE IF NOT EXISTS haccp_corrective_actions (
		id                  BIGSERIAL PRIMARY KEY,
		org_id              INT NOT NULL,
		deviation_id        BIGINT NOT NULL,
		action_taken        TEXT NOT NULL,
		product_disposition TEXT NOT NULL CHECK (product_disposition IN ('released','reworked','discarded','held','not_applicable')),
		disposition_note    TEXT NOT NULL DEFAULT '',
		performed_by        TEXT NOT NULL,
		performed_by_name   TEXT NOT NULL DEFAULT '',
		performed_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		signature_id        BIGINT
	)`,
	`CREATE INDEX IF NOT EXISTS idx_haccp_actions_dev ON haccp_corrective_actions (deviation_id)`,
	`CREATE TABLE IF NOT EXISTS haccp_verifications (
		id          BIGSERIAL PRIMARY KEY,
		org_id      INT NOT NULL,
		ccp_id      INT NOT NULL,
		kind        TEXT NOT NULL CHECK (kind IN ('record_review','calibration','observation','other')),
		result      TEXT NOT NULL CHECK (result IN ('ok','not_ok')),
		note        TEXT NOT NULL DEFAULT '',
		verified_by TEXT NOT NULL,
		verified_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_haccp_verifications_ccp ON haccp_verifications (ccp_id, verified_at DESC)`,
}
