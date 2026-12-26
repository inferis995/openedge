package otrisk_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/otassets"
	"github.com/ralph/industrial-edge-middleware/internal/otrisk"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The risk assessment against Postgres (OPENEDGE_TEST_DSN): a risk made
// from a threat of the catalog on a zone, its countermeasures — an
// assessment's answer, a vulnerability remediated, the IDS's coverage, a
// person's own — in and out of effect as the facts change, accepted (an
// approval), lapsed when the residual changes, a treatment action in the
// remediation actions, the SL-T suggested and applied, a review and the
// trend, the organization's own threat, the reports in both languages and
// in the assessment's technical template; a reader and another
// organization kept out.

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	conn := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	compliancetest.Exec(t, conn,
		`ALTER TABLE gateways ADD COLUMN driver_type TEXT NOT NULL DEFAULT 'S7', ADD COLUMN connection_config JSONB NOT NULL DEFAULT '{}'`,
		`ALTER TABLE tags ADD COLUMN data_type TEXT NOT NULL DEFAULT 'REAL'`,
		`CREATE TABLE cmms_assets (id SERIAL PRIMARY KEY, org_id INT, code TEXT, name TEXT, kind TEXT DEFAULT '')`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
	)
	db.MigrateCustomFields(ctx, conn)
	db.MigrateAssessment(ctx, conn)
	db.MigrateOTAssets(ctx, conn)
	db.MigrateOTIDSRisk(ctx, conn)
	return conn
}

var (
	admin  = &otrisk.Actor{UserID: 1, Username: "alice", Name: "Alice", Role: "admin", Writer: true}
	reader = &otrisk.Actor{UserID: 2, Username: "bob", Name: "Bob", Role: "user"}
	rival  = &otrisk.Actor{UserID: 3, Username: "eve", Name: "Eve", Role: "admin", Writer: true}
)

func sp(s string) *string { return &s }
func itoa(n int64) string { return strconv.FormatInt(n, 10) }
func ip(n int) *int       { return &n }

func cm(r *otrisk.Risk, kind string) *otrisk.Countermeasure {
	for i := range r.Countermeasures {
		if r.Countermeasures[i].Kind == kind {
			return &r.Countermeasures[i]
		}
	}
	return nil
}

