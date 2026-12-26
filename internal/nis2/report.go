package nis2

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Report sections of the module (docs/modules/REPORTS.md, docs/modules/NIS2_INCIDENTS.md):
//
//   - nis2_incident_report: one stage's notification of an incident, as a
//     draft from the record or, with report_id, as it was sent (the frozen
//     snapshot), with the deadlines and the fingerprint;
//   - nis2_incident_kpis: the organization's incident figures over the
//     report's period (drills left out), for a scheduled report.
const (
	SectionReport = "nis2_incident_report"
	SectionKPIs   = "nis2_incident_kpis"

	TemplateReport = "nis2-incident-report"
)

// SectionParams are the settings of the incident sections.
type SectionParams struct {
	IncidentID int64  `json:"incident_id,omitempty"`
	Stage      string `json:"stage,omitempty"`
	ReportID   int64  `json:"report_id,omitempty"`
}

func sectionParams(s *reports.Section) (SectionParams, error) {
	var p SectionParams
	if len(s.Params) > 0 {
		if err := json.Unmarshal(s.Params, &p); err != nil {
			return p, fmt.Errorf("params: %v", err)
		}
	}
	if p.Stage != "" && !ValidStage(p.Stage) {
		return p, fmt.Errorf("params.stage: %s", strings.Join(Stages, ", "))
	}
	return p, nil
}

// TemplateFor is the incident report template filled for one stage of an
// incident (or one report sent), in a language.
func TemplateFor(id int64, stage string, reportID int64, lang string) *reports.Definition {
	d := reports.ShippedTemplates[TemplateReport]
	def := d
	def.Language = lang
	raw, _ := json.Marshal(SectionParams{IncidentID: id, Stage: stage, ReportID: reportID})
	def.Sections = []reports.Section{{Type: SectionReport, Params: raw}}
	return &def
}

func cellT(s string) reports.Cell { return reports.Cell{Text: s} }

