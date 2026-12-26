package historytest

import (
	"context"
	"database/sql"
	"testing"

	appdb "github.com/ralph/industrial-edge-middleware/internal/db"
)

// Extend gives the tables a test has made for itself (organizations, sites,
// areas, gateways, tags, tag_history) what the historian reads besides. A tag
// is a REAL one unless the test says otherwise.
func Extend(t testing.TB, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS user_sites (user_id INT, site_id INT)`,
		`CREATE TABLE IF NOT EXISTS user_areas (user_id INT, area_id INT)`,
		`CREATE TABLE IF NOT EXISTS global_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, description TEXT)`,
		`ALTER TABLE tags
			ADD COLUMN IF NOT EXISTS code TEXT NOT NULL DEFAULT '',
			ADD COLUMN IF NOT EXISTS data_type TEXT NOT NULL DEFAULT 'REAL',
			ADD COLUMN IF NOT EXISTS historize BOOL NOT NULL DEFAULT true,
			ADD COLUMN IF NOT EXISTS historize_deadband FLOAT8 NOT NULL DEFAULT 0,
			ADD COLUMN IF NOT EXISTS eu_unit TEXT NOT NULL DEFAULT '',
			ADD COLUMN IF NOT EXISTS eu_decimals INT NOT NULL DEFAULT 2,
			ADD COLUMN IF NOT EXISTS value_labels JSONB,
			ADD COLUMN IF NOT EXISTS scaling_enabled BOOL NOT NULL DEFAULT false,
			ADD COLUMN IF NOT EXISTS scaling_eu_min FLOAT8 NOT NULL DEFAULT 0,
			ADD COLUMN IF NOT EXISTS scaling_eu_max FLOAT8 NOT NULL DEFAULT 100`,
		`CREATE INDEX IF NOT EXISTS tag_history_of_a_tag ON tag_history (tag_id, time DESC)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	appdb.MigrateHistory(ctx, db)
}
