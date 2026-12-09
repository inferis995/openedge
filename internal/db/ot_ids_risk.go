package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateOTIDSRisk makes the tables of the last block of the Sicurezza OT
// pack: the passive IDS (docs/modules/OT_IDS.md) and the risk assessment per IEC
// 62443-3-2 (docs/modules/OT_RISK.md). Idempotent; runs after MigrateOTAssets
// (zones, conduits and assets are referenced).
//
//   - ot_ids_sensors: the sensors of an organization, each with the hash of
//     its token (the token is shown once), an optional pinned client
//     certificate, its last report and health;
//   - ot_ids_settings / ot_ids_zone_learning: the learning period of the
//     organization and of a zone put back in learning, thresholds, which
//     detections become alarms and incidents;
//   - ot_ids_baseline: the expected behavior, learned or accepted by a
//     person (pairs with their hours, protocols, functions that change a
//     device, devices, accepted scanners and conflicts);
//   - ot_ids_detections: what departs from it, one open record per cause
//     (repeats counted), with its evidence, the alarm and the incident;
//   - ot_ids_batches: the batches received (a batch sent twice is applied
//     once); ot_ids_hosts: the hosts seen, merged into the inventory;
//   - ot_risk_*: scales, the organization's own threats, the risks of
//     zones and conduits with their countermeasures and acceptance, the
//     reviews kept for the trend; remediation_actions gains source "risk".
func MigrateOTIDSRisk(ctx context.Context, db *sql.DB) {
	for _, q := range otIDSRiskTables {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: OT IDS/risk migration: %v", err)
		}
	}
	addRemediationSource(ctx, db, "risk")
	for _, q := range []string{
		`ALTER TABLE remediation_actions ADD COLUMN IF NOT EXISTS ot_risk_id BIGINT REFERENCES ot_risks(id) ON DELETE SET NULL`,
		`CREATE INDEX IF NOT EXISTS idx_remediation_actions_ot_risk ON remediation_actions (ot_risk_id) WHERE ot_risk_id IS NOT NULL`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: remediation_actions for risks: %v", err)
		}
	}
}

// addRemediationSource adds a value to remediation_actions.source keeping
// the values already allowed, whichever block of the pack migrated first.
func addRemediationSource(ctx context.Context, db *sql.DB, source string) {
	if _, err := db.ExecContext(ctx, `DO $$
	DECLARE def TEXT; vals TEXT[];
	BEGIN
		IF to_regclass('remediation_actions') IS NULL THEN RETURN; END IF;
		SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
			WHERE conrelid = 'remediation_actions'::regclass AND contype = 'c' AND pg_get_constraintdef(oid) LIKE '%source%' LIMIT 1;
		IF def IS NOT NULL AND def LIKE '%''`+source+`''%' THEN RETURN; END IF;
		SELECT COALESCE(array_agg(DISTINCT v), ARRAY[]::TEXT[]) INTO vals FROM (
			SELECT m[1] AS v FROM regexp_matches(COALESCE(def, ''), '''([a-z_]+)''', 'g') AS m
			UNION SELECT unnest(string_to_array(m[1], ',')) FROM regexp_matches(COALESCE(def, ''), '\{([a-z_,]+)\}', 'g') AS m) x;
		vals := array(SELECT DISTINCT unnest(vals || ARRAY['assessment','manual','`+source+`']) ORDER BY 1);
		EXECUTE 'ALTER TABLE remediation_actions DROP CONSTRAINT IF EXISTS remediation_actions_source_check';
		EXECUTE format('ALTER TABLE remediation_actions ADD CONSTRAINT remediation_actions_source_check CHECK (source IN (%s))',
			(SELECT string_agg(quote_literal(v), ', ') FROM unnest(vals) v));
	END $$`); err != nil {
		log.Printf("Warning: remediation_actions source %s: %v", source, err)
	}
}

