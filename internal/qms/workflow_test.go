package qms

import (
	"fmt"
	"testing"
)

func TestNCStateMachine(t *testing.T) {
	cases := []struct {
		from, action string
		nothing      bool
		to           string
	}{
		{StatusOpen, ActInvestigate, false, StatusInvestigating},
		{StatusOpen, ActPropose, false, StatusDisposition},
		{StatusInvestigating, ActPropose, false, StatusDisposition},
		{StatusDisposition, ActPropose, false, StatusDisposition},
		{StatusDisposition, ActApprove, false, StatusApproved},
		{StatusDisposition, ActReject, false, StatusInvestigating},
		{StatusApproved, ActClose, false, StatusClosed},
		{StatusInvestigating, ActClose, true, StatusClosed},
		{StatusOpen, ActClose, true, StatusClosed},
		{StatusInvestigating, ActClose, false, ""},
		{StatusApproved, ActCancel, false, ""},
		{StatusOpen, ActApprove, false, ""},
		{StatusClosed, ActAssign, false, ""},
		{StatusApproved, ActAssign, false, StatusApproved},
		{StatusOpen, "fly", false, ""},
	}
	for _, c := range cases {
		to, err := NextNC(c.from, c.action, c.nothing)
		if c.to == "" {
			if err == nil {
				t.Errorf("%s on %s: allowed (%s), want refused", c.action, c.from, to)
			}
			continue
		}
		if err != nil || to != c.to {
			t.Errorf("%s on %s: %s %v, want %s", c.action, c.from, to, err, c.to)
		}
	}
}

