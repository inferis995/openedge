package reports

import "strings"

// cellPadding is what a column needs beside its words: the 4 points left on
// each side, and a rounding.
const cellPadding = 9

// fitWidths gives each column of a table of numbers what its longest cell
// needs, and the rest to the first, which holds the names. Only when
// something would be cut and there is room for all: otherwise the widths
// stay as they are.
func fitWidths(widths, need []float64) []float64 {
	total, wanted, cut := 0.0, 0.0, false
	for i, w := range widths {
		total += w
		wanted += need[i]
		cut = cut || need[i] > w
	}
	if !cut || wanted > total {
		return widths
	}
	out := append([]float64(nil), need...)
	out[0] += total - wanted
	return out
}

// fittedWidths is fitWidths on what the table's cells measure when written
// at size, the header in bold; for a table whose cells wrap, wholeWords on
// their longest words.
func (p *pdfWriter) fittedWidths(widths []float64, t *Table, size float64) []float64 {
	if len(widths) < 2 {
		return widths
	}
	if t.Text {
		if t.Wrap {
			return wholeWords(widths, p.longestWords(t, size))
		}
		return widths
	}
	need := make([]float64, len(widths))
	measure := func(i int, s string) {
		p.fontFor(s)
		if w, err := p.pdf.MeasureTextWidth(s); err == nil && i < len(need) {
			need[i] = max(need[i], w+cellPadding)
		}
	}
	p.font(true, size)
	for i, c := range t.Columns {
		measure(i, c)
	}
	p.font(false, size)
	for _, r := range t.Rows {
		for i := range r {
			measure(i, r[i].Text)
		}
	}
	return fitWidths(widths, need)
}

// wholeWords widens the columns too narrow for their longest word, which
// would be broken in the middle, with the room the others can spare. When it
// is not enough, a word longer than a quarter of the table (a hash, an
// address) is let break, so the others stay whole.
func wholeWords(widths, need []float64) []float64 {
	total := 0.0
	for _, w := range widths {
		total += w
	}
	if out, ok := widened(widths, need); ok {
		return out
	}
	capped := make([]float64, len(need))
	for i, n := range need {
		capped[i] = min(n, total/4)
	}
	if out, ok := widened(widths, capped); ok {
		return out
	}
	return widths
}

// widened gives each column at least what it needs, taking the difference
// from the others by what they can spare; false when they cannot.
func widened(widths, need []float64) ([]float64, bool) {
	missing, spare := 0.0, 0.0
	for i, w := range widths {
		if need[i] > w {
			missing += need[i] - w
		} else {
			spare += w - need[i]
		}
	}
	if missing > spare {
		return nil, false
	}
	if missing == 0 {
		return widths, true
	}
	out := make([]float64, len(widths))
	for i, w := range widths {
		if need[i] > w {
			out[i] = need[i]
		} else {
			out[i] = w - (w-need[i])*missing/spare
		}
	}
	return out, true
}

// longestWords measures, for each column of a table whose cells wrap, the
// width its longest word needs when written at size, the header in bold.
func (p *pdfWriter) longestWords(t *Table, size float64) []float64 {
	need := make([]float64, len(t.Columns))
	measure := func(i int, s string) {
		if i >= len(need) {
			return
		}
		p.fontFor(s)
		for _, f := range strings.Fields(s) {
			if w, err := p.pdf.MeasureTextWidth(f); err == nil {
				need[i] = max(need[i], w+cellPadding)
			}
		}
	}
	p.font(true, size)
	for i, c := range t.Columns {
		measure(i, c)
	}
	p.font(false, size)
	for _, r := range t.Rows {
		for i := range r {
			measure(i, r[i].Text)
		}
	}
	return need
}
