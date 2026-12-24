package assessment

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// The shipped catalogs load and validate; each has what it promises.
func TestShippedCatalogs(t *testing.T) {
	all, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"nis2": 35, "iec62443_3_3": 90, "quickcheck": 30, "acn_base": 116}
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

// The ACN baseline has the measures and requirements of the two annexes:
// 37/87 for important entities, 43/116 for essential ones.
func TestACNBaseline(t *testing.T) {
	f, ok := Get("acn_base")
	if !ok {
		t.Fatal("acn_base missing")
	}
	for entity, want := range map[string][2]int{EntityImportant: {37, 87}, EntityEssential: {43, 116}} {
		c := f.ForEntity(entity)
		if len(c.Measures) != want[0] || len(c.Questions) != want[1] || c.EntityType != entity {
			t.Errorf("%s: %d measures, %d requirements, type %q, want %v", entity, len(c.Measures), len(c.Questions), c.EntityType, want)
		}
		if err := c.Validate(); err != nil {
			t.Errorf("%s: %v", entity, err)
		}
		if got := f.Summarize().ByEntity[entity]; got != want[1] {
			t.Errorf("%s: summary says %d", entity, got)
		}
		if c.Summarize().ByEntity != nil {
			t.Errorf("%s: an assessment's copy has one entity type", entity)
		}
	}
	if len(f.Questions) != 116 || f.EntityType != "" {
		t.Error("ForEntity changed the shipped catalog")
	}
	// The six measures of essential entities only.
	important := f.ForEntity(EntityImportant)
	var only []string
	for _, m := range f.Measures {
		if important.MeasureName(m.Key, "it") == "" {
			only = append(only, m.Key)
		}
	}
	if want := []string{"ID.AM-03", "PR.AT-02", "PR.PS-01", "PR.PS-03", "PR.IR-03", "RC.CO-03"}; !slices.Equal(only, want) {
		t.Errorf("essential-only measures %v, want %v", only, want)
	}
	if f.ScoreNote.It == "" || f.TextNote.En == "" {
		t.Error("acn_base says what its score is not and that the English text is a translation")
	}
	nis, _ := Get("nis2")
	if !strings.Contains(nis.ScoreNote.It, "misure di sicurezza di base") {
		t.Error("the NIS2 catalog says that its score is not the ACN baseline's")
	}
}

// Every requirement of a measure is numbered from 1 in the annex's order and
// has the annex's words.
func TestACNBaselineQuotesTheAnnexes(t *testing.T) {
	f, ok := Get("acn_base")
	if !ok {
		t.Fatal("acn_base missing")
	}
	next, measure, order := 0, "", []string{}
	h := sha256.New()
	for i := range f.Questions {
		q := &f.Questions[i]
		if q.Measure != measure {
			measure, next = q.Measure, 0
			order = append(order, measure)
		}
		next++
		if q.ID != fmt.Sprintf("ACN-%s-%d", q.Measure, next) || !strings.HasPrefix(q.Measure, q.Domain+"-") {
			t.Errorf("%s: measure %s, domain %s, expected requirement %d", q.ID, q.Measure, q.Domain, next)
		}
		if !strings.HasPrefix(q.Refs[0].Ref, fmt.Sprintf("%s, punto %d ", q.Measure, next)) {
			t.Errorf("%s: reference %q", q.ID, q.Refs[0].Ref)
		}
		fmt.Fprintf(h, "%s\n%s\n", q.ID, q.Text.It)
	}
	for i, m := range f.Measures {
		if order[i] != m.Key {
			t.Fatalf("measure %d is %s, its requirements come as %s", i, m.Key, order[i])
		}
	}
	// The Italian texts are quoted from the act: this sum changes only when
	// ACN changes the annexes (and the catalog's version with them).
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != acnTextSum {
		t.Errorf("the quoted requirement texts changed: %s", got)
	}
}

const acnTextSum = "4959adaadc28e44f972e537d96ca2d06c54098016feaca5e3e392c2688a54c06"

// The evidence links name modules and pages of the product; nis2_registers is
// a module that ships apart, and its links stay hidden without it.
func TestEvidenceLinks(t *testing.T) {
	for _, f := range Frameworks() {
		for i := range f.Questions {
			for _, e := range f.Questions[i].OpenEdgeEvidence {
				if e.Module == "nis2_registers" {
					if e.Page != "/nis2" {
						t.Errorf("%s: %s", f.Questions[i].ID, e.Page)
					}
					continue
				}
				if e.Module == "" {
					if owner := modules.OwnerOfRoute(e.Page); owner != "" && !modules.IsCore(owner) {
						t.Errorf("%s: %s belongs to module %s", f.Questions[i].ID, e.Page, owner)
					}
					continue
				}
				m, ok := modules.Get(e.Module)
				if !ok || !slices.Contains(m.NavPaths, e.Page) {
					t.Errorf("%s: %s is not a page of module %s", f.Questions[i].ID, e.Page, e.Module)
				}
			}
		}
	}
}

