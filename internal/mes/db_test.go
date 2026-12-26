package mes

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// testStore makes, in a schema of its own on OPENEDGE_TEST_DSN, the plant
// tables the MES joins to, then runs the MES migration (twice: it must be
// idempotent). Organization 1 has machines 1 and 2 and tags 1–4; 2 has
// machine 3 and tag 5.
func testStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	must(t, err)
	schema := fmt.Sprintf("mes_test_%d", time.Now().UnixNano())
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
	conn, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	must(t, err)
	conn.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = conn.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE organization_modules (org_id INT, module_key TEXT, enabled BOOLEAN)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, eu_unit TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE tag_history (time TIMESTAMPTZ NOT NULL, tag_id INT, value FLOAT8)`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, name TEXT, equipment_type TEXT)`,
		`CREATE TABLE asset_tags (asset_id INT, tag_id INT)`,
		`CREATE TABLE shifts (id SERIAL PRIMARY KEY, org_id INT, name TEXT, start_time TIME, end_time TIME, weekdays INT[], active BOOLEAN)`,
		`CREATE TABLE oee_profiles (id SERIAL PRIMARY KEY, org_id INT, enabled BOOLEAN, run_time_tag_id INT, produced_tag_id INT, good_tag_id INT,
			respect_maintenance BOOLEAN DEFAULT true)`,
		`CREATE TABLE maintenance_windows (id SERIAL PRIMARY KEY, org_id INT, title TEXT, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ)`,
		`CREATE TABLE oee_loss_categories (id SERIAL PRIMARY KEY, code TEXT UNIQUE, loss_pillar TEXT, display_label TEXT, color TEXT)`,
		`CREATE TABLE oee_loss_events (id BIGSERIAL PRIMARY KEY, profile_id INT, category_id INT, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ,
			duration_min FLOAT8, source TEXT NOT NULL CHECK (source IN ('alarm','maintenance','no_run_tag')), source_ref BIGINT, notes TEXT,
			UNIQUE (profile_id, source, source_ref))`,
		`INSERT INTO oee_loss_categories (code, loss_pillar) VALUES ('breakdown','availability'), ('setup','availability')`,
		`INSERT INTO organizations (name) VALUES ('Acme'), ('Rival')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'Plant'), (2, 'Plant')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Line'), (2, 'Line')`,
		`INSERT INTO gateways (area_id, name, driver_type) VALUES (1, 'PLC', 'MODBUS_TCP'), (2, 'PLC', 'S7')`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'pezzi'), (1, 'scarti'), (1, 'marcia'), (1, 'diametro'), (2, 'rival')`,
		`INSERT INTO assets (org_id, name) VALUES (1, 'Pressa 1'), (1, 'Pressa 2'), (2, 'Rival press')`,
		`INSERT INTO asset_tags VALUES (1, 1), (1, 2), (1, 3), (1, 4), (3, 5)`,
		`INSERT INTO oee_profiles (org_id, enabled, produced_tag_id) VALUES (1, true, 1)`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	historytest.Extend(t, conn)
	db.MigrateMES(ctx, conn)
	db.MigrateMES(ctx, conn)
	db.MigrateCustomFields(ctx, conn)
	return &Store{DB: conn}, conn
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func strp(s string) *string     { return &s }
func intp(i int) *int           { return &i }
func floatp(f float64) *float64 { return &f }

// An order's life with its counters: a counter reset in the middle, pieces
// counted while paused left out, a manual scrap entry, one active order per
// machine, and another organization unable to see it.
func TestOrderLifecycleAndCounters(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	var changes []string
	st.Hooks.OrderChanged = func(org int, o *Order, ev, prev string) { changes = append(changes, ev+":"+o.Status) }
	o, err := st.CreateOrder(ctx, 1, &OrderInput{Code: strp("OP-1"), Item: strp("ART"), Quantity: floatp(100), AssetID: intp(1),
		TotalTagID: intp(1), ScrapTagID: intp(2), IdealCycleS: floatp(2)}, "tester", "", 0, "")
	must(t, err)
	if _, err = st.CreateOrder(ctx, 1, &OrderInput{Code: strp("OP-1")}, "tester", "", 0, ""); !IsValidation(err) {
		t.Fatalf("duplicate code: %v", err)
	}
	if _, err = st.CreateOrder(ctx, 1, &OrderInput{Code: strp("X"), AssetID: intp(3)}, "tester", "", 0, ""); !IsValidation(err) {
		t.Fatalf("another organization's machine: %v", err)
	}
	if _, err = st.ApplyAction(ctx, 1, o.ID, ActionPause, "op", ""); !IsValidation(err) {
		t.Fatalf("pause a planned order: %v", err)
	}
	_, err = st.ApplyAction(ctx, 1, o.ID, ActionStart, "op", "")
	must(t, err)
	feed := func(tag int, role string, v float64) {
		t.Helper()
		_, err = st.ApplyCounter(ctx, CounterReading{OrderID: o.ID, Role: role, TagID: tag, Value: v})
		must(t, err)
	}
	// total: 1000 → 1030, reset to 0, → 20; scrap 5 → 8.
	for _, v := range []float64{1000, 1010, 1030, 0, 20} {
		feed(1, "total", v)
	}
	feed(2, "scrap", 5)
	feed(2, "scrap", 8)
	o2, _ := st.GetOrder(ctx, 1, o.ID)
	if o2.Good+o2.Scrap != 50 || o2.Scrap != 3 || o2.Good != 47 {
		t.Fatalf("after reset: good %v scrap %v", o2.Good, o2.Scrap)
	}
	_, err = st.ApplyAction(ctx, 1, o.ID, ActionPause, "op", "cambio bobina")
	must(t, err)
	feed(1, "total", 60) // while paused: not the order's
	_, err = st.ApplyAction(ctx, 1, o.ID, ActionResume, "op", "")
	must(t, err)
	feed(1, "total", 70) // first reading after the resume: the new start
	feed(1, "total", 80)
	_, err = st.AddQuantity(ctx, 1, o.ID, 0, 2, "scarto a mano", "op")
	must(t, err)
	o2, _ = st.GetOrder(ctx, 1, o.ID)
	if o2.Good != 57 || o2.Scrap != 5 {
		t.Fatalf("after resume: good %v scrap %v", o2.Good, o2.Scrap)
	}
	// A second order on the same machine cannot start.
	other, _ := st.CreateOrder(ctx, 1, &OrderInput{Code: strp("OP-2"), AssetID: intp(1)}, "tester", "", 0, "")
	var conflict *ConflictError
	if _, err = st.ApplyAction(ctx, 1, other.ID, ActionStart, "op", ""); err == nil || !asConflict(err, &conflict) {
		t.Fatalf("second active order: %v", err)
	}
	checkOtherOrg(ctx, t, st, o.ID)
	for _, a := range []string{ActionComplete, ActionClose} {
		_, err = st.ApplyAction(ctx, 1, o.ID, a, "op", "")
		must(t, err)
	}
	sum, err := st.Summary(ctx, 1, o.ID)
	must(t, err)
	if sum.Order.Status != StatusClosed || len(sum.Events) < 6 || sum.OEE.Quality == nil {
		t.Fatalf("summary %+v", sum)
	}
	checkBatchOEE(ctx, t, st, sum)
	if want := "start:running,quantity:running,pause:paused,resume:running,quantity:running,complete:completed,close:closed"; !strings.HasPrefix(strings.Join(changes, ","), "start:running") || !strings.Contains(strings.Join(changes, ","), "close:closed") {
		t.Errorf("hooks %v, want like %s", changes, want)
	}
	if err := st.DeleteOrder(ctx, 1, o.ID); !IsValidation(err) {
		t.Fatalf("deleting a closed order: %v", err)
	}
}

// checkBatchOEE: the OEE of an order computed with others (a report's)
// is the one its summary shows.
func checkBatchOEE(ctx context.Context, t *testing.T, st *Store, sum *OrderSummary) {
	t.Helper()
	got, err := st.OrdersOEE(ctx, sum.Order.OrgID, []Order{*sum.Order})
	must(t, err)
	a, _ := json.Marshal(got[sum.Order.ID])
	b, _ := json.Marshal(sum.OEE)
	if !bytes.Equal(a, b) {
		t.Fatalf("OEE with others %s, in the summary %s", a, b)
	}
}

// checkOtherOrg: another organization neither reads nor moves the order.
func checkOtherOrg(ctx context.Context, t *testing.T, st *Store, id int64) {
	t.Helper()
	if _, err := st.GetOrder(ctx, 2, id); err != ErrNotFound {
		t.Fatalf("another organization reads the order: %v", err)
	}
	if _, err := st.ApplyAction(ctx, 2, id, ActionComplete, "x", ""); err != ErrNotFound {
		t.Fatalf("another organization completes it: %v", err)
	}
}

func asConflict(err error, target **ConflictError) bool {
	c, ok := err.(*ConflictError)
	if ok {
		*target = c
	}
	return ok
}

// Stops recorded, justified, analyzed; the loss tree fed; isolation.
func TestDowntimeStore(t *testing.T) {
	st, conn := testStore(t)
	ctx := context.Background()
	base := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	_, err := st.SeedReasons(ctx, 1)
	must(t, err)
	reasons, _ := st.ListReasons(ctx, 1)
	byCode := map[string]int{}
	for _, r := range reasons {
		byCode[r.Code] = r.ID
	}
	if byCode["BRK.MEC"] == 0 || byCode["SET"] == 0 {
		t.Fatalf("seed %v", byCode)
	}
	id1, err := st.OpenStop(ctx, 1, 1, base, "stopped")
	must(t, err)
	if again, _ := st.OpenStop(ctx, 1, 1, base.Add(time.Second), "stopped"); again != id1 {
		t.Fatalf("a second open stop on the machine: %d", again)
	}
	err = st.CloseStop(ctx, 1, base.Add(10*time.Minute))
	must(t, err)
	id2, _ := st.OpenStop(ctx, 1, 1, base.Add(20*time.Minute), "setup")
	_ = st.CloseStop(ctx, 1, base.Add(25*time.Minute))
	id3, _ := st.OpenStop(ctx, 1, 1, base.Add(40*time.Minute), "stopped")
	_ = st.CloseStop(ctx, 1, base.Add(42*time.Minute))
	_, err = st.Justify(ctx, 1, id1, byCode["BRK.MEC"], "cuscinetto", "op")
	must(t, err)
	_, err = st.Justify(ctx, 1, id2, byCode["SET"], "", "op")
	must(t, err)
	if _, err = st.Justify(ctx, 2, id3, 0, "", "rival"); err != ErrNotFound {
		t.Fatalf("another organization justifies: %v", err)
	}
	p, err := st.DowntimePareto(ctx, 1, &ParetoQuery{From: base.Add(-time.Hour), To: base.Add(time.Hour)})
	must(t, err)
	if p.Stops != 3 || p.UnjustifiedStops != 1 || p.Bars[0].Label != "Guasto meccanico" || p.Bars[0].Seconds != 600 {
		t.Fatalf("pareto %+v", p)
	}
	r, _ := st.MachineReliability(ctx, 1, &ParetoQuery{AssetID: 1, From: base.Add(-time.Hour), To: base.Add(time.Hour)}, 7200)
	if r.Failures != 2 || r.MTTRSeconds != 360 {
		t.Fatalf("reliability %+v", r)
	}
	// A maintenance window over the second half of the breakdown: that half
	// is not planned time, so it is not a loss either. A changeover window
	// over the unjustified stop is planned time: the stop stays whole.
	_, err = conn.ExecContext(ctx, `INSERT INTO maintenance_windows (org_id, title, start_at, end_at) VALUES
		(1, 'Lubrificazione', $1, $2), (1, 'Cambio formato', $3, $4)`, base.Add(5*time.Minute), base.Add(15*time.Minute),
		base.Add(40*time.Minute), base.Add(50*time.Minute))
	must(t, err)
	err = st.PopulateDowntimeLosses(ctx, time.Now())
	must(t, err)
	var n int
	_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM oee_loss_events WHERE source = 'downtime'`).Scan(&n)
	if n != 3 {
		t.Fatalf("loss events %d, want 3 (breakdown, setup, unjustified)", n)
	}
	var brk, unj float64
	_ = conn.QueryRowContext(ctx, `SELECT duration_min FROM oee_loss_events WHERE source = 'downtime' AND source_ref = $1`, id1).Scan(&brk)
	_ = conn.QueryRowContext(ctx, `SELECT duration_min FROM oee_loss_events WHERE source = 'downtime' AND source_ref = $1`, id3).Scan(&unj)
	if brk != 5 || unj != 2 {
		t.Fatalf("loss minutes: breakdown %v (want 5: half in maintenance), unjustified %v (want 2)", brk, unj)
	}
	other, _ := st.ListDowntime(ctx, 2, &DowntimeFilter{})
	if len(other) != 0 {
		t.Fatalf("another organization lists %d stops", len(other))
	}
}

