package reports

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/signintech/gopdf"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"

	"github.com/ralph/industrial-edge-middleware/internal/brand"
)

// The PDF is drawn with signintech/gopdf (MIT, pure Go, no CGO and no
// headless browser in the container), in the letters of the web interface:
// Sofia Sans (OFL, internal/brand), with figures of one width. It has every Latin
// accent but no Greek and few mathematical signs: a text with one of those is
// written whole in the Go fonts, which ship inside golang.org/x/image. The
// charts are vector drawings made of lines and rectangles: they scale when
// printed and add almost nothing to the file.

// sofia tells which letters the font has.
var sofia = func() *sfnt.Font {
	f, err := sfnt.Parse(brand.SofiaSansRegular)
	if err != nil {
		panic("reports: embedded font: " + err.Error())
	}
	return f
}()

const (
	pdfMargin   = 40.0
	pdfFooter   = 24.0
	fontRegular = "sofia"
	fontBold    = "sofia-semibold"
	fontOther   = "go" // and "go-bold": the letters Sofia Sans does not have
)

// The series of a chart: the six colors of the web interface in their order,
// told apart also by who does not see red or green, then the same six lighter.
var palette = [][3]uint8{
	{0, 116, 185}, {213, 113, 19}, {0, 166, 146}, {100, 57, 157}, {131, 90, 0}, {175, 70, 135},
	{122, 180, 219}, {234, 178, 130}, {120, 206, 195}, {173, 149, 203}, {190, 167, 120}, {213, 157, 192},
}

type pdfWriter struct {
	pdf  *gopdf.GoPdf
	doc  *Document
	w, h float64 // page size
	y    float64
	bold bool // the weight and size asked for last (font)
	size float64
	pad  float64 // what the cells of the table being written leave on each side

	// wrote, when set, is told every line of text.
	wrote func(string)
}

// RenderPDF draws the document as a PDF.
func RenderPDF(doc *Document) ([]byte, error) { return renderPDF(doc, nil) }

// newPDFWriter opens the document on its first, empty page.
func newPDFWriter(doc *Document) (*pdfWriter, error) {
	pdf := &gopdf.GoPdf{}
	size := *gopdf.PageSizeA4
	if doc.Landscape {
		size = gopdf.Rect{W: size.H, H: size.W}
	}
	pdf.Start(gopdf.Config{PageSize: size})
	pdf.SetInfo(gopdf.PdfInfo{Title: doc.Title, Author: doc.Organization, Creator: "OpenEdge", Producer: "OpenEdge", CreationDate: doc.GeneratedAt})
	for _, f := range []struct {
		name string
		ttf  []byte
	}{{fontRegular, brand.SofiaSansRegular}, {fontBold, brand.SofiaSansSemiBold}, {fontOther, goregular.TTF}, {fontOther + "-bold", gobold.TTF}} {
		if err := pdf.AddTTFFontData(f.name, f.ttf); err != nil {
			return nil, fmt.Errorf("pdf font: %w", err)
		}
	}
	p := &pdfWriter{pdf: pdf, doc: doc, w: size.W, h: size.H}
	pdf.AddPage()
	p.y = pdfMargin
	return p, nil
}

func renderPDF(doc *Document, wrote func(string)) ([]byte, error) {
	p, err := newPDFWriter(doc)
	if err != nil {
		return nil, err
	}
	p.wrote = wrote
	if err := p.header(); err != nil {
		return nil, err
	}
	for i := range doc.Blocks {
		if err := p.block(&doc.Blocks[i]); err != nil {
			return nil, err
		}
	}
	p.footers()
	var buf bytes.Buffer
	if _, err := p.pdf.WriteTo(&buf); err != nil {
		return nil, fmt.Errorf("pdf: %w", err)
	}
	return buf.Bytes(), nil
}

func (p *pdfWriter) font(bold bool, size float64) {
	p.bold, p.size = bold, size
	p.fontFor("")
}

// fontFor selects the font that has every letter of s, at the weight and size
// asked for last. Sofia Sans is drawn small on its body: it takes a tenth more.
func (p *pdfWriter) fontFor(s string) {
	name, size := fontRegular, p.size*1.1
	if p.bold {
		name = fontBold
	}
	if !hasLetters(s) {
		name, size = fontOther, p.size
		if p.bold {
			name += "-bold"
		}
	}
	_ = p.pdf.SetFont(name, "", size)
}

func hasLetters(s string) bool {
	var buf sfnt.Buffer
	for _, r := range s {
		if r < 0x7f { // the font has all of ASCII
			continue
		}
		if i, err := sofia.GlyphIndex(&buf, r); err != nil || i == 0 {
			return false
		}
	}
	return true
}

