package qms

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Report sections of the module (docs/modules/REPORTS.md):
//
//   - quality_8d: one discipline of a CAPA's 8D report (params
//     {"capa_id": n, "d": 1..8}); the shipped template capa-8d has the
//     eight, and GET /api/capa/{id}/8d.pdf fills it for one CAPA;
//   - quality_nc_summary: the period's NCs, the Pareto by defect, the cost
//     of poor quality and the CAPA figures.
const (
	Section8D      = "quality_8d"
	SectionSummary = "quality_nc_summary"
	Template8D     = "capa-8d"
)

// Params8D are the settings of a quality_8d section.
type Params8D struct {
	CapaID int64 `json:"capa_id"`
	D      int   `json:"d"`
}

func params8D(s *reports.Section) (Params8D, error) {
	var p Params8D
	if len(s.Params) > 0 {
		if err := json.Unmarshal(s.Params, &p); err != nil {
			return p, fmt.Errorf("params: %v", err)
		}
	}
	if p.D < 1 || p.D > 8 {
		return p, fmt.Errorf("params.d: the discipline, 1 to 8")
	}
	return p, nil
}

// Template8DFor is the 8D template filled for one CAPA.
func Template8DFor(capaID int64, lang string) *reports.Definition {
	d := reports.ShippedTemplates[Template8D]
	def := d
	def.Language = lang
	def.Sections = make([]reports.Section, len(d.Sections))
	copy(def.Sections, d.Sections)
	for i := range def.Sections {
		if def.Sections[i].Type != Section8D {
			continue
		}
		var p Params8D
		_ = json.Unmarshal(def.Sections[i].Params, &p)
		p.CapaID = capaID
		def.Sections[i].Params, _ = json.Marshal(p)
	}
	return &def
}