// A violation raises the alarm through the hook, a subgroup in control
// clears it.
func TestSPCAlarm(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	var opened, cleared int
	st.Hooks.SPCAlarm = func(ctx context.Context, org, tag int, open bool, ev int, sev, msg string, v float64, at time.Time) (int, error) {
		if org != 1 || tag != 4 {
			t.Errorf("alarm for org %d tag %d", org, tag)
		}
		if open {
			opened++
			return 99, nil
		}
		cleared++
		return ev, nil
	}
	c, err := st.SaveCharacteristic(ctx, 1, 0, &Characteristic{Name: "Diametro", Chart: "xbar_r", SubgroupSize: 3, TagID: intp(4),
		LSL: floatp(9), USL: floatp(11), Enabled: true})
	must(t, err)
	if _, err = st.SaveCharacteristic(ctx, 2, 0, &Characteristic{Name: "X", Chart: "imr", TagID: intp(4)}); !IsValidation(err) {
		t.Fatalf("another organization's tag: %v", err)
	}
	t0 := time.Now().Add(-time.Hour)
	for i := 0; i < 20; i++ {
		at := t0.Add(time.Duration(i) * time.Minute)
		d := float64(i%3) * 0.05
		_, err = st.AddSample(ctx, 1, c.ID, &SampleInput{Values: []float64{10 + d, 10.1 - d, 9.95 + d}, TakenAt: &at}, "manual", "op")
		must(t, err)
	}
	if _, err = st.AddSample(ctx, 1, c.ID, &SampleInput{Values: []float64{10}}, "manual", "op"); !IsValidation(err) {
		t.Fatal("a short subgroup accepted")
	}
	_, err = st.SetBaseline(ctx, 1, c.ID, t0.Add(-time.Minute), t0.Add(30*time.Minute))
	must(t, err)
	res, err := st.AddSample(ctx, 1, c.ID, &SampleInput{Values: []float64{12, 12.1, 11.9}}, "manual", "op")
	must(t, err)
	if len(res.Violations) == 0 || res.Violations[0] != 1 || opened != 1 || res.AlarmID == nil || *res.AlarmID != 99 {
		t.Fatalf("violation %+v opened %d", res, opened)
	}
	_, err = st.AddSample(ctx, 1, c.ID, &SampleInput{Values: []float64{10.02, 10.03, 9.99}}, "manual", "op")
	must(t, err)
	if cleared != 1 {
		t.Fatalf("cleared %d", cleared)
	}
	ch, err := st.Chart(ctx, 1, c.ID, time.Time{}, time.Time{}, 100)
	if err != nil || ch.Capability == nil || ch.Capability.Cpk == nil || len(ch.Points) != 22 {
		t.Fatalf("chart %+v %v", ch, err)
	}
	if _, err := st.Chart(ctx, 2, c.ID, time.Time{}, time.Time{}, 100); err != ErrNotFound {
		t.Fatalf("another organization reads the chart: %v", err)
	}
}