// split wraps s, a paragraph of whole, to a width, in the font whole is
// written in: its lines are then drawn with textOf.
func (p *pdfWriter) split(s, whole string, width float64) []string {
	p.fontFor(whole)
	if width < 2*p.size { // the library never ends on a letter wider than the line
		for _, r := range s {
			if w, err := p.pdf.MeasureTextWidth(string(r)); err == nil && w > width {
				return []string{s}
			}
		}
	}
	lines, err := p.pdf.SplitTextWithWordWrap(s, width)
	if err != nil || len(lines) == 0 {
		return []string{s}
	}
	return lines
}

func (p *pdfWriter) color(c [3]uint8) { p.pdf.SetTextColor(c[0], c[1], c[2]) }

var (
	ink   = [3]uint8{27, 35, 40}
	muted = [3]uint8{84, 94, 100}
	rule  = [3]uint8{206, 212, 211}
	faint = [3]uint8{232, 235, 234} // between the rows of a table
	band  = [3]uint8{241, 243, 242} // behind the names of the columns
)

func (p *pdfWriter) contentWidth() float64 { return p.w - 2*pdfMargin }

// ensure starts a new page when h points do not fit on this one.
func (p *pdfWriter) ensure(h float64) {
	if p.y+h > p.h-pdfMargin-pdfFooter {
		p.pdf.AddPage()
		p.y = pdfMargin
	}
}

// text writes one line at (x, y), cut with an ellipsis to fit width.
func (p *pdfWriter) text(x, y, width float64, s string, align int) {
	p.textOf(x, y, width, s, s, align)
}

// textOf is text for a line of a longer one: every line of a paragraph is in
// the font the whole of it asks for, the one it was wrapped in.
func (p *pdfWriter) textOf(x, y, width float64, s, whole string, align int) {
	p.fontFor(whole)
	s = p.fit(s, width)
	if p.wrote != nil {
		p.wrote(s)
	}
	p.pdf.SetXY(x, y)
	_ = p.pdf.CellWithOption(&gopdf.Rect{W: width, H: 12}, s, gopdf.CellOption{Align: align | gopdf.Top})
}

// squeeze writes one line in the given font, in smaller type when it is wider
// than its place, and cut only when even that is not enough.
func (p *pdfWriter) squeeze(x, y, width float64, s string, bold bool, size float64, align int) {
	small := p.shrink(s, width, bold, size)
	p.text(x, y+(size-small)*0.8, width, s, align)
	p.font(bold, size)
}

// number is squeeze for a number, which is never cut: half of a number is a
// wrong number, not a short one. One that has no room at all is written as a
// spreadsheet does.
func (p *pdfWriter) number(x, y, width float64, s string, bold bool, size float64, align int) {
	p.shrink(s, width, bold, size)
	if p.width(s) > width {
		s = "####"
	}
	p.squeeze(x, y, width, s, bold, size, align)
}

// smallest is the smallest type a number is written in.
const smallest = 4.0

// shrink sets the largest type, from size down, in which s fits the width.
func (p *pdfWriter) shrink(s string, width float64, bold bool, size float64) float64 {
	p.font(bold, size)
	w := p.width(s)
	if w <= width || w == 0 {
		return size
	}
	size = math.Max(smallest, math.Floor(size*width/w*4)/4)
	p.font(bold, size)
	return size
}

// width is how wide a text is in the font in use.
func (p *pdfWriter) width(s string) float64 {
	p.fontFor(s)
	w, err := p.pdf.MeasureTextWidth(s)
	if err != nil {
		return 0
	}
	return w
}

func (p *pdfWriter) fit(s string, width float64) string {
	if width <= 0 {
		return ""
	}
	if w, err := p.pdf.MeasureTextWidth(s); err == nil && w <= width {
		return s
	}
	r := []rune(s)
	for len(r) > 0 {
		r = r[:len(r)-1]
		cand := string(r) + "…"
		if w, err := p.pdf.MeasureTextWidth(cand); err == nil && w <= width {
			return cand
		}
	}
	return ""
}

