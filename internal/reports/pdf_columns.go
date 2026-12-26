package reports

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
// at size, the header in bold.
func (p *pdfWriter) fittedWidths(widths []float64, t *Table, size float64) []float64 {
	if t.Text || len(widths) < 2 {
		return widths
	}
	need := make([]float64, len(widths))
	measure := func(i int, s string) {
		if i < len(need) {
			need[i] = max(need[i], p.width(s)+2*p.pad+1)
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

// wholeWords gives the columns of a table of wrapped texts the room their
// longest word needs, taken from the ones that have some to spare: a line ends
// between words, never inside a code. It reports whether there was enough.
func (p *pdfWriter) wholeWords(widths []float64, t *Table, size float64) bool {
	if !t.Text || !t.Wrap {
		return true
	}
	need := make([]float64, len(widths))
	total := 0.0
	for _, w := range widths {
		total += w
	}
	measure := func(i int, w float64) {
		if i < len(need) { // a word that would take a quarter of the page is cut anyway
			need[i] = max(need[i], min(w+2*p.pad+1, max(widths[i], total/4)))
		}
	}
	p.font(true, size)
	for i, c := range t.Columns {
		measure(i, p.longestWord(c))
	}
	p.font(false, size)
	for _, r := range t.Rows {
		for i := range r {
			if r[i].Num != nil {
				measure(i, p.width(r[i].Text))
			} else {
				measure(i, p.longestWord(r[i].Text))
			}
		}
	}
	lack, spare := 0.0, 0.0
	for i, w := range widths {
		lack += max(0, need[i]-w)
		spare += max(0, w-need[i])
	}
	if lack == 0 || spare < lack {
		return lack == 0
	}
	for i, w := range widths {
		if w < need[i] {
			widths[i] = need[i]
		} else {
			widths[i] -= (w - need[i]) * lack / spare
		}
	}
	return true
}
