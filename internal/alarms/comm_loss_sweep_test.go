package alarms

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// commLossDB is a schema of its own in a real Postgres (OPENEDGE_TEST_DSN).
func commLossDB(ctx context.Context, t *testing.T, stmts ...string) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}

	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("comm_loss_test_%d", time.Now().UnixNano())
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
	for _, q := range stmts {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

func TestCommLossSweep(t *testing.T) {
	ctx := context.Background()
	// Rule = tag. 1: silent for 2 h. 2: the same, rule switched off. 3: not
	// in the history (historize off), heard just now. 4: steady value stored
	// 20 s ago, delay 5 s. 5: heard an hour ago, history of two hours ago,
	// delay 90 minutes. 6: no value ever, only a bad one, made a day ago. 7:
	// rule switched off with its alarm open, data back. 8: silent for 2 h,
	// delay 90 minutes. 1 also has what was held when its gateway came back,
	// which is no reading. 9: silent for 2 h, switched off. 10: the same, its
	// gateway switched off. 11: silent for 2 h, with a value a person forced.
	db := commLossDB(ctx, t,
		`CREATE TABLE sites (id INT, org_id INT)`, `CREATE TABLE areas (id INT, site_id INT)`, `CREATE TABLE gateways (id INT, area_id INT, enabled BOOL DEFAULT true)`,
		`CREATE TABLE tags (id INT, gateway_id INT, alias TEXT, code TEXT, created_at TIMESTAMPTZ, enabled BOOL DEFAULT true)`,
		`CREATE TABLE alarm_definitions (id INT, tag_id INT, alarm_type TEXT, severity TEXT, message TEXT, delay_seconds INT, enabled BOOLEAN)`,
		`CREATE TABLE tag_history (time TIMESTAMPTZ, tag_id INT, value FLOAT8, quality INT, source TEXT)`,
		`CREATE TABLE alarm_events (id SERIAL, tag_id INT, definition_id INT, status TEXT, alarm_type TEXT, severity TEXT, message TEXT,
			value_at_trigger FLOAT8, trigger_time TIMESTAMPTZ, clear_time TIMESTAMPTZ)`,
		`INSERT INTO sites VALUES (1, 7)`, `INSERT INTO areas VALUES (1, 1)`, `INSERT INTO gateways VALUES (1, 1, true), (2, 1, false)`,
		`INSERT INTO tags SELECT i, 1, 'T' || i, '', NOW() - INTERVAL '1 day' FROM generate_series(1, 11) i`,
		`UPDATE tags SET enabled = id <> 9, gateway_id = CASE id WHEN 10 THEN 2 ELSE 1 END`,
		`INSERT INTO alarm_definitions SELECT i, i, 'comm_loss', 'high', '', 300, true FROM generate_series(1, 11) i`,
		`UPDATE alarm_definitions SET enabled = false WHERE id IN (2, 7)`,
		`UPDATE alarm_definitions SET delay_seconds = 5 WHERE id = 4`, `UPDATE alarm_definitions SET delay_seconds = 5400 WHERE id IN (5, 8)`,
		`INSERT INTO tag_history VALUES (NOW() - INTERVAL '2 hours', 1, 1), (NOW() - INTERVAL '2 hours', 2, 1),
			(NOW() - INTERVAL '20 seconds', 4, 1), (NOW() - INTERVAL '2 hours', 5, 1), (NOW(), 6, NULL), (NOW(), 7, 1),
			(NOW() - INTERVAL '2 hours', 8, 1), (NOW() - INTERVAL '2 hours', 9, 1), (NOW() - INTERVAL '2 hours', 10, 1), (NOW() - INTERVAL '2 hours', 11, 1)`,
		`INSERT INTO tag_history VALUES (NOW(), 1, 1, 0, 'held'), (NOW(), 11, 42, 0, 'manual'), (NOW(), 6, 1, 1, 'mqtt')`,
		`INSERT INTO alarm_events (tag_id, definition_id, status, alarm_type, trigger_time) VALUES (7, 7, 'ACKNOWLEDGED', 'comm_loss', NOW())`)
	now := time.Now().UTC()
	heard := map[int]time.Time{3: now, 5: now.Add(-time.Hour)}
	listening := time.Time{}
	var cleared []ClearedEvent
	s := &CommLossSweep{DB: db,
		Heard:     func(id int) (time.Time, bool) { at, ok := heard[id]; return at, ok },
		Listening: func() time.Time { return listening },
		Cleared:   func(ev ClearedEvent) { cleared = append(cleared, ev) }}
	open := func() string {
		t.Helper()
		if err := s.sweep(ctx, now); err != nil {
			t.Fatal(err)
		}
		var ids sql.NullString
		if err := db.QueryRowContext(ctx, `SELECT string_agg(definition_id::text, ',' ORDER BY definition_id) FROM alarm_events WHERE clear_time IS NULL`).Scan(&ids); err != nil {
			t.Fatal(err)
		}
		return ids.String
	}

	if got := open(); got != "7" {
		t.Errorf("with the broker away nobody lost its device: open %s", got)
	}
	listening = now.Add(-time.Minute)
	if got := open(); got != "" || len(cleared) != 1 || cleared[0].OrgID != 7 || cleared[0].TagAlias != "T7" {
		t.Errorf("a minute after the broker came back: open %q, closed %+v", got, cleared)
	}
	listening = now.Add(-time.Hour)
	if got := open(); got != "1,6,11" {
		t.Errorf("open %s, want 1, 6 and 11: nobody listened to 8 for as long as its delay", got)
	}
	if got := open(); got != "1,6,11" {
		t.Errorf("a second round: open %s", got)
	}
	var rows int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM alarm_events`).Scan(&rows)
	if rows != 4 {
		t.Errorf("%d events, not 4", rows)
	}
	heard[1] = now
	cleared = nil
	if got := open(); got != "6,11" || len(cleared) != 1 || cleared[0].DefinitionID != 1 || cleared[0].ID == 0 {
		t.Errorf("data again: open %s, closed %+v", got, cleared)
	}
	listening = now.Add(-90 * time.Minute)
	if got := open(); got != "6,8,11" {
		t.Errorf("open %s, want 6, 8 and 11", got)
	}
}
