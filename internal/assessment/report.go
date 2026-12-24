package assessment

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Report sections of the module (docs/modules/REPORTS.md, docs/modules/ASSESSMENT.md). Each
// takes {"assessment_id": n} in its params; the shipped templates
// assessment-executive and assessment-technical put them together, and
// GET /api/assessments/{id}/report.pdf fills them for one assessment.
const (
	SectionOverview     = "assessment_overview"
	SectionSummary      = "assessment_summary"
	SectionDomains      = "assessment_domains"
	SectionRequirements = "assessment_requirements"
	SectionSL           = "assessment_sl"
	SectionGaps         = "assessment_gaps"
	SectionRoadmap      = "assessment_roadmap"
	SectionDelta        = "assessment_delta"
	SectionMethod       = "assessment_method"
	SectionAnswers      = "assessment_answers"
	SectionEvidence     = "assessment_evidence"

	TemplateExecutive = "assessment-executive"
	TemplateTechnical = "assessment-technical"
)

// Params are the settings of an assessment section.
type Params struct {
	AssessmentID int64 `json:"assessment_id"`
	// Limit: at most this many gaps (gaps, roadmap); 0 all.
	Limit int `json:"limit,omitempty"`
	// Brief: the executive form (overview, requirements, method).
	Brief bool `json:"brief,omitempty"`
}

func paramsOf(s *reports.Section) (Params, error) {
	var p Params
	if len(s.Params) > 0 {
		if err := json.Unmarshal(s.Params, &p); err != nil {
			return p, fmt.Errorf("params: %v", err)
		}
	}
	if p.Limit < 0 || p.Limit > 1000 {
		return p, fmt.Errorf("params.limit: 0 to 1000")
	}
	return p, nil
}

// TemplateFor is a shipped template filled for one assessment in a
// language. The section of the baseline requirements is left out of an
// assessment that has none.
func TemplateFor(key string, a *Assessment, lang string) (*reports.Definition, bool) {
	d, ok := reports.ShippedTemplates[key]
	if !ok {
		return nil, false
	}
	def := d
	def.Language = lang
	def.Sections = make([]reports.Section, len(d.Sections))
	copy(def.Sections, d.Sections)
	for i := range def.Sections {
		var p Params
		_ = json.Unmarshal(def.Sections[i].Params, &p)
		p.AssessmentID = a.ID
		def.Sections[i].Params, _ = json.Marshal(p)
	}
	if !slices.ContainsFunc(a.Frameworks, func(f FrameworkInfo) bool { return f.Measures > 0 }) {
		def.Sections = slices.DeleteFunc(def.Sections, func(s reports.Section) bool { return s.Type == SectionRequirements })
	}
	return &def, true
}

// reportData is what the sections render from, loaded once per section.
type reportData struct {
	a       *Assessment
	fws     []*Framework
	zones   []Zone
	answers map[string]*Answer
	res     *Result
	lang    string
}

func load(ctx context.Context, env *reports.SectionEnv, p Params) (*reportData, error) {
	if env.DB == nil {
		return nil, fmt.Errorf("no data")
	}
	st := &Store{DB: env.DB}
	a, err := st.Get(ctx, env.OrgID, p.AssessmentID, nil)
	if err != nil {
		return nil, err
	}
	fws, zones, answers, err := st.Load(ctx, env.OrgID, p.AssessmentID)
	if err != nil {
		return nil, err
	}
	res, err := st.Score(ctx, env.OrgID, p.AssessmentID)
	if err != nil {
		return nil, err
	}
	return &reportData{a: a, fws: fws, zones: zones, answers: answers, res: res, lang: env.Language}, nil
}

func cell(s string) reports.Cell { return reports.Cell{Text: s} }

func numCell(v *float64, dec int, lang string) reports.Cell {
	if v == nil {
		return reports.Cell{Text: "—"}
	}
	x := *v
	return reports.Cell{Text: reports.FormatNumber(x, dec, lang), Num: &x, Decimals: dec}
}

func pct(v *float64, lang string) string {
	if v == nil {
		return "—"
	}
	return reports.FormatNumber(*v, 1, lang) + " %"
}

func valueName(v string, m *int, env *reports.SectionEnv) string {
	var s string
	switch v {
	case ValueYes:
		s = env.Word("Sì", "Yes")
	case ValuePartial:
		s = env.Word("Parziale", "Partial")
	case ValueNo:
		s = env.Word("No", "No")
	case ValueNA:
		s = env.Word("N/A", "N/A")
	default:
		s = env.Word("Non valutata", "Not assessed")
	}
	if m != nil {
		s += fmt.Sprintf(" · M%d", *m)
	}
	return s
}

func horizonName(h string, env *reports.SectionEnv) string {
	switch h {
	case HorizonQuickWin:
		return env.Word("Interventi rapidi (≤ 1 mese)", "Quick wins (≤ 1 month)")
	case Horizon3Months:
		return env.Word("Entro 3 mesi", "Within 3 months")
	case Horizon12Months:
		return env.Word("Entro 12 mesi", "Within 12 months")
	}
	return h
}

func levelName(l string, env *reports.SectionEnv) string {
	switch l {
	case "high":
		return env.Word("Alto", "High")
	case "medium":
		return env.Word("Medio", "Medium")
	}
	return env.Word("Basso", "Low")
}

func className(c string, env *reports.SectionEnv) string {
	switch c {
	case ClassLow:
		return env.Word("basso", "low")
	case ClassHigh:
		return env.Word("alto", "high")
	}
	return env.Word("medio", "medium")
}

func refsText(refs []Ref, lang string) string {
	parts := make([]string, 0, len(refs))
	for _, r := range refs {
		x := r.Ref
		if r.Uncertain {
			x += map[bool]string{true: " (to verify)", false: " (da verificare)"}[lang == "en"]
		}
		parts = append(parts, x)
	}
	return strings.Join(parts, "; ")
}

