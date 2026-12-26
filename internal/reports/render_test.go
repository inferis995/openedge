package reports

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/history"
)

func TestFormatNumber(t *testing.T) {
	cases := []struct {
		v    float64
		d    int
		lang string
		want string
	}{
		{1234.5, 2, "it", "1.234,50"},
		{1234.5, 2, "en", "1,234.50"},
		{-1234567.891, 1, "it", "-1.234.567,9"},
		{-0.001, 2, "it", "0,00"},
		{999, 0, "it", "999"},
		{math.NaN(), 2, "it", "–"},
	}
	for _, c := range cases {
		if got := FormatNumber(c.v, c.d, c.lang); got != c.want {
			t.Errorf("FormatNumber(%v,%d,%s) = %q, want %q", c.v, c.d, c.lang, got, c.want)
		}
	}
}

// fakeSource is a plant of tags whose value in each local hour of the day is
// given: a counter that goes up evenly by rate, or a value held for the hour.
type fakeSource struct {
	tags   map[int]TagInfo
	alarms *AlarmData
	from   time.Time
	rate   map[int]float64
	value  map[int]func(hour int) float64
	// asked are the tags whose consumption was asked for
	asked map[int]bool
	// coverage of every figure
	coverage float64
	drops    []history.Drop
}

func (f *fakeSource) Tags(_ context.Context, ids []int) (map[int]TagInfo, error) {
	out := map[int]TagInfo{}
	for _, id := range ids {
		if t, ok := f.tags[id]; ok {
			out[id] = t
		}
	}
	return out, nil
}

func (f *fakeSource) Figures(_ context.Context, ids []int, stretches []Stretch, counters map[int]bool) (map[int][]Figures, error) {
	f.asked = counters
	out := map[int][]Figures{}
	for _, id := range ids {
		for _, s := range stretches {
			fig := unknown()
			fig.Elapsed = Elapsed(s, s[len(s)-1].To)
			fig.Known = time.Duration(float64(fig.Elapsed) * f.coverage)
			fig.Counted, fig.Drops = fig.Known, f.drops
			if r, ok := f.rate[id]; ok {
				fig.Delta = r * fig.Elapsed.Hours()
			}
			if v := f.value[id]; v != nil {
				fig.Avg, fig.Min, fig.Max = 0, math.Inf(1), math.Inf(-1)
				for _, iv := range s {
					for at := iv.From; at.Before(iv.To); at = at.Add(time.Hour) {
						x := v(int(at.Sub(f.from).Hours()))
						fig.Avg += x / fig.Elapsed.Hours()
						fig.Min, fig.Max = min(fig.Min, x), max(fig.Max, x)
					}
				}
			}
			out[id] = append(out[id], fig)
		}
	}
	return out, nil
}

func (f *fakeSource) Alarms(context.Context, time.Time, time.Time, []string, int, int) (*AlarmData, error) {
	return f.alarms, nil
}

func (f *fakeSource) AlarmKPI(context.Context, time.Time, time.Time) (*alarms.KPIReport, error) {
	mtta := 120.0
	return &alarms.KPIReport{Total: 20, AvgPer10Min: 3.33, MaxPer10Min: 19, PercentTimeInFlood: 16.67, MTTAS: &mtta,
		Top:        []alarms.KPIPoint{{Tag: "temperatura", Message: "Troppo caldo", Count: 15, Percent: 75}},
		Chattering: []alarms.KPIPoint{{Tag: "pressione", Message: "Oscilla", Count: 4, MaxInWindow: 4}}}, nil
}

