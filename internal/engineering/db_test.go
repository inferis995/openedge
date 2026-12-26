package engineering

import (
	"context"
	"database/sql"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
)

// testDB is the real schema with two organizations, a BACnet gateway each.
func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db := dbtest.Open(t)
	for _, q := range []string{
		`TRUNCATE organizations RESTART IDENTITY CASCADE`,
		`INSERT INTO organizations (name) VALUES ('Acme'), ('Rival')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'HQ'), (2, 'Other')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Piano 1'), (2, 'Elsewhere')`,
		`INSERT INTO gateways (area_id, name, driver_type, connection_config) VALUES
			(1, 'BMS', 'BACNET_IP', '{}'), (2, 'BMS', 'BACNET_IP', '{}')`,
	} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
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
	// The history of the tags says who made them.
	expectCounts(t, db, map[string]int{`SELECT count(*) FROM tag_revisions WHERE username = 'tester' AND source = 'engineering'`: 80})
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
