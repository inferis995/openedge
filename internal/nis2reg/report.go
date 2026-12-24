package nis2reg

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Report sections of the module (docs/modules/REPORTS.md), one per register,
// so a scheduled report can take only some; the template has them all.
const (
	SectionDuties    = "nis2_registers_duties"
	SectionDocuments = "nis2_registers_documents"
	SectionSuppliers = "nis2_registers_suppliers"
	SectionTraining  = "nis2_registers_training"
	SectionServices  = "nis2_registers_services"

	TemplateRegisters = "nis2-registers"
)

// sections, in the order of the page.
var sections = []struct {
	key    string
	title  Text
	render func(r *registers, env *reports.SectionEnv) reports.Block
}{
	{SectionDuties, Text{It: "Adempimenti", En: "Duties"}, renderDuties},
	{SectionDocuments, Text{It: "Documenti approvati dagli organi di amministrazione", En: "Documents approved by the management bodies"}, renderDocuments},
	{SectionSuppliers, Text{It: "Fornitori rilevanti", En: "Relevant suppliers"}, renderSuppliers},
	{SectionTraining, Text{It: "Formazione", En: "Training"}, renderTraining},
	{SectionServices, Text{It: "Attività e servizi", En: "Activities and services"}, renderServices},
}

// Template is the registers' report in a language.
func Template(lang string) *reports.Definition {
	def := reports.ShippedTemplates[TemplateRegisters]
	def.Language = lang
	def.Title = Text{It: "Registri NIS2", En: "NIS2 registers"}.In(lang)
	def.Sections = make([]reports.Section, 0, len(sections))
	for _, x := range sections {
		def.Sections = append(def.Sections, reports.Section{Type: x.key, Title: x.title.In(lang)})
	}
	return &def
}

func init() {
	tpl := &reports.Definition{Title: "Registri NIS2", Language: "it", Vertical: modules.NIS2Registers, Orientation: "landscape",
		Header: reports.Header{ShowOrganization: true, ShowLogo: true, HidePeriod: true}}
	for i := range sections {
		x := sections[i]
		reports.RegisterSection(x.key, reports.SectionKind{
			NameIt: "Registri NIS2: " + strings.ToLower(x.title.It[:1]) + x.title.It[1:], NameEn: "NIS2 registers: " + strings.ToLower(x.title.En[:1]) + x.title.En[1:],
			Validate: func(s *reports.Section) error {
				if len(s.Params) > 0 && string(s.Params) != "null" && string(s.Params) != "{}" {
					var p map[string]json.RawMessage
					if json.Unmarshal(s.Params, &p) != nil || len(p) > 0 {
						return fmt.Errorf("%s takes no params", x.key)
					}
				}
				return nil
			},
			Render: func(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
				title := s.Title
				if title == "" {
					title = x.title.In(env.Language)
				}
				if env.DB == nil {
					return reports.Block{Title: title, Text: env.Word("Nessun dato.", "No data.")}, nil
				}
				if !modules.Enabled(ctx, env.DB, env.OrgID, modules.NIS2Registers) {
					return reports.Block{Title: title, Text: env.Word("Il modulo Registri NIS2 è disattivato per questa organizzazione.",
						"The NIS2 registers module is switched off for this organization.")}, nil
				}
				r, err := (&Store{DB: env.DB}).load(ctx, env.OrgID)
				if err != nil {
					return reports.Block{}, err
				}
				b := x.render(r, env)
				b.Title = title
				return b, nil
			},
		})
		tpl.Sections = append(tpl.Sections, reports.Section{Type: x.key, Title: x.title.It})
	}
	reports.RegisterTemplate(TemplateRegisters, tpl)
}

func cell(s string) reports.Cell {
	if s == "" {
		s = "—"
	}
	return reports.Cell{Text: s}
}

func row(cells ...string) []reports.Cell {
	out := make([]reports.Cell, 0, len(cells))
	for _, c := range cells {
		out = append(out, cell(c))
	}
	return out
}