func sampleDoc(t *testing.T, change ...func(*fakeSource)) (*Document, *fakeSource) {
	t.Helper()
	loc := rome(t)
	from := time.Date(2026, 11, 30, 0, 0, 0, 0, loc) // a Monday
	to := from.AddDate(0, 0, 1)
	src := &fakeSource{
		tags: map[int]TagInfo{
			1: {ID: 1, Alias: "energia_attiva", Unit: "kWh", Decimals: 1},
			2: {ID: 2, Alias: "temperatura", Unit: "°C", Decimals: 1},
		},
		from:     from,
		rate:     map[int]float64{1: 10}, // kWh an hour
		value:    map[int]func(int) float64{2: func(h int) float64 { return 20 + float64(h%5) }},
		coverage: 1,
		alarms: &AlarmData{BySeverity: map[string]int{"critical": 1, "warning": 2}, Total: 3, Acked: 2, StillOpen: 1,
			TopTags: []AlarmTagCount{{Alias: "temperatura", Count: 3}},
			List:    []AlarmRow{{Time: from.Add(3 * time.Hour), Severity: "critical", Tag: "temperatura", Message: "Troppo caldo — ×°"}}},
	}
	for _, f := range change {
		f(src)
	}
	two := 2
	def := Definition{
		Title: "Report giornaliero", Calendar: "it-arera-f123",
		Header: Header{ShowOrganization: true, Subtitle: "Linea 1"},
		Sections: []Section{
			{Type: SectionText, Title: "Note", Text: "Periodo {{period}} di {{organization}}.\nSeconda riga."},
			{Type: SectionKPI, Title: "KPI", Tiles: []Tile{{Label: "Energia F1", TagID: 1, Aggregate: AggDelta, Band: "F1"}, {Label: "Temp. max", TagID: 2, Aggregate: AggMax}}},
			{Type: SectionTable, Title: "Energia per fascia", Tags: []int{1, 9}, Aggregates: []string{AggDelta}, ByBand: true, Decimals: &two},
			{Type: SectionTable, Title: "Temperature", Tags: []int{2}, Aggregates: []string{AggMin, AggAvg, AggMax}},
			{Type: SectionChart, Title: "Andamento", Tags: []int{2}, Chart: "line", Interval: "hour"},
			{Type: SectionChart, Title: "Energia oraria", Tags: []int{1}, Chart: "bar", Aggregate: AggDelta, Interval: "hour"},
			{Type: SectionAlarms, Title: "Allarmi", List: true},
			{Type: SectionAlarmKPI, Title: "Prestazioni del sistema allarmi"},
		},
	}
	def.Normalize()
	if err := def.Validate(); err != nil {
		t.Fatal(err)
	}
	cal := Presets["it-arera-f123"].Calendar
	doc, err := Build(context.Background(), src, &def, &Input{
		Organization: "Caseificio Rossi", PeriodKind: PeriodDay, From: from, To: to, Zone: loc, Calendar: &cal, GeneratedAt: to,
	})
	if err != nil {
		t.Fatal(err)
	}
	return doc, src
}

