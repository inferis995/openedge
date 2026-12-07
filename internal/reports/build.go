package reports

import (
	"context"
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/utility"
)

// TagInfo is what a report shows of a tag.
type TagInfo struct {
	ID       int
	Alias    string
	Unit     string
	Decimals int
	Path     string // site / area / gateway
}

// AlarmData is the alarm summary of a period.
type AlarmData struct {
	BySeverity map[string]int
	Total      int
	StillOpen  int
	Acked      int
	TopTags    []AlarmTagCount
	List       []AlarmRow
}

// AlarmTagCount is one tag's alarm count.
type AlarmTagCount struct {
	Alias string
	Count int
}

// AlarmRow is one alarm.
type AlarmRow struct {
	Time     time.Time
	Cleared  *time.Time
	Severity string
	Tag      string
	Message  string
	Value    *float64
}

// DataSource is where a report reads the plant from. The database
// implementation (data.go) is scoped to one organization; tests use a fake.
type DataSource interface {
	Tags(ctx context.Context, ids []int) (map[int]TagInfo, error)
	Series(ctx context.Context, ids []int, from, to time.Time, width time.Duration) (map[int]*Series, error)
	Alarms(ctx context.Context, from, to time.Time, severities []string, top, limit int) (*AlarmData, error)
	// AlarmKPI is the alarm system's performance over the period.
	AlarmKPI(ctx context.Context, from, to time.Time) (*alarms.KPIReport, error)
	// PVPerformance is a plant's performance over the period, and by day
	// in loc (ErrNoPlant when the plant is not the organization's).
	PVPerformance(ctx context.Context, plantID int, from, to time.Time, loc *time.Location) (*PVReport, error)
}

// PVReport is a plant's performance for the pv_performance section.
type PVReport struct {
	Plant   string
	PeakKWp float64
	Total   utility.PVPerformance
	Days    []utility.PlantDay
}

// Input is everything about one run of a template except the template.
type Input struct {
	Organization string
	Site         string
	Logo         image.Image
	PeriodKind   string
	From, To     time.Time
	Zone         *time.Location
	Calendar     *Calendar
	GeneratedAt  time.Time
}

// Document is a report with every number worked out: what the PDF and the
// Excel renderers draw. Nothing in here touches the database.
type Document struct {
	Title        string
	Subtitle     string
	Organization string
	Site         string
	Logo         image.Image
	Period       string
	From, To     time.Time
	Zone         string
	GeneratedAt  time.Time
	Language     string
	Landscape    bool
	Blocks       []Block
}

// Block is one section, rendered.
type Block struct {
	Type   string
	Title  string
	Text   string
	Tables []Table
	Chart  *Chart
	Tiles  []TileValue
}

// Table is a grid of cells with a header row.
type Table struct {
	Caption string
	// Text tables (the alarm list) are mostly words: columns of equal
	// width, all aligned left.
	Text    bool
	Columns []string
	Rows    [][]Cell
}

// Cell is a table cell: text, and the number behind it when there is one
// (Excel writes the number, the PDF the text).
type Cell struct {
	Text string
	Num  *float64
	// Decimals for the number format in Excel.
	Decimals int
}

// Chart is a chart's data: one label per point, one series per tag.
type Chart struct {
	Kind    string // line | bar
	Stacked bool
	Labels  []string
	Series  []ChartSeries
	Unit    string
}

// ChartSeries is one line or one set of bars.
type ChartSeries struct {
	Name   string
	Values []*float64
}

// TileValue is a KPI tile, rendered.
type TileValue struct {
	Label    string
	Value    string
	Num      *float64
	Unit     string
	Band     string
	Decimals int
}

func (d *Document) word(it, en string) string {
	if d.Language == "en" {
		return en
	}
	return it
}

