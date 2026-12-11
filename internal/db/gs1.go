package db

import (
	"context"
	"database/sql"
	"log"
)

// MigrateGS1 creates the organization's GS1 settings (docs/modules/GS1.md): its
// company prefix and the resolver its Digital Link QR codes point to. The
// GTIN of an article and the dates of a lot are added with their tables
// (MigrateCustomFields, MigrateMES). Idempotent.
func MigrateGS1(ctx context.Context, db *sql.DB) {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS gs1_settings (
			org_id         INT PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
			company_prefix TEXT NOT NULL DEFAULT '' CHECK (company_prefix ~ '^([0-9]{4,12})?$'),
			resolver_url   TEXT NOT NULL DEFAULT '',
			updated_by     TEXT NOT NULL DEFAULT '',
			updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("[DB] gs1: %v", err)
		}
	}
}
