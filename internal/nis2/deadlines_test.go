package nis2

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func find(ds []Deadline, stage string) *Deadline {
	for i := range ds {
		if ds[i].Stage == stage {
			return &ds[i]
		}
	}
	return nil
}

// 24 h and 72 h are elapsed time from awareness: across the night the
// clocks go back (Europe/Rome, last Sunday of October) the wall clock of
// the deadline moves by an hour, the instant does not.
func TestTimelineHoursAcrossDST(t *testing.T) {
	rome := mustLoc(t, "Europe/Rome")
	aware := time.Date(2026, 10, 24, 10, 0, 0, 0, rome) // CEST, the day before the change
	ds := Timeline(&TimelineInput{AwareAt: aware, Loc: rome, Now: aware.Add(time.Hour)})
	ew, nt := find(ds, StageEarlyWarning), find(ds, StageNotification)
	if !ew.DueAt.Equal(aware.Add(24 * time.Hour)) {
		t.Errorf("early warning due %v", ew.DueAt)
	}
	if got := ew.DueAt.In(rome).Format("2006-01-02 15:04 MST"); got != "2026-10-25 09:00 CET" {
		t.Errorf("early warning wall clock %s, want 09:00 CET (24 elapsed hours over the change)", got)
	}
	if got := nt.DueAt.In(rome).Format("2006-01-02 15:04 MST"); got != "2026-10-27 09:00 CET" {
		t.Errorf("notification wall clock %s", got)
	}
	if ew.State != DeadlinePending || *ew.RemainingSeconds != 23*3600 {
		t.Errorf("early warning %s, %d s left", ew.State, *ew.RemainingSeconds)
	}
	// Spring forward: 2026-03-29 02:00 → 03:00.
	aware = time.Date(2026, 3, 28, 12, 30, 0, 0, rome)
	ds = Timeline(&TimelineInput{AwareAt: aware, Loc: rome, Now: aware})
	if got := find(ds, StageEarlyWarning).DueAt.In(rome).Format("15:04 MST"); got != "13:30 CEST" {
		t.Errorf("spring: early warning at %s", got)
	}
}

// One month is a calendar month on the organization's calendar, the same
// wall-clock time, clamped to the month's last day.
func TestAddMonths(t *testing.T) {
	rome := mustLoc(t, "Europe/Rome")
	ny := mustLoc(t, "America/New_York")
	cases := []struct {
		in   time.Time
		loc  *time.Location
		want string
	}{
		{time.Date(2026, 1, 31, 18, 0, 0, 0, rome), rome, "2026-02-28 18:00 CET"},
		{time.Date(2028, 1, 31, 18, 0, 0, 0, rome), rome, "2028-02-29 18:00 CET"},
		{time.Date(2026, 3, 15, 9, 0, 0, 0, rome), rome, "2026-04-15 09:00 CEST"}, // across spring forward: same wall clock
		{time.Date(2026, 10, 10, 23, 30, 0, 0, rome), rome, "2026-11-10 23:30 CET"},
		{time.Date(2026, 12, 31, 8, 0, 0, 0, rome), rome, "2027-01-31 08:00 CET"},
		{time.Date(2026, 5, 31, 12, 0, 0, 0, rome), rome, "2026-06-30 12:00 CEST"},
		// The same instant, two calendars: 31 Jan 23:30 in New York is
		// already 1 Feb in Rome.
		{time.Date(2026, 1, 31, 23, 30, 0, 0, ny), ny, "2026-02-28 23:30 EST"},
		{time.Date(2026, 1, 31, 23, 30, 0, 0, ny), rome, "2026-03-01 05:30 CET"},
	}
	for _, c := range cases {
		if got := AddMonths(c.in, 1, c.loc).In(c.loc).Format("2006-01-02 15:04 MST"); got != c.want {
			t.Errorf("AddMonths(%v, 1, %s) = %s, want %s", c.in, c.loc, got, c.want)
		}
	}
	if got := AddMonths(time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC), 1, nil); got.Day() != 28 {
		t.Errorf("nil location: %v", got)
	}
}