func TestBuildNumbers(t *testing.T) {
	doc, src := sampleDoc(t)
	if !src.asked[1] || src.asked[2] {
		t.Errorf("the consumption of %v was asked for", src.asked)
	}
	if doc.Blocks[0].Text != "Periodo 30/11/2026 di Caseificio Rossi.\nSeconda riga." {
		t.Errorf("text %q", doc.Blocks[0].Text)
	}
	// F1 is 08:00–19:00: 11 hours of 10 kWh.
	if tl := doc.Blocks[1].Tiles[0]; tl.Num == nil || *tl.Num != 110 || tl.Value != "110,0" {
		t.Errorf("F1 tile %+v", tl)
	}
	tbl := doc.Blocks[2].Tables[0]
	wantCols := []string{"Tag", "Unità", "Consumo", "Consumo F1", "Consumo F2", "Consumo F3"}
	if strings.Join(tbl.Columns, "|") != strings.Join(wantCols, "|") {
		t.Errorf("columns %v", tbl.Columns)
	}
	row := tbl.Rows[0]
	got := []string{row[2].Text, row[3].Text, row[4].Text, row[5].Text}
	if strings.Join(got, " ") != "240,00 110,00 50,00 80,00" {
		t.Errorf("energy row %v", got)
	}
	if tbl.Rows[1][0].Text != "tag #9 (rimosso)" || tbl.Rows[1][2].Text != "–" {
		t.Errorf("a removed tag: %v", tbl.Rows[1])
	}
	if hrs := tbl.Rows[2]; hrs[3].Text != "11" || hrs[4].Text != "5" || hrs[5].Text != "8" {
		t.Errorf("hours row %v", hrs)
	}
	ch := doc.Blocks[4].Chart
	if len(ch.Labels) != 24 || len(ch.Series) != 1 || *ch.Series[0].Values[3] != 23 {
		t.Errorf("chart %d labels, value %v", len(ch.Labels), ch.Series[0].Values[3])
	}
	if alarms := doc.Blocks[6].Tables; len(alarms) != 3 || alarms[0].Rows[0][1].Text != "3" {
		t.Errorf("alarm tables %+v", alarms)
	}
	if k := doc.Blocks[7]; len(k.Tiles) != 12 || k.Tiles[0].Value != "20" || k.Tiles[3].Value != "16,7" || k.Tiles[5].Value != "2,0" ||
		len(k.Tables) != 2 || k.Tables[0].Rows[0][2].Text != "15" || k.Tables[1].Rows[0][3].Text != "4" {
		t.Errorf("alarm_kpi block %+v", k)
	}
}