func (p *pdfWriter) header() error {
	top := p.y
	logoW := 0.0
	if p.doc.Logo != nil {
		b := p.doc.Logo.Bounds()
		if b.Dx() > 0 && b.Dy() > 0 {
			h := 44.0
			w := h * float64(b.Dx()) / float64(b.Dy())
			if w > 140 {
				w = 140
				h = w * float64(b.Dy()) / float64(b.Dx())
			}
			if err := p.pdf.ImageFrom(p.doc.Logo, p.w-pdfMargin-w, top, &gopdf.Rect{W: w, H: h}); err == nil {
				logoW = w + 12
			}
		}
	}
	width := p.contentWidth() - logoW
	p.font(true, 19)
	p.color(ink)
	p.text(pdfMargin, top, width, p.doc.Title, gopdf.Left)
	p.y = top + 24
	p.font(false, 10)
	p.color(muted)
	var line []string
	if p.doc.Organization != "" {
		line = append(line, p.doc.Organization)
	}
	if p.doc.Site != "" {
		line = append(line, p.doc.Site)
	}
	if len(line) > 0 {
		p.text(pdfMargin, p.y, width, strings.Join(line, ", "), gopdf.Left)
		p.y += 14
	}
	if p.doc.Subtitle != "" {
		p.text(pdfMargin, p.y, width, p.doc.Subtitle, gopdf.Left)
		p.y += 14
	}
	if p.doc.HidePeriod {
		p.font(false, 8)
		p.color(muted)
		p.text(pdfMargin, p.y, width, fmt.Sprintf("%s %s (%s)", p.doc.word("Generato il", "Generated"),
			p.doc.generated("02/01/2006 15:04"), p.doc.Zone), gopdf.Left)
		p.y += 14
	} else {
		p.font(true, 11)
		p.color(ink)
		p.text(pdfMargin, p.y, width, p.doc.word("Periodo: ", "Period: ")+p.doc.Period, gopdf.Left)
		p.y += 15
		p.font(false, 8)
		p.color(muted)
		p.text(pdfMargin, p.y, width, fmt.Sprintf("%s %s – %s (%s), %s %s",
			p.doc.word("Dal", "From"), p.doc.From.Format("02/01/2006 15:04"), p.doc.To.Format("02/01/2006 15:04"), p.doc.Zone,
			p.doc.word("generato il", "generated"), p.doc.generated("02/01/2006 15:04")), gopdf.Left)
		p.y += 14
	}
	if p.y < top+50 {
		p.y = top + 50
	}
	p.pdf.SetStrokeColor(rule[0], rule[1], rule[2])
	p.pdf.SetLineWidth(1)
	p.pdf.Line(pdfMargin, p.y, p.w-pdfMargin, p.y)
	p.y += 12
	return nil
}

func (p *pdfWriter) sectionTitle(title string) {
	if title == "" {
		return
	}
	p.ensure(40)
	p.y += 6
	p.font(true, 12)
	p.color(ink)
	p.text(pdfMargin, p.y, p.contentWidth(), title, gopdf.Left)
	p.y += 18
}

func (p *pdfWriter) block(b *Block) error {
	switch b.Type {
	case SectionText:
		p.sectionTitle(b.Title)
		p.paragraphs(b.Text)
	case SectionTable, SectionAlarms:
		p.sectionTitle(b.Title)
		for i := range b.Tables {
			p.table(&b.Tables[i])
		}
	case SectionChart:
		p.ensure(250) // keep the title with its chart
		p.sectionTitle(b.Title)
		if b.Chart != nil {
			p.chart(b.Chart)
		}
	case SectionKPI:
		p.ensure(90)
		p.sectionTitle(b.Title)
		p.tiles(b.Tiles)
	case SectionAlarmKPI:
		p.ensure(90)
		p.sectionTitle(b.Title)
		p.tiles(b.Tiles)
		for i := range b.Tables {
			p.table(&b.Tables[i])
		}
	default:
		// A section a pack registered (sections.go): whatever it filled in,
		// text, tiles, tables and a chart, in that order.
		p.ensure(90)
		p.sectionTitle(b.Title)
		if b.Text != "" {
			p.paragraphs(b.Text)
		}
		if len(b.Tiles) > 0 {
			p.tiles(b.Tiles)
		}
		p.diagram(b.Diagram)
		for i := range b.Tables {
			p.table(&b.Tables[i])
		}
		if b.Chart != nil {
			p.ensure(230)
			p.chart(b.Chart)
		}
	}
	return nil
}

// paragraphs writes text, wrapped, a paragraph per line.
func (p *pdfWriter) paragraphs(text string) {
	p.font(false, 10)
	p.color(ink)
	for _, para := range strings.Split(text, "\n") {
		for _, l := range p.split(para, para, p.contentWidth()) {
			p.ensure(14)
			p.textOf(pdfMargin, p.y, p.contentWidth(), l, para, gopdf.Left)
			p.y += 13
		}
	}
	p.y += 6
}

