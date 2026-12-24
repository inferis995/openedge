package db

import (
	"context"
	"log"
)

// MigrateZones adds the time zone of an organization and of a site
// (internal/orgzone): an IANA name, NULL until someone sets it. Reports, the
// energy days and the MES shifts fall back to them before the server's zone,
// so with both NULL nothing changes. Idempotent.
func MigrateZones(ctx context.Context, db Execer) {
	for _, q := range []string{
		`ALTER TABLE organizations ADD COLUMN IF NOT EXISTS timezone TEXT`,
		`ALTER TABLE sites ADD COLUMN IF NOT EXISTS timezone TEXT`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: time zone migration: %v", err)
		}
	}
}
