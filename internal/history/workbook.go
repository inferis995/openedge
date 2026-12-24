package history

import (
	"context"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

// maxChartRows is how many rows a chart in a workbook can have before a
// spreadsheet becomes slow with it.
const maxChartRows = 20_000

// xlsxFile writes the rows into the data sheet of a workbook.
type xlsxFile struct {
	f       *excelize.File
	w       *excelize.StreamWriter
	q       *ExportQuery
	columns []column
	row1    int // the next row
	head    int
	time    int
	style   map[int]int // by number of decimals
	cells   []any
}

func (s *Store) workbook(ctx context.Context, w io.Writer, tags []*Tag, q *ExportQuery) (Done, error) {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()
	x := &xlsxFile{f: f, q: q, style: map[int]int{}}
	info, data := q.word("info"), q.word("data")
	if err := f.SetSheetName("Sheet1", info); err != nil {
		return Done{}, err
	}
	for _, name := range []string{q.word("summary"), data, q.word("gaps")} {
		if _, err := f.NewSheet(name); err != nil {
			return Done{}, err
		}
	}
	var err error
	if x.head, err = f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"E7E6E6"}},
		Alignment: &excelize.Alignment{WrapText: true, Vertical: "center"},
	}); err != nil {
		return Done{}, err
	}
	format := "yyyy-mm-dd hh:mm:ss"
	if q.Mode == Raw {
		format += ".000"
	}
	if x.time, err = f.NewStyle(&excelize.Style{CustomNumFmt: &format}); err != nil {
		return Done{}, err
	}
	if x.w, err = f.NewStreamWriter(data); err != nil {
		return Done{}, err
	}
	done, err := s.write(ctx, x, tags, q)
	if err != nil {
		return done, err
	}
	if err := x.end(); err != nil {
		return done, err
	}
	if err := s.summary(ctx, x, tags); err != nil {
		return done, err
	}
	if err := x.info(info, tags, done); err != nil {
		return done, err
	}
	if err := x.chart(data, done); err != nil {
		return done, err
	}
	if i, err := f.GetSheetIndex(data); err == nil {
		f.SetActiveSheet(i)
	}
	return done, f.Write(w)
}

// wall is an instant as a spreadsheet can keep it, without a time zone.
func (x *xlsxFile) wall(ms int64) time.Time {
	t := time.UnixMilli(ms).In(x.q.Loc)
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
}

func (x *xlsxFile) begin(cols []column) error {
	x.columns = cols
	// The panes and the widths come before the first row, or not at all.
	if err := x.w.SetPanes(&excelize.Panes{Freeze: true, XSplit: 1, YSplit: 1, TopLeftCell: "B2", ActivePane: "bottomRight"}); err != nil {
		return err
	}
	if err := x.w.SetColWidth(1, 1, 24); err != nil {
		return err
	}
	if err := x.w.SetColWidth(2, 2, 8); err != nil {
		return err
	}
	if err := x.w.SetColWidth(3, len(cols)+2, 18); err != nil {
		return err
	}
	line := []any{excelize.Cell{StyleID: x.head, Value: x.q.word("time") + " (" + x.q.Loc.String() + ")"},
		excelize.Cell{StyleID: x.head, Value: x.q.word("offset")}}
	for _, c := range cols {
		line = append(line, excelize.Cell{StyleID: x.head, Value: c.title})
	}
	x.row1 = 2
	return x.w.SetRow("A1", line, excelize.RowOpts{Height: 32})
}

// decimals is the style of a number with n of them.
func (x *xlsxFile) decimals(n int) int {
	if n < 0 {
		return 0
	}
	if id, ok := x.style[n]; ok {
		return id
	}
	format := "0"
	if n > 0 {
		format += "." + strings.Repeat("0", min(n, 10))
	}
	id, err := x.f.NewStyle(&excelize.Style{CustomNumFmt: &format})
	if err != nil {
		id = 0
	}
	x.style[n] = id
	return id
}

func (x *xlsxFile) row(r *record) error {
	x.cells = append(x.cells[:0], excelize.Cell{StyleID: x.time, Value: x.wall(r.at)}, time.UnixMilli(r.at).In(x.q.Loc).Format("-07:00"))
	for i, c := range r.cells {
		switch c.kind {
		case 'n':
			x.cells = append(x.cells, excelize.Cell{StyleID: x.decimals(x.columns[i].decimals), Value: c.v})
		case 't':
			x.cells = append(x.cells, c.text)
		case 'b':
			x.cells = append(x.cells, x.q.word("bad"))
		default:
			x.cells = append(x.cells, nil)
		}
	}
	at, err := excelize.CoordinatesToCellName(1, x.row1)
	if err != nil {
		return err
	}
	x.row1++
	return x.w.SetRow(at, x.cells)
}

