package nis2

import (
	"context"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/db"
)

func bp(b bool) *bool { return &b }

// Against Postgres: an incident that is nothing for NIS2 but breached
// personal data is warned about and notified; an incident open for months is
// warned about every month, once.
//
//nolint:gocyclo // one scenario, step by step
func TestPersonalDataAndMonthlyWarnings(t *testing.T) {
	conn, st := open(t)
	ctx := context.Background()
	one := 1
	clock := time.Now().Add(-time.Minute).Truncate(time.Second)
	st.Now = func() time.Time { return clock }
	ad := access(t, st, 1, alice, &one)
	var got []Alert
	run := func() []Alert {
		t.Helper()
		got = nil
		if _, err := st.RunDeadlines(ctx, nil, func(_ context.Context, al *Alert) error { got = append(got, *al); return nil }); err != nil {
			t.Fatal(err)
		}
		return got
	}

	levels := []ServiceLevel{{Name: "Linea 2", Measure: "fermo", Threshold: "oltre 30 minuti"}, {Kind: "access", Name: "Amministratori", Threshold: "fuori orario"}}
	s, err := st.SaveSettings(ctx, 1, &SettingsInput{CSIRTName: sp("Mario Rossi"), DPOContact: sp("dpo@acme.example"), ServiceLevels: &levels}, ad)
	if err != nil || s.CSIRTName != "Mario Rossi" || s.DPOContact != "dpo@acme.example" || len(s.ServiceLevels) != 2 || s.ServiceLevels[0].Kind != "service" {
		t.Fatalf("settings %+v (%v)", s, err)
	}
	// Saving something else keeps them.
	if s, err = st.SaveSettings(ctx, 1, &SettingsInput{Sector: sp("Fabbricazione")}, ad); err != nil || len(s.ServiceLevels) != 2 || s.CSIRTName == "" {
		t.Fatalf("settings lost: %+v (%v)", s, err)
	}

	// A stolen laptop: not significant, personal data on it.
	aware := clock.Add(-71*time.Hour - 30*time.Minute)
	x, err := st.Create(ctx, 1, &Input{Title: sp("Portatile rubato"), DetectedAt: &aware, AwareAt: &aware}, ad)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.SetSignificance(ctx, 1, x.ID, &SignificanceInput{Significant: bp(false), Rationale: "nessun servizio toccato"}, ad); err != nil {
		t.Fatal(err)
	}
	if n := len(run()); n != 0 {
		t.Fatalf("%d warnings for an incident with nothing to notify", n)
	}
	if x, _, err = st.Update(ctx, 1, x.ID, &Input{Impact: &Impact{PersonalData: AnsYes, PersonalDataNote: "42 cedolini"}}, ad); err != nil {
		t.Fatal(err)
	}
	if x.Next == nil || x.Next.Stage != StageGDPR {
		t.Fatalf("next: %+v", x.Next)
	}
	if w := run(); len(w) != 1 || w[0].Stage != StageGDPR || w[0].Threshold != 1 {
		t.Fatalf("warnings %+v", w)
	}
	if _, err = st.Submit(ctx, 1, x.ID, &SubmitInput{Stage: StageNotification}, ad); !IsState(err) {
		t.Errorf("a CSIRT notification of an incident judged not significant: %v", err)
	}
	r, err := st.Submit(ctx, 1, x.ID, &SubmitInput{Stage: StageGDPR, Protocol: "GPDP-1"}, ad)
	if err != nil || r.Channel != "garante_portal" {
		t.Fatalf("submit: %+v (%v)", r, err)
	}
	if x, err = st.Get(ctx, 1, x.ID, ad); err != nil || x.Significant == nil || *x.Significant || x.Next != nil {
		t.Errorf("after the Garante: significant %v, next %+v (%v)", x.Significant, x.Next, err)
	}
	later := clock
	if _, _, err = st.Update(ctx, 1, x.ID, &Input{Impact: &Impact{PersonalData: AnsYes, PersonalDataAwareAt: &later}}, ad); !IsState(err) {
		t.Errorf("the clock of a breach already notified was moved: %v", err)
	}

	// An undecided incident told to the Garante stays undecided.
	y, err := st.Create(ctx, 1, &Input{Title: sp("Accesso all'anagrafica"), Impact: &Impact{PersonalData: AnsYes}, DetectedAt: &clock, AwareAt: &clock}, ad)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.Submit(ctx, 1, y.ID, &SubmitInput{Stage: StageGDPR}, ad); err != nil {
		t.Fatal(err)
	}
	if y, err = st.Get(ctx, 1, y.ID, ad); err != nil || y.Significant != nil {
		t.Errorf("significant %v (%v)", y.Significant, err)
	}
	// Judged not significant although the Garante was told: allowed.
	if _, err = st.SetSignificance(ctx, 1, y.ID, &SignificanceInput{Significant: bp(false)}, ad); err != nil {
		t.Error(err)
	}

	// Four months of ransomware: nobody looked, then the module does.
	start := clock.AddDate(0, -4, -10)
	z, err := st.Create(ctx, 1, &Input{Title: sp("Ransomware"), Status: sp("investigating"), DetectedAt: &start, AwareAt: &start}, ad)
	if err != nil {
		t.Fatal(err)
	}
	real := clock
	for _, sb := range []SubmitInput{{Stage: StageEarlyWarning}, {Stage: StageNotification}} {
		at := start.Add(20 * time.Hour)
		sb.SubmittedAt = &at
		if _, err = st.Submit(ctx, 1, z.ID, &sb, ad); err != nil {
			t.Fatal(err)
		}
	}
	w := run()
	if len(w) != 1 || w[0].Stage != StageProgress || w[0].Threshold != 0 || w[0].StageName != "Relazione mensile sui progressi" {
		t.Fatalf("months missed together: %d warnings %+v", len(w), w)
	}
	if n := len(run()); n != 0 {
		t.Errorf("%d warnings repeated", n)
	}
	if _, err = st.Submit(ctx, 1, z.ID, &SubmitInput{Stage: StageProgress}, ad); err != nil {
		t.Fatal(err)
	}
	if z, err = st.Get(ctx, 1, z.ID, ad); err != nil || z.Next == nil || z.Next.Stage != StageProgress || !z.Next.DueAt.After(real) {
		t.Fatalf("after the report: next %+v (%v)", z.Next, err)
	}
	// And the next month warns again.
	clock = z.Next.DueAt.Add(-30 * time.Minute)
	if w = run(); len(w) != 1 || w[0].Stage != StageProgress || w[0].Threshold != 1 {
		t.Errorf("the next month: %+v", w)
	}

	// A database of the release before: the stage check is widened once.
	compliancetest.Exec(t, conn, `ALTER TABLE incident_reports DROP CONSTRAINT incident_reports_stage_check`,
		`DELETE FROM incident_reports WHERE stage = 'gdpr'`,
		`ALTER TABLE incident_reports ADD CONSTRAINT incident_reports_stage_check CHECK (stage IN ('early_warning','notification','intermediate','final','progress'))`)
	db.MigrateNIS2Incidents(ctx, conn)
	if _, err = st.Submit(ctx, 1, y.ID, &SubmitInput{Stage: StageGDPR}, ad); err != nil {
		t.Errorf("after an upgrade: %v", err)
	}
}

