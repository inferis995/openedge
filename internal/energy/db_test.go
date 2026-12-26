package energy

import (
	"context"
	"database/sql"
	"errors"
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

// testDB makes, in a schema of its own on OPENEDGE_TEST_DSN, the plant
// tables the pack reads and its own tables (the real migration). Two
// organizations, each with a site, an area, a gateway and tags.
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
	schema := fmt.Sprintf("energy_test_%d", time.Now().UnixNano())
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
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT, logo BYTEA)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT DEFAULT 'MQTT')`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, eu_unit TEXT DEFAULT '', eu_decimals INT DEFAULT 2)`,
		`CREATE TABLE tag_history (time TIMESTAMPTZ NOT NULL, tag_id INT, value FLOAT8)`,
		`CREATE TABLE organization_modules (org_id INT, module_key TEXT, enabled BOOLEAN)`,
		`CREATE TABLE alarm_events (id SERIAL PRIMARY KEY, tag_id INT, status TEXT, severity TEXT, message TEXT,
			value_at_trigger FLOAT8, clear_time TIMESTAMPTZ)`,
		`INSERT INTO organizations (name) VALUES ('A'), ('B')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'SA'), (2, 'SB')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'a'), (2, 'b')`,
		`INSERT INTO gateways (area_id, name) VALUES (1, 'ga'), (2, 'gb')`,
		`INSERT INTO gateways (area_id, name, driver_type) VALUES (1, 'calc', 'CALCULATED')`,
		// 1 main counter, 2 line counter, 3 power (kW), 4 org B's, 5 a calculated tag
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'main'), (1, 'line'), (1, 'hvac_kw'), (2, 'b_main'), (3, 'virt')`,
	} {
		if _, qerr := d.ExecContext(ctx, q); qerr != nil {
			t.Fatalf("%s: %v", q, qerr)
		}
	}
	historytest.Extend(t, d)
	db.MigrateReports(ctx, d)
	db.MigrateEnergy(ctx, d)
	return d
}

func TestStoreScopedAndDaily(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	st := &Store{DB: d}
	// Rome for org 1's days.
	if _, err := d.ExecContext(ctx, `INSERT INTO report_settings (org_id, timezone) VALUES (1, 'Europe/Rome')`); err != nil {
		t.Fatal(err)
	}
	main := seedMeters(t, st)
	checkMeterTenancy(t, st, main.ID)
	if _, err := st.SaveTariff(ctx, 1, &Tariff{Name: "2025", Prices: map[string]float64{"F1": 0.2, "F2": 0.15, "F3": 0.1}, FixedPerUnit: 0.01}); err != nil {
		t.Fatal(err)
	}
	rome, _ := time.LoadLocation("Europe/Rome")
	g := checkDay(t, d, st, rome)
	checkCO2(t, st)
	checkMonthlyReport(t, d, rome, g)
}

// seedMeters makes org 1's tree: a general meter on tag 1, a line on tag 2
// and an HVAC power on tag 3 under it.
func seedMeters(t *testing.T, st *Store) *Meter {
	ctx := context.Background()
	main, err := st.SaveMeter(ctx, 1, &Meter{Name: "Generale", SiteID: 1, TagID: ip(1), Enabled: true, CostCenter: "Generale"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.SaveMeter(ctx, 1, &Meter{Name: "Linea", SiteID: 1, ParentID: &main.ID, TagID: ip(2), Enabled: true, CostCenter: "Produzione"}); err != nil {
		t.Fatal(err)
	}
	if _, err = st.SaveMeter(ctx, 1, &Meter{Name: "HVAC", SiteID: 1, ParentID: &main.ID, TagID: ip(3), Mode: ModePower, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	return main
}

// checkMeterTenancy: org B cannot bind org A's tag, see or delete org A's
// meter, nor hang a meter under it; the tree's own rules hold.
func checkMeterTenancy(t *testing.T, st *Store, mainID int) {
	ctx := context.Background()
	var ve *ValidationError
	if _, err := st.SaveMeter(ctx, 2, &Meter{Name: "spia", SiteID: 2, TagID: ip(1)}); !errors.As(err, &ve) {
		t.Errorf("org B binding org A's tag: %v", err)
	}
	if _, err := st.SaveMeter(ctx, 2, &Meter{Name: "spia", SiteID: 1, TagID: ip(4)}); !errors.As(err, &ve) {
		t.Errorf("org B on org A's site: %v", err)
	}
	if _, err := st.SaveMeter(ctx, 2, &Meter{Name: "spia", SiteID: 2, TagID: ip(4), ParentID: &mainID}); !errors.As(err, &ve) {
		t.Errorf("org B under org A's meter: %v", err)
	}
	if _, err := st.GetMeter(ctx, 2, mainID); !errors.Is(err, ErrNotFound) {
		t.Errorf("org B reading org A's meter: %v", err)
	}
	if err := st.DeleteMeter(ctx, 2, mainID); err != nil && !errors.Is(err, ErrNotFound) {
		t.Errorf("org B deleting org A's meter: %v", err)
	}
	if err := st.DeleteMeter(ctx, 1, mainID); !errors.Is(err, ErrInUse) {
		t.Errorf("a meter with sub-meters: %v", err)
	}
	if _, err := st.SaveMeter(ctx, 1, &Meter{Name: "Virtuale", SiteID: 1, Kind: KindVirtual, TagID: ip(1)}); !errors.As(err, &ve) {
		t.Errorf("a virtual meter on a tag that is not calculated: %v", err)
	}
	if _, err := st.SaveMeter(ctx, 1, &Meter{Name: "Virtuale", SiteID: 1, Kind: KindVirtual, TagID: ip(5), Enabled: true}); err != nil {
		t.Errorf("a virtual meter on a calculated tag: %v", err)
	}
}

// checkDay computes a Monday, 2025-06-09, in Rome: the main counter grows
// 10 kWh an hour, the line 4, the HVAC draws 3 kW; readings at hh:30, so that
// every edge of the day and of its bands falls between two of them.
func checkDay(t *testing.T, d *sql.DB, st *Store, rome *time.Location) *Node {
	ctx := context.Background()
	day := "2025-06-09"
	start := time.Date(2025, 6, 9, 0, 0, 0, 0, rome)
	ins := func(tag int, at time.Time, v float64) {
		if _, err := d.ExecContext(ctx, `INSERT INTO tag_history (time, tag_id, value) VALUES ($1, $2, $3)`, at, tag, v); err != nil {
			t.Fatal(err)
		}
	}
	ins(1, start.Add(-30*time.Minute), 1000)
	ins(2, start.Add(-30*time.Minute), 500)
	ins(3, start.Add(-30*time.Minute), 3)
	for h := 0; h < 25; h++ {
		at := start.Add(time.Duration(h)*time.Hour + 30*time.Minute)
		ins(1, at, 1000+10*float64(h+1))
		ins(2, at, 500+4*float64(h+1))
		ins(3, at, 3)
	}
	res, err := NewAggregator(d).Compute(ctx, 1, day, day)
	if err != nil {
		t.Fatal(err)
	}
	if res.Days != 1 || res.Rows != 9 || res.Meters != 4 {
		t.Errorf("computed %+v, want 1 day of 4 meters, 3 × 3 bands (nothing is known of the virtual one)", res)
	}
	period := Period{From: day, To: "2025-06-10"}
	b, err := st.Balance(ctx, 1, 0, period)
	if err != nil {
		t.Fatal(err)
	}
	var g *Node
	for _, r := range b.Roots {
		if r.Meter.Name == "Generale" {
			g = r
		}
	}
	if g == nil {
		t.Fatal("no general meter in the balance")
	}
	near(t, "main", g.Amount.Quantity, 240, 1e-9)
	// A working day: F1 08–19 (11 h), F2 07–08 and 19–23 (5 h), F3 8 h.
	near(t, "main F1", g.Amount.ByBand["F1"], 110, 1e-9)
	near(t, "main F2", g.Amount.ByBand["F2"], 50, 1e-9)
	near(t, "main F3", g.Amount.ByBand["F3"], 80, 1e-9)
	near(t, "main cost", g.Amount.Cost, 110*0.21+50*0.16+80*0.11, 1e-9)
	near(t, "unmetered: 240 − 96 − 72", g.Unmetered.Quantity, 72, 1e-9)
	near(t, "main covered", *g.Amount.Part, 1, 1e-9)
	near(t, "electricity covered (the virtual meter gave nothing)", *b.Totals.Part, 0.5, 1e-9)
	near(t, "cost centers", b.CostCenters["Produzione"][Electricity].Quantity+b.CostCenters["Generale"][Electricity].Quantity, 240, 1e-9)
	// The HVAC has no cost center: its share goes to Generale's; what is
	// unassigned is only the virtual meter's (nothing).
	near(t, "unassigned", b.CostCenters[Unassigned][Electricity].Quantity, 0, 1e-9)

	// Org B's balance is empty; it cannot see A's figures.
	bb, err := st.Balance(ctx, 2, 0, period)
	if err != nil {
		t.Fatal(err)
	}
	if len(bb.Roots) != 0 {
		t.Errorf("org B sees %d meters", len(bb.Roots))
	}
	if a, _ := st.Amounts(ctx, 2, period); len(a) != 0 {
		t.Errorf("org B reads %d amounts", len(a))
	}
	return g
}

// checkCO2: the inventory from the roots only (the line and the HVAC are
// inside the main), as CSV and Excel.
func checkCO2(t *testing.T, st *Store) {
	inv, err := st.CO2(context.Background(), 1, Period{From: "2025-06-09", To: "2025-06-10"})
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.Rows) != 1 {
		t.Fatalf("inventory rows %+v", inv.Rows)
	}
	near(t, "scope 2 location (240 kWh × 0.235)", inv.Scope2Location, 240*0.235/1000, 1e-9)
	near(t, "inventory covered", *inv.Part, 0.5, 1e-9)
	csv, err := CO2CSV(inv)
	if err != nil || !strings.Contains(string(csv), "electricity") {
		t.Errorf("csv: %v %s", err, csv)
	}
	if _, err = CO2XLSX(inv); err != nil {
		t.Error(err)
	}
}

// checkMonthlyReport runs the shipped monthly template through the report
// engine: the cost centers' table, its total that of the general meter,
// rendered to PDF and Excel; with the module off a line instead.
func checkMonthlyReport(t *testing.T, d *sql.DB, rome *time.Location, g *Node) {
	ctx := context.Background()
	def := reports.ShippedTemplates["energy-monthly-cost-centers"]
	def.Header.SiteID = 1
	if err := def.Validate(); err != nil {
		t.Fatal(err)
	}
	in := &reports.Input{PeriodKind: reports.PeriodMonth, From: time.Date(2025, 6, 1, 0, 0, 0, 0, rome),
		To: time.Date(2025, 7, 1, 0, 0, 0, 0, rome), Zone: rome, GeneratedAt: time.Now()}
	doc, err := reports.Build(ctx, &reports.DBSource{DB: d, OrgID: 1}, &def, in)
	if err != nil {
		t.Fatal(err)
	}
	cost := doc.Blocks[0].Tables[0]
	if got := strings.Join(cost.Columns, "|"); got != "Centro di costo|kWh F1|kWh F2|kWh F3|kWh totale|€ F1|€ F2|€ F3|€ totale|Dati %" {
		t.Errorf("columns %s", got)
	}
	last := cost.Rows[len(cost.Rows)-1]
	if last[0].Text != "Totale" || *last[4].Num != 240 || RoundCents(*last[8].Num) != RoundCents(g.Amount.Cost) {
		t.Errorf("total row %s %v %v", last[0].Text, *last[4].Num, *last[8].Num)
	}
	// A day in thirty of the main meter with the two under it, of these two,
	// and nothing of the virtual one: 120 hours of 4320.
	if note := doc.Blocks[0].Tiles[0].Note; last[9].Text != "2,7 %" || note != "dati noti: 2,7 % del tempo" || len(cost.Notes) != 4 {
		t.Errorf("covered %q, tile %q, notes %q", last[9].Text, note, cost.Notes)
	}
	if _, err = reports.RenderPDF(doc); err != nil {
		t.Error(err)
	}
	if _, err = reports.RenderXLSX(doc); err != nil {
		t.Error(err)
	}
	if _, err = d.ExecContext(ctx, `INSERT INTO organization_modules (org_id, module_key, enabled) VALUES (1, 'energy', false)`); err != nil {
		t.Fatal(err)
	}
	doc, err = reports.Build(ctx, &reports.DBSource{DB: d, OrgID: 1}, &def, in)
	if err != nil || !strings.Contains(doc.Blocks[0].Text, "disattivato") {
		t.Errorf("module off: %v %q", err, doc.Blocks[0].Text)
	}
}

func TestPeakJob(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	st := &Store{DB: d}
	th := 500.0
	m, err := st.SaveMeter(ctx, 1, &Meter{Name: "Cabina", SiteID: 1, TagID: ip(3), Mode: ModePower, Enabled: true, PeakThresholdKW: &th})
	if err != nil {
		t.Fatal(err)
	}
	q0 := time.Now().UTC().Truncate(Quarter).Add(-Quarter) // a whole quarter in the past
	now := q0.Add(4 * time.Minute)
	if _, err = d.ExecContext(ctx, `UPDATE tags SET trend_line = 'step' WHERE id = 3`); err != nil {
		t.Fatal(err)
	}
	if _, err = d.ExecContext(ctx, `INSERT INTO tag_history (time, tag_id, value) VALUES ($1, 3, 0), ($2, 3, 900)`,
		q0.Add(-time.Minute), q0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	svc := NewService(d)
	svc.Now = func() time.Time { return now }
	var opened, cleared []int
	svc.Alarms = AlarmHooks{
		Open: func(_ context.Context, org, tag int, sev, msg string, v float64, _ time.Time) (int, error) {
			opened = append(opened, tag)
			return 41, nil
		},
		Clear: func(_ context.Context, org, tag, ev int, sev, msg string, v float64, _ time.Time) error {
			cleared = append(cleared, ev)
			return nil
		},
	}
	if err = st.PutSettings(ctx, 1, Settings{Calendar: "it-arera-f123", HDDBase: 18, CDDBase: 22, R2Min: 0.75, CVRMSEMax: 0.2,
		PeakEnabled: true, PeakMinElapsedS: 60}); err != nil {
		t.Fatal(err)
	}
	// At 4 minutes: (900 × 2/60 + 900 × 11/60) / 0.25 = 780 kW ≥ 500.
	svc.RunPeak(ctx)
	if len(opened) != 1 || opened[0] != 3 {
		t.Fatalf("opened %v", opened)
	}
	svc.RunPeak(ctx)
	if len(opened) != 1 {
		t.Error("an open alarm is not raised twice")
	}
	// Org B (module off or not) never sees it; switching the module off for
	// org A stops the job for it.
	// The next quarter: the old one is recorded and its alarm cleared.
	now = q0.Add(Quarter + time.Minute)
	svc.RunPeak(ctx)
	if len(cleared) != 1 || cleared[0] != 41 {
		t.Fatalf("cleared %v", cleared)
	}
	peaks, err := st.Peaks(ctx, 1, m.ID, q0.Add(-time.Hour), q0.Add(time.Hour), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(peaks) != 1 || !peaks[0].Exceeded {
		t.Fatalf("peaks %+v", peaks)
	}
	// 900 kW for 13 of the 15 minutes: 780 kW.
	near(t, "recorded average", peaks[0].AverageKW, 780, 0.01)
	if p2, _ := st.Peaks(ctx, 2, 0, q0.Add(-time.Hour), q0.Add(time.Hour), 10); len(p2) != 0 {
		t.Error("org B sees org A's peaks")
	}
	if _, err = d.ExecContext(ctx, `INSERT INTO organization_modules (org_id, module_key, enabled) VALUES (1, 'energy', false)`); err != nil {
		t.Fatal(err)
	}
	opened = nil
	now = q0.Add(Quarter + 10*time.Minute)
	svc.RunPeak(ctx)
	if len(opened) != 0 {
		t.Error("an organization with the module off is skipped")
	}
}

// Nothing watches a meter that was deleted, disabled or whose forecast was
// switched off: its open alarm ends there instead of staying for ever.
func TestPeakAlarmOfAMeterNobodyWatches(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	st := &Store{DB: d}
	th := 500.0
	m := &Meter{Name: "Cabina", SiteID: 1, TagID: ip(3), Mode: ModePower, Enabled: true, PeakThresholdKW: &th}
	m, err := st.SaveMeter(ctx, 1, m)
	if err != nil {
		t.Fatal(err)
	}
	q0 := time.Now().UTC().Truncate(Quarter).Add(-Quarter)
	if _, err = d.ExecContext(ctx, `INSERT INTO tag_history (time, tag_id, value) VALUES ($1, 3, 900), ($2, 3, 900)`,
		q0.Add(-time.Minute), q0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	svc := NewService(d)
	svc.Now = func() time.Time { return q0.Add(4 * time.Minute) }
	svc.Alarms = AlarmHooks{
		Open: func(_ context.Context, _, tag int, sev, msg string, v float64, _ time.Time) (id int, err error) {
			err = d.QueryRowContext(ctx, `INSERT INTO alarm_events (tag_id, status, severity, message, value_at_trigger)
				VALUES ($1, 'ACTIVE', $2, $3, $4) RETURNING id`, tag, sev, msg, v).Scan(&id)
			return id, err
		},
		Clear: func(_ context.Context, org, tag, ev int, _, _ string, _ float64, _ time.Time) error {
			if org != 1 || tag != 3 {
				t.Errorf("cleared for organization %d, tag %d", org, tag)
			}
			_, uerr := d.ExecContext(ctx, `UPDATE alarm_events SET status = 'CLEARED', clear_time = NOW() WHERE id = $1`, ev)
			return uerr
		},
	}
	settings := Settings{Calendar: "it-arera-f123", HDDBase: 18, CDDBase: 22, R2Min: 0.75, CVRMSEMax: 0.2, PeakEnabled: true, PeakMinElapsedS: 60}
	set := func(on bool) {
		t.Helper()
		settings.PeakEnabled = on
		if perr := st.PutSettings(ctx, 1, settings); perr != nil {
			t.Fatal(perr)
		}
	}
	open := func() (n int) {
		t.Helper()
		if qerr := d.QueryRowContext(ctx, `SELECT COUNT(*) FROM alarm_events WHERE clear_time IS NULL`).Scan(&n); qerr != nil {
			t.Fatal(qerr)
		}
		return n
	}
	for name, stop := range map[string]func(){
		"the forecast switched off": func() { set(false) },
		"the meter disabled": func() {
			m.Enabled = false
			if _, serr := st.SaveMeter(ctx, 1, m); serr != nil {
				t.Fatal(serr)
			}
		},
	} {
		set(true)
		m.Enabled = true
		if _, err = st.SaveMeter(ctx, 1, m); err != nil {
			t.Fatal(err)
		}
		svc.RunPeak(ctx)
		if n := open(); n != 1 {
			t.Fatalf("%s: %d alarms before", name, n)
		}
		stop()
		svc.RunPeak(ctx)
		if n := open(); n != 0 {
			t.Errorf("%s: %d alarms left open", name, n)
		}
	}
	set(true)
	m.Enabled = true
	if _, err = st.SaveMeter(ctx, 1, m); err != nil {
		t.Fatal(err)
	}
	svc.RunPeak(ctx)
	if n := open(); n != 1 {
		t.Fatalf("%d alarms before the meter is deleted", n)
	}
	if err = st.DeleteMeter(ctx, 1, m.ID); err != nil {
		t.Fatal(err)
	}
	if n := open(); n != 0 {
		t.Errorf("the deleted meter leaves %d alarms open", n)
	}
	if err = st.DeleteMeter(ctx, 1, m.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting it again: %v", err)
	}
}
