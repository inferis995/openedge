package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateOTAssets creates the tables of the OT asset inventory and of the
// IEC 62443-3-2 zones and conduits of the "Sicurezza OT" pack
// (docs/modules/OT_ASSETS.md):
//
//   - ot_zones, ot_conduits: the zones (target security level, scope,
//     position on the diagram) and the conduits between two of them
//     (allowed protocols and ports, direction, the asset enforcing it);
//   - ot_assets: one row per asset, whatever found it, linked to what
//     OpenEdge already holds (gateway, maintenance asset, machine) rather
//     than copying it; field_sources records where each field's value came
//     from and locked the fields a person set, which discovery never
//     overwrites (a different value waits in pending);
//   - ot_asset_sources: every source that saw an asset, with its own last
//     seen and confidence; ot_asset_files its photos and documents;
//   - ot_imports: the CSV/XLSX, Zeek and CSAF files imported (a CSV waits
//     there between its preview and its commit); ot_flows the conversations
//     between addresses seen in the Zeek logs;
//   - ot_identity_reads, ot_identify_settings: what a driver read of its
//     devices' identity when asked, and the per-gateway opt-in (off);
//   - ot_advisories, ot_advisory_vulns, ot_advisory_feeds, ot_kev: CSAF
//     advisories (their products and vulnerabilities), the URLs they are
//     fetched from (off by default), the known exploited CVEs;
//   - ot_vuln_matches: an advisory's vulnerability matched to an asset,
//     with its confidence and a person's decision.
//
// remediation_actions (the Assessment module's) gains the source
// "vulnerability" and the match an action comes from. Every table carries
// org_id and every query filters on it. Idempotent.
func MigrateOTAssets(ctx context.Context, db *sql.DB) {
	for _, q := range otAssetTables {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: OT assets migration: %v", err)
		}
	}
	// remediation_actions.source: the values already allowed (the
	// Assessment module's, and those another block of the pack adds) are
	// kept and "vulnerability" is added, whichever migration ran first.
	if _, err := db.ExecContext(ctx, `DO $$
	DECLARE def TEXT; vals TEXT[];
	BEGIN
		IF to_regclass('remediation_actions') IS NULL THEN RETURN; END IF;
		SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
			WHERE conrelid = 'remediation_actions'::regclass AND contype = 'c' AND pg_get_constraintdef(oid) LIKE '%source%' LIMIT 1;
		IF def IS NOT NULL AND def LIKE '%''vulnerability''%' THEN RETURN; END IF;
		-- The values as ARRAY['a'::text, …] or as '{a,b}'::text[], whichever form wrote them.
		SELECT COALESCE(array_agg(DISTINCT v), ARRAY[]::TEXT[]) INTO vals FROM (
			SELECT m[1] AS v FROM regexp_matches(COALESCE(def, ''), '''([a-z_]+)''', 'g') AS m
			UNION SELECT unnest(string_to_array(m[1], ',')) FROM regexp_matches(COALESCE(def, ''), '\{([a-z_,]+)\}', 'g') AS m) x;
		vals := array(SELECT DISTINCT unnest(vals || ARRAY['assessment','manual','vulnerability']) ORDER BY 1);
		EXECUTE 'ALTER TABLE remediation_actions DROP CONSTRAINT IF EXISTS remediation_actions_source_check';
		EXECUTE format('ALTER TABLE remediation_actions ADD CONSTRAINT remediation_actions_source_check CHECK (source IN (%s))',
			(SELECT string_agg(quote_literal(v), ', ') FROM unnest(vals) v));
	END $$`); err != nil {
		log.Printf("Warning: remediation_actions source: %v", err)
	}
	for _, q := range []string{
		`ALTER TABLE remediation_actions ADD COLUMN IF NOT EXISTS ot_match_id BIGINT REFERENCES ot_vuln_matches(id) ON DELETE SET NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_remediation_actions_ot_match ON remediation_actions (ot_match_id)
			WHERE ot_match_id IS NOT NULL AND status <> 'cancelled'`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: remediation_actions for vulnerabilities: %v", err)
		}
	}
}

