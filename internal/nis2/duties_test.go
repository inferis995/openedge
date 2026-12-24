package nis2

import (
	"strings"
	"testing"
	"time"
)

func all(ds []Deadline, stage string) []Deadline {
	var out []Deadline
	for _, d := range ds {
		if d.Stage == stage {
			out = append(out, d)
		}
	}
	return out
}

func states(ds []Deadline) string {
	var s []string
	for _, d := range ds {
		s = append(s, d.State)
	}
	return strings.Join(s, ",")
}

// art. 25 c. 5 lett. e) D.Lgs. 138/2024: a progress report every month while
// the incident is ongoing, and the final one a month after handling ends.
func TestProgressReportsEveryMonth(t *testing.T) {
	rome := mustLoc(t, "Europe/Rome")
	aware := time.Date(2026, 1, 10, 9, 0, 0, 0, rome)
	notif := time.Date(2026, 1, 12, 9, 0, 0, 0, rome)
	day := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 9, 0, 0, 0, rome) }
	sent := func(at ...time.Time) []Submission {
		out := []Submission{{StageEarlyWarning, aware.Add(time.Hour)}, {StageNotification, notif}}
		for _, a := range at {
			out = append(out, Submission{StageProgress, a})
		}
		return out
	}
	at := func(now time.Time, resolved *time.Time, progress ...time.Time) []Deadline {
		return Timeline(&TimelineInput{AwareAt: aware, ResolvedAt: resolved, Submissions: sent(progress...), Loc: rome, Now: now})
	}
	for _, c := range []struct {
		name     string
		now      time.Time
		resolved *time.Time
		progress []time.Time
		want     string
		next     time.Time // zero: nothing
	}{
		{"before the first date", day(2, 1), nil, nil, "condition", day(2, 12)},
		{"the first date passed", day(2, 13), nil, nil, "overdue,pending", day(2, 12)},
		// The report was sent: the next one is a month later, not never.
		{"first sent on time", day(2, 13), nil, []time.Time{day(2, 11)}, "met,pending", day(3, 12)},
		{"three months, two sent", day(4, 1), nil, []time.Time{day(2, 11), day(3, 11)}, "met,met,pending", day(4, 12)},
		{"three months, none after the first", day(4, 13), nil, []time.Time{day(2, 11)}, "met,overdue,overdue,pending", day(3, 12)},
		// One report says where things stand: it answers the months missed, late.
		{"two missed, one sent late", day(4, 13), nil, []time.Time{day(2, 11), day(4, 13)}, "met,late,late,pending", day(5, 12)},
		// Two in a month are not one for the next.
		{"two in the first month", day(2, 13), nil, []time.Time{day(2, 1), day(2, 11)}, "met,pending", day(3, 12)},
	} {
		ds := at(c.now, c.resolved, c.progress...)
		if got := states(all(ds, StageProgress)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		nx := Next(ds)
		if nx == nil || !nx.DueAt.Equal(c.next) {
			t.Errorf("%s: next %+v, want %v", c.name, nx, c.next)
		}
	}

	// Handling ended on 20 March: March's report was due, April's is not, and
	// the final one is due a month after.
	ended := day(3, 20)
	ds := at(day(4, 13), &ended, day(2, 11), day(3, 11))
	if got := states(all(ds, StageProgress)); got != "met,met" {
		t.Errorf("handling ended: %s", got)
	}
	if f := find(ds, StageFinal); !f.DueAt.Equal(day(4, 20)) || f.State != DeadlinePending {
		t.Errorf("final: %+v", f)
	}
	// Months on the calendar from the notification, not from one another: the
	// 31st comes back after February.
	n31 := time.Date(2026, 1, 31, 9, 0, 0, 0, rome)
	ds = Timeline(&TimelineInput{AwareAt: n31.Add(-time.Hour), Loc: rome, Now: day(4, 1), Submissions: []Submission{{StageNotification, n31}}})
	var days []string
	for _, d := range all(ds, StageProgress) {
		days = append(days, d.DueAt.In(rome).Format("01-02"))
	}
	if got := strings.Join(days, " "); got != "02-28 03-31 04-30" {
		t.Errorf("month ends: %s", got)
	}
	// An incident nobody ever closed does not list deadlines for ever.
	if n := len(all(at(aware.AddDate(40, 0, 0), nil), StageProgress)); n != maxProgressReports {
		t.Errorf("%d progress deadlines after 40 years", n)
	}
}