// AggregateLabel is the column heading of an aggregate.
func AggregateLabel(agg, lang string) string {
	it := map[string]string{AggAvg: "Media", AggMin: "Min", AggMax: "Max", AggLast: "Ultimo", AggSum: "Somma", AggCount: "Campioni", AggDelta: "Consumo", AggIntegral: "Integrale (·h)"}
	en := map[string]string{AggAvg: "Average", AggMin: "Min", AggMax: "Max", AggLast: "Last", AggSum: "Sum", AggCount: "Samples", AggDelta: "Consumption", AggIntegral: "Integral (·h)"}
	if lang == "en" {
		if s, ok := en[agg]; ok {
			return s
		}
	} else if s, ok := it[agg]; ok {
		return s
	}
	return agg
}

// FormatNumber writes v with the given decimals and the language's
// separators: 1.234,56 in Italian, 1,234.56 in English.
func FormatNumber(v float64, decimals int, lang string) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "—"
	}
	s := strconv.FormatFloat(math.Abs(v), 'f', decimals, 64)
	intPart, frac := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, frac = s[:i], s[i+1:]
	}
	thousands, decimal := ".", ","
	if lang == "en" {
		thousands, decimal = ",", "."
	}
	var b strings.Builder
	if v < 0 && strings.Trim(s, "0.") != "" {
		b.WriteByte('-')
	}
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteString(thousands)
		}
		b.WriteRune(r)
	}
	if frac != "" {
		b.WriteString(decimal)
		b.WriteString(frac)
	}
	return b.String()
}

// chartGroups cuts the period into the chart's points: local hours or local
// days.
func chartGroups(interval string, from, to time.Time, loc *time.Location) ([]Interval, string) {
	if interval == "auto" || interval == "" {
		if to.Sub(from) <= 50*time.Hour {
			interval = "hour"
		} else {
			interval = "day"
		}
	}
	var out []Interval
	lf := from.In(loc)
	if interval == "hour" {
		// Hours are cut in absolute time: the repeated autumn hour is two
		// points, the missing spring hour none.
		start := lf.Truncate(time.Hour)
		if start.Before(from) {
			start = start.Add(time.Hour)
		}
		if start.After(from) {
			out = append(out, Interval{From: from, To: start})
		}
		for t := start; t.Before(to); t = t.Add(time.Hour) {
			e := t.Add(time.Hour)
			if e.After(to) {
				e = to
			}
			out = append(out, Interval{From: t, To: e})
		}
		return out, "hour"
	}
	y, m, d := lf.Date()
	for day := time.Date(y, m, d, 0, 0, 0, 0, loc); day.Before(to); {
		dy, dm, dd := day.Date()
		next := time.Date(dy, dm, dd+1, 0, 0, 0, 0, loc)
		a, b := day, next
		if a.Before(from) {
			a = from
		}
		if b.After(to) {
			b = to
		}
		out = append(out, Interval{From: a, To: b})
		day = next
	}
	return out, "day"
}

// builder holds what every section of one run reads: the tags, the series,
// the bands and the period.
type builder struct {
	doc    *Document
	in     *Input
	loc    *time.Location
	tags   map[int]TagInfo
	series map[int]*Series
	whole  []Interval
	bands  []Interval
}

