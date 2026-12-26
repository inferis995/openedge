package tenantbilling

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/csvsafe"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The statement as a PDF (Italian by default) and the CSV for accounting.

// KindName is a statement kind in a language.
func KindName(kind, lang string) string {
	switch kind {
	case KindCreditNote:
		return word(lang, "Nota di credito", "Credit note")
	case KindDebitNote:
		return word(lang, "Nota di debito", "Debit note")
	}
	return word(lang, "Rendiconto di addebito consumi", "Consumption statement")
}

func methodName(m, lang string) string {
	switch m {
	case MethodShares:
		return word(lang, "quota fissa %", "fixed share %")
	case MethodArea:
		return word(lang, "superficie (m²)", "area (m²)")
	case MethodConsumption:
		return word(lang, "proporzionale ai consumi", "consumption ratio")
	}
	return m
}

func consName(m, lang string) string {
	switch m {
	case ConsReadings:
		return word(lang, "letture", "readings")
	case ConsIntegral:
		return word(lang, "integrale della potenza", "power integral")
	case ConsEstimate:
		return word(lang, "STIMA", "ESTIMATE")
	case ConsMissing:
		return word(lang, "DATI MANCANTI", "DATA MISSING")
	}
	return m
}

func utilityName(k, lang string) string {
	if u, ok := UtilityByKey(k); ok {
		return word(lang, u.It, u.En)
	}
	return k
}

func dayText(d, lang string) string {
	t, err := time.Parse("2006-01-02", d)
	if err != nil {
		return d
	}
	if lang == "en" {
		return t.Format("2006-01-02")
	}
	return t.Format("02/01/2006")
}

func num(v float64, dec int, lang string) reports.Cell {
	x := v
	return reports.Cell{Text: reports.FormatNumber(v, dec, lang), Num: &x, Decimals: dec}
}

// readingCells are what the register showed, and when and how it was read.
func readingCells(r *Reading, loc *time.Location, lang string) (value, taken reports.Cell) {
	if r == nil {
		return reports.Cell{Text: "–"}, reports.Cell{Text: "–"}
	}
	src := word(lang, "storico", "history")
	if r.Source == SourceManual {
		src = word(lang, "manuale", "manual")
	}
	return num(r.Value, 3, lang), reports.Cell{Text: r.At.In(loc).Format("02/01/2006 15:04") + " (" + src + ")"}
}

// zoneOf is the time zone a statement was worked out in.
func zoneOf(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil || name == "" {
		return reports.ServerZone()
	}
	return loc
}

// Document is a statement as a report document, ready for the PDF.
func Document(st *Statement, orgName, siteName, lang string) *reports.Document {
	loc := zoneOf(st.Zone)
	title := KindName(st.Kind, lang)
	if st.Number != "" {
		title += " " + st.Number
	} else {
		title += word(lang, " (BOZZA)", " (DRAFT)")
	}
	doc := &reports.Document{Title: title, Organization: orgName, Site: siteName, Zone: loc.String(), GeneratedAt: time.Now(),
		Language: lang, Period: dayText(st.PeriodFrom, lang) + " – " + dayText(st.PeriodTo, lang)}
	if from, to, err := PeriodBounds(st.PeriodFrom, st.PeriodTo, loc); err == nil {
		doc.From, doc.To = from, to
	}
	doc.Blocks = append(doc.Blocks, headerBlock(st, loc, lang), meterBlock(st, loc, lang), linesBlock(st, lang), totalsBlock(st, lang))
	if len(st.Warnings) > 0 || st.Estimated {
		text := ""
		if st.Estimated {
			text = word(lang, "Attenzione: alcuni consumi sono stimati (vedi le letture). ", "Note: some consumption is estimated (see the readings). ")
		}
		lines := make([]string, 0, len(st.Warnings))
		for _, w := range st.Warnings {
			lines = append(lines, WarningText(w, lang))
		}
		doc.Blocks = append(doc.Blocks, reports.Block{Title: word(lang, "Avvertenze", "Warnings"), Text: text + strings.Join(lines, "\n")})
	}
	doc.Blocks = append(doc.Blocks, reports.Block{Text: word(lang,
		"Documento di ripartizione e addebito dei consumi. Non è una fattura elettronica né un documento fiscale (FatturaPA/SdI non gestiti).",
		"Consumption allocation and charge statement. It is not an electronic invoice nor a fiscal document (FatturaPA/SdI not handled).")})
	return doc
}

