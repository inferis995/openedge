package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateBuildings creates the tables of the advanced buildings phase:
//
//   - FDD (docs/modules/BUILDINGS.md): the organization's settings, the equipment
//     the rules watch (template, role → tag bindings, parameters, the
//     learned model), the rule instances (each one an automation rule of
//     the rules engine) and the faults they raise.
//   - Airport (docs/modules/AIRPORT.md): settings, gates and stands with their HVAC
//     and ground power points, flights from the AODB, AODB connectors, the
//     HVAC commands sent, AGL and BHS systems.
//   - CMMS (docs/modules/CMMS.md): assets, spare parts, work orders with their
//     checklist, parts, labor, photos and history, maintenance plans.
//
// Every table carries org_id (or hangs from one that does). Idempotent: run
// at every start from runAutoMigrations.
func MigrateBuildings(ctx context.Context, db *sql.DB) {
	for _, group := range [][]string{fddTables, airportTables, cmmsTables} {
		for _, q := range group {
			if _, err := db.ExecContext(ctx, q); err != nil {
				log.Printf("Warning: buildings migration: %v", err)
			}
		}
	}
}

var fddTables = []string{
	`CREATE TABLE IF NOT EXISTS fdd_settings (
		org_id           INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
		price_eur_kwh    DOUBLE PRECISION NOT NULL DEFAULT 0.20 CHECK (price_eur_kwh >= 0 AND price_eur_kwh <= 100),
		currency         TEXT NOT NULL DEFAULT 'EUR',
		learning_enabled BOOLEAN NOT NULL DEFAULT TRUE,
		learning_days    INT NOT NULL DEFAULT 14 CHECK (learning_days BETWEEN 1 AND 90),
		updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE TABLE IF NOT EXISTS fdd_equipment (
		id          SERIAL PRIMARY KEY,
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name        TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		template    TEXT NOT NULL,
		site_id     INT REFERENCES sites(id) ON DELETE SET NULL,
		asset_id    INT REFERENCES assets(id) ON DELETE SET NULL,
		roles       JSONB NOT NULL DEFAULT '{}',
		params      JSONB NOT NULL DEFAULT '{}',
		nominal_kw  DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (nominal_kw >= 0),
		fan_kw      DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (fan_kw >= 0),
		meter_id    INT,
		learning    BOOLEAN NOT NULL DEFAULT TRUE,
		model       JSONB,
		model_at    TIMESTAMPTZ,
		enabled     BOOLEAN NOT NULL DEFAULT TRUE,
		created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, name)
	)`,
	`CREATE TABLE IF NOT EXISTS fdd_rules (
		id                 SERIAL PRIMARY KEY,
		org_id             INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		equipment_id       INT NOT NULL REFERENCES fdd_equipment(id) ON DELETE CASCADE,
		rule_key           TEXT NOT NULL,
		enabled            BOOLEAN NOT NULL DEFAULT TRUE,
		severity           TEXT NOT NULL DEFAULT 'warning',
		for_s              INT NOT NULL DEFAULT 900 CHECK (for_s >= 0),
		params             JSONB NOT NULL DEFAULT '{}',
		automation_rule_id INT,
		status             TEXT NOT NULL DEFAULT '',
		updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (equipment_id, rule_key)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_fdd_rules_automation ON fdd_rules (automation_rule_id)`,
	`CREATE TABLE IF NOT EXISTS fdd_faults (
		id             BIGSERIAL PRIMARY KEY,
		org_id         INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		equipment_id   INT NOT NULL REFERENCES fdd_equipment(id) ON DELETE CASCADE,
		rule_key       TEXT NOT NULL,
		source         TEXT NOT NULL DEFAULT 'rule' CHECK (source IN ('rule','learned')),
		severity       TEXT NOT NULL DEFAULT 'warning',
		status         TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','cleared')),
		started_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		cleared_at     TIMESTAMPTZ,
		waste_kw       DOUBLE PRECISION NOT NULL DEFAULT 0,
		price_eur_kwh  DOUBLE PRECISION NOT NULL DEFAULT 0,
		cost_per_hour  DOUBLE PRECISION NOT NULL DEFAULT 0,
		currency       TEXT NOT NULL DEFAULT 'EUR',
		price_source   TEXT NOT NULL DEFAULT 'configured',
		confidence     DOUBLE PRECISION,
		message        TEXT NOT NULL DEFAULT '',
		evidence       JSONB NOT NULL DEFAULT '{}',
		alarm_event_id INT,
		work_order_id  BIGINT,
		created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_fdd_faults_open ON fdd_faults (org_id, status, cost_per_hour DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_fdd_faults_equipment ON fdd_faults (equipment_id, rule_key, status)`,
}

