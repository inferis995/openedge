package labor

import (
	"math"
	"testing"
	"time"
)

func TestAllocate(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }
	// Machine A 8:00–10:00, machine B 9:00–11:00, machine C 9:30–9:45.
	spans := []Span{{1, at(0), at(120)}, {2, at(60), at(180)}, {3, at(90), at(105)}}
	full := Allocate(spans, RuleFull)
	if full[1] != 7200 || full[2] != 7200 || full[3] != 900 {
		t.Errorf("full: %v", full)
	}
	split := Allocate(spans, RuleSplit)
	// A: 60 alone + 30/2 + 15/3 + 15/2 = 60+15+5+7.5 = 87.5 min
	// B: 30/2 + 15/3 + 15/2 + 60 alone = 15+5+7.5+60 = 87.5 min
	// C: 15/3 = 5 min
	want := map[int64]float64{1: 87.5 * 60, 2: 87.5 * 60, 3: 5 * 60}
	var sum float64
	for id, w := range want {
		if math.Abs(split[id]-w) > 1e-6 {
			t.Errorf("split %d: %v, want %v", id, split[id], w)
		}
		sum += split[id]
	}
	if math.Abs(sum-180*60) > 1e-6 {
		t.Errorf("split hands out the clock time once: %v", sum)
	}
	// Back to back: nothing shared.
	bb := Allocate([]Span{{1, at(0), at(60)}, {2, at(60), at(120)}}, RuleSplit)
	if bb[1] != 3600 || bb[2] != 3600 {
		t.Errorf("back to back: %v", bb)
	}
	// An empty or reversed span gets nothing.
	z := Allocate([]Span{{1, at(10), at(10)}, {2, at(20), at(10)}}, RuleSplit)
	if z[1] != 0 || z[2] != 0 {
		t.Errorf("empty spans: %v", z)
	}
}

func TestEfficiencyAndStandard(t *testing.T) {
	if s := StandardS(600, 60, 10, 1); s != 1200 {
		t.Errorf("standard %v", s)
	}
	if s := StandardS(600, 60, 10, 2); s != 2400 {
		t.Errorf("standard for a crew of two %v", s)
	}
	if s := StandardS(600, 60, 10, 0); s != 1200 {
		t.Errorf("no crew counts one: %v", s)
	}
	if e := Efficiency(1200, 3600); e == nil || math.Abs(*e-33.333) > 0.01 {
		t.Errorf("efficiency %v", e)
	}
	if e := Efficiency(1200, 0); e != nil {
		t.Errorf("no actual time: %v", *e)
	}
}

func TestSettingsAndViewer(t *testing.T) {
	s := DefaultSettings()
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	s.SplitRule = "half"
	if err := s.Validate(); err == nil {
		t.Error("unknown split rule")
	}
	area1, area2 := 1, 2
	op := &Viewer{OperatorID: 7}
	if !op.Sees(7, &area1) || op.Sees(8, &area1) || op.CanCorrect(&area1) {
		t.Error("an operator sees their own only and corrects nothing")
	}
	sup := &Viewer{OperatorID: 9}
	sup.Supervisor.Areas = []int{1}
	if !sup.Sees(8, &area1) || sup.Sees(8, &area2) || !sup.CanCorrect(&area1) || sup.CanCorrect(nil) {
		t.Error("a supervisor sees and corrects their area")
	}
	adm := &Viewer{Admin: true}
	if !adm.Sees(8, nil) || !adm.CanCorrect(nil) {
		t.Error("an administrator sees everything")
	}
}
