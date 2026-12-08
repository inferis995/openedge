package nis2

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Drafts: what each notification must say (Art. 23(4) NIS2, art. 25
// D.Lgs. 138/2024), filled from the record. A draft is data — the panel
// "what to send now", the JSON export, the PDF — and, once the user
// records that it was submitted, the frozen snapshot of what was sent.
// OpenEdge does not send it: the ACN platform has no public API.

// DraftFormat names the canonical form of a draft.
const DraftFormat = "openedge-nis2-report-v1"

// StageInfo describes a stage.
type StageInfo struct {
	Key  string `json:"key"`
	Name Text   `json:"name"`
	Ref  string `json:"ref"`
	// What: what the stage is for, in words.
	What Text `json:"what"`
}

// StageInfos are the stages with their names and references.
var StageInfos = map[string]StageInfo{
	StageEarlyWarning: {Key: StageEarlyWarning, Name: Text{"Pre-notifica (preallarme)", "Early warning"},
		Ref: "Dir. (UE) 2022/2555 art. 23(4)(a); D.Lgs. 138/2024 art. 25",
		What: Text{"Entro 24 ore da quando si è venuti a conoscenza dell'incidente significativo: se si sospetta un atto illegittimo o malevolo e se può avere un impatto transfrontaliero.",
			"Within 24 hours of becoming aware of the significant incident: whether it is suspected of being caused by unlawful or malicious acts and whether it could have a cross-border impact."}},
	StageNotification: {Key: StageNotification, Name: Text{"Notifica dell'incidente", "Incident notification"},
		Ref: "Dir. (UE) 2022/2555 art. 23(4)(b); D.Lgs. 138/2024 art. 25",
		What: Text{"Entro 72 ore: aggiorna la pre-notifica e dà una valutazione iniziale (gravità, impatto) e, se disponibili, gli indicatori di compromissione.",
			"Within 72 hours: updates the early warning and gives an initial assessment (severity, impact) and, where available, the indicators of compromise."}},
	StageIntermediate: {Key: StageIntermediate, Name: Text{"Relazione intermedia", "Intermediate report"},
		Ref:  "Dir. (UE) 2022/2555 art. 23(4)(c); D.Lgs. 138/2024 art. 25",
		What: Text{"Su richiesta del CSIRT: gli aggiornamenti rilevanti sulla situazione.", "On request of the CSIRT: the relevant status updates."}},
	StageFinal: {Key: StageFinal, Name: Text{"Relazione finale", "Final report"},
		Ref: "Dir. (UE) 2022/2555 art. 23(4)(d); D.Lgs. 138/2024 art. 25",
		What: Text{"Entro un mese dalla notifica: descrizione dettagliata (gravità e impatto), tipo di minaccia o causa, misure di attenuazione adottate e in corso, impatto transfrontaliero.",
			"Within one month of the notification: detailed description (severity and impact), type of threat or root cause, mitigation measures applied and ongoing, cross-border impact."}},
	StageProgress: {Key: StageProgress, Name: Text{"Relazione sui progressi", "Progress report"},
		Ref: "Dir. (UE) 2022/2555 art. 23(4)(e); D.Lgs. 138/2024 art. 25 (comma da verificare)",
		What: Text{"Se l'incidente è ancora in corso alla data della relazione finale: lo stato dei lavori; la relazione finale entro un mese dalla fine della gestione.",
			"If the incident is still ongoing when the final report is due: a progress report; the final report within one month of the end of handling."}},
}

// Field is one item of a draft.
type Field struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Value    string `json:"value"`
	Required bool   `json:"required"`
	Missing  bool   `json:"missing"`
	// Hint: where to fill it in (the incident's field).
	Hint string `json:"hint,omitempty"`
}

