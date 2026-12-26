package engineering

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

	edb "github.com/ralph/industrial-edge-middleware/internal/db"
)

// testDB makes, in a schema of its own on OPENEDGE_TEST_DSN, the core tables
// engineering writes, and its own.
func testDB(t *testing.T) *sql.DB {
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
	schema := fmt.Sprintf("eng_test_%d", time.Now().UnixNano())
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
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT, connection_config JSONB)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			code VARCHAR(500) NOT NULL, alias VARCHAR(100) NOT NULL, data_type VARCHAR(20) NOT NULL,
			historize BOOLEAN DEFAULT FALSE, historize_deadband FLOAT DEFAULT 0, sort_order FLOAT DEFAULT 0, json_path TEXT,
			scaling_enabled BOOLEAN NOT NULL DEFAULT false, scaling_raw_min DOUBLE PRECISION NOT NULL DEFAULT 0,
			scaling_raw_max DOUBLE PRECISION NOT NULL DEFAULT 100, scaling_eu_min DOUBLE PRECISION NOT NULL DEFAULT 0,
			scaling_eu_max DOUBLE PRECISION NOT NULL DEFAULT 100, scaling_clamp BOOLEAN NOT NULL DEFAULT true,
			eu_unit TEXT NOT NULL DEFAULT '', eu_decimals INT NOT NULL DEFAULT 2, invert BOOLEAN NOT NULL DEFAULT false, value_labels JSONB,
			historize_mode TEXT NOT NULL DEFAULT 'change', historize_min_interval_ms INT NOT NULL DEFAULT 0,
			historize_max_interval_s INT, trend_line TEXT NOT NULL DEFAULT 'auto')`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT NOT NULL, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
			area_id INT, line TEXT NOT NULL DEFAULT '', equipment_type TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ DEFAULT NOW(), updated_at TIMESTAMPTZ DEFAULT NOW(), UNIQUE (org_id, name))`,
		`CREATE TABLE asset_tags (asset_id INT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
			tag_id INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE, PRIMARY KEY (asset_id, tag_id))`,
		`CREATE TABLE alarm_definitions (id SERIAL PRIMARY KEY, tag_id INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			alarm_type VARCHAR(20) NOT NULL, threshold DOUBLE PRECISION, deadband DOUBLE PRECISION DEFAULT 0, delay_seconds INT DEFAULT 0,
			severity VARCHAR(20) DEFAULT 'warning', message TEXT, enabled BOOLEAN DEFAULT TRUE, created_at TIMESTAMPTZ DEFAULT NOW(),
			updated_at TIMESTAMPTZ DEFAULT NOW())`,
		`INSERT INTO organizations (name) VALUES ('Acme'), ('Rival')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'HQ'), (2, 'Other')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Piano 1'), (2, 'Elsewhere')`,
		`INSERT INTO gateways (area_id, name, driver_type, connection_config) VALUES
			(1, 'BMS', 'BACNET_IP', '{}'), (2, 'BMS', 'BACNET_IP', '{}')`,
	} {
		if _, err = db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	edb.MigrateEngineering(ctx, db)
	return db
}

func count(t *testing.T, db *sql.DB, q string, args ...interface{}) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

