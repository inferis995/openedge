package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateSelfcheck creates system_problems: what broke on the server itself
// (database, broker, historian, disks, backups, clock) and when it was over
// (internal/selfcheck). It is what keeps a restart from announcing again a
// problem already announced, or forgetting one nobody could be told of.
// Idempotent.
func MigrateSelfcheck(ctx context.Context, db interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}) {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS system_problems (
			node        TEXT NOT NULL DEFAULT '',
			key         TEXT NOT NULL,
			severity    TEXT NOT NULL,
			value       TEXT NOT NULL DEFAULT '',
			message     TEXT NOT NULL DEFAULT '',
			started_at  TIMESTAMPTZ NOT NULL,
			resolved_at TIMESTAMPTZ,
			told        BOOLEAN NOT NULL DEFAULT false, -- the operators know
			PRIMARY KEY (node, key, started_at)
		)`,
		`DELETE FROM system_problems WHERE resolved_at < NOW() - INTERVAL '1 year'`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: selfcheck migration: %v", err)
		}
	}
}
