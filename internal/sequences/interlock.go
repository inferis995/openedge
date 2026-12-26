package sequences

import (
	"errors"
	"fmt"
	"time"
)

// The interlock's state machine, without the database: the engine reads the
// state, evaluates the conditions, calls Advance, persists the state and
// then does what the effects say. Tests drive it with fake values.
//
//	healthy ──trip true for its delay (not bypassed)──▶ tripped (safe value written, alarm)
//	tripped ──non-latching: every trip false──▶ healthy (alarm cleared)
//	tripped ──latching: operator reset, every trip false──▶ healthy

// CodeBlocked is the error code of a write an interlock refuses.
const CodeBlocked = "interlock_blocked"

// BlockedError is a write an interlock refused, naming the failing condition.
type BlockedError struct {
	InterlockID int    `json:"interlock_id"`
	Interlock   string `json:"interlock"`
	Condition   string `json:"condition"`
	Reason      string `json:"reason"`
}

func (e *BlockedError) Error() string {
	return fmt.Sprintf("%s: interlock %q: %s: %s", CodeBlocked, e.Interlock, e.Condition, e.Reason)
}

// ErrTripActive: a reset while a trip still holds.
var ErrTripActive = errors.New("a trip condition is still true: the interlock cannot be reset")

// ErrNotTripped: a reset of an interlock that is not tripped.
var ErrNotTripped = errors.New("the interlock is not tripped")

// CondResult is one evaluation of a condition: Value nil when it cannot be
// told (bad quality, no value, an error).
type CondResult struct {
	Value *bool
	Error string
}

// Effects is what an evaluation asks the engine to do after persisting.
type Effects struct {
	// Trip names the trip that tripped the interlock now.
	Trip string
	// WriteSafe: write the safe value to the target (a trip, or a retry of
	// a write that failed).
	WriteSafe bool
	// Cleared: the trip went away (non-latching) or was reset; ClearAlarm is
	// the trip's alarm to clear.
	Cleared    bool
	ClearAlarm int
	// WriteAlarm is the alarm of a safe value not written, to clear with it.
	WriteAlarm int
	// BypassEnded: the bypass expired; BypassAlarm is its alarm to clear.
	BypassEnded bool
	BypassAlarm int
}

func truth(b bool) *bool { return &b }

// tripTrue says whether a trip result counts as true.
func (in *Interlock) tripTrue(r CondResult) bool {
	if r.Value == nil {
		return in.TripOnBadQuality
	}
	return *r.Value
}

// anyTripActive: a trip condition is true now (whatever its delay).
func anyTripActive(st *InterlockState) bool {
	for i := range st.Conditions {
		if st.Conditions[i].Kind == KindTrip && st.Conditions[i].Since > 0 {
			return true
		}
	}
	return false
}

// record keeps the evaluation in the state, carrying each trip's Since.
func (in *Interlock) record(st *InterlockState, perms, trips []CondResult, now time.Time) {
	since := map[string]int64{}
	for _, c := range st.Conditions {
		if c.Kind == KindTrip {
			since[c.Name] = c.Since
		}
	}
	out := make([]CondState, 0, len(in.Permissives)+len(in.Trips))
	for i, c := range in.Permissives {
		cs := CondState{Kind: KindPermissive, Name: c.Name}
		if i < len(perms) {
			cs.Value, cs.Error = perms[i].Value, perms[i].Error
		}
		out = append(out, cs)
	}
	for i, c := range in.Trips {
		cs := CondState{Kind: KindTrip, Name: c.Name}
		var r CondResult
		if i < len(trips) {
			r = trips[i]
		}
		cs.Value, cs.Error = r.Value, r.Error
		if in.tripTrue(r) {
			cs.Since = since[c.Name]
			if cs.Since == 0 {
				cs.Since = now.UnixMilli()
			}
		}
		out = append(out, cs)
	}
	st.Conditions = out
	t := now
	st.EvaluatedAt = &t
}

// Advance applies an evaluation (the permissives and the trips, in the
// definition's order) to the state at now.
func (in *Interlock) Advance(st *InterlockState, perms, trips []CondResult, now time.Time) Effects {
	var fx Effects
	if st.Status == "" {
		st.Status = StatusHealthy
	}
	if st.BypassUntil != nil && !now.Before(*st.BypassUntil) {
		fx.BypassEnded, fx.BypassAlarm = true, st.BypassAlarmID
		st.BypassUntil, st.BypassReason, st.BypassBy, st.BypassAlarmID = nil, "", nil, 0
	}
	in.record(st, perms, trips, now)
	bypassed := st.Bypassed(now)
	switch st.Status {
	case StatusHealthy:
		if bypassed {
			return fx
		}
		for i, c := range in.Trips {
			cs := st.Conditions[len(in.Permissives)+i]
			if cs.Since > 0 && now.UnixMilli()-cs.Since >= c.DelayMs {
				fx.Trip, fx.WriteSafe = c.Name, true
				t := now
				st.Status, st.TrippedAt, st.TrippedBy, st.Latched = StatusTripped, &t, c.Name, in.Latching
				st.SafeWritten, st.WriteAttempts, st.LastWriteError = false, 0, ""
				break
			}
		}
	case StatusTripped:
		if !st.Latched && !anyTripActive(st) {
			fx.Cleared, fx.ClearAlarm, fx.WriteAlarm = true, st.TripAlarmID, st.WriteAlarmID
			in.clear(st)
			return fx
		}
		if !st.SafeWritten && !bypassed && (st.LastWriteAt == nil || now.Sub(*st.LastWriteAt) >= writeRetry) {
			fx.WriteSafe = true
		}
	}
	if fx.WriteSafe {
		t := now
		st.LastWriteAt = &t
		st.WriteAttempts++
	}
	return fx
}