func TestOneWarningForMonthsMissedTogether(t *testing.T) {
	ds := []Deadline{{Stage: StageProgress, State: DeadlineOverdue}, {Stage: StageProgress, State: DeadlineOverdue},
		{Stage: StageProgress, State: DeadlinePending}, {Stage: StageGDPR, State: DeadlineOverdue}}
	if i := latestOverdue(ds, StageProgress); i != 1 {
		t.Errorf("latest overdue progress report: %d", i)
	}
	if i := latestOverdue(ds, StageFinal); i != -1 {
		t.Errorf("no such stage: %d", i)
	}
}

func TestDuties(t *testing.T) {
	aware := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)
	yes, no := true, false
	for _, c := range []struct {
		name        string
		pd, rec     string
		significant *bool
		sent        []Submission
		gdpr, recip string // states, "" = not listed
	}{
		{"nothing answered", "", "", nil, nil, DeadlineCondition, DeadlineCondition},
		{"not significant, nothing answered", "", "", &no, nil, DeadlineCondition, ""},
		// Personal data do not depend on NIS2.
		{"not significant, personal data", AnsYes, "", &no, nil, DeadlinePending, ""},
		{"not significant, not known yet", AnsUnknown, "", &no, nil, DeadlineCondition, ""},
		{"significant, both", AnsYes, AnsYes, &yes, nil, DeadlinePending, DeadlineToSend},
		{"no risk to people", PDNoRisk, AnsNo, &yes, nil, "", ""},
		{"neither", AnsNo, AnsNo, &yes, nil, "", ""},
		{"sent", AnsYes, AnsYes, &yes, []Submission{{StageGDPR, aware.Add(80 * time.Hour)}, {StageRecipients, aware.Add(90 * time.Hour)}}, DeadlineLate, DeadlineMet},
	} {
		ds := Duties(&DutiesInput{BreachAwareAt: aware, PersonalData: c.pd, RecipientsNotice: c.rec, Significant: c.significant,
			Submissions: c.sent, Now: aware.Add(time.Hour)})
		for stage, want := range map[string]string{StageGDPR: c.gdpr, StageRecipients: c.recip} {
			got := ""
			if d := find(ds, stage); d != nil {
				got = d.State
			}
			if got != want {
				t.Errorf("%s: %s %q, want %q", c.name, stage, got, want)
			}
		}
	}
	d := Duties(&DutiesInput{BreachAwareAt: aware, PersonalData: AnsYes, RecipientsNotice: AnsNo, Now: aware})[0]
	if !d.DueAt.Equal(aware.Add(72*time.Hour)) || !d.Required {
		t.Errorf("personal data breach: %+v", d)
	}
}

// The breach has its own clock when it came to light later.
func TestThePersonalDataClockIsItsOwn(t *testing.T) {
	aware := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)
	later := aware.Add(48 * time.Hour)
	x := &Incident{Status: StatusInvestigating, AwareAt: aware, Impact: Impact{PersonalData: AnsYes, PersonalDataAwareAt: &later}}
	if d := find(x.timeline(nil, time.UTC, later), StageGDPR); !d.DueAt.Equal(later.Add(72 * time.Hour)) {
		t.Errorf("due %v", d.DueAt)
	}
	x.Impact.PersonalDataAwareAt = nil
	if d := find(x.timeline(nil, time.UTC, later), StageGDPR); !d.DueAt.Equal(aware.Add(72 * time.Hour)) {
		t.Errorf("due %v", d.DueAt)
	}
	x.Status = StatusDismissed
	if ds := x.timeline(nil, time.UTC, later); len(ds) != 0 {
		t.Errorf("dismissed: %+v", ds)
	}
}