//nolint:gocyclo // one scenario, step by step
func TestRiskLifecycle(t *testing.T) {
	conn := openDB(t)
	ctx := context.Background()
	st := &otrisk.Store{DB: conn}
	as := &otassets.Store{DB: conn}
	q := func(query string, args ...interface{}) string {
		var v sql.NullString
		if err := conn.QueryRowContext(ctx, query, args...).Scan(&v); err != nil && !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("%s: %v", query, err)
		}
		return v.String
	}

	cell, err := as.SaveZone(ctx, 1, 0, &otassets.ZoneInput{Name: sp("Cella 1"), SLTarget: ip(1)}, admin)
	if err != nil {
		t.Fatal(err)
	}
	// An assessment whose zone refers to the cell, with a "yes" answer.
	compliancetest.Exec(t, conn,
		`INSERT INTO assessments (org_id, number, title) VALUES (1, 'A-2026-001', 'Assessment cella')`,
		`INSERT INTO assessment_zones (assessment_id, org_id, name, sl_target, zone_ref) VALUES (1, 1, 'Cella 1', 2, 1)`,
		`INSERT INTO assessment_answers (assessment_id, org_id, framework, question_id, zone_id, value) VALUES (1, 1, 'iec62443_3_3', 'SR1.1', 1, 'yes')`,
	)

	// A reader does not write; a risk on no zone is refused.
	if _, err = st.Create(ctx, 1, &otrisk.Input{ZoneID: &cell.ID, ThreatKey: sp("T01")}, reader); !errors.Is(err, otrisk.ErrForbidden) {
		t.Fatalf("reader: %v", err)
	}
	if _, err = st.Create(ctx, 1, &otrisk.Input{ThreatKey: sp("T01")}, admin); !otrisk.IsValidation(err) {
		t.Fatalf("no zone: %v", err)
	}
	// From the catalog: ransomware, likelihood 3, production 5 → 15, high.
	r, err := st.Create(ctx, 1, &otrisk.Input{ZoneID: &cell.ID, ThreatKey: sp("T01")}, admin)
	if err != nil {
		t.Fatal(err)
	}
	if r.Number != "R-001" || r.Title == "" || r.Result.Inherent != 15 || r.Result.InherentBand != "high" || r.Result.Residual != 15 || !r.NeedsDecision {
		t.Fatalf("from the catalog: %+v", r)
	}
	opts, err := st.Options(ctx, 1, cell.ID, 0, "it")
	if err != nil || len(opts) != 2 || opts[1].Kind != otrisk.CMIDS || opts[1].Status != "not_covered" || opts[0].Kind != otrisk.CMAssessment || !strings.Contains(opts[0].Label, "SR1.1") {
		t.Fatalf("options: %+v %v", opts, err)
	}
	cms := []otrisk.Countermeasure{
		{Kind: otrisk.CMAssessment, Ref: opts[0].Ref, Label: "Identificazione e autenticazione", Reduces: "likelihood", Levels: 1},
		{Kind: otrisk.CMManual, Label: "Backup offline provati", Reduces: "impact", Levels: 2},
		{Kind: otrisk.CMIDS, Label: "IDS passivo", Reduces: "likelihood", Levels: 1},
	}
	r, err = st.Update(ctx, 1, r.ID, &otrisk.Input{Countermeasures: &cms}, admin)
	if err != nil {
		t.Fatal(err)
	}
	// The answer and the backups count; no sensor sees the zone.
	if c := cm(r, otrisk.CMAssessment); !c.Effective || c.Credit != 1 || !strings.Contains(c.Reason, "A-2026-001") ||
		c.ReasonCode != "answer" || c.ReasonArgs["value"] != "yes" || c.ReasonArgs["assessment"] != "A-2026-001" {
		t.Errorf("assessment: %+v", c)
	}
	if c := cm(r, otrisk.CMIDS); c.Effective || c.ReasonCode == "" {
		t.Errorf("ids: %+v", c)
	}
	if r.Result.ResidualLikelihood != 2 || r.Result.ResidualImpact != 3 || r.Result.Residual != 6 || !r.Result.Tolerable || r.NeedsDecision {
		t.Fatalf("residual: %+v", r.Result)
	}
	// The answer becomes "partial": a one-level credit is worth nothing.
	compliancetest.Exec(t, conn, `UPDATE assessment_answers SET value = 'partial'`)
	if r, _ = st.Get(ctx, 1, r.ID); r.Result.Residual != 9 || cm(r, otrisk.CMAssessment).Effective {
		t.Fatalf("partial: %+v", r.Result)
	}

	// Accepted as it is; a change of the residual leaves it lapsed.
	r, err = st.Accept(ctx, 1, r.ID, &otrisk.Approval{Kind: "approval", By: "alice", Name: "Alice"}, "", admin)
	if err != nil || !r.AcceptanceValid || r.Status != "accepted" || r.AcceptUntil == nil || r.Treatment != "accept" {
		t.Fatalf("accept: %+v %v", r, err)
	}
	compliancetest.Exec(t, conn, `UPDATE assessment_answers SET value = 'yes'`)
	if r, _ = st.Get(ctx, 1, r.ID); r.AcceptanceValid {
		t.Error("acceptance still valid with another residual")
	}
	if r, err = st.Revoke(ctx, 1, r.ID, admin); err != nil || r.Status != "assessed" {
		t.Fatal(err)
	}

	// A treatment action in the pack's remediation actions.
	aid, err := st.AddAction(ctx, 1, r.ID, &otrisk.ActionInput{OwnerID: ip(1)}, admin)
	if err != nil {
		t.Fatal(err)
	}
	if got := q(`SELECT source || ' ' || ot_risk_id || ' ' || owner_name FROM remediation_actions WHERE id = $1`, aid); got != "risk 1 Alice Rossi" {
		t.Errorf("action: %q", got)
	}
	if r, _ = st.Get(ctx, 1, r.ID); len(r.Actions) != 1 {
		t.Errorf("actions: %+v", r.Actions)
	}

	// A second risk: the SIS (attacker SL 4) on the same zone.
	r2, err := st.Create(ctx, 1, &otrisk.Input{ZoneID: &cell.ID, ThreatKey: sp("T14"), Likelihood: ip(2)}, admin)
	if err != nil {
		t.Fatal(err)
	}
	sl, err := st.SLSuggestions(ctx, 1, "it")
	if err != nil || len(sl) != 1 || sl[0].Suggested != 4 || sl[0].Status != "raise" || !strings.Contains(sl[0].Driver, r2.Number) {
		t.Fatalf("sl: %+v %v", sl, err)
	}
	if z, zerr := st.ApplySL(ctx, 1, cell.ID, admin); zerr != nil || z.SLTarget != 4 {
		t.Fatalf("apply: %+v %v", z, zerr)
	}

	// A review, then the trend.
	if _, err = st.CreateReview(ctx, 1, "Riesame 2026", "", admin); err != nil {
		t.Fatal(err)
	}
	revs, err := st.Reviews(ctx, 1)
	if err != nil || len(revs) != 1 || revs[0].Summary.Risks != 2 {
		t.Fatalf("reviews: %+v %v", revs, err)
	}
	full, err := st.Review(ctx, 1, revs[0].ID)
	if err != nil || len(full.Items) != 2 {
		t.Fatalf("review: %+v %v", full, err)
	}

	// The organization's own threat.
	th, err := st.SaveThreat(ctx, 1, 0, &otrisk.ThreatInput{Name: "Allagamento della sala server", Likelihood: 2, AttackerSL: 1,
		Impacts: map[string]int{"production": 4}}, admin)
	if err != nil || th.Key != "ORG-01" || !th.Custom {
		t.Fatalf("threat: %+v %v", th, err)
	}
	if _, err = st.Create(ctx, 1, &otrisk.Input{ZoneID: &cell.ID, ThreatKey: sp("ORG-01")}, admin); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.Threats(ctx, 2); len(list) != len(otrisk.Catalog) {
		t.Error("rival sees the threat")
	}

	// Another organization.
	if _, err = st.Get(ctx, 2, r.ID); !errors.Is(err, otrisk.ErrNotFound) {
		t.Errorf("rival get: %v", err)
	}
	if list, _ := st.List(ctx, 2, &otrisk.Filter{}); len(list) != 0 {
		t.Error("rival lists")
	}
	if _, err = st.Create(ctx, 2, &otrisk.Input{ZoneID: &cell.ID, ThreatKey: sp("T01")}, rival); !otrisk.IsValidation(err) {
		t.Errorf("rival used the zone: %v", err)
	}

	// A known exploited vulnerability confirmed in the zone: an aggravating
	// factor; once its remediation is done, a countermeasure in effect.
	plc, err := as.Create(ctx, 1, &otassets.AssetInput{Name: sp("PLC"), IP: sp("10.0.0.10"), ZoneID: &cell.ID}, admin)
	if err != nil {
		t.Fatal(err)
	}
	compliancetest.Exec(t, conn,
		`INSERT INTO ot_advisories (org_id, tracking_id) VALUES (1, 'SSA-1')`,
		`INSERT INTO ot_advisory_vulns (org_id, advisory_id, cve, cvss3, kev) VALUES (1, 1, 'CVE-2026-0001', 9.8, true)`,
		`INSERT INTO ot_vuln_matches (org_id, asset_id, vuln_id, status) VALUES (1, `+itoa(plc.ID)+`, 1, 'confirmed')`)
	if r, _ = st.Get(ctx, 1, r.ID); len(r.Result.Factors) != 1 || r.Result.SuggestedLikelihood != 4 {
		t.Errorf("factor: %+v", r.Result)
	}
	cms = append(append([]otrisk.Countermeasure(nil), r.Countermeasures...), otrisk.Countermeasure{Kind: otrisk.CMVulnerability, Ref: 1, Label: "Patch CVE-2026-0001", Reduces: "likelihood", Levels: 1})
	if r, err = st.Update(ctx, 1, r.ID, &otrisk.Input{Countermeasures: &cms}, admin); err != nil || cm(r, otrisk.CMVulnerability).Effective {
		t.Fatalf("vulnerability open: %+v %v", cm(r, otrisk.CMVulnerability), err)
	}
	compliancetest.Exec(t, conn, `INSERT INTO remediation_actions (org_id, source, title, status, ot_match_id) VALUES (1, 'vulnerability', 'patch', 'done', 1)`)
	if r, _ = st.Get(ctx, 1, r.ID); !cm(r, otrisk.CMVulnerability).Effective || len(r.Result.Factors) != 0 {
		t.Errorf("vulnerability done: %+v %+v", cm(r, otrisk.CMVulnerability), r.Result.Factors)
	}

	// The reports: the template, and the assessment's technical report.
	svc := &reports.Service{DB: conn}
	for _, lang := range []string{"it", "en"} {
		d := reports.ShippedTemplates[otrisk.TemplateRisk]
		d.Language = lang
		g, err := svc.Generate(ctx, 1, &d, reports.PeriodCustom, time.Now().Add(-time.Hour), time.Now(), time.UTC, []string{"pdf", "xlsx"})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(g.Files["pdf"], []byte("%PDF")) || len(g.Files["xlsx"]) == 0 {
			t.Errorf("%s report", lang)
		}
	}
	tech := reports.ShippedTemplates["assessment-technical"]
	types := ""
	for _, s := range tech.Sections {
		types += s.Type + " "
	}
	if !strings.Contains(types, "ot_zones_conduits ot_risk_heatmap ot_risk_register") {
		t.Errorf("technical template: %s", types)
	}
}