func (in *Interlock) clear(st *InterlockState) {
	st.Status, st.TrippedAt, st.TrippedBy, st.Latched = StatusHealthy, nil, "", false
	st.SafeWritten, st.WriteAttempts, st.LastWriteAt, st.LastWriteError = false, 0, nil, ""
	st.TripAlarmID, st.WriteAlarmID = 0, 0
}

// RecordWrite keeps the result of a write of the safe value: written means
// that the device confirmed it. raise asks for an alarm, the first time that
// the device does not take it; clear is that alarm, once it does.
func (st *InterlockState) RecordWrite(err error) (raise bool, clear int) {
	if st.Status != StatusTripped {
		return false, 0 // cleared while the write was on its way
	}
	if err != nil {
		st.SafeWritten, st.LastWriteError = false, err.Error()
		return st.WriteAlarmID == 0, 0
	}
	clear = st.WriteAlarmID
	st.SafeWritten, st.LastWriteError, st.WriteAlarmID = true, "", 0
	return false, clear
}

// Reset clears a tripped interlock, if no trip holds any more.
func (in *Interlock) Reset(st *InterlockState) (Effects, error) {
	if st.Status != StatusTripped {
		return Effects{}, ErrNotTripped
	}
	if anyTripActive(st) {
		return Effects{}, ErrTripActive
	}
	fx := Effects{Cleared: true, ClearAlarm: st.TripAlarmID, WriteAlarm: st.WriteAlarmID}
	in.clear(st)
	return fx, nil
}

// Bypass suspends the interlock for d, with a reason; the previous bypass,
// if any, is replaced (its alarm stays: the engine keeps it).
func (in *Interlock) Bypass(st *InterlockState, d time.Duration, reason string, by *int, now time.Time) error {
	if d <= 0 || d > ms(in.MaxBypassMs) {
		return invalid("a bypass lasts from 1 minute to %s for this interlock", ms(in.MaxBypassMs))
	}
	if d < time.Minute {
		return invalid("a bypass lasts at least 1 minute")
	}
	if len(reason) < 3 || len(reason) > 500 {
		return invalid("a bypass needs a reason (3 to 500 characters)")
	}
	until := now.Add(d)
	st.BypassUntil, st.BypassReason, st.BypassBy = &until, reason, by
	return nil
}

// EndBypass ends a bypass now; it answers the bypass's alarm to clear.
func (st *InterlockState) EndBypass() (int, bool) {
	if st.BypassUntil == nil {
		return 0, false
	}
	alarm := st.BypassAlarmID
	st.BypassUntil, st.BypassReason, st.BypassBy, st.BypassAlarmID = nil, "", nil, 0
	return alarm, true
}

// Check decides a write of value to the interlock's target: nil allows it.
// The safe value is always allowed; a bypass allows everything; a tripped
// interlock refuses the rest; then each permissive, evaluated now (perms,
// in the definition's order), must be true — one that cannot be told
// refuses (fail closed).
func (in *Interlock) Check(st *InterlockState, perms []CondResult, value float64, now time.Time) *BlockedError {
	if !in.Enabled || sameValue(value, in.SafeValue) || st.Bypassed(now) {
		return nil
	}
	if st.Status == StatusTripped {
		reason := "tripped"
		if st.Latched {
			reason = "tripped: an operator must reset the interlock"
		}
		return &BlockedError{InterlockID: in.ID, Interlock: in.Name, Condition: st.TrippedBy, Reason: reason}
	}
	for i, c := range in.Permissives {
		var r CondResult
		if i < len(perms) {
			r = perms[i]
		}
		switch {
		case r.Value == nil:
			why := "cannot be evaluated"
			if r.Error != "" {
				why += " (" + r.Error + ")"
			}
			return &BlockedError{InterlockID: in.ID, Interlock: in.Name, Condition: c.Name, Reason: "permissive " + why}
		case !*r.Value:
			return &BlockedError{InterlockID: in.ID, Interlock: in.Name, Condition: c.Name, Reason: "permissive is false"}
		}
	}
	return nil
}
