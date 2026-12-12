package soe

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/db"
)

//nolint:gocyclo // one scenario against Postgres, step by step
func TestQueryMergesStatesAndAlarms(t *testing.T) {
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("soe_test_%d", time.Now().UnixNano())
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
	conn, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	for _, q := range []string{
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, code TEXT, data_type TEXT)`,
		`CREATE TABLE alarm_events (id SERIAL, tag_id INT, alarm_type TEXT, severity TEXT, message TEXT,
			trigger_time TIMESTAMPTZ, clear_time TIMESTAMPTZ, ack_time TIMESTAMPTZ)`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'SE Nord'), (2, 'altra')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'AT'), (2, 'x')`,
		`INSERT INTO gateways (area_id, name, driver_type) VALUES (1, 'rtu', 'iec104'), (2, 'y', 'modbus')`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'CB1'), (1, 'CB2'), (2, 'foreign')`,
	} {
		if _, err = conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	db.MigrateShiftLogSOE(ctx, conn)
	if err = SetFlag(ctx, conn, 1, 1, true); err != nil {
		t.Fatal(err)
	}
	if err = SetFlag(ctx, conn, 1, 3, true); err != ErrNotFound {
		t.Fatalf("another organization's tag: %v", err)
	}
	base := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	ins := func(tag int, ts time.Time, src bool, rx time.Time, v string) {
		t.Helper()
		if _, ierr := conn.ExecContext(ctx, `INSERT INTO soe_events (org_id, tag_id, ts, ts_source, received_at, value) VALUES (1,$1,$2,$3,$4,$5)
			ON CONFLICT (tag_id, ts, value) DO NOTHING`, tag, ts, src, rx, v); ierr != nil {
			t.Fatal(ierr)
		}
	}
	ins(2, base.Add(1500*time.Microsecond), true, base.Add(80*time.Millisecond), "0")
	ins(1, base.Add(250*time.Microsecond), true, base.Add(90*time.Millisecond), "0")
	ins(1, base.Add(250*time.Microsecond), true, base.Add(95*time.Millisecond), "0") // the same change from another server
	if _, err = conn.ExecContext(ctx, `INSERT INTO alarm_events (tag_id, alarm_type, severity, message, trigger_time, ack_time)
		VALUES (1, 'digital', 'critical', 'CB1 aperto', $1, $2)`, base.Add(100*time.Millisecond), base.Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}
	list, err := Query(ctx, conn, 1, &Filter{From: base, To: base.Add(time.Minute), Alarms: true})
	if err != nil {
		t.Fatal(err)
	}
	Mark(list, time.Second)
	got := make([]string, len(list))
	for i, e := range list {
		got[i] = e.Tag + ":" + e.Kind + e.Transition
	}
	want := "CB1:state CB2:state CB1:alarmraise CB1:alarmack"
	if strings.Join(got, " ") != want {
		t.Fatalf("sequence %v, want %s", got, want)
	}
	if !list[0].FirstOut || list[1].FirstOut || list[2].FirstOut || !list[3].FirstOut || list[1].DeltaUs != 1250 {
		t.Fatalf("first-out: %+v", list)
	}
	if list, _ = Query(ctx, conn, 1, &Filter{From: base, To: base.Add(time.Minute)}); len(list) != 2 {
		t.Fatalf("without alarms: %d", len(list))
	}
	if list, _ = Query(ctx, conn, 2, &Filter{From: base, To: base.Add(time.Minute), Alarms: true}); len(list) != 0 {
		t.Fatalf("another organization reads %d events", len(list))
	}
	tags, err := Tags(ctx, conn, 1, true)
	if err != nil || len(tags) != 1 || !tags[0].SourceTime {
		t.Fatalf("flagged tags: %v %+v", err, tags)
	}
}