//nolint:gocyclo // one scenario, step by step
func TestTimelineStates(t *testing.T) {
	rome := mustLoc(t, "Europe/Rome")
	aware := time.Date(2026, 6, 1, 8, 0, 0, 0, rome)
	yes, no := true, false

	// Not significant: nothing to report.
	if ds := Timeline(&TimelineInput{AwareAt: aware, Significant: &no, Loc: rome, Now: aware}); len(ds) != 0 {
		t.Errorf("not significant: %v", ds)
	}

	// Early warning sent at 20 h (met), notification at 75 h (late),
	// intermediate not asked, final provisional until the notification
	// was sent, then a month from it.
	now := aware.Add(80 * time.Hour)
	in := &TimelineInput{AwareAt: aware, Significant: &yes, Loc: rome, Now: now,
		Submissions: []Submission{{StageEarlyWarning, aware.Add(20 * time.Hour)}}}
	ds := Timeline(in)
	if s := find(ds, StageEarlyWarning).State; s != DeadlineMet {
		t.Errorf("early warning %s", s)
	}
	if s := find(ds, StageNotification).State; s != DeadlineOverdue {
		t.Errorf("notification %s", s)
	}
	f := find(ds, StageFinal)
	if f.Provisional != true || f.DueAt == nil {
		t.Errorf("final before the notification: provisional %v", f.Provisional)
	}
	if in := find(ds, StageIntermediate); in.State != DeadlineWaiting || in.Required {
		t.Errorf("intermediate not asked: %s %v", in.State, in.Required)
	}
	if p := find(ds, StageProgress); p == nil || p.State != DeadlineCondition {
		t.Errorf("progress before its date while ongoing: %+v", p)
	}
	if nx := Next(ds); nx == nil || nx.Stage != StageNotification {
		t.Errorf("next: %+v", nx)
	}

	notif := aware.Add(75 * time.Hour)
	in.Submissions = append(in.Submissions, Submission{StageNotification, notif})
	ds = Timeline(in)
	if s := find(ds, StageNotification).State; s != DeadlineLate {
		t.Errorf("notification late: %s", s)
	}
	f = find(ds, StageFinal)
	want := AddMonths(notif, 1, rome)
	if f.Provisional || !f.DueAt.Equal(want) && f.State != DeadlineWaiting {
		t.Errorf("final: %+v (want %v)", f, want)
	}

	// Resolved before the month is out: the final report is due a month
	// after the notification, no progress report.
	resolved := aware.Add(10 * 24 * time.Hour)
	in.ResolvedAt = &resolved
	ds = Timeline(in)
	if p := find(ds, StageProgress); p != nil {
		t.Errorf("progress report although resolved in time: %+v", p)
	}
	if f := find(ds, StageFinal); !f.DueAt.Equal(want) || f.State != DeadlinePending {
		t.Errorf("final: %+v", f)
	}

	// Still ongoing a month after the notification: progress report then
	// (overdue now), final a month after handling ends.
	in.ResolvedAt = nil
	in.Now = want.Add(2 * time.Hour)
	ds = Timeline(in)
	p := find(ds, StageProgress)
	if p == nil || !p.DueAt.Equal(want) || p.State != DeadlineOverdue || !p.Required {
		t.Fatalf("progress: %+v", p)
	}
	if f := find(ds, StageFinal); f.DueAt != nil || f.State != DeadlineWaiting {
		t.Errorf("final while ongoing: %+v", f)
	}
	ended := want.Add(20 * 24 * time.Hour)
	in.ResolvedAt = &ended
	in.Now = ended
	in.Submissions = append(in.Submissions, Submission{StageProgress, want.Add(time.Hour)})
	ds = Timeline(in)
	if p := find(ds, StageProgress); p.State != DeadlineLate {
		t.Errorf("progress sent an hour late: %s", p.State)
	}
	if f := find(ds, StageFinal); !f.DueAt.Equal(AddMonths(ended, 1, rome)) {
		t.Errorf("final after handling: %v", f.DueAt)
	}

	// An intermediate report asked for by the CSIRT.
	due := aware.Add(5 * 24 * time.Hour)
	in.IntermediateDue = &due
	if x := find(Timeline(in), StageIntermediate); !x.Required || x.State != DeadlineOverdue {
		t.Errorf("intermediate asked: %+v", x)
	}
}

