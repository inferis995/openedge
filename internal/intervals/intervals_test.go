package intervals

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 3, 2, 6, 0, 0, 0, time.UTC)

func at(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }

func sp(a, b int) Span { return Span{From: at(a), To: at(b)} }

func TestUnionAndTotal(t *testing.T) {
	for _, c := range []struct {
		name  string
		spans []Span
		total time.Duration
		parts int
	}{
		{"disjoint", []Span{sp(0, 10), sp(20, 30)}, 20 * time.Minute, 2},
		{"overlapping", []Span{sp(0, 30), sp(20, 50)}, 50 * time.Minute, 1},
		{"adjacent", []Span{sp(0, 30), sp(30, 60)}, 60 * time.Minute, 1},
		{"contained", []Span{sp(0, 60), sp(10, 20)}, 60 * time.Minute, 1},
		{"identical", []Span{sp(5, 15), sp(5, 15)}, 10 * time.Minute, 1},
		{"unordered chain", []Span{sp(40, 50), sp(0, 10), sp(5, 45)}, 50 * time.Minute, 1},
		{"empty and reversed dropped", []Span{sp(10, 10), sp(30, 20), sp(0, 5)}, 5 * time.Minute, 1},
	} {
		if got := Total(c.spans); got != c.total {
			t.Errorf("%s: total %v, want %v", c.name, got, c.total)
		}
		if got := len(Union(c.spans)); got != c.parts {
			t.Errorf("%s: %d parts, want %d", c.name, got, c.parts)
		}
	}
}

// The planned production time of a 8-hour shift: a 60-minute maintenance
// window with a 30-minute planned stop inside it, a planned stop that
// overlaps the window's end, one adjacent to it, and time outside the shift
// that overlaps the last stop.
func TestRemainingCountsOverlapsOnce(t *testing.T) {
	from, to := at(0), at(480)
	maint := sp(60, 120)
	inside := sp(70, 100)    // contained: adds nothing
	overlap := sp(110, 140)  // adds 20 (120–140)
	adjacent := sp(140, 150) // adds 10
	offShift := sp(450, 600) // after the shift: 30 in the window
	lastStop := sp(440, 460) // overlaps offShift: adds 10 (440–450)
	spans := []Span{maint, inside, overlap, adjacent, offShift, lastStop}
	want := 480*time.Minute - (60+20+10+30+10)*time.Minute
	if got := Remaining(from, to, spans); got != want {
		t.Fatalf("remaining %v, want %v", got, want)
	}
	// The sum would have taken out 60+30+30+10+30+20 = 180 minutes.
	var sum time.Duration
	for _, s := range Clip(spans, from, to) {
		sum += s.Duration()
	}
	if sum != 180*time.Minute || want != 350*time.Minute {
		t.Fatalf("sum %v", sum)
	}
}

func TestComplementAndClip(t *testing.T) {
	shifts := []Span{sp(-60, 120), sp(240, 300)}
	got := Complement(shifts, at(0), at(360))
	if len(got) != 2 || got[0] != sp(120, 240) || got[1] != sp(300, 360) {
		t.Fatalf("complement %v", got)
	}
	if c := Complement(nil, at(0), at(10)); len(c) != 1 || c[0] != sp(0, 10) {
		t.Fatalf("complement of nothing %v", c)
	}
	if c := Complement([]Span{sp(-5, 20)}, at(0), at(10)); len(c) != 0 {
		t.Fatalf("complement of everything %v", c)
	}
	if r := Remaining(at(10), at(0), nil); r != 0 {
		t.Fatalf("reversed window %v", r)
	}
	if o := Overlap(sp(100, 200), []Span{sp(50, 120), sp(110, 130), sp(190, 260)}); o != 40*time.Minute {
		t.Fatalf("overlap %v", o)
	}
}