// columnWidths shares the width among the columns: the first one holds
// names and gets what the numbers leave; in a text table (the alarm list)
// each column gets a share by the length of what it holds, so a message is
// not cut to make room for a short date.
func columnWidths(cw float64, t *Table) []float64 {
	n := len(t.Columns)
	widths := make([]float64, n)
	if t.Text {
		weights := make([]float64, n)
		minW := make([]float64, n)
		total, fixed := 0.0, 0.0
		for i, c := range t.Columns {
			w := len([]rune(c))
			word := 0
			for _, r := range t.Rows {
				if i < len(r) {
					w = max(w, len([]rune(r[i].Text)))
					if t.Wrap {
						for _, f := range strings.Fields(r[i].Text) {
							word = max(word, len([]rune(f)))
						}
					}
				}
			}
			weights[i] = float64(min(max(w, 6), 60))
			if t.Wrap {
				// A wrapped column first gets room for its longest word
				// (about 5 points a character), then a share of the rest.
				minW[i] = float64(min(max(word, 3), 22))*5.2 + 6
				weights[i] = float64(max(w-word, 0))
				fixed += minW[i]
			}
			total += weights[i]
		}
		if t.Wrap && fixed < cw {
			for i := range widths {
				share := 0.0
				if total > 0 {
					share = (cw - fixed) * weights[i] / total
				}
				widths[i] = minW[i] + share
			}
			return widths
		}
		for i := range widths {
			widths[i] = cw * weights[i] / total
		}
		return widths
	}
	if n == 1 {
		widths[0] = cw
		return widths
	}
	first := math.Min(math.Max(cw*0.28, cw-float64(n-1)*62), cw*0.45)
	for i := range widths {
		widths[i] = (cw - first) / float64(n-1)
	}
	widths[0] = first
	return widths
}

// widen gives the columns of numbers the room their longest number needs, and
// the others what their texts need, up to twice their share: a text that wraps
// its longest word. It is taken from the names in the first one, down to a
// fifth of the table; false when that is not enough. The font is the one the
// rows are written in.
func (p *pdfWriter) widen(widths []float64, t *Table, numeric []bool) (enough bool) {
	if len(widths) < 2 || t.Text {
		return true
	}
	cw := p.contentWidth()
	rest := cw - widths[0]
	need, total := p.needs(widths, t, numeric, p.width)
	if total > rest { // with the headings on more lines
		need, total = p.needs(widths, t, numeric, p.longestWord)
	}
	if total > rest {
		rest = math.Min(total, cw*0.8)
	}
	enough = total <= rest
	widths[0] = cw - rest
	// Numbers can be written smaller, words cannot: they give way last.
	words := 0.0
	for i := 1; i < len(widths); i++ {
		if !numeric[i] {
			words += need[i]
		}
	}
	if words > rest/2 {
		words = 0
	}
	// What each needs and an equal part of what is left, or less than it needs
	// in proportion.
	spare := (rest - total) / float64(len(widths)-1)
	for i := 1; i < len(widths); i++ {
		switch {
		case enough:
			widths[i] = need[i] + spare
		case words > 0 && !numeric[i]:
			widths[i] = need[i]
		default:
			widths[i] = need[i] * (rest - words) / (total - words)
		}
	}
	return enough
}

// needs is the room each column but the first one needs, given how wide a
// heading is.
func (p *pdfWriter) needs(widths []float64, t *Table, numeric []bool, heading func(string) float64) (need []float64, total float64) {
	need = make([]float64, len(widths))
	for i := 1; i < len(widths); i++ {
		// A heading is bold, a tenth wider.
		need[i] = math.Max(24, math.Min(heading(t.Columns[i])*1.1+2*p.pad+1, 72))
		for _, r := range t.Rows {
			if i >= len(r) {
				continue
			}
			w := p.width(r[i].Text)
			if !numeric[i] {
				if t.Wrap {
					w = p.longestWord(r[i].Text)
				}
				w = math.Min(w, 2*widths[i]-2*p.pad-1)
			}
			need[i] = math.Max(need[i], w+2*p.pad+1)
		}
		total += need[i]
	}
	return need, total
}

func (p *pdfWriter) longestWord(s string) float64 {
	most := 0.0
	for _, w := range strings.Fields(s) {
		most = math.Max(most, p.width(w))
	}
	return most
}

// numericColumns says which columns hold numbers (aligned right).
func numericColumns(t *Table) []bool {
	numeric := make([]bool, len(t.Columns))
	if t.Text {
		return numeric
	}
	for _, r := range t.Rows {
		for i, c := range r {
			if i < len(numeric) && c.Num != nil {
				numeric[i] = true
			}
		}
	}
	return numeric
}

// heading writes the names of the columns, on more lines when they are wider
// than their column: the last line of each stands on the table.
func (p *pdfWriter) heading(columns []string, widths []float64, numeric []bool, size float64) {
	p.font(true, size)
	lineH := size + 2
	lines, n := make([][]string, len(columns)), 1
	for i, c := range columns {
		lines[i] = p.wrap(c, widths[i]-2*p.pad)
		n = max(n, len(lines[i]))
	}
	h := float64(n-1)*lineH + size + 6
	p.pdf.SetFillColor(band[0], band[1], band[2])
	p.pdf.RectFromUpperLeftWithStyle(pdfMargin, p.y-1, p.contentWidth(), h, "F")
	p.color(ink)
	x := pdfMargin
	for i := range lines {
		align := gopdf.Left
		if numeric[i] {
			align = gopdf.Right
		}
		for j, l := range lines[i] {
			p.squeeze(x+p.pad, p.y+2+float64(n-len(lines[i])+j)*lineH, widths[i]-2*p.pad, l, true, size, align)
		}
		x += widths[i]
	}
	p.y += h
}

