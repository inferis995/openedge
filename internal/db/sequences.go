package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateSequences creates the tables of the supervisory interlocks and the
// start/stop sequences (internal/sequences, docs/modules/SEQUENCES.md): the
// definitions (their conditions, steps and settings in definition, with the
// columns the queries filter on), each interlock's live state, each run's
// state machine (state, with the definition it started with), the engines
// working the runs (their heartbeat tells a stopped one), and the logs.
// Idempotent: run at every start from runAutoMigrations.
func MigrateSequences(ctx context.Context, db *sql.DB) {
	for _, q := range sequenceTables {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("[DB] sequences: %v\n%s", err, firstLine(q))
		}
	}
}

var sequenceTables = []string{
	`CREATE TABLE IF NOT EXISTS interlocks (
		id            SERIAL PRIMARY KEY,
		org_id        INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name          TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		target_tag_id INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
		definition    JSONB NOT NULL,
		enabled       BOOLEAN NOT NULL DEFAULT TRUE,
		created_by    INT REFERENCES users(id) ON DELETE SET NULL,
		created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, name)
	)`,
	// Every platform write looks its target up here.
	`CREATE INDEX IF NOT EXISTS idx_interlocks_target ON interlocks (target_tag_id) WHERE enabled`,
	`CREATE TABLE IF NOT EXISTS interlock_state (
		interlock_id INT PRIMARY KEY REFERENCES interlocks(id) ON DELETE CASCADE,
		org_id       INT NOT NULL,
		status       TEXT NOT NULL DEFAULT 'healthy',
		state        JSONB NOT NULL DEFAULT '{}',
		updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE TABLE IF NOT EXISTS interlock_events (
		id           BIGSERIAL PRIMARY KEY,
		interlock_id INT NOT NULL REFERENCES interlocks(id) ON DELETE CASCADE,
		org_id       INT NOT NULL,
		kind         TEXT NOT NULL,
		detail       JSONB NOT NULL DEFAULT '{}',
		user_id      INT,
		source       TEXT NOT NULL DEFAULT '',
		at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_interlock_events ON interlock_events (interlock_id, id DESC)`,
	`CREATE TABLE IF NOT EXISTS sequences (
		id         SERIAL PRIMARY KEY,
		org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
		name       TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
		definition JSONB NOT NULL,
		enabled    BOOLEAN NOT NULL DEFAULT TRUE,
		created_by INT REFERENCES users(id) ON DELETE SET NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (org_id, name)
	)`,
	`CREATE TABLE IF NOT EXISTS sequence_runs (
		id          BIGSERIAL PRIMARY KEY,
		sequence_id INT NOT NULL REFERENCES sequences(id) ON DELETE CASCADE,
		org_id      INT NOT NULL,
		status      TEXT NOT NULL,
		owner       TEXT NOT NULL DEFAULT '',
		state       JSONB NOT NULL,
		started_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		ended_at    TIMESTAMPTZ,
		updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_sequence_runs_sequence ON sequence_runs (sequence_id, id DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_sequence_runs_active ON sequence_runs (id) WHERE status IN ('running','held')`,
	`CREATE TABLE IF NOT EXISTS sequence_run_events (
		id      BIGSERIAL PRIMARY KEY,
		run_id  BIGINT NOT NULL REFERENCES sequence_runs(id) ON DELETE CASCADE,
		org_id  INT NOT NULL,
		kind    TEXT NOT NULL,
		step    INT NOT NULL DEFAULT -1,
		detail  TEXT NOT NULL DEFAULT '',
		user_id INT,
		at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_sequence_run_events ON sequence_run_events (run_id, id)`,
	`CREATE TABLE IF NOT EXISTS sequence_engines (
		id           TEXT PRIMARY KEY,
		heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
}
