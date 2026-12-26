package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// testSchema makes the tables the directory and the writer use, in a schema
// of their own, on OPENEDGE_TEST_DSN.
func testSchema(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("hist_test_%d", time.Now().UnixNano())
	if _, cerr := admin.ExecContext(context.Background(), `CREATE SCHEMA `+schema); cerr != nil {
		t.Fatal(cerr)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`)
		admin.Close()
	})
	sep := "?"
	if containsQ(dsn) {
		sep = "&"
	}
	db, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT DEFAULT 'MODBUS_TCP', scan_rate_ms INT DEFAULT 1000)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, eu_unit TEXT, data_type TEXT DEFAULT 'REAL', scan_rate_ms INT, publish_deadband FLOAT8,
			historize BOOL DEFAULT true, historize_deadband FLOAT8 DEFAULT 0, historize_mode TEXT DEFAULT 'change', historize_min_interval_ms INT DEFAULT 0,
			historize_max_interval_s INT, trend_line TEXT DEFAULT 'auto', value_labels JSONB,
			code TEXT DEFAULT '', scaling_enabled BOOL, scaling_eu_min FLOAT8, scaling_eu_max FLOAT8, eu_decimals INT)`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, area_id INT, name TEXT, line TEXT, equipment_type TEXT, description TEXT)`,
		`CREATE TABLE asset_tags (asset_id INT, tag_id INT)`,
		`CREATE TABLE uns_topic_pins (tag_id INT, topic TEXT)`,
		`CREATE TABLE tag_history (time TIMESTAMPTZ, tag_id INT, value FLOAT8, text_value TEXT, quality SMALLINT DEFAULT 0, source TEXT)`,
		`INSERT INTO organizations (name) VALUES ('Acme Spa')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'Plant 1')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Line A')`,
		`INSERT INTO gateways (area_id, name) VALUES (1, 'BMS 01')`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'Supply Temp'), (1, 'pump_on')`,
	} {
		if _, err := db.ExecContext(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

func containsQ(s string) bool {
	for _, c := range s {
		if c == '?' {
			return true
		}
	}
	return false
}

// A Sparkplug metric names its tag by alias under its node; the directory
// finds it, and finds a tag created after its load. (Values on the Unified
// Namespace are found by internal/uns.Directory.)
func TestTagDirectory(t *testing.T) {
	db := testSchema(t)
	d := newTagDirectory(db)
	d.missRetry = 0
	info, err := d.byNode("PUMP_ON", "acme-spa-plant-1", "line-a-bms-01")
	if err != nil || info.ID != 2 || info.OrganizationID != 1 {
		t.Fatalf("by node %+v %v", info, err)
	}
	if _, perr := d.byNode("nope", "acme-spa-plant-1", "line-a-bms-01"); perr == nil {
		t.Error("an unknown alias found")
	}
	if _, ierr := db.ExecContext(context.Background(), `INSERT INTO tags (gateway_id, alias) VALUES (1, 'New Tag')`); ierr != nil {
		t.Fatal(ierr)
	}
	if info, err = d.byNode("new tag", "acme-spa-plant-1", "line-a-bms-01"); err != nil || info.ID != 3 {
		t.Errorf("a tag created after the load %+v %v", info, err)
	}
	if _, err := d.byNode("PUMP_ON", "other-plant-1", "line-a-bms-01"); err == nil {
		t.Error("another organization's node found the tag")
	}
}

// An OpenEdge edge node's metric names its tag by id (its alias), under the
// gateway of the edge node, in the organization of the group: another
// organization naming the same gateway and tag finds nothing.
func TestTagDirectoryByGateway(t *testing.T) {
	db := testSchema(t)
	d := newTagDirectory(db)
	d.missRetry = 0
	if info, err := d.byGateway(1, 1, 2); err != nil || info.ID != 2 || info.OrganizationID != 1 {
		t.Fatalf("by gateway %+v %v", info, err)
	}
	if _, err := d.byGateway(2, 1, 2); err == nil {
		t.Error("another organization's group found the tag")
	}
	if _, err := d.byGateway(1, 1, 99); err == nil {
		t.Error("an unknown tag id found")
	}
}

// Rows go in by batch; each caller hears its row is committed.
func TestHistoryWriter(t *testing.T) {
	db := testSchema(t)
	w := newHistoryWriter(db)
	w.maxBatch, w.maxDelay = 100, 20*time.Millisecond
	w.start()
	var saved int64
	now := time.Now()
	for i := 0; i < 250; i++ {
		r := historyRow{at: now.Add(time.Duration(i) * time.Millisecond), tagID: 1, source: "mqtt",
			value: sql.NullFloat64{Float64: float64(i), Valid: true}, done: func(err error) {
				if err == nil {
					atomic.AddInt64(&saved, 1)
				}
			}}
		if i == 7 {
			r.value, r.source = sql.NullFloat64{}, "offline"
		}
		w.add(&r)
	}
	w.close()
	var n, nulls int
	_ = db.QueryRowContext(context.Background(), `SELECT count(*), count(*) FILTER (WHERE value IS NULL AND source = 'offline') FROM tag_history`).Scan(&n, &nulls)
	if n != 250 || nulls != 1 || atomic.LoadInt64(&saved) != 250 {
		t.Errorf("rows %d, gaps %d, saved %d", n, nulls, saved)
	}
}

// A batch with one row the database refuses (a tag deleted on the way)
// keeps the others.
func TestHistoryWriterBadRow(t *testing.T) {
	db := testSchema(t)
	if _, err := db.ExecContext(context.Background(), `ALTER TABLE tag_history ADD CONSTRAINT fk FOREIGN KEY (tag_id) REFERENCES tags(id)`); err != nil {
		t.Fatal(err)
	}
	w := newHistoryWriter(db)
	w.maxBatch, w.maxDelay = 1000, 20*time.Millisecond
	w.start()
	var saved, failed int64
	now := time.Now()
	for i := 0; i < 100; i++ {
		tag := 1
		if i == 42 {
			tag = 999 // no such tag
		}
		w.add(&historyRow{at: now.Add(time.Duration(i) * time.Millisecond), tagID: tag, source: "mqtt",
			value: sql.NullFloat64{Float64: 1, Valid: true}, done: func(err error) {
				if err == nil {
					atomic.AddInt64(&saved, 1)
				} else {
					atomic.AddInt64(&failed, 1)
				}
			}})
	}
	w.close()
	var n int
	_ = db.QueryRowContext(context.Background(), `SELECT count(*) FROM tag_history`).Scan(&n)
	if n != 99 || saved != 99 || failed != 1 {
		t.Errorf("stored %d, saved %d, failed %d", n, saved, failed)
	}
}

// The one value left of a batch, once those of deleted tags are out, is
// refused for a reason of its own.
func TestHistoryWriterTwoReasonsToRefuse(t *testing.T) {
	db := testSchema(t)
	for _, q := range []string{
		`ALTER TABLE tag_history ADD CONSTRAINT fk FOREIGN KEY (tag_id) REFERENCES tags(id)`,
		`CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'not this one'; END $$`,
		`CREATE TRIGGER refuse AFTER INSERT ON tag_history FOR EACH ROW WHEN (NEW.value > 1000) EXECUTE FUNCTION refuse()`,
	} {
		if _, err := db.ExecContext(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	w := newHistoryWriter(db)
	w.maxDelay = 50 * time.Millisecond
	w.start()
	var failed atomic.Int64
	refusal := func(err error) {
		if err != nil {
			failed.Add(1)
		}
	}
	w.add(&historyRow{at: time.Now(), tagID: 999, source: "mqtt", value: sql.NullFloat64{Float64: 1, Valid: true}, done: refusal})
	w.add(&historyRow{at: time.Now(), tagID: 1, source: "mqtt", value: sql.NullFloat64{Float64: 5000, Valid: true}, done: refusal})
	w.close()
	if n := failed.Load(); n != 2 || w.health.rejected.Load() != 2 {
		t.Errorf("%d values refused of 2, %d counted", n, w.health.rejected.Load())
	}
}
