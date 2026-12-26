package reports

import (
	"math"
	"testing"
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
