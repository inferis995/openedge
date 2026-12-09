package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateReports creates the tables of scheduled reports (internal/reports,
// docs/modules/REPORTS.md). Idempotent; every table carries org_id and every query of
// the package is scoped by it.
//
//   - report_settings: per organization, the time zone of its reports (and of
//     each site), how long the archive keeps them, and when an email carries a
//     link instead of the files.
//   - report_calendars: time-band calendars (F1/F2/F3 and the like).
//   - report_templates: what goes in a report, as JSON.
//   - report_schedules: when a template runs, over which period, for whom.
//   - report_jobs: the queue. One row per run, claimed with FOR UPDATE SKIP
//     LOCKED so that of two servers only one runs it, retried with backoff.
//   - report_archive / report_files: every report generated, with its files,
//     kept in the database so both servers of a pair see the same archive.
func MigrateReports(ctx context.Context, db *sql.DB) {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS report_settings (
			org_id INTEGER PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
			timezone TEXT NOT NULL DEFAULT '',
			site_timezones JSONB NOT NULL DEFAULT '{}',
			retention_days INTEGER NOT NULL DEFAULT 365,
			link_threshold_kb INTEGER NOT NULL DEFAULT 5120,
			link_ttl_hours INTEGER NOT NULL DEFAULT 168,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS report_calendars (
			id SERIAL PRIMARY KEY,
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			definition JSONB NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS report_templates (
			id SERIAL PRIMARY KEY,
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			definition JSONB NOT NULL,
			created_by TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS report_schedules (
			id SERIAL PRIMARY KEY,
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			template_id INTEGER NOT NULL REFERENCES report_templates(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			cron TEXT NOT NULL,
			timezone TEXT NOT NULL DEFAULT '',
			period JSONB NOT NULL,
			formats TEXT[] NOT NULL DEFAULT '{pdf,xlsx}',
			recipients JSONB NOT NULL DEFAULT '{}',
			enabled BOOLEAN NOT NULL DEFAULT true,
			next_run_at TIMESTAMPTZ,
			last_run_at TIMESTAMPTZ,
			last_status TEXT NOT NULL DEFAULT '',
			created_by TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_report_schedules_due ON report_schedules (next_run_at) WHERE enabled`,
		`CREATE INDEX IF NOT EXISTS idx_report_schedules_org ON report_schedules (org_id)`,
		`CREATE TABLE IF NOT EXISTS report_archive (
			id BIGSERIAL PRIMARY KEY,
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			job_id BIGINT,
			schedule_id INTEGER REFERENCES report_schedules(id) ON DELETE SET NULL,
			template_id INTEGER REFERENCES report_templates(id) ON DELETE SET NULL,
			title TEXT NOT NULL,
			period_kind TEXT NOT NULL DEFAULT '',
			period_from TIMESTAMPTZ NOT NULL,
			period_to TIMESTAMPTZ NOT NULL,
			timezone TEXT NOT NULL DEFAULT 'UTC',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			expires_at TIMESTAMPTZ,
			delivery_status TEXT NOT NULL DEFAULT '',
			delivery JSONB NOT NULL DEFAULT '{}'
		)`,
		`CREATE INDEX IF NOT EXISTS idx_report_archive_org ON report_archive (org_id, created_at DESC)`,
		`CREATE TABLE IF NOT EXISTS report_files (
			archive_id BIGINT NOT NULL REFERENCES report_archive(id) ON DELETE CASCADE,
			format TEXT NOT NULL,
			content BYTEA NOT NULL,
			size INTEGER NOT NULL,
			sha256 TEXT NOT NULL,
			PRIMARY KEY (archive_id, format)
		)`,
		`CREATE TABLE IF NOT EXISTS report_jobs (
			id BIGSERIAL PRIMARY KEY,
			org_id INTEGER NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			schedule_id INTEGER REFERENCES report_schedules(id) ON DELETE SET NULL,
			template_id INTEGER NOT NULL REFERENCES report_templates(id) ON DELETE CASCADE,
			period_kind TEXT NOT NULL,
			period_from TIMESTAMPTZ NOT NULL,
			period_to TIMESTAMPTZ NOT NULL,
			timezone TEXT NOT NULL,
			formats TEXT[] NOT NULL,
			recipients JSONB NOT NULL DEFAULT '{}',
			status TEXT NOT NULL DEFAULT 'queued',
			attempts INTEGER NOT NULL DEFAULT 0,
			max_attempts INTEGER NOT NULL DEFAULT 5,
			run_after TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			locked_by TEXT NOT NULL DEFAULT '',
			locked_until TIMESTAMPTZ,
			last_error TEXT NOT NULL DEFAULT '',
			archive_id BIGINT REFERENCES report_archive(id) ON DELETE SET NULL,
			requested_by TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			finished_at TIMESTAMPTZ
		)`,
		`CREATE INDEX IF NOT EXISTS idx_report_jobs_pending ON report_jobs (run_after) WHERE status IN ('queued', 'running')`,
		`CREATE INDEX IF NOT EXISTS idx_report_jobs_org ON report_jobs (org_id, created_at DESC)`,
		// Editing templates and schedules is a permission of its own: an
		// operator may read the reports without deciding who gets them.
		`ALTER TABLE role_permissions ADD COLUMN IF NOT EXISTS can_manage_reports BOOLEAN NOT NULL DEFAULT false`,
		// Reports go to users by their address. The column comes from
		// migrations/20260613_users_email.sql, which only a new database
		// runs: an older one gets it here.
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS email TEXT`,
	}
	for _, q := range stmts {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: reports migration: %v", err)
		}
	}
}
