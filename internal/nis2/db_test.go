package nis2

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The life of an incident against Postgres, with the Compliance pack's
// audit chain: who manages and who reports, an incident opened from an
// alarm (once), the significance decision, the deadline warnings at the
// thresholds (once each, the most urgent), a report recorded as sent and
// frozen into the audit trail (a change behind its back found), response
// actions, evidence, drills out of the KPIs, the PDF, another organization
// reaching none of it.

func open(t *testing.T) (*sql.DB, *Store) {
	t.Helper()
	conn := compliancetest.Open(t, compliancetest.Options{})
	compliancetest.Exec(t, conn,
		`CREATE TABLE alarm_events (id SERIAL, tag_id INT, definition_id INT, status TEXT, alarm_type TEXT, severity TEXT, message TEXT,
			value_at_trigger FLOAT8, trigger_time TIMESTAMPTZ DEFAULT now(), clear_time TIMESTAMPTZ, bg_ack_user TEXT, ack_time TIMESTAMPTZ, priority SMALLINT)`,
		`INSERT INTO users (username, password_hash, full_name, role, org_id, email) VALUES ('carlo', '-', 'Carlo Consulente', 'assessor', NULL, 'carlo@example.com')`)
	ctx := context.Background()
	db.MigrateAssessment(ctx, conn)
	for i := 0; i < 2; i++ {
		db.MigrateNIS2Incidents(ctx, conn)
		db.MigrateSIEM(ctx, conn)
	}
	return conn, &Store{DB: conn}
}

var (
	alice = Actor{UserID: 1, Username: "alice", Name: "Alice Rossi", Role: "admin"}
	bob   = Actor{UserID: 2, Username: "bob", Name: "Bob Bianchi", Role: "user"}
	eve   = Actor{UserID: 3, Username: "eve", Name: "Eve Verdi", Role: "admin"}
	carlo = Actor{UserID: 4, Username: "carlo", Name: "Carlo Consulente", Role: "assessor"}
)

func access(t *testing.T, st *Store, org int, a Actor, home *int) *Actor {
	t.Helper()
	if err := st.Access(context.Background(), org, &a, home); err != nil {
		t.Fatal(err)
	}
	return &a
}

func sp(s string) *string { return &s }

