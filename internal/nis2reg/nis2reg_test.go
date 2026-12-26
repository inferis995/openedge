package nis2reg

import (
	"encoding/csv"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/nis2"
)

func at(day string) time.Time { t, _ := time.Parse(dayLayout, day); return t }

func find(list []Duty, key, occ string) *Duty {
	for i := range list {
		if list[i].Key == key && list[i].Occurrence == occ {
			return &list[i]
		}
	}
	return nil
}

func TestCatalog(t *testing.T) {
	c := MustCatalog()
	if len(c.DocumentTypes) != 11 || len(c.MacroAreas) != 10 || len(c.Categories) != 4 {
		t.Fatalf("documents %d, macro-areas %d, categories %d", len(c.DocumentTypes), len(c.MacroAreas), len(c.Categories))
	}
	for _, bad := range []string{
		"duties: [{key: x, rule: yearly, from: '01-01', to: '02-28', title: {it: a, en: b}, refs: [{source: nowhere, ref: x}]}]",
		"unknown_field: 1",
	} {
		if _, err := parseCatalog([]byte(bad)); err == nil {
			t.Errorf("accepted: %s", bad)
		}
	}
}

func TestMonths(t *testing.T) {
	for _, c := range []struct {
		day  string
		n    int
		want string
	}{{"2025-04-12", 9, "2026-01-12"}, {"2025-04-12", 18, "2026-10-12"}, {"2025-05-31", 9, "2026-02-28"}, {"2027-05-31", 9, "2028-02-29"}, {"2028-02-29", 12, "2029-02-28"}} {
		if got := addMonths(c.day, c.n); got != c.want {
			t.Errorf("%s + %d months = %s, want %s", c.day, c.n, got, c.want)
		}
	}
}

// The terms of the listing notice: nine and eighteen months for the entities
// of 2025, the days of determination 127434 for those of 2026, the general
// rule marked to be verified after.
func TestListingTerms(t *testing.T) {
	for _, c := range []struct {
		listed, incidents, measures, referent string
		uncertain                             bool
	}{
		{"2025-04-12", "2026-01-12", "2026-10-12", "2025-12-31", false},
		{"2026-04-10", "2027-01-01", "2027-07-31", "2026-12-31", false},
		{"2027-04-10", "2028-01-10", "2028-10-10", "2027-12-31", true},
	} {
		st := &Settings{ListedOn: c.listed, StartedAt: at("2026-01-01")}
		list := occurrences(MustCatalog(), st, nil, nil, "2026-12-24")
		i, m, r := find(list, "incident_notification", RuleOnce), find(list, "baseline_measures", RuleOnce), find(list, "csirt_referent", RuleOnce)
		if i.Due != c.incidents || m.Due != c.measures || r.Due != c.referent || i.Uncertain != c.uncertain || m.Uncertain != c.uncertain {
			t.Errorf("listed %s: notification %s (%v), measures %s, referent %s", c.listed, i.Due, i.Uncertain, m.Due, r.Due)
		}
	}
	list := occurrences(MustCatalog(), &Settings{StartedAt: at("2026-01-01")}, nil, nil, "2026-12-24")
	if d := find(list, "baseline_measures", RuleOnce); d == nil || d.State != StateNoDate || d.Due != "" {
		t.Errorf("without the notice's day: %+v", d)
	}
}

func TestCalendar(t *testing.T) {
	st := &Settings{ListedOn: "2026-04-10", StartedAt: at("2026-03-01")}
	recs := []record{{id: 1, key: "annual_update", occurrence: "2026", status: StatusDone, doneOn: "2026-06-02", doneBy: "Alice"},
		{id: 2, key: "change_14d", occurrence: "2026-12-20", eventOn: "2026-12-20", eventNote: "nuovo domicilio", status: StatusTodo}}
	list := occurrences(MustCatalog(), st, nil, recs, "2026-12-24")
	for _, c := range []struct{ key, occ, from, due, state string }{
		{"registration", "2027", "2027-01-01", "2027-02-28", StateUpcoming},
		{"annual_update", "2026", "2026-04-15", "2026-05-31", StateDone},
		{"annual_update", "2027", "2027-04-15", "2027-05-31", StateUpcoming},
		{"categorisation", "2026", "2026-05-01", "2026-06-30", StateOverdue},
		{"change_14d", "2026-12-20", "2026-12-20", "2027-01-03", StateOpen},
	} {
		d := find(list, c.key, c.occ)
		if d == nil || d.From != c.from || d.Due != c.due || d.State != c.state {
			t.Errorf("%s/%s: %+v", c.key, c.occ, d)
		}
	}
	if d := find(list, "annual_update", "2026"); !d.Late {
		t.Error("done two days after the window: not late")
	}
	// The duties of the listed entities do not reach back before the notice;
	// an organization out of scope keeps only what it recorded.
	st.ListedOn = "2027-04-10"
	if d := find(occurrences(MustCatalog(), st, nil, nil, "2027-04-20"), "categorisation", "2026"); d != nil {
		t.Errorf("a categorisation before the listing: %+v", d)
	}
	st.EntityType = "not_in_scope"
	if list = occurrences(MustCatalog(), st, nil, recs, "2026-12-24"); len(list) != 2 {
		t.Errorf("out of scope: %d duties, want the 2 recorded", len(list))
	}
}