func plan(t *testing.T, db *sql.DB, tpl *Template, r *Range) *Plan {
	t.Helper()
	ctx := context.Background()
	in, probs := r.Instances()
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	snap, err := LoadSnapshot(ctx, db, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	d := Build(tpl, in, snap, Defaults{})
	if snap, err = LoadSnapshot(ctx, db, 1, d.Gateways()); err != nil {
		t.Fatal(err)
	}
	return MakePlan(d, snap)
}

func expectCounts(t *testing.T, db *sql.DB, want map[string]int) {
	t.Helper()
	for q, n := range want {
		if got := count(t, db, q); got != n {
			t.Errorf("%s = %d, want %d", q, got, n)
		}
	}
}

var ahuRange = &Range{From: 1, To: 20, Name: "AHU{n:02}", Gateway: "BMS",
	Vars: map[string]string{"device": "{n+1000}", "offset": "0", "hum": "3"}}

// applied makes twenty AHUs of four points each.
func applied(t *testing.T, db *sql.DB) *Template {
	t.Helper()
	tpl := ahuTemplate()
	res, err := Apply(context.Background(), db, 1, plan(t, db, tpl, ahuRange), "tester")
	if err != nil {
		t.Fatal(err)
	}
	if res.Created != 80 || res.Machines != 20 || res.Alarms != 20 {
		t.Errorf("result %+v", res)
	}
	return tpl
}

// Preview writes nothing, apply writes everything once, the same input
// again changes nothing.
func TestApplyIsIdempotentOnTheDatabase(t *testing.T) {
	db := testDB(t)
	p := plan(t, db, ahuTemplate(), ahuRange)
	if p.Blocking() || p.Summary.Create != 80 || p.Summary.MachinesCreate != 20 {
		t.Fatalf("preview %+v %v", p.Summary, p.Problems)
	}
	expectCounts(t, db, map[string]int{`SELECT count(*) FROM tags`: 0})
	tpl := applied(t, db)
	expectCounts(t, db, map[string]int{
		`SELECT count(*) FROM asset_tags`:                                                     80,
		`SELECT count(*) FROM tags WHERE value_labels->>'1' = 'On'`:                           20,
		`SELECT count(*) FROM eng_points WHERE role = 'supply_temp_sp' AND writable`:          20,
		`SELECT count(*) FROM assets WHERE equipment_type = 'ahu' AND area_id = 1`:            20,
		`SELECT count(*) FROM alarm_definitions WHERE alarm_type = 'high' AND threshold = 35`: 20,
	})
	again := plan(t, db, tpl, ahuRange)
	if s := again.Summary; s.Create+s.Update+s.MachinesCreate+s.MachinesUpdate+s.Alarms != 0 || s.Unchanged != 80 {
		t.Fatalf("second plan is not empty: %+v %+v", s, again.Points[0])
	}
	// Another organization's gateway is unknown to this one.
	r2 := &Range{From: 1, To: 1, Name: "X{n}", Gateway: "2", Vars: map[string]string{"device": "1", "offset": "0"}}
	if p2 := plan(t, db, tpl, r2); !p2.Blocking() {
		t.Error("a gateway of another organization was accepted")
	}
}

// Rename and retag, then delete one unit with its machine.
func TestBulkOperationsOnTheDatabase(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	applied(t, db)
	rp, err := PlanRename(ctx, db, 1, &Rename{Selector: Selector{Role: "supply_temp"}, Find: "_TSu", Replace: ".TSu",
		AddMarkers: []string{"critical"}})
	if err != nil || rp.Update != 20 || rp.Invalid != 0 {
		t.Fatalf("rename %+v %v", rp, err)
	}
	if err = ApplyRename(ctx, db, 1, rp, "tester"); err != nil {
		t.Fatal(err)
	}
	expectCounts(t, db, map[string]int{
		`SELECT count(*) FROM tags WHERE alias LIKE '%.TSu'`:               20,
		`SELECT count(*) FROM eng_points WHERE 'critical' = ANY(haystack)`: 20,
	})
	del := &Delete{Selector: Selector{Machine: "AHU07"}, Machines: true}
	dp, err := PlanDelete(ctx, db, 1, del)
	if err != nil || dp.Count != 4 || len(dp.Machines) != 1 {
		t.Fatalf("delete preview %+v %v", dp, err)
	}
	if err = ApplyDelete(ctx, db, 1, del, dp, "tester"); err == nil {
		t.Fatal("a delete without expect was applied")
	}
	four := 4
	del.Expect = &four
	if err = ApplyDelete(ctx, db, 1, del, dp, "tester"); err != nil {
		t.Fatal(err)
	}
	expectCounts(t, db, map[string]int{`SELECT count(*) FROM tags`: 76, `SELECT count(*) FROM assets`: 19})
	if _, err = PlanDelete(ctx, db, 1, &Delete{}); err == nil {
		t.Error("an empty selector selected")
	}
	if runs, rerr := ListRuns(ctx, db, 1, 10); rerr != nil || len(runs) != 3 {
		t.Errorf("runs %v %v", runs, rerr)
	}
	m, err := LoadMapping(ctx, db, 1)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := LoadInventory(ctx, db, 1, Scope{})
	if err != nil {
		t.Fatal(err)
	}
	if rows := inv.Rows(m); len(rows) != 1+19+76 {
		t.Errorf("%d Haystack rows", len(rows))
	}
}