func TestRenderPDFAndXLSX(t *testing.T) {
	doc, _ := sampleDoc(t)
	pdf, err := RenderPDF(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) || len(pdf) < 2000 {
		t.Fatalf("not a PDF (%d bytes)", len(pdf))
	}
	doc.Landscape = true
	doc.Language = "en"
	if _, err = RenderPDF(doc); err != nil {
		t.Fatalf("landscape: %v", err)
	}

	data, err := RenderXLSX(doc)
	if err != nil {
		t.Fatal(err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	sheets := f.GetSheetList()
	if len(sheets) != 3 || sheets[0] != "Report" {
		t.Fatalf("sheets %v", sheets)
	}
	rows, _ := f.GetRows("Report", excelize.Options{RawCellValue: true})
	found := false
	for _, r := range rows {
		if len(r) >= 6 && r[0] == "energia_attiva" {
			found = r[2] == "240" && r[3] == "110" && r[4] == "50" && r[5] == "80"
		}
	}
	if !found {
		t.Errorf("the energy row is not in the workbook as numbers: %v", rows)
	}
}

// The unit is the figure's, not the tag's: a number of readings has none, the
// integral of a power is an energy, of a pump that runs the hours.
func TestUnitOfTheAggregate(t *testing.T) {
	b := &builder{doc: &Document{Language: "en"}, tags: map[int]TagInfo{1: {ID: 1, Unit: "kW"}, 2: {ID: 2}}}
	for _, c := range []struct {
		tag        int
		agg, given string
		want       string
	}{
		{1, AggAvg, "", "kW"}, {1, AggDelta, "", "kW"}, {1, AggCount, "", ""},
		{1, AggIntegral, "", "kW·h"}, {1, AggIntegral, "kWh", "kWh"},
		{2, AggIntegral, "", "h"}, {2, AggAvg, "", ""},
	} {
		tl := b.tiles(&Section{Tiles: []Tile{{TagID: c.tag, Aggregate: c.agg, Unit: c.given}}})
		if tl[0].Unit != c.want {
			t.Errorf("%s of tag %d, unit given %q: %q, want %q", c.agg, c.tag, c.given, tl[0].Unit, c.want)
		}
	}
}

// A period of which a part is not known says so: a column in the tables, a
// note under them, one in the tiles. A complete one has none of it.
func TestPartialPeriod(t *testing.T) {
	doc, _ := sampleDoc(t)
	if tbl := doc.Blocks[2].Tables[0]; len(tbl.Columns) != 6 || len(tbl.Notes) != 0 || doc.Blocks[1].Tiles[0].Note != "" {
		t.Errorf("a complete period: %v %v", tbl.Columns, tbl.Notes)
	}
	reset := history.Drop{At: time.Date(2026, 11, 30, 9, 21, 0, 0, time.UTC), From: 11200.196, To: 0}
	doc, _ = sampleDoc(t, func(f *fakeSource) { f.coverage, f.drops = 0.94449, []history.Drop{reset} })
	tbl := doc.Blocks[2].Tables[0]
	if len(tbl.Columns) != 7 || tbl.Columns[6] != "Dati %" || tbl.Rows[0][6].Text != "94,4 %" || tbl.Rows[1][6].Text != "–" {
		t.Errorf("%v %v", tbl.Columns, tbl.Rows)
	}
	want := "energia_attiva: dati noti per 94,4 % del periodo; il resto non è contato.|" +
		"energia_attiva: contatore sostituito o azzerato il 30/11/2026 10:21 (da 11.200,20 a 0,00)."
	if got := strings.Join(tbl.Notes, "|"); got != want {
		t.Errorf("notes %s", got)
	}
	if n := doc.Blocks[1].Tiles[0].Note; n != "dati noti: 94,4 % del tempo" {
		t.Errorf("tile note %q", n)
	}
	if _, err := RenderPDF(doc); err != nil {
		t.Fatal(err)
	}
	data, err := RenderXLSX(doc)
	if err != nil {
		t.Fatal(err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if found, _ := f.SearchSheet("Report", tbl.Notes[1]); len(found) != 1 {
		t.Errorf("the note is not in the workbook")
	}
	// 99.96 % is not 100.
	doc, _ = sampleDoc(t, func(f *fakeSource) { f.coverage = 0.9996 })
	if tbl := doc.Blocks[2].Tables[0]; tbl.Rows[0][6].Text != "99,9 %" || len(tbl.Notes) != 0 {
		t.Errorf("%v %v", tbl.Rows[0], tbl.Notes)
	}
}

// The hours of a chart are those on the wall, in a zone half an hour off the
// others too, and the repeated hour of autumn is two of them.
func TestChartGroupsFollowTheWallClock(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Skip("no tzdata")
	}
	from := time.Date(2026, 12, 5, 0, 0, 0, 0, loc)
	g, kind := chartGroups("auto", from, from.AddDate(0, 0, 1), loc)
	if kind != "hour" || len(g) != 24 {
		t.Fatalf("%d groups of a %s", len(g), kind)
	}
	for i, x := range g {
		if x.From.Hour() != i || x.From.Minute() != 0 || x.To.Sub(x.From) != time.Hour {
			t.Errorf("group %d: %v – %v", i, x.From, x.To)
		}
	}
	r := rome(t)
	from = time.Date(2026, 10, 25, 0, 0, 0, 0, r)
	g, _ = chartGroups("hour", from, time.Date(2026, 10, 26, 0, 0, 0, 0, r), r)
	if len(g) != 25 || g[2].From.Hour() != 2 || g[3].From.Hour() != 2 || g[24].From.Hour() != 23 {
		t.Errorf("%d hours on the longest day: %v", len(g), g)
	}
	from = time.Date(2026, 10, 24, 6, 30, 0, 0, r)
	g, kind = chartGroups("auto", from, from.AddDate(0, 0, 3), r)
	if kind != "day" || len(g) != 4 || g[1].To.Sub(g[1].From) != 25*time.Hour || !g[0].From.Equal(from) || !g[3].To.Equal(from.AddDate(0, 0, 3)) {
		t.Errorf("days %v", g)
	}
}

// A number is written whole, whatever room it has.
func TestLongNumbersAreNotCut(t *testing.T) {
	big := func(v float64, dec int) Cell { return Cell{Text: FormatNumber(v, dec, "it"), Num: &v, Decimals: dec} }
	row := []Cell{{Text: "contatore_energia"}, {Text: "kWh"}}
	cols := []string{"Tag", "Unità"}
	for i := range 8 {
		row = append(row, big(167615152.193*math.Pow10(i%3), 3))
		cols = append(cols, "Integrale (·h) F"+string(rune('1'+i)))
	}
	v := 1234567890123.45
	doc := &Document{Title: "x", Language: "it", Blocks: []Block{
		{Type: SectionTable, Tables: []Table{{Columns: cols, Rows: [][]Cell{row}}, {Columns: cols, Rows: [][]Cell{row}, Wrap: true}}},
		{Type: SectionKPI, Tiles: []TileValue{{Label: "Energia", Value: FormatNumber(v, 3, "it"), Num: &v, Unit: "kWh"}}},
		{Type: SectionChart, Chart: &Chart{Kind: "bar", Labels: []string{"1"}, Series: []ChartSeries{{Name: "x", Values: []*float64{&v}}}}},
	}}
	text := pdfText(t, doc)
	if strings.Contains(text, "…") || strings.Contains(text, "####") {
		t.Errorf("something is cut:\n%s", text)
	}
	for _, c := range row[2:] {
		if strings.Count(text, c.Text) < 2 {
			t.Errorf("%s is not in the PDF twice:\n%s", c.Text, text)
		}
	}
	for _, s := range []string{"1.234.567.890.123,450 kWh", "1.250.000.000.000"} {
		if !strings.Contains(text, s) {
			t.Errorf("%s is not in the PDF:\n%s", s, text)
		}
	}
}

// The hour it was made is of the zone that is written next to it, whatever the
// server's clock says.
func TestGeneratedByTheClockOfTheDocument(t *testing.T) {
	doc := &Document{Title: "x", Language: "it", Zone: "Europe/Rome", GeneratedAt: time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC)}
	for _, hide := range []bool{false, true} {
		doc.HidePeriod = hide
		if text := pdfText(t, doc); !strings.Contains(text, "01/01/2027 00:30") {
			t.Errorf("period hidden %v:\n%s", hide, text)
		}
	}
	data, err := RenderXLSX(doc)
	if err != nil {
		t.Fatal(err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if rows, _ := f.GetRows("Report"); !strings.Contains(fmt.Sprint(rows), "2027-01-01 00:30") {
		t.Errorf("workbook %v", rows)
	}
}

// The headings of nine columns, over texts and over numbers.
func TestHeadingsAreNotCut(t *testing.T) {
	v := 1234567890.123
	cols := []string{"Contatore", "Servizio", "Lettura iniziale", "Rilevata", "Lettura finale", "Rilevata", "Consumo", "Unità", "Metodo di lettura"}
	row := make([]Cell, len(cols))
	for i := range row {
		if row[i].Text = "testo"; i == 2 {
			row[i] = Cell{Text: FormatNumber(v, 3, "it"), Num: &v}
		}
	}
	text := pdfText(t, &Document{Title: "x", Language: "it", Blocks: []Block{{Type: SectionTable, Tables: []Table{{Columns: cols, Rows: [][]Cell{row}, Wrap: true}}}}})
	text = strings.Join(strings.Fields(text), " ") + " "
	for _, c := range append(cols, "1.234.567.890,123") {
		if !strings.Contains(text, c+" ") {
			t.Errorf("%q is not in the PDF:\n%s", c, text)
		}
	}
}

// A table of texts breaks its lines between words, not inside a code.
func TestWordsOfATextTableAreWhole(t *testing.T) {
	cols := []string{"Asset", "Zone", "CVE", "CVSS", "KEV", "Status", "Confidence", "Remediation"}
	row := []Cell{{Text: "PLC Linea 1"}, {Text: "Cella 1"}, {Text: "CVE-2026-90001"}, {Text: "8.7"}, {Text: "Yes"}, {Text: "Confirmed"}, {Text: "100 %"},
		{Text: "Update to V2.9.7 or later version, or block the web server of the device until then"}}
	text := pdfText(t, &Document{Title: "x", Language: "en", Blocks: []Block{{Type: SectionTable, Tables: []Table{{Columns: cols, Rows: [][]Cell{row}, Text: true, Wrap: true}}}}})
	lines := strings.Split(text, "\n")
	for _, want := range append(cols, "CVE-2026-90001", "Yes", "Confirmed", "100 %") {
		if !slices.Contains(lines, want) {
			t.Errorf("%q is not whole:\n%s", want, text)
		}
	}
}

// A word among eight numbers has the room it needs.
func TestAShortTextAmongNumbersIsNotCut(t *testing.T) {
	v := 1234.5
	cols, row := []string{"Contatore", "Vettore"}, []Cell{{Text: "Generale"}, {Text: "Energia elettrica"}}
	for range 8 {
		cols, row = append(cols, "Totale"), append(row, Cell{Text: "1.234,50", Num: &v})
	}
	text := pdfText(t, &Document{Title: "x", Language: "it", Blocks: []Block{{Type: SectionTable, Tables: []Table{{Columns: cols, Rows: [][]Cell{row}}}}}})
	if !strings.Contains(text, "Energia elettrica") {
		t.Errorf("cut:\n%s", text)
	}
}

// pdfText is what is written in the document's PDF, line by line.
func pdfText(t *testing.T, doc *Document) string {
	t.Helper()
	var lines []string
	if _, err := renderPDF(doc, func(s string) { lines = append(lines, s) }); err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

func TestDefinitionValidate(t *testing.T) {
	bad := []Definition{
		{Title: ""},
		{Title: "x"},
		{Title: "x", Sections: []Section{{Type: "pie"}}},
		{Title: "x", Sections: []Section{{Type: SectionTable}}},
		{Title: "x", Sections: []Section{{Type: SectionTable, Tags: []int{1}, Aggregates: []string{"median"}}}},
		{Title: "x", Sections: []Section{{Type: SectionTable, Tags: []int{1}, ByBand: true}}},
		{Title: "x", Calendar: "nope", Sections: []Section{{Type: SectionText, Text: "a"}}},
		{Title: "x", Sections: []Section{{Type: SectionKPI, Tiles: []Tile{{TagID: 1, Aggregate: "avg", Band: "F1"}}}}},
		{Title: "x", Sections: []Section{{Type: SectionText, Text: "  "}}},
	}
	for i, d := range bad {
		d.Normalize()
		if err := d.Validate(); err == nil {
			t.Errorf("definition %d accepted", i)
		}
	}
	for key, d := range ShippedTemplates {
		d.Normalize()
		if d.Title == "" || len(d.Sections) == 0 {
			t.Errorf("shipped template %s is empty", key)
		}
	}
}

// A list of a few drops, and a count of many.
func TestDropNotes(t *testing.T) {
	d := history.Drop{At: time.Date(2026, 11, 30, 9, 21, 0, 0, time.UTC), From: 99990, To: 12, Rollover: true}
	many := func(n int) []history.Drop {
		out := make([]history.Drop, n)
		for i := range out {
			out[i] = d
		}
		return out
	}
	for n, want := range map[int]string{
		0:                "",
		1:                "e: counter rolled over on 30/11/2026 09:21 (from 99,990 to 12).",
		700:              "e: the value goes back 700 times in the period; the consumption adds up what it rose each time.",
		history.MaxDrops: "e: the value goes back at least 1,000 times in the period; the consumption adds up what it rose each time.",
	} {
		if got := DropNotes("e", many(n), 0, time.UTC, "en"); got != want {
			t.Errorf("%d: %s, want %s", n, got, want)
		}
	}
}