func headerBlock(st *Statement, loc *time.Location, lang string) reports.Block {
	t := &st.Tenant
	rows := [][2]string{
		{word(lang, "Inquilino", "Tenant"), t.Name},
		{word(lang, "Partita IVA", "VAT number"), t.VATNumber},
		{word(lang, "Codice fiscale", "Fiscal code"), t.FiscalCode},
		{word(lang, "Indirizzo", "Address"), t.Address},
		{word(lang, "Referente", "Contact"), strings.TrimSpace(t.ContactName + " " + t.Email)},
		{word(lang, "Periodo", "Period"), dayText(st.PeriodFrom, lang) + " – " + dayText(st.PeriodTo, lang)},
	}
	if st.Number != "" && st.IssuedAt != nil {
		rows = append(rows, [2]string{word(lang, "Emesso il", "Issued on"), st.IssuedAt.In(loc).Format("02/01/2006")})
	}
	if st.RefID != nil {
		rows = append(rows, [2]string{word(lang, "Rettifica del rendiconto", "Corrects statement"), "#" + strconv.Itoa(*st.RefID)})
	}
	if st.Notes != "" {
		rows = append(rows, [2]string{word(lang, "Note", "Notes"), st.Notes})
	}
	tb := reports.Table{Text: true, Wrap: true, Columns: []string{"", ""}}
	for _, r := range rows {
		if r[1] != "" {
			tb.Rows = append(tb.Rows, []reports.Cell{{Text: r[0]}, {Text: r[1]}})
		}
	}
	return reports.Block{Title: word(lang, "Intestatario", "Billed to"), Tables: []reports.Table{tb}}
}

func meterBlock(st *Statement, loc *time.Location, lang string) reports.Block {
	tb := reports.Table{Wrap: true, Columns: []string{word(lang, "Contatore", "Meter"), word(lang, "Servizio", "Utility"),
		word(lang, "Lettura iniziale", "Start reading"), word(lang, "Rilevata", "Taken"), word(lang, "Lettura finale", "End reading"),
		word(lang, "Rilevata", "Taken"), word(lang, "Consumo", "Consumption"), word(lang, "Unità", "Unit"), word(lang, "Metodo", "Method")}}
	for i := range st.Meters {
		m := &st.Meters[i]
		sv, sa := readingCells(m.Start, loc, lang)
		ev, ea := readingCells(m.End, loc, lang)
		method := consName(m.Method, lang)
		if len(m.Replacements) > 0 {
			method += word(lang, fmt.Sprintf(", %d sostituzioni", len(m.Replacements)), fmt.Sprintf(", %d replacements", len(m.Replacements)))
		}
		if m.Rollovers > 0 {
			method += word(lang, ", giro contatore", ", rollover")
		}
		if m.Resets > 0 {
			method += word(lang, ", azzerato o sostituito", ", reset or replaced")
		}
		if m.Multiplier != 1 && m.Multiplier != 0 {
			method += " ×" + reports.FormatNumber(m.Multiplier, 4, lang)
		}
		tb.Rows = append(tb.Rows, []reports.Cell{{Text: m.Name}, {Text: utilityName(m.Utility, lang)}, sv, sa, ev,
			ea, quantityCell(m, lang), {Text: m.Unit}, {Text: method}})
		if m.Note != "" {
			tb.Notes = append(tb.Notes, m.Name+": "+m.Note)
		}
	}
	b := reports.Block{Title: word(lang, "Letture dei contatori", "Meter readings"), Tables: []reports.Table{tb}}
	if len(st.Meters) == 0 {
		b.Text = word(lang, "Nessun contatore.", "No meters.")
	}
	return b
}

// quantityCell is what a meter measured, a dash when nothing is known.
func quantityCell(m *MeterResult, lang string) reports.Cell {
	if m.Method == ConsMissing {
		return reports.Cell{Text: "–"}
	}
	return num(m.Quantity, 3, lang)
}