func TestDueThresholds(t *testing.T) {
	h := []int{1, 6, 24}
	cases := []struct {
		rem     time.Duration
		overdue bool
		want    string
	}{
		{30 * time.Hour, true, ""},
		{20 * time.Hour, true, "24"},
		{5 * time.Hour, true, "24,6"},
		{30 * time.Minute, true, "24,6,1"},
		{-time.Minute, true, "24,6,1,0"},
		{-time.Minute, false, "24,6,1"},
	}
	for _, c := range cases {
		var parts []string
		for _, x := range dueThresholds(c.rem, h, c.overdue) {
			parts = append(parts, strconv.Itoa(x))
		}
		if got := strings.Join(parts, ","); got != c.want {
			t.Errorf("%v: %s, want %s", c.rem, got, c.want)
		}
	}
}

func TestSuggest(t *testing.T) {
	all := func(v string) map[string]string {
		m := map[string]string{}
		for _, c := range Criteria {
			m[c.Key] = v
		}
		return m
	}
	if s := Suggest(all(AnsNo), false); s.Verdict != "not_significant" {
		t.Errorf("all no: %s", s.Verdict)
	}
	if s := Suggest(map[string]string{}, false); s.Verdict != "to_assess" || len(s.Unknown) == 0 {
		t.Errorf("nothing answered: %+v", s)
	}
	m := all(AnsNo)
	m["op_disruption"] = AnsYes
	if s := Suggest(m, false); s.Verdict != "significant" || s.Reasons[0] != "op_disruption" {
		t.Errorf("disruption: %+v", s)
	}
	m = all(AnsNo)
	m["ir_health"] = AnsYes
	if s := Suggest(m, false); s.Verdict != "to_assess" {
		t.Errorf("guidance alone decides: %+v", s)
	}
	// The essential entities' criterion is skipped for an important one.
	m = all(AnsNo)
	m["acn_essential_extra"] = AnsYes
	if s := Suggest(m, false); s.Verdict != "not_significant" {
		t.Errorf("essential-only criterion for an important entity: %+v", s)
	}
	if s := Suggest(m, true); s.Verdict != "significant" {
		t.Errorf("essential-only criterion for an essential entity: %+v", s)
	}
	// Every criterion has a reference, and the ACN ones name the determination
	// in force.
	for _, c := range Criteria {
		if c.Ref == "" || c.Text.It == "" || c.Text.En == "" {
			t.Errorf("criterion %s incomplete", c.Key)
		}
		if c.Group == "acn" && !strings.Contains(c.Ref, "379907/2025") {
			t.Errorf("criterion %s: %s", c.Key, c.Ref)
		}
	}
}

func TestTaxonomy(t *testing.T) {
	if err := DefaultTaxonomy.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := Taxonomy{Categories: []Category{{Key: "Bad Key", Name: Text{"a", "b"}}}, RootCauses: DefaultTaxonomy.RootCauses}
	if bad.Validate() == nil {
		t.Error("a bad key accepted")
	}
	dup := Taxonomy{Categories: []Category{{Key: "a", Name: Text{"a", "a"}}, {Key: "a", Name: Text{"a", "a"}}}, RootCauses: DefaultTaxonomy.RootCauses}
	if dup.Validate() == nil {
		t.Error("a duplicate accepted")
	}
	if ParseTaxonomy([]byte(`{"categories":[]}`)).Key != "enisa-rsit" {
		t.Error("an invalid stored taxonomy is not replaced by the default")
	}
	if _, ok := DefaultTaxonomy.Category("intrusions"); !ok {
		t.Error("RSIT intrusions missing")
	}
}

