package assessment

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The life of an assessment against Postgres, with the Compliance pack's
// audit chain: create (an administrator, an assigned assessor; not a
// customer's user), answer (questions and zones checked, an older offline
// answer a conflict), evidence (types, idempotent uploads), submit, freeze
// (a snapshot chained to the organization's previous one and recorded in
// the audit trail, nothing written afterwards, a change behind the
// triggers' back found), re-assessment with carried answers and the delta,
// actions from the gaps (one per gap, the owner moves only its status),
// reports and exports, another organization reaching none of it.

func open(t *testing.T) (*sql.DB, *Store) {
	t.Helper()
	conn := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	db.MigrateAssessment(ctx, conn)
	db.MigrateAssessment(ctx, conn)
	for _, q := range []string{
		`INSERT INTO users (username, password_hash, full_name, role, org_id) VALUES ('carlo', '-', 'Carlo Consulente', 'assessor', NULL)`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	return conn, &Store{DB: conn}
}

var (
	alice = Actor{UserID: 1, Username: "alice", Name: "Alice Rossi", Role: "admin"}
	bob   = Actor{UserID: 2, Username: "bob", Name: "Bob Bianchi", Role: "user"}
	carlo = Actor{UserID: 4, Username: "carlo", Name: "Carlo Consulente", Role: RoleAssessor}
	eve   = Actor{UserID: 3, Username: "eve", Name: "Eve Verdi", Role: "admin"}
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
func TestAssessmentLifecycle(t *testing.T) {
	conn, st := open(t)
	ctx := context.Background()
	one, two := 1, 2

	// The role check now takes assessors; anything else is still refused.
	if _, err := conn.ExecContext(ctx, `UPDATE users SET role = 'auditor' WHERE id = 2`); err == nil {
		t.Error("an unknown role accepted")
	}

	// Who writes.
	ad := access(t, st, 1, alice, &one)
	cu := access(t, st, 1, bob, &one)
	if !ad.Writer || cu.Writer {
		t.Fatalf("admin writer %v, customer user writer %v", ad.Writer, cu.Writer)
	}
	if a := access(t, st, 1, carlo, nil); a.Writer {
		t.Fatal("an assessor not assigned writes")
	}
	if err := st.Assign(ctx, 1, 4, true, "alice"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an organization's admin assigns a user of another: %v", err)
	}
	if err := st.Assign(ctx, 1, 4, false, "root"); err != nil {
		t.Fatal(err)
	}
	as := access(t, st, 1, carlo, nil)
	if !as.Writer || access(t, st, 2, carlo, nil).Writer {
		t.Fatal("the assessor writes in the organization it is assigned to, and only there")
	}

	// Create: the customer's user may not; zones validated.
	in := &CreateInput{Title: "Assessment NIS2 2026", Frameworks: []string{"nis2", "iec62443_3_3"},
		Zones: []ZoneInput{{Name: "Cella robot", SLT: 2}, {Name: "Rete di controllo", SLT: 3}}, Scope: Scope{SiteIDs: []int{1}, Lines: []string{"Linea 1"}}}
	if _, err := st.Create(ctx, 1, in, cu); !errors.Is(err, ErrForbidden) {
		t.Fatalf("customer creates: %v", err)
	}
	bad := *in
	bad.Scope = Scope{SiteIDs: []int{2}}
	if _, err := st.Create(ctx, 1, &bad, as); !IsValidation(err) {
		t.Errorf("another organization's site in the scope: %v", err)
	}
	x, err := st.Create(ctx, 1, in, as)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(x.Number, "VA-") || len(x.Zones) != 2 || len(x.Frameworks) != 2 || x.Lead != "Carlo Consulente" || !x.CanWrite {
		t.Fatalf("created %+v", x)
	}
	zr, zc := x.Zones[0].ID, x.Zones[1].ID

	// Answers.
	yes, partial, no := ValueYes, ValuePartial, ValueNo
	m2 := 2
	res, err := st.SaveAnswers(ctx, 1, x.ID, []AnswerInput{
		{Framework: "nis2", QuestionID: "NIS2-GOV-01", Value: &no, Notes: sp("nessuna delibera")},
		{Framework: "nis2", QuestionID: "NIS2-A-02", Maturity: &m2},
		{Framework: "nis2", QuestionID: "NIS2-C-01", Value: &partial},
		{Framework: "iec62443_3_3", QuestionID: "SR1.1", ZoneID: zr, Value: &yes},
		{Framework: "iec62443_3_3", QuestionID: "SR5.1-RE2", ZoneID: zc, Value: &partial},
	}, as)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Saved) != 5 || res.Saved[1].Value != ValuePartial || res.Summary.Gaps != 4 {
		t.Errorf("saved %+v summary %+v", res.Saved, res.Summary)
	}
	for name, a := range map[string]AnswerInput{
		"unknown question":           {Framework: "nis2", QuestionID: "NIS2-ZZ", Value: &yes},
		"framework not chosen":       {Framework: "quickcheck", QuestionID: "QC-01", Value: &yes},
		"zone-scoped without zone":   {Framework: "iec62443_3_3", QuestionID: "SR1.1", Value: &yes},
		"above the zone's SL-T":      {Framework: "iec62443_3_3", QuestionID: "SR1.1-RE2", ZoneID: zr, Value: &yes},
		"zone of another assessment": {Framework: "iec62443_3_3", QuestionID: "SR1.1", ZoneID: 9999, Value: &yes},
		"bad value":                  {Framework: "nis2", QuestionID: "NIS2-GOV-01", Value: sp("maybe")},
	} {
		if _, err = st.SaveAnswers(ctx, 1, x.ID, []AnswerInput{a}, as); !IsValidation(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err = st.SaveAnswers(ctx, 1, x.ID, []AnswerInput{{Framework: "nis2", QuestionID: "NIS2-GOV-01", Value: &yes}}, cu); !errors.Is(err, ErrForbidden) {
		t.Errorf("customer answers: %v", err)
	}
	// An answer given offline before the stored one: a conflict, not applied.
	old := time.Now().Add(-time.Hour)
	res, err = st.SaveAnswers(ctx, 1, x.ID, []AnswerInput{{Framework: "nis2", QuestionID: "NIS2-GOV-01", Value: &yes, ClientAt: &old}}, ad)
	if err != nil || len(res.Conflicts) != 1 || res.Conflicts[0].Stored.Value != ValueNo {
		t.Fatalf("offline conflict: %v %+v", err, res)
	}

	// Evidence.
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	e, err := st.AddEvidence(ctx, 1, x.ID, &Evidence{Framework: "nis2", QuestionID: "NIS2-C-01", Filename: "../armadio.png", ClientID: "dev-1"}, png, as)
	if err != nil || e.ContentType != "image/png" || e.Filename != "armadio.png" || len(e.SHA256) != 64 {
		t.Fatalf("evidence %+v %v", e, err)
	}
	again, err := st.AddEvidence(ctx, 1, x.ID, &Evidence{Framework: "nis2", QuestionID: "NIS2-C-01", Filename: "armadio.png", ClientID: "dev-1"}, png, as)
	if err != nil || again.ID != e.ID {
		t.Errorf("the offline queue's retry made a second file: %v %v", again, err)
	}
	if _, err = st.AddEvidence(ctx, 1, x.ID, &Evidence{Filename: "x.html"}, []byte("<html><script>alert(1)</script>"), as); !IsValidation(err) {
		t.Errorf("html accepted: %v", err)
	}
	ans, _ := st.Answers(ctx, 1, x.ID)
	if ans[AnswerKey("nis2", "NIS2-C-01", 0)].Evidence != 1 {
		t.Error("evidence not counted on its answer")
	}
	if _, err = st.AddComment(ctx, 1, x.ID, &Comment{Framework: "nis2", QuestionID: "NIS2-GOV-01", Body: "Il CdA si riunisce a marzo"}, cu); err != nil {
		t.Errorf("customer comments: %v", err)
	}

	// Another organization sees nothing.
	if _, err = st.Get(ctx, 2, x.ID, access(t, st, 2, eve, &two)); !errors.Is(err, ErrNotFound) {
		t.Errorf("org 2 reads org 1's assessment: %v", err)
	}
	if list, _ := st.List(ctx, 2, ListFilter{}, &eve); len(list) != 0 {
		t.Error("org 2 lists org 1's assessment")
	}
	if _, err = st.SaveAnswers(ctx, 2, x.ID, []AnswerInput{{Framework: "nis2", QuestionID: "NIS2-GOV-01", Value: &yes}}, access(t, st, 2, eve, &two)); !errors.Is(err, ErrNotFound) {
		t.Errorf("org 2 answers: %v", err)
	}

	// Submit, freeze.
	if _, err = st.Freeze(ctx, 1, x.ID, &FreezeInfo{Approval: Approval{Kind: "approval", By: "alice"}}, ad); !IsState(err) {
		t.Errorf("frozen without review: %v", err)
	}
	if _, err = st.Submit(ctx, 1, x.ID, as); err != nil {
		t.Fatal(err)
	}
	if _, err = st.SaveAnswers(ctx, 1, x.ID, []AnswerInput{{Framework: "nis2", QuestionID: "NIS2-GOV-01", Value: &yes}}, as); !IsState(err) {
		t.Errorf("answered under review: %v", err)
	}
	rec, author, err := st.SignRecord(ctx, 1, x.ID)
	if err != nil || author != 4 || rec.Gaps != 4 {
		t.Errorf("sign record %+v author %d %v", rec, author, err)
	}
	fz, err := st.Freeze(ctx, 1, x.ID, &FreezeInfo{Approval: Approval{Kind: "approval", By: "alice", Name: "Alice Rossi", Note: "ok"}}, ad)
	if err != nil {
		t.Fatal(err)
	}
	if fz.Status != StatusFrozen || fz.SnapshotHash == "" || fz.CanWrite {
		t.Fatalf("frozen %+v", fz)
	}
	snap, err := st.GetSnapshot(ctx, 1, x.ID)
	if err != nil || !snap.Valid || snap.PrevHash != GenesisHash || snap.AuditSeq == nil || snap.AuditHash == "" {
		t.Fatalf("snapshot %+v %v", snap, err)
	}
	var inAudit string
	if err = conn.QueryRowContext(ctx, `SELECT hash FROM audit_logs WHERE action = 'assessment.freeze' AND details->>'hash' = $1`, snap.Hash).Scan(&inAudit); err != nil || inAudit != snap.AuditHash {
		t.Errorf("the audit trail does not carry the snapshot: %v", err)
	}
	if _, err = conn.ExecContext(ctx, `UPDATE assessment_answers SET value = 'yes' WHERE assessment_id = $1`, x.ID); err == nil {
		t.Error("a frozen assessment's answer changed")
	}
	if _, err = conn.ExecContext(ctx, `INSERT INTO assessment_comments (assessment_id, org_id, body) VALUES ($1, 1, 'dopo')`, x.ID); err == nil {
		t.Error("a comment added to a frozen assessment")
	}
	if _, err = conn.ExecContext(ctx, `UPDATE assessments SET title = 'altro' WHERE id = $1`, x.ID); err == nil {
		t.Error("a frozen assessment's title changed")
	}
	if err = st.Delete(ctx, 1, x.ID); !IsState(err) {
		t.Errorf("a frozen assessment deleted: %v", err)
	}
	if s, verr := st.VerifySnapshots(ctx, 1); verr != nil || !s.Valid || s.Snapshots != 1 {
		t.Errorf("chain %+v %v", s, verr)
	}
	// The frozen figures are the snapshot's.
	r1, err := st.Score(ctx, 1, x.ID)
	if err != nil || r1.Overall.Compliance == nil || len(r1.Gaps) != 4 {
		t.Fatalf("frozen score %+v %v", r1, err)
	}

	// Re-assessment: carried answers, a new snapshot chained to the first.
	y, err := st.Reassess(ctx, 1, x.ID, as)
	if err != nil {
		t.Fatal(err)
	}
	if y.PreviousID == nil || *y.PreviousID != x.ID || len(y.Zones) != 2 || y.Summary.Answered != res2Answered(t, st, x.ID) {
		t.Fatalf("re-assessment %+v", y)
	}
	ya, _ := st.Answers(ctx, 1, y.ID)
	if a := ya[AnswerKey("nis2", "NIS2-GOV-01", 0)]; a == nil || !a.Carried || a.Value != ValueNo {
		t.Fatalf("carried answer %+v", a)
	}
	if _, err = st.SaveAnswers(ctx, 1, y.ID, []AnswerInput{{Framework: "nis2", QuestionID: "NIS2-GOV-01", Value: &yes}}, as); err != nil {
		t.Fatal(err)
	}
	d, err := st.DeltaOf(ctx, 1, y.ID)
	if err != nil || len(d.Improved) != 1 || d.Improved[0].QuestionID != "NIS2-GOV-01" || d.GapsAfter != 3 || d.PreviousNumber != x.Number {
		t.Fatalf("delta %+v %v", d, err)
	}
	if _, err = st.Submit(ctx, 1, y.ID, as); err != nil {
		t.Fatal(err)
	}
	if _, err = st.Freeze(ctx, 1, y.ID, &FreezeInfo{Approval: Approval{Kind: "approval", By: "carlo"}}, as); err != nil {
		t.Fatal(err)
	}
	s2, _ := st.GetSnapshot(ctx, 1, y.ID)
	if s2.PrevHash != snap.Hash {
		t.Errorf("the second snapshot does not chain to the first")
	}
	// Changed behind the trigger's back: found.
	for _, q := range []string{`ALTER TABLE assessment_snapshots DISABLE TRIGGER assessment_snapshots_append_only`,
		fmt.Sprintf(`UPDATE assessment_snapshots SET content = replace(content, '"value":"no"', '"value":"yes"') WHERE id = %d`, snap.ID)} {
		if _, err = conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if s, _ := st.VerifySnapshots(ctx, 1); s.Valid || s.Break == nil || s.Break.Kind != "hash_mismatch" || s.Break.SnapshotID != snap.ID {
		t.Errorf("a changed snapshot not found: %+v", s)
	}

	// Actions from the gaps of the re-assessment: the one chosen, then all.
	scored, err := st.Score(ctx, 1, y.ID)
	if err != nil || len(scored.Gaps) != 3 {
		t.Fatalf("gaps %+v %v", scored, err)
	}
	key := AnswerKey(scored.Gaps[0].Framework, scored.Gaps[0].QuestionID, scored.Gaps[0].ZoneID)
	if _, err = st.ActionsFromGaps(ctx, 1, y.ID, &GapActionsInput{Keys: []string{key, "none|none|0"}}, as); !IsValidation(err) {
		t.Errorf("a gap that is not there: %v", err)
	}
	chosen, err := st.ActionsFromGaps(ctx, 1, y.ID, &GapActionsInput{Keys: []string{key}, OwnerID: &bob.UserID}, as)
	if err != nil || len(chosen) != 1 || chosen[0].QuestionID != scored.Gaps[0].QuestionID {
		t.Fatalf("one gap chosen: %+v %v", chosen, err)
	}
	acts, err := st.ActionsFromGaps(ctx, 1, y.ID, &GapActionsInput{OwnerID: &bob.UserID}, as)
	if err != nil || len(acts) != 3 || acts[0].Owner != "Bob Bianchi" || acts[0].DueAt == nil {
		t.Fatalf("actions %+v %v", acts, err)
	}
	again2, _ := st.ActionsFromGaps(ctx, 1, y.ID, &GapActionsInput{}, as)
	if len(again2) != 3 || again2[0].ID != acts[0].ID {
		t.Error("a gap got a second action")
	}
	done := ActionDone
	if a, uerr := st.UpdateAction(ctx, 1, acts[0].ID, &ActionInput{Status: &done, Notes: sp("fatto")}, cu); uerr != nil || a.Status != ActionDone || a.DoneAt == nil {
		t.Errorf("the owner closes its action: %v %+v", uerr, a)
	}
	if _, err = st.UpdateAction(ctx, 1, acts[0].ID, &ActionInput{Title: sp("altro")}, cu); !errors.Is(err, ErrForbidden) {
		t.Errorf("the owner retitles: %v", err)
	}
	if _, err = st.GetAction(ctx, 2, acts[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("org 2 reads org 1's action: %v", err)
	}
	if _, err = st.ActionsFromGaps(ctx, 1, y.ID, &GapActionsInput{OwnerID: &eve.UserID}, as); !IsValidation(err) {
		t.Errorf("another organization's user as owner: %v", err)
	}

	// Dashboard: the actions of an incident are the incident's, here as in
	// the list.
	db.MigrateNIS2Incidents(ctx, conn)
	if _, err = conn.ExecContext(ctx, `INSERT INTO remediation_actions (org_id, source, title) VALUES (1, 'incident', 'Cambiare le password')`); err != nil {
		t.Fatal(err)
	}
	dash, err := st.Dashboard(ctx, []int{1, 2})
	if err != nil || len(dash) != 2 || dash[0].Assessments != 2 || len(dash[0].Trend) != 2 || dash[0].OpenActions != 2 || dash[1].Assessments != 0 {
		t.Errorf("dashboard %+v %v", dash, err)
	}

	// Reports through the registry, and the exports.
	svc := &reports.Service{DB: conn, Store: &reports.Store{DB: conn}}
	for _, key := range []string{TemplateExecutive, TemplateTechnical} {
		for _, lang := range []string{"it", "en"} {
			def, _ := TemplateFor(key, y, lang)
			g, gerr := svc.Generate(ctx, 1, def, reports.PeriodCustom, time.Now().Add(-time.Hour), time.Now(), time.UTC, []string{"pdf", "xlsx"})
			if gerr != nil {
				t.Fatalf("%s %s: %v", key, lang, gerr)
			}
			if dir := os.Getenv("ASSESSMENT_REPORT_DIR"); dir != "" {
				_ = os.WriteFile(filepath.Join(dir, key+"-"+lang+".pdf"), g.Files["pdf"], 0o600)
			}
			if !bytes.HasPrefix(g.Files["pdf"], []byte("%PDF")) || len(g.Doc.Blocks) < 6 {
				t.Errorf("%s %s: %d blocks", key, lang, len(g.Doc.Blocks))
			}
			for _, b := range g.Doc.Blocks {
				if strings.Contains(b.Text, "not found") || strings.Contains(b.Text, "non trovato") {
					t.Errorf("%s: block %q has no data", key, b.Title)
				}
			}
		}
	}
	xp, err := st.BuildExport(ctx, 1, y.ID, "en")
	if err != nil || xp.Snapshot == nil || xp.Delta == nil || len(xp.Questions) < 100 || len(xp.Actions) != 3 {
		t.Fatalf("export %v", err)
	}
	if csv := string(AnswersCSV(xp)); !strings.Contains(csv, "NIS2-GOV-01") || !strings.Contains(csv, "Cella robot") {
		t.Error("answers CSV")
	}
	if csv := string(GapsCSV(xp)); strings.Count(csv, "\n") != 4 {
		t.Errorf("gaps CSV:\n%s", csv)
	}
	raw, err := XLSX(xp)
	if err != nil {
		t.Fatal(err)
	}
	wb, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got := wb.GetSheetList(); len(got) < 6 {
		t.Errorf("sheets %v", got)
	}

	// The organization goes with its frozen assessments.
	if _, err := conn.ExecContext(ctx, `DELETE FROM organizations WHERE id = 1`); err != nil {
		t.Errorf("deleting the organization: %v", err)
	}
}

func res2Answered(t *testing.T, st *Store, id int64) int {
	t.Helper()
	r, err := st.Score(context.Background(), 1, id)
	if err != nil {
		t.Fatal(err)
	}
	return r.Overall.Answered
}

func TestCustomQuestionsInAssessments(t *testing.T) {
	_, st := open(t)
	ctx := context.Background()
	one := 1
	ad := access(t, st, 1, alice, &one)
	q := Question{ID: "C-VERN", Text: Text{It: "Il reparto verniciatura ha un piano di emergenza ATEX?"}}
	if _, err := st.SaveCustom(ctx, 1, 0, "quickcheck", true, &q, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveCustom(ctx, 1, 0, "quickcheck", true, &q, "alice"); !IsValidation(err) {
		t.Errorf("the same id twice: %v", err)
	}
	x, err := st.Create(ctx, 1, &CreateInput{Title: "QC", Frameworks: []string{"quickcheck"}}, ad)
	if err != nil {
		t.Fatal(err)
	}
	if x.Frameworks[0].Questions != 31 {
		t.Errorf("the custom question is not in the assessment: %d", x.Frameworks[0].Questions)
	}
	no := ValueNo
	if _, err = st.SaveAnswers(ctx, 1, x.ID, []AnswerInput{{Framework: "quickcheck", QuestionID: "C-VERN", Value: &no}}, ad); err != nil {
		t.Fatal(err)
	}
	// Another organization's assessments do not get it.
	two := 2
	y, err := st.Create(ctx, 2, &CreateInput{Title: "QC", Frameworks: []string{"quickcheck"}}, access(t, st, 2, eve, &two))
	if err != nil || y.Frameworks[0].Questions != 30 {
		t.Errorf("org 2 got org 1's question: %v", err)
	}
	// Deleting it later leaves the assessment's copy alone.
	list, _ := st.ListCustom(ctx, 1, "", false)
	if err := st.DeleteCustom(ctx, 1, list[0].ID); err != nil {
		t.Fatal(err)
	}
	r, _ := st.Score(ctx, 1, x.ID)
	if len(r.Gaps) != 1 || r.Gaps[0].QuestionID != "C-VERN" {
		t.Errorf("gaps %+v", r.Gaps)
	}
}

// The ACN baseline: an assessment copies the requirements of the
// organization's entity type — the one asked for, else the one of its NIS2
// profile, else important — keeps the choice, and its report counts the
// requirements met.
//
//nolint:gocyclo // one scenario, step by step
func TestACNBaselineAssessment(t *testing.T) {
	conn, st := open(t)
	ctx := context.Background()
	one, two := 1, 2
	al, ev := access(t, st, 1, alice, &one), access(t, st, 2, eve, &two)
	create := func(org int, a *Actor, entity string, fws ...string) *Assessment {
		t.Helper()
		x, err := st.Create(ctx, org, &CreateInput{Title: "Misure di base", Frameworks: fws, EntityType: entity}, a)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	check := func(what string, x *Assessment, entity string, questions int) {
		t.Helper()
		if f := x.Frameworks[0]; f.Key != "acn_base" || f.EntityType != entity || f.Questions != questions {
			t.Errorf("%s: %s, entity %q, %d questions; want %q, %d", what, f.Key, f.EntityType, f.Questions, entity, questions)
		}
	}

	// The incident module was never migrated: no profile to read.
	first := create(1, al, "", "acn_base", "nis2")
	check("no profile table", first, EntityImportant, 87)
	if f := first.Frameworks[1]; f.EntityType != "" || f.Measures != 0 || f.ScoreNote.It == "" {
		t.Errorf("nis2 depends on no entity type and says what its score is not: %+v", f)
	}
	if _, err := st.Create(ctx, 1, &CreateInput{Title: "x", Frameworks: []string{"acn_base"}, EntityType: "not_in_scope"}, al); !IsValidation(err) {
		t.Errorf("an entity type out of scope: %v", err)
	}

	db.MigrateNIS2Incidents(ctx, conn)
	set := func(org int, entity string) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, `INSERT INTO nis2_settings (org_id, entity_type) VALUES ($1, $2)
			ON CONFLICT (org_id) DO UPDATE SET entity_type = EXCLUDED.entity_type`, org, entity); err != nil {
			t.Fatal(err)
		}
	}
	check("nothing recorded", create(1, al, "", "acn_base"), EntityImportant, 87)
	set(1, "essential")
	check("another organization's profile", create(2, ev, "", "acn_base"), EntityImportant, 87)
	set(2, "not_in_scope")
	if e, err := st.EntityType(ctx, 2); err != nil || e != "" {
		t.Errorf("out of scope is no entity type: %q %v", e, err)
	}
	check("out of scope", create(2, ev, "", "acn_base"), EntityImportant, 87)
	check("the profile's", create(1, al, "", "acn_base"), EntityEssential, 116)
	check("chosen", create(1, al, "important", "acn_base"), EntityImportant, 87)

	// Only its own requirements are answered.
	if _, err := st.SaveAnswers(ctx, 1, first.ID, []AnswerInput{{Framework: "acn_base", QuestionID: "ACN-ID.AM-03-1", Value: sp(ValueYes)}}, al); err == nil {
		t.Error("a requirement of essential entities answered in an important entity's assessment")
	}
	if _, err := st.SaveAnswers(ctx, 1, first.ID, []AnswerInput{
		{Framework: "acn_base", QuestionID: "ACN-GV.OC-04-1", Value: sp(ValueYes)},
		{Framework: "acn_base", QuestionID: "ACN-GV.PO-01-1", Value: sp(ValuePartial)},
		{Framework: "acn_base", QuestionID: "ACN-ID.AM-01-1", Value: sp(ValueNo)},
	}, al); err != nil {
		t.Fatal(err)
	}

	// The report: measure, requirement, status, evidence, in the annex's
	// order, a long requirement whole over several rows.
	svc := &reports.Service{DB: conn, Store: &reports.Store{DB: conn}}
	generate := func(key string, x *Assessment) []reports.Block {
		t.Helper()
		def, _ := TemplateFor(key, x, "it")
		g, err := svc.Generate(ctx, 1, def, reports.PeriodCustom, time.Now().Add(-time.Hour), time.Now(), time.UTC, []string{"pdf", "xlsx"})
		if err != nil {
			t.Fatal(err)
		}
		if dir := os.Getenv("ASSESSMENT_REPORT_DIR"); dir != "" {
			_ = os.WriteFile(filepath.Join(dir, key+"-acn-"+x.Number+".pdf"), g.Files["pdf"], 0o600)
		}
		return g.Doc.Blocks
	}
	section := func(blocks []reports.Block) *reports.Block {
		for i := range blocks {
			if blocks[i].Type == SectionRequirements {
				return &blocks[i]
			}
		}
		return nil
	}
	b := section(generate(TemplateTechnical, first))
	if b == nil || len(b.Tables) != 1 {
		t.Fatal("no table of the requirements")
	}
	for _, want := range []string{"requisiti soddisfatti 1 su 87", "soggetti importanti", "In parte: 1; non soddisfatti: 1;", "da valutare: 84", "Non è una certificazione"} {
		if !strings.Contains(b.Text, want) {
			t.Errorf("the report does not say %q:\n%s", want, b.Text)
		}
	}
	rows, requirements, policy := b.Tables[0].Rows, 0, ""
	for _, r := range rows {
		if r[0].Text != "" {
			requirements++
		}
		if strings.HasPrefix(r[0].Text, "GV.PO-01") {
			policy = r[0].Text
		} else if r[0].Text != "" {
			policy = ""
		}
		if policy != "" && strings.Contains(r[1].Text, "p) risposta agli incidenti e ripristino.") {
			policy = "whole"
			break
		}
	}
	if policy != "whole" {
		t.Error("the sixteen areas of GV.PO-01 are cut")
	}
	if !strings.HasPrefix(rows[0][0].Text, "GV.OC-04\n") || rows[0][2].Text != "Soddisfatto" || requirements == 0 {
		t.Errorf("first row %+v", rows[0])
	}
	if b = section(generate(TemplateExecutive, first)); b == nil || len(b.Tables[0].Rows) != 17 {
		t.Errorf("the summary has one row per category: %+v", b)
	}
	if section(generate(TemplateTechnical, create(1, al, "", "nis2"))) != nil {
		t.Error("the requirements section in the report of an assessment without them")
	}
	if xp, err := st.BuildExport(ctx, 1, first.ID, "it"); err != nil || !strings.Contains(xp.Executive, "requisiti soddisfatti 1 su 87") ||
		!strings.Contains(xp.Executive, "non misura il rispetto delle misure di sicurezza di base ACN") {
		t.Errorf("executive summary: %v %+v", err, xp)
	}

	// The organization is now an essential entity: the next assessment asks
	// for the 116 requirements and carries the answers given.
	next, err := st.Reassess(ctx, 1, first.ID, al)
	if err != nil {
		t.Fatal(err)
	}
	check("re-assessed", next, EntityEssential, 116)
	_, _, answers, err := st.Load(ctx, 1, next.ID)
	if a := answers[AnswerKey("acn_base", "ACN-GV.OC-04-1", 0)]; err != nil || a == nil || !a.Carried || a.Value != ValueYes {
		t.Errorf("answer not carried: %+v %v", a, err)
	}
	set(1, "")
	if next, err = st.Reassess(ctx, 1, next.ID, al); err != nil {
		t.Fatal(err)
	}
	check("nothing recorded, the previous one's", next, EntityEssential, 116)

	// Evidence links only of modules that are on.
	fws, _, _, err := st.Load(ctx, 1, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	on := st.EvidenceModules(ctx, 1, fws)
	if !slices.Contains(on, "ot_assets") || slices.Contains(on, "") {
		t.Errorf("evidence modules %v", on)
	}
	if _, err = conn.ExecContext(ctx, `INSERT INTO organization_modules (org_id, module_key, enabled) VALUES (1, 'ot_assets', false)`); err != nil {
		t.Fatal(err)
	}
	if on = st.EvidenceModules(ctx, 1, fws); slices.Contains(on, "ot_assets") {
		t.Error("a module switched off still offers its evidence")
	}
	if on = st.EvidenceModules(ctx, 2, fws); !slices.Contains(on, "ot_assets") {
		t.Error("another organization lost its module")
	}
}