func linesBlock(st *Statement, lang string) reports.Block {
	tb := reports.Table{Wrap: true, Columns: []string{word(lang, "Voce", "Item"), word(lang, "Ripartizione", "Allocation"),
		word(lang, "Fascia", "Band"), word(lang, "Quantità", "Quantity"), word(lang, "Unità", "Unit"), word(lang, "Prezzo", "Price"),
		word(lang, "Importo", "Amount"), word(lang, "IVA %", "VAT %")}}
	for i := range st.Lines {
		l := &st.Lines[i]
		item := l.Text
		if item == "" {
			item = utilityName(l.Utility, lang) + ", " + l.Rule
		}
		if l.Estimated {
			item += word(lang, " (stima)", " (estimate)")
		}
		if l.Note != "" && (i == 0 || st.Lines[i-1].RuleID != l.RuleID) { // once, not at every band
			item += ", " + l.Note
		}
		alloc := ""
		if l.Method != "" {
			alloc = methodName(l.Method, lang) + " " + reports.FormatNumber(l.SharePct, 2, lang) + " %"
		}
		band := l.Band
		if band == FlatBand {
			band = word(lang, "monoraria", "flat")
		}
		tb.Rows = append(tb.Rows, []reports.Cell{{Text: item}, {Text: alloc}, {Text: band}, num(l.Quantity, 3, lang), {Text: l.Unit},
			num(l.Price, 5, lang), num(l.Amount, 2, lang), num(l.VATPct, 0, lang)})
	}
	return reports.Block{Title: word(lang, "Dettaglio degli addebiti", "Charges"), Tables: []reports.Table{tb}}
}

func totalsBlock(st *Statement, lang string) reports.Block {
	tb := reports.Table{Columns: []string{word(lang, "Aliquota IVA %", "VAT rate %"), word(lang, "Imponibile", "Net"), word(lang, "IVA", "VAT")}}
	for _, r := range st.Totals.ByVAT {
		tb.Rows = append(tb.Rows, []reports.Cell{num(r.Pct, 0, lang), num(r.Net, 2, lang), num(r.VAT, 2, lang)})
	}
	tiles := []reports.TileValue{
		{Label: word(lang, "Imponibile", "Net"), Value: reports.FormatNumber(st.Totals.Net, 2, lang), Unit: st.Currency},
		{Label: word(lang, "IVA", "VAT"), Value: reports.FormatNumber(st.Totals.VAT, 2, lang), Unit: st.Currency},
		{Label: word(lang, "Totale", "Total"), Value: reports.FormatNumber(st.Totals.Total, 2, lang), Unit: st.Currency},
	}
	return reports.Block{Title: word(lang, "Totali", "Totals"), Tiles: tiles, Tables: []reports.Table{tb}}
}

// WriteCSV writes statements for accounting: one row per statement and VAT
// rate (the rows of a statement add up to its total), drafts excluded by
// the caller when it wants.
func WriteCSV(w io.Writer, list []Statement) error {
	cw := csvsafe.NewWriter(w)
	cw.Comma = ';'
	if err := cw.Write([]string{"number", "kind", "status", "issued_at", "tenant", "vat_number", "fiscal_code", "period_from", "period_to",
		"vat_pct", "net", "vat", "total", "currency", "estimated", "ref_id", "statement_id", "notes"}); err != nil {
		return err
	}
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	for i := range list {
		st := &list[i]
		issued, ref := "", ""
		if st.IssuedAt != nil {
			issued = st.IssuedAt.UTC().Format(time.RFC3339)
		}
		if st.RefID != nil {
			ref = strconv.Itoa(*st.RefID)
		}
		rows := st.Totals.ByVAT
		if len(rows) == 0 {
			rows = []VATRow{{}}
		}
		for _, r := range rows {
			if err := cw.Write([]string{st.Number, st.Kind, st.Status, issued, st.Tenant.Name, st.Tenant.VATNumber, st.Tenant.FiscalCode,
				st.PeriodFrom, st.PeriodTo, strconv.FormatFloat(r.Pct, 'f', -1, 64), f(r.Net), f(r.VAT), f(r.Net + r.VAT), st.Currency,
				strconv.FormatBool(st.Estimated), ref, strconv.Itoa(st.ID), lineNotes(st)}); err != nil {
				return err
			}
		}
	}
	cw.Flush()
	return cw.Error()
}

// lineNotes are the notes of a statement's lines, each once: two rules can
// share a meter.
func lineNotes(st *Statement) string {
	var out []string
	for i := range st.Lines {
		for _, n := range strings.Split(st.Lines[i].Note, "; ") {
			if n != "" && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return strings.Join(out, "; ")
}