var airportTables = []string{
	`CREATE TABLE IF NOT EXISTS airport_settings (
		org_id             INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
		timezone           TEXT NOT NULL DEFAULT 'Europe/Rome',
		lead_min           DOUBLE PRECISION NOT NULL DEFAULT 45 CHECK (lead_min >= 0 AND lead_min <= 720),
		lag_min            DOUBLE PRECISION NOT NULL DEFAULT 15 CHECK (lag_min >= 0 AND lag_min <= 720),
		arrival_dwell_min  DOUBLE PRECISION NOT NULL DEFAULT 30 CHECK (arrival_dwell_min >= 0 AND arrival_dwell_min <= 720),
		boarding_min       DOUBLE PRECISION NOT NULL DEFAULT 60 CHECK (boarding_min >= 0 AND boarding_min <= 720),
		merge_gap_min      DOUBLE PRECISION NOT NULL DEFAULT 20 CHECK (merge_gap_min >= 0 AND merge_gap_min <= 720),
		price_eur_kwh      DOUBLE PRECISION NOT NULL DEFAULT 0.20 CHECK (price_eur_kwh >= 0),
		pca_rate_per_hour  DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (pca_rate_per_hour >= 0),
		gpu_rate_per_hour  DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (gpu_rate_per_hour >= 0),
		energy_tag_id      INT REFERENCES tags(id) ON DELETE SET NULL,
		currency           TEXT NOT NULL DEFAULT 'EUR',
		updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE TABLE IF NOT EXISTS airport_gates (
		id              SERIAL PRIMARY KEY,
		org_id          INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		code            TEXT NOT NULL CHECK (length(code) BETWEEN 1 AND 32),
		name            TEXT NOT NULL DEFAULT '',
		kind            TEXT NOT NULL DEFAULT 'gate' CHECK (kind IN ('gate','stand')),
		site_id         INT REFERENCES sites(id) ON DELETE SET NULL,
		hvac_tag_id     INT REFERENCES tags(id) ON DELETE SET NULL,
		hvac_on_value   DOUBLE PRECISION NOT NULL DEFAULT 1,
		hvac_off_value  DOUBLE PRECISION NOT NULL DEFAULT 0,
		off_mode        TEXT NOT NULL DEFAULT 'write' CHECK (off_mode IN ('write','release')),
		lead_min        DOUBLE PRECISION CHECK (lead_min IS NULL OR (lead_min >= 0 AND lead_min <= 720)),
		lag_min         DOUBLE PRECISION CHECK (lag_min IS NULL OR (lag_min >= 0 AND lag_min <= 720)),
		hvac_kw         DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (hvac_kw >= 0),
		fixed_start     TEXT NOT NULL DEFAULT '05:00',
		fixed_end       TEXT NOT NULL DEFAULT '23:00',
		pca_run_tag_id  INT REFERENCES tags(id) ON DELETE SET NULL,
		pca_power_tag_id INT REFERENCES tags(id) ON DELETE SET NULL,
		gpu_run_tag_id  INT REFERENCES tags(id) ON DELETE SET NULL,
		gpu_power_tag_id INT REFERENCES tags(id) ON DELETE SET NULL,
		avail_tag_id    INT REFERENCES tags(id) ON DELETE SET NULL,
		mode            TEXT NOT NULL DEFAULT 'auto' CHECK (mode IN ('auto','on','off')),
		mode_until      TIMESTAMPTZ,
		mode_by         TEXT NOT NULL DEFAULT '',
		hvac_state      TEXT NOT NULL DEFAULT '',
		hvac_changed_at TIMESTAMPTZ,
		enabled         BOOLEAN NOT NULL DEFAULT TRUE,
		created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, code)
	)`,
	`CREATE TABLE IF NOT EXISTS airport_flights (
		id            BIGSERIAL PRIMARY KEY,
		org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		flight        TEXT NOT NULL CHECK (length(flight) BETWEEN 1 AND 16),
		direction     TEXT NOT NULL CHECK (direction IN ('A','D')),
		sched_date    DATE NOT NULL,
		airline       TEXT NOT NULL DEFAULT '',
		gate          TEXT NOT NULL DEFAULT '',
		stand         TEXT NOT NULL DEFAULT '',
		aircraft_type TEXT NOT NULL DEFAULT '',
		scheduled     TIMESTAMPTZ NOT NULL,
		estimated     TIMESTAMPTZ,
		actual        TIMESTAMPTZ,
		passengers    INT CHECK (passengers IS NULL OR passengers >= 0),
		status        TEXT NOT NULL DEFAULT '',
		source        TEXT NOT NULL DEFAULT 'manual',
		connector_id  INT,
		updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, flight, direction, sched_date)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_airport_flights_time ON airport_flights (org_id, scheduled)`,
	`CREATE TABLE IF NOT EXISTS airport_connectors (
		id          SERIAL PRIMARY KEY,
		org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name        TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		kind        TEXT NOT NULL CHECK (kind IN ('rest','csv')),
		config      JSONB NOT NULL DEFAULT '{}',
		mapping     JSONB NOT NULL DEFAULT '{}',
		secret      TEXT NOT NULL DEFAULT '',
		enabled     BOOLEAN NOT NULL DEFAULT TRUE,
		last_run_at TIMESTAMPTZ,
		last_status TEXT NOT NULL DEFAULT '',
		created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, name)
	)`,
	`CREATE TABLE IF NOT EXISTS airport_hvac_actions (
		id         BIGSERIAL PRIMARY KEY,
		org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		gate_id    INT NOT NULL REFERENCES airport_gates(id) ON DELETE CASCADE,
		action     TEXT NOT NULL CHECK (action IN ('on','off')),
		reason     TEXT NOT NULL DEFAULT '',
		flight_id  BIGINT,
		ok         BOOLEAN NOT NULL DEFAULT FALSE,
		detail     TEXT NOT NULL DEFAULT '',
		at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_airport_hvac_actions_gate ON airport_hvac_actions (gate_id, at DESC)`,
	`CREATE TABLE IF NOT EXISTS airport_systems (
		id             SERIAL PRIMARY KEY,
		org_id         INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		kind           TEXT NOT NULL CHECK (kind IN ('agl','bhs')),
		name           TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		state_tag_id   INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
		fault_values   DOUBLE PRECISION[] NOT NULL DEFAULT '{}',
		state_texts    JSONB NOT NULL DEFAULT '{}',
		severity       TEXT NOT NULL DEFAULT 'warning',
		alarm_event_id INT,
		created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, kind, name)
	)`,
}

