package db

import (
	"context"
	"log"
)

// migrateHistorian makes sure that the tables of the history are there, and
// that TimescaleDB manages them when it is available. A new database gets them
// from migrations/20250308_schema.sql; one that was created without that file's
// TimescaleDB part, or lost a table, gets them here. First of all, because
// later migrations add columns to alarm_events.
func migrateHistorian(ctx context.Context, db Execer) {
	var available, installed bool
	_ = db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'timescaledb'),
		       EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'timescaledb')`).Scan(&available, &installed)
	if available && !installed {
		if _, err := optional(db, "the history works on ordinary tables too, without compression").ExecContext(ctx,
			`CREATE EXTENSION IF NOT EXISTS timescaledb CASCADE`); err != nil {
			log.Printf("Warning: timescaledb could not be enabled: %v", err)
		} else {
			installed = true
		}
	}

	for _, t := range []struct{ name, timeColumn, ddl string }{
		// The foreign key is not decoration. Without it, deleting a tag leaves
		// its history behind forever: rows no query joins, that retention still
		// ages, and that nobody can see or remove.
		{"tag_history", "time", `
			CREATE TABLE IF NOT EXISTS tag_history (
				id        BIGSERIAL,
				time      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				tag_id    INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
				value     DOUBLE PRECISION,
				source    VARCHAR(20) DEFAULT 'mqtt',
				PRIMARY KEY (time, id)
			)`},
		{"system_events", "time", `
			CREATE TABLE IF NOT EXISTS system_events (
				id         BIGSERIAL,
				time       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				gateway_id INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
				status     VARCHAR(20) NOT NULL,
				message    TEXT
			)`},
		{"alarm_definitions", "", `
			CREATE TABLE IF NOT EXISTS alarm_definitions (
				id SERIAL PRIMARY KEY,
				tag_id INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
				alarm_type VARCHAR(20) NOT NULL,
				threshold DOUBLE PRECISION,
				deadband DOUBLE PRECISION DEFAULT 0,
				delay_seconds INT DEFAULT 0,
				severity VARCHAR(20) DEFAULT 'warning',
				message TEXT,
				enabled BOOLEAN DEFAULT true,
				created_at TIMESTAMPTZ DEFAULT NOW(),
				updated_at TIMESTAMPTZ DEFAULT NOW()
			)`},
		{"alarm_events", "trigger_time", `
			CREATE TABLE IF NOT EXISTS alarm_events (
				id SERIAL,
				tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
				definition_id INTEGER REFERENCES alarm_definitions(id) ON DELETE SET NULL,
				status VARCHAR(50) NOT NULL,
				alarm_type VARCHAR(50) NOT NULL,
				severity VARCHAR(50) NOT NULL,
				message TEXT,
				value_at_trigger DOUBLE PRECISION,
				trigger_time TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				clear_time TIMESTAMPTZ,
				bg_ack_user VARCHAR(100),
				ack_time TIMESTAMPTZ,
				PRIMARY KEY (id, trigger_time)
			)`},
	} {
		if _, err := db.ExecContext(ctx, t.ddl); err != nil {
			log.Printf("Warning: %s table: %v", t.name, err)
			continue
		}
		// Asked before, not left to if_not_exists: create_hypertable locks the
		// table before it looks.
		if installed && t.timeColumn != "" && !isHypertable(db, t.name) {
			if _, err := optional(db, "it works as an ordinary table, without compression").ExecContext(ctx,
				`SELECT create_hypertable('`+t.name+`', '`+t.timeColumn+`', if_not_exists => TRUE)`); err != nil {
				log.Printf("Warning: %s stays an ordinary table: %v", t.name, err)
			}
		}
	}

	for _, stmt := range []string{
		`CREATE INDEX IF NOT EXISTS idx_tag_history_tag_time ON tag_history (tag_id, time DESC)`,
		// The primary key (time, id) serves the time alone as well: a sample
		// need not be written in these too. The second is create_hypertable's.
		// Not idx_tag_history_tag_id, a twin of the index above that some
		// databases have: the two share one index in each chunk, and dropping
		// either takes that one away from both.
		`DROP INDEX IF EXISTS idx_tag_history_time`,
		`DROP INDEX IF EXISTS tag_history_time_idx`,
		`CREATE INDEX IF NOT EXISTS idx_system_events_gw ON system_events (gateway_id, time DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_alarm_def_tag ON alarm_definitions (tag_id)`,
		`CREATE INDEX IF NOT EXISTS idx_alarm_events_status ON alarm_events (status)`,
		`CREATE INDEX IF NOT EXISTS idx_alarm_events_tag ON alarm_events (tag_id)`,
		`CREATE INDEX IF NOT EXISTS idx_alarm_events_time ON alarm_events (trigger_time DESC)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			log.Printf("Warning: history indexes: %v", err)
		}
	}
}
