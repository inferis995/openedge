package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateOccupancy creates what occupancy needs (module occupancy,
// docs/modules/OCCUPANCY.md): the spaces with their sources and automation
// hooks, each space's live state, the hours of state the analytics read,
// the log of changes of state, and the bookings pushed by calendars. Every
// table carries org_id. Idempotent.
func MigrateOccupancy(ctx context.Context, db *sql.DB) {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS occupancy_spaces (
			id                SERIAL PRIMARY KEY,
			org_id            INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			site_id           INT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			name              TEXT NOT NULL,
			floor             TEXT NOT NULL DEFAULT '',
			capacity          INT NOT NULL DEFAULT 0,
			area_m2           DOUBLE PRECISION NOT NULL DEFAULT 0,
			on_delay_s        INT NOT NULL DEFAULT 60,
			off_delay_s       INT NOT NULL DEFAULT 900,
			count_mode        TEXT NOT NULL DEFAULT 'max',
			sources           JSONB NOT NULL DEFAULT '[]',
			scene_occupied_id INT,
			scene_vacant_id   INT,
			schedule_id       INT,
			override_value    JSONB,
			override_max_min  INT NOT NULL DEFAULT 720,
			energy_meter_id   INT,
			underused_pct     DOUBLE PRECISION NOT NULL DEFAULT 30,
			enabled           BOOLEAN NOT NULL DEFAULT true,
			notes             TEXT NOT NULL DEFAULT '',
			UNIQUE (org_id, site_id, name))`,
		`CREATE TABLE IF NOT EXISTS occupancy_state (
			space_id   INT PRIMARY KEY REFERENCES occupancy_spaces(id) ON DELETE CASCADE,
			org_id     INT NOT NULL,
			occupied   BOOLEAN NOT NULL DEFAULT false,
			count      INT NOT NULL DEFAULT 0,
			booked     BOOLEAN NOT NULL DEFAULT false,
			raw        BOOLEAN NOT NULL DEFAULT false,
			raw_since  TIMESTAMPTZ NOT NULL,
			since      TIMESTAMPTZ NOT NULL,
			stale      BOOLEAN NOT NULL DEFAULT false,
			updated_at TIMESTAMPTZ NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS occupancy_hourly (
			space_id        INT NOT NULL REFERENCES occupancy_spaces(id) ON DELETE CASCADE,
			org_id          INT NOT NULL,
			hour            TIMESTAMPTZ NOT NULL,
			observed_s      DOUBLE PRECISION NOT NULL DEFAULT 0,
			occupied_s      DOUBLE PRECISION NOT NULL DEFAULT 0,
			count_s         DOUBLE PRECISION NOT NULL DEFAULT 0,
			booked_s        DOUBLE PRECISION NOT NULL DEFAULT 0,
			booked_vacant_s DOUBLE PRECISION NOT NULL DEFAULT 0,
			max_count       INT NOT NULL DEFAULT 0,
			PRIMARY KEY (space_id, hour))`,
		`CREATE INDEX IF NOT EXISTS occupancy_hourly_org ON occupancy_hourly (org_id, hour)`,
		`CREATE TABLE IF NOT EXISTS occupancy_events (
			id       BIGSERIAL PRIMARY KEY,
			org_id   INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			space_id INT NOT NULL REFERENCES occupancy_spaces(id) ON DELETE CASCADE,
			at       TIMESTAMPTZ NOT NULL,
			occupied BOOLEAN NOT NULL,
			count    INT NOT NULL DEFAULT 0,
			detail   TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX IF NOT EXISTS occupancy_events_space ON occupancy_events (org_id, space_id, at DESC)`,
		`CREATE TABLE IF NOT EXISTS occupancy_bookings (
			id          SERIAL PRIMARY KEY,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			space_id    INT NOT NULL REFERENCES occupancy_spaces(id) ON DELETE CASCADE,
			external_id TEXT NOT NULL DEFAULT '',
			title       TEXT NOT NULL DEFAULT '',
			organizer   TEXT NOT NULL DEFAULT '',
			starts_at   TIMESTAMPTZ NOT NULL,
			ends_at     TIMESTAMPTZ NOT NULL,
			attendees   INT NOT NULL DEFAULT 0,
			cancelled   BOOLEAN NOT NULL DEFAULT false,
			source      TEXT NOT NULL DEFAULT 'api',
			created_at  TIMESTAMPTZ NOT NULL DEFAULT now())`,
		`CREATE UNIQUE INDEX IF NOT EXISTS occupancy_bookings_ext ON occupancy_bookings (org_id, source, external_id) WHERE external_id <> ''`,
		`CREATE INDEX IF NOT EXISTS occupancy_bookings_time ON occupancy_bookings (org_id, space_id, starts_at)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: occupancy migration: %v", err)
		}
	}
}