var cmmsTables = []string{
	`CREATE TABLE IF NOT EXISTS cmms_settings (
		org_id        INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
		labor_rate    DOUBLE PRECISION NOT NULL DEFAULT 45 CHECK (labor_rate >= 0),
		currency      TEXT NOT NULL DEFAULT 'EUR',
		photo_max_kb  INT NOT NULL DEFAULT 5120 CHECK (photo_max_kb BETWEEN 64 AND 20480),
		updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE TABLE IF NOT EXISTS cmms_assets (
		id                SERIAL PRIMARY KEY,
		org_id            INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		code              TEXT NOT NULL CHECK (length(code) BETWEEN 1 AND 64),
		name              TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 160),
		kind              TEXT NOT NULL DEFAULT '',
		location          TEXT NOT NULL DEFAULT '',
		machine_id        INT REFERENCES assets(id) ON DELETE SET NULL,
		equipment_id      INT REFERENCES fdd_equipment(id) ON DELETE SET NULL,
		gate_id           INT REFERENCES airport_gates(id) ON DELETE SET NULL,
		manufacturer      TEXT NOT NULL DEFAULT '',
		model             TEXT NOT NULL DEFAULT '',
		serial            TEXT NOT NULL DEFAULT '',
		installed_on      DATE,
		criticality       INT NOT NULL DEFAULT 3 CHECK (criticality BETWEEN 1 AND 5),
		run_hours_tag_id  INT REFERENCES tags(id) ON DELETE SET NULL,
		cycles_tag_id     INT REFERENCES tags(id) ON DELETE SET NULL,
		notes             TEXT NOT NULL DEFAULT '',
		created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, code)
	)`,
	`CREATE TABLE IF NOT EXISTS cmms_parts (
		id         SERIAL PRIMARY KEY,
		org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		code       TEXT NOT NULL CHECK (length(code) BETWEEN 1 AND 64),
		name       TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 160),
		unit       TEXT NOT NULL DEFAULT 'pz',
		stock      DOUBLE PRECISION NOT NULL DEFAULT 0,
		min_stock  DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (min_stock >= 0),
		unit_cost  DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (unit_cost >= 0),
		location   TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, code)
	)`,
	`CREATE TABLE IF NOT EXISTS cmms_plans (
		id             SERIAL PRIMARY KEY,
		org_id         INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		asset_id       INT NOT NULL REFERENCES cmms_assets(id) ON DELETE CASCADE,
		title          TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
		kind           TEXT NOT NULL CHECK (kind IN ('calendar','run_hours','cycles')),
		interval_days  INT CHECK (interval_days IS NULL OR interval_days BETWEEN 1 AND 3660),
		interval_value DOUBLE PRECISION CHECK (interval_value IS NULL OR interval_value > 0),
		last_done_at   TIMESTAMPTZ,
		last_value     DOUBLE PRECISION,
		priority       TEXT NOT NULL DEFAULT 'medium',
		checklist      JSONB NOT NULL DEFAULT '[]',
		enabled        BOOLEAN NOT NULL DEFAULT TRUE,
		created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE TABLE IF NOT EXISTS cmms_work_orders (
		id             BIGSERIAL PRIMARY KEY,
		org_id         INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		number         TEXT NOT NULL,
		title          TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
		description    TEXT NOT NULL DEFAULT '',
		asset_id       INT REFERENCES cmms_assets(id) ON DELETE SET NULL,
		source         TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual','alarm','fdd','schedule','condition')),
		source_ref     BIGINT,
		plan_id        INT REFERENCES cmms_plans(id) ON DELETE SET NULL,
		kind           TEXT NOT NULL DEFAULT 'corrective' CHECK (kind IN ('corrective','preventive')),
		priority       TEXT NOT NULL DEFAULT 'medium' CHECK (priority IN ('low','medium','high','urgent')),
		status         TEXT NOT NULL DEFAULT 'open'
			CHECK (status IN ('open','assigned','in_progress','on_hold','completed','closed','cancelled')),
		assignee       TEXT NOT NULL DEFAULT '',
		due_at         TIMESTAMPTZ,
		started_at     TIMESTAMPTZ,
		completed_at   TIMESTAMPTZ,
		closed_at      TIMESTAMPTZ,
		notes          TEXT NOT NULL DEFAULT '',
		labor_hours    DOUBLE PRECISION NOT NULL DEFAULT 0,
		labor_cost     DOUBLE PRECISION NOT NULL DEFAULT 0,
		parts_cost     DOUBLE PRECISION NOT NULL DEFAULT 0,
		created_by     TEXT NOT NULL DEFAULT '',
		created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, number)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_cmms_wo_status ON cmms_work_orders (org_id, status)`,
	`CREATE INDEX IF NOT EXISTS idx_cmms_wo_asset ON cmms_work_orders (asset_id, created_at)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_cmms_wo_source ON cmms_work_orders (org_id, source, source_ref)
		WHERE source IN ('alarm','fdd') AND status NOT IN ('closed','cancelled')`,
	`CREATE TABLE IF NOT EXISTS cmms_wo_checklist (
		id       BIGSERIAL PRIMARY KEY,
		wo_id    BIGINT NOT NULL REFERENCES cmms_work_orders(id) ON DELETE CASCADE,
		position INT NOT NULL DEFAULT 0,
		text     TEXT NOT NULL CHECK (length(text) BETWEEN 1 AND 300),
		done     BOOLEAN NOT NULL DEFAULT FALSE,
		done_by  TEXT NOT NULL DEFAULT '',
		done_at  TIMESTAMPTZ,
		note     TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE TABLE IF NOT EXISTS cmms_wo_parts (
		id        BIGSERIAL PRIMARY KEY,
		wo_id     BIGINT NOT NULL REFERENCES cmms_work_orders(id) ON DELETE CASCADE,
		part_id   INT NOT NULL REFERENCES cmms_parts(id) ON DELETE RESTRICT,
		qty       DOUBLE PRECISION NOT NULL CHECK (qty > 0),
		unit_cost DOUBLE PRECISION NOT NULL DEFAULT 0,
		by_user   TEXT NOT NULL DEFAULT '',
		at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE TABLE IF NOT EXISTS cmms_wo_labor (
		id      BIGSERIAL PRIMARY KEY,
		wo_id   BIGINT NOT NULL REFERENCES cmms_work_orders(id) ON DELETE CASCADE,
		who     TEXT NOT NULL DEFAULT '',
		hours   DOUBLE PRECISION NOT NULL CHECK (hours > 0 AND hours <= 24),
		rate    DOUBLE PRECISION NOT NULL DEFAULT 0,
		note    TEXT NOT NULL DEFAULT '',
		at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE TABLE IF NOT EXISTS cmms_wo_photos (
		id           BIGSERIAL PRIMARY KEY,
		wo_id        BIGINT NOT NULL REFERENCES cmms_work_orders(id) ON DELETE CASCADE,
		org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		filename     TEXT NOT NULL DEFAULT '',
		content_type TEXT NOT NULL,
		size         INT NOT NULL,
		data         BYTEA NOT NULL,
		by_user      TEXT NOT NULL DEFAULT '',
		at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_cmms_wo_photos_wo ON cmms_wo_photos (wo_id)`,
	`CREATE TABLE IF NOT EXISTS cmms_wo_events (
		id         BIGSERIAL PRIMARY KEY,
		wo_id      BIGINT NOT NULL REFERENCES cmms_work_orders(id) ON DELETE CASCADE,
		from_state TEXT NOT NULL DEFAULT '',
		to_state   TEXT NOT NULL DEFAULT '',
		action     TEXT NOT NULL DEFAULT '',
		by_user    TEXT NOT NULL DEFAULT '',
		note       TEXT NOT NULL DEFAULT '',
		at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_cmms_wo_events_wo ON cmms_wo_events (wo_id, at)`,
}
