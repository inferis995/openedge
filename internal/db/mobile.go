package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateMobile creates what the mobile app (the installable web UI,
// docs/modules/MOBILE.md) needs. Idempotent; called from runAutoMigrations.
//
//   - push_vapid: the server's VAPID key pair for Web Push, one row. The
//     private key is stored encrypted with ENCRYPTION_KEY ("enc:" + AES-GCM,
//     internal/crypto); without a key push is off and nothing is written.
//   - push_subscriptions: one row per browser/device a user allowed to
//     receive notifications on. The endpoint is unique: a device that signs
//     in as somebody else moves to that user.
//   - push_preferences: per user, which alarms reach their devices (lowest
//     severity, cleared events, quiet hours in their time zone).
//   - user_favorites: per user and organization, the tags and machines the
//     mobile home shows first.
//   - alarm_events.ack_comment: what the operator wrote when acknowledging.
func MigrateMobile(ctx context.Context, db *sql.DB) {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS push_vapid (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			public_key TEXT NOT NULL,
			private_key TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS push_subscriptions (
			id BIGSERIAL PRIMARY KEY,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			endpoint TEXT NOT NULL UNIQUE,
			p256dh TEXT NOT NULL,
			auth TEXT NOT NULL,
			device_name TEXT NOT NULL DEFAULT '',
			user_agent TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			last_success_at TIMESTAMPTZ,
			last_error TEXT NOT NULL DEFAULT '',
			last_error_at TIMESTAMPTZ
		)`,
		`CREATE INDEX IF NOT EXISTS idx_push_subscriptions_user ON push_subscriptions (user_id)`,
		`CREATE TABLE IF NOT EXISTS push_preferences (
			user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
			enabled BOOLEAN NOT NULL DEFAULT TRUE,
			min_severity TEXT NOT NULL DEFAULT 'warning',
			include_cleared BOOLEAN NOT NULL DEFAULT FALSE,
			quiet_enabled BOOLEAN NOT NULL DEFAULT FALSE,
			quiet_start TEXT NOT NULL DEFAULT '22:00',
			quiet_end TEXT NOT NULL DEFAULT '07:00',
			quiet_allow_critical BOOLEAN NOT NULL DEFAULT TRUE,
			timezone TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS user_favorites (
			id SERIAL PRIMARY KEY,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			kind TEXT NOT NULL CHECK (kind IN ('tag', 'machine')),
			tag_id INTEGER REFERENCES tags(id) ON DELETE CASCADE,
			machine_path TEXT,
			asset_id INTEGER REFERENCES assets(id) ON DELETE CASCADE,
			position INTEGER NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			CHECK ((kind = 'tag' AND tag_id IS NOT NULL) OR (kind = 'machine' AND machine_path IS NOT NULL))
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_user_favorites_tag ON user_favorites (user_id, org_id, tag_id) WHERE kind = 'tag'`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_user_favorites_machine ON user_favorites (user_id, org_id, machine_path) WHERE kind = 'machine'`,
		`ALTER TABLE alarm_events ADD COLUMN IF NOT EXISTS ack_comment TEXT NOT NULL DEFAULT ''`,
	}
	for _, q := range stmts {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: mobile migration: %v", err)
		}
	}
}
