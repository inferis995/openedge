package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

// pptTestDB is a schema of its own on OPENEDGE_TEST_DSN with what the
// planned production time reads: maintenance windows, downtime and its
// reasons, the machines' tags, the shifts.
func pptTestDB(t *testing.T) *sql.DB {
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
	schema := fmt.Sprintf("ppt_test_%d", time.Now().UnixNano())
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
	db, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { _ = db.Close() })
	for _, q := range []string{
		`CREATE TABLE shifts (id SERIAL PRIMARY KEY, name TEXT, start_time TIME, end_time TIME, weekdays INT[], active BOOLEAN DEFAULT true, org_id INT)`,
		`CREATE TABLE maintenance_windows (id SERIAL PRIMARY KEY, title TEXT, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ, org_id INT)`,
		`CREATE TABLE downtime_reasons (id SERIAL PRIMARY KEY, category TEXT)`,
		`CREATE TABLE downtime_events (id SERIAL PRIMARY KEY, org_id INT, asset_id INT, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ, reason_id INT)`,
		`CREATE TABLE asset_tags (asset_id INT, tag_id INT)`,
		`CREATE TABLE organizations (id INT PRIMARY KEY, timezone TEXT)`,
		`INSERT INTO organizations VALUES (1, NULL)`,
		`INSERT INTO downtime_reasons (category) VALUES ('planned'), ('unplanned')`,
		`INSERT INTO asset_tags VALUES (1, 10)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

// A planned stop overlapping a maintenance window is left out of the
// planned time once: the union of the non-production stretches, not their
// sum. Adjacent and contained stretches, a changeover window (a setup loss,
// so planned time) and an unplanned stop (a loss) do not change that.
func TestPlannedTimeIsTheWindowLessTheUnionAgainstPostgres(t *testing.T) {
	db := pptTestDB(t)
	ctx := context.Background()
	base := time.Date(2026, 3, 3, 8, 0, 0, 0, time.Local) // a Tuesday
	at := func(min int) time.Time { return base.Add(time.Duration(min) * time.Minute) }
	exec := func(q string, args ...interface{}) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// Maintenance 08:10–08:30; planned stops 08:20–08:40 (overlaps it),
	// 08:40–08:45 (adjacent), 08:12–08:18 (inside the window); a changeover
	// window 08:00–08:05; an unplanned stop 08:50–08:55; another
	// organization's window 08:45–09:00.
	exec(`INSERT INTO maintenance_windows (title, start_at, end_at, org_id) VALUES
		('Lubrificazione', $1, $2, 1), ('Cambio stampo', $3, $4, 1), ('Altro', $5, $6, 2)`, at(10), at(30), at(0), at(5), at(45), at(60))
	exec(`INSERT INTO downtime_events (org_id, asset_id, start_at, end_at, reason_id) VALUES
		(1, 1, $1, $2, 1), (1, 1, $3, $4, 1), (1, 1, $5, $6, 1), (1, 1, $7, $8, 2)`,
		at(20), at(40), at(40), at(45), at(12), at(18), at(50), at(55))
	h := &OEEHandler{db: db}
	cfg := oeeConfig{OrgID: 1, WindowMin: 60, RespectMaintenance: true, ProducedTagID: 10}
	// Off: the union 08:10–08:45 = 35 min. The sum took out 20 + 20 + 5 +
	// 6 + 5 = 56.
	if got := h.computePPT(at(0), at(60), cfg); math.Abs(got-25) > 1e-9 {
		t.Fatalf("planned minutes %v, want 25", got)
	}
	// Shifts 06:00–08:50 on weekdays: 08:50–09:00 off shift too, and a
	// planned stop 08:48–08:52 overlapping it adds only 08:48–08:50.
	exec(`INSERT INTO shifts (name, start_time, end_time, weekdays, org_id) VALUES ('Mattina', '06:00', '08:50', '{1,2,3,4,5}', 1)`)
	exec(`INSERT INTO downtime_events (org_id, asset_id, start_at, end_at, reason_id) VALUES (1, 1, $1, $2, 1)`, at(48), at(52))
	cfg.RespectShifts = true
	if got := h.computePPT(at(0), at(60), cfg); math.Abs(got-13) > 1e-9 {
		t.Fatalf("with the shift: planned minutes %v, want 13 (60 - 35 - 2 - 10)", got)
	}
	// The shifts are read on the organization's clock: an hour ahead of the
	// server's, the window (08:00–09:00 here) is 09:00–10:00 there, all of
	// it after the shift's end.
	if _, off := base.Zone(); off == 0 {
		exec(`UPDATE organizations SET timezone = 'Etc/GMT-1' WHERE id = 1`)
		if got := h.computePPT(at(0), at(60), cfg); math.Abs(got) > 1e-9 {
			t.Fatalf("on the organization's clock: planned minutes %v, want 0", got)
		}
		exec(`UPDATE organizations SET timezone = NULL WHERE id = 1`)
	}
	// Without respecting maintenance only the shift counts.
	cfg.RespectMaintenance = false
	if got := h.computePPT(at(0), at(60), cfg); math.Abs(got-50) > 1e-9 {
		t.Fatalf("shifts only: planned minutes %v, want 50", got)
	}
}
