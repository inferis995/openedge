package reports

import (
	"fmt"
	"strings"

	"github.com/xuri/excelize/v2"
)

// RenderXLSX writes the document as an Excel workbook: the report on the
// first sheet with real numbers in the cells (so the reader can sum and
// filter), and each chart as a native Excel chart over its data, which is on
// a sheet of its own.
func RenderXLSX(doc *Document) ([]byte, error) {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()
	main := "Report"
	if err := f.SetSheetName("Sheet1", main); err != nil {
		return nil, err
	}
	x := &xlsxWriter{f: f, doc: doc, sheet: main, row: 1, styles: map[string]int{}}
	if err := x.write(); err != nil {
		return nil, err
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type xlsxWriter struct {
	f      *excelize.File
	doc    *Document
	sheet  string
	row    int
	charts int
	styles map[string]int
}

func (x *xlsxWriter) style(key string, s *excelize.Style) int {
	if id, ok := x.styles[key]; ok {
		return id
	}
	id, err := x.f.NewStyle(s)
	if err != nil {
		return 0
	}
	x.styles[key] = id
	return id
}

func (x *xlsxWriter) numStyle(decimals int) int {
	format := "#,##0"
	if decimals > 0 {
		format += "." + strings.Repeat("0", decimals)
	}
	return x.style("num"+format, &excelize.Style{CustomNumFmt: &format})
}

func cellName(col, row int) string {
	n, _ := excelize.CoordinatesToCellName(col, row)
	return n
}

func (x *xlsxWriter) set(col int, v interface{}, style int) {
	c := cellName(col, x.row)
	_ = x.f.SetCellValue(x.sheet, c, v)
	if style != 0 {
		_ = x.f.SetCellStyle(x.sheet, c, c, style)
	}
}

func (x *xlsxWriter) write() error {
	x.header()
	section := x.style("section", &excelize.Style{Font: &excelize.Font{Bold: true, Size: 12, Color: "1F2937"},
		Border: []excelize.Border{{Type: "bottom", Color: "D4D4D8", Style: 1}}})
	for i := range x.doc.Blocks {
		b := &x.doc.Blocks[i]
		if b.Title != "" {
			x.set(1, b.Title, section)
			x.row++
		}
		switch b.Type {
		case SectionText:
			wrap := x.style("wrap", &excelize.Style{Alignment: &excelize.Alignment{WrapText: true, Vertical: "top"}})
			x.set(1, b.Text, wrap)
			_ = x.f.MergeCell(x.sheet, cellName(1, x.row), cellName(8, x.row))
			lines := strings.Count(b.Text, "\n") + 1 + len(b.Text)/120
			_ = x.f.SetRowHeight(x.sheet, x.row, float64(15*lines))
			x.row += 2
		case SectionKPI:
			x.tiles(b.Tiles)
		case SectionAlarmKPI:
			x.tiles(b.Tiles)
			for j := range b.Tables {
				x.table(&b.Tables[j])
			}
		case SectionTable, SectionAlarms:
			for j := range b.Tables {
				x.table(&b.Tables[j])
			}
		case SectionChart:
			if b.Chart != nil {
				if err := x.chart(b.Title, b.Chart); err != nil {
					return err
				}
			}
		default:
			// A section of a vertical pack: tiles, tables, chart, note.
			if len(b.Tiles) > 0 {
				x.tiles(b.Tiles)
			}
			for j := range b.Tables {
				x.table(&b.Tables[j])
			}
			if b.Chart != nil && len(b.Chart.Labels) > 0 {
				if err := x.chart(b.Title, b.Chart); err != nil {
					return err
				}
			}
			if b.Text != "" {
				wrap := x.style("wrap", &excelize.Style{Alignment: &excelize.Alignment{WrapText: true, Vertical: "top"}})
				x.set(1, b.Text, wrap)
				_ = x.f.MergeCell(x.sheet, cellName(1, x.row), cellName(8, x.row))
				x.row += 2
			}
		}
	}
	return nil
}

func (x *xlsxWriter) header() {
	title := x.style("title", &excelize.Style{Font: &excelize.Font{Bold: true, Size: 16}})
	bold := x.style("bold", &excelize.Style{Font: &excelize.Font{Bold: true}})
	mutedS := x.style("muted", &excelize.Style{Font: &excelize.Font{Color: "71717A"}})
	_ = x.f.SetColWidth(x.sheet, "A", "A", 34)
	_ = x.f.SetColWidth(x.sheet, "B", "Z", 14)
	x.set(1, x.doc.Title, title)
	x.row++
	if x.doc.Organization != "" || x.doc.Site != "" {
		x.set(1, strings.Trim(x.doc.Organization+" · "+x.doc.Site, " ·"), mutedS)
		x.row++
	}
	if x.doc.Subtitle != "" {
		x.set(1, x.doc.Subtitle, mutedS)
		x.row++
	}
	for _, kv := range [][2]string{
		{x.doc.word("Periodo", "Period"), x.doc.Period},
		{x.doc.word("Dal", "From"), x.doc.From.Format("2006-01-02 15:04")},
		{x.doc.word("Al", "To"), x.doc.To.Format("2006-01-02 15:04")},
		{x.doc.word("Fuso orario", "Time zone"), x.doc.Zone},
		{x.doc.word("Generato il", "Generated"), x.doc.GeneratedAt.Format("2006-01-02 15:04")},
	} {
		x.set(1, kv[0], bold)
		x.set(2, kv[1], 0)
		x.row++
	}
	x.row++
}

func (x *xlsxWriter) tiles(tiles []TileValue) {
	bold := x.style("bold", &excelize.Style{Font: &excelize.Font{Bold: true}})
	mutedS := x.style("muted", &excelize.Style{Font: &excelize.Font{Color: "71717A"}})
	for i := range tiles {
		t := &tiles[i]
		label := t.Label
		if t.Band != "" {
			label += " (" + t.Band + ")"
		}
		x.set(1, label, bold)
		if t.Num != nil {
			x.set(2, *t.Num, x.numStyle(t.Decimals))
		} else {
			x.set(2, t.Value, 0)
		}
		x.set(3, t.Unit, mutedS)
		x.row++
	}
	x.row++
}

func (x *xlsxWriter) table(t *Table) {
	mutedS := x.style("muted", &excelize.Style{Font: &excelize.Font{Color: "71717A"}})
	head := x.style("head", &excelize.Style{Font: &excelize.Font{Bold: true, Color: "52525B"},
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"F4F4F5"}}})
	if t.Caption != "" {
		x.set(1, t.Caption, mutedS)
		x.row++
	}
	for i, c := range t.Columns {
		x.set(i+1, c, head)
	}
	x.row++
	for _, r := range t.Rows {
		for i, c := range r {
			if c.Num != nil {
				x.set(i+1, *c.Num, x.numStyle(c.Decimals))
			} else {
				x.set(i+1, c.Text, 0)
			}
		}
		x.row++
	}
	x.row++
}

