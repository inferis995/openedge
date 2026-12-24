package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"
)

// What the hidden table had in force must go on after the upgrade, once, and
// never against what the administrator set on the page. Against a Postgres
// (OPENEDGE_TEST_DSN), in a schema of its own.
//
//nolint:gocyclo // one scenario against Postgres, step by step
func TestRetireBackupSettings(t *testing.T) {
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1) // search_path is the connection's
	ctx := context.Background()
	schema := fmt.Sprintf("bk_%d", time.Now().UnixNano())
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`CREATE SCHEMA ` + schema)
	t.Cleanup(func() { exec(`DROP SCHEMA ` + schema + ` CASCADE`) })
	exec(`SET search_path = ` + schema)
	exec(`CREATE TABLE global_settings (key TEXT PRIMARY KEY, value TEXT, description TEXT, updated_at TIMESTAMPTZ DEFAULT NOW())`)
	exec(`CREATE TABLE backup_catalog (id BIGSERIAL PRIMARY KEY, filename TEXT UNIQUE)`)

	const table = `CREATE TABLE backup_settings (id INT PRIMARY KEY, enabled BOOLEAN DEFAULT false, interval_hours TEXT, retention_days INT)`
	for _, c := range []struct {
		name, old     string
		page          [3]string // enabled, schedule, days
		wantUnchanged bool
		want          [3]string
	}{
		{"every 12 hours", `(1, true, '12h', 14)`, [3]string{"false", "0 3 * * *", "30"}, false, [3]string{"true", "0 */12 * * *", "14"}},
		{"every day", `(1, true, '24h', 30)`, [3]string{"false", "0 3 * * *", "30"}, false, [3]string{"true", "0 3 * * *", "30"}},
		{"the page wins", `(1, true, '6h', 7)`, [3]string{"true", "30 1 * * *", "90"}, true, [3]string{}},
		{"off is not a choice", `(1, false, '6h', 7)`, [3]string{"true", "0 3 * * *", "30"}, true, [3]string{}},
		{"unknown interval", `(1, true, '5h', NULL)`, [3]string{"false", "0 3 * * *", "30"}, false, [3]string{"true", "0 3 * * *", "30"}},
		{"no row", ``, [3]string{"false", "0 3 * * *", "30"}, true, [3]string{}},
	} {
		exec(`DELETE FROM global_settings`)
		exec(fmt.Sprintf(`INSERT INTO global_settings (key, value) VALUES ('backup_enabled', '%s'), ('backup_schedule', '%s'), ('backup_retention_days', '%s')`,
			c.page[0], c.page[1], c.page[2]))
		exec(table)
		if c.old != "" {
			exec(`INSERT INTO backup_settings VALUES ` + c.old)
		}
		want := c.want
		if c.wantUnchanged {
			want = c.page
		}
		// The second time, as at the next start, changes nothing.
		for i := 0; i < 2; i++ {
			MigrateBackup(ctx, db)
			var got [3]string
			if err := db.QueryRowContext(ctx, `SELECT
				(SELECT value FROM global_settings WHERE key = 'backup_enabled'),
				(SELECT value FROM global_settings WHERE key = 'backup_schedule'),
				(SELECT value FROM global_settings WHERE key = 'backup_retention_days')`).Scan(&got[0], &got[1], &got[2]); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%s, start %d: %v, want %v", c.name, i+1, got, want)
			}
		}
		var there bool
		if err := db.QueryRowContext(ctx, `SELECT to_regclass('backup_settings') IS NOT NULL OR to_regclass('backup_runs') IS NULL`).Scan(&there); err != nil || there {
			t.Errorf("%s: the tables are not as expected (%v)", c.name, err)
		}
	}
}
