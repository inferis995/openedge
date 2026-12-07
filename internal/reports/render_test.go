package reports

import (
	"bytes"
	"context"
	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/utility"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func hourly(from time.Time, vals ...float64) []Bucket {
	out := make([]Bucket, len(vals))
	for i, v := range vals {
		out[i] = Bucket{Start: from.Add(time.Duration(i) * time.Hour), Avg: v, Min: v, Max: v, Last: v, Count: 1}
	}
	return out
}

func TestSeriesAggregates(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s := &Series{Width: time.Hour, Buckets: []Bucket{
		{Start: t0, Avg: 10, Min: 5, Max: 20, Last: 12, Count: 4},
		{Start: t0.Add(time.Hour), Avg: 20, Min: 15, Max: 25, Last: 18, Count: 1},
	}}
	whole := []Interval{{From: t0, To: t0.Add(2 * time.Hour)}}
	want := map[string]float64{
		AggAvg: 12, // (10·4 + 20·1) / 5: weighted by the samples, not by the hours
		AggMin: 5, AggMax: 25, AggLast: 18, AggSum: 60, AggCount: 5, AggIntegral: 30,
	}
	for agg, w := range want {
		if v, ok := s.Agg(agg, whole, ""); !ok || math.Abs(v-w) > 1e-9 {
			t.Errorf("%s = %v (%v), want %v", agg, v, ok, w)
		}
	}
	if _, ok := s.Agg(AggAvg, []Interval{{From: t0.Add(5 * time.Hour), To: t0.Add(6 * time.Hour)}}, ""); ok {
		t.Error("an empty interval gave a value: it must show as no data")
	}
}

func TestCounterDeltaWithReset(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	base := 1000.0
	s := &Series{Width: time.Hour, Baseline: &base, Buckets: hourly(t0, 1010, 1025, 5, 20)}
	// 10 + 15 + (reset: 5) + 15
	if v, _ := s.Agg(AggDelta, []Interval{{From: t0, To: t0.Add(4 * time.Hour)}}, ""); v != 45 {
		t.Errorf("delta %v, want 45", v)
	}
	// By band: the growth of each hour goes to the band the hour is in.
	iv := []Interval{
		{From: t0, To: t0.Add(2 * time.Hour), Band: "A"},
		{From: t0.Add(2 * time.Hour), To: t0.Add(3 * time.Hour), Band: "B"},
		{From: t0.Add(3 * time.Hour), To: t0.Add(4 * time.Hour), Band: "A"},
	}
	a, _ := s.Agg(AggDelta, iv, "A")
	b, _ := s.Agg(AggDelta, iv, "B")
	if a != 40 || b != 5 {
		t.Errorf("by band A %v B %v, want 40 5", a, b)
	}
}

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
		{math.NaN(), 2, "it", "—"},
	}
	for _, c := range cases {
		if got := FormatNumber(c.v, c.d, c.lang); got != c.want {
			t.Errorf("FormatNumber(%v,%d,%s) = %q, want %q", c.v, c.d, c.lang, got, c.want)
		}
	}
}

type fakeSource struct {
	tags   map[int]TagInfo
	series map[int]*Series
	alarms *AlarmData
	width  time.Duration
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

func (f *fakeSource) Series(_ context.Context, ids []int, _, _ time.Time, width time.Duration) (map[int]*Series, error) {
	f.width = width
	return f.series, nil
}

func (f *fakeSource) Alarms(context.Context, time.Time, time.Time, []string, int, int) (*AlarmData, error) {
	return f.alarms, nil
}

func (f *fakeSource) PVPerformance(context.Context, int, time.Time, time.Time, *time.Location) (*PVReport, error) {
	day := utility.PlantDay{Day: "2026-11-30", PVPerformance: utility.PVPerformance{EnergyKWh: 480, IrradiationKWhM2: 6}}
	day.Ratios(100)
	return &PVReport{Plant: "Campo FV", PeakKWp: 100, Total: day.PVPerformance, Days: []utility.PlantDay{day}}, nil
}

func (f *fakeSource) AlarmKPI(context.Context, time.Time, time.Time) (*alarms.KPIReport, error) {
	mtta := 120.0
	return &alarms.KPIReport{Total: 20, AvgPer10Min: 3.33, MaxPer10Min: 19, PercentTimeInFlood: 16.67, MTTAS: &mtta,
		Top:        []alarms.KPIPoint{{Tag: "temperatura", Message: "Troppo caldo", Count: 15, Percent: 75}},
		Chattering: []alarms.KPIPoint{{Tag: "pressione", Message: "Oscilla", Count: 4, MaxInWindow: 4}}}, nil
}

func sampleDoc(t *testing.T) (*Document, *fakeSource) {
	t.Helper()
	loc := rome(t)
	from := time.Date(2026, 11, 30, 0, 0, 0, 0, loc) // a Monday
	to := from.AddDate(0, 0, 1)
	vals := make([]float64, 24)
	for i := range vals {
		vals[i] = float64(100 + 10*i) // an energy counter: +10 kWh an hour
	}
	base := 90.0
	temp := make([]float64, 24)
	for i := range temp {
		temp[i] = 20 + float64(i%5)
	}
	src := &fakeSource{
		tags: map[int]TagInfo{
			1: {ID: 1, Alias: "energia_attiva", Unit: "kWh", Decimals: 1},
			2: {ID: 2, Alias: "temperatura", Unit: "°C", Decimals: 1},
		},
		series: map[int]*Series{
			1: {Width: time.Hour, Baseline: &base, Buckets: hourly(from, vals...)},
			2: {Width: time.Hour, Buckets: hourly(from, temp...)},
		},
		alarms: &AlarmData{BySeverity: map[string]int{"critical": 1, "warning": 2}, Total: 3, Acked: 2, StillOpen: 1,
			TopTags: []AlarmTagCount{{Alias: "temperatura", Count: 3}},
			List:    []AlarmRow{{Time: from.Add(3 * time.Hour), Severity: "critical", Tag: "temperatura", Message: "Troppo caldo — ×°"}}},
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
			{Type: SectionPV, PlantID: 1},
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
	if src.width != time.Hour {
		t.Errorf("bucket width %v, want an hour (every cut is on a whole hour)", src.width)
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
	if tbl.Rows[1][0].Text != "tag #9 (rimosso)" || tbl.Rows[1][2].Text != "—" {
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

func TestResolutionFollowsCuts(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Skip("no tzdata")
	}
	from, to, _ := PeriodSpec{Kind: PeriodDay, Offset: -1}.Resolve(time.Date(2026, 12, 6, 12, 0, 0, 0, loc), loc)
	if Resolution([]time.Time{from, to}) != time.Minute {
		t.Error("a day in a zone half an hour off UTC needs minute buckets")
	}
	r := rome(t)
	from, to, _ = PeriodSpec{Kind: PeriodDay, Offset: -1}.Resolve(time.Date(2026, 12, 6, 12, 0, 0, 0, r), r)
	if Resolution([]time.Time{from, to}) != time.Hour {
		t.Error("a day in Rome is whole hours")
	}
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
