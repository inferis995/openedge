package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateShiftLogSOE creates the tables of the shift logbook (internal/shiftlog,
// docs/modules/SHIFT_LOG.md) and of the sequence of events (internal/soe,
// docs/modules/SOE.md).
//
// The logbook is append-only: a trigger refuses UPDATE, DELETE and TRUNCATE
// on its entries, a correction or a handover acknowledgement is a new entry
// linked to the one it is about, and each entry carries its organization's
// sequence number, the hash of the entry before it and its own hash (computed
// in Go, internal/shiftlog). No foreign key to organizations: an append-only
// row cannot be cascaded away (as the Compliance pack's records).
//
// The sequence of events keeps the state changes of the tags flagged soe,
// with the device's own time stamp when it sent one, indexed on (org, ts).
// Idempotent: run at every start from runAutoMigrations.
func MigrateShiftLogSOE(ctx context.Context, db *sql.DB) {
	for _, q := range shiftLogSOETables {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("[DB] shift log / SOE: %v\n%s", err, firstLine(q))
		}
	}
}

var shiftLogSOETables = []string{
	`CREATE TABLE IF NOT EXISTS shift_log_entries (
		id          BIGSERIAL PRIMARY KEY,
		org_id      INT NOT NULL,
		seq         BIGINT NOT NULL,
		kind        TEXT NOT NULL CHECK (kind IN ('note','auto','handover','correction','ack')),
		category    TEXT NOT NULL,
		site_id     INT,
		shift_id    INT,
		shift_name  TEXT NOT NULL DEFAULT '',
		shift_start TIMESTAMPTZ,
		text        TEXT NOT NULL,
		links       JSONB NOT NULL DEFAULT '[]',
		open_items  JSONB NOT NULL DEFAULT '[]',
		ref_id      BIGINT,
		source      TEXT NOT NULL DEFAULT '',
		via         TEXT NOT NULL DEFAULT '',
		author_id   INT,
		author      TEXT NOT NULL,
		occurred_at TIMESTAMPTZ NOT NULL,
		at          TIMESTAMPTZ NOT NULL,
		prev_hash   TEXT NOT NULL,
		hash        TEXT NOT NULL,
		UNIQUE (org_id, seq)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_shift_log_time ON shift_log_entries (org_id, occurred_at DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_shift_log_ref ON shift_log_entries (ref_id) WHERE ref_id IS NOT NULL`,
	// An automatic entry is written once per event, whichever server saw it.
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_shift_log_source ON shift_log_entries (org_id, source) WHERE source <> ''`,
	// A handover is acknowledged once.
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_shift_log_ack ON shift_log_entries (ref_id) WHERE kind = 'ack'`,
	`CREATE OR REPLACE FUNCTION shift_log_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		RAISE EXCEPTION 'shift_log_entries is append-only: % refused', TG_OP USING ERRCODE = '42501';
	END $$`,
	`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'shift_log_entries_append_only' AND tgrelid = 'shift_log_entries'::regclass) THEN
			CREATE TRIGGER shift_log_entries_append_only BEFORE UPDATE OR DELETE ON shift_log_entries
				FOR EACH ROW EXECUTE FUNCTION shift_log_append_only();
		END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = 'shift_log_entries_no_truncate' AND tgrelid = 'shift_log_entries'::regclass) THEN
			CREATE TRIGGER shift_log_entries_no_truncate BEFORE TRUNCATE ON shift_log_entries
				FOR EACH STATEMENT EXECUTE FUNCTION shift_log_append_only();
		END IF;
	END $$`,
	// What the logbook writes by itself, per organization, and where the
	// follower got to in the audit trail and the alarms.
	`CREATE TABLE IF NOT EXISTS shift_log_settings (
		org_id          INT PRIMARY KEY,
		auto_alarm_ack  BOOLEAN NOT NULL DEFAULT TRUE,
		auto_critical   BOOLEAN NOT NULL DEFAULT TRUE,
		auto_interlocks BOOLEAN NOT NULL DEFAULT TRUE,
		auto_writes     BOOLEAN NOT NULL DEFAULT TRUE,
		auto_sequences  BOOLEAN NOT NULL DEFAULT TRUE,
		auto_schedules  BOOLEAN NOT NULL DEFAULT TRUE,
		audit_cursor    BIGINT,
		alarm_cursor    TIMESTAMPTZ,
		updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,

	// ---- sequence of events ----
	`ALTER TABLE tags ADD COLUMN IF NOT EXISTS soe BOOLEAN NOT NULL DEFAULT FALSE`,
	`CREATE TABLE IF NOT EXISTS soe_events (
		id          BIGSERIAL PRIMARY KEY,
		org_id      INT NOT NULL,
		tag_id      INT NOT NULL,
		ts          TIMESTAMPTZ NOT NULL,
		ts_source   BOOLEAN NOT NULL,
		received_at TIMESTAMPTZ NOT NULL,
		value       TEXT NOT NULL,
		prev_value  TEXT,
		quality     SMALLINT NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX IF NOT EXISTS idx_soe_events_org_ts ON soe_events (org_id, ts, id)`,
	// The same change seen twice (two servers, a replay) is kept once.
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_soe_events_once ON soe_events (tag_id, ts, value)`,
}
