package reports

import (
	"math"
	"testing"
	"time"
)

func textRow(ss ...string) []Cell {
	out := make([]Cell, len(ss))
	for i, s := range ss {
		out[i].Text = s
	}
	return out
}

// A table keeps its layout as long as nothing is cut; when a name or a
// header is, the width goes where the words are, while there is any.
func TestFitWidths(t *testing.T) {
	sum := func(ws []float64) (s float64) {
		for _, w := range ws {
			s += w
		}
		return s
	}
	for _, c := range []struct {
		name         string
		widths, need []float64
		want         []float64
	}{
		{"nothing is cut: as it was", []float64{140, 60, 60}, []float64{90, 40, 60}, []float64{140, 60, 60}},
		{"a cut column takes what the first has too much of", []float64{140, 60, 60}, []float64{80, 100, 40}, []float64{120, 100, 40}},
		{"what is not needed goes to the first", []float64{100, 50, 50}, []float64{40, 60, 40}, []float64{100, 60, 40}},
		{"no room for all: as it was", []float64{100, 50, 50}, []float64{120, 60, 60}, []float64{100, 50, 50}},
	} {
		got := fitWidths(c.widths, c.need)
		for i := range c.want {
			if math.Abs(got[i]-c.want[i]) > 0.01 {
				t.Errorf("%s: %v, want %v", c.name, got, c.want)
				break
			}
		}
		if math.Abs(sum(got)-sum(c.widths)) > 0.01 {
			t.Errorf("%s: the table is %v wide, was %v", c.name, sum(got), sum(c.widths))
		}
	}
}

// A column of a wrapping table is at least as wide as its longest word: a
// code like CVE-2026-90001 is never cut in two while others have room.
func TestWholeWords(t *testing.T) {
	for _, c := range []struct {
		name         string
		widths, need []float64
		want         []float64
	}{
		{"every word fits: as it was", []float64{100, 50}, []float64{40, 50}, []float64{100, 50}},
		{"a narrow column takes from the wide ones, by what they can spare", []float64{40, 100, 60}, []float64{60, 40, 40}, []float64{60, 85, 55}},
		{"a word too long for any table breaks, the others do not", []float64{100, 60, 20, 20}, []float64{300, 40, 30, 10}, []float64{93.75, 57.5, 30, 18.75}},
		{"no room for all: as it was", []float64{40, 50, 40}, []float64{60, 70, 60}, []float64{40, 50, 40}},
	} {
		got := wholeWords(c.widths, c.need)
		for i := range c.want {
			if math.Abs(got[i]-c.want[i]) > 0.01 {
				t.Errorf("%s: %v, want %v", c.name, got, c.want)
				break
			}
		}
	}
}

// The columns given to a table hold their numbers and headers whole, at the
// widths they are then written in.
func TestFittedWidthsHoldEveryNumber(t *testing.T) {
	p, err := newPDFWriter(&Document{Language: "it"})
	if err != nil {
		t.Fatal(err)
	}
	tab := &Table{Columns: []string{"Voce", "Unità", "Quantità", "Prezzo", "Importo", "IVA", "%"}, Rows: [][]Cell{
		textRow("Energia elettrica F1", "kWh", "1.234,567", "150,00000", "1.265,43", "22 %", ""),
		textRow("Quota condominiale", "mese", "1", "1.234.567,89", "1.234.567,89", "≤ 10 %", "–"),
	}}
	for _, size := range []float64{7, 9} {
		widths := p.fittedWidths(columnWidths(p.contentWidth(), tab), tab, size)
		p.font(true, size)
		for i, c := range tab.Columns {
			if ls := p.split(c, c, widths[i]-8); len(ls) != 1 {
				t.Errorf("at %v the header %q breaks: %q", size, c, ls)
			}
		}
		p.font(false, size)
		for _, r := range tab.Rows {
			for i := 1; i < len(r); i++ {
				if ls := p.split(r[i].Text, r[i].Text, widths[i]-8); len(ls) != 1 {
					t.Errorf("at %v %q breaks: %q", size, r[i].Text, ls)
				}
			}
		}
	}
}

// A line narrower than a letter ends: the library alone goes round for ever,
// with the server's memory.
func TestALineNarrowerThanALetter(t *testing.T) {
	p, err := newPDFWriter(&Document{Language: "it"})
	if err != nil {
		t.Fatal(err)
	}
	p.font(true, 9)
	done := make(chan []string, 1)
	go func() { done <- p.split("%", "%", 8) }()
	select {
	case ls := <-done:
		if len(ls) != 1 || ls[0] != "%" {
			t.Errorf("%q", ls)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it never ends")
	}
}

// Every line of a paragraph is written in the font it was wrapped in, also
// the lines without the letter that asked for the other font.
func TestALineKeepsItsParagraphsFont(t *testing.T) {
	p, err := newPDFWriter(&Document{Language: "it"})
	if err != nil {
		t.Fatal(err)
	}
	p.font(false, 10)
	whole := "Rischio, il peso della domanda per la distanza dalla maturità piena, un livello su cinque alla volta. Alto se ≥ 3, medio se ≥ 1,5."
	for _, l := range p.split(whole, whole, p.contentWidth()) {
		p.fontFor(whole)
		if got := p.fit(l, p.contentWidth()); got != l {
			t.Errorf("cut: %q", got)
		}
	}
}
