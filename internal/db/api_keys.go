package db

import (
	"context"
	"log"
)

// MigrateAPIKeys gives the organizations' API keys what they open
// (internal/apikeys), an end, who made them, and the last warning about the
// end. The keys made before opened everything a key can: a box's now opens what
// a box needs, the others stay as they were.
func MigrateAPIKeys(ctx context.Context, db Execer) {
	for _, stmt := range []string{
		`ALTER TABLE org_api_keys
			ADD COLUMN IF NOT EXISTS scopes TEXT[],
			ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ,
			ADD COLUMN IF NOT EXISTS created_by TEXT NOT NULL DEFAULT '',
			ADD COLUMN IF NOT EXISTS warned_days INT`,
		`UPDATE org_api_keys SET scopes = CASE WHEN edge_agent_id IS NULL
			THEN ARRAY['edge','occupancy','special-systems','resources'] ELSE ARRAY['edge'] END WHERE scopes IS NULL`,
		`ALTER TABLE org_api_keys ALTER COLUMN scopes SET NOT NULL`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			log.Printf("Warning: org_api_keys migration: %v", err)
		}
	}
}