func TestDraftsOfTheOtherNotices(t *testing.T) {
	aware := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)
	x := &Incident{ID: 7, OrgID: 1, Number: "INC-2026-0001", Title: "Portatile rubato", Description: "Rubato con i cedolini", Severity: "medium",
		Status: StatusInvestigating, DetectedAt: aware, AwareAt: aware, Impact: Impact{PersonalData: AnsYes, RecipientsNotice: AnsYes}}
	st := &Settings{OrgName: "Acme", VATNumber: "IT01234567890", ContactName: "Ufficio sicurezza", ACNCode: "X", Taxonomy: &DefaultTaxonomy}
	draft := func(stage string, now time.Time) *Draft {
		x.Deadlines = x.timeline(nil, time.UTC, now)
		return BuildDraft(&DraftInput{Incident: x, Settings: st, Stage: stage, Lang: "it", Loc: time.UTC, Now: now,
			Actions: []Action{{Title: "Credenziali revocate", Status: "done", Phase: "containment"}}})
	}
	d := draft(StageGDPR, aware.Add(time.Hour))
	if got := strings.Join(d.Missing, ","); got != "dpo,personal_data,consequences" {
		t.Errorf("missing %s", got)
	}
	if !strings.Contains(d.Recipient, "Garante") || d.DueAt == nil || !d.DueAt.Equal(aware.Add(72*time.Hour)) {
		t.Errorf("to %s by %v", d.Recipient, d.DueAt)
	}
	for _, f := range d.Entity {
		if f.Key == "acn_code" || f.Key == "entity_type" {
			t.Errorf("the Garante's notification carries %s", f.Key)
		}
	}
	st.DPOContact = "dpo@example.com"
	x.Impact.PersonalDataNote, x.Impact.PersonalDataConsequences = "42 dipendenti: cedolini", "Furto d'identità"
	if d = draft(StageGDPR, aware.Add(time.Hour)); !d.Complete {
		t.Errorf("still missing %v", d.Missing)
	}
	// Over 72 hours the reasons of the delay are asked for.
	if d = draft(StageGDPR, aware.Add(73*time.Hour)); strings.Join(d.Missing, ",") != "delay" {
		t.Errorf("after 72 hours: missing %v", d.Missing)
	}
	// Sent in time and recorded later: there is no delay to explain.
	at := aware.Add(70 * time.Hour)
	x.Deadlines = x.timeline(nil, time.UTC, aware.Add(80*time.Hour))
	if d = BuildDraft(&DraftInput{Incident: x, Settings: st, Stage: StageGDPR, Lang: "it", Loc: time.UTC, Now: aware.Add(80 * time.Hour), SentAt: &at,
		Actions: []Action{{Title: "Credenziali revocate", Status: "done", Phase: "containment"}}}); !d.Complete {
		t.Errorf("sent after 70 hours, recorded after 80: missing %v", d.Missing)
	}
	d = draft(StageRecipients, aware.Add(time.Hour))
	if got := strings.Join(d.Missing, ","); got != "affected,recipients,advice" {
		t.Errorf("recipients: missing %s", got)
	}
	x.Impact.RecipientsWho = "Clienti del portale"
	if d = draft(StageRecipients, aware.Add(time.Hour)); d.Recipient != "Clienti del portale" {
		t.Errorf("recipients: to %s", d.Recipient)
	}
	// The CSIRT's reports name the referent and ACN's own class.
	st.CSIRTName, st.CSIRTEmail, x.Impact.ACNClass, x.Category = "Mario Rossi", "csirt@example.com", "TT:malicious-code", "malicious-code"
	d = draft(StageNotification, aware.Add(time.Hour))
	text := ""
	for _, f := range append(d.Entity, d.Fields...) {
		text += f.Key + "=" + f.Value + "\n"
	}
	for _, want := range []string{"csirt_referent=Mario Rossi · csirt@example.com", "TC-ACN: TT:malicious-code"} {
		if !strings.Contains(text, want) {
			t.Errorf("notification without %q:\n%s", want, text)
		}
	}
}

