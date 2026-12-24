package db

import (
	"context"
	"database/sql"
	"errors"
	"log"
)

type backupDB interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

// MigrateBackup prepares the tables of internal/backup and retires
// backup_settings, a second set of backup settings the page never showed: the
// scheduler read only that one, whose default was "off".
func MigrateBackup(ctx context.Context, db backupDB) {
	for _, q := range []string{
		`ALTER TABLE backup_catalog
			ADD COLUMN IF NOT EXISTS node                TEXT NOT NULL DEFAULT '',
			ADD COLUMN IF NOT EXISTS kind                TEXT NOT NULL DEFAULT 'file',
			ADD COLUMN IF NOT EXISTS db_bytes            BIGINT,
			ADD COLUMN IF NOT EXISTS raw_bytes           BIGINT,
			ADD COLUMN IF NOT EXISTS row_count           BIGINT,
			ADD COLUMN IF NOT EXISTS timescaledb_version TEXT,
			ADD COLUMN IF NOT EXISTS tested_at           TIMESTAMPTZ`,
		`CREATE TABLE IF NOT EXISTS backup_runs (
			id           BIGSERIAL PRIMARY KEY,
			kind         TEXT NOT NULL,
			status       TEXT NOT NULL,
			started_at   TIMESTAMPTZ NOT NULL,
			finished_at  TIMESTAMPTZ,
			filename     TEXT,
			size_bytes   BIGINT,
			message      TEXT,
			report       JSONB,
			node         TEXT NOT NULL DEFAULT '',
			requested_by TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_backup_runs_started ON backup_runs (started_at DESC)`,
		`INSERT INTO global_settings (key, value, description) VALUES
			('backup_test_schedule', 'monthly', 'How often a backup is restored into a temporary database, at night, to prove that it can be: off, weekly or monthly.'),
			('backup_s3_enabled', 'false', 'When true, every backup is copied to an S3-compatible storage.'),
			('backup_s3_endpoint', '', 'Address of the storage (https://host[:port]). Empty: AWS S3.'),
			('backup_s3_region', 'us-east-1', 'Region of the bucket.'),
			('backup_s3_bucket', '', 'Name of the bucket.'),
			('backup_s3_prefix', '', 'Folder inside the bucket.'),
			('backup_s3_access_key', '', 'Access key ID.'),
			('backup_s3_secret_key', '', 'Secret key, stored encrypted.'),
			('backup_s3_addressing', 'auto', 'How the bucket is named in the requests: auto, path or virtual-host.'),
			('backup_s3_retention_days', '0', 'Days the remote copies are kept. 0: as the local ones.')
			ON CONFLICT (key) DO NOTHING`,
		`UPDATE global_settings SET description = 'Cron expression for the backup, in the server''s time zone (TZ in .env). Default: 03:00 every day.'
			WHERE key = 'backup_schedule' AND description LIKE 'Cron expression (UTC)%'`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: backup tables: %v", err)
		}
	}
	if err := retireBackupSettings(ctx, db); err != nil {
		log.Printf("Warning: moving the backup settings: %v", err)
	}
}

// retireBackupSettings moves what backup_settings had in force into
// global_settings, once, and drops it. "Off" there was the default nobody
// could see, not a choice, and is not carried over. A value the administrator
// changed on the page wins over the old table's.
func retireBackupSettings(ctx context.Context, db backupDB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var there bool
	if err := tx.QueryRowContext(ctx, `SELECT to_regclass('backup_settings') IS NOT NULL`).Scan(&there); err != nil || !there {
		return err
	}
	var enabled bool
	var interval string
	var days int
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(enabled, false), COALESCE(interval_hours, ''), COALESCE(retention_days, 0)
		FROM backup_settings WHERE id = 1`).Scan(&enabled, &interval, &days)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if enabled {
		cron := map[string]string{"6h": "0 */6 * * *", "12h": "0 */12 * * *", "7d": "0 3 * * 0"}[interval]
		if _, err := tx.ExecContext(ctx, `UPDATE global_settings SET value = 'true', updated_at = NOW() WHERE key = 'backup_enabled'`); err != nil {
			return err
		}
		if cron != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE global_settings SET value = $1, updated_at = NOW()
				WHERE key = 'backup_schedule' AND value = '0 3 * * *'`, cron); err != nil {
				return err
			}
		}
		if days > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE global_settings SET value = $1::int::text, updated_at = NOW()
				WHERE key = 'backup_retention_days' AND value = '30'`, days); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE backup_settings`); err != nil {
		return err
	}
	return tx.Commit()
}