var otIDSRiskTables = []string{
	`CREATE TABLE IF NOT EXISTS ot_ids_sensors (
		id             BIGSERIAL PRIMARY KEY,
		org_id         INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name           TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		description    TEXT NOT NULL DEFAULT '',
		area_id        INT REFERENCES areas(id) ON DELETE SET NULL,
		zone_id        BIGINT REFERENCES ot_zones(id) ON DELETE SET NULL,
		token_hash     TEXT NOT NULL UNIQUE,
		token_hint     TEXT NOT NULL DEFAULT '',
		cert_sha256    TEXT NOT NULL DEFAULT '',
		enabled        BOOLEAN NOT NULL DEFAULT TRUE,
		alarm_tag_id   INT REFERENCES tags(id) ON DELETE SET NULL,
		last_seen_at   TIMESTAMPTZ,
		last_batch_to  TIMESTAMPTZ,
		last_ip        TEXT NOT NULL DEFAULT '',
		version        TEXT NOT NULL DEFAULT '',
		stats          JSONB NOT NULL DEFAULT '{}',
		batches        BIGINT NOT NULL DEFAULT 0,
		created_by     TEXT NOT NULL DEFAULT '',
		created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_ids_sensors_org ON ot_ids_sensors (org_id)`,
	`CREATE TABLE IF NOT EXISTS ot_ids_settings (
		org_id                INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
		learning_days         INT NOT NULL DEFAULT 7 CHECK (learning_days BETWEEN 0 AND 90),
		learning_started_at   TIMESTAMPTZ,
		learning_until        TIMESTAMPTZ,
		off_hours             BOOLEAN NOT NULL DEFAULT FALSE,
		scan_targets          INT NOT NULL DEFAULT 20 CHECK (scan_targets BETWEEN 3 AND 10000),
		scan_hosts            INT NOT NULL DEFAULT 10 CHECK (scan_hosts BETWEEN 3 AND 10000),
		alarm_min_severity    TEXT NOT NULL DEFAULT 'warning' CHECK (alarm_min_severity IN ('info','warning','high','critical','none')),
		incident_min_severity TEXT NOT NULL DEFAULT 'none' CHECK (incident_min_severity IN ('info','warning','high','critical','none')),
		offline_minutes       INT NOT NULL DEFAULT 10 CHECK (offline_minutes BETWEEN 2 AND 1440),
		retention_days        INT NOT NULL DEFAULT 365 CHECK (retention_days BETWEEN 30 AND 3650),
		updated_by            TEXT NOT NULL DEFAULT '',
		updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE TABLE IF NOT EXISTS ot_ids_zone_learning (
		org_id  INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		zone_id BIGINT NOT NULL REFERENCES ot_zones(id) ON DELETE CASCADE,
		until   TIMESTAMPTZ NOT NULL,
		PRIMARY KEY (org_id, zone_id)
	)`,
	`CREATE TABLE IF NOT EXISTS ot_ids_baseline (
		id          BIGSERIAL PRIMARY KEY,
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		kind        TEXT NOT NULL CHECK (kind IN ('pair','protocol','op','device','scanner','ip_conflict','cross_zone')),
		key         TEXT NOT NULL,
		zone_id     BIGINT REFERENCES ot_zones(id) ON DELETE SET NULL,
		src_ip      TEXT NOT NULL DEFAULT '',
		dst_ip      TEXT NOT NULL DEFAULT '',
		protocol    TEXT NOT NULL DEFAULT '',
		port        INT NOT NULL DEFAULT 0,
		transport   TEXT NOT NULL DEFAULT '',
		code        TEXT NOT NULL DEFAULT '',
		name        TEXT NOT NULL DEFAULT '',
		category    TEXT NOT NULL DEFAULT '',
		hours       INT NOT NULL DEFAULT 0,
		count       BIGINT NOT NULL DEFAULT 0,
		origin      TEXT NOT NULL DEFAULT 'learned' CHECK (origin IN ('learned','accepted')),
		note        TEXT NOT NULL DEFAULT '',
		created_by  TEXT NOT NULL DEFAULT '',
		first_seen  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		last_seen   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, kind, key)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_ids_baseline_zone ON ot_ids_baseline (org_id, zone_id)`,
	`CREATE TABLE IF NOT EXISTS ot_ids_detections (
		id               BIGSERIAL PRIMARY KEY,
		org_id           INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		sensor_id        BIGINT REFERENCES ot_ids_sensors(id) ON DELETE SET NULL,
		kind             TEXT NOT NULL,
		severity         TEXT NOT NULL CHECK (severity IN ('info','warning','high','critical')),
		status           TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','acknowledged','whitelisted','closed')),
		dedupe_key       TEXT NOT NULL,
		title            TEXT NOT NULL,
		src_ip           TEXT NOT NULL DEFAULT '',
		dst_ip           TEXT NOT NULL DEFAULT '',
		src_asset_id     BIGINT REFERENCES ot_assets(id) ON DELETE SET NULL,
		dst_asset_id     BIGINT REFERENCES ot_assets(id) ON DELETE SET NULL,
		src_zone_id      BIGINT REFERENCES ot_zones(id) ON DELETE SET NULL,
		dst_zone_id      BIGINT REFERENCES ot_zones(id) ON DELETE SET NULL,
		protocol         TEXT NOT NULL DEFAULT '',
		port             INT NOT NULL DEFAULT 0,
		transport        TEXT NOT NULL DEFAULT '',
		code             TEXT NOT NULL DEFAULT '',
		evidence         JSONB NOT NULL DEFAULT '{}',
		occurrences      BIGINT NOT NULL DEFAULT 1,
		first_seen       TIMESTAMPTZ NOT NULL,
		last_seen        TIMESTAMPTZ NOT NULL,
		alarm_event_id   INT,
		incident_id      BIGINT,
		acknowledged_by  TEXT NOT NULL DEFAULT '',
		acknowledged_at  TIMESTAMPTZ,
		resolved_by      TEXT NOT NULL DEFAULT '',
		resolved_at      TIMESTAMPTZ,
		note             TEXT NOT NULL DEFAULT '',
		created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_ot_ids_detections_open ON ot_ids_detections (org_id, dedupe_key) WHERE status IN ('open','acknowledged')`,
	`CREATE INDEX IF NOT EXISTS idx_ot_ids_detections_org ON ot_ids_detections (org_id, last_seen DESC)`,
	`CREATE TABLE IF NOT EXISTS ot_ids_batches (
		sensor_id   BIGINT NOT NULL REFERENCES ot_ids_sensors(id) ON DELETE CASCADE,
		batch_id    TEXT NOT NULL,
		received_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		flows       INT NOT NULL DEFAULT 0,
		devices     INT NOT NULL DEFAULT 0,
		PRIMARY KEY (sensor_id, batch_id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_ids_batches_time ON ot_ids_batches (received_at)`,
	`CREATE TABLE IF NOT EXISTS ot_ids_hosts (
		id          BIGSERIAL PRIMARY KEY,
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		key         TEXT NOT NULL,
		mac         TEXT NOT NULL DEFAULT '',
		ip          TEXT NOT NULL DEFAULT '',
		hostname    TEXT NOT NULL DEFAULT '',
		info        JSONB NOT NULL DEFAULT '{}',
		sources     JSONB NOT NULL DEFAULT '[]',
		protocols   JSONB NOT NULL DEFAULT '[]',
		sensor_id   BIGINT REFERENCES ot_ids_sensors(id) ON DELETE SET NULL,
		first_seen  TIMESTAMPTZ NOT NULL,
		last_seen   TIMESTAMPTZ NOT NULL,
		seen_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		fingerprint TEXT NOT NULL DEFAULT '',
		merged_at   TIMESTAMPTZ,
		UNIQUE (org_id, key)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_ids_hosts_ip ON ot_ids_hosts (org_id, ip)`,

	`CREATE TABLE IF NOT EXISTS ot_risk_settings (
		org_id        INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
		likelihood    JSONB NOT NULL DEFAULT '[]',
		impacts       JSONB NOT NULL DEFAULT '[]',
		bands         JSONB NOT NULL DEFAULT '[]',
		tolerable     INT NOT NULL DEFAULT 6 CHECK (tolerable BETWEEN 1 AND 25),
		review_months INT NOT NULL DEFAULT 12 CHECK (review_months BETWEEN 1 AND 60),
		updated_by    TEXT NOT NULL DEFAULT '',
		updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE TABLE IF NOT EXISTS ot_risk_threats (
		id              BIGSERIAL PRIMARY KEY,
		org_id          INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		key             TEXT NOT NULL,
		name            TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
		description     TEXT NOT NULL DEFAULT '',
		category        TEXT NOT NULL DEFAULT '',
		likelihood      INT NOT NULL DEFAULT 3 CHECK (likelihood BETWEEN 1 AND 5),
		impacts         JSONB NOT NULL DEFAULT '{}',
		attacker_sl     INT NOT NULL DEFAULT 2 CHECK (attacker_sl BETWEEN 1 AND 4),
		frs             JSONB NOT NULL DEFAULT '[]',
		countermeasures JSONB NOT NULL DEFAULT '[]',
		detectable      BOOLEAN NOT NULL DEFAULT TRUE,
		created_by      TEXT NOT NULL DEFAULT '',
		created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, key)
	)`,
	`CREATE TABLE IF NOT EXISTS ot_risks (
		id                BIGSERIAL PRIMARY KEY,
		org_id            INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		number            TEXT NOT NULL,
		zone_id           BIGINT REFERENCES ot_zones(id) ON DELETE SET NULL,
		conduit_id        BIGINT REFERENCES ot_conduits(id) ON DELETE SET NULL,
		threat_key        TEXT NOT NULL DEFAULT '',
		title             TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 300),
		scenario          TEXT NOT NULL DEFAULT '',
		consequences      TEXT NOT NULL DEFAULT '',
		likelihood        INT NOT NULL DEFAULT 3 CHECK (likelihood BETWEEN 1 AND 5),
		impacts           JSONB NOT NULL DEFAULT '{}',
		countermeasures   JSONB NOT NULL DEFAULT '[]',
		treatment         TEXT NOT NULL DEFAULT '' CHECK (treatment IN ('','reduce','accept','transfer','avoid')),
		owner_id          INT REFERENCES users(id) ON DELETE SET NULL,
		owner_name        TEXT NOT NULL DEFAULT '',
		status            TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','assessed','accepted')),
		acceptance        JSONB,
		accepted_residual INT,
		accepted_at       TIMESTAMPTZ,
		accept_until      DATE,
		created_by        TEXT NOT NULL DEFAULT '',
		created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_by        TEXT NOT NULL DEFAULT '',
		updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, number)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_risks_zone ON ot_risks (org_id, zone_id)`,
	`CREATE TABLE IF NOT EXISTS ot_risk_reviews (
		id         BIGSERIAL PRIMARY KEY,
		org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		title      TEXT NOT NULL DEFAULT '',
		note       TEXT NOT NULL DEFAULT '',
		summary    JSONB NOT NULL DEFAULT '{}',
		items      JSONB NOT NULL DEFAULT '[]',
		created_by TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_risk_reviews_org ON ot_risk_reviews (org_id, created_at)`,
}