//nolint:gocyclo // one scenario, step by step
func TestIncidentLifecycle(t *testing.T) {
	conn, st := open(t)
	ctx := context.Background()
	one, two := 1, 2
	clock := time.Now().Add(-time.Minute).Truncate(time.Second)
	st.Now = func() time.Time { return clock }

	ad := access(t, st, 1, alice, &one)
	us := access(t, st, 1, bob, &one)
	if !ad.Manager || us.Manager || !us.Member {
		t.Fatalf("admin %+v, user %+v", ad, us)
	}
	if a := access(t, st, 1, eve, &two); a.Member {
		t.Fatal("another organization's administrator is a member")
	}
	// An assessor assigned to the organization sees no incident until the
	// organization puts it in its incident team.
	compliancetest.Exec(t, conn, `INSERT INTO assessment_assignments (org_id, user_id) VALUES (1, 4)`)
	if a := access(t, st, 1, carlo, nil); a.Member {
		t.Fatal("an assigned assessor reads the incidents")
	}
	if err := st.SetTeamMember(ctx, 1, 4, true, true, us); !errors.Is(err, ErrForbidden) {
		t.Errorf("a user edits the team: %v", err)
	}
	if err := st.SetTeamMember(ctx, 1, 3, true, true, ad); !errors.Is(err, ErrNotFound) {
		t.Errorf("another organization's user in the team: %v", err)
	}
	if err := st.SetTeamMember(ctx, 1, 4, true, true, ad); err != nil {
		t.Fatal(err)
	}
	co := access(t, st, 1, carlo, nil)
	if !co.Manager {
		t.Fatal("a security officer of the team does not manage")
	}

	// Settings: the identity the notifications carry.
	if _, err := st.SaveSettings(ctx, 1, &SettingsInput{EntityType: sp("vital")}, ad); !IsValidation(err) {
		t.Errorf("unknown entity type: %v", err)
	}
	hours := []int{6, 1}
	if _, err := st.SaveSettings(ctx, 1, &SettingsInput{LegalName: sp("Acme S.p.A."), EntityType: sp("important"), Sector: sp("Fabbricazione"),
		ACNCode: sp("IT-NIS-000123"), ContactName: sp("Ufficio sicurezza"), ContactEmail: sp("sec@acme.example"), CSIRTName: sp("Mario Rossi"),
		AlertHours: &hours}, ad); err != nil {
		t.Fatal(err)
	}

	// The operator reports; it cannot manage.
	aware := clock.Add(-23 * time.Hour)
	detected := aware.Add(-30 * time.Minute)
	x, err := st.Create(ctx, 1, &Input{Title: sp("PLC della linea 2 riprogrammato"), Status: sp("contained"), DetectedAt: &detected, AwareAt: &aware,
		Category: sp("intrusions"), Subcategory: sp("system-compromise")}, us)
	if err != nil {
		t.Fatal(err)
	}
	if x.Status != StatusOpen || x.Number[:9] != "INC-"+clock.Format("2006")+"-" || x.Reporter != "Bob Bianchi" {
		t.Errorf("reported: %s %s %s", x.Status, x.Number, x.Reporter)
	}
	if _, _, err = st.Update(ctx, 1, x.ID, &Input{Severity: sp("high")}, us); !errors.Is(err, ErrForbidden) {
		t.Errorf("a user updates: %v", err)
	}
	if _, err = st.Create(ctx, 1, &Input{Title: sp("x"), Category: sp("nope")}, us); !IsValidation(err) {
		t.Errorf("unknown category: %v", err)
	}
	if _, err = st.Create(ctx, 1, &Input{Title: sp("x"), DetectedAt: &aware, AwareAt: &detected}, us); !IsValidation(err) {
		t.Errorf("awareness before detection: %v", err)
	}
	cross, users := false, 0
	x, changed, err := st.Update(ctx, 1, x.ID, &Input{Severity: sp("high"), Status: sp("investigating"), Note: "analisi in corso",
		Description: sp("Il programma del PLC è stato modificato da una postazione non autorizzata"),
		Impact:      &Impact{Malicious: AnsYes, CrossBorder: &cross, UsersAffected: &users, ServicesDisrupted: "Linea 2 ferma", Geographic: "local"},
		IOCs:        &[]IOC{{Type: "ip", Value: "10.20.30.40", Note: "stazione di ingegneria"}},
		Assets:      &[]Asset{{Kind: "asset", Label: "PLC linea 2"}}}, co)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) < 5 || x.Severity != "high" || len(x.Assets) != 1 {
		t.Errorf("update: %v %+v", changed, x)
	}
	// Deadlines from awareness: 1 h to the early warning.
	if x.Next == nil || x.Next.Stage != StageEarlyWarning || *x.Next.RemainingSeconds != 3600 {
		t.Fatalf("next deadline: %+v", x.Next)
	}

	// Deadline warnings: the 6 h and 1 h thresholds both reached, one
	// warning (the 1 h); a second run sends nothing.
	var alerts []*Alert
	notify := func(_ context.Context, al *Alert) error { alerts = append(alerts, al); return nil }
	if _, err = st.RunDeadlines(ctx, nil, notify); err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 1 || alerts[0].Threshold != 1 || alerts[0].Stage != StageEarlyWarning || len(alerts[0].UserIDs) != 1 || alerts[0].UserIDs[0] != 4 {
		t.Fatalf("alerts: %+v", alerts)
	}
	if !strings.Contains(alerts[0].Subject(), "Pre-notifica") || !strings.Contains(alerts[0].Subject(), "entro 1 h") {
		t.Errorf("subject: %s", alerts[0].Subject())
	}
	if _, err = st.RunDeadlines(ctx, map[int]bool{}, notify); err != nil || len(alerts) != 1 {
		t.Errorf("second run: %d alerts, %v", len(alerts), err)
	}
	// The module off for the organization: no warning.
	clock = clock.Add(2 * time.Hour)
	if _, err = st.RunDeadlines(ctx, map[int]bool{1: true}, notify); err != nil || len(alerts) != 1 {
		t.Errorf("module off: %d alerts", len(alerts))
	}
	// Passed: the overdue warning.
	if _, err = st.RunDeadlines(ctx, nil, notify); err != nil || len(alerts) != 2 || alerts[1].Threshold != 0 {
		t.Fatalf("overdue: %+v %v", alerts, err)
	}
	if !strings.Contains(alerts[1].Subject(), "SCADUTA") {
		t.Errorf("overdue subject %s", alerts[1].Subject())
	}

	// Significance: answers and decision.
	if _, err = st.SetSignificance(ctx, 1, x.ID, &SignificanceInput{Answers: map[string]string{"bogus": "yes"}}, co); !IsValidation(err) {
		t.Errorf("unknown criterion: %v", err)
	}
	yes := true
	x, err = st.SetSignificance(ctx, 1, x.ID, &SignificanceInput{Answers: map[string]string{"op_disruption": AnsYes}, Significant: &yes,
		Rationale: "linea ferma"}, co)
	if err != nil {
		t.Fatal(err)
	}
	if x.Significant == nil || !*x.Significant || x.Significance.Suggestion.Verdict != "significant" || x.SignificanceBy != "Carlo Consulente" {
		t.Errorf("significance: %+v", x.Significance)
	}

	// The early warning, late, recorded as sent: frozen and in the audit trail.
	d, err := st.DraftOf(ctx, 1, x.ID, StageEarlyWarning, "it", us)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Complete {
		t.Errorf("draft incomplete: %v", d.Missing)
	}
	if _, err = st.Submit(ctx, 1, x.ID, &SubmitInput{Stage: StageEarlyWarning}, us); !errors.Is(err, ErrForbidden) {
		t.Errorf("a user records a submission: %v", err)
	}
	sent := clock.Add(-10 * time.Minute)
	r, err := st.Submit(ctx, 1, x.ID, &SubmitInput{Stage: StageEarlyWarning, SubmittedAt: &sent, Protocol: "CSIRT-2026-0042", IP: "192.0.2.1"}, co)
	if err != nil {
		t.Fatal(err)
	}
	if r.AuditSeq == nil || r.AuditHash == "" || r.Protocol != "CSIRT-2026-0042" {
		t.Errorf("report: %+v", r)
	}
	sr, err := st.GetReport(ctx, 1, x.ID, r.ID, us)
	if err != nil || !sr.Valid || !sr.InAudit || sr.Snapshot.Draft.Number != x.Number || sr.Snapshot.Submission.Protocol != "CSIRT-2026-0042" {
		t.Fatalf("stored report: %+v %v", sr, err)
	}
	if _, err = conn.ExecContext(ctx, `UPDATE incident_reports SET protocol = 'x' WHERE id = $1`, r.ID); err == nil {
		t.Error("a report changed")
	}
	x, _ = st.Get(ctx, 1, x.ID, us)
	ew := find(x.Deadlines, StageEarlyWarning)
	if ew.State != DeadlineLate || x.Next.Stage != StageNotification {
		t.Errorf("after the early warning: %s, next %s", ew.State, x.Next.Stage)
	}
	if _, _, err = st.Update(ctx, 1, x.ID, &Input{AwareAt: &detected}, co); !IsState(err) {
		t.Errorf("awareness changed after a report: %v", err)
	}
	if err = st.Delete(ctx, 1, x.ID, ad); !IsState(err) {
		t.Errorf("an incident with reports deleted: %v", err)
	}
	// Behind the database's back: found.
	compliancetest.Exec(t, conn, `ALTER TABLE incident_reports DISABLE TRIGGER incident_reports_append_only`,
		`UPDATE incident_reports SET content = replace(content, 'CSIRT-2026-0042', 'CSIRT-2026-9999')`,
		`ALTER TABLE incident_reports ENABLE TRIGGER incident_reports_append_only`)
	if sr, _ := st.GetReport(ctx, 1, x.ID, r.ID, us); sr.Valid {
		t.Error("a changed snapshot verifies")
	}
	var auditHash string
	if err = conn.QueryRowContext(ctx, `SELECT details->>'sha256' FROM audit_logs WHERE action = 'incident.report.submit'`).Scan(&auditHash); err != nil || auditHash != r.SHA256 {
		t.Errorf("audit record: %s %v", auditHash, err)
	}

	// Response actions: the owner moves its status, nothing else.
	act, err := st.SaveAction(ctx, 1, x.ID, 0, &ActionInput{Phase: sp("containment"), Title: sp("Isolare la stazione di ingegneria"), OwnerID: &bob.UserID}, co)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.SaveAction(ctx, 1, x.ID, act.ID, &ActionInput{Title: sp("altro")}, us); !errors.Is(err, ErrForbidden) {
		t.Errorf("the owner retitles: %v", err)
	}
	if a2, serr := st.SaveAction(ctx, 1, x.ID, act.ID, &ActionInput{Status: sp("done")}, us); serr != nil || a2.Status != "done" || a2.DoneAt == nil {
		t.Errorf("the owner closes: %+v %v", a2, serr)
	}
	var src string
	_ = conn.QueryRowContext(ctx, `SELECT source FROM remediation_actions WHERE id = $1`, act.ID).Scan(&src)
	if src != "incident" {
		t.Errorf("action source %q", src)
	}

	// Evidence.
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	e1, err := st.AddEvidence(ctx, 1, x.ID, "hmi.png", png, "schermata", "c-1", us)
	if err != nil {
		t.Fatal(err)
	}
	if e2, _ := st.AddEvidence(ctx, 1, x.ID, "hmi.png", png, "", "c-1", us); e2.ID != e1.ID {
		t.Error("a retried upload stored twice")
	}
	if _, err = st.AddEvidence(ctx, 1, x.ID, "x.html", []byte("<html><script>"), "", "", us); !IsValidation(err) {
		t.Errorf("HTML accepted: %v", err)
	}
	if e3, eerr := st.AddEvidence(ctx, 1, x.ID, "capture.pcap", []byte{0xd4, 0xc3, 0xb2, 0xa1, 2, 0, 4, 0}, "", "", us); eerr != nil || e3.ContentType != "application/octet-stream" {
		t.Errorf("pcap: %+v %v", e3, eerr)
	}

	// From an alarm: the context carried, once.
	compliancetest.Exec(t, conn, `INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, value_at_trigger, priority)
		VALUES (2, 'ACTIVE', 'HIGH', 'critical', 'Scrittura non autorizzata sul PLC', 99, 1), (4, 'ACTIVE', 'HIGH', 'critical', 'rival', 1, 1)`)
	ai, created, err := st.FromAlarm(ctx, 1, 1, nil, us)
	if err != nil || !created {
		t.Fatalf("from alarm: %v %v", created, err)
	}
	if ai.Source != "alarm" || ai.AlarmEventID == nil || ai.SourceRef["tag"] != "cottura" || ai.Severity != "high" || len(ai.Assets) != 2 {
		t.Errorf("alarm context: %+v", ai)
	}
	if again, created, ferr := st.FromAlarm(ctx, 1, 1, nil, us); ferr != nil || created || again.ID != ai.ID {
		t.Errorf("second time: %v %v", created, ferr)
	}
	if _, _, err = st.FromAlarm(ctx, 1, 2, nil, us); !errors.Is(err, ErrNotFound) {
		t.Errorf("another organization's alarm: %v", err)
	}

	// A drill: deadlines run, KPIs leave it out.
	drill := true
	dx, err := st.Create(ctx, 1, &Input{Title: sp("Esercitazione ransomware"), Drill: &drill, Category: sp("malicious-code")}, co)
	if err != nil {
		t.Fatal(err)
	}
	if len(dx.Deadlines) == 0 {
		t.Error("a drill has no deadlines")
	}
	k, err := st.KPIs(ctx, 1, clock.Add(-48*time.Hour), clock.Add(time.Hour), us)
	if err != nil {
		t.Fatal(err)
	}
	if k.Total != 2 || k.Drills != 1 || k.Significant != 1 || k.Deadlines[StageEarlyWarning].Late != 1 {
		t.Errorf("KPIs: %+v %+v", k, k.Deadlines[StageEarlyWarning])
	}

	// The PDF of a draft and of the report sent, in both languages.
	svc := &reports.Service{DB: conn, Store: &reports.Store{DB: conn}}
	for _, c := range []struct {
		stage string
		rid   int64
		lang  string
		words []string
	}{
		{StageNotification, 0, "it", []string{"Notifica dell'incidente", x.Number, "IT-NIS-000123", "Bozza"}},
		{StageEarlyWarning, r.ID, "it", []string{"Pre-notifica", "CSIRT-2026-0042", "Inviata il"}},
		{StageFinal, 0, "en", []string{"Final report", "MISSING", "Early warning"}},
	} {
		def := TemplateFor(x.ID, c.stage, c.rid, c.lang)
		g, err := svc.Generate(ctx, 1, def, reports.PeriodCustom, clock.Add(-time.Hour), clock, time.UTC, []string{"pdf"})
		if err != nil {
			t.Fatal(err)
		}
		if len(g.Files["pdf"]) < 1000 {
			t.Errorf("%s pdf: %d bytes", c.stage, len(g.Files["pdf"]))
		}
		var text strings.Builder
		for _, b := range g.Doc.Blocks {
			text.WriteString(b.Title + " " + b.Text)
			for _, tb := range b.Tables {
				for _, row := range tb.Rows {
					for _, cell := range row {
						text.WriteString(" " + cell.Text)
					}
				}
			}
		}
		for _, w := range c.words {
			if !strings.Contains(text.String(), w) {
				t.Errorf("%s/%s: %q missing", c.stage, c.lang, w)
			}
		}
	}

	// Another organization reaches none of it.
	ev := access(t, st, 2, eve, &two)
	if _, err := st.Get(ctx, 2, x.ID, ev); !errors.Is(err, ErrNotFound) {
		t.Errorf("rival reads: %v", err)
	}
	if list, _ := st.List(ctx, 2, Filter{}, ev); len(list) != 0 {
		t.Errorf("rival lists %d", len(list))
	}
	if _, err := st.Submit(ctx, 2, x.ID, &SubmitInput{Stage: StageNotification}, ev); !errors.Is(err, ErrNotFound) {
		t.Errorf("rival submits: %v", err)
	}
	// The export carries everything as JSON.
	raw, _ := json.Marshal(x)
	if !strings.Contains(string(raw), `"next_deadline"`) {
		t.Errorf("JSON: %s", raw[:120])
	}
	// The organization goes with its incidents (and its append-only reports).
	compliancetest.Exec(t, conn, `DELETE FROM incidents WHERE org_id = 1 AND id = `+itoa64(dx.ID))
}

func itoa64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
