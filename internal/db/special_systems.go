package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateSpecialSystems creates what the supervision of the special systems
// needs (module special_systems, docs/modules/SPECIAL_SYSTEMS.md): the
// systems (fire, intrusion, access, CCTV, elevators, emergency lighting, other)
// with their event mapping and their commands (off unless an administrator
// enables them), their points with the normalized live state, the cameras
// of the VMS (links only), and the log of state changes. Every table
// carries org_id. Idempotent.
func MigrateSpecialSystems(ctx context.Context, db *sql.DB) {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS special_systems (
			id               SERIAL PRIMARY KEY,
			org_id           INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			site_id          INT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			kind             TEXT NOT NULL,
			name             TEXT NOT NULL,
			vendor           TEXT NOT NULL DEFAULT '',
			model            TEXT NOT NULL DEFAULT '',
			notes            TEXT NOT NULL DEFAULT '',
			ingest_key       TEXT,
			mapping          JSONB NOT NULL DEFAULT '{}',
			auto_create      BOOLEAN NOT NULL DEFAULT false,
			commands_enabled BOOLEAN NOT NULL DEFAULT false,
			commands         JSONB NOT NULL DEFAULT '[]',
			enabled          BOOLEAN NOT NULL DEFAULT true,
			alarm_tag_id     INT REFERENCES tags(id) ON DELETE SET NULL,
			UNIQUE (org_id, name))`,
		`CREATE UNIQUE INDEX IF NOT EXISTS special_systems_ingest ON special_systems (org_id, ingest_key) WHERE ingest_key IS NOT NULL`,
		`CREATE TABLE IF NOT EXISTS special_cameras (
			id           SERIAL PRIMARY KEY,
			org_id       INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			site_id      INT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			name         TEXT NOT NULL,
			snapshot_url TEXT NOT NULL DEFAULT '',
			stream_url   TEXT NOT NULL DEFAULT '',
			vms_url      TEXT NOT NULL DEFAULT '',
			notes        TEXT NOT NULL DEFAULT '',
			UNIQUE (org_id, name))`,
		`CREATE TABLE IF NOT EXISTS special_points (
			id             SERIAL PRIMARY KEY,
			org_id         INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			system_id      INT NOT NULL REFERENCES special_systems(id) ON DELETE CASCADE,
			kind           TEXT NOT NULL DEFAULT 'zone',
			code           TEXT NOT NULL DEFAULT '',
			name           TEXT NOT NULL,
			location       TEXT NOT NULL DEFAULT '',
			tag_id         INT REFERENCES tags(id) ON DELETE SET NULL,
			state_map      JSONB NOT NULL DEFAULT '[]',
			camera_id      INT REFERENCES special_cameras(id) ON DELETE SET NULL,
			state          TEXT NOT NULL DEFAULT 'unknown',
			state_text     TEXT NOT NULL DEFAULT '',
			since          TIMESTAMPTZ,
			alarm_event_id INT,
			last_value     TEXT NOT NULL DEFAULT '')`,
		`CREATE UNIQUE INDEX IF NOT EXISTS special_points_code ON special_points (system_id, code) WHERE code <> ''`,
		`CREATE INDEX IF NOT EXISTS special_points_tag ON special_points (tag_id) WHERE tag_id IS NOT NULL`,
		`CREATE TABLE IF NOT EXISTS special_events (
			id             BIGSERIAL PRIMARY KEY,
			org_id         INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			system_id      INT NOT NULL REFERENCES special_systems(id) ON DELETE CASCADE,
			point_id       INT NOT NULL REFERENCES special_points(id) ON DELETE CASCADE,
			state          TEXT NOT NULL,
			prev           TEXT NOT NULL DEFAULT '',
			text           TEXT NOT NULL DEFAULT '',
			at             TIMESTAMPTZ NOT NULL,
			source         TEXT NOT NULL DEFAULT 'tag',
			severity       TEXT NOT NULL DEFAULT '',
			alarm_event_id INT)`,
		`CREATE INDEX IF NOT EXISTS special_events_org ON special_events (org_id, at DESC)`,
		`CREATE INDEX IF NOT EXISTS special_events_point ON special_events (point_id, at DESC)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: special systems migration: %v", err)
		}
	}
}