// Raw lots into an order, the order's lot, forward and backward.
func TestTraceStore(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	o, _ := st.CreateOrder(ctx, 1, &OrderInput{Code: strp("OP-T"), AssetID: intp(1)}, "t", "", 0, "")
	for _, l := range []LinkInput{{Kind: LinkConsumed, LotCode: "RAW-1", CreateLot: true, Item: "acciaio", Quantity: 10},
		{Kind: LinkConsumed, LotCode: "RAW-2", CreateLot: true, Item: "vernice", Quantity: 1}, {Kind: LinkProduced, LotCode: "FIN-1", Quantity: 100}} {
		l := l
		l.OrderID = o.ID
		_, err := st.AddLink(ctx, 1, &l, "op")
		must(t, err)
	}
	raw, _ := st.LotByCode(ctx, 1, "RAW-1")
	fin, _ := st.LotByCode(ctx, 1, "FIN-1")
	fw, err := st.TraceLot(ctx, 1, raw.ID, Forward, 0, true)
	must(t, err)
	if len(fw.Nodes) != 3 || fw.Nodes[2].Type != "order" || fin.Kind != "finished" {
		t.Fatalf("forward %+v", fw.Nodes)
	}
	bw, _ := st.TraceLot(ctx, 1, fin.ID, Backward, 0, false)
	if len(bw.Nodes) != 4 || bw.Truncated {
		t.Fatalf("backward %+v", bw.Nodes)
	}
	// One link deep: the order, and more beyond it.
	short, err := st.TraceLot(ctx, 1, raw.ID, Forward, 1, false)
	must(t, err)
	if len(short.Nodes) != 2 || !short.Truncated {
		t.Fatalf("one link deep: truncated %v, %+v", short.Truncated, short.Nodes)
	}
	if fw.Truncated {
		t.Fatal("the whole forward trace says it was cut")
	}
	if _, err := st.TraceLot(ctx, 2, fin.ID, Backward, 0, false); err != ErrNotFound {
		t.Fatalf("another organization traces: %v", err)
	}
	if _, err := st.AddLink(ctx, 2, &LinkInput{Kind: LinkConsumed, OrderID: o.ID, LotCode: "X"}, "r"); !IsValidation(err) {
		t.Fatalf("another organization links to our order: %v", err)
	}
}

