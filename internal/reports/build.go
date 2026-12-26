package reports

import (
	"context"
	"fmt"
	"image"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/history"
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
	// Figures are, for each tag, those of each stretch of time. counters are
	// the tags whose consumption is asked for.
	Figures(ctx context.Context, ids []int, stretches []Stretch, counters map[int]bool) (map[int][]Figures, error)
	Alarms(ctx context.Context, from, to time.Time, severities []string, top, limit int) (*AlarmData, error)
	// AlarmKPI is the alarm system's performance over the period.
	AlarmKPI(ctx context.Context, from, to time.Time) (*alarms.KPIReport, error)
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
	// HidePeriod: a report about a record (an assessment, an 8D) rather
	// than a period shows only when it was generated.
	HidePeriod bool
	Blocks     []Block
}

// Block is one section, rendered.
type Block struct {
	Type   string
	Title  string
	Text   string
	Tables []Table
	Chart  *Chart
	Tiles  []TileValue
	// Diagram: boxes and lines a registered section draws (diagram.go).
	Diagram *Diagram
}

// Table is a grid of cells with a header row.
type Table struct {
	Caption string
	// Text tables (the alarm list) are mostly words: columns of equal
	// width, all aligned left.
	Text bool
	// Wrap: a text table whose cells wrap over several lines (at most
	// six) instead of being cut — a question, a remediation.
	Wrap    bool
	Columns []string
	Rows    [][]Cell
	// Notes go under the table: what a reader has to know of its figures.
	Notes []string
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
	Kind    string // line | bar | radar (one axis per label, one polygon per series)
	Stacked bool
	Labels  []string
	Series  []ChartSeries
	Unit    string
	// Max fixes the top of a radar's scale (0: the largest value).
	Max float64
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
	// Note is a short remark under the value.
	Note string
}

func (d *Document) word(it, en string) string {
	if d.Language == "en" {
		return en
	}
	return it
}

// generated is when the document was made, by the clock its period is told in.
func (d *Document) generated(layout string) string {
	t := d.GeneratedAt
	if loc, err := time.LoadLocation(d.Zone); err == nil && d.Zone != "" {
		t = t.In(loc)
	}
	return t.Format(layout)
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

// unitOf is the unit of an aggregate of a tag: a count has none, an integral
// is in the tag's unit times hours. The two are called as the historian's.
func unitOf(agg, unit string) string { return history.Function(agg).Unit(unit) }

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

// chartGroups cuts the period into the chart's points: hours or days of the
// local clock. The repeated autumn hour is two points, the missing spring hour
// none, and in a zone half an hour off the others the hours are still the ones
// on the wall.
func chartGroups(interval string, from, to time.Time, loc *time.Location) ([]Interval, string) {
	if interval == "auto" || interval == "" {
		interval = "day"
		if to.Sub(from) <= 50*time.Hour {
			interval = "hour"
		}
	}
	width := 24 * time.Hour
	if interval == "hour" {
		width = time.Hour
	}
	bounds, err := history.Every(width).Bounds(from, to, loc)
	if err != nil {
		return nil, interval
	}
	out := make([]Interval, len(bounds)-1)
	for i := range out {
		out[i] = Interval{From: time.UnixMilli(bounds[i]).In(loc), To: time.UnixMilli(bounds[i+1]).In(loc)}
	}
	return out, interval
}

// builder holds what every section of one run reads: the tags and their
// figures over the stretches of time the sections ask for.
type builder struct {
	doc       *Document
	in        *Input
	loc       *time.Location
	tags      map[int]TagInfo
	bands     []Interval
	stretches []Stretch
	at        map[string]int // where each stretch is: whole, a band's, the first of a chart's points
	figures   map[int][]Figures
}

const whole = "whole"

func bandKey(band string) string {
	if band == "" {
		return whole
	}
	return "band " + band
}

// stretch adds stretches of time under a name, once.
func (b *builder) stretch(name string, s ...Stretch) {
	if _, ok := b.at[name]; !ok {
		b.at[name] = len(b.stretches)
		b.stretches = append(b.stretches, s...)
	}
}

// plan lists the stretches of time the sections ask for.
func (b *builder) plan(def *Definition) {
	b.at = map[string]int{}
	from, to := b.doc.From, b.doc.To
	b.stretch(whole, Stretch{{From: from, To: to}})
	if b.in.Calendar != nil {
		by := map[string]Stretch{}
		for _, x := range b.bands {
			by[x.Band] = append(by[x.Band], x)
		}
		for _, k := range b.in.Calendar.BandKeys() {
			b.stretch(bandKey(k), by[k])
		}
	}
	for i := range def.Sections {
		if def.Sections[i].Type != SectionChart {
			continue
		}
		g, kind := chartGroups(def.Sections[i].Interval, from, to, b.loc)
		points := make([]Stretch, len(g))
		for k := range g {
			points[k] = Stretch{g[k]}
		}
		b.stretch(kind, points...)
	}
}

// consumptions are the tags whose consumption the sections ask for.
func consumptions(def *Definition) map[int]bool {
	out := map[int]bool{}
	for i := range def.Sections {
		s := &def.Sections[i]
		asked := s.Type == SectionChart && s.Aggregate == AggDelta || s.Type == SectionTable && slices.Contains(s.Aggregates, AggDelta)
		for _, id := range s.Tags {
			out[id] = out[id] || asked
		}
		for k := range s.Tiles {
			out[s.Tiles[k].TagID] = out[s.Tiles[k].TagID] || s.Tiles[k].Aggregate == AggDelta
		}
	}
	return out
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
		HidePeriod:  def.Header.HidePeriod,
	}
	if def.Header.ShowOrganization {
		doc.Organization = in.Organization
	}
	if def.Header.ShowLogo {
		doc.Logo = in.Logo
	}
	b := &builder{doc: doc, in: in, loc: loc, bands: in.Calendar.Split(from, to, loc)}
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
		default:
			x, ok, err := renderExtra(ctx, src, def, in, s, from, to, loc)
			if err != nil {
				return nil, err
			}
			if ok {
				blk = x
			}
		}
		doc.Blocks = append(doc.Blocks, blk)
	}
	return doc, nil
}

