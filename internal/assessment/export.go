package assessment

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

// Exports of an assessment: CSV of the answers and of the gaps, a workbook
// with every table, and a JSON document for the organization's own
// document templates (mail merge, Word/Docs templates, BI).

// ExportQuestion is a question with its answer, in one language.
type ExportQuestion struct {
	Framework  string   `json:"framework"`
	ID         string   `json:"id"`
	Zone       string   `json:"zone,omitempty"`
	ZoneID     int64    `json:"zone_id,omitempty"`
	SL         int      `json:"sl,omitempty"`
	Domain     string   `json:"domain"`
	DomainName string   `json:"domain_name"`
	Measure    string   `json:"measure,omitempty"`
	Refs       []Ref    `json:"refs"`
	Weight     int      `json:"weight"`
	Type       string   `json:"answer_type"`
	Text       string   `json:"text"`
	Guidance   string   `json:"guidance"`
	Expected   string   `json:"evidence_expected"`
	Answer     string   `json:"answer"`
	Maturity   *int     `json:"maturity,omitempty"`
	Score      *float64 `json:"score"`
	Notes      string   `json:"notes"`
	Flagged    bool     `json:"flagged"`
	Skipped    bool     `json:"skipped"`
	Carried    bool     `json:"carried"`
	AnsweredBy string   `json:"answered_by,omitempty"`
	AnsweredAt string   `json:"answered_at,omitempty"`
	Evidence   []string `json:"evidence"`
	Custom     bool     `json:"custom,omitempty"`
	Uncertain  bool     `json:"uncertain,omitempty"`
}

// Export is the whole assessment as data.
type Export struct {
	Format       string           `json:"format"`
	GeneratedAt  time.Time        `json:"generated_at"`
	Language     string           `json:"language"`
	Organization OrgRef           `json:"organization"`
	Assessment   *Assessment      `json:"assessment"`
	Frameworks   []Summary        `json:"frameworks"`
	Zones        []Zone           `json:"zones"`
	Executive    string           `json:"executive_summary"`
	Scores       *Result          `json:"scores"`
	Questions    []ExportQuestion `json:"questions"`
	Evidence     []Evidence       `json:"evidence"`
	Actions      []Action         `json:"actions"`
	Delta        *Delta           `json:"delta"`
	Snapshot     *SnapshotRef     `json:"snapshot"`
}

// SnapshotRef names a frozen assessment's snapshot.
type SnapshotRef struct {
	ID       int64  `json:"id"`
	Hash     string `json:"hash"`
	PrevHash string `json:"prev_hash"`
	Valid    bool   `json:"valid"`
}

// Questions lists every applicable question with its answer.
func Questions(fws []*Framework, zones []Zone, answers map[string]*Answer, ev []Evidence, lang string) []ExportQuestion {
	files := map[string][]string{}
	for ei := range ev {
		e := &ev[ei]
		if e.QuestionID != "" {
			k := AnswerKey(e.Framework, e.QuestionID, e.ZoneID)
			files[k] = append(files[k], e.Filename)
		}
	}
	out := []ExportQuestion{}
	for _, it := range Items(fws, zones) {
		q := it.Q
		k := AnswerKey(it.Framework.Key, q.ID, it.ZoneID())
		x := ExportQuestion{Framework: it.Framework.Key, ID: q.ID, ZoneID: it.ZoneID(), SL: q.SL, Domain: q.Domain,
			DomainName: it.Framework.DomainName(q.Domain, lang), Measure: q.Measure, Refs: q.Refs, Weight: q.Weight, Type: q.Answer, Text: q.Text.In(lang),
			Guidance: q.Guidance.In(lang), Expected: q.Evidence.In(lang), Evidence: files[k], Custom: q.Custom, Uncertain: q.Uncertain}
		if x.Evidence == nil {
			x.Evidence = []string{}
		}
		if it.Zone != nil {
			x.Zone = it.Zone.Name
		}
		if a := answers[k]; a != nil {
			x.Answer, x.Maturity, x.Notes, x.Flagged, x.Skipped, x.Carried, x.AnsweredBy = a.Value, a.Maturity, a.Notes, a.Flagged, a.Skipped, a.Carried, a.AnsweredBy
			if a.AnsweredAt != nil {
				x.AnsweredAt = a.AnsweredAt.UTC().Format(time.RFC3339)
			}
			if s, ok := scoreOf(q, a); ok {
				s = round2(s)
				x.Score = &s
			}
		}
		out = append(out, x)
	}
	return out
}