// Draft is a notification as it would be sent.
type Draft struct {
	Format      string     `json:"format"`
	Stage       string     `json:"stage"`
	StageName   string     `json:"stage_name"`
	Reference   string     `json:"reference"`
	Purpose     string     `json:"purpose"`
	Language    string     `json:"language"`
	OrgID       int        `json:"org_id"`
	IncidentID  int64      `json:"incident_id"`
	Number      string     `json:"number"`
	Drill       bool       `json:"drill"`
	DueAt       *time.Time `json:"due_at,omitempty"`
	Timezone    string     `json:"timezone"`
	Recipient   string     `json:"recipient"`
	Entity      []Field    `json:"entity"`
	Fields      []Field    `json:"fields"`
	Missing     []string   `json:"missing"`
	Complete    bool       `json:"complete"`
	GeneratedAt time.Time  `json:"generated_at"`
	// Evidence: the files of the incident by name and SHA-256 (the
	// snapshot names them; the content stays in OpenEdge).
	Evidence   []EvidenceRef `json:"evidence"`
	Disclaimer string        `json:"disclaimer"`
}

// EvidenceRef names a file in a draft.
type EvidenceRef struct {
	Filename string `json:"filename"`
	SHA256   string `json:"sha256"`
	Size     int    `json:"size"`
}

// DraftInput is everything a draft is made from.
type DraftInput struct {
	Incident *Incident
	Settings *Settings
	Actions  []Action
	Events   []Event
	Evidence []Evidence
	Reports  []ReportRef
	Stage    string
	Lang     string
	Loc      *time.Location
	Now      time.Time
}

type wb struct{ lang string }

func (w wb) w(it, en string) string {
	if w.lang == "en" {
		return en
	}
	return it
}

func (w wb) ts(t *time.Time, loc *time.Location) string {
	if t == nil {
		return ""
	}
	return t.In(loc).Format("2006-01-02 15:04 MST")
}

func (w wb) yn(v string) string {
	switch v {
	case AnsYes:
		return w.w("Sì", "Yes")
	case AnsNo:
		return w.w("No", "No")
	case AnsUnknown:
		return w.w("Non ancora determinato", "Not determined yet")
	}
	return ""
}

func (w wb) boolp(b *bool) string {
	if b == nil {
		return ""
	}
	if *b {
		return w.w("Sì", "Yes")
	}
	return w.w("No", "No")
}

