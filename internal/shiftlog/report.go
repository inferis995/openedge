package shiftlog

import (
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/csvsafe"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// SectionShiftLog is the report section of the logbook: its entries over
// the report's period, oldest first.
const SectionShiftLog = "shift_log"

// SectionParams are the section's settings.
type SectionParams struct {
	Category string `json:"category,omitempty"`
	SiteID   int    `json:"site_id,omitempty"`
	// NoAuto leaves the automatic entries out.
	NoAuto bool `json:"no_auto,omitempty"`
}

func init() {
	reports.RegisterSection(SectionShiftLog, reports.SectionKind{
		NameIt: "Giornale di turno", NameEn: "Shift logbook",
		Validate: func(s *reports.Section) error {
			var p SectionParams
			if len(s.Params) > 0 {
				return json.Unmarshal(s.Params, &p)
			}
			return nil
		},
		Render: renderSection,
	})
}

func renderSection(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
	if env.DB == nil {
		return reports.Block{Text: env.Word("Nessun dato.", "No data.")}, nil
	}
	if !modules.Enabled(ctx, env.DB, env.OrgID, modules.ShiftLog) {
		return reports.Block{Text: env.Word("Il modulo Giornale di turno è disattivato per questa organizzazione.",
			"The Shift logbook module is switched off for this organization.")}, nil
	}
	var p SectionParams
	if len(s.Params) > 0 {
		_ = json.Unmarshal(s.Params, &p)
	}
	site := p.SiteID
	if site == 0 {
		site = env.SiteID
	}
	from, to := env.From, env.To
	st := &Store{DB: env.DB}
	list, err := st.List(ctx, env.OrgID, &Filter{From: &from, To: &to, SiteID: site, Category: p.Category, Ascending: true, Limit: 2000})
	if err != nil {
		return reports.Block{}, err
	}
	if p.NoAuto {
		kept := list[:0]
		for i := range list {
			if list[i].Kind != KindAuto {
				kept = append(kept, list[i])
			}
		}
		list = kept
	}
	return Block(list, env.Zone, env.Language), nil
}

// kindWord is a kind in the report's language.
func kindWord(kind, lang string) string {
	it := map[string]string{KindNote: "nota", KindAuto: "automatica", KindHandover: "consegna turno", KindCorrection: "rettifica", KindAck: "presa visione"}
	en := map[string]string{KindNote: "note", KindAuto: "automatic", KindHandover: "handover", KindCorrection: "correction", KindAck: "acknowledgement"}
	if lang == "en" {
		return en[kind]
	}
	return it[kind]
}

// rowText is an entry's text with what the report must show of it: a
// handover's open items and acknowledgement, what a correction corrects.
func rowText(e *Entry, lang string) string {
	text := e.Text
	word := func(it, en string) string {
		if lang == "en" {
			return en
		}
		return it
	}
	if e.RefID != nil {
		text = word("[rif. voce ", "[re entry ") + strconv.FormatInt(*e.RefID, 10) + "] " + text
	}
	if len(e.OpenItems) > 0 {
		text += " — " + word("Punti aperti: ", "Open items: ") + strings.Join(e.OpenItems, "; ")
	}
	if len(e.CorrectedBy) > 0 {
		ids := make([]string, len(e.CorrectedBy))
		for i, id := range e.CorrectedBy {
			ids[i] = strconv.FormatInt(id, 10)
		}
		text += " " + word("(rettificata da ", "(corrected by ") + strings.Join(ids, ", ") + ")"
	}
	return text
}

// Block is the logbook's entries as a report block: the PDF export and the
// report section draw the same table.
func Block(list []Entry, loc *time.Location, lang string) reports.Block {
	if loc == nil {
		loc = time.Local
	}
	word := func(it, en string) string {
		if lang == "en" {
			return en
		}
		return it
	}
	t := reports.Table{Text: true, Wrap: true, Columns: []string{"#", word("Quando", "When"), word("Turno", "Shift"),
		word("Tipo", "Kind"), word("Categoria", "Category"), word("Testo", "Text"), word("Autore", "Author")}}
	for i := range list {
		e := &list[i]
		t.Rows = append(t.Rows, []reports.Cell{{Text: strconv.FormatInt(e.Seq, 10)}, {Text: e.OccurredAt.In(loc).Format("2006-01-02 15:04:05")},
			{Text: e.ShiftName}, {Text: kindWord(e.Kind, lang)}, {Text: e.Category}, {Text: rowText(e, lang)}, {Text: e.Author}})
	}
	b := reports.Block{Type: SectionShiftLog, Title: word("Giornale di turno", "Shift logbook"), Tables: []reports.Table{t}}
	if len(list) == 0 {
		b.Text = word("Nessuna voce nel periodo.", "No entries in the period.")
	}
	return b
}

// WriteCSV writes the entries as CSV, with each entry's hash: the export
// can be checked against the logbook.
func WriteCSV(w io.Writer, list []Entry, loc *time.Location) error {
	if loc == nil {
		loc = time.Local
	}
	cw := csvsafe.NewWriter(w)
	if err := cw.Write([]string{"seq", "id", "occurred_at", "written_at", "site", "shift", "kind", "category", "text", "open_items",
		"ref_id", "acknowledged_by", "acknowledged_at", "links", "author", "via", "hash"}); err != nil {
		return err
	}
	for i := range list {
		e := &list[i]
		ref, ackBy, ackAt := "", "", ""
		if e.RefID != nil {
			ref = strconv.FormatInt(*e.RefID, 10)
		}
		if e.Ack != nil {
			ackBy, ackAt = e.Ack.By, e.Ack.At.In(loc).Format(time.RFC3339)
		}
		links := make([]string, len(e.Links))
		for j, l := range e.Links {
			links[j] = l.Type + ":" + strconv.FormatInt(l.ID, 10)
		}
		if err := cw.Write([]string{strconv.FormatInt(e.Seq, 10), strconv.FormatInt(e.ID, 10), e.OccurredAt.In(loc).Format(time.RFC3339),
			e.At.In(loc).Format(time.RFC3339), e.SiteName, e.ShiftName, e.Kind, e.Category, e.Text, strings.Join(e.OpenItems, "; "),
			ref, ackBy, ackAt, strings.Join(links, " "), e.Author, e.Via, e.Hash}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
