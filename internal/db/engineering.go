package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateEngineering creates the tables of bulk engineering
// (docs/modules/ENGINEERING.md, internal/engineering):
//
//   - eng_templates: an organization's point templates, by key, the
//     definition as JSON;
//   - eng_machines and eng_points: what bulk engineering knows of a machine
//     (assets) and a tag beyond the core's columns — the template, the
//     source, the role, writable, the point's description and its own
//     Project Haystack markers ("-name" removes a mapped one); they go with
//     the machine or the tag;
//   - eng_haystack_map: the organization's overrides of the role → marker
//     mapping;
//   - eng_runs: every applied operation, for the report.
//
// Idempotent: run at every start from runAutoMigrations.
func MigrateEngineering(ctx context.Context, db *sql.DB) {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS eng_templates (
			id         SERIAL PRIMARY KEY,
			org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			key        TEXT NOT NULL CHECK (length(key) BETWEEN 1 AND 64),
			name       TEXT NOT NULL,
			equipment  TEXT NOT NULL DEFAULT '',
			protocol   TEXT NOT NULL DEFAULT '',
			definition JSONB NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (org_id, key)
		)`,
		`CREATE TABLE IF NOT EXISTS eng_machines (
			asset_id   INT PRIMARY KEY REFERENCES assets(id) ON DELETE CASCADE,
			org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			template   TEXT NOT NULL DEFAULT '',
			source     TEXT NOT NULL DEFAULT '',
			vars       JSONB NOT NULL DEFAULT '{}',
			haystack   TEXT[] NOT NULL DEFAULT '{}',
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS eng_points (
			tag_id      INT PRIMARY KEY REFERENCES tags(id) ON DELETE CASCADE,
			org_id      INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			role        TEXT NOT NULL DEFAULT '',
			template    TEXT NOT NULL DEFAULT '',
			source      TEXT NOT NULL DEFAULT '',
			writable    BOOLEAN NOT NULL DEFAULT FALSE,
			description TEXT NOT NULL DEFAULT '',
			haystack    TEXT[] NOT NULL DEFAULT '{}',
			updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_eng_points_org ON eng_points (org_id, template)`,
		`CREATE TABLE IF NOT EXISTS eng_haystack_map (
			org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			scope      TEXT NOT NULL,
			markers    TEXT[] NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (org_id, scope)
		)`,
		`CREATE TABLE IF NOT EXISTS eng_runs (
			id         BIGSERIAL PRIMARY KEY,
			org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			kind       TEXT NOT NULL,
			source     TEXT NOT NULL DEFAULT '',
			template   TEXT NOT NULL DEFAULT '',
			summary    JSONB NOT NULL DEFAULT '{}',
			username   TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_eng_runs_org ON eng_runs (org_id, id DESC)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: engineering migration: %v", err)
		}
	}
}