// wrap cuts a text between its words, never inside one.
func (p *pdfWriter) wrap(s string, width float64) []string {
	var out []string
	line := ""
	for _, w := range strings.Fields(s) {
		if line != "" && p.width(line+" "+w) > width {
			out, line = append(out, line), w
			continue
		}
		line = strings.TrimSpace(line + " " + w)
	}
	return append(out, line)
}

func (p *pdfWriter) row(cells []Cell, widths []float64, numeric []bool, size float64) {
	p.font(false, size)
	x := pdfMargin
	for i, c := range cells {
		if i >= len(widths) {
			break
		}
		align := gopdf.Left
		if numeric[i] {
			align = gopdf.Right
		}
		if c.Num != nil {
			p.number(x+p.pad, p.y+2, widths[i]-2*p.pad, c.Text, false, size, align)
		} else {
			p.text(x+p.pad, p.y+2, widths[i]-2*p.pad, c.Text, align)
		}
		x += widths[i]
	}
	p.y += size + 6
}

func (p *pdfWriter) table(t *Table) {
	if len(t.Columns) == 0 {
		return
	}
	if t.Wrap {
		p.ensure(72) // the caption, the header and a first row together
	}
	if t.Caption != "" {
		p.ensure(36)
		p.font(true, 9)
		p.color(ink)
		p.text(pdfMargin, p.y, p.contentWidth(), t.Caption, gopdf.Left)
		p.y += 13
	}
	cw := p.contentWidth()
	size := 9.0
	if len(t.Columns) > 8 {
		size = 7
	}
	numeric := numericColumns(t)
	var widths []float64
	for _, p.pad = range []float64{4, 2} { // less air rather than a word cut
		widths = p.fittedWidths(columnWidths(cw, t), t, size)
		p.font(false, size)
		if p.widen(widths, t, numeric) && p.wholeWords(widths, t, size) {
			break
		}
	}
	rowH := size + 6
	drawHeader := func() {
		p.heading(t.Columns, widths, numeric, size)
		p.pdf.SetLineWidth(0.8)
		p.pdf.SetStrokeColor(rule[0], rule[1], rule[2])
		p.pdf.Line(pdfMargin, p.y-1, pdfMargin+cw, p.y-1)
		p.pdf.SetLineWidth(0.5)
	}
	p.ensure(rowH * 3)
	drawHeader()
	for _, r := range t.Rows {
		if p.y+rowH > p.h-pdfMargin-pdfFooter {
			p.pdf.AddPage()
			p.y = pdfMargin
			drawHeader()
		}
		p.color(ink)
		if t.Wrap {
			p.wrappedRow(r, widths, numeric, size, drawHeader)
			p.pdf.SetStrokeColor(faint[0], faint[1], faint[2])
			p.pdf.Line(pdfMargin, p.y-1, pdfMargin+cw, p.y-1)
			continue
		}
		p.row(r, widths, numeric, size)
		p.pdf.SetStrokeColor(faint[0], faint[1], faint[2])
		p.pdf.Line(pdfMargin, p.y-1, pdfMargin+cw, p.y-1)
	}
	if len(t.Notes) > 0 {
		p.y += 3
		p.notes(t.Notes)
	}
	p.y += 10
}

// notes writes the remarks under a table, wrapped.
func (p *pdfWriter) notes(notes []string) {
	p.font(false, 8)
	p.color(muted)
	for _, n := range notes {
		for _, l := range p.split(n, n, p.contentWidth()-4) {
			p.ensure(11)
			p.textOf(pdfMargin+4, p.y, p.contentWidth()-4, l, n, gopdf.Left)
			p.y += 10
		}
	}
}