func (x *xlsxFile) end() error {
	if x.row1 > 2 {
		last, err := excelize.CoordinatesToCellName(len(x.columns)+2, x.row1-1)
		if err != nil {
			return err
		}
		off := false
		if err := x.w.AddTable(&excelize.Table{Range: "A1:" + last, Name: "History", StyleName: "TableStyleLight1", ShowRowStripes: &off}); err != nil {
			return err
		}
	}
	return x.w.Flush()
}

// total is what a tag did over a whole period: its figures, the longest time
// without a reading, and when it had no usable value.
type total struct {
	bucket  Bucket
	silence int64
	gaps    []piece
	texts   []string
}

func (s *Store) totals(ctx context.Context, tags []*Tag, lo, hi int64) ([]total, error) {
	out := make([]total, len(tags))
	return out, Each(ctx, tags, func(ctx context.Context, i int, t *Tag) error {
		c, r := &collector{tag: t}, &out[i]
		var at int64
		w, err := s.walk(ctx, t, []int64{lo, hi}, calculationRows, func(w *walker) {
			at = w.start()
			w.onGroup = c.group
			w.onPiece = func(p piece) {
				if p.t0 > at && len(r.gaps) < 10_000 {
					r.gaps = append(r.gaps, piece{t0: at, t1: p.t0})
				}
				at = p.t1
			}
		})
		if err != nil {
			return err
		}
		upTo := min(hi, w.now)
		if at < upTo {
			r.gaps = append(r.gaps, piece{t0: at, t1: upTo})
		}
		r.bucket, r.silence, r.texts = w.buckets[0], c.silence(w, upTo), w.texts.names
		return nil
	})
}

// totalRow is a tag's line of the summary.
func (x *xlsxFile) totalRow(t *Tag, r *total, functions []Function) []any {
	row := []any{t.Name, t.Path, t.Code, t.DataType, t.Unit}
	for _, f := range functions {
		v := f.Of(&r.bucket)
		switch {
		case t.Text() && !forTexts[f] || math.IsNaN(v):
			row = append(row, nil)
		case t.Text() && (f == First || f == Last):
			row = append(row, t.label(v, r.texts))
		default:
			row = append(row, excelize.Cell{StyleID: x.decimals(f.decimals(t)), Value: v})
		}
	}
	if r.bucket.has && !t.Text() {
		row = append(row, excelize.Cell{StyleID: x.time, Value: x.wall(r.bucket.MinAt)}, excelize.Cell{StyleID: x.time, Value: x.wall(r.bucket.MaxAt)})
	} else {
		row = append(row, nil, nil)
	}
	return append(row, excelize.Cell{StyleID: x.decimals(2), Value: float64(r.silence) / msPerHour})
}

// summary writes what each tag did over the whole period, and when it had no
// usable value.
func (s *Store) summary(ctx context.Context, x *xlsxFile, tags []*Tag) error {
	q := x.q
	sheet, gaps := q.word("summary"), q.word("gaps")
	head := []any{q.word("tag"), q.word("path"), q.word("address"), q.word("type"), q.word("unit")}
	functions := []Function{Count, PercentGood, Average, Min, Max, StdDev, First, Last, Delta, Increase, Integral}
	for _, f := range functions {
		head = append(head, q.word(string(f)))
	}
	head = append(head, q.word("min_at"), q.word("max_at"), q.word("longest"))
	if err := x.table(sheet, 1, head); err != nil {
		return err
	}
	if err := x.table(gaps, 1, []any{q.word("tag"), q.word("path"), q.word("from"), q.word("to"), q.word("duration")}); err != nil {
		return err
	}
	results, err := s.totals(ctx, tags, q.Start.UnixMilli(), q.End.UnixMilli())
	if err != nil {
		return err
	}
	line := 2
	for i, t := range tags {
		r := &results[i]
		if err := x.line(sheet, i+2, x.totalRow(t, r, functions)); err != nil {
			return err
		}
		for _, g := range r.gaps {
			if err := x.line(gaps, line, []any{t.Name, t.Path, excelize.Cell{StyleID: x.time, Value: x.wall(g.t0)},
				excelize.Cell{StyleID: x.time, Value: x.wall(g.t1)}, excelize.Cell{StyleID: x.decimals(2), Value: float64(g.t1-g.t0) / msPerHour}}); err != nil {
				return err
			}
			line++
		}
	}
	for name, widths := range map[string][]float64{sheet: {24, 36, 16, 10, 10, 12, 12, 14, 14, 14, 14, 14, 14, 14, 14, 14, 24, 24, 16}, gaps: {24, 36, 24, 24, 14}} {
		for i, w := range widths {
			c, err := excelize.ColumnNumberToName(i + 1)
			if err != nil {
				return err
			}
			if err := x.f.SetColWidth(name, c, c, w); err != nil {
				return err
			}
		}
		if err := x.f.SetPanes(name, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
			return err
		}
	}
	return nil
}