// Build works out a document from a template over a period.
func Build(ctx context.Context, src DataSource, def *Definition, in *Input) (*Document, error) {
	def.Normalize()
	loc := in.Zone
	if loc == nil {
		loc = time.UTC
	}
	from, to := in.From.In(loc), in.To.In(loc)
	doc := &Document{
		Title:       def.Title,
		Subtitle:    def.Header.Subtitle,
		Site:        in.Site,
		Period:      PeriodLabel(in.PeriodKind, from, to, def.Language),
		From:        from,
		To:          to,
		Zone:        loc.String(),
		GeneratedAt: in.GeneratedAt.In(loc),
		Language:    def.Language,
		Landscape:   def.Orientation == "landscape",
	}
	if def.Header.ShowOrganization {
		doc.Organization = in.Organization
	}
	if def.Header.ShowLogo {
		doc.Logo = in.Logo
	}
	b := &builder{doc: doc, in: in, loc: loc, whole: []Interval{{From: from, To: to}}, bands: in.Calendar.Split(from, to, loc)}
	if err := b.load(ctx, src, def); err != nil {
		return nil, err
	}
	for i := range def.Sections {
		s := &def.Sections[i]
		blk := Block{Type: s.Type, Title: s.Title}
		switch s.Type {
		case SectionText:
			blk.Text = strings.NewReplacer("{{organization}}", in.Organization, "{{site}}", in.Site,
				"{{period}}", doc.Period, "{{title}}", doc.Title).Replace(s.Text)
		case SectionTable:
			blk.Tables = []Table{b.table(s)}
		case SectionChart:
			blk.Chart = b.chart(s)
		case SectionKPI:
			blk.Tiles = b.tiles(s)
		case SectionAlarms:
			limit := 0
			if s.List {
				limit = s.Limit
			}
			ad, err := src.Alarms(ctx, from, to, s.Severities, s.Top, limit)
			if err != nil {
				return nil, err
			}
			blk.Tables = alarmTables(doc, ad, loc)
		case SectionAlarmKPI:
			k, err := src.AlarmKPI(ctx, from, to)
			if err != nil {
				return nil, err
			}
			blk.Tiles, blk.Tables = alarmKPIBlock(doc, k)
		case SectionPV:
			pv, err := src.PVPerformance(ctx, s.PlantID, from, to, loc)
			if err != nil {
				return nil, err
			}
			if blk.Title == "" {
				blk.Title = pv.Plant
			}
			blk.Tiles, blk.Tables = pvBlock(doc, pv)
		}
		doc.Blocks = append(doc.Blocks, blk)
	}
	return doc, nil
}

// load reads the tags and their buckets. Every cut point — period edges,
// band edges, chart points — decides the bucket width.
func (b *builder) load(ctx context.Context, src DataSource, def *Definition) error {
	tagIDs := def.TagIDs()
	tags, err := src.Tags(ctx, tagIDs)
	if err != nil {
		return err
	}
	b.tags = tags
	b.series = map[int]*Series{}
	from, to := b.doc.From, b.doc.To
	cuts := []time.Time{from, to}
	for _, x := range b.bands {
		cuts = append(cuts, x.From, x.To)
	}
	for i := range def.Sections {
		if def.Sections[i].Type == SectionChart {
			g, _ := chartGroups(def.Sections[i].Interval, from, to, b.loc)
			for _, x := range g {
				cuts = append(cuts, x.From)
			}
		}
	}
	known := make([]int, 0, len(tagIDs))
	for _, id := range tagIDs {
		if _, ok := tags[id]; ok {
			known = append(known, id)
		}
	}
	if len(known) == 0 {
		return nil
	}
	b.series, err = src.Series(ctx, known, from, to, Resolution(cuts))
	return err
}

func (b *builder) tagName(id int) string {
	if t, ok := b.tags[id]; ok {
		return t.Alias
	}
	return fmt.Sprintf("tag #%d (%s)", id, b.doc.word("rimosso", "removed"))
}

func (b *builder) tagDecimals(id int, sec *int) int {
	if sec != nil {
		return *sec
	}
	if t, ok := b.tags[id]; ok && t.Decimals >= 0 && t.Decimals <= 6 {
		return t.Decimals
	}
	return 2
}

func (b *builder) value(id int, agg string, iv []Interval, band string, dec int) Cell {
	v, ok := b.series[id].Agg(agg, iv, band)
	if !ok {
		return Cell{Text: "—"}
	}
	if agg == AggCount {
		dec = 0
	}
	return Cell{Text: FormatNumber(v, dec, b.doc.Language), Num: &v, Decimals: dec}
}