func tile(label string, v int) reports.TileValue {
	f := float64(v)
	return reports.TileValue{Label: label, Value: fmt.Sprint(v), Num: &f}
}

// table is a list, or the sentence that says it is empty.
func table(env *reports.SectionEnv, b *reports.Block, caption string, columns []string, rows [][]reports.Cell, emptyIt, emptyEn string) {
	if len(rows) == 0 {
		if b.Text != "" {
			b.Text += "\n"
		}
		b.Text += env.Word(emptyIt, emptyEn)
		return
	}
	b.Tables = append(b.Tables, reports.Table{Caption: caption, Text: true, Wrap: true, Columns: columns, Rows: rows})
}

func stateLabel(st, lang string) string {
	return map[string]Text{StateUpcoming: {It: "non ancora aperto", En: "not open yet"}, StateOpen: {It: "da fare", En: "to do"},
		StateOverdue: {It: "SCADUTO", En: "OVERDUE"}, StateDone: {It: "fatto", En: "done"}, StateNotApplicable: {It: "non applicabile", En: "not applicable"},
		StateNoDate: {It: "manca la data della comunicazione", En: "the notice's day is missing"}}[st].In(lang)
}

func renderDuties(r *registers, env *reports.SectionEnv) reports.Block {
	w, lang := env.Word, env.Language
	sum := r.summary()
	b := reports.Block{Tiles: []reports.TileValue{tile(w("Fatti", "Done"), sum.Duties[StateDone]), tile(w("Da fare", "To do"), sum.Duties[StateOpen]),
		tile(w("Scaduti", "Overdue"), sum.Duties[StateOverdue])}}
	head := []string{}
	if r.settings.ListedOn != "" {
		head = append(head, w("Comunicazione di inserimento nell'elenco: ", "Listing notice: ")+r.settings.ListedOn)
	}
	head = append(head, fmt.Sprintf(w("Calendario %s, aggiornato al %s. ", "Calendar %s, updated on %s. "), MustCatalog().Version, MustCatalog().Updated)+MustCatalog().Disclaimer.In(lang))
	b.Text = strings.Join(head, "\n")
	rows := [][]reports.Cell{}
	for i := range r.duties {
		d := &r.duties[i]
		title := d.Title.In(lang)
		if d.Rule == RuleYearly {
			title += " " + d.Occurrence
		}
		if d.EventNote != "" {
			title += ": " + d.EventNote
		}
		window := d.Due
		if d.From != "" && d.Due != "" && d.From != d.Due {
			window = d.From + " → " + d.Due
		}
		refs := make([]string, 0, len(d.Refs))
		for _, x := range d.Refs {
			refs = append(refs, refText(&x, lang))
		}
		if d.Uncertain {
			refs = append(refs, w("termine da verificare", "term to be verified"))
		}
		done := ""
		switch d.Status {
		case StatusDone:
			done = d.DoneOn + " · " + d.DoneBy
			if d.Late {
				done += w(" (in ritardo)", " (late)")
			}
		case StatusNotApplicable:
			done = d.Reason
		}
		receipts := make([]string, 0, len(d.Receipts)+1)
		if d.Reference != "" {
			receipts = append(receipts, d.Reference)
		}
		for _, f := range d.Receipts {
			receipts = append(receipts, f.Filename)
		}
		rows = append(rows, row(title, window, strings.Join(refs, "; "), d.OwnerName, stateLabel(d.State, lang), done, strings.Join(receipts, ", ")))
	}
	table(env, &b, "", []string{w("Adempimento", "Duty"), w("Finestra", "Window"), w("Fonte", "Source"), w("Responsabile", "Owner"), w("Stato", "State"),
		w("Fatto il, da chi", "Done on, by"), w("Ricevuta", "Receipt")}, rows, "Nessun adempimento.", "No duties.")
	return b
}

