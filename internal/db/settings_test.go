package db

import (
	"context"
	"testing"
)

func TestARenamedSettingKeepsItsValue(t *testing.T) {
	db, _ := testDatabase(t)
	ctx := context.Background()
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`DROP TABLE IF EXISTS global_settings CASCADE`)
	exec(`CREATE TABLE global_settings (key TEXT PRIMARY KEY, value TEXT)`)
	t.Cleanup(func() { exec(`DROP TABLE global_settings`) })
	exec(`INSERT INTO global_settings VALUES ('was', '3')`)
	for range 2 {
		renameSetting(ctx, db, "was", "is")
	}
	var key, value string
	if err := db.QueryRowContext(ctx, `SELECT key, value FROM global_settings`).Scan(&key, &value); err != nil {
		t.Fatal(err)
	}
	if key != "is" || value != "3" {
		t.Fatalf("%s = %s", key, value)
	}
	// A value already under the new key stays.
	exec(`INSERT INTO global_settings VALUES ('was', '5')`)
	renameSetting(ctx, db, "was", "is")
	if err := db.QueryRowContext(ctx, `SELECT value FROM global_settings WHERE key = 'is'`).Scan(&value); err != nil || value != "3" {
		t.Fatalf("%s, %v", value, err)
	}
}