func (b *builder) table(s *Section) Table {
	doc := b.doc
	t := Table{Columns: []string{doc.word("Tag", "Tag"), doc.word("Unità", "Unit")}}
	var bandList []Band
	if s.ByBand && b.in.Calendar != nil {
		bandList = b.in.Calendar.Bands
	}
	for _, a := range s.Aggregates {
		t.Columns = append(t.Columns, AggregateLabel(a, doc.Language))
		for _, bd := range bandList {
			t.Columns = append(t.Columns, AggregateLabel(a, doc.Language)+" "+bd.Key)
		}
	}
	for _, id := range s.Tags {
		row := []Cell{{Text: b.tagName(id)}, {Text: b.tags[id].Unit}}
		dec := b.tagDecimals(id, s.Decimals)
		for _, a := range s.Aggregates {
			row = append(row, b.value(id, a, b.whole, "", dec))
			for _, bd := range bandList {
				row = append(row, b.value(id, a, b.bands, bd.Key, dec))
			}
		}
		t.Rows = append(t.Rows, row)
	}
	if len(bandList) > 0 {
		// How long each band lasted: a reader checks a band's figure against
		// its hours.
		hrow := []Cell{{Text: doc.word("Ore nella fascia", "Hours in band")}, {Text: "h"}}
		for range s.Aggregates {
			total := Duration(b.bands, "").Hours()
			hrow = append(hrow, Cell{Text: FormatNumber(total, 0, doc.Language), Num: &total})
			for _, bd := range bandList {
				h := Duration(b.bands, bd.Key).Hours()
				hrow = append(hrow, Cell{Text: FormatNumber(h, 0, doc.Language), Num: &h})
			}
		}
		t.Rows = append(t.Rows, hrow)
	}
	return t
}

func (b *builder) chart(s *Section) *Chart {
	from, to := b.doc.From, b.doc.To
	g, kind := chartGroups(s.Interval, from, to, b.loc)
	ch := &Chart{Kind: s.Chart, Stacked: s.Stacked && s.Chart == "bar"}
	sameDay := from.Format("20060102") == to.Add(-time.Nanosecond).Format("20060102")
	for _, x := range g {
		lt := x.From.In(b.loc)
		switch {
		case kind == "hour" && sameDay:
			ch.Labels = append(ch.Labels, lt.Format("15:04"))
		case kind == "hour":
			ch.Labels = append(ch.Labels, lt.Format("02/01 15h"))
		default:
			ch.Labels = append(ch.Labels, lt.Format("02/01"))
		}
	}
	units := map[string]bool{}
	for _, id := range s.Tags {
		cs := ChartSeries{Name: b.tagName(id)}
		for _, x := range g {
			if v, ok := b.series[id].Agg(s.Aggregate, []Interval{x}, ""); ok {
				cs.Values = append(cs.Values, &v)
			} else {
				cs.Values = append(cs.Values, nil)
			}
		}
		ch.Series = append(ch.Series, cs)
		if u := b.tags[id].Unit; u != "" {
			units[u] = true
		}
	}
	if len(units) == 1 {
		for u := range units {
			ch.Unit = u
		}
	}
	return ch
}

func (b *builder) tiles(s *Section) []TileValue {
	var out []TileValue
	for _, tl := range s.Tiles {
		iv := b.whole
		if tl.Band != "" && b.in.Calendar != nil {
			iv = b.bands
		}
		c := b.value(tl.TagID, tl.Aggregate, iv, tl.Band, b.tagDecimals(tl.TagID, tl.Decimals))
		unit := tl.Unit
		if unit == "" {
			unit = b.tags[tl.TagID].Unit
		}
		label := tl.Label
		if label == "" {
			label = b.tagName(tl.TagID) + " · " + AggregateLabel(tl.Aggregate, b.doc.Language)
		}
		out = append(out, TileValue{Label: label, Value: c.Text, Num: c.Num, Unit: unit, Band: tl.Band, Decimals: c.Decimals})
	}
	return out
}