// refText is a legal reference with its source, marked when it was not
// verified.
func refText(x *Ref, lang string) string {
	s := x.Ref
	for _, src := range MustCatalog().Sources {
		if src.Key == x.Source {
			s = src.Title + ", " + x.Ref
		}
	}
	if x.Uncertain {
		s += Text{It: " (da verificare)", En: " (to be verified)"}.In(lang)
	}
	return s
}

func renderDocuments(r *registers, env *reports.SectionEnv) reports.Block {
	w, lang := env.Word, env.Language
	sum := r.summary()
	b := reports.Block{Tiles: []reports.TileValue{tile(w("Documenti attesi", "Expected documents"), sum.ExpectedDocuments),
		tile(w("Con una versione approvata", "With an approved version"), sum.ApprovedDocuments)}}
	if len(sum.MissingDocuments) > 0 {
		names := make([]string, 0, len(sum.MissingDocuments))
		for _, k := range sum.MissingDocuments {
			names = append(names, MustCatalog().docType(k).Title.In(lang))
		}
		b.Text = w("Senza una versione approvata: ", "Without an approved version: ") + strings.Join(names, "; ") + "."
	}
	rows := [][]reports.Cell{}
	for i := range r.documents {
		d := &r.documents[i]
		if d.Retired {
			continue
		}
		version, approval, sha := "", "", ""
		if v := d.Approved(); v != nil {
			version = v.Version
			approval = v.ApprovedOn + " · " + v.ApproverName + ", " + v.ApproverRole
			if v.ApprovalKind == "signature" {
				approval += w(" (firma elettronica di ", " (electronic signature of ") + v.SignatureName + ")"
			}
			if v.File != nil {
				sha = v.File.SHA256
			} else {
				sha = v.Location
			}
		} else if len(d.Versions) > 0 {
			version, approval = d.Versions[0].Version, w("bozza, non approvata", "draft, not approved")
		}
		review := d.NextReviewOn
		if d.ReviewOverdue {
			review += w(" — SCADUTA", " — OVERDUE")
		}
		rows = append(rows, row(d.Title, strings.Join(d.MeasureCodes, ", "), version, approval, review, d.OwnerName, sha))
	}
	table(env, &b, "", []string{w("Documento", "Document"), w("Misure", "Measures"), w("Versione", "Version"), w("Approvazione", "Approval"),
		w("Prossima revisione", "Next review"), w("Responsabile", "Owner"), w("Impronta SHA-256 o posizione", "SHA-256 fingerprint or place")}, rows,
		"Nessun documento nel registro.", "No documents in the register.")
	return b
}

func renderSuppliers(r *registers, env *reports.SectionEnv) reports.Block {
	w, lang := env.Word, env.Language
	cat := MustCatalog()
	sum := r.summary()
	b := reports.Block{Tiles: []reports.TileValue{tile(w("Fornitori", "Suppliers"), sum.Suppliers), tile(w("Rilevanti", "Relevant"), sum.RelevantSuppliers),
		tile(w("Da valutare", "To assess"), sum.ToAssess), tile(w("Riesami scaduti o mancanti", "Reviews overdue or missing"), sum.ReviewsOverdue)}}
	rows := [][]reports.Cell{}
	for i := range r.suppliers {
		x := &r.suppliers[i]
		if x.Ended || !x.Relevant() {
			continue
		}
		review := w("mai", "never")
		if x.LastReview != nil {
			review = x.LastReview.ReviewedOn + " · " + outcomeName(x.LastReview.Outcome, lang)
		}
		next := x.NextReviewOn
		if next != "" && x.ReviewOverdue {
			next += w(" — SCADUTO", " — OVERDUE")
		}
		access := w("no", "no")
		if x.RemoteAccess {
			access = w("sì", "yes")
			if x.RemoteNote != "" {
				access += ": " + x.RemoteNote
			}
		}
		id := x.TaxCode
		if x.Country != "" {
			id = strings.TrimSpace(id + " " + x.Country)
		}
		rows = append(rows, row(x.Name, id, strings.Join(x.CPVCodes, " "), itemTitle(cat.Relevance, x.Relevance, lang), access,
			fmt.Sprintf("%d/%d", x.ClausesDone, len(cat.Clauses)), x.ContractEnd, review, next))
	}
	table(env, &b, "", []string{w("Fornitore", "Supplier"), w("Codice fiscale, Paese", "Tax code, country"), "CPV", w("Criterio", "Criterion"), w("Accesso remoto", "Remote access"),
		w("Clausole", "Clauses"), w("Fine contratto", "Contract end"), w("Ultimo riesame", "Last review"), w("Prossimo", "Next")}, rows,
		"Nessun fornitore rilevante nel registro.", "No relevant suppliers in the register.")
	return b
}