// table writes a row of headings, line one of cells.
func (x *xlsxFile) table(sheet string, row int, head []any) error {
	for i := range head {
		head[i] = excelize.Cell{StyleID: x.head, Value: head[i]}
	}
	return x.line(sheet, row, head)
}

func (x *xlsxFile) line(sheet string, row int, cells []any) error {
	for i, c := range cells {
		at, err := excelize.CoordinatesToCellName(i+1, row)
		if err != nil {
			return err
		}
		if sc, ok := c.(excelize.Cell); ok {
			if err := x.f.SetCellStyle(sheet, at, at, sc.StyleID); err != nil {
				return err
			}
			c = sc.Value
			if t, ok := c.(time.Time); ok { // SetCellValue would put its own format
				serial, err := excelDate(t)
				if err != nil {
					return err
				}
				c = serial
			}
		}
		if c == nil {
			continue
		}
		if err := x.f.SetCellValue(sheet, at, c); err != nil {
			return err
		}
	}
	return nil
}

// excelDate is the number a spreadsheet keeps for a wall-clock time: days
// since 30 December 1899.
func excelDate(t time.Time) (float64, error) {
	d := t.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC))
	if d < 0 {
		return 0, fmt.Errorf("a date before 1900")
	}
	return float64(d.Milliseconds()) / float64(day.Milliseconds()), nil
}

func (x *xlsxFile) info(sheet string, tags []*Tag, done Done) error {
	q := x.q
	content := q.word("raw")
	if q.Mode == Intervals {
		content = fmt.Sprintf(q.word("every"), q.Interval)
	}
	bold, err := x.f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	if err != nil {
		return err
	}
	at := func(t time.Time) any { return excelize.Cell{StyleID: x.time, Value: x.wall(t.UnixMilli())} }
	b := func(k string) any { return excelize.Cell{StyleID: bold, Value: q.word(k)} }
	rows := [][]any{
		{b("org"), q.Org},
		{b("from"), at(q.Start)},
		{b("to"), at(q.End)},
		{b("zone"), q.Loc.String()},
		{b("content"), content},
		{b("tag"), len(tags)},
		{b("rows"), done.Rows},
		{b("made"), at(time.Now())},
		{b("by"), q.User},
	}
	switch {
	case q.Mode == Intervals:
		rows = append(rows, []any{}, []any{q.word("empty")})
	case q.Layout == "wide":
		rows = append(rows, []any{}, []any{q.word("opening")})
	default:
		rows = append(rows, []any{}, []any{q.word("boundary")})
	}
	for i, r := range rows {
		if err := x.line(sheet, i+1, r); err != nil {
			return err
		}
	}
	if err := x.f.SetColWidth(sheet, "A", "A", 22); err != nil {
		return err
	}
	return x.f.SetColWidth(sheet, "B", "B", 44)
}

// chart adds a line chart of the first few numeric columns, when they are few
// enough to be drawn.
func (x *xlsxFile) chart(data string, done Done) error {
	if x.q.Layout != "wide" || x.q.Mode != Intervals || done.Rows < 2 || done.Rows > maxChartRows {
		return nil
	}
	var series []excelize.ChartSeries
	last := done.Rows + 1
	for i := 0; i < len(x.columns) && len(series) < 12; i += len(x.q.Functions) {
		if !x.columns[i].numeric {
			continue
		}
		c, err := excelize.ColumnNumberToName(i + 3)
		if err != nil {
			return err
		}
		series = append(series, excelize.ChartSeries{
			Name:       fmt.Sprintf("'%s'!$%s$1", data, c),
			Categories: fmt.Sprintf("'%s'!$A$2:$A$%d", data, last),
			Values:     fmt.Sprintf("'%s'!$%s$2:$%s$%d", data, c, c, last),
			Line:       excelize.LineOptions{Width: 1.25},
			Marker:     excelize.ChartMarker{Symbol: "none"},
		})
	}
	if len(series) == 0 {
		return nil
	}
	name := x.q.word("chart")
	if _, err := x.f.NewSheet(name); err != nil {
		return err
	}
	return x.f.AddChart(name, "A1", &excelize.Chart{
		Type: excelize.Scatter, Series: series,
		Dimension:    excelize.ChartDimension{Width: 1200, Height: 560},
		Legend:       excelize.ChartLegend{Position: "bottom"},
		XAxis:        excelize.ChartAxis{NumFmt: excelize.ChartNumFmt{CustomNumFmt: "yyyy-mm-dd hh:mm"}, MajorGridLines: true},
		YAxis:        excelize.ChartAxis{MajorGridLines: true},
		ShowBlanksAs: "gap",
	})
}