// BuildExport gathers everything about an assessment.
func (s *Store) BuildExport(ctx context.Context, org int, id int64, lang string) (*Export, error) {
	a, err := s.Get(ctx, org, id, nil)
	if err != nil {
		return nil, err
	}
	if lang != "en" && lang != "it" {
		lang = a.Language
	}
	fws, zones, answers, err := s.Load(ctx, org, id)
	if err != nil {
		return nil, err
	}
	res, err := s.Score(ctx, org, id)
	if err != nil {
		return nil, err
	}
	ev, err := s.ListEvidence(ctx, org, id)
	if err != nil {
		return nil, err
	}
	acts, err := s.ListActions(ctx, org, ActionFilter{AssessmentID: id})
	if err != nil {
		return nil, err
	}
	x := &Export{Format: "openedge-assessment-export-v1", GeneratedAt: time.Now().UTC(), Language: lang,
		Organization: OrgRef{ID: org, Name: a.Organization}, Assessment: a, Zones: zones, Executive: ExecutiveText(res, a, lang),
		Scores: res, Questions: Questions(fws, zones, answers, ev, lang), Evidence: ev, Actions: acts}
	for _, f := range fws {
		x.Frameworks = append(x.Frameworks, f.Summarize())
	}
	if a.PreviousID != nil {
		if d, err := s.DeltaOf(ctx, org, id); err == nil {
			x.Delta = d
		}
	}
	if a.Status == StatusFrozen {
		if sn, err := s.GetSnapshot(ctx, org, id); err == nil {
			x.Snapshot = &SnapshotRef{ID: sn.ID, Hash: sn.Hash, PrevHash: sn.PrevHash, Valid: sn.Valid}
		}
	}
	return x, nil
}

func word(lang, it, en string) string {
	if lang == "en" {
		return en
	}
	return it
}

func f2s(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

// AnswersCSV is the answers as CSV (UTF-8 with BOM, ; separated for
// Italian spreadsheets, , for English).
func AnswersCSV(x *Export) []byte {
	head := []string{"framework", "id", "zone", "sl", "domain", "refs", "weight", "question", "answer", "maturity", "score", "notes",
		"flagged", "skipped", "carried", "answered_by", "answered_at", "evidence"}
	rows := [][]string{}
	for qi := range x.Questions {
		q := &x.Questions[qi]
		m := ""
		if q.Maturity != nil {
			m = strconv.Itoa(*q.Maturity)
		}
		sl := ""
		if q.SL > 0 {
			sl = strconv.Itoa(q.SL)
		}
		rows = append(rows, []string{q.Framework, q.ID, q.Zone, sl, q.DomainName, refsText(q.Refs, x.Language), strconv.Itoa(q.Weight), q.Text,
			q.Answer, m, f2s(q.Score), q.Notes, strconv.FormatBool(q.Flagged), strconv.FormatBool(q.Skipped), strconv.FormatBool(q.Carried),
			q.AnsweredBy, q.AnsweredAt, strings.Join(q.Evidence, " | ")})
	}
	return writeCSV(head, rows, x.Language)
}

// GapsCSV is the gaps, ranked by risk, as CSV.
func GapsCSV(x *Export) []byte {
	head := []string{"rank", "framework", "id", "zone", "domain", "refs", "question", "answer", "weight", "gap", "risk", "level", "horizon",
		"effort", "effort_days", "cost", "remediation", "notes"}
	rows := [][]string{}
	for i := range x.Scores.Gaps {
		g := &x.Scores.Gaps[i]
		rows = append(rows, []string{strconv.Itoa(i + 1), g.Framework, g.QuestionID, g.Zone, g.DomainName.In(x.Language), refsText(g.Refs, x.Language),
			g.Text.In(x.Language), g.Value, strconv.Itoa(g.Weight), strconv.FormatFloat(g.Gap, 'f', -1, 64), strconv.FormatFloat(g.Risk, 'f', -1, 64),
			g.Level, g.Horizon, g.Effort, strconv.FormatFloat(g.EffortDays, 'f', -1, 64), g.Cost, g.Remediation.In(x.Language), g.Notes})
	}
	return writeCSV(head, rows, x.Language)
}

func writeCSV(head []string, rows [][]string, lang string) []byte {
	var buf bytes.Buffer
	buf.WriteString("\xef\xbb\xbf")
	w := csv.NewWriter(&buf)
	if lang != "en" {
		w.Comma = ';'
	}
	_ = w.Write(head)
	for _, r := range rows {
		for i := range r {
			r[i] = csvSafe(r[i])
		}
		_ = w.Write(r)
	}
	w.Flush()
	return buf.Bytes()
}

// csvSafe keeps a cell from being read as a formula by a spreadsheet.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		if _, err := strconv.ParseFloat(s, 64); err != nil {
			return "'" + s
		}
	}
	return s
}