//nolint:gocyclo // one scenario, step by step
func TestDraftsAndKPIs(t *testing.T) {
	rome := mustLoc(t, "Europe/Rome")
	aware := time.Date(2026, 6, 1, 8, 0, 0, 0, rome)
	cross := false
	x := &Incident{ID: 7, OrgID: 1, Number: "INC-2026-0001", Title: "Ransomware sulla HMI", Severity: "high", Status: StatusInvestigating,
		Category: "malicious-code", Subcategory: "infected-system", DetectedAt: aware.Add(-time.Hour), AwareAt: aware,
		Impact: Impact{Malicious: AnsYes, CrossBorder: &cross, ServicesDisrupted: "Linea 2 ferma"},
		IOCs:   []IOC{{Type: "ip", Value: "203.0.113.9"}}}
	x.Deadlines = Timeline(&TimelineInput{AwareAt: aware, Loc: rome, Now: aware})
	st := &Settings{OrgName: "Acme", Taxonomy: &DefaultTaxonomy, Language: "it"}
	d := BuildDraft(&DraftInput{Incident: x, Settings: st, Stage: StageEarlyWarning, Lang: "it", Loc: rome, Now: aware})
	if d.Complete {
		t.Error("a draft without the entity's ACN code and description is complete")
	}
	missing := strings.Join(d.Missing, ",")
	for _, k := range []string{"acn_code", "entity_type", "summary", "contact", "csirt_referent"} {
		if !strings.Contains(missing, k) {
			t.Errorf("missing %s not reported (%s)", k, missing)
		}
	}
	if d.DueAt == nil || !d.DueAt.Equal(aware.Add(24*time.Hour)) {
		t.Errorf("draft deadline %v", d.DueAt)
	}
	st.ACNCode, st.EntityType, st.Sector, st.ContactName = "IT-NIS-000123", "important", "Fabbricazione", "Ufficio sicurezza"
	st.CSIRTName = "Mario Rossi"
	x.Description = "Cifratura dei file sulla HMI della linea 2"
	d = BuildDraft(&DraftInput{Incident: x, Settings: st, Stage: StageEarlyWarning, Lang: "it", Loc: rome, Now: aware})
	if !d.Complete {
		t.Errorf("still missing %v", d.Missing)
	}
	en := BuildDraft(&DraftInput{Incident: x, Settings: st, Stage: StageNotification, Lang: "en", Loc: rome, Now: aware})
	if en.StageName != "Incident notification" || en.Fields[0].Label != "Internal reference" {
		t.Errorf("English draft: %s / %s", en.StageName, en.Fields[0].Label)
	}
	var iocs string
	for _, f := range en.Fields {
		if f.Key == "iocs" {
			iocs = f.Value
		}
	}
	if !strings.Contains(iocs, "203.0.113.9") {
		t.Errorf("IoCs not carried: %q", iocs)
	}
	if final := BuildDraft(&DraftInput{Incident: x, Settings: st, Stage: StageFinal, Lang: "it", Loc: rome, Now: aware}); final.Complete {
		t.Error("a final report without root cause and measures is complete")
	}

	// KPIs leave drills out.
	drill := *x
	drill.Drill = true
	yes := true
	y := *x
	y.Significant = &yes
	y.Deadlines = Timeline(&TimelineInput{AwareAt: aware, Loc: rome, Now: aware.Add(30 * time.Hour), Significant: &yes,
		Submissions: []Submission{{StageEarlyWarning, aware.Add(2 * time.Hour)}}})
	k := ComputeKPIs([]Incident{y, drill}, aware, aware.Add(time.Hour))
	if k.Total != 1 || k.Drills != 1 || k.Significant != 1 || k.ByCategory["malicious-code"] != 1 {
		t.Errorf("KPIs: %+v", k)
	}
	if r := k.Deadlines[StageEarlyWarning].Rate; r == nil || *r != 100 {
		t.Errorf("early warnings met: %v", r)
	}
	if tn := k.TimeToNotify[StageEarlyWarning]; tn == nil || tn.Median != 120 {
		t.Errorf("time to early warning: %+v", tn)
	}
	if k.TimeToAware == nil || k.TimeToAware.Mean != 60 {
		t.Errorf("time to awareness: %+v", k.TimeToAware)
	}
}