var otAssetTables = []string{
	`CREATE TABLE IF NOT EXISTS ot_zones (
		id           BIGSERIAL PRIMARY KEY,
		org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name         TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		description  TEXT NOT NULL DEFAULT '',
		sl_target    INT NOT NULL DEFAULT 2 CHECK (sl_target BETWEEN 1 AND 4),
		site_id      INT REFERENCES sites(id) ON DELETE SET NULL,
		area_id      INT REFERENCES areas(id) ON DELETE SET NULL,
		color        TEXT NOT NULL DEFAULT '',
		layout       JSONB NOT NULL DEFAULT '{}',
		created_by   TEXT NOT NULL DEFAULT '',
		created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_ot_zones_name ON ot_zones (org_id, lower(name))`,
	`CREATE TABLE IF NOT EXISTS ot_assets (
		id               BIGSERIAL PRIMARY KEY,
		org_id           INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name             TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
		vendor           TEXT NOT NULL DEFAULT '',
		model            TEXT NOT NULL DEFAULT '',
		product_family   TEXT NOT NULL DEFAULT '',
		order_number     TEXT NOT NULL DEFAULT '',
		firmware_version TEXT NOT NULL DEFAULT '',
		hardware_version TEXT NOT NULL DEFAULT '',
		serial           TEXT NOT NULL DEFAULT '',
		cpe              TEXT NOT NULL DEFAULT '',
		ip               TEXT NOT NULL DEFAULT '',
		mac              TEXT NOT NULL DEFAULT '',
		hostname         TEXT NOT NULL DEFAULT '',
		protocols        JSONB NOT NULL DEFAULT '[]',
		ports            JSONB NOT NULL DEFAULT '[]',
		role             TEXT NOT NULL DEFAULT 'unknown',
		criticality      INT NOT NULL DEFAULT 3 CHECK (criticality BETWEEN 1 AND 5),
		site_id          INT REFERENCES sites(id) ON DELETE SET NULL,
		area_id          INT REFERENCES areas(id) ON DELETE SET NULL,
		line             TEXT NOT NULL DEFAULT '',
		owner_id         INT REFERENCES users(id) ON DELETE SET NULL,
		owner_name       TEXT NOT NULL DEFAULT '',
		zone_id          BIGINT REFERENCES ot_zones(id) ON DELETE SET NULL,
		lifecycle        TEXT NOT NULL DEFAULT 'in_service' CHECK (lifecycle IN ('in_service','spare','decommissioned')),
		end_of_support   DATE,
		notes            TEXT NOT NULL DEFAULT '',
		gateway_id       INT REFERENCES gateways(id) ON DELETE SET NULL,
		device_key       TEXT NOT NULL DEFAULT '',
		cmms_asset_id    INT,
		machine_id       INT,
		field_sources    JSONB NOT NULL DEFAULT '{}',
		locked           JSONB NOT NULL DEFAULT '[]',
		pending          JSONB NOT NULL DEFAULT '{}',
		custom           JSONB NOT NULL DEFAULT '{}',
		confidence       INT NOT NULL DEFAULT 0,
		first_seen       TIMESTAMPTZ,
		last_seen        TIMESTAMPTZ,
		created_by       TEXT NOT NULL DEFAULT '',
		created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_assets_org ON ot_assets (org_id, name)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_assets_ip ON ot_assets (org_id, ip) WHERE ip <> ''`,
	`CREATE INDEX IF NOT EXISTS idx_ot_assets_mac ON ot_assets (org_id, lower(mac)) WHERE mac <> ''`,
	`CREATE INDEX IF NOT EXISTS idx_ot_assets_zone ON ot_assets (zone_id)`,
	// One asset per device a gateway reaches (the device key tells the
	// devices of one gateway apart: a BACnet instance, a Modbus unit).
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_ot_assets_gateway ON ot_assets (org_id, gateway_id, device_key) WHERE gateway_id IS NOT NULL`,
	`CREATE TABLE IF NOT EXISTS ot_conduits (
		id                   BIGSERIAL PRIMARY KEY,
		org_id               INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name                 TEXT NOT NULL DEFAULT '',
		zone_a               BIGINT NOT NULL REFERENCES ot_zones(id) ON DELETE CASCADE,
		zone_b               BIGINT NOT NULL REFERENCES ot_zones(id) ON DELETE CASCADE,
		direction            TEXT NOT NULL DEFAULT 'both' CHECK (direction IN ('a_to_b','b_to_a','both')),
		rules                JSONB NOT NULL DEFAULT '[]',
		enforced_by_asset_id BIGINT REFERENCES ot_assets(id) ON DELETE SET NULL,
		sl_target            INT CHECK (sl_target BETWEEN 1 AND 4),
		description          TEXT NOT NULL DEFAULT '',
		created_by           TEXT NOT NULL DEFAULT '',
		created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		CHECK (zone_a <> zone_b)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_conduits_org ON ot_conduits (org_id)`,
	`CREATE TABLE IF NOT EXISTS ot_asset_sources (
		id          BIGSERIAL PRIMARY KEY,
		org_id      INT NOT NULL,
		asset_id    BIGINT NOT NULL REFERENCES ot_assets(id) ON DELETE CASCADE,
		source      TEXT NOT NULL,
		source_ref  TEXT NOT NULL DEFAULT '',
		confidence  INT NOT NULL DEFAULT 0,
		data        JSONB NOT NULL DEFAULT '{}',
		first_seen  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		last_seen   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (asset_id, source, source_ref)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_asset_sources_org ON ot_asset_sources (org_id, source)`,
	`CREATE TABLE IF NOT EXISTS ot_asset_files (
		id           BIGSERIAL PRIMARY KEY,
		org_id       INT NOT NULL,
		asset_id     BIGINT NOT NULL REFERENCES ot_assets(id) ON DELETE CASCADE,
		filename     TEXT NOT NULL DEFAULT '',
		content_type TEXT NOT NULL,
		size         INT NOT NULL,
		sha256       TEXT NOT NULL,
		data         BYTEA NOT NULL,
		note         TEXT NOT NULL DEFAULT '',
		uploaded_by  TEXT NOT NULL DEFAULT '',
		uploaded_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_asset_files ON ot_asset_files (asset_id)`,
	`CREATE TABLE IF NOT EXISTS ot_imports (
		id          BIGSERIAL PRIMARY KEY,
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		kind        TEXT NOT NULL CHECK (kind IN ('csv','xlsx','zeek','csaf','kev')),
		status      TEXT NOT NULL DEFAULT 'done' CHECK (status IN ('preview','done','failed')),
		filename    TEXT NOT NULL DEFAULT '',
		sha256      TEXT NOT NULL DEFAULT '',
		data        BYTEA,
		stats       JSONB NOT NULL DEFAULT '{}',
		created_by  TEXT NOT NULL DEFAULT '',
		created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_imports_org ON ot_imports (org_id, created_at DESC)`,
	`CREATE TABLE IF NOT EXISTS ot_flows (
		id           BIGSERIAL PRIMARY KEY,
		org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		src_ip       TEXT NOT NULL,
		dst_ip       TEXT NOT NULL,
		dst_port     INT NOT NULL DEFAULT 0,
		transport    TEXT NOT NULL DEFAULT '',
		service      TEXT NOT NULL DEFAULT '',
		src_asset_id BIGINT REFERENCES ot_assets(id) ON DELETE SET NULL,
		dst_asset_id BIGINT REFERENCES ot_assets(id) ON DELETE SET NULL,
		connections  BIGINT NOT NULL DEFAULT 0,
		bytes        BIGINT NOT NULL DEFAULT 0,
		first_seen   TIMESTAMPTZ NOT NULL,
		last_seen    TIMESTAMPTZ NOT NULL,
		import_id    BIGINT REFERENCES ot_imports(id) ON DELETE SET NULL,
		UNIQUE (org_id, src_ip, dst_ip, dst_port, transport, service)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_flows_src ON ot_flows (src_asset_id)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_flows_dst ON ot_flows (dst_asset_id)`,
	`CREATE TABLE IF NOT EXISTS ot_identify_settings (
		gateway_id        INT PRIMARY KEY REFERENCES gateways(id) ON DELETE CASCADE,
		org_id            INT NOT NULL,
		enabled           BOOLEAN NOT NULL DEFAULT FALSE,
		interval_hours    INT NOT NULL DEFAULT 24 CHECK (interval_hours BETWEEN 1 AND 720),
		last_requested_at TIMESTAMPTZ,
		updated_by        TEXT NOT NULL DEFAULT '',
		updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE TABLE IF NOT EXISTS ot_identity_reads (
		gateway_id  INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
		device_key  TEXT NOT NULL DEFAULT '',
		protocol    TEXT NOT NULL,
		address     TEXT NOT NULL DEFAULT '',
		identity    JSONB NOT NULL DEFAULT '{}',
		error       TEXT NOT NULL DEFAULT '',
		read_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (gateway_id, device_key)
	)`,
	`CREATE TABLE IF NOT EXISTS ot_advisories (
		id                BIGSERIAL PRIMARY KEY,
		org_id            INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		tracking_id       TEXT NOT NULL,
		title             TEXT NOT NULL DEFAULT '',
		publisher         TEXT NOT NULL DEFAULT '',
		version           TEXT NOT NULL DEFAULT '',
		release_date      TIMESTAMPTZ,
		current_release   TIMESTAMPTZ,
		source            TEXT NOT NULL DEFAULT 'file',
		url               TEXT NOT NULL DEFAULT '',
		sha256            TEXT NOT NULL DEFAULT '',
		products          JSONB NOT NULL DEFAULT '[]',
		notes             TEXT NOT NULL DEFAULT '',
		imported_by       TEXT NOT NULL DEFAULT '',
		imported_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, tracking_id)
	)`,
	`CREATE TABLE IF NOT EXISTS ot_advisory_vulns (
		id            BIGSERIAL PRIMARY KEY,
		org_id        INT NOT NULL,
		advisory_id   BIGINT NOT NULL REFERENCES ot_advisories(id) ON DELETE CASCADE,
		cve           TEXT NOT NULL DEFAULT '',
		title         TEXT NOT NULL DEFAULT '',
		cwe           TEXT NOT NULL DEFAULT '',
		cvss3         DOUBLE PRECISION,
		cvss3_vector  TEXT NOT NULL DEFAULT '',
		cvss4         DOUBLE PRECISION,
		cvss4_vector  TEXT NOT NULL DEFAULT '',
		kev           BOOLEAN NOT NULL DEFAULT FALSE,
		affected      JSONB NOT NULL DEFAULT '[]',
		fixed         JSONB NOT NULL DEFAULT '[]',
		remediations  JSONB NOT NULL DEFAULT '[]',
		position      INT NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_advisory_vulns ON ot_advisory_vulns (advisory_id)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_advisory_vulns_cve ON ot_advisory_vulns (org_id, cve)`,
	`CREATE TABLE IF NOT EXISTS ot_advisory_feeds (
		id            BIGSERIAL PRIMARY KEY,
		org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name          TEXT NOT NULL DEFAULT '',
		url           TEXT NOT NULL,
		enabled       BOOLEAN NOT NULL DEFAULT FALSE,
		last_fetch_at TIMESTAMPTZ,
		last_status   TEXT NOT NULL DEFAULT '',
		created_by    TEXT NOT NULL DEFAULT '',
		created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, url)
	)`,
	`CREATE TABLE IF NOT EXISTS ot_kev (
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		cve         TEXT NOT NULL,
		added_on    DATE,
		note        TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (org_id, cve)
	)`,
	`CREATE TABLE IF NOT EXISTS ot_vuln_matches (
		id           BIGSERIAL PRIMARY KEY,
		org_id       INT NOT NULL,
		asset_id     BIGINT NOT NULL REFERENCES ot_assets(id) ON DELETE CASCADE,
		vuln_id      BIGINT NOT NULL REFERENCES ot_advisory_vulns(id) ON DELETE CASCADE,
		product_id   TEXT NOT NULL DEFAULT '',
		confidence   INT NOT NULL DEFAULT 0,
		reasons      JSONB NOT NULL DEFAULT '[]',
		status       TEXT NOT NULL DEFAULT 'suggested' CHECK (status IN ('suggested','confirmed','dismissed')),
		note         TEXT NOT NULL DEFAULT '',
		decided_by   TEXT NOT NULL DEFAULT '',
		decided_at   TIMESTAMPTZ,
		matched_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (asset_id, vuln_id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_ot_vuln_matches_org ON ot_vuln_matches (org_id, status)`,
}
