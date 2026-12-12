package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateAutomation creates what building automation needs (module
// building_automation, docs/modules/AUTOMATION.md): the organizations'
// holiday calendars, the scenes, the time programs with their override and
// the last instant whose events were handled (claimed with a
// compare-and-set, so an event is written once with several core-api),
// the engine's heartbeat (a gap is a start or a failover), and the
// execution log. Every table carries org_id. Idempotent.
func MigrateAutomation(ctx context.Context, db *sql.DB) {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS automation_calendars (
			id          SERIAL PRIMARY KEY,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name        TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			entries     JSONB NOT NULL DEFAULT '[]',
			created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
			UNIQUE (org_id, name))`,
		`CREATE TABLE IF NOT EXISTS automation_scenes (
			id                    SERIAL PRIMARY KEY,
			org_id                INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name                  TEXT NOT NULL,
			description           TEXT NOT NULL DEFAULT '',
			steps                 JSONB NOT NULL DEFAULT '[]',
			restore_on_deactivate BOOLEAN NOT NULL DEFAULT false,
			active                BOOLEAN NOT NULL DEFAULT false,
			activated_at          TIMESTAMPTZ,
			activated_by          TEXT NOT NULL DEFAULT '',
			saved_values          JSONB,
			created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
			UNIQUE (org_id, name))`,
		`CREATE TABLE IF NOT EXISTS automation_schedules (
			id              SERIAL PRIMARY KEY,
			org_id          INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name            TEXT NOT NULL,
			description     TEXT NOT NULL DEFAULT '',
			enabled         BOOLEAN NOT NULL DEFAULT true,
			site_id         INT REFERENCES sites(id) ON DELETE SET NULL,
			timezone        TEXT NOT NULL DEFAULT '',
			tag_ids         INT[] NOT NULL DEFAULT '{}',
			scene_id        INT REFERENCES automation_scenes(id) ON DELETE SET NULL,
			resync_on_start BOOLEAN NOT NULL DEFAULT false,
			program         JSONB NOT NULL,
			override        JSONB,
			last_fired_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
			resynced_at     TIMESTAMPTZ,
			last_value      JSONB,
			last_run_at     TIMESTAMPTZ,
			last_status     TEXT NOT NULL DEFAULT '',
			created_by      TEXT NOT NULL DEFAULT '',
			created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
			UNIQUE (org_id, name))`,
		`CREATE INDEX IF NOT EXISTS automation_schedules_enabled ON automation_schedules (org_id) WHERE enabled`,
		`CREATE TABLE IF NOT EXISTS automation_engine (
			id        INT PRIMARY KEY CHECK (id = 1),
			last_tick TIMESTAMPTZ NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS automation_runs (
			id           BIGSERIAL PRIMARY KEY,
			org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			kind         TEXT NOT NULL CHECK (kind IN ('schedule', 'scene')),
			ref_id       INT NOT NULL,
			ref_name     TEXT NOT NULL DEFAULT '',
			trigger      TEXT NOT NULL,
			actor        TEXT NOT NULL DEFAULT '',
			at           TIMESTAMPTZ NOT NULL DEFAULT now(),
			scheduled_at TIMESTAMPTZ,
			status       TEXT NOT NULL,
			value        JSONB,
			results      JSONB NOT NULL DEFAULT '[]',
			detail       TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX IF NOT EXISTS automation_runs_ref ON automation_runs (org_id, kind, ref_id, at DESC)`,
		`CREATE INDEX IF NOT EXISTS automation_runs_at ON automation_runs (at)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: automation migration: %v", err)
		}
	}
}
