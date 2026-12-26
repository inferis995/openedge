package tenantbilling

import (
	"bytes"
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

// The statements against Postgres (OPENEDGE_TEST_DSN), in a schema of their
// own: organization 1 (Rome) has a site with a main electricity counter and
// two tenants' sub-meters; organization 2 has a site of its own.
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
	schema := fmt.Sprintf("tenant_test_%d", time.Now().UnixNano())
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
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT, timezone TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT, timezone TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, eu_unit TEXT DEFAULT '', eu_decimals INT DEFAULT 2)`,
		`CREATE TABLE tag_history (time TIMESTAMPTZ NOT NULL, tag_id INT, value FLOAT8)`,
		`INSERT INTO organizations (name, timezone) VALUES ('Acme', 'Europe/Rome'), ('Rival', NULL)`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'Torre'), (2, 'Rival')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Quadri'), (2, 'x')`,
		`INSERT INTO gateways (area_id, name) VALUES (1, 'modbus'), (2, 'r')`,
		`INSERT INTO tags (gateway_id, alias) VALUES (1, 'main'), (1, 'sub_a'), (1, 'sub_b'), (2, 'rival')`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	historytest.Extend(t, conn)
	db.MigrateReports(ctx, conn)
	db.MigrateEnergy(ctx, conn)
	db.MigrateAutomation(ctx, conn)
	db.MigrateTenantBilling(ctx, conn)
	db.MigrateTenantBilling(ctx, conn) // idempotent
	return conn
}

