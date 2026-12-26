// Package historytest gives a test a small historian of its own: the tables
// the history is made of, in a schema that is dropped at the end, on
// PostgreSQL with or without TimescaleDB (OPENEDGE_TEST_DSN; the test is
// skipped without it).
package historytest

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq" // the driver

	appdb "github.com/ralph/industrial-edge-middleware/internal/db"
)

// DB is the database of one test.
type DB struct {
	*sql.DB
	T testing.TB
	// Timescale: there are rollups. Without them everything is read from the
	// readings.
	Timescale bool
}

// New makes one with two organizations (1 Acme, 2 Rival), each with a site,
// an area and a gateway of the same number, and the tags
//
//	1 level   REAL   %       org 1
//	2 lab     REAL   g/l     org 1
//	3 pump    BOOL           org 1
//	4 energy  DINT   kWh     org 1
//	5 recipe  STRING         org 1
//	6 level   REAL   %       org 2
func New(t testing.TB) *DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	schema := fmt.Sprintf("hist_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Again when it met a job of TimescaleDB that was using the tables.
		for range 50 {
			if _, bad := admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`); bad == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Errorf("schema %s was left behind", schema)
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := sql.Open("postgres", dsn+sep+"search_path="+schema+",public")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	d := &DB{DB: db, T: t}
	d.Exec(`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT, timezone TEXT)`)
	d.Exec(`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT, timezone TEXT)`)
	d.Exec(`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`)
	d.Exec(`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT NOT NULL DEFAULT 'S7', scan_rate_ms INT NOT NULL DEFAULT 1000, enabled BOOL NOT NULL DEFAULT true)`)
	d.Exec(`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, area_id INT, name TEXT, line TEXT, equipment_type TEXT, description TEXT)`)
	d.Exec(`CREATE TABLE asset_tags (asset_id INT, tag_id INT)`)
	d.Exec(`CREATE TABLE uns_topic_pins (tag_id INT, topic TEXT)`)
	d.Exec(`CREATE TABLE user_sites (user_id INT, site_id INT)`)
	d.Exec(`CREATE TABLE user_areas (user_id INT, area_id INT)`)
	d.Exec(`CREATE TABLE global_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, description TEXT)`)
	d.Exec(`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, code TEXT, alias TEXT, data_type TEXT, historize BOOL DEFAULT true, enabled BOOL NOT NULL DEFAULT true, scan_rate_ms INT, publish_deadband FLOAT8,
		historize_deadband FLOAT8 DEFAULT 0, eu_unit TEXT NOT NULL DEFAULT '', eu_decimals INT NOT NULL DEFAULT 2, value_labels JSONB,
		scaling_enabled BOOL NOT NULL DEFAULT false, scaling_eu_min FLOAT8 NOT NULL DEFAULT 0, scaling_eu_max FLOAT8 NOT NULL DEFAULT 100,
		scaling_raw_min FLOAT8 NOT NULL DEFAULT 0, scaling_raw_max FLOAT8 NOT NULL DEFAULT 100, scaling_clamp BOOL NOT NULL DEFAULT true,
		invert BOOL NOT NULL DEFAULT false, json_path TEXT, sort_order INT NOT NULL DEFAULT 0, created_at TIMESTAMPTZ NOT NULL DEFAULT now())`)
	d.Exec(`CREATE TABLE tag_history (id BIGSERIAL, time TIMESTAMPTZ NOT NULL, tag_id INT NOT NULL, value FLOAT8, source TEXT, PRIMARY KEY (time, id))`)
	d.Exec(`CREATE INDEX ON tag_history (tag_id, time DESC)`)
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'timescaledb')`).Scan(&d.Timescale); err != nil {
		t.Fatal(err)
	}
	if d.Timescale {
		d.Exec(`SELECT create_hypertable('tag_history', 'time', chunk_time_interval => INTERVAL '1 day')`)
	}
	appdb.MigrateHistory(ctx, db)
	d.Exec(`INSERT INTO organizations (name) VALUES ('Acme'), ('Rival')`)
	d.Exec(`INSERT INTO sites (org_id, name) VALUES (1, 'Plant'), (2, 'Plant')`)
	d.Exec(`INSERT INTO areas (site_id, name) VALUES (1, 'Line'), (2, 'Line')`)
	d.Exec(`INSERT INTO gateways (area_id, name) VALUES (1, 'PLC'), (2, 'PLC')`)
	d.Exec(`INSERT INTO tags (gateway_id, code, alias, data_type, eu_unit) VALUES (1, '1', 'level', 'REAL', '%'), (1, '2', 'lab', 'REAL', 'g/l'),
		(1, '3', 'pump', 'BOOL', ''), (1, '4', 'energy', 'DINT', 'kWh'), (1, '5', 'recipe', 'STRING', ''), (2, '6', 'level', 'REAL', '%')`)
	return d
}

// Exec runs a statement that must work.
func (d *DB) Exec(q string, args ...any) {
	d.T.Helper()
	if _, err := d.ExecContext(context.Background(), q, args...); err != nil {
		d.T.Fatalf("%s: %v", q, err)
	}
}

// Put stores a good reading.
func (d *DB) Put(tag int, at time.Time, v float64) {
	d.T.Helper()
	d.Exec(`INSERT INTO tag_history (time, tag_id, value, source) VALUES ($1, $2, $3, 'mqtt')`, at, tag, v)
}

// Bad stores the beginning of a period without usable values.
func (d *DB) Bad(tag int, at time.Time) {
	d.T.Helper()
	d.Exec(`INSERT INTO tag_history (time, tag_id, quality, source) VALUES ($1, $2, 2, 'offline')`, at, tag)
}

// Refresh brings the rollups up to date, as their policies do every few
// minutes.
func (d *DB) Refresh() {
	d.T.Helper()
	if !d.Timescale {
		return
	}
	for _, v := range []string{"tag_history_1m", "tag_history_1h", "tag_history_1d"} {
		var err error
		for range 50 { // again when its own policy is refreshing it
			if err = appdb.RefreshRollup(context.Background(), d.DB, v, time.Time{}, time.Time{}); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if err != nil {
			d.T.Fatalf("refreshing %s: %v", v, err)
		}
	}
}