func init() {
	moduleOff := func(env *reports.SectionEnv, title string) reports.Block {
		return reports.Block{Title: title, Text: env.Word("Il modulo Incidenti NIS2 è disattivato per questa organizzazione.",
			"The NIS2 incidents module is switched off for this organization.")}
	}
	reports.RegisterSection(SectionReport, reports.SectionKind{
		NameIt: "Incidente NIS2: comunicazione (bozza o inviata)", NameEn: "NIS2 incident: notification (draft or sent)",
		Validate: func(s *reports.Section) error {
			_, err := sectionParams(s)
			return err
		},
		Render: func(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
			p, err := sectionParams(s)
			if err != nil {
				return reports.Block{}, err
			}
			if env.DB == nil {
				return reports.Block{Title: s.Title, Text: env.Word("Nessun dato.", "No data.")}, nil
			}
			if !modules.Enabled(ctx, env.DB, env.OrgID, modules.NIS2Incidents) {
				return moduleOff(env, s.Title), nil
			}
			return renderReport(ctx, env, p)
		},
		Check: func(ctx context.Context, db *sql.DB, org int, s *reports.Section) error {
			p, err := sectionParams(s)
			if err != nil || p.IncidentID == 0 {
				return err
			}
			var ok bool
			if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM incidents WHERE id = $1 AND org_id = $2)`, p.IncidentID, org).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("incident %d is not an incident of this organization", p.IncidentID)
			}
			return nil
		},
	})
	reports.RegisterSection(SectionKPIs, reports.SectionKind{
		NameIt: "Incidenti NIS2: indicatori del periodo", NameEn: "NIS2 incidents: figures of the period",
		Validate: func(s *reports.Section) error { return nil },
		Render: func(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
			if env.DB == nil {
				return reports.Block{Title: s.Title, Text: env.Word("Nessun dato.", "No data.")}, nil
			}
			if !modules.Enabled(ctx, env.DB, env.OrgID, modules.NIS2Incidents) {
				return moduleOff(env, s.Title), nil
			}
			st := &Store{DB: env.DB}
			k, err := st.KPIs(ctx, env.OrgID, env.From, env.To, &Actor{Member: true})
			if err != nil {
				return reports.Block{}, err
			}
			return renderKPIs(env, s.Title, k), nil
		},
	})
	reports.RegisterTemplate(TemplateReport, &reports.Definition{
		Title: "Incidente NIS2 — comunicazione", Language: "it", Vertical: modules.NIS2Incidents,
		Header:   reports.Header{ShowOrganization: true, ShowLogo: true, HidePeriod: true},
		Sections: []reports.Section{{Type: SectionReport}},
	})
}

//nolint:gocyclo // header, tables, deadlines
func renderReport(ctx context.Context, env *reports.SectionEnv, p SectionParams) (reports.Block, error) {
	st := &Store{DB: env.DB}
	lang := env.Language
	var d *Draft
	var sent *StoredReport
	if p.ReportID > 0 {
		r, err := st.GetReport(ctx, env.OrgID, p.IncidentID, p.ReportID, nil)
		if err != nil || r.Snapshot == nil || r.Snapshot.Draft == nil {
			return reports.Block{Text: env.Word("Comunicazione non trovata.", "Report not found.")}, nil //nolint:nilerr // shown in the report
		}
		sent, d = r, r.Snapshot.Draft
	} else {
		stage := p.Stage
		if stage == "" {
			stage = StageEarlyWarning
		}
		var err error
		if d, err = st.DraftOf(ctx, env.OrgID, p.IncidentID, stage, lang, &Actor{Member: true}); err != nil {
			return reports.Block{Text: env.Word("Incidente non trovato.", "Incident not found.")}, nil //nolint:nilerr // shown in the report
		}
	}
	w := wb{d.Language}
	b := reports.Block{Title: d.StageName + " — " + d.Number}
	var head []string
	if d.Drill {
		head = append(head, w.w("ESERCITAZIONE: incidente simulato, da non inviare all'autorità.", "DRILL: simulated incident, not to be submitted to the authority."))
	}
	head = append(head, d.Purpose, w.w("Riferimento: ", "Reference: ")+d.Reference)
	if sent != nil {
		state := w.w("contenuto integro", "content intact")
		if !sent.Valid {
			state = w.w("ATTENZIONE: il contenuto non corrisponde più all'impronta", "WARNING: the content no longer matches its fingerprint")
		}
		head = append(head, fmt.Sprintf(w.w("Inviata il %s da %s (%s), protocollo %s. Impronta SHA-256 %s — %s.", "Submitted on %s by %s (%s), protocol %s. SHA-256 fingerprint %s — %s."),
			sent.SubmittedAt.UTC().Format("2006-01-02 15:04 UTC"), sent.SubmittedBy, sent.Channel, orDash(sent.Protocol), sent.SHA256, state))
	} else {
		head = append(head, w.w("Bozza non inviata, preparata dal registro dell'incidente.", "Draft, not submitted, prepared from the incident record."))
		if d.DueAt != nil {
			head = append(head, w.w("Scadenza: ", "Deadline: ")+d.DueAt.UTC().Format("2006-01-02 15:04 UTC"))
		}
	}
	b.Text = strings.Join(head, "\n")
	mk := func(caption string, fields []Field) reports.Table {
		t := reports.Table{Caption: caption, Text: true, Wrap: true, Columns: []string{w.w("Voce", "Item"), w.w("Contenuto", "Content")}}
		for _, f := range fields {
			v := f.Value
			if v == "" {
				v = "—"
				if f.Missing {
					v = w.w("— MANCANTE (obbligatorio)", "— MISSING (required)")
				}
			}
			// A row shows six lines at most: a long text takes several.
			for i, part := range reports.CutParts(v, reports.WrappedCell) {
				label := f.Label
				if i > 0 {
					label = ""
				}
				t.Rows = append(t.Rows, []reports.Cell{cellT(label), cellT(part)})
			}
		}
		return t
	}
	b.Tables = append(b.Tables, mk(w.w("Soggetto", "Entity"), d.Entity), mk(w.w("Contenuto della comunicazione", "Content of the notification"), d.Fields))
	if len(d.Evidence) > 0 {
		t := reports.Table{Caption: w.w("Evidenze conservate in OpenEdge", "Evidence kept in OpenEdge"), Text: true, Wrap: true,
			Columns: []string{w.w("File", "File"), "SHA-256"}}
		for _, e := range d.Evidence {
			t.Rows = append(t.Rows, []reports.Cell{cellT(e.Filename), cellT(e.SHA256)})
		}
		b.Tables = append(b.Tables, t)
	}
	if x, err := st.Get(ctx, env.OrgID, d.IncidentID, nil); err == nil {
		t := reports.Table{Caption: w.w("Scadenze (art. 23(4) NIS2, art. 25 D.Lgs. 138/2024, art. 33 GDPR)", "Deadlines (NIS2 Art. 23(4), GDPR Art. 33)"), Text: true,
			Columns: []string{w.w("Comunicazione", "Notification"), w.w("Scadenza", "Due"), w.w("Stato", "State"), w.w("Inviata", "Submitted")}}
		for _, dl := range x.Deadlines {
			due, subm := "—", "—"
			if dl.DueAt != nil {
				due = dl.DueAt.UTC().Format("2006-01-02 15:04 UTC")
				if dl.Provisional {
					due += w.w(" (stima)", " (estimate)")
				}
			}
			if dl.SubmittedAt != nil {
				subm = dl.SubmittedAt.UTC().Format("2006-01-02 15:04 UTC")
			}
			t.Rows = append(t.Rows, []reports.Cell{cellT(StageInfos[dl.Stage].Name.In(d.Language)), cellT(due), cellT(stateName(dl.Stage, dl.State, w)), cellT(subm)})
		}
		b.Tables = append(b.Tables, t)
	}
	b.Tables = append(b.Tables, reports.Table{Text: true, Wrap: true, Columns: []string{""}, Rows: [][]reports.Cell{{cellT(d.Disclaimer)}}})
	return b, nil
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func stateName(stage, s string, w wb) string {
	if s == DeadlineCondition && stage == StageGDPR {
		return w.w("se ci sono dati personali", "if personal data are involved")
	}
	if s == DeadlineCondition && stage == StageRecipients {
		return w.w("se i servizi ne risentono", "if the services are affected")
	}
	return map[string]string{DeadlinePending: w.w("da inviare", "pending"), DeadlineOverdue: w.w("SCADUTA", "OVERDUE"), DeadlineMet: w.w("inviata in tempo", "met"),
		DeadlineLate: w.w("inviata in ritardo", "late"), DeadlineWaiting: w.w("in attesa", "waiting"), DeadlineCondition: w.w("se ancora in corso", "if still ongoing"),
		DeadlineToSend: w.w("da inviare senza ritardo", "to send without delay")}[s]
}

func renderKPIs(env *reports.SectionEnv, title string, k *KPIs) reports.Block {
	w := wb{env.Language}
	if title == "" {
		title = w.w("Incidenti NIS2", "NIS2 incidents")
	}
	b := reports.Block{Title: title}
	tile := func(label string, v int) reports.TileValue {
		f := float64(v)
		return reports.TileValue{Label: label, Value: fmt.Sprint(v), Num: &f}
	}
	b.Tiles = []reports.TileValue{tile(w.w("Incidenti", "Incidents"), k.Total), tile(w.w("Significativi", "Significant"), k.Significant),
		tile(w.w("Aperti", "Open"), k.Open), tile(w.w("Esercitazioni", "Drills"), k.Drills)}
	counts := func(caption string, m map[string]int) reports.Table {
		t := reports.Table{Caption: caption, Columns: []string{"", w.w("Numero", "Count")}}
		keys := make([]string, 0, len(m))
		for key := range m {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			v := float64(m[key])
			t.Rows = append(t.Rows, []reports.Cell{cellT(key), {Text: fmt.Sprint(m[key]), Num: &v}})
		}
		return t
	}
	b.Tables = append(b.Tables, counts(w.w("Per categoria", "By category"), k.ByCategory), counts(w.w("Per gravità", "By severity"), k.BySeverity))
	dl := reports.Table{Caption: w.w("Scadenze rispettate", "Deadlines met"), Columns: []string{w.w("Comunicazione", "Notification"),
		w.w("In tempo", "Met"), w.w("In ritardo", "Late"), w.w("Scadute", "Overdue"), "%"}}
	for _, st := range Stages {
		x := k.Deadlines[st]
		if x == nil || x.Met+x.Late+x.Overdue == 0 {
			continue
		}
		rate := "—"
		if x.Rate != nil {
			rate = reports.FormatNumber(*x.Rate, 0, env.Language)
		}
		dl.Rows = append(dl.Rows, []reports.Cell{cellT(StageInfos[st].Name.In(env.Language)), cellT(fmt.Sprint(x.Met)), cellT(fmt.Sprint(x.Late)),
			cellT(fmt.Sprint(x.Overdue)), cellT(rate)})
	}
	b.Tables = append(b.Tables, dl)
	return b
}
