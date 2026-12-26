package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func attendDB(t *testing.T) *sql.DB {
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
	schema := fmt.Sprintf("attend_test_%d", time.Now().UnixNano())
	if _, cerr := admin.ExecContext(ctx, `CREATE SCHEMA `+schema); cerr != nil {
		t.Fatal(cerr)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	d, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	for _, q := range []string{
		`CREATE TABLE sites (id INT, org_id INT)`, `CREATE TABLE areas (id INT, site_id INT)`, `CREATE TABLE gateways (id INT, area_id INT)`,
		`CREATE TABLE tags (id INT, gateway_id INT, alias TEXT, code TEXT)`, `CREATE TABLE alarm_definitions (id INT, threshold FLOAT8)`,
		`CREATE TABLE alarm_events (id INT, tag_id INT, definition_id INT, alarm_type TEXT, severity TEXT, message TEXT, value_at_trigger FLOAT8,
			status TEXT, trigger_time TIMESTAMPTZ, clear_time TIMESTAMPTZ, ack_time TIMESTAMPTZ, attended_at TIMESTAMPTZ)`,
		`INSERT INTO sites VALUES (1, 7)`, `INSERT INTO areas VALUES (1, 1)`, `INSERT INTO gateways VALUES (1, 1)`,
		`INSERT INTO tags VALUES (5, 1, 'oven', 'T5')`,
		`INSERT INTO alarm_events (id, tag_id, status, severity, trigger_time, clear_time, attended_at) VALUES
			(1, 5, 'ACTIVE', 'critical', NOW() - INTERVAL '5 minutes', NULL, NULL),
			(2, 5, 'ACTIVE', 'critical', NOW(), NULL, NULL),
			(3, 5, 'ACTIVE', 'critical', NOW() - INTERVAL '5 minutes', NULL, NOW()),
			(4, 5, 'CLEARED', 'critical', NOW() - INTERVAL '5 minutes', NOW(), NULL),
			(5, 5, 'ACTIVE', 'critical', NOW() - INTERVAL '3 days', NULL, NULL)`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return d
}

// Of an alarm the message's handler and the sweep only one notifies, and an
// event whose row is not in this database is notified all the same.
func TestAnAlarmIsAttendedOnce(t *testing.T) {
	d := attendDB(t)
	for _, c := range []struct {
		id   int
		want bool
	}{{2, true}, {2, false}, {3, false}, {999, true}, {999, true}, {0, true}} {
		if got := attendAlarm(d, c.id); got != c.want {
			t.Errorf("alarm %d: %v", c.id, got)
		}
	}
}

// The sweep takes the open alarms whose message never arrived: not one just
// raised, one already told, one that is over or one of days ago.
func TestMissedAlarmsAreHandledAsIfTheirMessageHadArrived(t *testing.T) {
	d := attendDB(t)
	var got []string
	handle := func(topic string, payload []byte, db *sql.DB) {
		var m struct {
			EventID int    `json:"event_id"`
			TagID   int    `json:"tag_id"`
			Status  string `json:"status"`
			Alias   string `json:"tag_alias"`
		}
		if err := json.Unmarshal(payload, &m); err != nil {
			t.Fatal(err)
		}
		if attendAlarm(db, m.EventID) {
			got = append(got, fmt.Sprintf("%s %d %d %s %s", topic, m.EventID, m.TagID, m.Status, m.Alias))
		}
	}
	for range 2 {
		if err := attendMissedAlarms(context.Background(), d, handle); err != nil {
			t.Fatal(err)
		}
	}
	if want := "sys/alarms/7 1 5 ACTIVE oven"; len(got) != 1 || got[0] != want {
		t.Errorf("handled %q, want %q once", got, want)
	}
}