// BuildDraft fills the stage's fields from the record. Required fields
// left empty are listed in Missing: the draft can still be downloaded,
// and the user decides what to send.
//
//nolint:gocyclo // one block of fields per stage
func BuildDraft(in *DraftInput) *Draft {
	x, st := in.Incident, in.Settings
	lang := in.Lang
	if lang != "en" {
		lang = "it"
	}
	loc := in.Loc
	if loc == nil {
		loc = time.UTC
	}
	w := wb{lang}
	info := StageInfos[in.Stage]
	d := &Draft{Format: DraftFormat, Stage: in.Stage, StageName: info.Name.In(lang), Reference: info.Ref, Purpose: info.What.In(lang),
		Language: lang, OrgID: x.OrgID, IncidentID: x.ID, Number: x.Number, Drill: x.Drill, Timezone: loc.String(),
		Recipient:   w.w("CSIRT Italia (Agenzia per la cybersicurezza nazionale), tramite il portale ACN", "CSIRT Italia (National Cybersecurity Agency), through the ACN portal"),
		GeneratedAt: in.Now.UTC(), Missing: []string{}, Evidence: []EvidenceRef{},
		Disclaimer: w.w("Bozza preparata da OpenEdge dal registro dell'incidente: va verificata e inviata da una persona sul portale dell'autorità. Non è un parere legale.",
			"Draft prepared by OpenEdge from the incident record: to be checked and submitted by a person on the authority's portal. Not legal advice.")}
	for _, dl := range x.Deadlines {
		if dl.Stage == in.Stage && dl.DueAt != nil {
			t := *dl.DueAt
			d.DueAt = &t
		}
	}
	entityType := map[string]string{"essential": w.w("Soggetto essenziale", "Essential entity"), "important": w.w("Soggetto importante", "Important entity"),
		"not_in_scope": w.w("Fuori ambito NIS2", "Out of NIS2 scope")}[st.EntityType]
	contact := strings.TrimSpace(strings.Join(nonEmpty(st.ContactName, st.ContactEmail, st.ContactPhone), " · "))
	sector := st.Sector
	if st.Subsector != "" {
		sector += " / " + st.Subsector
	}
	d.Entity = []Field{
		{Key: "entity_name", Label: w.w("Denominazione", "Entity name"), Value: st.Name(), Required: true, Hint: "settings.legal_name"},
		{Key: "entity_type", Label: w.w("Tipo di soggetto NIS2", "NIS2 entity type"), Value: entityType, Required: true, Hint: "settings.entity_type"},
		{Key: "sector", Label: w.w("Settore / sottosettore", "Sector / subsector"), Value: strings.Trim(sector, " /"), Required: true, Hint: "settings.sector"},
		{Key: "acn_code", Label: w.w("Codice identificativo ACN", "ACN registration code"), Value: st.ACNCode, Required: true, Hint: "settings.acn_code"},
		{Key: "vat_number", Label: w.w("Partita IVA / codice fiscale", "VAT / tax number"), Value: st.VATNumber, Hint: "settings.vat_number"},
		{Key: "contact", Label: w.w("Punto di contatto", "Point of contact"), Value: contact, Required: true, Hint: "settings.contact_name"},
	}
	add := func(key, it, en, value string, required bool, hint string) {
		d.Fields = append(d.Fields, Field{Key: key, Label: w.w(it, en), Value: strings.TrimSpace(value), Required: required, Hint: hint})
	}
	add("incident_number", "Riferimento interno", "Internal reference", x.Number, true, "")
	if x.Drill {
		add("drill", "Esercitazione", "Drill", w.w("Sì: incidente simulato, da NON inviare", "Yes: simulated incident, NOT to be submitted"), true, "")
	}
	add("title", "Titolo", "Title", x.Title, true, "title")
	add("aware_at", "Venuti a conoscenza il", "Became aware at", w.ts(&x.AwareAt, loc), true, "aware_at")
	add("detected_at", "Rilevato il", "Detected at", w.ts(&x.DetectedAt, loc), true, "detected_at")
	if x.OccurredAt != nil || in.Stage != StageEarlyWarning {
		add("occurred_at", "Inizio stimato dell'incidente", "Estimated start of the incident", w.ts(x.OccurredAt, loc), false, "occurred_at")
	}
	tax := st.Taxonomy
	catName := x.Category
	if c, ok := tax.Category(x.Category); ok {
		catName = c.Name.In(lang)
		if x.Subcategory != "" {
			catName += " — " + c.TypeName(x.Subcategory, lang)
		}
	}
	rootName := x.RootCause
	if r, ok := tax.RootCause(x.RootCause); ok {
		rootName = r.Name.In(lang)
	}
	sev := map[string]string{"low": w.w("Bassa", "Low"), "medium": w.w("Media", "Medium"), "high": w.w("Alta", "High"), "critical": w.w("Critica", "Critical")}[x.Severity]
	cross := w.boolp(x.Impact.CrossBorder)
	if x.Impact.CrossBorder != nil && *x.Impact.CrossBorder && len(x.Impact.CrossBorderStates) > 0 {
		cross += " (" + strings.Join(x.Impact.CrossBorderStates, ", ") + ")"
	}
	assets := []string{}
	for _, a := range x.Assets {
		assets = append(assets, a.Label)
	}
	affected := strings.Join(nonEmpty(x.Affected.Services, strings.Join(assets, "; "), x.Affected.Description), " — ")
	impact := impactText(x, w)
	actions := actionsText(in.Actions, "", w)
	iocs := iocText(x.IOCs)

	switch in.Stage {
	case StageEarlyWarning:
		add("summary", "Descrizione sintetica", "Short description", x.Description, true, "description")
		add("malicious", "Si sospetta un atto illegittimo o malevolo?", "Suspected unlawful or malicious act?", w.yn(x.Impact.Malicious), true, "impact.malicious")
		add("cross_border", "Possibile impatto transfrontaliero?", "Possible cross-border impact?", cross, true, "impact.cross_border")
		add("category", "Categoria (preliminare)", "Category (preliminary)", catName, false, "category")
		add("affected", "Servizi e sistemi coinvolti", "Services and systems affected", affected, false, "affected")
	case StageNotification:
		add("description", "Descrizione e aggiornamento della pre-notifica", "Description and update of the early warning", x.Description, true, "description")
		add("malicious", "Atto illegittimo o malevolo", "Unlawful or malicious act", w.yn(x.Impact.Malicious), true, "impact.malicious")
		add("cross_border", "Impatto transfrontaliero", "Cross-border impact", cross, true, "impact.cross_border")
		add("severity", "Gravità (valutazione iniziale)", "Severity (initial assessment)", sev, true, "severity")
		add("impact", "Impatto (valutazione iniziale)", "Impact (initial assessment)", impact, true, "impact")
		add("category", "Categoria e tipo", "Category and type", catName, true, "category")
		add("affected", "Servizi e sistemi coinvolti", "Services and systems affected", affected, true, "affected")
		add("root_cause", "Causa (se nota)", "Root cause (if known)", rootName, false, "root_cause")
		add("iocs", "Indicatori di compromissione (se disponibili)", "Indicators of compromise (where available)", iocs, false, "iocs")
		add("measures", "Misure adottate finora", "Measures taken so far", actions, false, "actions")
	case StageIntermediate, StageProgress:
		status := map[string]string{StatusOpen: w.w("Aperto", "Open"), StatusInvestigating: w.w("In analisi", "Investigating"),
			StatusContained: w.w("Contenuto", "Contained"), StatusRecovered: w.w("Ripristinato", "Recovered"), StatusClosed: w.w("Chiuso", "Closed")}[x.Status]
		add("status", "Stato attuale", "Current status", status, true, "status")
		add("updates", "Aggiornamenti rilevanti dall'ultima comunicazione", "Relevant updates since the last report", updatesText(in.Events, in.Reports, loc, w), true, "timeline")
		add("impact", "Impatto aggiornato", "Updated impact", impact, true, "impact")
		add("measures", "Misure adottate e in corso", "Measures applied and ongoing", actions, true, "actions")
		if in.Stage == StageProgress {
			add("expected_end", "Fine prevista della gestione", "Expected end of handling", "", false, "resolved_at")
		}
	case StageFinal:
		add("description", "Descrizione dettagliata dell'incidente", "Detailed description of the incident", x.Description, true, "description")
		add("severity", "Gravità", "Severity", sev, true, "severity")
		add("impact", "Impatto", "Impact", impact, true, "impact")
		add("category", "Tipo di minaccia (categoria)", "Type of threat (category)", catName, true, "category")
		add("root_cause", "Causa che ha probabilmente innescato l'incidente", "Root cause likely to have triggered the incident",
			strings.Join(nonEmpty(rootName, x.Lessons.RootCause), " — "), true, "root_cause")
		add("measures_applied", "Misure di attenuazione adottate", "Mitigation measures applied", actionsText(in.Actions, "done", w), true, "actions")
		add("measures_ongoing", "Misure di attenuazione in corso", "Ongoing mitigation measures", actionsText(in.Actions, "open", w), false, "actions")
		add("cross_border", "Impatto transfrontaliero", "Cross-border impact", cross, true, "impact.cross_border")
		add("resolved_at", "Fine della gestione", "End of handling", w.ts(x.ResolvedAt, loc), false, "resolved_at")
		add("iocs", "Indicatori di compromissione", "Indicators of compromise", iocs, false, "iocs")
		add("lessons", "Lezioni apprese", "Lessons learned", strings.Join(nonEmpty(x.Lessons.Summary, x.Lessons.Improve), "\n"), false, "lessons")
	}
	for i := range in.Evidence {
		f := &in.Evidence[i]
		d.Evidence = append(d.Evidence, EvidenceRef{Filename: f.Filename, SHA256: f.SHA256, Size: f.Size})
	}
	for i := range d.Entity {
		f := &d.Entity[i]
		f.Missing = f.Required && f.Value == ""
		if f.Missing {
			d.Missing = append(d.Missing, f.Key)
		}
	}
	for i := range d.Fields {
		f := &d.Fields[i]
		f.Missing = f.Required && f.Value == ""
		if f.Missing {
			d.Missing = append(d.Missing, f.Key)
		}
	}
	d.Complete = len(d.Missing) == 0
	return d
}