func init() {
	reports.RegisterSection(Section8D, reports.SectionKind{
		NameIt: "Qualità: una disciplina del rapporto 8D di una CAPA", NameEn: "Quality: one discipline of a CAPA's 8D report",
		Validate: func(s *reports.Section) error { _, err := params8D(s); return err },
		Render:   render8D,
		Check: func(ctx context.Context, db *sql.DB, org int, s *reports.Section) error {
			p, err := params8D(s)
			if err != nil || p.CapaID == 0 {
				return err
			}
			var ok bool
			if err = db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM quality_capa WHERE id = $1 AND org_id = $2)`, p.CapaID, org).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("CAPA %d is not a CAPA of this organization", p.CapaID)
			}
			return nil
		},
	})
	reports.RegisterSection(SectionSummary, reports.SectionKind{
		NameIt: "Qualità: non conformità, Pareto dei difetti, costo della non qualità, CAPA", NameEn: "Quality: non-conformities, defect Pareto, cost of poor quality, CAPA",
		Validate: func(*reports.Section) error { return nil },
		Render:   renderSummary,
	})
	secs := []reports.Section{}
	for d := 1; d <= 8; d++ {
		raw, _ := json.Marshal(Params8D{D: d})
		secs = append(secs, reports.Section{Type: Section8D, Title: titles8D[d-1][0], Params: raw})
	}
	reports.RegisterTemplate(Template8D, &reports.Definition{
		Title: "Rapporto 8D", Language: "it", Vertical: modules.QualityNC,
		Header: reports.Header{ShowOrganization: true, ShowLogo: true}, Sections: secs,
	})
	reports.RegisterTemplate("quality-monthly", &reports.Definition{
		Title: "Qualità mensile", Language: "it", Vertical: modules.QualityNC,
		Header: reports.Header{ShowOrganization: true, ShowLogo: true},
		Sections: []reports.Section{
			{Type: reports.SectionText, Title: "Qualità", Text: "Organizzazione: {{organization}}. Periodo: {{period}}.\n" +
				"Costo della non qualità: scarti, rilavorazioni e resi delle non conformità aperte nel periodo."},
			{Type: SectionSummary, Title: "Non conformità e CAPA"},
		},
	})
}

var titles8D = [8][2]string{
	{"D1 · Gruppo di lavoro", "D1 · Team"},
	{"D2 · Descrizione del problema", "D2 · Problem description"},
	{"D3 · Azioni di contenimento", "D3 · Containment actions"},
	{"D4 · Causa radice", "D4 · Root cause"},
	{"D5 · Azioni correttive scelte", "D5 · Chosen corrective actions"},
	{"D6 · Attuazione e verifica", "D6 · Implementation and validation"},
	{"D7 · Azioni preventive", "D7 · Preventive actions"},
	{"D8 · Chiusura e riconoscimento", "D8 · Closure and recognition"},
}

func textTable(caption string, cols []string, rows [][]string) reports.Table {
	t := reports.Table{Caption: caption, Text: true, Columns: cols}
	for _, r := range rows {
		cells := make([]reports.Cell, len(r))
		for i, x := range r {
			cells[i] = reports.Cell{Text: x}
		}
		t.Rows = append(t.Rows, cells)
	}
	return t
}

//nolint:gocyclo // one case per discipline of the 8D
func render8D(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
	p, err := params8D(s)
	if err != nil {
		return reports.Block{}, err
	}
	b := reports.Block{Title: env.Word(titles8D[p.D-1][0], titles8D[p.D-1][1])}
	if s.Title != "" && s.Title != titles8D[p.D-1][0] {
		b.Title = s.Title
	}
	if env.DB == nil {
		b.Text = env.Word("Nessun dato.", "No data.")
		return b, nil
	}
	if !modules.Enabled(ctx, env.DB, env.OrgID, modules.QualityNC) {
		b.Text = env.Word("Il modulo Non conformità e CAPA è disattivato per questa organizzazione.",
			"The Non-conformities and CAPA module is switched off for this organization.")
		return b, nil
	}
	if p.CapaID == 0 {
		b.Text = env.Word("Nessuna CAPA indicata (params.capa_id).", "No CAPA named (params.capa_id).")
		return b, nil
	}
	st := &Store{DB: env.DB}
	c, err := st.GetCAPA(ctx, env.OrgID, p.CapaID)
	if errors.Is(err, ErrNotFound) {
		b.Text = env.Word("CAPA non trovata.", "CAPA not found.")
		return b, nil
	}
	if err != nil {
		return b, err
	}
	w := env.Word
	day := func(t interface{ Format(string) string }) string { return t.Format("2006-01-02") }
	dash := func(x string) string {
		if strings.TrimSpace(x) == "" {
			return "—"
		}
		return x
	}
	// Long texts are paragraphs (a table cell is one line in the PDF).
	actionText := func(kinds ...string) string {
		var lines []string
		for i := range c.Actions {
			a := &c.Actions[i]
			for _, k := range kinds {
				if a.Kind != k {
					continue
				}
				line := "• " + a.Description + " — " + dash(a.Owner)
				if a.DueAt != nil {
					line += ", " + w("scadenza", "due") + " " + day(a.DueAt.In(env.Zone))
				}
				line += ": " + w(map[string]string{"open": "aperta", "done": "fatta", "cancelled": "annullata"}[a.Status], a.Status)
				if a.DoneAt != nil {
					line += " " + w("il", "on") + " " + day(a.DoneAt.In(env.Zone)) + " (" + a.DoneBy + ")"
				}
				if strings.TrimSpace(a.Evidence) != "" {
					line += ". " + w("Evidenza", "Evidence") + ": " + a.Evidence
				}
				lines = append(lines, line)
			}
		}
		return strings.Join(lines, "\n")
	}
	join := func(parts ...string) string {
		var keep []string
		for _, x := range parts {
			if strings.TrimSpace(x) != "" {
				keep = append(keep, x)
			}
		}
		return strings.Join(keep, "\n\n")
	}
	switch p.D {
	case 1:
		b.Text = fmt.Sprintf("%s %s · %s\n%s: %s · %s: %s · %s: %s", c.Number, c.Title, w(map[string]string{"corrective": "correttiva",
			"preventive": "preventiva"}[c.Kind], c.Kind), w("Responsabile", "Owner"), dash(c.Owner), w("Aperta il", "Opened on"),
			day(c.CreatedAt.In(env.Zone)), w("Stato", "Status"), c.Status)
		rows := [][]string{}
		for _, m := range c.Team {
			rows = append(rows, []string{m})
		}
		if len(rows) > 0 {
			b.Tables = append(b.Tables, textTable("", []string{w("Membri del gruppo", "Team members")}, rows))
		}
	case 2:
		var ncs []string
		for _, r := range c.NCs {
			if n, err := st.GetNC(ctx, env.OrgID, r.ID); err == nil {
				defects := []string{}
				for _, d := range n.Defects {
					defects = append(defects, fmt.Sprintf("%s ×%g", d.Code, d.Qty))
				}
				line := fmt.Sprintf("• %s %s — %s", n.Number, n.Title, n.Source)
				if n.Article != "" {
					line += ", " + w("articolo", "article") + " " + n.Article
				}
				if n.LotCode != "" {
					line += ", " + w("lotto", "lot") + " " + n.LotCode
				}
				line += fmt.Sprintf(", %g %s", n.QtyAffected, n.UOM)
				if len(defects) > 0 {
					line += ", " + w("difetti", "defects") + " " + strings.Join(defects, ", ")
				}
				ncs = append(ncs, line)
			}
		}
		b.Text = join(dash(c.Problem), strings.Join(ncs, "\n"))
	case 3:
		b.Text = join(dash(c.Containment), actionText("containment"))
	case 4:
		var whys []string
		for i, x := range c.Whys {
			whys = append(whys, fmt.Sprintf("%d. %s → %s", i+1, x.Question, x.Answer))
		}
		names := map[string][2]string{"man": {"Manodopera", "Man"}, "machine": {"Macchina", "Machine"}, "method": {"Metodo", "Method"},
			"material": {"Materiale", "Material"}, "measurement": {"Misura", "Measurement"}, "environment": {"Ambiente", "Environment"}}
		var fish []string
		for _, k := range IshikawaCategories {
			if len(c.Ishikawa[k]) > 0 {
				fish = append(fish, w(names[k][0], names[k][1])+": "+strings.Join(c.Ishikawa[k], "; "))
			}
		}
		parts := []string{w("Causa radice", "Root cause") + ": " + dash(c.RootCause)}
		if len(whys) > 0 {
			parts = append(parts, w("5 perché", "5 Whys")+"\n"+strings.Join(whys, "\n"))
		}
		if len(fish) > 0 {
			parts = append(parts, w("Ishikawa (6M)", "Ishikawa (6M)")+"\n"+strings.Join(fish, "\n"))
		}
		b.Text = join(parts...)
	case 5:
		b.Text = actionText("corrective")
		if b.Text == "" {
			b.Text = w("Nessuna azione correttiva.", "No corrective action.")
		}
	case 6:
		done, open := 0, 0
		for i := range c.Actions {
			a := &c.Actions[i]
			if a.Kind == "containment" {
				continue
			}
			switch a.Status {
			case "done":
				done++
			case "open":
				open++
			}
		}
		b.Text = fmt.Sprintf("%s: %d · %s: %d", w("Azioni fatte", "Actions done"), done, w("Azioni aperte", "Actions open"), open)
		if c.EffectivenessDueAt != nil {
			b.Text += fmt.Sprintf("\n%s: %s", w("Verifica di efficacia prevista il", "Effectiveness check due on"), day(c.EffectivenessDueAt.In(env.Zone)))
		}
		if c.EffectivenessResult != "" {
			res := w("efficaci", "effective")
			if c.EffectivenessResult != "effective" {
				res = w("non efficaci", "not effective")
			}
			at := ""
			if c.EffectivenessAt != nil {
				at = day(c.EffectivenessAt.In(env.Zone))
			}
			b.Text += fmt.Sprintf("\n%s: %s (%s, %s)\n%s", w("Esito della verifica", "Check result"), res, c.EffectivenessBy, at, c.EffectivenessNotes)
		}
	case 7:
		b.Text = actionText("preventive")
		if b.Text == "" {
			b.Text = w("Nessuna azione preventiva.", "No preventive action.")
		}
	case 8:
		b.Text = dash(c.Recognition)
		if c.ClosedAt != nil {
			b.Text += fmt.Sprintf("\n%s %s, %s", w("Chiusa da", "Closed by"), c.ClosedBy, day(c.ClosedAt.In(env.Zone)))
		} else {
			b.Text += "\n" + w("La CAPA non è ancora chiusa.", "The CAPA is not closed yet.")
		}
		if c.CloseSignatureID != nil {
			var name, meaning, at string
			if env.DB.QueryRowContext(ctx, `SELECT COALESCE(printed_name, ''), meaning, to_char(signed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI') || ' UTC'
				FROM esign_signatures WHERE id = $1 AND org_id = $2`, *c.CloseSignatureID, env.OrgID).Scan(&name, &meaning, &at) == nil {
				b.Tables = append(b.Tables, textTable(w("Firma elettronica", "Electronic signature"), []string{w("Firmatario", "Signer"),
					w("Significato", "Meaning"), w("Data e ora", "Date and time")}, [][]string{{name, meaning, at}}))
			}
		}
	}
	return b, nil
}

func renderSummary(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
	if env.DB == nil {
		return reports.Block{Text: env.Word("Nessun dato.", "No data.")}, nil
	}
	if !modules.Enabled(ctx, env.DB, env.OrgID, modules.QualityNC) {
		return reports.Block{Text: env.Word("Il modulo Non conformità e CAPA è disattivato per questa organizzazione.",
			"The Non-conformities and CAPA module is switched off for this organization.")}, nil
	}
	st := &Store{DB: env.DB}
	k, err := st.KPIsOver(ctx, env.OrgID, env.From, env.To)
	if err != nil {
		return reports.Block{}, err
	}
	lang := env.Language
	tile := func(it, en string, v float64, dec int, unit string) reports.TileValue {
		x := v
		return reports.TileValue{Label: env.Word(it, en), Value: reports.FormatNumber(v, dec, lang), Num: &x, Unit: unit, Decimals: dec}
	}
	pct := func(p *float64) float64 {
		if p == nil {
			return 0
		}
		return *p
	}
	tiles := []reports.TileValue{
		tile("Non conformità aperte nel periodo", "NCs opened", float64(k.Opened), 0, ""),
		tile("Chiuse", "Closed", float64(k.Closed), 0, ""),
		tile("Aperte ora", "Open now", float64(k.OpenNow), 0, ""),
		tile("Scadute", "Overdue", float64(k.OverdueNow), 0, ""),
		tile("Costo della non qualità", "Cost of poor quality", k.COPQ.Total, 2, k.Currency),
		tile("CAPA chiuse in tempo", "CAPA closed on time", pct(k.CAPAOnTimeRate), 1, "%"),
		tile("Azioni fatte in tempo", "Actions done on time", pct(k.ActionsOnTimeRate), 1, "%"),
		tile("CAPA efficaci", "CAPA effective", pct(k.EffectivenessRate), 1, "%"),
	}
	bars, err := st.Pareto(ctx, env.OrgID, "defect", "count", env.From, env.To)
	if err != nil {
		return reports.Block{}, err
	}
	num := func(v float64, dec int) reports.Cell {
		x := v
		return reports.Cell{Text: reports.FormatNumber(v, dec, lang), Num: &x, Decimals: dec}
	}
	t := reports.Table{Caption: env.Word("Pareto dei difetti", "Defect Pareto"), Columns: []string{env.Word("Difetto", "Defect"),
		env.Word("Non conformità", "NCs"), env.Word("Quantità", "Quantity"), env.Word("Costo", "Cost"), "%", env.Word("% cumulata", "Cumulative %")}}
	for _, b := range bars {
		t.Rows = append(t.Rows, []reports.Cell{{Text: b.Key + " " + b.Label}, num(float64(b.Count), 0), num(b.Qty, 1), num(b.Cost, 2),
			num(b.Share, 1), num(b.Cumulative, 1)})
	}
	cost := reports.Table{Caption: env.Word("Costo della non qualità per mese", "Cost of poor quality by month"), Columns: []string{
		env.Word("Mese", "Month"), env.Word("Non conformità", "NCs"), env.Word("Scarti", "Scrap"), env.Word("Rilavorazioni", "Rework"),
		env.Word("Resi", "Returns"), env.Word("Altro", "Other"), env.Word("Totale", "Total")}}
	for _, m := range k.COPQByMonth {
		cost.Rows = append(cost.Rows, []reports.Cell{{Text: m.Month}, num(float64(m.NCs), 0), num(m.Cost.Scrap, 2), num(m.Cost.Rework, 2),
			num(m.Cost.Return, 2), num(m.Cost.Other, 2), num(m.Cost.Total, 2)})
	}
	b := reports.Block{Tiles: tiles}
	if len(t.Rows) > 0 {
		b.Tables = append(b.Tables, t)
	}
	if len(cost.Rows) > 0 {
		b.Tables = append(b.Tables, cost)
	}
	if len(b.Tables) == 0 {
		b.Text = env.Word("Nessuna non conformità nel periodo.", "No non-conformity in the period.")
	}
	return b, nil
}