func (x *xlsxWriter) chart(title string, c *Chart) error {
	x.charts++
	data := fmt.Sprintf("%s %d", x.doc.word("Grafico", "Chart"), x.charts)
	if _, err := x.f.NewSheet(data); err != nil {
		return err
	}
	_ = x.f.SetColWidth(data, "A", "A", 16)
	_ = x.f.SetCellValue(data, "A1", x.doc.word("Periodo", "Period"))
	for si, s := range c.Series {
		_ = x.f.SetCellValue(data, cellName(si+2, 1), s.Name)
	}
	for i, l := range c.Labels {
		_ = x.f.SetCellValue(data, cellName(1, i+2), l)
		for si, s := range c.Series {
			if i < len(s.Values) && s.Values[i] != nil {
				_ = x.f.SetCellValue(data, cellName(si+2, i+2), *s.Values[i])
			}
		}
	}
	if len(c.Labels) == 0 || len(c.Series) == 0 {
		return nil
	}
	ref := func(col, r1, r2 int) string {
		return fmt.Sprintf("'%s'!$%s$%d:$%s$%d", data, colName(col), r1, colName(col), r2)
	}
	n := len(c.Labels) + 1
	ch := &excelize.Chart{
		Type:         excelize.Line,
		Dimension:    excelize.ChartDimension{Width: 720, Height: 300},
		Legend:       excelize.ChartLegend{Position: "bottom"},
		ShowBlanksAs: "gap",
	}
	if title != "" {
		ch.Title = excelize.ChartTitle{Paragraph: []excelize.RichTextRun{{Text: title}}}
	}
	if c.Kind == "bar" {
		ch.Type = excelize.Col
		if c.Stacked {
			ch.Type = excelize.ColStacked
		}
	}
	for si := range c.Series {
		ch.Series = append(ch.Series, excelize.ChartSeries{
			Name:       fmt.Sprintf("'%s'!$%s$1", data, colName(si+2)),
			Categories: ref(1, 2, n),
			Values:     ref(si+2, 2, n),
		})
	}
	if err := x.f.AddChart(x.sheet, cellName(1, x.row), ch); err != nil {
		return fmt.Errorf("excel chart: %w", err)
	}
	x.row += 17
	return nil
}

func colName(i int) string {
	n, _ := excelize.ColumnNumberToName(i)
	return n
}