func nonEmpty(xs ...string) []string {
	out := []string{}
	for _, x := range xs {
		if strings.TrimSpace(x) != "" {
			out = append(out, strings.TrimSpace(x))
		}
	}
	return out
}

func impactText(x *Incident, w wb) string {
	i := x.Impact
	var parts []string
	if i.ServicesDisrupted != "" {
		parts = append(parts, w.w("Servizi: ", "Services: ")+i.ServicesDisrupted)
	}
	if i.UsersAffected != nil {
		parts = append(parts, w.w("Utenti coinvolti: ", "Users affected: ")+strconv.Itoa(*i.UsersAffected))
	}
	if i.DurationMinutes != nil {
		parts = append(parts, w.w("Durata: ", "Duration: ")+durationText(*i.DurationMinutes, w))
	}
	if i.Geographic != "" {
		parts = append(parts, w.w("Estensione: ", "Geographic spread: ")+map[string]string{"local": w.w("locale", "local"),
			"regional": w.w("regionale", "regional"), "national": w.w("nazionale", "national"), "cross_border": w.w("transfrontaliera", "cross-border")}[i.Geographic])
	}
	if i.FinancialEUR != nil {
		parts = append(parts, w.w("Perdita economica stimata: ", "Estimated financial loss: ")+fmt.Sprintf("%.0f €", *i.FinancialEUR))
	}
	if i.Safety != "" && i.Safety != "none" {
		s := map[string]string{"potential": w.w("potenziale", "potential"), "actual": w.w("effettivo", "actual")}[i.Safety]
		parts = append(parts, strings.TrimSpace(w.w("Impatto sulla sicurezza delle persone: ", "Impact on people's safety: ")+s+" "+i.SafetyNote))
	}
	if i.Notes != "" {
		parts = append(parts, i.Notes)
	}
	return strings.Join(parts, "\n")
}