func renderTraining(r *registers, env *reports.SectionEnv) reports.Block {
	w, lang := env.Word, env.Language
	cov := coverage(r.trainings, r.users)
	b := reports.Block{}
	rows := [][]reports.Cell{}
	for i := range cov.Groups {
		g := &cov.Groups[i]
		rows = append(rows, row(g.Title.In(lang), fmt.Sprint(g.People), fmt.Sprint(g.Valid), strings.Join(g.Expired, ", ")))
	}
	table(env, &b, w("Copertura", "Coverage"), []string{w("Gruppo", "Group"), w("Persone con almeno un corso", "People with at least one course"),
		w("Con formazione valida", "With valid training"), w("Scaduta", "Expired")}, rows, "", "")
	if len(cov.Without) > 0 {
		b.Text = fmt.Sprintf(w("Utenti di OpenEdge senza formazione valida: %d di %d.", "OpenEdge users without valid training: %d of %d."), len(cov.Without), cov.Users)
	}
	rows = nil
	for i := range r.trainings {
		t := &r.trainings[i]
		if t.Left {
			continue
		}
		exp := t.ExpiresOn
		if !t.Valid {
			exp += w(" — SCADUTA", " — EXPIRED")
		}
		rows = append(rows, row(t.PersonName, itemTitle(MustCatalog().RoleGroups, t.RoleGroup, lang), t.Course, t.Provider, t.HeldOn, hours(t.Hours, lang), exp, t.Verified))
	}
	table(env, &b, w("Registro", "Register"), []string{w("Persona", "Person"), w("Gruppo", "Group"), w("Corso", "Course"), w("Ente", "Provider"), w("Data", "Date"), w("Ore", "Hours"),
		w("Scadenza", "Expiry"), w("Verifica", "Check")}, rows, "Nessun corso registrato.", "No courses recorded.")
	return b
}

func renderServices(r *registers, env *reports.SectionEnv) reports.Block {
	w, lang := env.Word, env.Language
	cat := MustCatalog()
	b := reports.Block{}
	rows := [][]reports.Cell{}
	for i := range r.services {
		x := &r.services[i]
		sites := make([]string, 0, len(x.Sites))
		for _, s := range x.Sites {
			sites = append(sites, s.Name)
		}
		c := itemTitle(cat.Categories, x.Category, lang)
		if x.CategoryReason != "" {
			c += ": " + x.CategoryReason
		}
		level := ""
		if x.Level != nil {
			level = strings.TrimPrefix(x.Level.Measure+": "+x.Level.Threshold, ": ")
		}
		rows = append(rows, row(x.MacroTitle(lang), x.Name, x.Description, c, strings.Join(sites, ", "), hours(x.RTOHours, lang), hours(x.RPOHours, lang), level))
	}
	b.Text = w("Macro-aree e categorie: ", "Macro-areas and categories: ") + refText(&cat.MacroRef, lang) + "."
	table(env, &b, "", []string{w("Macro-area", "Macro-area"), w("Attività o servizio", "Activity or service"), w("Descrizione", "Description"), w("Categoria di rilevanza", "Relevance category"),
		w("Siti", "Sites"), "RTO (h)", "RPO (h)", w("Livello atteso", "Expected level")}, rows, "Nessuna attività nel registro.", "No activities in the register.")
	return b
}