func alarmTables(doc *Document, ad *AlarmData, loc *time.Location) []Table {
	num := func(n int) Cell {
		f := float64(n)
		return Cell{Text: strconv.Itoa(n), Num: &f}
	}
	sum := Table{Caption: doc.word("Riepilogo", "Summary"), Columns: []string{doc.word("Voce", "Item"), doc.word("Numero", "Count")}}
	sum.Rows = append(sum.Rows, []Cell{{Text: doc.word("Allarmi nel periodo", "Alarms in the period")}, num(ad.Total)})
	for _, sv := range []string{"critical", "warning", "info"} {
		sum.Rows = append(sum.Rows, []Cell{{Text: severityLabel(sv, doc.Language)}, num(ad.BySeverity[sv])})
	}
	sum.Rows = append(sum.Rows,
		[]Cell{{Text: doc.word("Riconosciuti", "Acknowledged")}, num(ad.Acked)},
		[]Cell{{Text: doc.word("Ancora attivi", "Still active")}, num(ad.StillOpen)})
	out := []Table{sum}
	if len(ad.TopTags) > 0 {
		top := Table{Caption: doc.word("Tag con più allarmi", "Tags with most alarms"), Columns: []string{"Tag", doc.word("Allarmi", "Alarms")}}
		for _, t := range ad.TopTags {
			top.Rows = append(top.Rows, []Cell{{Text: t.Alias}, num(t.Count)})
		}
		out = append(out, top)
	}
	if ad.List != nil {
		l := Table{Caption: doc.word("Elenco", "List"), Text: true, Columns: []string{
			doc.word("Inizio", "Start"), doc.word("Fine", "End"), doc.word("Gravità", "Severity"), "Tag", doc.word("Messaggio", "Message"), doc.word("Valore", "Value")}}
		for _, a := range ad.List {
			end := "—"
			if a.Cleared != nil {
				end = a.Cleared.In(loc).Format("02/01 15:04:05")
			}
			val := Cell{Text: "—"}
			if a.Value != nil {
				v := *a.Value
				val = Cell{Text: FormatNumber(v, 2, doc.Language), Num: &v, Decimals: 2}
			}
			l.Rows = append(l.Rows, []Cell{{Text: a.Time.In(loc).Format("02/01 15:04:05")}, {Text: end},
				{Text: severityName(a.Severity, doc.Language)}, {Text: a.Tag}, {Text: a.Message}, val})
		}
		out = append(out, l)
	}
	return out
}

func severityLabel(s, lang string) string {
	it := map[string]string{"critical": "Critici", "warning": "Avvisi", "info": "Informativi"}
	en := map[string]string{"critical": "Critical", "warning": "Warning", "info": "Info"}
	if lang == "en" {
		if v, ok := en[s]; ok {
			return v
		}
		return s
	}
	if v, ok := it[s]; ok {
		return v
	}
	return s
}

// severityName is one alarm's severity (severityLabel is the plural of a
// count).
func severityName(s, lang string) string {
	it := map[string]string{"critical": "Critico", "warning": "Avviso", "info": "Info"}
	if lang == "en" {
		return severityLabel(s, lang)
	}
	if v, ok := it[s]; ok {
		return v
	}
	return s
}

// pvBlock is the pv_performance section: the period's figures as tiles,
// then a row per day.
func pvBlock(doc *Document, r *PVReport) ([]TileValue, []Table) {
	lang := doc.Language
	tile := func(it, en string, v float64, dec int, unit string) TileValue {
		x := v
		return TileValue{Label: doc.word(it, en), Value: FormatNumber(v, dec, lang), Num: &x, Unit: unit, Decimals: dec}
	}
	t := &r.Total
	tiles := []TileValue{
		tile("Energia prodotta", "Energy produced", t.EnergyKWh, 1, "kWh"),
		tile("Irraggiamento", "Irradiation", t.IrradiationKWhM2, 2, "kWh/m²"),
		tile("Produzione specifica", "Specific yield", t.FinalYieldKWhKWp, 2, "kWh/kWp"),
		tile("Performance Ratio", "Performance Ratio", 100*t.PerformanceRatio, 1, "%"),
		tile("Disponibilità", "Availability", t.AvailabilityPct, 1, "%"),
		tile("Energia immessa", "Energy exported", t.ExportKWh, 1, "kWh"),
	}
	num := func(v float64, dec int) Cell {
		x := v
		return Cell{Text: FormatNumber(v, dec, lang), Num: &x}
	}
	tbl := Table{Caption: doc.word("Giorno per giorno", "Day by day"),
		Columns: []string{doc.word("Giorno", "Day"), "kWh", "kWh/m²", "kWh/kWp", "PR %", doc.word("Disponibilità %", "Availability %")}}
	for i := range r.Days {
		d := &r.Days[i]
		tbl.Rows = append(tbl.Rows, []Cell{{Text: d.Day}, num(d.EnergyKWh, 1), num(d.IrradiationKWhM2, 2),
			num(d.FinalYieldKWhKWp, 2), num(100*d.PerformanceRatio, 1), num(d.AvailabilityPct, 1)})
	}
	return tiles, []Table{tbl}
}