// CSV in twice (the second time skipped), the order closed, the
// confirmation out once.
func TestERPCSVRoundTrip(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	c, err := st.SaveConnector(ctx, 1, 0, &Connector{Name: "Gestionale", Kind: "csv", Enabled: true})
	must(t, err)
	csvIn := "code;item;quantity;machine;planned_start\nOP-100;ART-1;50;Pressa 1;2026-12-07 08:00\nOP-101;ART-2;20;Nessuna;\nOP-102;ART-3;abc;;\n"
	r, err := st.ImportCSV(ctx, 1, c, strings.NewReader(csvIn), "erp")
	must(t, err)
	if r.Created != 1 || r.Errors != 2 {
		t.Fatalf("first import %+v", r)
	}
	r, _ = st.ImportCSV(ctx, 1, c, strings.NewReader(csvIn), "erp")
	if r.Created != 0 || r.Skipped != 1 {
		t.Fatalf("second import %+v", r)
	}
	o, err := st.OrderByCode(ctx, 1, "OP-100")
	if err != nil || o.AssetID == nil || *o.AssetID != 1 || o.ConnectorID == nil {
		t.Fatalf("imported order %+v %v", o, err)
	}
	// Changed in the ERP before it started: updated.
	r, _ = st.ImportCSV(ctx, 1, c, strings.NewReader("code;quantity\nOP-100;60\n"), "erp")
	if r.Updated != 1 {
		t.Fatalf("update %+v", r)
	}
	for _, a := range []string{ActionStart, ActionComplete, ActionClose} {
		_, err = st.ApplyAction(ctx, 1, o.ID, a, "op", "")
		must(t, err)
	}
	b, res, err := st.ExportCSV(ctx, 1, c, true)
	if err != nil || res.Created != 1 || !strings.Contains(string(b), "OP-100;OP-100;ART-1;closed;0;0") {
		t.Fatalf("export %q %+v %v", b, res, err)
	}
	b, res, _ = st.ExportCSV(ctx, 1, c, true)
	if res.Created != 0 || strings.Count(string(b), "\n") != 1 {
		t.Fatalf("second export %q", b)
	}
	if _, err := st.GetConnector(ctx, 2, c.ID); err != ErrNotFound {
		t.Fatalf("another organization reads the connector: %v", err)
	}
}