func scopeNames(ctx context.Context, db *sql.DB, org int, sc *Scope) []string {
	var out []string
	for _, id := range sc.SiteIDs {
		var n string
		if db.QueryRowContext(ctx, `SELECT name FROM sites WHERE id = $1 AND org_id = $2`, id, org).Scan(&n) == nil {
			out = append(out, n)
		}
	}
	for _, id := range sc.AreaIDs {
		var n string
		if db.QueryRowContext(ctx, `SELECT s.name || ' › ' || a.name FROM areas a JOIN sites s ON s.id = a.site_id WHERE a.id = $1 AND s.org_id = $2`,
			id, org).Scan(&n) == nil {
			out = append(out, n)
		}
	}
	return append(out, sc.Lines...)
}

func init() {
	reg := func(typ, it, en string, render func(context.Context, *reports.SectionEnv, *reportData, Params) (reports.Block, error)) {
		reports.RegisterSection(typ, reports.SectionKind{
			NameIt: "Assessment: " + it, NameEn: "Assessment: " + en,
			Validate: func(s *reports.Section) error { _, err := paramsOf(s); return err },
			Render: func(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
				p, err := paramsOf(s)
				if err != nil {
					return reports.Block{}, err
				}
				if env.DB != nil && !modules.Enabled(ctx, env.DB, env.OrgID, modules.Assessment) {
					return reports.Block{Title: s.Title, Text: env.Word("Il modulo Assessment è disattivato per questa organizzazione.",
						"The Assessment module is switched off for this organization.")}, nil
				}
				d, err := load(ctx, env, p)
				if err != nil {
					return reports.Block{Title: s.Title, Text: env.Word("Assessment non trovato.", "Assessment not found.")}, nil //nolint:nilerr // shown in the report
				}
				return render(ctx, env, d, p)
			},
			Check: func(ctx context.Context, db *sql.DB, org int, s *reports.Section) error {
				p, err := paramsOf(s)
				if err != nil || p.AssessmentID == 0 {
					return err
				}
				var ok bool
				if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM assessments WHERE id = $1 AND org_id = $2)`, p.AssessmentID, org).Scan(&ok); err != nil {
					return err
				}
				if !ok {
					return fmt.Errorf("assessment %d is not an assessment of this organization", p.AssessmentID)
				}
				return nil
			},
		})
	}
	reg(SectionOverview, "copertina, perimetro, metodo e firme", "cover, scope, method and sign-off", renderOverview)
	reg(SectionSummary, "sintesi per la direzione", "executive summary", renderSummary)
	reg(SectionDomains, "punteggi per dominio", "scores per domain", renderDomains)
	reg(SectionRequirements, "misure di base ACN, requisito per requisito", "ACN baseline measures, requirement by requirement", renderRequirements)
	reg(SectionSL, "livelli di sicurezza per zona (SL-A/SL-T)", "security levels per zone (SL-A/SL-T)", renderSL)
	reg(SectionGaps, "carenze per rischio", "gaps by risk", renderGaps)
	reg(SectionRoadmap, "piano di rientro", "remediation roadmap", renderRoadmap)
	reg(SectionDelta, "confronto con l'assessment precedente", "comparison with the previous assessment", renderDelta)
	reg(SectionMethod, "metodo, formule, fonti e limiti", "method, formulas, sources and limits", renderMethod)
	reg(SectionAnswers, "allegato: tutte le risposte", "annex: all answers", renderAnswers)
	reg(SectionEvidence, "allegato: evidenze", "annex: evidence", renderEvidence)

	sec := func(typ, title string, p Params) reports.Section {
		raw, _ := json.Marshal(p)
		return reports.Section{Type: typ, Title: title, Params: raw}
	}
	reports.RegisterTemplate(TemplateExecutive, &reports.Definition{
		Title: "Assessment di sicurezza OT — sintesi", Language: "it", Vertical: modules.Assessment,
		Header: reports.Header{ShowOrganization: true, ShowLogo: true, HidePeriod: true},
		Sections: []reports.Section{
			sec(SectionOverview, "Perimetro e metodo", Params{Brief: true}),
			sec(SectionSummary, "Sintesi", Params{}),
			sec(SectionRequirements, "Misure di base ACN", Params{Brief: true}),
			sec(SectionSL, "Livelli di sicurezza", Params{}),
			sec(SectionGaps, "Principali carenze", Params{Limit: 10}),
			sec(SectionRoadmap, "Piano di rientro", Params{Limit: 5}),
			sec(SectionDelta, "Rispetto al precedente", Params{}),
			sec(SectionMethod, "Limiti", Params{Brief: true}),
		},
	})
	reports.RegisterTemplate(TemplateTechnical, &reports.Definition{
		Title: "Assessment di sicurezza OT — rapporto tecnico", Language: "it", Vertical: modules.Assessment,
		Header: reports.Header{ShowOrganization: true, ShowLogo: true, HidePeriod: true},
		Sections: []reports.Section{
			sec(SectionOverview, "Perimetro", Params{}),
			sec(SectionMethod, "Metodo", Params{}),
			sec(SectionSummary, "Sintesi", Params{}),
			sec(SectionDomains, "Punteggi per dominio", Params{}),
			sec(SectionRequirements, "Misure di base ACN", Params{}),
			sec(SectionSL, "Livelli di sicurezza", Params{}),
			sec(SectionGaps, "Carenze", Params{}),
			sec(SectionRoadmap, "Piano di rientro", Params{}),
			sec(SectionDelta, "Rispetto al precedente", Params{}),
			sec(SectionAnswers, "Allegato A — Risposte", Params{}),
			sec(SectionEvidence, "Allegato B — Evidenze", Params{}),
		},
	})
}

func statusName(s string, env *reports.SectionEnv) string {
	switch s {
	case StatusFrozen:
		return env.Word("Firmato e congelato", "Signed off and frozen")
	case StatusReview:
		return env.Word("In revisione (bozza)", "Under review (draft)")
	}
	return env.Word("In corso (bozza)", "In progress (draft)")
}

func renderOverview(ctx context.Context, env *reports.SectionEnv, d *reportData, p Params) (reports.Block, error) {
	a := d.a
	b := reports.Block{Title: env.Word("Perimetro e metodo", "Scope and method")}
	if !p.Brief {
		b.Title = env.Word("Perimetro", "Scope")
	}
	rows := [][]string{
		{env.Word("Assessment", "Assessment"), a.Number + " — " + a.Title},
		{env.Word("Organizzazione", "Organization"), a.Organization},
		{env.Word("Stato", "Status"), statusName(a.Status, env)},
		{env.Word("Responsabile", "Lead assessor"), a.Lead},
		{env.Word("Valutatori", "Assessors"), strings.Join(a.Assessors, ", ")},
		{env.Word("Iniziato", "Started"), a.StartedAt.Format("2006-01-02")},
	}
	if names := scopeNames(ctx, env.DB, env.OrgID, &a.Scope); len(names) > 0 {
		rows = append(rows, []string{env.Word("Perimetro", "Scope"), strings.Join(names, "; ")})
	}
	if a.Scope.Description != "" {
		rows = append(rows, []string{env.Word("Descrizione del perimetro", "Scope description"), a.Scope.Description})
	}
	var fw []string
	for _, f := range d.fws {
		x := f.Name.In(d.lang) + " (" + f.Version + ")"
		if f.EntityType != "" {
			x += " — " + entityName(f.EntityType, d.lang)
		}
		fw = append(fw, x)
	}
	rows = append(rows, []string{env.Word("Riferimenti", "Frameworks"), strings.Join(fw, "; ")})
	if a.PreviousNumber != "" {
		rows = append(rows, []string{env.Word("Assessment precedente", "Previous assessment"), a.PreviousNumber})
	}
	if a.FrozenAt != nil {
		rows = append(rows, []string{env.Word("Congelato", "Frozen"), a.FrozenAt.UTC().Format("2006-01-02 15:04 UTC") + " — " + a.FrozenBy})
	}
	if a.Approval != nil {
		x := a.Approval.Name
		if a.Approval.Kind == "signature" {
			x = env.Word("Firma elettronica di ", "Electronic signature of ") + x
			if a.Approval.Meaning != "" {
				x += " (" + a.Approval.Meaning + ")"
			}
		} else {
			x = env.Word("Approvato da ", "Approved by ") + x
		}
		if a.Approval.Note != "" {
			x += " — " + a.Approval.Note
		}
		rows = append(rows, []string{env.Word("Approvazione", "Sign-off"), x})
	}
	if a.SnapshotHash != "" {
		rows = append(rows, []string{env.Word("Impronta (SHA-256)", "Fingerprint (SHA-256)"), a.SnapshotHash})
	} else {
		rows = append(rows, []string{env.Word("Impronta", "Fingerprint"), env.Word("bozza: non ancora congelato", "draft: not frozen yet")})
	}
	t := reports.Table{Text: true, Wrap: true, Columns: []string{"", ""}}
	for _, r := range rows {
		t.Rows = append(t.Rows, []reports.Cell{cell(r[0]), cell(r[1])})
	}
	b.Tables = append(b.Tables, t)
	if len(d.zones) > 0 {
		z := reports.Table{Caption: env.Word("Zone e livello di sicurezza obiettivo (SL-T)", "Zones and target security level (SL-T)"), Text: true, Wrap: true,
			Columns: []string{env.Word("Zona", "Zone"), "SL-T", env.Word("Descrizione", "Description")}}
		for xi := range d.zones {
			x := &d.zones[xi]
			desc := x.Description
			if names := scopeNames(ctx, env.DB, env.OrgID, &x.Scope); len(names) > 0 {
				desc = strings.TrimSpace(desc + " " + strings.Join(names, "; "))
			}
			z.Rows = append(z.Rows, []reports.Cell{cell(x.Name), cell(strconv.Itoa(x.SLT)), cell(desc)})
		}
		b.Tables = append(b.Tables, z)
	}
	if !p.Brief && a.Method != "" {
		b.Text = a.Method
	}
	return b, nil
}

func entityName(t, lang string) string {
	if t == EntityEssential {
		return word(lang, "requisiti dei soggetti essenziali", "requirements for essential entities")
	}
	return word(lang, "requisiti dei soggetti importanti", "requirements for important entities")
}

// ExecutiveText is the summary in words, from the figures.
func ExecutiveText(r *Result, a *Assessment, lang string) string {
	w := func(it, en string) string {
		if lang == "en" {
			return en
		}
		return it
	}
	var sb strings.Builder
	if r.Overall.Compliance == nil {
		return w("Nessuna risposta registrata: nessun punteggio.", "No answer recorded: no score.")
	}
	fmt.Fprintf(&sb, w("Conformità complessiva %s, maturità media %s su 5, su %d domande valutate (copertura %s).",
		"Overall compliance %s, average maturity %s out of 5, over %d assessed questions (coverage %s)."),
		pct(r.Overall.Compliance, lang), reports.FormatNumber(*r.Overall.Maturity, 1, lang), r.Overall.Answered,
		reports.FormatNumber(r.Overall.Coverage, 0, lang)+" %")
	high := 0
	for gi := range r.Gaps {
		g := &r.Gaps[gi]
		if g.Level == "high" {
			high++
		}
	}
	fmt.Fprintf(&sb, w(" Carenze: %d, di cui %d a rischio alto.", " Gaps: %d, %d of them high risk."), len(r.Gaps), high)
	// The weakest domains.
	type dom struct {
		name string
		c    float64
	}
	var doms []dom
	for fi := range r.Frameworks {
		f := &r.Frameworks[fi]
		for di := range f.Domains {
			d := &f.Domains[di]
			if d.Compliance != nil {
				doms = append(doms, dom{d.Name.In(lang), *d.Compliance})
			}
		}
	}
	sort.SliceStable(doms, func(i, j int) bool { return doms[i].c < doms[j].c })
	if len(doms) > 0 {
		var names []string
		for i := 0; i < len(doms) && i < 3; i++ {
			names = append(names, fmt.Sprintf("%s (%s)", doms[i].name, reports.FormatNumber(doms[i].c, 0, lang)+" %"))
		}
		fmt.Fprintf(&sb, w(" Aree più deboli: %s.", " Weakest areas: %s."), strings.Join(names, ", "))
	}
	for fi := range r.Frameworks {
		f := &r.Frameworks[fi]
		for zi := range f.Zones {
			z := &f.Zones[zi]
			below := 0
			for fri := range z.FRs {
				fr := &z.FRs[fri]
				if fr.SLA < fr.SLT {
					below++
				}
			}
			fmt.Fprintf(&sb, w(" Zona %s: %d requisiti fondamentali su 7 sotto il livello obiettivo SL %d.",
				" Zone %s: %d foundational requirements out of 7 below target SL %d."), z.Name, below, z.SLT)
		}
	}
	if len(r.Gaps) > 0 {
		q := r.Roadmap[0]
		fmt.Fprintf(&sb, w(" Il piano prevede %d interventi rapidi (circa %s giorni/uomo) e un impegno complessivo stimato di %s giorni/uomo.",
			" The plan has %d quick wins (about %s person-days) and an estimated total effort of %s person-days."),
			q.Gaps, reports.FormatNumber(q.EffortDays, 0, lang), reports.FormatNumber(r.EffortDays, 0, lang))
	}
	for fi := range r.Frameworks {
		if q := r.Frameworks[fi].Requirements; q != nil {
			fmt.Fprintf(&sb, w(" %s: requisiti soddisfatti %d su %d.", " %s: requirements met %d out of %d."), r.Frameworks[fi].Name.In(lang), q.Met, q.Total)
		}
	}
	if a != nil {
		// What a score does not mean goes wherever the score does.
		for i := range a.Frameworks {
			if n := a.Frameworks[i].ScoreNote.In(lang); n != "" {
				sb.WriteString(" " + n)
			}
		}
	}
	if a != nil && a.Status != StatusFrozen {
		sb.WriteString(w(" Documento in bozza: l'assessment non è ancora firmato.", " Draft document: the assessment is not signed off yet."))
	}
	return sb.String()
}

func renderSummary(_ context.Context, env *reports.SectionEnv, d *reportData, _ Params) (reports.Block, error) {
	r := d.res
	b := reports.Block{Title: env.Word("Sintesi", "Summary"), Text: ExecutiveText(r, d.a, d.lang)}
	high := 0
	for gi := range r.Gaps {
		g := &r.Gaps[gi]
		if g.Level == "high" {
			high++
		}
	}
	tile := func(label string, v *float64, dec int, unit string) reports.TileValue {
		t := reports.TileValue{Label: label, Value: "—", Unit: unit, Decimals: dec}
		if v != nil {
			x := *v
			t.Num, t.Value = &x, reports.FormatNumber(x, dec, d.lang)
		}
		return t
	}
	n := func(x int) *float64 { f := float64(x); return &f }
	b.Tiles = []reports.TileValue{
		tile(env.Word("Conformità", "Compliance"), r.Overall.Compliance, 1, "%"),
		tile(env.Word("Maturità (0–5)", "Maturity (0–5)"), r.Overall.Maturity, 1, ""),
		tile(env.Word("Carenze ad alto rischio", "High-risk gaps"), n(high), 0, ""),
		tile(env.Word("Impegno stimato", "Estimated effort"), &r.EffortDays, 0, env.Word("gg/uomo", "person-days")),
	}
	t := reports.Table{Columns: []string{env.Word("Riferimento", "Framework"), env.Word("Conformità %", "Compliance %"), env.Word("Maturità", "Maturity"),
		env.Word("Valutate", "Assessed"), env.Word("Copertura %", "Coverage %")}}
	for fi := range r.Frameworks {
		f := &r.Frameworks[fi]
		cov := f.Coverage
		t.Rows = append(t.Rows, []reports.Cell{cell(f.Name.In(d.lang)), numCell(f.Compliance, 1, d.lang), numCell(f.Maturity, 1, d.lang),
			cell(fmt.Sprintf("%d / %d", f.Answered, f.Applicable)), numCell(&cov, 0, d.lang)})
	}
	b.Tables = []reports.Table{t}
	// The domains of the first non-zone framework as a radar (bars when few).
	for fi := range r.Frameworks {
		f := &r.Frameworks[fi]
		if len(f.Zones) > 0 || len(f.Domains) < 3 {
			continue
		}
		ch := &reports.Chart{Kind: "radar", Max: 100, Unit: "%"}
		s := reports.ChartSeries{Name: env.Word("Conformità %", "Compliance %")}
		for dmi := range f.Domains {
			dm := &f.Domains[dmi]
			ch.Labels = append(ch.Labels, shortLabel(dm.Name.In(d.lang)))
			s.Values = append(s.Values, dm.Compliance)
		}
		ch.Series = []reports.ChartSeries{s}
		b.Chart = ch
		break
	}
	return b, nil
}

func shortLabel(s string) string {
	r := []rune(s)
	if len(r) > 28 {
		return string(r[:27]) + "…"
	}
	return s
}

func renderDomains(_ context.Context, env *reports.SectionEnv, d *reportData, _ Params) (reports.Block, error) {
	b := reports.Block{Title: env.Word("Punteggi per dominio", "Scores per domain")}
	for fi := range d.res.Frameworks {
		f := &d.res.Frameworks[fi]
		t := reports.Table{Caption: f.Name.In(d.lang), Columns: []string{env.Word("Dominio", "Domain"), env.Word("Conformità %", "Compliance %"),
			env.Word("Maturità", "Maturity"), env.Word("Valutate", "Assessed"), "N/A", env.Word("Da rivedere", "Flagged")}}
		for dmi := range f.Domains {
			dm := &f.Domains[dmi]
			t.Rows = append(t.Rows, []reports.Cell{cell(dm.Name.In(d.lang)), numCell(dm.Compliance, 1, d.lang), numCell(dm.Maturity, 1, d.lang),
				cell(fmt.Sprintf("%d / %d", dm.Answered, dm.Applicable)), cell(strconv.Itoa(dm.NA)), cell(strconv.Itoa(dm.Flagged))})
		}
		b.Tables = append(b.Tables, t)
	}
	if len(d.res.Frameworks) > 0 {
		ch := &reports.Chart{Kind: "bar", Unit: "%"}
		for fi := range d.res.Frameworks {
			f := &d.res.Frameworks[fi]
			s := reports.ChartSeries{Name: f.Name.In(d.lang)}
			for dmi := range f.Domains {
				dm := &f.Domains[dmi]
				ch.Labels = append(ch.Labels, dm.Key)
				vals := make([]*float64, len(ch.Labels))
				copy(vals, s.Values)
				vals[len(vals)-1] = dm.Compliance
				s.Values = vals
			}
			ch.Series = append(ch.Series, s)
		}
		// Every series as long as the labels.
		for i := range ch.Series {
			for len(ch.Series[i].Values) < len(ch.Labels) {
				ch.Series[i].Values = append(ch.Series[i].Values, nil)
			}
		}
		b.Chart = ch
	}
	return b, nil
}

// renderRequirements is the ACN baseline as its annex lays it out: measure,
// requirement, status, evidence, in the annex's order, with the count of the
// requirements met. Brief: one row per category.
func renderRequirements(ctx context.Context, env *reports.SectionEnv, d *reportData, p Params) (reports.Block, error) {
	b := reports.Block{Title: env.Word("Misure di base ACN, requisito per requisito", "ACN baseline measures, requirement by requirement")}
	if p.Brief {
		b.Title = env.Word("Misure di base ACN", "ACN baseline measures")
	}
	list, err := (&Store{DB: env.DB}).ListEvidence(ctx, env.OrgID, d.a.ID)
	if err != nil {
		return b, err
	}
	files := map[string][]string{}
	for i := range list {
		e := &list[i]
		files[e.Framework+"|"+e.QuestionID] = append(files[e.Framework+"|"+e.QuestionID], e.Filename)
	}
	var text []string
	for i, f := range d.fws {
		n := d.res.Frameworks[i].Requirements
		if n == nil {
			continue
		}
		text = append(text, fmt.Sprintf(env.Word("%s: requisiti soddisfatti %d su %d (%s). In parte: %d; non soddisfatti: %d; dichiarati non applicabili: %d; da valutare: %d.",
			"%s: requirements met %d out of %d (%s). Partly met: %d; not met: %d; declared not applicable: %d; to be assessed: %d."),
			f.Name.In(d.lang), n.Met, n.Total, entityName(f.EntityType, d.lang), n.Partly, n.NotMet, n.NA, n.Open))
		if p.Brief {
			b.Tables = append(b.Tables, requirementsByDomain(env, d, f))
		} else {
			b.Tables = append(b.Tables, requirementsTable(env, d, f, files))
		}
		if x := f.TextNote.In(d.lang); x != "" && !p.Brief {
			text = append(text, x)
		}
	}
	if len(text) == 0 {
		b.Text = env.Word("Questo assessment non usa il catalogo delle misure di base ACN.", "This assessment does not use the ACN baseline catalog.")
		return b, nil
	}
	text = append(text, env.Word("È un'autovalutazione: lo stato è quello dichiarato nell'intervista e le evidenze sono quelle allegate. Non è una certificazione né un'attestazione di conformità al D.Lgs. 138/2024.",
		"This is a self-assessment: the status is the one declared in the interview and the evidence is what was attached. It is neither a certification nor a statement of conformity with D.Lgs. 138/2024."))
	b.Text = strings.Join(text, "\n")
	return b, nil
}

func requirementsByDomain(env *reports.SectionEnv, d *reportData, f *Framework) reports.Table {
	t := reports.Table{Caption: f.Name.In(d.lang), Columns: []string{env.Word("Categoria", "Category"), env.Word("Requisiti", "Requirements"),
		env.Word("Soddisfatti", "Met"), env.Word("In parte", "Partly"), env.Word("Non soddisfatti", "Not met"), "N/A", env.Word("Da valutare", "To assess")}}
	by := map[string]*Requirements{}
	for i := range f.Questions {
		q := &f.Questions[i]
		if q.Measure == "" {
			continue
		}
		if by[q.Domain] == nil {
			by[q.Domain] = &Requirements{}
		}
		by[q.Domain].add(q, d.answers[AnswerKey(f.Key, q.ID, 0)])
	}
	num := func(n int) reports.Cell { v := float64(n); return numCell(&v, 0, d.lang) }
	for _, dom := range f.Domains {
		if n := by[dom.Key]; n != nil {
			t.Rows = append(t.Rows, []reports.Cell{cell(dom.Key + " " + dom.Name.In(d.lang)), num(n.Total), num(n.Met), num(n.Partly), num(n.NotMet), num(n.NA), num(n.Open)})
		}
	}
	return t
}

func requirementsTable(env *reports.SectionEnv, d *reportData, f *Framework, files map[string][]string) reports.Table {
	t := reports.Table{Caption: f.Name.In(d.lang), Text: true, Wrap: true, Columns: []string{env.Word("Misura", "Measure"), env.Word("Requisito", "Requirement"),
		env.Word("Stato", "Status"), env.Word("Evidenza", "Evidence")}}
	measure := ""
	for i := range f.Questions {
		q := &f.Questions[i]
		if q.Measure == "" {
			continue
		}
		m := q.Measure
		if m != measure {
			m += "\n" + f.MeasureName(q.Measure, d.lang)
		}
		measure = q.Measure
		st, ev := requirementStatus(env, q, d.answers[AnswerKey(f.Key, q.ID, 0)]), files[f.Key+"|"+q.ID]
		parts := cutParts(q.ID[strings.LastIndex(q.ID, "-")+1:]+". "+q.Text.In(d.lang), requirementPart)
		if len(ev) == 0 {
			ev = []string{env.Word("non allegata", "none attached")}
		}
		// A row holds six lines: a requirement longer than that goes on in
		// the next rows, so the act's text is printed whole.
		for j, x := range parts {
			row := []reports.Cell{cell(""), cell(x), cell(""), cell("")}
			if j == 0 {
				row = []reports.Cell{cell(m), cell(x), cell(st), cell(strings.Join(ev, "\n"))}
			}
			t.Rows = append(t.Rows, row)
		}
	}
	return t
}

func requirementStatus(env *reports.SectionEnv, q *Question, a *Answer) string {
	switch {
	case a == nil || a.Skipped || a.Value == "":
		return env.Word("Da valutare", "To be assessed")
	case a.Value == ValueNA:
		return env.Word("Non applicabile", "Not applicable")
	case satisfied(q, a):
		return env.Word("Soddisfatto", "Met")
	case a.Value == ValueNo:
		return env.Word("Non soddisfatto", "Not met")
	}
	return env.Word("In parte", "Partly met")
}

// requirementPart is how much of a requirement fits in the six lines of a
// wrapped row, with room to spare.
const requirementPart = 200

// cutParts cuts a text in parts of at most n characters, at the end of a line
// when it can and of a word otherwise.
func cutParts(s string, n int) []string {
	var out []string
	cur := ""
	for _, line := range strings.Split(s, "\n") {
		for len([]rune(line)) > n {
			r := []rune(line)
			at := strings.LastIndex(string(r[:n]), " ")
			if at <= 0 {
				at = len(string(r[:n]))
			}
			if cur != "" {
				out, cur = append(out, cur), ""
			}
			out, line = append(out, line[:at]), strings.TrimSpace(line[at:])
		}
		// Every line of its own takes at least one line of the row.
		if cur != "" && (len([]rune(cur))+len([]rune(line)) > n || strings.Count(cur, "\n") >= 3) {
			out, cur = append(out, cur), ""
		}
		if cur != "" {
			cur += "\n"
		}
		cur += line
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func renderSL(_ context.Context, env *reports.SectionEnv, d *reportData, _ Params) (reports.Block, error) {
	b := reports.Block{Title: env.Word("Livelli di sicurezza per zona (IEC 62443-3-3)", "Security levels per zone (IEC 62443-3-3)")}
	var zoneFw *FrameworkScore
	for i := range d.res.Frameworks {
		if len(d.res.Frameworks[i].Zones) > 0 {
			zoneFw = &d.res.Frameworks[i]
			break
		}
	}
	if zoneFw == nil {
		b.Text = env.Word("Nessun riferimento valutato per zona in questo assessment.", "No zone-scoped framework in this assessment.")
		return b, nil
	}
	b.Text = env.Word("SL-A (livello raggiunto) è il livello più alto, fino all'obiettivo SL-T, per cui tutti i requisiti del requisito fondamentale fino a quel livello sono soddisfatti (sì o non applicabile). È una stima dalle risposte, non una certificazione.",
		"SL-A (achieved) is the highest level, up to the target SL-T, at which every requirement of the foundational requirement up to that level is met (yes or not applicable). It is an estimate from the answers, not a certification.")
	ch := &reports.Chart{Kind: "radar", Max: 4}
	for fri := range zoneFw.Zones[0].FRs {
		fr := &zoneFw.Zones[0].FRs[fri]
		ch.Labels = append(ch.Labels, fr.FR)
	}
	sameTarget := true
	for zi := range zoneFw.Zones {
		z := &zoneFw.Zones[zi]
		t := reports.Table{Caption: fmt.Sprintf("%s — SL-T %d", z.Name, z.SLT), Columns: []string{env.Word("Requisito fondamentale", "Foundational requirement"),
			"SL-T", "SL-A", env.Word("Conformità %", "Compliance %"), env.Word("Valutate", "Assessed")}}
		s := reports.ChartSeries{Name: "SL-A " + z.Name}
		for fri := range z.FRs {
			fr := &z.FRs[fri]
			slt, sla := float64(fr.SLT), float64(fr.SLA)
			t.Rows = append(t.Rows, []reports.Cell{cell(fr.Name.In(d.lang)), numCell(&slt, 0, d.lang), numCell(&sla, 0, d.lang),
				numCell(fr.Compliance, 1, d.lang), cell(fmt.Sprintf("%d / %d", fr.Answered, fr.Applicable))})
			s.Values = append(s.Values, &sla)
		}
		b.Tables = append(b.Tables, t)
		if len(ch.Series) < 11 {
			ch.Series = append(ch.Series, s)
		}
		if z.SLT != zoneFw.Zones[0].SLT {
			sameTarget = false
		}
	}
	if sameTarget {
		target := reports.ChartSeries{Name: fmt.Sprintf("SL-T %d", zoneFw.Zones[0].SLT)}
		v := float64(zoneFw.Zones[0].SLT)
		for range ch.Labels {
			target.Values = append(target.Values, &v)
		}
		ch.Series = append([]reports.ChartSeries{target}, ch.Series...)
	}
	b.Chart = ch
	return b, nil
}

func gapTable(env *reports.SectionEnv, gaps []Gap, lang string, withRemediation bool) reports.Table {
	cols := []string{"#", env.Word("Rif.", "Ref."), env.Word("Domanda", "Question"), env.Word("Risposta", "Answer"), env.Word("Rischio", "Risk")}
	if withRemediation {
		cols = append(cols, env.Word("Intervento", "Remediation"), env.Word("Impegno", "Effort"))
	}
	t := reports.Table{Text: true, Wrap: true, Columns: cols}
	for i := range gaps {
		g := &gaps[i]
		ref := g.QuestionID
		if g.Zone != "" {
			ref += "\n" + g.Zone
		}
		row := []reports.Cell{cell(strconv.Itoa(i + 1)), cell(ref), cell(g.Text.In(lang)), cell(valueName(g.Value, g.Maturity, env)),
			cell(reports.FormatNumber(g.Risk, 1, lang) + " " + levelName(g.Level, env))}
		if withRemediation {
			row = append(row, cell(g.Remediation.In(lang)), cell(className(g.Effort, env)+" · "+reports.FormatNumber(g.EffortDays, 1, lang)+env.Word(" gg", " d")))
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

func renderGaps(_ context.Context, env *reports.SectionEnv, d *reportData, p Params) (reports.Block, error) {
	b := reports.Block{Title: env.Word("Carenze per rischio", "Gaps by risk")}
	gaps := d.res.Gaps
	if len(gaps) == 0 {
		b.Text = env.Word("Nessuna carenza tra le risposte date.", "No gap among the answers given.")
		return b, nil
	}
	b.Text = env.Word("Rischio = peso della domanda (1–5) × carenza (1 − punteggio: sì 0, parziale 0,5, no 1; maturità 1 − livello/5). Alto ≥ 3, medio ≥ 1,5.",
		"Risk = question weight (1–5) × gap (1 − score: yes 0, partial 0.5, no 1; maturity 1 − level/5). High ≥ 3, medium ≥ 1.5.")
	if p.Limit > 0 && len(gaps) > p.Limit {
		gaps = gaps[:p.Limit]
		b.Text += env.Word(fmt.Sprintf(" Le prime %d di %d.", p.Limit, len(d.res.Gaps)), fmt.Sprintf(" The first %d of %d.", p.Limit, len(d.res.Gaps)))
	}
	b.Tables = []reports.Table{gapTable(env, gaps, d.lang, true)}
	return b, nil
}

func renderRoadmap(_ context.Context, env *reports.SectionEnv, d *reportData, p Params) (reports.Block, error) {
	b := reports.Block{Title: env.Word("Piano di rientro", "Remediation roadmap")}
	r := d.res
	t := reports.Table{Columns: []string{env.Word("Orizzonte", "Horizon"), env.Word("Interventi", "Actions"), env.Word("Impegno (gg/uomo)", "Effort (person-days)"),
		env.Word("Rischio ridotto", "Risk reduced")}}
	for _, h := range r.Roadmap {
		g, e, rk := float64(h.Gaps), h.EffortDays, h.Risk
		t.Rows = append(t.Rows, []reports.Cell{cell(horizonName(h.Key, env)), numCell(&g, 0, d.lang), numCell(&e, 1, d.lang), numCell(&rk, 1, d.lang)})
	}
	b.Tables = []reports.Table{t}
	b.Text = env.Word("Interventi rapidi: impegno basso; entro 3 mesi: impegno medio; entro 12 mesi: impegno alto. Stima per carenza piena: 2, 8 e 25 giorni/uomo, proporzionale alla carenza; da confermare con il cliente.",
		"Quick wins: low effort; within 3 months: medium effort; within 12 months: high effort. Estimate per full gap: 2, 8 and 25 person-days, proportional to the gap; to be confirmed with the customer.")
	for _, h := range r.Roadmap {
		var gs []Gap
		for gi := range r.Gaps {
			g := &r.Gaps[gi]
			if g.Horizon == h.Key {
				gs = append(gs, *g)
			}
		}
		if len(gs) == 0 {
			continue
		}
		if p.Limit > 0 && len(gs) > p.Limit {
			gs = gs[:p.Limit]
		}
		x := reports.Table{Caption: horizonName(h.Key, env), Text: true, Wrap: true,
			Columns: []string{env.Word("Rif.", "Ref."), env.Word("Intervento", "Remediation"), env.Word("Rischio", "Risk"), env.Word("Costo", "Cost")}}
		for gi := range gs {
			g := &gs[gi]
			ref := g.QuestionID
			if g.Zone != "" {
				ref += " · " + g.Zone
			}
			x.Rows = append(x.Rows, []reports.Cell{cell(ref), cell(g.Remediation.In(d.lang)), cell(reports.FormatNumber(g.Risk, 1, d.lang)), cell(className(g.Cost, env))})
		}
		b.Tables = append(b.Tables, x)
	}
	return b, nil
}

func renderDelta(ctx context.Context, env *reports.SectionEnv, d *reportData, _ Params) (reports.Block, error) {
	b := reports.Block{Title: env.Word("Confronto con l'assessment precedente", "Comparison with the previous assessment")}
	if d.a.PreviousID == nil {
		b.Text = env.Word("Primo assessment: nessun confronto.", "First assessment: no comparison.")
		return b, nil
	}
	delta, err := (&Store{DB: env.DB}).DeltaOf(ctx, env.OrgID, d.a.ID)
	if err != nil {
		b.Text = env.Word("Confronto non disponibile.", "Comparison not available.")
		return b, nil //nolint:nilerr // shown in the report
	}
	b.Text = fmt.Sprintf(env.Word("Rispetto a %s: conformità da %s a %s; carenze da %d a %d.", "Compared with %s: compliance from %s to %s; gaps from %d to %d."),
		delta.PreviousNumber, pct(delta.Before, d.lang), pct(delta.After, d.lang), delta.GapsBefore, delta.GapsAfter)
	t := reports.Table{Columns: []string{env.Word("Dominio", "Domain"), env.Word("Prima %", "Before %"), env.Word("Dopo %", "After %"), env.Word("Variazione", "Change")}}
	for _, x := range delta.Domains {
		t.Rows = append(t.Rows, []reports.Cell{cell(x.Name.In(d.lang)), numCell(x.Before, 1, d.lang), numCell(x.After, 1, d.lang), numCell(x.Change, 1, d.lang)})
	}
	b.Tables = append(b.Tables, t)
	if len(delta.SL) > 0 {
		s := reports.Table{Caption: "SL-A", Columns: []string{env.Word("Zona", "Zone"), "FR", env.Word("Prima", "Before"), env.Word("Dopo", "After")}}
		for _, x := range delta.SL {
			bf, af := float64(x.Before), float64(x.After)
			s.Rows = append(s.Rows, []reports.Cell{cell(x.Zone), cell(x.FR), numCell(&bf, 0, d.lang), numCell(&af, 0, d.lang)})
		}
		b.Tables = append(b.Tables, s)
	}
	list := func(caption string, xs []AnswerDelta) {
		if len(xs) == 0 {
			return
		}
		t := reports.Table{Caption: caption, Text: true, Wrap: true, Columns: []string{env.Word("Rif.", "Ref."), env.Word("Domanda", "Question"),
			env.Word("Prima", "Before"), env.Word("Dopo", "After")}}
		for i, x := range xs {
			if i >= 30 {
				break
			}
			ref := x.QuestionID
			if x.Zone != "" {
				ref += " · " + x.Zone
			}
			t.Rows = append(t.Rows, []reports.Cell{cell(ref), cell(x.Text.In(d.lang)), cell(x.Before), cell(x.After)})
		}
		b.Tables = append(b.Tables, t)
	}
	list(env.Word("Migliorate", "Improved"), delta.Improved)
	list(env.Word("Peggiorate", "Worsened"), delta.Worsened)
	return b, nil
}

func renderMethod(_ context.Context, env *reports.SectionEnv, d *reportData, p Params) (reports.Block, error) {
	b := reports.Block{Title: env.Word("Metodo, formule e limiti", "Method, formulas and limits")}
	var sb strings.Builder
	if !p.Brief {
		sb.WriteString(env.Word("Punteggio di una risposta: sì 1, parziale 0,5, no 0; domande a maturità: livello/5. Le risposte «non applicabile» e quelle non date non contano.\n",
			"Score of an answer: yes 1, partial 0.5, no 0; maturity questions: level/5. «Not applicable» and missing answers do not count.\n"))
		sb.WriteString(env.Word("Conformità % di un dominio = Σ(peso × punteggio) / Σ peso × 100. Maturità = Σ(peso × livello) / Σ peso, dove il livello è quello registrato o 5 × punteggio.\n",
			"Domain compliance % = Σ(weight × score) / Σ weight × 100. Maturity = Σ(weight × level) / Σ weight, the level being the one recorded or 5 × score.\n"))
		sb.WriteString(env.Word("IEC 62443-3-3: ogni zona risponde ai requisiti (SR/RE) fino al suo SL-T; SL-A per requisito fondamentale è il livello più alto con tutti i requisiti fino a esso soddisfatti.\n",
			"IEC 62443-3-3: each zone answers the requirements (SR/RE) up to its SL-T; SL-A per foundational requirement is the highest level whose requirements up to it are all met.\n"))
		sb.WriteString(env.Word("Carenze ordinate per rischio = peso × (1 − punteggio).\n", "Gaps ranked by risk = weight × (1 − score).\n"))
	}
	for _, f := range d.fws {
		sb.WriteString(f.Name.In(d.lang) + " (" + f.Version + "): " + f.Notes.In(d.lang) + "\n")
	}
	sb.WriteString(env.Word("Questo documento è il risultato di un assessment tecnico-organizzativo basato su interviste ed evidenze campionarie: non costituisce parere legale, certificazione né attestazione di conformità.",
		"This document is the result of a technical and organizational assessment based on interviews and sampled evidence: it is not legal advice, a certification nor a statement of conformity."))
	b.Text = sb.String()
	if !p.Brief {
		t := reports.Table{Caption: env.Word("Fonti", "Sources"), Text: true, Wrap: true, Columns: []string{env.Word("Fonte", "Source"), env.Word("Nota", "Note")}}
		seen := map[string]bool{}
		for _, f := range d.fws {
			for _, s := range f.Sources {
				if seen[s.Title] {
					continue
				}
				seen[s.Title] = true
				note := s.Note.In(d.lang)
				if s.URL != "" {
					note = strings.TrimSpace(note + " " + s.URL)
				}
				t.Rows = append(t.Rows, []reports.Cell{cell(s.Title), cell(note)})
			}
		}
		b.Tables = []reports.Table{t}
	}
	return b, nil
}

func renderAnswers(_ context.Context, env *reports.SectionEnv, d *reportData, _ Params) (reports.Block, error) {
	b := reports.Block{Title: env.Word("Allegato — Tutte le risposte", "Annex — All answers")}
	for _, f := range d.fws {
		t := reports.Table{Caption: f.Name.In(d.lang), Text: true, Wrap: true, Columns: []string{env.Word("Rif.", "Ref."), env.Word("Domanda", "Question"),
			env.Word("Risposta", "Answer"), env.Word("Note", "Notes"), env.Word("Evid.", "Evid.")}}
		for _, it := range Items([]*Framework{f}, d.zones) {
			a := d.answers[AnswerKey(f.Key, it.Q.ID, it.ZoneID())]
			ref := it.Q.ID + "\n" + refsText(it.Q.Refs, d.lang)
			if it.Zone != nil {
				ref = it.Q.ID + " · " + it.Zone.Name + "\n" + refsText(it.Q.Refs, d.lang)
			}
			val, notes, ev := valueName("", nil, env), "", ""
			if a != nil {
				val = valueName(a.Value, a.Maturity, env)
				if a.Skipped {
					val = env.Word("Saltata", "Skipped")
				}
				if a.Flagged {
					val += env.Word(" ⚑ da rivedere", " ⚑ flagged")
				}
				if a.Carried {
					val += env.Word(" (riportata)", " (carried)")
				}
				notes = a.Notes
				if a.Evidence > 0 {
					ev = strconv.Itoa(a.Evidence)
				}
			}
			t.Rows = append(t.Rows, []reports.Cell{cell(ref), cell(it.Q.Text.In(d.lang)), cell(val), cell(notes), cell(ev)})
		}
		b.Tables = append(b.Tables, t)
	}
	return b, nil
}

func renderEvidence(ctx context.Context, env *reports.SectionEnv, d *reportData, _ Params) (reports.Block, error) {
	b := reports.Block{Title: env.Word("Allegato — Evidenze", "Annex — Evidence")}
	list, err := (&Store{DB: env.DB}).ListEvidence(ctx, env.OrgID, d.a.ID)
	if err != nil {
		return b, err
	}
	if len(list) == 0 {
		b.Text = env.Word("Nessuna evidenza allegata.", "No evidence attached.")
		return b, nil
	}
	zone := map[int64]string{}
	for zi := range d.zones {
		z := &d.zones[zi]
		zone[z.ID] = z.Name
	}
	b.Text = env.Word("I file sono conservati in OpenEdge; l'impronta SHA-256 li identifica ed è inclusa nell'istantanea firmata.",
		"The files are kept in OpenEdge; the SHA-256 fingerprint identifies them and is part of the signed snapshot.")
	t := reports.Table{Text: true, Wrap: true, Columns: []string{env.Word("File", "File"), env.Word("Domanda", "Question"), env.Word("Dimensione", "Size"),
		"SHA-256", env.Word("Caricato da", "Uploaded by")}}
	for ei := range list {
		e := &list[ei]
		q := e.QuestionID
		if q == "" {
			q = env.Word("(assessment)", "(assessment)")
		}
		if zn := zone[e.ZoneID]; zn != "" {
			q += " · " + zn
		}
		t.Rows = append(t.Rows, []reports.Cell{cell(e.Filename), cell(q), cell(reports.FormatNumber(float64(e.Size)/1024, 0, d.lang) + " KB"),
			cell(e.SHA256), cell(e.UploadedBy + " " + e.UploadedAt.Format("2006-01-02"))})
	}
	b.Tables = []reports.Table{t}
	return b, nil
}
