package configwatch

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("configwatch_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(context.Background(), `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id INT, name TEXT)`,
		`CREATE TABLE sites (id INT, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id INT, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id INT, area_id INT, name TEXT, driver_type TEXT, connection_config JSONB, scan_rate_ms INT, enabled BOOLEAN,
			zero_based BOOLEAN, last_seen_at TIMESTAMPTZ, health_status TEXT)`,
		`CREATE TABLE tags (id INT, gateway_id INT, code TEXT, alias TEXT, sort_order INT, created_at TIMESTAMPTZ)`,
		`CREATE TABLE alarm_definitions (id INT, tag_id INT, threshold FLOAT, updated_at TIMESTAMPTZ)`,
		`CREATE TABLE assets (id INT, name TEXT, line TEXT, area_id INT)`,
		`CREATE TABLE asset_tags (asset_id INT, tag_id INT)`,
		`CREATE TABLE global_settings (key TEXT, value TEXT)`,
		`INSERT INTO organizations VALUES (1, 'Acme')`, `INSERT INTO sites VALUES (1, 1, 'Plant')`, `INSERT INTO areas VALUES (1, 1, 'Hall')`,
		`INSERT INTO gateways VALUES (1, 1, 'gw1', 'S7', '{"host": "a"}', 1000, TRUE, FALSE), (2, 1, 'gw2', 'S7', '{}', 1000, TRUE, FALSE)`,
		`INSERT INTO tags VALUES (1, 1, 'DB1', 'temp', 1), (2, 2, 'DB1', 'other', 1)`,
		`INSERT INTO alarm_definitions VALUES (1, 1, 80)`, `INSERT INTO assets VALUES (1, 'press', 'L1', 1)`,
		`INSERT INTO global_settings VALUES ('publish_mode', 'dual'), ('something_else', 'x')`,
	} {
		if _, err := db.ExecContext(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

func TestAChangeIsNoticedWithoutTheMessage(t *testing.T) {
	db := testDB(t)
	w := New(db, 1)
	w.every = time.Hour // check is called here
	var reloads, settings atomic.Int32
	onMessage := w.Start(func(string, []byte) { reloads.Add(1) }, func() error { settings.Add(1); return nil })

	step := func(what, change string, wantReloads, wantSettings int32) {
		t.Helper()
		if change != "" {
			if _, err := db.ExecContext(context.Background(), change); err != nil {
				t.Fatalf("%s: %v", change, err)
			}
		}
		reloads.Store(0)
		settings.Store(0)
		w.check()
		w.check() // once per change
		if reloads.Load() != wantReloads || settings.Load() != wantSettings {
			t.Errorf("%s: %d reloads, %d settings: want %d and %d", what, reloads.Load(), settings.Load(), wantReloads, wantSettings)
		}
	}
	step("nothing changed", "", 0, 0)
	step("the gateway reported", `UPDATE gateways SET last_seen_at = NOW(), health_status = 'online'`, 0, 0)
	step("the tags were reordered", `UPDATE tags SET sort_order = 9`, 0, 0)
	step("another gateway's tag", `UPDATE tags SET alias = 'x' WHERE id = 2`, 0, 0)
	step("another setting", `UPDATE global_settings SET value = 'y' WHERE key = 'something_else'`, 0, 0)
	step("a new tag", `INSERT INTO tags VALUES (3, 1, 'DB2', 'pressure', 2)`, 1, 0)
	step("a tag less", `DELETE FROM tags WHERE id = 3`, 1, 0)
	step("a new alarm limit", `UPDATE alarm_definitions SET threshold = 70`, 1, 0)
	step("another address of the PLC", `UPDATE gateways SET connection_config = '{"host": "b"}' WHERE id = 1`, 1, 0)
	step("the tag given to a machine", `INSERT INTO asset_tags VALUES (1, 1)`, 1, 0)
	step("the site renamed", `UPDATE sites SET name = 'Plant 2'`, 1, 0)
	step("the publish mode", `UPDATE global_settings SET value = 'sparkplug' WHERE key = 'publish_mode'`, 0, 1)

	// Told by the message, the watch does not reload a second time.
	if _, err := db.ExecContext(context.Background(), `UPDATE tags SET alias = 'temperature' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	onMessage("sys/command/reload/1", nil)
	if reloads.Load() != 1 {
		t.Errorf("the message reloads: %d", reloads.Load())
	}
	step("after the message", "", 0, 0)

	// A message while the database does not answer: again when it does.
	if _, err := db.ExecContext(context.Background(), `ALTER TABLE tags RENAME TO tags_away`); err != nil {
		t.Fatal(err)
	}
	onMessage("sys/command/reload/1", nil)
	step("the database is away", "", 0, 0)
	step("the database is back", `ALTER TABLE tags_away RENAME TO tags`, 1, 0)
}