// wrappedRow writes a row whose cells wrap, at most six lines each; the
// row moves to a new page whole.
func (p *pdfWriter) wrappedRow(cells []Cell, widths []float64, numeric []bool, size float64, header func()) {
	p.font(false, size)
	lineH := size + 3
	lines := make([][]string, len(cells))
	n := 1
	for i, c := range cells {
		if i >= len(widths) {
			break
		}
		if c.Num != nil { // on one line, in smaller type if need be
			lines[i] = []string{c.Text}
			continue
		}
		var ls []string
		for _, para := range strings.Split(c.Text, "\n") {
			ls = append(ls, p.split(para, c.Text, math.Max(widths[i]-2*p.pad, 8))...)
		}
		if len(ls) > 6 {
			ls = append(ls[:5], ls[5]+"…")
		}
		lines[i] = ls
		n = max(n, len(ls))
	}
	h := float64(n)*lineH + 4
	if p.y+h > p.h-pdfMargin-pdfFooter {
		p.pdf.AddPage()
		p.y = pdfMargin
		header()
		p.color(ink)
	}
	p.font(false, size)
	x := pdfMargin
	for i := range lines {
		if cells[i].Num != nil && i < len(widths) {
			align := gopdf.Left
			if numeric[i] {
				align = gopdf.Right
			}
			p.number(x+p.pad, p.y+2, widths[i]-2*p.pad, cells[i].Text, false, size, align)
			x += widths[i]
			continue
		}
		for j, l := range lines[i] {
			p.textOf(x+p.pad, p.y+2+float64(j)*lineH, widths[i]-2*p.pad, l, cells[i].Text, gopdf.Left)
		}
		x += widths[i]
	}
	p.y += h
}

// radar draws one axis per label from the center, rings for the scale and
// a polygon per series: the security levels achieved against the target
// per foundational requirement, the compliance per domain.
func (p *pdfWriter) radar(c *Chart) {
	size := 220.0
	p.ensure(size + 40 + float64((len(c.Series)+3)/4)*12)
	hi := c.Max
	if hi <= 0 {
		for _, s := range c.Series {
			for _, v := range s.Values {
				if v != nil {
					hi = math.Max(hi, *v)
				}
			}
		}
	}
	if hi <= 0 {
		hi = 1
	}
	rings := 4
	if hi <= 5 && hi == math.Floor(hi) {
		rings = int(hi)
	}
	n := len(c.Labels)
	cx, cy, r := p.w/2, p.y+size/2+6, size/2-18
	pt := func(i int, rho float64) (float64, float64) {
		a := -math.Pi/2 + 2*math.Pi*float64(i)/float64(n)
		return cx + rho*math.Cos(a), cy + rho*math.Sin(a)
	}
	p.pdf.SetLineWidth(0.5)
	p.font(false, 7)
	p.color(muted)
	for k := 1; k <= rings; k++ {
		rho := r * float64(k) / float64(rings)
		p.pdf.SetStrokeColor(rule[0], rule[1], rule[2])
		for i := 0; i < n; i++ {
			x1, y1 := pt(i, rho)
			x2, y2 := pt((i+1)%n, rho)
			p.pdf.Line(x1, y1, x2, y2)
		}
		p.text(cx+2, cy-rho-9, 40, FormatNumber(hi*float64(k)/float64(rings), 0, p.doc.Language), gopdf.Left)
	}
	for i, l := range c.Labels {
		x, y := pt(i, r)
		p.pdf.SetStrokeColor(rule[0], rule[1], rule[2])
		p.pdf.Line(cx, cy, x, y)
		lx, ly := pt(i, r+12)
		align := gopdf.Center
		w := 90.0
		switch {
		case lx > cx+4:
			align = gopdf.Left
		case lx < cx-4:
			align = gopdf.Right
			lx -= w
		default:
			lx -= w / 2
		}
		p.font(false, 8)
		p.color(ink)
		p.text(lx, ly-5, w, l, align)
	}
	p.pdf.SetLineWidth(1.6)
	for si, s := range c.Series {
		col := palette[si%len(palette)]
		p.pdf.SetStrokeColor(col[0], col[1], col[2])
		p.pdf.SetFillColor(col[0], col[1], col[2])
		val := func(i int) float64 {
			if i < len(s.Values) && s.Values[i] != nil {
				return math.Max(0, math.Min(*s.Values[i], hi))
			}
			return 0
		}
		for i := 0; i < n; i++ {
			x1, y1 := pt(i, r*val(i)/hi)
			x2, y2 := pt((i+1)%n, r*val((i+1)%n)/hi)
			p.pdf.Line(x1, y1, x2, y2)
			p.pdf.RectFromUpperLeftWithStyle(x1-1.6, y1-1.6, 3.2, 3.2, "F")
		}
	}
	p.y = cy + r + 26
	p.legend(c)
}