func TestCustomDuties(t *testing.T) {
	st := &Settings{EntityType: "not_in_scope", StartedAt: at("2026-01-01")}
	customs := []CustomDuty{{ID: 1, Title: "Audit", Recurrence: RuleYearly, StartOn: "2026-12-01", DueOn: "2027-01-15"},
		{ID: 2, Title: "Polizza", Recurrence: RuleOnce, StartOn: "2026-05-01", DueOn: "2026-05-01"},
		{ID: 3, Title: "Chiuso", Recurrence: RuleYearly, StartOn: "2026-01-01", DueOn: "2026-02-01", Ended: true}}
	list := occurrences(MustCatalog(), st, customs, nil, "2027-02-01")
	if d := find(list, "custom:1", "2027"); d == nil || d.From != "2026-12-01" || d.State != StateOverdue {
		t.Errorf("first year: %+v", d)
	}
	if d := find(list, "custom:1", "2028"); d == nil || d.From != "2027-12-01" || d.Due != "2028-01-15" {
		t.Errorf("next year: %+v", d)
	}
	if find(list, "custom:1", "2026") != nil || find(list, "custom:3", "2027") != nil {
		t.Error("an occurrence before the first or after the end")
	}
	if d := find(list, "custom:2", RuleOnce); d == nil || d.State != StateOverdue {
		t.Errorf("one-off: %+v", d)
	}
}

func TestSafeCells(t *testing.T) {
	for _, s := range []string{"=1+1", "+39 02", "-1", "@x", "\tx", "\rx"} {
		if got := safeCell(s); got != "'"+s || unsafeCell(got) != s {
			t.Errorf("%q became %q and back %q", s, got, unsafeCell(got))
		}
	}
	for _, s := range []string{"", "Acme", "'quoted'", "12"} {
		if safeCell(s) != s || unsafeCell(s) != s {
			t.Errorf("%q changed", s)
		}
	}
	list := []Supplier{{Name: "=HYPERLINK(\"http://x\")", Relevance: RelevanceICT, Country: "IT", CPVCodes: []string{"72000000-5", "48000000-8"}, TaxCode: "01234567890"},
		{Name: "Ufficio", Relevance: RelevanceNone}, {Name: "Vecchio", Relevance: RelevanceICT, Ended: true}}
	raw, n := suppliersCSV(list, ColumnsACN, "it")
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(raw), "\xef\xbb\xbf")))
	r.Comma = ';'
	rows, err := r.ReadAll()
	if err != nil || n != 1 || len(rows) != 2 {
		t.Fatalf("%d rows, %v: %s", n, err, raw)
	}
	if strings.Join(rows[0], "|") != "Denominazione|Codice fiscale|Paese sede legale|Codici CPV|Criterio di rilevanza" {
		t.Errorf("columns: %v", rows[0])
	}
	if rows[1][0] != "'=HYPERLINK(\"http://x\")" || rows[1][3] != "72000000-5 48000000-8" || rows[1][4] != "Fornitura ICT" {
		t.Errorf("row: %v", rows[1])
	}
}

