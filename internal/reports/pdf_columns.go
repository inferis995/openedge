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
	const padding = 5 // the 2 points left on each side, and a rounding
	need := make([]float64, len(widths))
	measure := func(i int, s string) {
		if w, err := p.pdf.MeasureTextWidth(s); err == nil && i < len(need) {
			need[i] = max(need[i], w+padding)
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