// tiles writes the figures of a section as strips of gauges, divided by thin
// lines: the look they have on the screen.
func (p *pdfWriter) tiles(tiles []TileValue) {
	if len(tiles) == 0 {
		return
	}
	cols := 4
	if p.doc.Landscape {
		cols = 5
	}
	cols = min(cols, len(tiles))
	tw := p.contentWidth() / float64(cols)
	p.pdf.SetLineWidth(0.8)
	for from := 0; from < len(tiles); from += cols {
		line := tiles[from:min(from+cols, len(tiles))]
		th := 46.0
		if slices.ContainsFunc(line, func(t TileValue) bool { return t.Note != "" }) {
			th = 56
		}
		p.ensure(th + 4)
		p.pdf.SetStrokeColor(rule[0], rule[1], rule[2])
		if from == 0 || p.y == pdfMargin {
			p.pdf.Line(pdfMargin, p.y, pdfMargin+p.contentWidth(), p.y)
		}
		p.pdf.Line(pdfMargin, p.y+th, pdfMargin+p.contentWidth(), p.y+th)
		for i := range line {
			t := &line[i]
			x := pdfMargin + float64(i)*tw
			pad := 0.0
			if i > 0 {
				pad = 10
				p.pdf.Line(x, p.y+8, x, p.y+th-8)
			}
			label := t.Label
			if t.Band != "" {
				label += " (" + t.Band + ")"
			}
			p.font(false, 8)
			p.color(muted)
			p.text(x+pad, p.y+7, tw-pad-8, label, gopdf.Left)
			p.color(ink)
			v := t.Value
			if t.Unit != "" && t.Num != nil {
				v += " " + t.Unit
			}
			if t.Num != nil {
				p.number(x+pad, p.y+20, tw-pad-8, v, true, 16, gopdf.Left)
			} else {
				p.font(true, 16)
				p.text(x+pad, p.y+20, tw-pad-8, v, gopdf.Left)
			}
			if t.Note != "" {
				p.color(muted)
				p.squeeze(x+pad, p.y+41, tw-pad-8, t.Note, false, 7, gopdf.Left)
			}
		}
		p.y += th
	}
	p.y += 14
}

// chartRange is the span of the values (a stacked bar adds them up); ok is
// false when there is none.
func chartRange(c *Chart) (lo, hi float64, ok bool) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for i := range c.Labels {
		pos, neg := 0.0, 0.0
		for _, s := range c.Series {
			if i >= len(s.Values) || s.Values[i] == nil {
				continue
			}
			v := *s.Values[i]
			switch {
			case c.Stacked && v >= 0:
				pos += v
			case c.Stacked:
				neg += v
			default:
				lo, hi = math.Min(lo, v), math.Max(hi, v)
			}
		}
		if c.Stacked {
			lo, hi = math.Min(lo, neg), math.Max(hi, pos)
		}
	}
	if math.IsInf(lo, 0) {
		return 0, 0, false
	}
	if c.Kind == "bar" {
		lo, hi = math.Min(lo, 0), math.Max(hi, 0)
	}
	return lo, hi, true
}

// plot is a chart's drawing area and value scale.
type plot struct {
	left, right, top, bottom float64
	lo, hi, step             float64
	slot                     float64 // width of one point
}

func (pl *plot) y(v float64) float64 {
	return pl.bottom - (v-pl.lo)/(pl.hi-pl.lo)*(pl.bottom-pl.top)
}

func (p *pdfWriter) chart(c *Chart) {
	if c.Kind == "radar" && len(c.Labels) >= 3 {
		p.radar(c)
		return
	}
	height := 190.0
	p.ensure(height + 30 + float64((len(c.Series)+3)/4)*12)
	minV, maxV, ok := chartRange(c)
	if !ok {
		p.font(false, 9)
		p.color(muted)
		p.text(pdfMargin, p.y, p.contentWidth(), p.doc.word("Nessun dato nel periodo.", "No data in the period."), gopdf.Left)
		p.y += 20
		return
	}
	pl := &plot{left: pdfMargin + 46, right: p.w - pdfMargin, top: p.y + 14}
	pl.bottom = pl.top + height - 26
	pl.lo, pl.hi, pl.step = niceScale(minV, maxV, 5)
	pl.slot = (pl.right - pl.left) / float64(max(len(c.Labels), 1))
	p.axes(c, pl)
	if c.Kind == "bar" {
		p.bars(c, pl)
	} else {
		p.lines(c, pl)
	}
	p.pdf.SetLineWidth(0.8)
	p.pdf.SetStrokeColor(muted[0], muted[1], muted[2])
	p.pdf.Line(pl.left, pl.bottom, pl.right, pl.bottom)
	p.y = pl.bottom + 20
	p.legend(c)
}

// axes draws the grid, the value labels, the unit and at most a dozen point
// labels.
func (p *pdfWriter) axes(c *Chart, pl *plot) {
	p.pdf.SetLineWidth(0.5)
	p.font(false, 7)
	p.color(muted)
	dec := 0
	if pl.step < 1 {
		dec = int(math.Ceil(-math.Log10(pl.step)))
	}
	for v := pl.lo; v <= pl.hi+pl.step/2; v += pl.step {
		y := pl.y(v)
		p.pdf.SetStrokeColor(rule[0], rule[1], rule[2])
		p.pdf.Line(pl.left, y, pl.right, y)
		p.number(pdfMargin, y-4, 42, FormatNumber(v, dec, p.doc.Language), false, 7, gopdf.Right)
	}
	if c.Unit != "" {
		p.text(pdfMargin, pl.top-14, 60, c.Unit, gopdf.Left)
	}
	every := max(int(math.Ceil(float64(len(c.Labels))/12)), 1)
	for i, l := range c.Labels {
		if i%every == 0 {
			p.text(pl.left+pl.slot*float64(i), pl.bottom+4, pl.slot*float64(every), l, gopdf.Left)
		}
	}
}