func TestSupplierInput(t *testing.T) {
	ok := func() *SupplierInput {
		return &SupplierInput{Name: "Acme", Country: "it", CPVCodes: []string{"72000000-5"}}
	}
	for name, change := range map[string]func(*SupplierInput){
		"cpv":       func(in *SupplierInput) { in.CPVCodes = []string{"7200"} },
		"country":   func(in *SupplierInput) { in.Country = "Italia" },
		"relevance": func(in *SupplierInput) { in.Relevance = "maybe" },
		"clause":    func(in *SupplierInput) { in.Clauses = map[string]string{"invented": ClauseYes} },
		"day":       func(in *SupplierInput) { in.ContractEnd = "31/12/2026" },
		"name":      func(in *SupplierInput) { in.Name = " " },
	} {
		in := ok()
		change(in)
		if err := in.check(); !nis2.IsValidation(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	in := ok()
	if err := in.check(); err != nil || in.Country != "IT" {
		t.Errorf("%v, country %s", err, in.Country)
	}
	in.Relevance = RelevanceNone
	if err := in.explained(); !nis2.IsValidation(err) {
		t.Errorf("not relevant without a reason: %v", err)
	}
}

func TestReached(t *testing.T) {
	d := func(today, due string) *Deadline {
		return &Deadline{Due: due, DaysLeft: daysBetween(today, due), Overdue: due < today}
	}
	days := []int{30, 7, 1}
	for _, c := range []struct {
		today, due, started string
		want                int
		ok                  bool
	}{
		{"2027-01-10", "2027-02-28", "2026-12-01", 0, false},
		{"2027-01-29", "2027-02-28", "2026-12-01", 30, true},
		{"2027-02-25", "2027-02-28", "2026-12-01", 7, true}, // the most urgent only
		{"2027-02-28", "2027-02-28", "2026-12-01", 1, true},
		{"2027-03-01", "2027-02-28", "2026-12-01", 0, true},
		// Behind before the registers started: shown, not sent.
		{"2027-03-10", "2027-02-28", "2027-03-05", 0, false},
		{"2027-02-25", "2027-02-28", "2027-02-24", 0, false},
	} {
		th, ok := reached(d(c.today, c.due), days, true, c.started)
		if ok != c.ok || ok && th != c.want {
			t.Errorf("%+v: %d %v", c, th, ok)
		}
	}
	if _, ok := reached(d("2027-03-01", "2027-02-28"), days, false, "2026-12-01"); ok {
		t.Error("overdue sent with the overdue warnings off")
	}
}

func TestSplit(t *testing.T) {
	owner, contact, gone := 5, 1, 9
	due := []Due{{Deadline: Deadline{Item: "a", OwnerID: &owner}}, {Deadline: Deadline{Item: "b", OwnerID: &contact}}, {Deadline: Deadline{Item: "c", OwnerID: &gone}}}
	users := map[int]string{1: "Alice", 5: "Bob"}
	out := split(due, []int{1}, users, []string{"email", "slack"})
	if len(out) != 2 || len(out[0].Items) != 3 || len(out[1].Items) != 1 || out[1].UserIDs[0] != 5 || strings.Join(out[1].Channels, ",") != "email" {
		t.Errorf("%+v", out)
	}
	if out = split(due, []int{1}, users, []string{"slack"}); len(out) != 1 {
		t.Error("an owner written to with the personal channels off")
	}
}

func TestReminderText(t *testing.T) {
	r := &Reminder{Name: "Acme", Language: "it", Items: []Due{{Threshold: 7, Deadline: Deadline{Kind: KindDuty, Title: Text{It: "Registrazione", En: "Registration"}, Detail: "2027", Due: "2027-02-28", DaysLeft: 5}}}}
	if s := r.Subject(); s != "NIS2: Adempimento: Registrazione (2027) — entro il 2027-02-28" || r.Urgent() {
		t.Error(s)
	}
	r.Items = append(r.Items, Due{Threshold: 0, Deadline: Deadline{Kind: KindDocument, Title: Text{It: "Politiche"}, Due: "2027-01-01"}})
	if s := r.Subject(); s != "NIS2: 2 scadenze nei registri, 1 scadute" || !r.Urgent() || !strings.Contains(r.Body(), "SCADUTO il 2027-01-01") {
		t.Error(s, r.Body())
	}
}

func TestCoverage(t *testing.T) {
	u := 1
	list := []Training{{UserID: &u, PersonName: "Alice", RoleGroup: GroupManagement, Valid: false}, {UserID: &u, PersonName: "Alice", RoleGroup: GroupManagement, Valid: true},
		{PersonName: "Mario  Neri", RoleGroup: GroupStaff, Valid: false}, {PersonName: "mario neri", RoleGroup: GroupStaff, Valid: false},
		{PersonName: "Uscito", RoleGroup: GroupStaff, Left: true}}
	c := coverage(list, map[int]string{1: "Alice", 2: "Bob"})
	if g := c.Groups[0]; g.People != 1 || g.Valid != 1 {
		t.Errorf("management: %+v", g)
	}
	if g := c.Groups[1]; g.People != 1 || g.Valid != 0 || len(g.Expired) != 1 {
		t.Errorf("staff: %+v", g)
	}
	if len(c.Without) != 1 || c.Without[0] != "Bob" {
		t.Errorf("without: %v", c.Without)
	}
}

func TestPreassigned(t *testing.T) {
	for _, c := range []struct {
		area  string
		model int
		want  string
	}{{"logistics", 1, "low"}, {"logistics", 2, "minimal"}, {"logistics", 0, ""}, {"monitoring", 0, "high"}, {"nope", 1, ""}} {
		if got := preassigned(c.area, c.model); got != c.want {
			t.Errorf("%s in model %d: %q, want %q", c.area, c.model, got, c.want)
		}
	}
}
