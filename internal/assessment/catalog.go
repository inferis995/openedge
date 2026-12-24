// Package assessment is the Assessment module of the "Sicurezza OT" pack
// (docs/modules/ASSESSMENT.md): NIS2 and IEC 62443 assessments of an organization,
// run question by question by assessors, scored per domain and per
// foundational requirement, frozen into a hash-chained snapshot, reported
// as PDF/XLSX/CSV/JSON, with each gap turned into a remediation action.
//
// The question catalogs are data, not code: YAML files embedded in the
// binary (catalogs/*.yaml), loaded and validated at start-up. A catalog has
// a key and a version; an assessment keeps a copy of the catalog it was
// created with, so a new version of a catalog changes no assessment already
// made, and needs no migration. An organization adds its own questions to a
// framework (assessment_custom_questions); they are copied into the
// assessments created afterwards like the shipped ones.
package assessment

import (
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

// Text is a string in the two languages the product ships.
type Text struct {
	It string `json:"it" yaml:"it"`
	En string `json:"en" yaml:"en"`
}

// In picks the language ("en", anything else Italian); an empty
// translation falls back to the other one.
func (t Text) In(lang string) string {
	if lang == "en" {
		if t.En != "" {
			return t.En
		}
		return t.It
	}
	if t.It != "" {
		return t.It
	}
	return t.En
}

// Ref is a reference of a question to a source: an article, a measure, a
// system requirement. Uncertain marks a reference the catalog's authors
// could not check against the official text: it is shown as "to verify".
type Ref struct {
	Source    string `json:"source" yaml:"source"`
	Ref       string `json:"ref" yaml:"ref"`
	Uncertain bool   `json:"uncertain,omitempty" yaml:"uncertain,omitempty"`
	Note      string `json:"note,omitempty" yaml:"note,omitempty"`
}

// Source is a document a catalog is built from.
type Source struct {
	Key       string `json:"key" yaml:"key"`
	Title     string `json:"title" yaml:"title"`
	URL       string `json:"url,omitempty" yaml:"url,omitempty"`
	Note      Text   `json:"note,omitempty" yaml:"note,omitempty"`
	Uncertain bool   `json:"uncertain,omitempty" yaml:"uncertain,omitempty"`
}

// Domain groups questions: a NIS2 measure, an IEC 62443 foundational
// requirement (FR1…FR7).
type Domain struct {
	Key         string `json:"key" yaml:"key"`
	Name        Text   `json:"name" yaml:"name"`
	Description Text   `json:"description,omitempty" yaml:"description,omitempty"`
}

// Measure is a numbered measure of a baseline (ACN: "GV.OC-04") inside a
// domain. A catalog that lists measures has one question per requirement of
// each, and the report counts the requirements met.
type Measure struct {
	Key  string `json:"key" yaml:"key"`
	Name Text   `json:"name" yaml:"name"`
}

// EvidenceLink names the page of OpenEdge where the evidence of a
// requirement can be found. Module is the module the page belongs to (empty:
// always there); the interview shows the link only while the organization has
// that module on. The key is not checked here: a catalog may name a module
// this build does not have yet, and its link then stays hidden.
type EvidenceLink struct {
	Module string `json:"module,omitempty" yaml:"module,omitempty"`
	Page   string `json:"page" yaml:"page"`
	Label  Text   `json:"label" yaml:"label"`
}

// Entity types of D.Lgs. 138/2024 (art. 6) a question can apply to: the
// values of nis2_settings.entity_type that are in scope.
const (
	EntityImportant = "important"
	EntityEssential = "essential"
)

// ValidEntity reports an entity type in scope.
func ValidEntity(t string) bool { return t == EntityImportant || t == EntityEssential }

// Answer types.
const (
	// AnswerYNP: yes, partial, no or not applicable, with an optional
	// maturity 0–5.
	AnswerYNP = "ynp"
	// AnswerMaturity: a maturity level 0–5 (or not applicable).
	AnswerMaturity = "maturity"
)

// Effort and cost classes.
const (
	ClassLow    = "low"
	ClassMedium = "medium"
	ClassHigh   = "high"
)

// Question is one question of a catalog.
type Question struct {
	ID     string `json:"id" yaml:"id"`
	Domain string `json:"domain" yaml:"domain"`
	Refs   []Ref  `json:"refs" yaml:"refs"`
	// SL is, for a zone-scoped catalog (IEC 62443-3-3), the security level
	// from which the requirement applies (1–4); 0 elsewhere.
	SL int `json:"sl,omitempty" yaml:"sl,omitempty"`
	// Weight 1–5: how much the question counts in its domain and in the
	// risk of its gap.
	Weight      int    `json:"weight" yaml:"weight"`
	Answer      string `json:"answer" yaml:"answer"`
	Text        Text   `json:"text" yaml:"text"`
	Guidance    Text   `json:"guidance" yaml:"guidance"`
	Evidence    Text   `json:"evidence" yaml:"evidence"`
	Remediation Text   `json:"remediation" yaml:"remediation"`
	Effort      string `json:"effort" yaml:"effort"`
	Cost        string `json:"cost" yaml:"cost"`
	// Replaces lists ids this question had in earlier versions: a
	// re-assessment carries their answers over.
	Replaces []string `json:"replaces,omitempty" yaml:"replaces,omitempty"`
	// Uncertain marks a question whose references could not all be
	// checked (see Refs).
	Uncertain bool `json:"uncertain,omitempty" yaml:"uncertain,omitempty"`
	// Measure is the measure this requirement belongs to, in a catalog that
	// lists measures.
	Measure string `json:"measure,omitempty" yaml:"measure,omitempty"`
	// AppliesTo lists the entity types the requirement applies to. When a
	// catalog uses it, every question has it, and an assessment copies only
	// the questions of its entity type. Empty: applies to everybody.
	AppliesTo []string `json:"applies_to,omitempty" yaml:"applies_to,omitempty"`
	// OpenEdgeEvidence: where in the product the evidence is.
	OpenEdgeEvidence []EvidenceLink `json:"openedge_evidence,omitempty" yaml:"openedge_evidence,omitempty"`
	// Custom: an organization's own question.
	Custom bool `json:"custom,omitempty" yaml:"-"`
}

// Framework is a versioned catalog of questions.
type Framework struct {
	Key         string `json:"key" yaml:"key"`
	Version     string `json:"version" yaml:"version"`
	Name        Text   `json:"name" yaml:"name"`
	Description Text   `json:"description" yaml:"description"`
	// ZoneScoped: answered once per zone of the assessment, at the zone's
	// target security level (IEC 62443-3-3). Otherwise once for the
	// assessment.
	ZoneScoped bool `json:"zone_scoped" yaml:"zone_scoped"`
	// Disclaimer and limits shown with the catalog and in the reports.
	Notes Text `json:"notes" yaml:"notes"`
	// ScoreNote says what the catalog's score does not measure; shown next
	// to the score. (omitzero here and below: a catalog without the field is
	// serialized as before, so its hash in a frozen snapshot does not move.)
	ScoreNote Text `json:"score_note,omitzero" yaml:"score_note,omitempty"`
	// TextNote says what the question texts are, when they are quoted from
	// an act ("unofficial translation").
	TextNote  Text       `json:"text_note,omitzero" yaml:"text_note,omitempty"`
	Sources   []Source   `json:"sources" yaml:"sources"`
	Domains   []Domain   `json:"domains" yaml:"domains"`
	Measures  []Measure  `json:"measures,omitempty" yaml:"measures,omitempty"`
	Questions []Question `json:"questions" yaml:"questions"`
	// EntityType is set on an assessment's copy of a catalog whose questions
	// depend on it: the type the questions were chosen for.
	EntityType string `json:"entity_type,omitempty" yaml:"-"`
}

// EntityScoped reports a catalog whose questions depend on the entity type.
func (f *Framework) EntityScoped() bool {
	for i := range f.Questions {
		if len(f.Questions[i].AppliesTo) > 0 {
			return true
		}
	}
	return false
}

// ForEntity is a copy of the framework with only the questions that apply
// to an entity type, and only the domains and measures they need. A question
// that names no type (an organization's own) is kept.
func (f *Framework) ForEntity(entity string) *Framework {
	c := f.Clone()
	c.EntityType = entity
	c.Questions = nil
	domains, measures := map[string]bool{}, map[string]bool{}
	for i := range f.Questions {
		q := &f.Questions[i]
		if len(q.AppliesTo) > 0 && !slices.Contains(q.AppliesTo, entity) {
			continue
		}
		c.Questions = append(c.Questions, *q)
		domains[q.Domain], measures[q.Measure] = true, true
	}
	c.Domains = slices.DeleteFunc(c.Domains, func(d Domain) bool { return !domains[d.Key] })
	c.Measures = slices.DeleteFunc(c.Measures, func(m Measure) bool { return !measures[m.Key] })
	return c
}

// MeasureName returns a measure's name ("" when the catalog has none).
func (f *Framework) MeasureName(key, lang string) string {
	for i := range f.Measures {
		if f.Measures[i].Key == key {
			return f.Measures[i].Name.In(lang)
		}
	}
	return ""
}

// ScoreNoteNow is the framework's score note, or the one shipped today for
// an assessment made with a version that had none.
func (f *Framework) ScoreNoteNow() Text {
	if f.ScoreNote != (Text{}) {
		return f.ScoreNote
	}
	if cur, ok := Get(f.Key); ok {
		return cur.ScoreNote
	}
	return Text{}
}

// Question returns a question by id.
func (f *Framework) Question(id string) (*Question, bool) {
	for i := range f.Questions {
		if f.Questions[i].ID == id {
			return &f.Questions[i], true
		}
	}
	return nil, false
}

// DomainName returns a domain's name.
func (f *Framework) DomainName(key, lang string) string {
	for _, d := range f.Domains {
		if d.Key == key {
			return d.Name.In(lang)
		}
	}
	return key
}

// Summary is a framework without its questions, for lists.
type Summary struct {
	Key         string   `json:"key"`
	Version     string   `json:"version"`
	Name        Text     `json:"name"`
	Description Text     `json:"description"`
	ZoneScoped  bool     `json:"zone_scoped"`
	Notes       Text     `json:"notes"`
	Sources     []Source `json:"sources"`
	Domains     []Domain `json:"domains"`
	Questions   int      `json:"questions"`
	Uncertain   int      `json:"uncertain"`
	BySL        [5]int   `json:"by_sl,omitempty"`
	ScoreNote   Text     `json:"score_note,omitzero"`
	Measures    int      `json:"measures,omitempty"`
	// ByEntity counts the questions of each entity type, for a catalog
	// whose questions depend on it; EntityType is the one chosen, on an
	// assessment's copy.
	ByEntity   map[string]int `json:"by_entity,omitempty"`
	EntityType string         `json:"entity_type,omitempty"`
}

// Summarize describes a framework.
func (f *Framework) Summarize() Summary {
	s := Summary{Key: f.Key, Version: f.Version, Name: f.Name, Description: f.Description, ZoneScoped: f.ZoneScoped,
		Notes: f.Notes, Sources: f.Sources, Domains: f.Domains, Questions: len(f.Questions),
		ScoreNote: f.ScoreNoteNow(), Measures: len(f.Measures), EntityType: f.EntityType}
	if f.EntityType == "" && f.EntityScoped() {
		s.ByEntity = map[string]int{}
		for _, t := range []string{EntityImportant, EntityEssential} {
			s.ByEntity[t] = len(f.ForEntity(t).Questions)
		}
	}
	for i := range f.Questions {
		if f.Questions[i].Uncertain {
			s.Uncertain++
		}
		if sl := f.Questions[i].SL; sl >= 0 && sl <= 4 {
			s.BySL[sl]++
		}
	}
	return s
}

//go:embed catalogs/*.yaml
var catalogFS embed.FS

var (
	loadOnce   sync.Once
	frameworks map[string]*Framework
	loadErr    error
)

// Load reads and validates the embedded catalogs once. A catalog that does
// not validate is a programming error: the server refuses to start
// (MustLoad), and the unit test fails.
func Load() (map[string]*Framework, error) {
	loadOnce.Do(func() { frameworks, loadErr = loadFS(catalogFS, "catalogs") })
	return frameworks, loadErr
}

// MustLoad is Load for start-up.
func MustLoad() {
	if _, err := Load(); err != nil {
		panic("assessment catalogs: " + err.Error())
	}
}

func loadFS(fsys fs.FS, dir string) (map[string]*Framework, error) {
	names, err := fs.Glob(fsys, dir+"/*.yaml")
	if err != nil {
		return nil, err
	}
	out := map[string]*Framework{}
	for _, n := range names {
		raw, err := fs.ReadFile(fsys, n)
		if err != nil {
			return nil, err
		}
		f, err := Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		if _, dup := out[f.Key]; dup {
			return nil, fmt.Errorf("%s: framework %q defined twice", n, f.Key)
		}
		out[f.Key] = f
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no catalog in %s", dir)
	}
	return out, nil
}

// Parse reads one catalog and validates it.
func Parse(raw []byte) (*Framework, error) {
	var f Framework
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return nil, err
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

var (
	keyRe     = regexp.MustCompile(`^[a-z][a-z0-9_]{1,39}$`)
	qidRe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,59}$`)
	versionRe = regexp.MustCompile(`^[0-9]{4}\.[0-9]+(\.[0-9]+)?$`)
)

func validClass(c string) bool { return c == ClassLow || c == ClassMedium || c == ClassHigh }

// Validate checks a catalog: keys, versions, unique ids, domains, both
// languages of every text, weights, answer types, classes, references, the
// security levels of a zone-scoped catalog.
//
//nolint:gocyclo // one check per rule of the catalog
func (f *Framework) Validate() error {
	if !keyRe.MatchString(f.Key) {
		return fmt.Errorf("key %q: lower case letters, digits and _", f.Key)
	}
	if !versionRe.MatchString(f.Version) {
		return fmt.Errorf("version %q: YYYY.N", f.Version)
	}
	if f.Name.It == "" || f.Name.En == "" || f.Description.It == "" || f.Description.En == "" || f.Notes.It == "" || f.Notes.En == "" {
		return fmt.Errorf("name, description and notes in Italian and English")
	}
	if len(f.Sources) == 0 {
		return fmt.Errorf("no source")
	}
	sources := map[string]bool{}
	for _, s := range f.Sources {
		if s.Key == "" || s.Title == "" || sources[s.Key] {
			return fmt.Errorf("source %q: a key and a title, once", s.Key)
		}
		sources[s.Key] = true
	}
	domains := map[string]bool{}
	for _, d := range f.Domains {
		if d.Key == "" || domains[d.Key] || d.Name.It == "" || d.Name.En == "" {
			return fmt.Errorf("domain %q: a key once, a name in both languages", d.Key)
		}
		domains[d.Key] = true
	}
	if len(f.Questions) == 0 {
		return fmt.Errorf("no question")
	}
	for _, t := range []Text{f.ScoreNote, f.TextNote} {
		if (t.It == "") != (t.En == "") {
			return fmt.Errorf("score_note and text_note in both languages, or not at all")
		}
	}
	measures := map[string]bool{}
	for _, m := range f.Measures {
		if m.Key == "" || measures[m.Key] || m.Name.It == "" || m.Name.En == "" {
			return fmt.Errorf("measure %q: a key once, a name in both languages", m.Key)
		}
		measures[m.Key] = true
	}
	ids := map[string]bool{}
	used, usedMeasures := map[string]bool{}, map[string]bool{}
	entityScoped := f.EntityScoped()
	for i := range f.Questions {
		q := &f.Questions[i]
		if err := q.validate(domains, sources, f.ZoneScoped); err != nil {
			return fmt.Errorf("question %q: %w", q.ID, err)
		}
		if ids[q.ID] {
			return fmt.Errorf("question %q defined twice", q.ID)
		}
		// A question without applies_to in a catalog that uses it is a
		// forgotten field: it would be asked to everybody.
		if entityScoped && len(q.AppliesTo) == 0 {
			return fmt.Errorf("question %q: applies_to missing, the catalog's other questions have it", q.ID)
		}
		if (q.Measure != "") != (len(measures) > 0) || q.Measure != "" && !measures[q.Measure] {
			return fmt.Errorf("question %q: measure %q is not one of the catalog's", q.ID, q.Measure)
		}
		ids[q.ID] = true
		used[q.Domain], usedMeasures[q.Measure] = true, true
	}
	for m := range measures {
		if !usedMeasures[m] {
			return fmt.Errorf("measure %q has no question", m)
		}
	}
	for i := range f.Questions {
		for _, r := range f.Questions[i].Replaces {
			if ids[r] {
				return fmt.Errorf("question %q replaces %q, which is still a question", f.Questions[i].ID, r)
			}
		}
	}
	for d := range domains {
		if !used[d] {
			return fmt.Errorf("domain %q has no question", d)
		}
	}
	return nil
}

//nolint:gocyclo // one check per rule of the catalog
func (q *Question) validate(domains, sources map[string]bool, zoneScoped bool) error {
	if !qidRe.MatchString(q.ID) {
		return fmt.Errorf("id: letters, digits, . _ -")
	}
	if !domains[q.Domain] {
		return fmt.Errorf("unknown domain %q", q.Domain)
	}
	if q.Weight < 1 || q.Weight > 5 {
		return fmt.Errorf("weight %d: 1 to 5", q.Weight)
	}
	if q.Answer != AnswerYNP && q.Answer != AnswerMaturity {
		return fmt.Errorf("answer %q: ynp or maturity", q.Answer)
	}
	for _, t := range []Text{q.Text, q.Guidance, q.Evidence, q.Remediation} {
		if strings.TrimSpace(t.It) == "" || strings.TrimSpace(t.En) == "" {
			return fmt.Errorf("text, guidance, evidence and remediation in Italian and English")
		}
	}
	if !validClass(q.Effort) || !validClass(q.Cost) {
		return fmt.Errorf("effort %q, cost %q: low, medium or high", q.Effort, q.Cost)
	}
	if zoneScoped != (q.SL > 0) || q.SL > 4 {
		return fmt.Errorf("sl %d: 1 to 4 in a zone-scoped catalog, none elsewhere", q.SL)
	}
	if len(q.Refs) == 0 && !q.Custom {
		return fmt.Errorf("no reference")
	}
	for _, r := range q.Refs {
		if !sources[r.Source] && !q.Custom {
			return fmt.Errorf("reference to unknown source %q", r.Source)
		}
		if r.Ref == "" {
			return fmt.Errorf("empty reference")
		}
		if r.Uncertain {
			q.Uncertain = true
		}
	}
	seen := map[string]bool{}
	for _, t := range q.AppliesTo {
		if !ValidEntity(t) || seen[t] {
			return fmt.Errorf("applies_to %q: important, essential, each once", t)
		}
		seen[t] = true
	}
	for _, e := range q.OpenEdgeEvidence {
		if !strings.HasPrefix(e.Page, "/") || e.Label.It == "" || e.Label.En == "" || (e.Module != "" && !keyRe.MatchString(e.Module)) {
			return fmt.Errorf("openedge_evidence %q: a page (/…), a label in both languages, a module key or none", e.Page)
		}
	}
	return nil
}

// Frameworks lists the shipped frameworks, by key.
func Frameworks() []*Framework {
	all, _ := Load()
	out := make([]*Framework, 0, len(all))
	for _, f := range all {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Get returns a shipped framework.
func Get(key string) (*Framework, bool) {
	all, _ := Load()
	f, ok := all[key]
	return f, ok
}

// Clone copies a framework deeply enough to add questions to it.
func (f *Framework) Clone() *Framework {
	c := *f
	c.Domains = append([]Domain(nil), f.Domains...)
	c.Questions = append([]Question(nil), f.Questions...)
	c.Sources = append([]Source(nil), f.Sources...)
	c.Measures = append([]Measure(nil), f.Measures...)
	return &c
}

// CustomDomain is the domain an organization's question goes to when it
// names none of the framework's.
const CustomDomain = "custom"

// AddCustom adds an organization's questions to a framework copy. A
// question naming no domain of the framework goes to "custom".
func (f *Framework) AddCustom(qs []Question) {
	has := map[string]bool{}
	for _, d := range f.Domains {
		has[d.Key] = true
	}
	for qi := range qs {
		q := qs[qi]
		q.Custom = true
		if !has[q.Domain] {
			q.Domain = CustomDomain
			if !has[CustomDomain] {
				f.Domains = append(f.Domains, Domain{Key: CustomDomain,
					Name: Text{It: "Domande dell'organizzazione", En: "Organization's questions"}})
				has[CustomDomain] = true
			}
		}
		f.Questions = append(f.Questions, q)
	}
}

// ValidateCustom checks an organization's question for a framework: the
// same rules as a shipped one (references optional), an id that does not
// collide with the framework's.
//
//nolint:gocyclo // one check per rule of the catalog
func ValidateCustom(f *Framework, q *Question) error {
	q.Custom = true
	// Fields of the shipped catalogs only: an organization's question is
	// asked to it whatever its entity type.
	q.Measure, q.AppliesTo, q.OpenEdgeEvidence = "", nil, nil
	if q.Answer == "" {
		q.Answer = AnswerYNP
	}
	if q.Weight == 0 {
		q.Weight = 3
	}
	if q.Effort == "" {
		q.Effort = ClassMedium
	}
	if q.Cost == "" {
		q.Cost = ClassMedium
	}
	if !strings.HasPrefix(q.ID, "C-") {
		return fmt.Errorf("a custom question's id starts with C-")
	}
	if _, clash := f.Question(q.ID); clash {
		return fmt.Errorf("id %q is a question of the framework", q.ID)
	}
	domains := map[string]bool{CustomDomain: true}
	for _, d := range f.Domains {
		domains[d.Key] = true
	}
	if q.Domain == "" {
		q.Domain = CustomDomain
	}
	sources := map[string]bool{}
	for _, s := range f.Sources {
		sources[s.Key] = true
	}
	// A question text in one language is copied to the other: an
	// organization writes in its own.
	for _, t := range []*Text{&q.Text, &q.Guidance, &q.Evidence, &q.Remediation} {
		if t.It == "" {
			t.It = t.En
		}
		if t.En == "" {
			t.En = t.It
		}
	}
	if q.Guidance.It == "" {
		q.Guidance = Text{It: "—", En: "—"}
	}
	if q.Evidence.It == "" {
		q.Evidence = Text{It: "—", En: "—"}
	}
	if q.Remediation.It == "" {
		q.Remediation = Text{It: "—", En: "—"}
	}
	if f.ZoneScoped && q.SL == 0 {
		q.SL = 1
	}
	if !f.ZoneScoped {
		q.SL = 0
	}
	if len(q.Text.It) > 1000 || len(q.Guidance.It) > 4000 || len(q.Remediation.It) > 4000 || len(q.Evidence.It) > 2000 {
		return fmt.Errorf("text too long")
	}
	return q.validate(domains, sources, f.ZoneScoped)
}