func TestForEntityKeepsCustomQuestions(t *testing.T) {
	f, _ := Get("acn_base")
	q := Question{ID: "C-1", Domain: "RC.CO", Measure: "RC.CO-03", AppliesTo: []string{EntityEssential}, Text: Text{It: "Il comunicato è pronto?"}}
	if err := ValidateCustom(f, &q); err != nil {
		t.Fatal(err)
	}
	if q.Measure != "" || q.AppliesTo != nil {
		t.Errorf("a custom question is no requirement of the act: %+v", q)
	}
	c := f.Clone()
	c.AddCustom([]Question{q})
	c = c.ForEntity(EntityImportant)
	if _, ok := c.Question("C-1"); !ok || c.DomainName("RC.CO", "it") == "RC.CO" {
		t.Error("the organization's question or its domain dropped")
	}
	r := Score([]*Framework{c}, nil, map[string]*Answer{
		AnswerKey("acn_base", "C-1", 0):            {Value: ValueYes},
		AnswerKey("acn_base", "ACN-GV.OC-04-1", 0): {Value: ValueYes},
		AnswerKey("acn_base", "ACN-GV.RM-03-1", 0): {Value: ValuePartial},
		AnswerKey("acn_base", "ACN-GV.RR-02-1", 0): {Value: ValueNo},
		AnswerKey("acn_base", "ACN-PR.PS-06-1", 0): {Value: ValueNA},
		AnswerKey("acn_base", "ACN-GV.RR-02-2", 0): {Value: ValueYes, Skipped: true},
		AnswerKey("acn_base", "ACN-RC.CO-03-1", 0): {Value: ValueYes}, // not asked to this entity
		AnswerKey("acn_base", "ACN-XX.YY-01-1", 0): {Value: ValueYes},
	})
	if got, want := *r.Frameworks[0].Requirements, (Requirements{Total: 87, Met: 1, Partly: 1, NotMet: 1, NA: 1, Open: 83}); got != want {
		t.Errorf("requirements %+v, want %+v", got, want)
	}
}

// A catalog that uses none of the newer fields is serialized without them:
// the hash of the frameworks in a frozen snapshot must not move.
func TestOldCatalogsSerializeUnchanged(t *testing.T) {
	f, _ := Get("iec62443_3_3")
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"score_note", "text_note", "measure", "applies_to", "openedge_evidence", "entity_type"} {
		if strings.Contains(string(raw), `"`+k) {
			t.Errorf("%s in the JSON of a catalog that has none", k)
		}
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
		"unknown field":    {"weight: 3", "weight: 3\n    shade: red"},
		"entity type":      {"weight: 3", "weight: 3\n    applies_to: [vital]"},
		"entity twice":     {"weight: 3", "weight: 3\n    applies_to: [important, important]"},
		"entity of a copy": {"zone_scoped: false", "zone_scoped: false\nentity_type: important"},
		"unknown measure":  {"weight: 3", "weight: 3\n    measure: M-1"},
		"unused measure":   {"questions:", "measures: [{key: M-1, name: {it: m, en: m}}]\nquestions:"},
		"evidence page":    {"weight: 3", "weight: 3\n    openedge_evidence: [{page: ot/assets, label: {it: a, en: a}}]"},
		"evidence label":   {"weight: 3", "weight: 3\n    openedge_evidence: [{page: /ot/assets, label: {it: a}}]"},
		"half a note":      {"zone_scoped: false", "zone_scoped: false\nscore_note: {it: a}"},
	} {
		if _, err := Parse([]byte(strings.Replace(base, change[0], change[1], 1))); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	question := strings.SplitN(base, "questions:\n", 2)[1]
	mixed := strings.Replace(base, "weight: 3", "weight: 3\n    applies_to: [important]", 1) + strings.Replace(question, "Q-1", "Q-2", 1)
	if _, err := Parse([]byte(mixed)); err == nil || !strings.Contains(err.Error(), "applies_to missing") {
		t.Errorf("a question without applies_to in a catalog that uses it: %v", err)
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
	q := Question{ID: "C-1", Text: Text{It: "Il reparto verniciatura ha un piano proprio?"}}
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