// alarmKPIBlock is the alarm_kpi section: the figures as tiles, the bad
// actors and the chattering alarms as tables.
func alarmKPIBlock(doc *Document, k *alarms.KPIReport) ([]TileValue, []Table) {
	lang := doc.Language
	tile := func(it, en string, v float64, dec int, unit string) TileValue {
		x := v
		return TileValue{Label: doc.word(it, en), Value: FormatNumber(v, dec, lang), Num: &x, Unit: unit, Decimals: dec}
	}
	opt := func(it, en string, v *float64, unit string) TileValue {
		if v == nil {
			return TileValue{Label: doc.word(it, en), Value: "—", Unit: unit}
		}
		return tile(it, en, *v/60, 1, unit)
	}
	tiles := []TileValue{
		tile("Allarmi", "Alarms", float64(k.Total), 0, ""),
		tile("Media per 10 min", "Average per 10 min", k.AvgPer10Min, 2, ""),
		tile("Picco in 10 min", "Peak in 10 min", float64(k.MaxPer10Min), 0, ""),
		tile("Tempo in flood", "Time in flood", k.PercentTimeInFlood, 1, "%"),
		tile("Primi 10 sul totale", "Top 10 share", k.TopTenPercent, 1, "%"),
		opt("MTTA", "MTTA", k.MTTAS, "min"),
		opt("MTTR", "MTTR", k.MTTRS, "min"),
		tile("Stantii (>24 h)", "Stale (>24 h)", float64(k.StaleCount), 0, ""),
		tile("Attivi ora", "Standing now", float64(k.StandingCount), 0, ""),
		tile("Accantonati", "Shelved", float64(k.ShelvedCount), 0, ""),
		tile("Fuori servizio", "Out of service", float64(k.OutOfServiceCount), 0, ""),
		tile("Fleeting", "Fleeting", float64(k.FleetingCount), 0, ""),
	}
	num := func(n int) Cell {
		f := float64(n)
		return Cell{Text: strconv.Itoa(n), Num: &f}
	}
	pct := func(v float64) Cell {
		x := v
		return Cell{Text: FormatNumber(v, 1, lang) + " %", Num: &x, Decimals: 1}
	}
	top := Table{Caption: doc.word("Allarmi più frequenti (bad actor)", "Most frequent alarms (bad actors)"),
		Columns: []string{"Tag", doc.word("Messaggio", "Message"), doc.word("Allarmi", "Alarms"), doc.word("Quota", "Share")}}
	for _, p := range k.Top {
		top.Rows = append(top.Rows, []Cell{{Text: p.Tag}, {Text: p.Message}, num(p.Count), pct(p.Percent)})
	}
	chat := Table{Caption: doc.word("Allarmi che oscillano (chattering)", "Chattering alarms"),
		Columns: []string{"Tag", doc.word("Messaggio", "Message"), doc.word("Allarmi", "Alarms"), doc.word("Massimo in un minuto", "Most in a minute")}}
	for _, p := range k.Chattering {
		chat.Rows = append(chat.Rows, []Cell{{Text: p.Tag}, {Text: p.Message}, num(p.Count), num(p.MaxInWindow)})
	}
	out := []Table{top}
	if len(chat.Rows) > 0 {
		out = append(out, chat)
	}
	return tiles, out
}