func durationText(m int, w wb) string {
	if m < 120 {
		return fmt.Sprintf("%d min", m)
	}
	if m < 48*60 {
		return fmt.Sprintf("%.1f %s", float64(m)/60, w.w("ore", "hours"))
	}
	return fmt.Sprintf("%.1f %s", float64(m)/1440, w.w("giorni", "days"))
}

func actionsText(list []Action, which string, w wb) string {
	var lines []string
	for i := range list {
		a := &list[i]
		if a.Status == "cancelled" {
			continue
		}
		done := a.Status == "done"
		if which == "done" && !done || which == "open" && done {
			continue
		}
		ph := map[string]string{"containment": w.w("contenimento", "containment"), "eradication": w.w("eradicazione", "eradication"),
			"recovery": w.w("ripristino", "recovery"), "lessons": w.w("miglioramento", "improvement")}[a.Phase]
		st := w.w("in corso", "ongoing")
		if done {
			st = w.w("completata", "done")
		}
		lines = append(lines, fmt.Sprintf("[%s, %s] %s", ph, st, a.Title))
	}
	return strings.Join(lines, "\n")
}

func iocText(list []IOC) string {
	var lines []string
	for _, i := range list {
		l := i.Type + ": " + i.Value
		if i.Note != "" {
			l += " (" + i.Note + ")"
		}
		lines = append(lines, l)
	}
	return strings.Join(lines, "\n")
}

// updatesText lists the timeline since the last report sent.
func updatesText(events []Event, reports []ReportRef, loc *time.Location, w wb) string {
	var since time.Time
	for i := range reports {
		if reports[i].SubmittedAt.After(since) {
			since = reports[i].SubmittedAt
		}
	}
	evs := append([]Event(nil), events...)
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].At.Before(evs[j].At) })
	var lines []string
	for _, e := range evs {
		if !e.At.After(since) || e.Kind == "report" || strings.TrimSpace(e.Text) == "" {
			continue
		}
		lines = append(lines, e.At.In(loc).Format("2006-01-02 15:04")+" — "+e.Text)
	}
	if len(lines) > 30 {
		lines = append(lines[:30], w.w("…", "…"))
	}
	return strings.Join(lines, "\n")
}
