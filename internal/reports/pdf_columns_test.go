package reports

import (
	"math"
	"testing"
	"time"
)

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