//nolint:gocyclo // one scenario against Postgres, step by step
func TestStatementLifecycle(t *testing.T) {
	conn := testDB(t)
	ctx := context.Background()
	rome := rome(t)
	sv := NewService(conn)
	st := sv.Store
	for _, q := range []string{
		`INSERT INTO energy_meters (org_id, site_id, name, kind, carrier, tag_id) VALUES
			(1, 1, 'Generale', 'general', 'electricity', 1), (1, 1, 'Negozio A', 'sub', 'electricity', 2),
			(1, 1, 'Ufficio B', 'sub', 'electricity', 3), (2, 2, 'Rival', 'general', 'electricity', 4)`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	// November 2026 in Rome: readings on the hour, the counters growing
	// 10, 3 and 2 kWh per hour (so the common areas take 5 kWh/h).
	from, to := time.Date(2026, 11, 1, 0, 0, 0, 0, rome), time.Date(2026, 12, 1, 0, 0, 0, 0, rome)
	for h, at := 0, from.Add(-2*time.Hour); !at.After(to.Add(2 * time.Hour)); h, at = h+1, at.Add(time.Hour) {
		if _, err := conn.ExecContext(ctx, `INSERT INTO tag_history (time, tag_id, value) VALUES ($1, 1, $2), ($1, 2, $3), ($1, 3, $4)`,
			at, 50000+10*float64(h), 1000+3*float64(h), 2000+2*float64(h)); err != nil {
			t.Fatal(err)
		}
	}
	a, err := st.SaveTenant(ctx, 1, &Tenant{SiteID: 1, Name: "Negozio A srl", VATNumber: "it 01234567890", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.SaveTenant(ctx, 1, &Tenant{SiteID: 1, Name: "Studio B", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	if a.VATNumber != "IT01234567890" {
		t.Errorf("VAT number %q", a.VATNumber)
	}
	if _, err = st.SaveTenant(ctx, 2, &Tenant{SiteID: 1, Name: "x"}); err == nil {
		t.Fatal("another organization's site accepted")
	}
	for _, u := range []Unit{{SiteID: 1, TenantID: &a.ID, Name: "PT", AreaM2: 150}, {SiteID: 1, TenantID: &b.ID, Name: "P1", AreaM2: 50}} {
		if _, err = st.SaveUnit(ctx, 1, &u); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []Rule{
		{SiteID: 1, Name: "A diretto", Utility: UtilElectricity, Plus: []int{2}, Method: MethodShares, Shares: []Share{{TenantID: a.ID, Pct: 100}}, Enabled: true},
		{SiteID: 1, Name: "B diretto", Utility: UtilElectricity, Plus: []int{3}, Method: MethodShares, Shares: []Share{{TenantID: b.ID, Pct: 100}}, Enabled: true},
		{SiteID: 1, Name: "Parti comuni", Utility: UtilElectricity, Plus: []int{1}, Minus: []int{2, 3}, Method: MethodArea, Enabled: true},
	} {
		if _, err = st.SaveRule(ctx, 1, &r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = st.SaveRule(ctx, 1, &Rule{SiteID: 1, Name: "x", Utility: UtilElectricity, Plus: []int{4}, Method: MethodArea}); err == nil {
		t.Fatal("another organization's meter accepted in a rule")
	}
	if _, err = st.SaveTariff(ctx, 1, &Tariff{Name: "Bioraria", Utility: UtilElectricity, Calendar: "it-arera-f123",
		Prices: map[string]float64{"F1": 0.3, "F2": 0.25, "F3": 0.2}, FixedMonthly: 10, VATPct: 22}); err != nil {
		t.Fatal(err)
	}

	req := &ComputeRequest{SiteID: 1, From: "2026-11-01", To: "2026-11-30", By: "admin"}
	drafts, skipped, err := sv.Generate(ctx, 1, req)
	if err != nil || len(drafts) != 2 || len(skipped) != 0 {
		t.Fatalf("generate: %v %d %v", err, len(drafts), skipped)
	}
	hours := to.Sub(from).Hours() // 720
	var sa *Statement
	for i := range drafts {
		if drafts[i].TenantID == a.ID {
			sa = &drafts[i]
		}
	}
	// A: its own 3 kWh/h and three quarters of the common 5 kWh/h.
	var kwh float64
	for _, l := range sa.Lines {
		if l.Kind == LineEnergy {
			kwh += l.Quantity
		}
	}
	if !near(round3(kwh), 3*hours+0.75*5*hours) || sa.Estimated {
		t.Fatalf("A's kWh %v (want %v), estimated %v, lines %+v, meters %+v", kwh, 3*hours+0.75*5*hours, sa.Estimated, sa.Lines, sa.Meters)
	}
	if len(sa.Meters) != 3 || sa.Meters[0].Start == nil || sa.Meters[0].BandSource != BandsInterval {
		t.Fatalf("meters %+v", sa.Meters)
	}
	// The other organization sees none of it.
	if _, err = st.GetStatement(ctx, 2, sa.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rival reads the statement: %v", err)
	}
	pdf, err := reports.RenderPDF(Document(sa, "Acme", "Torre", "it"))
	if err != nil || !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Fatalf("pdf: %v", err)
	}

	// Issued: numbered, frozen.
	issued, err := st.Issue(ctx, 1, sa.ID, "admin", time.Date(2026, 12, 2, 9, 0, 0, 0, rome))
	if err != nil || issued.Number != "R-2026-0001" || issued.Status != StatusIssued {
		t.Fatalf("issue: %v %+v", err, issued)
	}
	if _, err = st.Issue(ctx, 1, sa.ID, "admin", time.Now()); !errors.Is(err, ErrLocked) {
		t.Fatalf("issued twice: %v", err)
	}
	if err = st.DeleteDraft(ctx, 1, sa.ID); !errors.Is(err, ErrLocked) {
		t.Fatalf("issued statement deleted: %v", err)
	}
	if _, err = sv.Recompute(ctx, 1, sa.ID, "admin", "it"); !errors.Is(err, ErrLocked) {
		t.Fatalf("issued statement recomputed: %v", err)
	}
	// Generating the period again leaves the issued statement alone.
	_, skipped, err = sv.Generate(ctx, 1, req)
	if err != nil || len(skipped) != 1 {
		t.Fatalf("regenerate: %v %v", err, skipped)
	}

	// A's meter was replaced on 20 November and nobody had said: the
	// counter dropped to 0 then. The readings say so now.
	repl := time.Date(2026, 11, 20, 12, 0, 0, 0, rome)
	if _, err = conn.ExecContext(ctx, `UPDATE tag_history SET value = value - 1000 - 3 * $2 WHERE tag_id = 2 AND time > $1`,
		repl, repl.Sub(from.Add(-2*time.Hour)).Hours()); err != nil {
		t.Fatal(err)
	}
	if _, err = st.AddReading(ctx, 1, &ManualReading{MeterID: 2, At: repl, Kind: ReadingReplaceOld, Value: 1000 + 3*repl.Sub(from.Add(-2*time.Hour)).Hours() + 40}); err != nil {
		t.Fatal(err)
	}
	if _, err = st.AddReading(ctx, 1, &ManualReading{MeterID: 2, At: repl, Kind: ReadingReplaceNew, Value: 0}); err != nil {
		t.Fatal(err)
	}
	if _, err = st.AddReading(ctx, 2, &ManualReading{MeterID: 2, At: repl, Value: 1}); err == nil {
		t.Fatal("a reading on another organization's meter accepted")
	}
	// The issued statement still says what it said.
	again, _ := st.GetStatement(ctx, 1, sa.ID)
	if again.Totals.Total != issued.Totals.Total || again.Meters[1].Replacements != nil {
		t.Fatal("an issued statement changed")
	}
	// The correction: a debit note for the 40 kWh the old meter counted
	// after its last sample, less what moves out of the common areas.
	note, err := sv.Correct(ctx, 1, sa.ID, &CorrectRequest{Notes: "sostituzione contatore"}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if note.Kind != KindDebitNote || note.Status != StatusDraft || note.RefID == nil || *note.RefID != sa.ID || len(note.Lines) == 0 {
		t.Fatalf("note %+v", note)
	}
	var dq float64
	for _, l := range note.Lines {
		dq += l.Quantity
	}
	// A's own +40 kWh, minus three quarters of the 40 kWh no longer in the
	// common areas.
	if !near(round3(dq), 40-30) {
		t.Errorf("note quantity %v, want 10", dq)
	}
	n, err := st.Issue(ctx, 1, note.ID, "admin", time.Date(2026, 12, 5, 9, 0, 0, 0, rome))
	if err != nil || n.Number != "ND-2026-0001" {
		t.Fatalf("note issue %v %+v", err, n)
	}
	// Corrected once: the same computation gives nothing more to correct.
	if _, err = sv.Correct(ctx, 1, sa.ID, &CorrectRequest{}, "admin"); err == nil || !IsValidation(err) {
		t.Fatalf("a second correction with nothing changed: %v", err)
	}
	// A hand adjustment is a credit note of its own.
	cn, err := sv.Correct(ctx, 1, sa.ID, &CorrectRequest{NoRecompute: true, Adjustments: []Line{{Text: "Sconto accordato", Amount: -20, VATPct: 22}}}, "admin")
	if err != nil || cn.Kind != KindCreditNote || cn.Totals.Total != -24.4 {
		t.Fatalf("adjustment: %v %+v", err, cn)
	}
	// Half past midnight of the new year in Rome.
	cn, err = st.Issue(ctx, 1, cn.ID, "admin", time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC))
	if err != nil || cn.Number != "NC-2027-0001" || !strings.Contains(text(cn, "it"), "Emesso il | 01/01/2027") {
		t.Fatalf("issued at the turn of the year: %v %+v", err, cn)
	}

	var buf bytes.Buffer
	list, _ := st.ListStatements(ctx, 1, &StatementFilter{Status: StatusIssued})
	if err := WriteCSV(&buf, list); err != nil || !strings.Contains(buf.String(), "R-2026-0001") || !strings.Contains(buf.String(), "IT01234567890") {
		t.Fatalf("csv %v\n%s", err, buf.String())
	}
	if err := st.DeleteTenant(ctx, 1, a.ID); err == nil {
		t.Fatal("a billed tenant deleted")
	}
}

// A counter that was read last in the middle of the period: what it counted up
// to there, and an estimate of the days after it, flagged.
func TestMissingReadingIsEstimated(t *testing.T) {
	conn := testDB(t)
	ctx := context.Background()
	rome := rome(t)
	sv := NewService(conn)
	if _, err := conn.ExecContext(ctx, `INSERT INTO energy_meters (org_id, site_id, name, kind, carrier, tag_id) VALUES (1, 1, 'Acqua', 'general', 'water', 1)`); err != nil {
		t.Fatal(err)
	}
	ten, err := sv.Store.SaveTenant(ctx, 1, &Tenant{SiteID: 1, Name: "Bar", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sv.Store.SaveRule(ctx, 1, &Rule{SiteID: 1, Name: "Acqua", Utility: UtilWater, Plus: []int{1}, Method: MethodShares,
		Shares: []Share{{TenantID: ten.ID, Pct: 50}}, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	// 2 m³ a day in October, nothing recorded after 10 November.
	start := time.Date(2026, 10, 1, 0, 0, 0, 0, rome)
	for d := 0; d <= 40; d++ {
		if _, err = conn.ExecContext(ctx, `INSERT INTO tag_history (time, tag_id, value) VALUES ($1, 1, $2)`, start.AddDate(0, 0, d), 100+2*float64(d)); err != nil {
			t.Fatal(err)
		}
	}
	list, err := sv.Compute(ctx, 1, &ComputeRequest{SiteID: 1, From: "2026-11-01", To: "2026-11-30"})
	if err != nil || len(list) != 1 {
		t.Fatal(err)
	}
	m := list[0].Meters[0]
	// 18 m³ to the 10th, and 21 days at the average of those nine and of the 30
	// before, one of them 25 hours long (the clocks went back on 25 October).
	want := round3(18 + 78/(39+1.0/24)*21)
	if m.Method != ConsEstimate || !m.Estimated || !list[0].Estimated || !near(m.Quantity, want) {
		t.Fatalf("meter %+v", m)
	}
	if l := list[0].Lines[0]; !l.Estimated || !near(l.Quantity, round3(want/2)) || l.Price != 0 {
		t.Fatalf("line %+v", l)
	}
	// No tariff for water: priced at nothing, and the statement says so.
	if len(list[0].Warnings) == 0 {
		t.Error("no warning for the missing tariff")
	}
}