// The draft of a monthly report is for the month still open.
func TestTheProgressDraftIsForTheOpenMonth(t *testing.T) {
	aware := time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC)
	d := func(day int) *time.Time { v := time.Date(2026, 1, day, 9, 0, 0, 0, time.UTC); return &v }
	ds := []Deadline{{Stage: StageProgress, DueAt: d(1), SubmittedAt: &aware}, {Stage: StageProgress, DueAt: d(2)}, {Stage: StageProgress, DueAt: d(3)}}
	if got := openDeadline(ds, StageProgress); !got.DueAt.Equal(*d(2)) {
		t.Errorf("open: %v", got.DueAt)
	}
	ds[1].SubmittedAt, ds[2].SubmittedAt = &aware, &aware
	if got := openDeadline(ds, StageProgress); !got.DueAt.Equal(*d(3)) {
		t.Errorf("all sent: %v", got.DueAt)
	}
	if openDeadline(ds, StageFinal) != nil {
		t.Error("a stage that is not there")
	}
}

func TestImpactAndServiceLevelsAreChecked(t *testing.T) {
	future := time.Now().Add(time.Hour)
	for _, i := range []Impact{{PersonalData: "forse"}, {PersonalData: PDNoRisk}, {RecipientsNotice: "no_risk"}, {PersonalDataAwareAt: &future},
		{RecipientsAdvice: strings.Repeat("x", 4001)}} {
		if err := i.validate(); !IsValidation(err) {
			t.Errorf("%+v accepted (%v)", i, err)
		}
	}
	if err := (&Impact{PersonalData: PDNoRisk, PersonalDataNote: "Dati cifrati, chiave al sicuro"}).validate(); err != nil {
		t.Error(err)
	}
	if _, err := checkServiceLevels([]ServiceLevel{{Name: "Portale", Threshold: ""}}); !IsValidation(err) {
		t.Errorf("a level without a threshold: %v", err)
	}
	if _, err := checkServiceLevels([]ServiceLevel{{Kind: "altro", Name: "a", Threshold: "b"}}); !IsValidation(err) {
		t.Errorf("an unknown kind: %v", err)
	}
	got, err := checkServiceLevels([]ServiceLevel{{Name: " Linea 2 ", Measure: "fermo", Threshold: "oltre 30 minuti"}})
	if err != nil || got[0].Kind != "service" || got[0].Name != "Linea 2" {
		t.Errorf("%+v (%v)", got, err)
	}
}

// What the CSIRT has not been told yet: a notice to somebody else does not
// count, a reminder of OpenEdge is not news, a long list keeps the latest.
func TestUpdatesSinceTheLastReportToTheCSIRT(t *testing.T) {
	t0 := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)
	h := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Hour) }
	evs := []Event{{At: h(2), Kind: "note", Text: "prima della notifica"}, {At: h(10), Kind: "note", Text: "PLC ripuliti"},
		{At: h(12), Kind: "alert", Text: "Promemoria"}, {At: h(20), Kind: "report", Text: "Garante"}}
	reps := []ReportRef{{Stage: StageNotification, SubmittedAt: h(5)}, {Stage: StageGDPR, SubmittedAt: h(20)}, {Stage: StageRecipients, SubmittedAt: h(21)}}
	if got := updatesText(evs, reps, time.UTC, wb{"it"}); got != "2026-06-01 18:00 — PLC ripuliti" {
		t.Errorf("updates:\n%s", got)
	}
	for i := 0; i < 40; i++ {
		evs = append(evs, Event{At: h(30 + i), Kind: "note", Text: "passo"})
	}
	evs = append(evs, Event{At: h(100), Kind: "note", Text: "linea ripartita"})
	got := strings.Split(updatesText(evs, reps, time.UTC, wb{"it"}), "\n")
	if len(got) != 31 || !strings.HasPrefix(got[0], "…") || !strings.HasSuffix(got[30], "linea ripartita") {
		t.Errorf("%d lines, from %q to %q", len(got), got[0], got[len(got)-1])
	}
}
