package calc

import "testing"

func TestRuleWithoutForActivatesAtOnce(t *testing.T) {
	var s RuleState
	tr := s.Step(RuleTiming{}, 1000, true, false, false, true)
	if tr == nil || tr.From != StateInactive || tr.To != StateActive || !tr.Fired {
		t.Fatalf("%+v", tr)
	}
	if again := s.Step(RuleTiming{}, 2000, true, false, false, true); again != nil {
		t.Fatalf("still true: no transition, got %+v", again)
	}
	tr = s.Step(RuleTiming{}, 3000, false, false, false, true)
	if tr == nil || tr.To != StateCleared || !tr.Fired {
		t.Fatalf("%+v", tr)
	}
	// Cleared → true again: active again.
	if tr := s.Step(RuleTiming{}, 4000, true, false, false, true); tr == nil || tr.To != StateActive {
		t.Fatalf("%+v", tr)
	}
}

func TestRuleFor(t *testing.T) {
	var s RuleState
	tm := RuleTiming{For: 5000}
	if tr := s.Step(tm, 0, true, false, false, true); tr == nil || tr.To != StatePending || tr.Fired {
		t.Fatalf("%+v", tr)
	}
	if s.Deadline(tm) != 5000 {
		t.Fatalf("deadline %d", s.Deadline(tm))
	}
	if tr := s.Step(tm, 4999, true, false, false, true); tr != nil {
		t.Fatalf("too early: %+v", tr)
	}
	// False before the delay: back to inactive, nothing fired.
	if tr := s.Step(tm, 4999, false, false, false, true); tr == nil || tr.To != StateInactive {
		t.Fatalf("%+v", tr)
	}
	s.Step(tm, 10_000, true, false, false, true)
	if tr := s.Step(tm, 15_000, true, false, false, true); tr == nil || tr.To != StateActive || !tr.Fired {
		t.Fatalf("%+v", tr)
	}
}

func TestRuleHysteresisAndClearFor(t *testing.T) {
	var s RuleState
	tm := RuleTiming{ClearFor: 2000}
	// t > 80 activates, t < 75 clears.
	step := func(now int64, v float64) *Transition { return s.Step(tm, now, v > 80, true, v < 75, true) }
	if tr := step(0, 85); tr == nil || tr.To != StateActive {
		t.Fatalf("%+v", tr)
	}
	if tr := step(1000, 78); tr != nil {
		t.Fatalf("inside the band: %+v", tr)
	}
	if tr := step(2000, 70); tr != nil {
		t.Fatalf("clearing, not yet cleared: %+v", tr)
	}
	if s.Deadline(tm) != 4000 {
		t.Fatalf("deadline %d", s.Deadline(tm))
	}
	// Back above the clear threshold: the clear delay starts over.
	step(3000, 76)
	step(3500, 70)
	if tr := step(5000, 70); tr != nil {
		t.Fatalf("1.5 s is less than 2: %+v", tr)
	}
	if tr := step(5500, 70); tr == nil || tr.To != StateCleared {
		t.Fatalf("%+v", tr)
	}
}

func TestRuleUnknownChangesNothing(t *testing.T) {
	s := RuleState{State: StateActive, Since: 1}
	if tr := s.Step(RuleTiming{}, 10, false, false, false, false); tr != nil || s.State != StateActive {
		t.Fatalf("an input of bad quality must not clear the rule: %+v %+v", tr, s)
	}
}

func TestRuleThrottle(t *testing.T) {
	var s RuleState
	tm := RuleTiming{Throttle: 60_000}
	s.Step(tm, 1000, true, false, false, true)
	s.Step(tm, 1500, false, false, false, true)
	tr := s.Step(tm, 2000, true, false, false, true)
	if tr == nil || tr.To != StateActive || tr.Fired {
		t.Fatalf("within the throttle: active, actions not fired: %+v", tr)
	}
	// Its clearing does not fire either: its activation did not.
	if tr := s.Step(tm, 3000, false, false, false, true); tr == nil || tr.Fired {
		t.Fatalf("%+v", tr)
	}
	s.Step(tm, 62_000, true, false, false, true)
	if s.LastFired != 62_000 {
		t.Fatalf("past the throttle it fires: %+v", s)
	}
}

func TestActionsRunOn(t *testing.T) {
	a := Action{Type: ActionWrite}
	if !a.RunsOn(StateActive) || a.RunsOn(StateCleared) {
		t.Fatal("a write runs on activation by default")
	}
	a.When = WhenBoth
	if !a.RunsOn(StateCleared) || a.RunsOn(StatePending) {
		t.Fatal("both")
	}
	if alarm := (Action{Type: ActionAlarm, When: WhenActive}); !alarm.RunsOn(StateCleared) {
		t.Fatal("an alarm is opened and cleared whatever its When")
	}
	for _, bad := range []Action{{Type: "shell"}, {Type: ActionWrite}, {Type: ActionWrite, TagID: 1},
		{Type: ActionAlarm}, {Type: ActionNotify, Channels: []string{"sms"}}, {Type: ActionNotify, When: "later"},
		{Type: ActionNotify, Severity: "apocalyptic"}} {
		b := bad
		if ValidateAction(&b) == nil {
			t.Errorf("%+v must be refused", bad)
		}
	}
	ok := Action{Type: "WRITE", TagID: 3, Value: 1.0, When: "Cleared"}
	if err := ValidateAction(&ok); err != nil || ok.Type != ActionWrite || ok.When != WhenCleared {
		t.Fatalf("%v %+v", err, ok)
	}
}
