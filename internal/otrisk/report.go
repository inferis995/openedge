package otrisk

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/otassets"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The acceptance of a risk is an electronic signature when the Compliance
// pack's esignature module is on (required by default), an approval
// otherwise. The MCP server never accepts a risk.
const (
	ActionAccept = "ot_risk.accept"
	RecordType   = "ot_risk"
)

func riskRecord(ctx context.Context, db *sql.DB, org int, id string) (interface{}, int, error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return nil, 0, esign.ErrNotFound
	}
	r, err := (&Store{DB: db}).SignRecord(ctx, org, n)
	if errors.Is(err, ErrNotFound) {
		return nil, 0, esign.ErrNotFound
	}
	return r, 0, err
}

// Report sections (docs/modules/REPORTS.md, docs/modules/OT_RISK.md): the risk register and
// the heat map with the SL-T suggested per zone. With {"assessment_id": n}
// they are about the zones that assessment's zones refer to.
const (
	SectionRegister = "ot_risk_register"
	SectionHeatMap  = "ot_risk_heatmap"
	TemplateRisk    = "ot-risk-assessment"
)

// ReportParams are a section's settings.
type ReportParams struct {
	AssessmentID int64 `json:"assessment_id"`
	Limit        int   `json:"limit,omitempty"`
}

func reportParams(s *reports.Section) (ReportParams, error) {
	var p ReportParams
	if len(s.Params) > 0 {
		if err := json.Unmarshal(s.Params, &p); err != nil {
			return p, fmt.Errorf("params: %v", err)
		}
	}
	if p.Limit < 0 || p.Limit > 5000 {
		return p, fmt.Errorf("params.limit: 0 to 5000")
	}
	return p, nil
}

