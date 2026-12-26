package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// alarmTestDB makes the tables an alarm event touches, in a schema of their
// own on OPENEDGE_TEST_DSN: one organization with a gateway and two tags.
func alarmTestDB(t *testing.T) *sql.DB {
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
	schema := fmt.Sprintf("core_alarm_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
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
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT NOT NULL)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT)`,
		`CREATE TABLE alarm_definitions (id SERIAL PRIMARY KEY, tag_id INT)`,
		`CREATE TABLE alarm_events (id SERIAL, tag_id INT, definition_id INT REFERENCES alarm_definitions(id), status TEXT, alarm_type TEXT,
			severity TEXT, message TEXT, value_at_trigger FLOAT8, trigger_time TIMESTAMPTZ, clear_time TIMESTAMPTZ)`,
		`INSERT INTO sites (org_id) VALUES (1), (2)`,
		`INSERT INTO areas (site_id) VALUES (1), (2)`,
		`INSERT INTO gateways (area_id) VALUES (1), (2)`,
		`INSERT INTO tags (gateway_id) VALUES (1), (1), (2)`,
		`INSERT INTO alarm_definitions (tag_id) VALUES (1)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

// A publisher without a database of its own: core-api writes its alarms, and
// must find them again when they clear, with a rule or without one.
func TestAlarmOfAnExternalPublisherClears(t *testing.T) {
	db := alarmTestDB(t)
	count := func(where string) (n int) {
		t.Helper()
		if err := db.QueryRowContext(context.Background(), `SELECT count(*) FROM alarm_events WHERE `+where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	send := func(tag, definition int, kind, status string) {
		handleAlarmEvent("sys/alarms/1/s/a/g/t", []byte(fmt.Sprintf(
			`{"tag_id":%d,"definition_id":%d,"status":%q,"alarm_type":%q,"severity":"high","message":"m","timestamp":%d}`,
			tag, definition, status, kind, time.Now().UnixMilli())), db)
	}
	send(1, 1, "HIGH", "ACTIVE")
	send(1, 0, "HIGH", "ACTIVE")
	send(1, 0, "LOW", "ACTIVE")
	send(2, 0, "HIGH", "ACTIVE")
	if n := count(`clear_time IS NULL`); n != 4 {
		t.Fatalf("%d alarms open after four events, want 4", n)
	}
	send(1, 0, "HIGH", "CLEARED")
	if n := count(`clear_time IS NOT NULL AND tag_id = 1 AND definition_id IS NULL AND alarm_type = 'HIGH' AND status = 'CLEARED'`); n != 1 {
		t.Error("the alarm without a rule did not clear")
	}
	if n := count(`clear_time IS NULL`); n != 3 {
		t.Errorf("%d alarms open after one cleared, want the other 3", n)
	}
	send(1, 1, "HIGH", "CLEARED")
	if n := count(`clear_time IS NULL AND definition_id = 1`); n != 0 {
		t.Error("the alarm of the rule did not clear")
	}
	if n := count(`clear_time IS NULL`); n != 2 {
		t.Errorf("%d alarms open, want 2", n)
	}
}