func TestCheckLines(t *testing.T) {
	lines := []Line{{Decision: DecScrap, Qty: 15}, {Decision: DecRework, Qty: 5, Cost: 40}}
	if err := CheckLines(lines, 20, 2.5, ""); err != nil {
		t.Fatal(err)
	}
	if lines[0].Cost != 37.5 || lines[1].Cost != 40 {
		t.Errorf("costs %v", lines)
	}
	for name, c := range map[string]struct {
		lines []Line
		qty   float64
		sup   string
	}{
		"not adding up":       {[]Line{{Decision: DecScrap, Qty: 10}}, 20, ""},
		"unknown decision":    {[]Line{{Decision: "burn", Qty: 20}}, 20, ""},
		"negative":            {[]Line{{Decision: DecScrap, Qty: -1}}, 0, ""},
		"return, no supplier": {[]Line{{Decision: DecReturn, Qty: 20}}, 20, ""},
		"no lines":            {nil, 0, ""},
	} {
		if err := CheckLines(c.lines, c.qty, 1, c.sup); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := CheckLines([]Line{{Decision: DecReturn, Qty: 20}}, 20, 1, "Fonderia"); err != nil {
		t.Errorf("return with a supplier: %v", err)
	}
	if err := CheckLines([]Line{{Decision: DecUseAsIs, Qty: 3}}, 0, 1, ""); err != nil {
		t.Errorf("no quantity affected: any quantity: %v", err)
	}
}

func TestPlanLotEffect(t *testing.T) {
	cases := []struct {
		name   string
		qty    float64
		lines  []Line
		other  bool
		expect string
	}{
		{"scrap part, rework part: held", 100, []Line{{Decision: DecScrap, Qty: 15}, {Decision: DecRework, Qty: 5}}, false, "85 quarantine true"},
		{"scrap part, rest as is: released", 100, []Line{{Decision: DecScrap, Qty: 15}, {Decision: DecUseAsIs, Qty: 5}}, false, "85 released false"},
		{"all scrapped", 50, []Line{{Decision: DecScrap, Qty: 50}}, false, "0 scrapped false"},
		{"all returned", 50, []Line{{Decision: DecReturn, Qty: 50}}, false, "0 returned false"},
		{"half and half, nothing left", 50, []Line{{Decision: DecReturn, Qty: 25}, {Decision: DecScrap, Qty: 25}}, false, "0 scrapped false"},
		{"more than the lot", 10, []Line{{Decision: DecScrap, Qty: 30}}, false, "0 scrapped false"},
		{"as is, another NC open: held", 100, []Line{{Decision: DecUseAsIs, Qty: 10}}, true, "100 quarantine true"},
		{"repair holds", 100, []Line{{Decision: DecRepair, Qty: 10}}, false, "100 quarantine true"},
		// Nobody said how much the lot holds: what is scrapped does not come back.
		{"unknown quantity, scrapped", 0, []Line{{Decision: DecScrap, Qty: 10}}, false, "0 scrapped false"},
		{"unknown quantity, returned", 0, []Line{{Decision: DecReturn, Qty: 10}}, false, "0 returned false"},
		{"unknown quantity, part kept", 0, []Line{{Decision: DecScrap, Qty: 10}, {Decision: DecUseAsIs, Qty: 5}}, false, "0 released false"},
		{"unknown quantity, part to rework", 0, []Line{{Decision: DecScrap, Qty: 10}, {Decision: DecRework, Qty: 5}}, false, "0 quarantine true"},
	}
	for _, c := range cases {
		e := PlanLotEffect(c.qty, "quarantine", c.lines, c.other)
		if got := fmt.Sprint(e.QtyAfter, " ", e.StatusAfter, " ", e.Held); got != c.expect {
			t.Errorf("%s: %s, want %s", c.name, got, c.expect)
		}
	}
	// A lot that is not there any more stays as it is, whatever the decision.
	for _, status := range []string{"consumed", "scrapped", "returned"} {
		for _, d := range []string{DecUseAsIs, DecScrap, DecRework} {
			for _, other := range []bool{false, true} {
				e := PlanLotEffect(40, status, []Line{{Decision: d, Qty: 40}}, other)
				if got := fmt.Sprint(e.QtyAfter, " ", e.StatusAfter, " ", e.Held); got != "40 "+status+" false" {
					t.Errorf("%s lot, %s: %s", status, d, got)
				}
			}
		}
	}
}

func TestCAPAStateMachine(t *testing.T) {
	s := &CapaState{Status: CapaOpen}
	if to, err := NextCAPA(s, CapaActAnalyze); err != nil || to != CapaAnalysis {
		t.Fatalf("analyze: %s %v", to, err)
	}
	s.Status = CapaAnalysis
	if _, err := NextCAPA(s, CapaActPlan); err == nil {
		t.Error("plan without a root cause")
	}
	s.RootCause = "stampo"
	if to, _ := NextCAPA(s, CapaActPlan); to != CapaActions {
		t.Errorf("plan: %s", to)
	}
	s.Status, s.OpenActions = CapaActions, 1
	if _, err := NextCAPA(s, CapaActVerify); err == nil {
		t.Error("verify with an open action")
	}
	s.OpenActions, s.DoneActions = 0, 0
	if _, err := NextCAPA(s, CapaActVerify); err == nil {
		t.Error("verify with nothing done")
	}
	s.DoneActions = 1
	if to, _ := NextCAPA(s, CapaActVerify); to != CapaVerification {
		t.Errorf("verify: %s", to)
	}
	s.Status = CapaVerification
	s.ResultToApply = "effective"
	if _, err := NextCAPA(s, CapaActEffectiveness); err == nil {
		t.Error("a check before it is due")
	}
	s.EffectiveDue = true
	if to, _ := NextCAPA(s, CapaActEffectiveness); to != CapaVerification {
		t.Errorf("effective: %s", to)
	}
	s.ResultToApply = "not_effective"
	if to, _ := NextCAPA(s, CapaActEffectiveness); to != CapaAnalysis {
		t.Errorf("not effective goes back to the analysis: %s", to)
	}
	if _, err := NextCAPA(s, CapaActClose); err == nil {
		t.Error("close without an effective check")
	}
	s.Result = "effective"
	if to, _ := NextCAPA(s, CapaActClose); to != CapaClosed {
		t.Errorf("close: %s", to)
	}
	s.Status = CapaClosed
	if _, err := NextCAPA(s, CapaActCancel); err == nil {
		t.Error("cancel a closed CAPA")
	}
}

func TestParetoOf(t *testing.T) {
	bars := ParetoOf([]ParetoBar{{Key: "a", Count: 1, Qty: 50}, {Key: "", Label: "", Count: 9}, {Key: "b", Count: 6, Qty: 10}, {Key: "c", Count: 3, Qty: 40}}, "count")
	got := ""
	for _, b := range bars {
		got += fmt.Sprintf("%s:%.0f ", b.Key, b.Cumulative)
	}
	if got != "b:32 c:47 a:53 :100 " {
		t.Errorf("by count, the unnamed group last: %s", got)
	}
	bars = ParetoOf(bars, "qty")
	if bars[0].Key != "a" || bars[0].Share != 50 {
		t.Errorf("by quantity: %+v", bars[0])
	}
}

func TestOutOfSpecAndRCA(t *testing.T) {
	lo, hi := 9.5, 10.5
	if n := OutOfSpec([]float64{9.4, 10, 10.5, 10.6}, &lo, &hi); n != 2 {
		t.Errorf("out of spec %d", n)
	}
	if n := OutOfSpec([]float64{1, 100}, nil, nil); n != 0 {
		t.Errorf("no limits: %d", n)
	}
	m, err := CheckIshikawa(map[string][]string{"machine": {" stampo ", ""}, "man": {}})
	if err != nil || len(m) != 1 || m["machine"][0] != "stampo" {
		t.Errorf("ishikawa %v %v", m, err)
	}
	if _, err = CheckIshikawa(map[string][]string{"money": {"x"}}); err == nil {
		t.Error("a 7th M")
	}
	w, err := CheckWhys([]Why{{"perché?", "x"}, {}, {"", ""}})
	if err != nil || len(w) != 1 {
		t.Errorf("whys %v %v", w, err)
	}
}