// The 5.0 energy-savings section takes the Energia pack's sections when the
// organization has the module on, and says what to attach when it is off.
func TestEnergySavingsHook(t *testing.T) {
	_, conn := testStore(t)
	ctx := context.Background()
	if _, ok := reports.Registered("energy_yoy"); !ok {
		reports.RegisterSection("energy_yoy", reports.SectionKind{NameIt: "yoy", NameEn: "yoy",
			Render: func(_ context.Context, env *reports.SectionEnv, _ *reports.Section) (reports.Block, error) {
				return reports.Block{Tables: []reports.Table{{Caption: "anno prima", Columns: []string{"x"}}}}, nil
			}})
	}
	env := &reports.SectionEnv{DB: conn, OrgID: 1, From: time.Now().Add(-time.Hour), To: time.Now(), Language: "it"}
	s := &reports.Section{Type: SectionEnergySavings, Title: "Risparmio"}
	b, err := renderEnergySavings(ctx, env, s)
	must(t, err)
	if len(b.Tables) != 1 || b.Title != "Risparmio" {
		t.Fatalf("energy on: %+v", b)
	}
	_, err = conn.ExecContext(ctx, `INSERT INTO organization_modules VALUES (1, 'energy', false)`)
	must(t, err)
	b, err = renderEnergySavings(ctx, env, s)
	must(t, err)
	if len(b.Tables) != 0 || !strings.Contains(b.Text, "Energia") {
		t.Fatalf("energy off: %+v", b)
	}
	env.DB = nil
	if b, _ = renderEnergySavings(ctx, env, s); b.Text == "" {
		t.Fatal("no database: no fallback text")
	}
}