// XLSX is the workbook: summary, domains, security levels, gaps,
// answers, evidence, actions. Numbers are numbers.
//
//nolint:gocyclo // one sheet after the other
func XLSX(x *Export) ([]byte, error) {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()
	lang := x.Language
	bold, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	wrap, _ := f.NewStyle(&excelize.Style{Alignment: &excelize.Alignment{WrapText: true, Vertical: "top"}})
	sheet := func(name string, head []string, rows [][]interface{}, widths map[string]float64) error {
		idx, err := f.NewSheet(name)
		if err != nil {
			return err
		}
		_ = idx
		for i, h := range head {
			c, _ := excelize.CoordinatesToCellName(i+1, 1)
			_ = f.SetCellValue(name, c, h)
			_ = f.SetCellStyle(name, c, c, bold)
		}
		for r, row := range rows {
			for i, v := range row {
				c, _ := excelize.CoordinatesToCellName(i+1, r+2)
				if s, ok := v.(string); ok {
					v = csvSafe(s)
				}
				_ = f.SetCellValue(name, c, v)
			}
		}
		for col, w := range widths {
			_ = f.SetColWidth(name, col, col, w)
			_ = f.SetCellStyle(name, col+"2", fmt.Sprintf("%s%d", col, len(rows)+1), wrap)
		}
		if len(rows) > 0 {
			last, _ := excelize.CoordinatesToCellName(len(head), len(rows)+1)
			_ = f.AutoFilter(name, "A1:"+last, nil)
		}
		_ = f.SetPanes(name, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
		return nil
	}
	num := func(v *float64) interface{} {
		if v == nil {
			return ""
		}
		return *v
	}
	a := x.Assessment
	sumName := word(lang, "Sintesi", "Summary")
	_ = f.SetSheetName("Sheet1", sumName)
	info := [][]interface{}{
		{word(lang, "Organizzazione", "Organization"), x.Organization.Name},
		{word(lang, "Assessment", "Assessment"), a.Number + " — " + a.Title},
		{word(lang, "Stato", "Status"), a.Status},
		{word(lang, "Conformità %", "Compliance %"), num(x.Scores.Overall.Compliance)},
		{word(lang, "Maturità", "Maturity"), num(x.Scores.Overall.Maturity)},
		{word(lang, "Copertura %", "Coverage %"), x.Scores.Overall.Coverage},
		{word(lang, "Carenze", "Gaps"), len(x.Scores.Gaps)},
		{word(lang, "Impegno stimato (gg/uomo)", "Estimated effort (person-days)"), x.Scores.EffortDays},
		{word(lang, "Sintesi", "Summary"), x.Executive},
	}
	if x.Snapshot != nil {
		info = append(info, []interface{}{"SHA-256", x.Snapshot.Hash})
	}
	for r, row := range info {
		_ = f.SetCellValue(sumName, fmt.Sprintf("A%d", r+1), row[0])
		_ = f.SetCellStyle(sumName, fmt.Sprintf("A%d", r+1), fmt.Sprintf("A%d", r+1), bold)
		_ = f.SetCellValue(sumName, fmt.Sprintf("B%d", r+1), row[1])
	}
	_ = f.SetColWidth(sumName, "A", "A", 32)
	_ = f.SetColWidth(sumName, "B", "B", 100)
	_ = f.SetCellStyle(sumName, "B9", "B9", wrap)

	var dom [][]interface{}
	for fwi := range x.Scores.Frameworks {
		fw := &x.Scores.Frameworks[fwi]
		for di := range fw.Domains {
			d := &fw.Domains[di]
			dom = append(dom, []interface{}{fw.Key, d.Name.In(lang), num(d.Compliance), num(d.Maturity), d.Answered, d.Applicable, d.NA, d.Flagged})
		}
	}
	if err := sheet(word(lang, "Domini", "Domains"), []string{"framework", word(lang, "Dominio", "Domain"), word(lang, "Conformità %", "Compliance %"),
		word(lang, "Maturità", "Maturity"), word(lang, "Valutate", "Assessed"), word(lang, "Applicabili", "Applicable"), "N/A", word(lang, "Da rivedere", "Flagged")},
		dom, map[string]float64{"B": 50}); err != nil {
		return nil, err
	}
	var sl [][]interface{}
	for fwi := range x.Scores.Frameworks {
		fw := &x.Scores.Frameworks[fwi]
		for zi := range fw.Zones {
			z := &fw.Zones[zi]
			for fri := range z.FRs {
				fr := &z.FRs[fri]
				sl = append(sl, []interface{}{z.Name, fr.FR, fr.Name.In(lang), fr.SLT, fr.SLA, num(fr.Compliance), fr.Answered, fr.Applicable})
			}
		}
	}
	if len(sl) > 0 {
		if err := sheet("SL", []string{word(lang, "Zona", "Zone"), "FR", word(lang, "Nome", "Name"), "SL-T", "SL-A", word(lang, "Conformità %", "Compliance %"),
			word(lang, "Valutate", "Assessed"), word(lang, "Applicabili", "Applicable")}, sl, map[string]float64{"C": 40}); err != nil {
			return nil, err
		}
	}
	var gaps [][]interface{}
	for i := range x.Scores.Gaps {
		g := &x.Scores.Gaps[i]
		gaps = append(gaps, []interface{}{i + 1, g.Framework, g.QuestionID, g.Zone, g.DomainName.In(lang), g.Text.In(lang), g.Value, g.Weight, g.Gap, g.Risk,
			g.Level, g.Horizon, g.EffortDays, g.Cost, g.Remediation.In(lang), g.Notes})
	}
	if err := sheet(word(lang, "Carenze", "Gaps"), []string{"#", "framework", "id", word(lang, "Zona", "Zone"), word(lang, "Dominio", "Domain"),
		word(lang, "Domanda", "Question"), word(lang, "Risposta", "Answer"), word(lang, "Peso", "Weight"), word(lang, "Carenza", "Gap"),
		word(lang, "Rischio", "Risk"), word(lang, "Livello", "Level"), word(lang, "Orizzonte", "Horizon"), word(lang, "gg/uomo", "person-days"),
		word(lang, "Costo", "Cost"), word(lang, "Intervento", "Remediation"), word(lang, "Note", "Notes")}, gaps,
		map[string]float64{"F": 60, "O": 60, "P": 40}); err != nil {
		return nil, err
	}
	var qs [][]interface{}
	for qi := range x.Questions {
		q := &x.Questions[qi]
		var m, sc interface{} = "", ""
		if q.Maturity != nil {
			m = *q.Maturity
		}
		if q.Score != nil {
			sc = *q.Score
		}
		qs = append(qs, []interface{}{q.Framework, q.ID, q.Zone, q.DomainName, refsText(q.Refs, lang), q.Text, q.Answer, m, sc, q.Notes,
			q.Flagged, q.Skipped, q.AnsweredBy, strings.Join(q.Evidence, " | ")})
	}
	if err := sheet(word(lang, "Risposte", "Answers"), []string{"framework", "id", word(lang, "Zona", "Zone"), word(lang, "Dominio", "Domain"),
		word(lang, "Riferimenti", "References"), word(lang, "Domanda", "Question"), word(lang, "Risposta", "Answer"), word(lang, "Maturità", "Maturity"),
		word(lang, "Punteggio", "Score"), word(lang, "Note", "Notes"), word(lang, "Da rivedere", "Flagged"), word(lang, "Saltata", "Skipped"),
		word(lang, "Risposto da", "Answered by"), word(lang, "Evidenze", "Evidence")}, qs, map[string]float64{"F": 60, "J": 40}); err != nil {
		return nil, err
	}
	var evs [][]interface{}
	for ei := range x.Evidence {
		e := &x.Evidence[ei]
		evs = append(evs, []interface{}{e.Filename, e.Framework, e.QuestionID, e.Size, e.SHA256, e.UploadedBy, e.UploadedAt.UTC().Format(time.RFC3339), e.Note})
	}
	if err := sheet(word(lang, "Evidenze", "Evidence"), []string{"file", "framework", "id", "bytes", "sha256", word(lang, "Caricato da", "Uploaded by"),
		word(lang, "Caricato il", "Uploaded at"), word(lang, "Nota", "Note")}, evs, nil); err != nil {
		return nil, err
	}
	var acts [][]interface{}
	for aci := range x.Actions {
		ac := &x.Actions[aci]
		due := ""
		if ac.DueAt != nil {
			due = *ac.DueAt
		}
		acts = append(acts, []interface{}{ac.ID, ac.QuestionID, ac.ZoneName, ac.Title, ac.Owner, due, ac.Status, ac.Horizon, ac.Risk, ac.EffortDays})
	}
	if err := sheet(word(lang, "Azioni", "Actions"), []string{"id", word(lang, "Domanda", "Question"), word(lang, "Zona", "Zone"), word(lang, "Azione", "Action"),
		word(lang, "Responsabile", "Owner"), word(lang, "Scadenza", "Due"), word(lang, "Stato", "Status"), word(lang, "Orizzonte", "Horizon"),
		word(lang, "Rischio", "Risk"), word(lang, "gg/uomo", "person-days")}, acts, map[string]float64{"D": 60}); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