// Closing does not end what has to be sent, and an incident that starts again
// is not over.
func TestClosedAndReopenedIncidents(t *testing.T) {
	_, st := open(t)
	ctx := context.Background()
	one := 1
	clock := time.Now().Add(-time.Minute).Truncate(time.Second)
	st.Now = func() time.Time { return clock }
	ad := access(t, st, 1, alice, &one)
	stages := func(id int64) map[string]int {
		t.Helper()
		got := map[string]int{}
		if _, err := st.RunDeadlines(ctx, nil, func(_ context.Context, al *Alert) error {
			if al.IncidentID == id {
				got[al.Stage]++
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return got
	}
	aware := clock.Add(-60 * time.Hour)
	x, err := st.Create(ctx, 1, &Input{Title: sp("Portatile rubato"), DetectedAt: &aware, AwareAt: &aware, Impact: &Impact{PersonalData: AnsYes}}, ad)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.SetSignificance(ctx, 1, x.ID, &SignificanceInput{Significant: bp(false), Rationale: "nessun servizio"}, ad); err != nil {
		t.Fatal(err)
	}
	if x, _, err = st.Update(ctx, 1, x.ID, &Input{Status: sp(StatusClosed)}, ad); err != nil {
		t.Fatal(err)
	}
	if x.Next == nil || x.Next.Stage != StageGDPR {
		t.Errorf("closed with the Garante not told: next %+v", x.Next)
	}
	clock = clock.Add(20 * time.Hour)
	if got := stages(x.ID); got[StageGDPR] != 1 {
		t.Errorf("warnings of a closed incident: %v", got)
	}
	if _, err = st.Submit(ctx, 1, x.ID, &SubmitInput{Stage: StageGDPR}, ad); err != nil {
		t.Fatal(err)
	}
	if x, err = st.Get(ctx, 1, x.ID, ad); err != nil || x.Next != nil {
		t.Errorf("nothing is owed any more: %+v (%v)", x.Next, err)
	}

	// Recovered, then the malware comes back.
	start := clock.AddDate(0, -3, 0)
	y, err := st.Create(ctx, 1, &Input{Title: sp("Malware"), DetectedAt: &start, AwareAt: &start}, ad)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.SetSignificance(ctx, 1, y.ID, &SignificanceInput{Significant: bp(true), Rationale: "linea ferma"}, ad); err != nil {
		t.Fatal(err)
	}
	if y, _, err = st.Update(ctx, 1, y.ID, &Input{Status: sp(StatusRecovered)}, ad); err != nil || y.ResolvedAt == nil {
		t.Fatalf("recovered: %v (%v)", y.ResolvedAt, err)
	}
	if y, _, err = st.Update(ctx, 1, y.ID, &Input{Status: sp(StatusInvestigating)}, ad); err != nil || y.ResolvedAt != nil {
		t.Fatalf("back to work: resolved %v (%v)", y.ResolvedAt, err)
	}
	if find(y.Deadlines, StageProgress) == nil {
		t.Errorf("no monthly reports for an incident that is going on: %+v", y.Deadlines)
	}
}
