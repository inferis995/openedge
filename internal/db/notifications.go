package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateNotifications creates what makes a notification survive a channel
// that is down and a restart (docs/modules/ALARMS.md, "Notifications"):
//
//   - notification_outbox: one row per notification and channel, written
//     before anything is sent and kept a while after, so that the page can
//     say what was delivered and what was not;
//   - alarm_events.attended_at: when core-api took charge of a raised alarm.
//     An open alarm that has none was raised while core-api was not listening.
//
// Idempotent.
func MigrateNotifications(ctx context.Context, db *sql.DB) {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS notification_outbox (
			id              BIGSERIAL PRIMARY KEY,
			org_id          INT NOT NULL DEFAULT 0, -- 0: the platform's own
			channel         TEXT NOT NULL,
			subject_key     TEXT NOT NULL DEFAULT '',
			critical        BOOLEAN NOT NULL DEFAULT FALSE,
			event           JSONB NOT NULL,
			status          TEXT NOT NULL DEFAULT 'pending', -- pending, sent, failed, dropped
			attempts        INT NOT NULL DEFAULT 0,
			next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			finished_at     TIMESTAMPTZ,
			last_error      TEXT NOT NULL DEFAULT '',
			last_error_at   TIMESTAMPTZ
		)`,
		`CREATE INDEX IF NOT EXISTS idx_notification_outbox_pending
			ON notification_outbox (channel, subject_key, id) WHERE status = 'pending'`,
		`CREATE INDEX IF NOT EXISTS idx_notification_outbox_created ON notification_outbox (created_at)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: notifications migration: %v\n%s", err, firstLine(q))
		}
	}

	var has bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_attribute
		WHERE attrelid = to_regclass('alarm_events') AND attname = 'attended_at' AND NOT attisdropped)`).Scan(&has); err != nil {
		log.Printf("Warning: notifications migration: %v", err)
		return
	}
	if has {
		return
	}
	// The alarms already there count as attended, or the first start after an
	// upgrade would notify every open one again: the default fills them
	// (without rewriting the table) and is then taken away. One transaction:
	// a row inserted in between must not get it.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		log.Printf("Warning: notifications migration: %v", err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{
		`ALTER TABLE alarm_events ADD COLUMN IF NOT EXISTS attended_at TIMESTAMPTZ DEFAULT '2000-01-01 00:00:00+00'`,
		`ALTER TABLE alarm_events ALTER COLUMN attended_at DROP DEFAULT`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: notifications migration: %v\n%s", err, firstLine(q))
			return
		}
	}
	if err := tx.Commit(); err != nil {
		log.Printf("Warning: notifications migration: %v", err)
	}
}