// scope are the inventory zones an assessment's zones refer to (nil: all).
func scope(ctx context.Context, db *sql.DB, org int, assessmentID int64) (map[int64]bool, error) {
	if assessmentID == 0 {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT zone_ref FROM assessment_zones WHERE assessment_id = $1 AND org_id = $2 AND zone_ref IS NOT NULL`,
		assessmentID, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	if len(out) == 0 {
		return nil, rows.Err()
	}
	return out, rows.Err()
}

func scoped(ctx context.Context, env *reports.SectionEnv, p ReportParams) (*Scales, []Risk, map[int64]bool, error) {
	st := &Store{DB: env.DB}
	sc, err := st.Settings(ctx, env.OrgID)
	if err != nil {
		return nil, nil, nil, err
	}
	all, err := st.List(ctx, env.OrgID, &Filter{})
	if err != nil {
		return nil, nil, nil, err
	}
	sco, err := scope(ctx, env.DB, env.OrgID, p.AssessmentID)
	if err != nil {
		return nil, nil, nil, err
	}
	if sco == nil {
		return sc, all, nil, nil
	}
	var out []Risk
	for ri := range all {
		r := &all[ri]
		for _, z := range r.zones() {
			if sco[z] {
				out = append(out, *r)
				break
			}
		}
	}
	return sc, out, sco, nil
}

func bandName(sc *Scales, key string, env *reports.SectionEnv) string {
	for _, b := range sc.Bands {
		if b.Key == key {
			return b.Name.In(env.Language)
		}
	}
	return key
}

func cell(s string) reports.Cell { return reports.Cell{Text: s} }

func num(v int) reports.Cell {
	x := float64(v)
	return reports.Cell{Text: strconv.Itoa(v), Num: &x}
}

func init() {
	esign.Actions = append(esign.Actions, esign.ActionDef{Key: ActionAccept,
		NameIt: "Accettazione di un rischio OT (IEC 62443-3-2)", NameEn: "OT risk acceptance (IEC 62443-3-2)",
		RecordType: RecordType, Meanings: []string{esign.MeaningApproved, esign.MeaningResponsible, esign.MeaningReviewed},
		DefaultRequired: true})
	esign.RegisterRecord(RecordType, riskRecord)

	reg := func(typ, it, en string, render func(context.Context, *reports.SectionEnv, ReportParams, string) (reports.Block, error)) {
		reports.RegisterSection(typ, reports.SectionKind{
			NameIt: "Sicurezza OT: " + it, NameEn: "OT security: " + en,
			Validate: func(s *reports.Section) error { _, err := reportParams(s); return err },
			Render: func(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
				p, err := reportParams(s)
				if err != nil {
					return reports.Block{}, err
				}
				if env.DB == nil {
					return reports.Block{Title: s.Title, Text: env.Word("Nessun dato.", "No data.")}, nil
				}
				if !modules.Enabled(ctx, env.DB, env.OrgID, modules.OTRisk) {
					return reports.Block{Title: s.Title, Text: env.Word("Il modulo è disattivato per questa organizzazione.",
						"The module is switched off for this organization.")}, nil
				}
				return render(ctx, env, p, s.Title)
			},
			Check: func(ctx context.Context, db *sql.DB, org int, s *reports.Section) error {
				p, err := reportParams(s)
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
	reg(SectionRegister, "registro dei rischi", "risk register", renderRegister)
	reg(SectionHeatMap, "mappa di calore e SL-T suggerito", "heat map and suggested SL-T", renderHeatMap)

	sec := func(typ, title string, p ReportParams) reports.Section {
		raw, _ := json.Marshal(p)
		return reports.Section{Type: typ, Title: title, Params: raw}
	}
	reports.RegisterTemplate(TemplateRisk, &reports.Definition{
		Title: "Analisi del rischio OT (IEC 62443-3-2)", Language: "it", Vertical: modules.OTRisk, Orientation: "landscape",
		Header: reports.Header{ShowOrganization: true, ShowLogo: true, HidePeriod: true},
		Sections: []reports.Section{
			sec(SectionHeatMap, "Mappa di calore e SL-T", ReportParams{}),
			sec(SectionRegister, "Registro dei rischi", ReportParams{}),
		},
	})
	// The assessment's technical report carries them before its annexes,
	// after the inventory's sections.
	if d, ok := reports.ShippedTemplates[assessment.TemplateTechnical]; ok {
		var secs []reports.Section
		added := false
		for i := range d.Sections {
			x := &d.Sections[i]
			if !added && (x.Type == assessment.SectionAnswers || x.Type == assessment.SectionEvidence) {
				secs = append(secs, sec(SectionHeatMap, "Analisi del rischio: mappa di calore e SL-T", ReportParams{}),
					sec(SectionRegister, "Registro dei rischi", ReportParams{Limit: 50}))
				added = true
			}
			secs = append(secs, *x)
		}
		d.Sections = secs
		reports.ShippedTemplates[assessment.TemplateTechnical] = d
	}
	_ = otassets.SectionZones // the inventory's sections register first (import order)
}

func renderRegister(ctx context.Context, env *reports.SectionEnv, p ReportParams, title string) (reports.Block, error) {
	sc, rs, _, err := scoped(ctx, env, p)
	if err != nil {
		return reports.Block{}, err
	}
	b := reports.Block{Title: title}
	if len(rs) == 0 {
		b.Text = env.Word("Nessun rischio registrato.", "No risk recorded.")
		return b, nil
	}
	sum := Summarize(rs)
	b.Tiles = []reports.TileValue{
		{Label: env.Word("Rischi", "Risks"), Value: strconv.Itoa(sum.Risks)},
		{Label: env.Word("Iniziali alti o critici", "High or critical inherent"), Value: strconv.Itoa(sum.InherentBands["high"] + sum.InherentBands["critical"])},
		{Label: env.Word("Residui oltre la soglia", "Residual above tolerable"), Value: strconv.Itoa(sum.AboveTolerable)},
		{Label: env.Word("Accettati", "Accepted"), Value: strconv.Itoa(sum.Accepted)},
	}
	b.Text = env.Word(fmt.Sprintf("Rischio = probabilità × impatto (1–25); l'impatto è il peggiore tra le categorie; le contromisure in vigore abbassano probabilità o impatto. Soglia di tollerabilità: %d.", sc.Tolerable),
		fmt.Sprintf("Risk = likelihood × impact (1–25); the impact is the worst of the categories; countermeasures in effect lower likelihood or impact. Tolerable threshold: %d.", sc.Tolerable))
	t := reports.Table{Wrap: true, Columns: []string{"N.", env.Word("Zona / condotto", "Zone / conduit"), env.Word("Scenario", "Scenario"),
		"P", "I", env.Word("Iniziale", "Inherent"), env.Word("Residuo", "Residual"), env.Word("Livello", "Level"), env.Word("Trattamento", "Treatment"),
		env.Word("Stato", "Status")}}
	limit := p.Limit
	if limit == 0 {
		limit = len(rs)
	}
	for i := range rs {
		r := &rs[i]
		if i >= limit {
			break
		}
		where := r.ZoneName
		if where == "" {
			where = r.ConduitName
		}
		st := env.Word("Valutato", "Assessed")
		switch {
		case r.AcceptanceValid:
			st = env.Word("Accettato da ", "Accepted by ") + r.Acceptance.Name
		case r.Status == "accepted":
			st = env.Word("Accettazione decaduta", "Acceptance lapsed")
		case r.NeedsDecision:
			st = env.Word("Da decidere", "Decision needed")
		}
		t.Rows = append(t.Rows, []reports.Cell{cell(r.Number), cell(where), cell(r.Title), num(r.Likelihood), num(r.Result.Impact), num(r.Result.Inherent),
			num(r.Result.Residual), cell(bandName(sc, r.Result.ResidualBand, env)), cell(treatmentName(r.Treatment, env)), cell(st)})
	}
	b.Tables = []reports.Table{t}
	return b, nil
}

func treatmentName(t string, env *reports.SectionEnv) string {
	switch t {
	case "reduce":
		return env.Word("Ridurre", "Reduce")
	case "accept":
		return env.Word("Accettare", "Accept")
	case "transfer":
		return env.Word("Trasferire", "Transfer")
	case "avoid":
		return env.Word("Evitare", "Avoid")
	}
	return "–"
}

// The cells of the matrix, in the steps of the web page: grey, then amber, then red.
var bandColors = map[string][3]uint8{"low": {232, 236, 234}, "medium": {250, 232, 196}, "high": {243, 200, 130}, "critical": {238, 176, 170}}

func heatDiagram(sc *Scales, rs []Risk, residual bool, x0 float64, label string) []reports.DiagramBox {
	m := HeatMap(sc, rs, residual)
	var out []reports.DiagramBox
	for ri, row := range m {
		for ci, c := range row {
			col := bandColors[sc.Level4(c.Score)]
			b := reports.DiagramBox{ID: fmt.Sprintf("%s-%d-%d", label, c.Likelihood, c.Impact), X: x0 + float64(ci)*60, Y: float64(ri)*44 + 20, W: 58, H: 42,
				Title: strconv.Itoa(c.Count), Subtitle: fmt.Sprintf("P%d × I%d", c.Likelihood, c.Impact), Fill: &col}
			if c.Count == 0 {
				b.Title = ""
			}
			if len(c.Risks) > 0 {
				b.Items = c.Risks
			}
			out = append(out, b)
		}
	}
	out = append(out, reports.DiagramBox{ID: label, X: x0, Y: 0, W: 298, H: 18, Title: label})
	return out
}

func renderHeatMap(ctx context.Context, env *reports.SectionEnv, p ReportParams, title string) (reports.Block, error) {
	sc, rs, sco, err := scoped(ctx, env, p)
	if err != nil {
		return reports.Block{}, err
	}
	b := reports.Block{Title: title}
	if len(rs) == 0 {
		b.Text = env.Word("Nessun rischio registrato.", "No risk recorded.")
		return b, nil
	}
	b.Text = env.Word("Righe: probabilità (5 in alto); colonne: impatto (1 a sinistra). A sinistra il rischio iniziale, a destra il residuo.",
		"Rows: likelihood (5 at the top); columns: impact (1 on the left). Inherent risk on the left, residual on the right.")
	boxes := heatDiagram(sc, rs, false, 0, env.Word("Rischio iniziale", "Inherent risk"))
	boxes = append(boxes, heatDiagram(sc, rs, true, 340, env.Word("Rischio residuo", "Residual risk"))...)
	b.Diagram = &reports.Diagram{Boxes: boxes}
	zones, err := (&otassets.Store{DB: env.DB}).Zones(ctx, env.OrgID)
	if err != nil {
		return b, err
	}
	var zs []otassets.Zone
	for zi := range zones {
		z := &zones[zi]
		if sco == nil || sco[z.ID] {
			zs = append(zs, *z)
		}
	}
	t := reports.Table{Wrap: true, Columns: []string{env.Word("Zona", "Zone"), env.Word("SL-T attuale", "Current SL-T"), env.Word("SL-T suggerito", "Suggested SL-T"),
		env.Word("Rischio determinante", "Driving risk"), env.Word("Esito", "Outcome")}}
	for _, z := range Suggest(sc, zs, rs, env.Language) {
		if z.Risks == 0 {
			continue
		}
		out := env.Word("Coerente", "Consistent")
		switch z.Status {
		case "raise":
			out = env.Word("Da alzare", "To be raised")
		case "above":
			out = env.Word("Superiore al necessario", "Above what the risk calls for")
		}
		t.Rows = append(t.Rows, []reports.Cell{cell(z.ZoneName), num(z.Current), num(z.Suggested), cell(z.Driver), cell(out)})
	}
	if len(t.Rows) > 0 {
		t.Caption = env.Word("SL-T dal rischio (IEC 62443-3-2, ZCR 5): basso → 1; medio → il livello dell'attaccante fino a 2; alto → il livello dell'attaccante; critico → almeno 3.",
			"SL-T from risk (IEC 62443-3-2, ZCR 5): low → 1; medium → the attacker's level up to 2; high → the attacker's level; critical → at least 3.")
		b.Tables = []reports.Table{t}
	}
	return b, nil
}