func (p *pdfWriter) bars(c *Chart, pl *plot) {
	groupW := pl.slot * 0.8
	barW := groupW / float64(len(c.Series))
	if c.Stacked {
		barW = groupW
	}
	for i := range c.Labels {
		pos, neg := 0.0, 0.0
		for si, s := range c.Series {
			if i >= len(s.Values) || s.Values[i] == nil {
				continue
			}
			v := *s.Values[i]
			col := palette[si%len(palette)]
			p.pdf.SetFillColor(col[0], col[1], col[2])
			x := pl.left + pl.slot*float64(i) + pl.slot*0.1
			var y0, y1 float64
			switch {
			case c.Stacked && v >= 0:
				y0, y1 = pl.y(pos), pl.y(pos+v)
				pos += v
			case c.Stacked:
				y0, y1 = pl.y(neg), pl.y(neg+v)
				neg += v
			default:
				x += barW * float64(si)
				y0, y1 = pl.y(0), pl.y(v)
			}
			if y1 > y0 {
				y0, y1 = y1, y0
			}
			y1 = math.Min(y1, y0-0.3) // a zero is a hairline, not nothing
			p.pdf.RectFromUpperLeftWithStyle(x, y1, math.Max(barW-0.6, 0.4), y0-y1, "F")
		}
	}
}

func (p *pdfWriter) lines(c *Chart, pl *plot) {
	p.pdf.SetLineWidth(1.2)
	for si, s := range c.Series {
		col := palette[si%len(palette)]
		p.pdf.SetStrokeColor(col[0], col[1], col[2])
		p.pdf.SetFillColor(col[0], col[1], col[2])
		var px, py float64
		have := false
		for i := 0; i < len(c.Labels) && i < len(s.Values); i++ {
			if s.Values[i] == nil {
				have = false // a gap in the data is a gap in the line
				continue
			}
			x := pl.left + pl.slot*float64(i) + pl.slot/2
			y := pl.y(*s.Values[i])
			isolated := i+1 >= len(s.Values) || s.Values[i+1] == nil
			switch {
			case have:
				p.pdf.Line(px, py, x, y)
			case isolated:
				// A reading alone between gaps is a dot.
				p.pdf.RectFromUpperLeftWithStyle(x-1.2, y-1.2, 2.4, 2.4, "F")
			}
			px, py, have = x, y, true
		}
	}
}

func (p *pdfWriter) legend(c *Chart) {
	p.font(false, 8)
	colW := p.contentWidth() / 4
	for si, s := range c.Series {
		if si%4 == 0 && si > 0 {
			p.y += 12
		}
		x := pdfMargin + colW*float64(si%4)
		col := palette[si%len(palette)]
		p.pdf.SetFillColor(col[0], col[1], col[2])
		p.pdf.RectFromUpperLeftWithStyle(x, p.y+2, 8, 8, "F")
		p.color(ink)
		p.text(x+12, p.y, colW-14, s.Name, gopdf.Left)
	}
	p.y += 22
}

// niceScale picks axis bounds and a round step (1, 2, 2.5 or 5 × 10ⁿ) that
// contain [lo, hi] in about n steps.
func niceScale(lo, hi float64, n int) (float64, float64, float64) {
	if hi == lo {
		if hi == 0 {
			return 0, 1, 0.2
		}
		d := math.Abs(hi) * 0.1
		lo, hi = lo-d, hi+d
	}
	raw := (hi - lo) / float64(n)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step := mag
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if m*mag >= raw {
			step = m * mag
			break
		}
	}
	return math.Floor(lo/step) * step, math.Ceil(hi/step) * step, step
}

// footers writes "page n of N" on every page once the page count is known.
func (p *pdfWriter) footers() {
	total := p.pdf.GetNumberOfPages()
	for i := 1; i <= total; i++ {
		if err := p.pdf.SetPage(i); err != nil {
			continue
		}
		p.font(false, 7)
		p.color(muted)
		y := p.h - pdfMargin + 6
		left := "OpenEdge, " + p.doc.Title
		if p.doc.Organization != "" {
			left += ", " + p.doc.Organization
		}
		p.text(pdfMargin, y, p.contentWidth()*0.7, left, gopdf.Left)
		p.text(pdfMargin, y, p.contentWidth(), fmt.Sprintf(p.doc.word("Pagina %d di %d", "Page %d of %d"), i, total), gopdf.Right)
	}
}
