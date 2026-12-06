package calc

// The state machine of a rule.
//
//	inactive ──condition true──▶ pending ──true for `for`──▶ active
//	    ▲                          │                           │
//	    └──────condition false─────┘                 clear condition true
//	                                                 for `clear for`
//	                                                           ▼
//	   pending ◀──────────────condition true─────────────── cleared
//
// Without a `for` a true condition activates at once. The clear condition is
// the hysteresis: an alarm on `t > 80` cleared by `t < 75` does not chatter
// around 80. Without one, the rule clears when its condition is false. An
// unknown condition (an input of bad quality) changes nothing: the rule stays
// where it is until the condition can be judged again.
//
// Throttling: a rule that activates again within its throttle of the last
// time it fired goes active without firing its actions (Fired false).

// Rule states.
const (
	StateInactive = "inactive"
	StatePending  = "pending"
	StateActive   = "active"
	StateCleared  = "cleared"
)

// RuleTiming is a rule's timing settings, in ms.
type RuleTiming struct {
	For      int64
	ClearFor int64
	Throttle int64
}

// RuleState is where a rule is.
type RuleState struct {
	State string
	// Since is when the rule entered the state (ms).
	Since int64
	// ClearingSince is when the clear condition became true while active
	// (ms, 0 when it is not).
	ClearingSince int64
	// LastFired is when the rule last fired its actions on activation (ms).
	LastFired int64
	// ActiveFired: the current (or last) activation fired its actions; its
	// clearing fires the clearing actions only then.
	ActiveFired bool
}

// Transition is a change of state the engine acts on.
type Transition struct {
	From, To string
	At       int64
	// Fired: the actions of the new state run (false when throttled).
	Fired bool
}

// Step advances the rule at now. cond and clear are the condition and the
// clear condition (clear is ignored when hasClear is false), known says the
// inputs could be judged. It answers the transition, if any.
func (s *RuleState) Step(t RuleTiming, now int64, cond, hasClear, clear, known bool) *Transition {
	if s.State == "" {
		s.State = StateInactive
	}
	if !known {
		return nil
	}
	clearing := !cond
	if hasClear {
		clearing = clear
	}
	switch s.State {
	case StateInactive, StateCleared:
		if !cond {
			return nil
		}
		if t.For <= 0 {
			return s.activate(t, now)
		}
		return s.move(StatePending, now, false)
	case StatePending:
		if !cond {
			return s.move(StateInactive, now, false)
		}
		if now-s.Since >= t.For {
			return s.activate(t, now)
		}
	case StateActive:
		if !clearing {
			s.ClearingSince = 0
			return nil
		}
		if s.ClearingSince == 0 {
			s.ClearingSince = now
		}
		if now-s.ClearingSince >= t.ClearFor {
			s.ClearingSince = 0
			return s.move(StateCleared, now, s.ActiveFired)
		}
	}
	return nil
}

// Deadline is when the rule must be looked at again without a new value: a
// pending rule's `for`, an active rule's `clear for`. 0 for none.
func (s *RuleState) Deadline(t RuleTiming) int64 {
	switch s.State {
	case StatePending:
		return s.Since + t.For
	case StateActive:
		if s.ClearingSince > 0 {
			return s.ClearingSince + t.ClearFor
		}
	}
	return 0
}

func (s *RuleState) activate(t RuleTiming, now int64) *Transition {
	fire := t.Throttle <= 0 || s.LastFired == 0 || now-s.LastFired >= t.Throttle
	if fire {
		s.LastFired = now
	}
	s.ActiveFired = fire
	return s.move(StateActive, now, fire)
}

func (s *RuleState) move(to string, now int64, fired bool) *Transition {
	tr := &Transition{From: s.State, To: to, At: now, Fired: fired}
	s.State, s.Since = to, now
	if to != StateActive {
		s.ClearingSince = 0
	}
	return tr
}
