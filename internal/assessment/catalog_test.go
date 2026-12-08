package assessment

import (
	"strings"
	"testing"
	"testing/fstest"
)

// The shipped catalogs load and validate; each has what it promises.
func TestShippedCatalogs(t *testing.T) {
	all, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"nis2": 35, "iec62443_3_3": 90, "quickcheck": 30}
	for k, min := range want {
		f, ok := all[k]
		if !ok {
			t.Fatalf("framework %s missing", k)
		}
		if len(f.Questions) < min {
			t.Errorf("%s: %d questions, want at least %d", k, len(f.Questions), min)
		}
		t.Logf("%s %s: %d questions, %d uncertain", k, f.Version, len(f.Questions), f.Summarize().Uncertain)
	}
	if n := len(all["quickcheck"].Questions); n != 30 {
		t.Errorf("quick check has %d questions, want 30", n)
	}
	iec := all["iec62443_3_3"]
	if !iec.ZoneScoped {
		t.Error("IEC 62443-3-3 is answered per zone")
	}
	frs := map[string]bool{}
	for _, q := range iec.Questions {
		frs[q.Domain] = true
		if strings.Contains(q.ID, "-RE") != strings.Contains(q.Refs[0].Ref, " RE ") {
			t.Errorf("%s: id and reference disagree on RE", q.ID)
		}
	}
	if len(frs) != 7 {
		t.Errorf("IEC 62443-3-3 covers %d FRs, want 7", len(frs))
	}
	// Every NIS2 Art. 21(2) letter has a question.
	nis := all["nis2"]
	for _, l := range []string{"(a)", "(b)", "(c)", "(d)", "(e)", "(f)", "(g)", "(h)", "(i)", "(j)"} {
		found := false
		for _, q := range nis.Questions {
			for _, r := range q.Refs {
				if r.Source == "nis2" && strings.Contains(r.Ref, "21(2)"+l) {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("NIS2 Art. 21(2)%s has no question", l)
		}
	}
	if nis.Summarize().Uncertain == 0 {
		t.Error("the NIS2 catalog marks what is uncertain")
	}
}

func TestCatalogValidation(t *testing.T) {
	base := `key: test
version: "2026.1"
zone_scoped: false
name: {it: a, en: a}
description: {it: a, en: a}
notes: {it: a, en: a}
sources: [{key: s, title: S}]
domains: [{key: d, name: {it: D, en: D}}]
questions:
  - id: Q-1
    domain: d
    refs: [{source: s, ref: "1"}]
    weight: 3
    answer: ynp
    effort: low
    cost: low
    text: {it: t, en: t}
    guidance: {it: g, en: g}
    evidence: {it: e, en: e}
    remediation: {it: r, en: r}
`
	if _, err := Parse([]byte(base)); err != nil {
		t.Fatalf("valid catalog refused: %v", err)
	}
	for name, change := range map[string][2]string{
		"unknown domain":   {"domain: d\n    refs", "domain: x\n    refs"},
		"weight":           {"weight: 3", "weight: 9"},
		"answer type":      {"answer: ynp", "answer: stars"},
		"effort class":     {"effort: low", "effort: huge"},
		"missing english":  {"guidance: {it: g, en: g}", "guidance: {it: g}"},
		"unknown source":   {"source: s, ref", "source: z, ref"},
		"sl outside zones": {"weight: 3", "weight: 3\n    sl: 2"},
		"bad version":      {`version: "2026.1"`, `version: "v1"`},
		"unknown field":    {"weight: 3", "weight: 3\n    colour: red"},
	} {
		if _, err := Parse([]byte(strings.Replace(base, change[0], change[1], 1))); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	dup := base + strings.SplitN(base, "questions:\n", 2)[1]
	if _, err := Parse([]byte(dup)); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("duplicate id: %v", err)
	}
	fsys := fstest.MapFS{"c/a.yaml": {Data: []byte(base)}, "c/b.yaml": {Data: []byte(base)}}
	if _, err := loadFS(fsys, "c"); err == nil {
		t.Error("the same framework twice accepted")
	}
}

func TestCustomQuestions(t *testing.T) {
	f, _ := Get("nis2")
	q := Question{ID: "C-1", Text: Text{It: "Il reparto verniciatura ha un piano dedicato?"}}
	if err := ValidateCustom(f, &q); err != nil {
		t.Fatal(err)
	}
	if q.Text.En == "" || q.Domain != CustomDomain || q.Weight != 3 || !q.Custom {
		t.Errorf("defaults: %+v", q)
	}
	bad := Question{ID: "NIS2-GOV-01", Text: Text{It: "x"}}
	if err := ValidateCustom(f, &bad); err == nil {
		t.Error("a custom id without C- accepted")
	}
	c := f.Clone()
	c.AddCustom([]Question{q})
	if len(c.Questions) != len(f.Questions)+1 || c.Domains[len(c.Domains)-1].Key != CustomDomain {
		t.Error("custom question not added in its domain")
	}
	if _, ok := f.Question("C-1"); ok {
		t.Error("the shipped framework changed")
	}
	iec, _ := Get("iec62443_3_3")
	z := Question{ID: "C-Z", Domain: "FR5", Text: Text{En: "Is the robot cell's own switch managed?"}}
	if err := ValidateCustom(iec, &z); err != nil || z.SL != 1 {
		t.Errorf("zone-scoped custom question: %v sl=%d", err, z.SL)
	}
}