// load reads the tags and their figures, all in one go.
func (b *builder) load(ctx context.Context, src DataSource, def *Definition) error {
	tagIDs := def.TagIDs()
	tags, err := src.Tags(ctx, tagIDs)
	if err != nil {
		return err
	}
	b.tags = tags
	b.plan(def)
	known := make([]int, 0, len(tagIDs))
	for _, id := range tagIDs {
		if _, ok := tags[id]; ok {
			known = append(known, id)
		}
	}
	if len(known) == 0 {
		return nil
	}
	b.figures, err = src.Figures(ctx, known, b.stretches, consumptions(def))
	return err
}

// figure is what a tag did in the i-th of the stretches with this name.
func (b *builder) figure(id int, name string, i int) *Figures {
	k, ok := b.at[name]
	fs := b.figures[id]
	if !ok || k+i >= len(fs) {
		u := unknown()
		return &u
	}
	return &fs[k+i]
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

func (b *builder) value(id int, agg, band string, dec int) Cell {
	v, ok := b.figure(id, bandKey(band), 0).Of(agg)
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
			row = append(row, b.value(id, a, "", dec))
			for _, bd := range bandList {
				row = append(row, b.value(id, a, bd.Key, dec))
			}
		}
		t.Rows = append(t.Rows, row)
	}
	b.coverage(&t, s)
	if len(bandList) > 0 {
		// How long each band lasted: a reader checks a band's figure against
		// its hours.
		hrow := []Cell{{Text: doc.word("Ore nella fascia", "Hours in band")}, {Text: "h"}}
		for range s.Aggregates {
			hrow = append(hrow, hoursCell(Duration(b.bands, ""), doc.Language))
			for _, bd := range bandList {
				hrow = append(hrow, hoursCell(Duration(b.bands, bd.Key), doc.Language))
			}
		}
		t.Rows = append(t.Rows, hrow)
	}
	return t
}

func hoursCell(d time.Duration, lang string) Cell {
	h, dec := d.Hours(), 0
	if d%time.Hour != 0 {
		dec = 2
	}
	return Cell{Text: FormatNumber(h, dec, lang), Num: &h, Decimals: dec}
}

// sectionCoverage is the least covered of the aggregates shown of a tag.
func (f *Figures) sectionCoverage(aggs []string) float64 {
	c := 1.0
	for _, a := range aggs {
		c = min(c, f.Coverage(a))
	}
	return c
}

// coverage adds to a table of tags, when some of the period is not known, how
// much of it is, and under it what a reader has to know of the figures.
func (b *builder) coverage(t *Table, s *Section) {
	lang := b.doc.Language
	column, complete := make([]Cell, len(s.Tags)), true
	for i, id := range s.Tags {
		if _, ok := b.tags[id]; !ok {
			column[i] = Cell{Text: "—"}
			continue
		}
		f := b.figure(id, whole, 0)
		c := f.sectionCoverage(s.Aggregates)
		p := math.Floor(c*1000+1e-6) / 10
		column[i] = Cell{Text: FormatCoverage(c, lang), Num: &p, Decimals: 1}
		complete = complete && p >= 100
		if Partial(c) {
			t.Notes = append(t.Notes, CoverageNote(b.tagName(id), c, lang))
		}
		if slices.Contains(s.Aggregates, AggDelta) {
			if n := DropNotes(b.tagName(id), f.Drops, b.tagDecimals(id, s.Decimals), b.loc, lang); n != "" {
				t.Notes = append(t.Notes, n)
			}
		}
	}
	if complete {
		return
	}
	t.Columns = append(t.Columns, b.doc.word("Dati %", "Data %"))
	for i := range column {
		t.Rows[i] = append(t.Rows[i], column[i])
	}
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
		for k := range g {
			if v, ok := b.figure(id, kind, k).Of(s.Aggregate); ok {
				cs.Values = append(cs.Values, &v)
			} else {
				cs.Values = append(cs.Values, nil)
			}
		}
		ch.Series = append(ch.Series, cs)
		if u := unitOf(s.Aggregate, b.tags[id].Unit); u != "" {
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
		c := b.value(tl.TagID, tl.Aggregate, tl.Band, b.tagDecimals(tl.TagID, tl.Decimals))
		unit := tl.Unit
		if unit == "" {
			unit = unitOf(tl.Aggregate, b.tags[tl.TagID].Unit)
		}
		label := tl.Label
		if label == "" {
			label = b.tagName(tl.TagID) + " · " + AggregateLabel(tl.Aggregate, b.doc.Language)
		}
		v := TileValue{Label: label, Value: c.Text, Num: c.Num, Unit: unit, Band: tl.Band, Decimals: c.Decimals}
		if cov := b.figure(tl.TagID, bandKey(tl.Band), 0).Coverage(tl.Aggregate); c.Num != nil && Partial(cov) {
			v.Note = PartialText(cov, b.doc.Language)
		}
		out = append(out, v)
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
