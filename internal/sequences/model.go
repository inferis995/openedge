// Package sequences is OpenEdge's supervisory interlocks and start/stop
// sequences (docs/modules/SEQUENCES.md), for building automation and plant
// supervision.
//
// An interlock protects a target tag (a pump, fan or valve command): its
// permissives must hold for the platform to write anything but the safe
// value to the target, and its trips, held for their delay, write the safe
// value and raise an alarm. A latching trip stays until an operator resets
// it; a bypass, time-limited and with a reason, suspends the interlock and
// raises an alarm while it lasts.
//
// A sequence is ordered steps: each writes values, waits a delay, waits for
// a condition with a timeout, and may first ask the operator to confirm. A
// run is a state machine persisted in the database, so it survives a
// restart and a failover.
//
// THIS IS SUPERVISORY INTERLOCKING, NOT A SAFETY SYSTEM. It acts through the
// platform's write path, on values that reach it over a network, on a
// server: no SIL, no guaranteed response time. Safety functions stay in the
// PLC or the safety PLC.
//
// Conditions are expressions of the calculated tags' language (internal/calc),
// compiled once and evaluated on the live values; window functions are not
// accepted here (a calculated tag computes them, and a condition reads it).
package sequences

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// Interlock statuses.
const (
	StatusHealthy = "healthy"
	StatusTripped = "tripped"
)

// Condition kinds.
const (
	KindPermissive = "permissive"
	KindTrip       = "trip"
)

// Run statuses.
const (
	RunRunning   = "running"
	RunHeld      = "held"
	RunCompleted = "completed"
	RunAborted   = "aborted"
	RunFailed    = "failed"
)

// Phases of a step.
const (
	PhaseConfirm = "confirm" // waiting for the operator
	PhaseWrite   = "write"   // writes to send
	PhaseWriting = "writing" // writes claimed: sent after the commit
	PhaseDelay   = "delay"
	PhaseWait    = "wait"
)

// Step results.
const (
	StepPending = "pending"
	StepRunning = "running"
	StepDone    = "done"
	StepTimeout = "timeout"
	StepFailed  = "failed"
	StepAborted = "aborted"
)

// What a step does on timeout (and when a write of it is refused).
const (
	OnTimeoutHold     = "hold"
	OnTimeoutAbort    = "abort"
	OnTimeoutContinue = "continue"
)

// What a run does when its engine changed (a restart or a failover).
const (
	OnRestartHold   = "hold"
	OnRestartResume = "resume"
	OnRestartAbort  = "abort"
)

// Commands of a run.
const (
	CmdStart   = "start"
	CmdHold    = "hold"
	CmdResume  = "resume"
	CmdAbort   = "abort"
	CmdConfirm = "confirm"
)

// Limits.
const (
	MaxConditions  = 16
	MaxSteps       = 50
	MaxWritesStep  = 20
	MaxDelay       = 24 * time.Hour
	MaxBypass      = 7 * 24 * time.Hour
	DefaultBypass  = 8 * time.Hour
	MaxNameLength  = 120
	writeRetry     = 10 * time.Second
	valueTolerance = 1e-9
)

// Condition is one named expression of an interlock.
type Condition struct {
	Name       string `json:"name"`
	Expression string `json:"expression"`
	// DelayMs: a trip must hold this long before it trips (debounce).
	DelayMs int64 `json:"delay_ms,omitempty"`
}

// Interlock is a definition.
type Interlock struct {
	ID          int         `json:"id"`
	OrgID       int         `json:"org_id"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	TargetTagID int         `json:"target_tag_id"`
	SafeValue   float64     `json:"safe_value"`
	Permissives []Condition `json:"permissives"`
	Trips       []Condition `json:"trips"`
	// Latching: a trip stays until an operator resets it.
	Latching bool `json:"latching"`
	// TripOnBadQuality: a trip whose inputs are bad counts as true
	// (fail-safe); by default it counts as unknown and does not trip.
	TripOnBadQuality bool           `json:"trip_on_bad_quality"`
	Severity         string         `json:"severity"`
	MaxBypassMs      int64          `json:"max_bypass_ms"`
	Enabled          bool           `json:"enabled"`
	Bindings         map[string]int `json:"bindings,omitempty"`
	UpdatedAt        time.Time      `json:"updated_at"`
}

// CondState is a condition as last evaluated.
type CondState struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Value *bool  `json:"value"` // nil: unknown (bad quality, no value, error)
	Error string `json:"error,omitempty"`
	// Since (epoch ms) a trip has been true; 0 when it is not.
	Since int64 `json:"since,omitempty"`
}

// InterlockState is an interlock's live state, kept in interlock_state.
type InterlockState struct {
	Status         string     `json:"status"`
	TrippedAt      *time.Time `json:"tripped_at"`
	TrippedBy      string     `json:"tripped_by"`
	Latched        bool       `json:"latched"`
	SafeWritten    bool       `json:"safe_written"`
	WriteAttempts  int        `json:"write_attempts"`
	LastWriteAt    *time.Time `json:"last_write_at"`
	LastWriteError string     `json:"last_write_error"`
	// WriteAlarmID is the open alarm of a safe value that the device did not
	// take.
	WriteAlarmID  int         `json:"write_alarm_id,omitempty"`
	TripAlarmID   int         `json:"trip_alarm_id,omitempty"`
	BypassUntil   *time.Time  `json:"bypass_until"`
	BypassReason  string      `json:"bypass_reason"`
	BypassBy      *int        `json:"bypass_by"`
	BypassAlarmID int         `json:"bypass_alarm_id,omitempty"`
	Conditions    []CondState `json:"conditions"`
	EvaluatedAt   *time.Time  `json:"evaluated_at"`
}

// Bypassed says whether a bypass is in force at now.
func (s *InterlockState) Bypassed(now time.Time) bool {
	return s.BypassUntil != nil && now.Before(*s.BypassUntil)
}

// StepWrite is a value a step writes.
type StepWrite struct {
	TagID int     `json:"tag_id"`
	Value float64 `json:"value"`
}

// Step is one step of a sequence.
type Step struct {
	Name   string      `json:"name"`
	Writes []StepWrite `json:"writes"`
	// DelayMs is waited after the writes, before the wait condition.
	DelayMs int64 `json:"delay_ms,omitempty"`
	// WaitUntil is a condition the step waits for (none: the step ends
	// after its delay).
	WaitUntil string `json:"wait_until,omitempty"`
	// TimeoutMs bounds the wait (0: no timeout).
	TimeoutMs int64  `json:"timeout_ms,omitempty"`
	OnTimeout string `json:"on_timeout,omitempty"`
	// Confirm: the operator confirms before the step writes.
	Confirm        bool   `json:"confirm,omitempty"`
	ConfirmMessage string `json:"confirm_message,omitempty"`
}

// Sequence is a definition.
type Sequence struct {
	ID          int    `json:"id"`
	OrgID       int    `json:"org_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Steps       []Step `json:"steps"`
	// AbortWrites are written when a run is aborted or fails.
	AbortWrites []StepWrite `json:"abort_writes"`
	// AllowConcurrent: more than one run at a time (default one).
	AllowConcurrent bool   `json:"allow_concurrent"`
	OnRestart       string `json:"on_restart"`
	Severity        string `json:"severity"`
	// AlarmTagID files the run's alarms (default: the first tag written).
	AlarmTagID *int           `json:"alarm_tag_id"`
	Enabled    bool           `json:"enabled"`
	Bindings   map[string]int `json:"bindings,omitempty"`
	UpdatedAt  time.Time      `json:"updated_at"`
}

// alarmTag is the tag the sequence's alarms are filed under; 0 for none.
func (s *Sequence) alarmTag() int {
	if s.AlarmTagID != nil && *s.AlarmTagID > 0 {
		return *s.AlarmTagID
	}
	for i := range s.Steps {
		for _, w := range s.Steps[i].Writes {
			return w.TagID
		}
	}
	for _, w := range s.AbortWrites {
		return w.TagID
	}
	return 0
}

// Expressions lists every condition of the sequence.
func (s *Sequence) Expressions() []string {
	var out []string
	for i := range s.Steps {
		if s.Steps[i].WaitUntil != "" {
			out = append(out, s.Steps[i].WaitUntil)
		}
	}
	return out
}

// Expressions lists every condition of the interlock.
func (in *Interlock) Expressions() []string {
	out := make([]string, 0, len(in.Permissives)+len(in.Trips))
	for _, c := range in.Permissives {
		out = append(out, c.Expression)
	}
	for _, c := range in.Trips {
		out = append(out, c.Expression)
	}
	return out
}

// Severities an alarm may have.
var severities = map[string]bool{"info": true, "warning": true, "critical": true, "low": true, "medium": true, "high": true}

// ErrInvalid wraps everything wrong with a definition as written.
var ErrInvalid = errors.New("invalid definition")

func invalid(format string, a ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

func cleanName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > MaxNameLength {
		return "", invalid("a name of 1 to %d characters is required", MaxNameLength)
	}
	return s, nil
}

func checkConditions(kind string, list []Condition) error {
	if len(list) > MaxConditions {
		return invalid("at most %d %s conditions", MaxConditions, kind)
	}
	seen := map[string]bool{}
	for i := range list {
		c := &list[i]
		name, err := cleanName(c.Name)
		if err != nil {
			return invalid("%s condition %d: a name is required", kind, i+1)
		}
		if seen[strings.ToLower(name)] {
			return invalid("two %s conditions are named %q", kind, name)
		}
		seen[strings.ToLower(name)] = true
		c.Name = name
		c.Expression = strings.TrimSpace(c.Expression)
		if c.Expression == "" {
			return invalid("%s condition %q has no expression", kind, name)
		}
		if c.DelayMs < 0 || time.Duration(c.DelayMs)*time.Millisecond > MaxDelay {
			return invalid("%s condition %q: delay_ms between 0 and %d", kind, name, MaxDelay.Milliseconds())
		}
		if kind == KindPermissive && c.DelayMs != 0 {
			return invalid("permissive %q: a delay is for trips only", name)
		}
	}
	return nil
}

// Normalize checks an interlock as far as it can be checked without the
// database, filling the defaults.
func (in *Interlock) Normalize() error {
	var err error
	if in.Name, err = cleanName(in.Name); err != nil {
		return err
	}
	if in.TargetTagID <= 0 {
		return invalid("the target tag (target_tag_id) is required")
	}
	if math.IsNaN(in.SafeValue) || math.IsInf(in.SafeValue, 0) {
		return invalid("the safe value must be a number")
	}
	if in.Permissives == nil {
		in.Permissives = []Condition{}
	}
	if in.Trips == nil {
		in.Trips = []Condition{}
	}
	if len(in.Permissives)+len(in.Trips) == 0 {
		return invalid("an interlock needs at least one permissive or trip")
	}
	if err = checkConditions(KindPermissive, in.Permissives); err != nil {
		return err
	}
	if err = checkConditions(KindTrip, in.Trips); err != nil {
		return err
	}
	in.Severity = strings.ToLower(strings.TrimSpace(in.Severity))
	if in.Severity == "" {
		in.Severity = "critical"
	}
	if !severities[in.Severity] {
		return invalid("unknown severity %q", in.Severity)
	}
	if in.MaxBypassMs == 0 {
		in.MaxBypassMs = DefaultBypass.Milliseconds()
	}
	if in.MaxBypassMs < 0 || in.MaxBypassMs > MaxBypass.Milliseconds() {
		return invalid("max_bypass_ms between 1 and %d", MaxBypass.Milliseconds())
	}
	return nil
}

func checkWrites(where string, list []StepWrite) error {
	if len(list) > MaxWritesStep {
		return invalid("%s: at most %d writes", where, MaxWritesStep)
	}
	for _, w := range list {
		if w.TagID <= 0 {
			return invalid("%s: a write needs its tag (tag_id)", where)
		}
		if math.IsNaN(w.Value) || math.IsInf(w.Value, 0) {
			return invalid("%s: the value of tag %d must be a number", where, w.TagID)
		}
	}
	return nil
}

func (st *Step) normalize(i int) error {
	name, err := cleanName(st.Name)
	if err != nil {
		return invalid("step %d: a name is required", i+1)
	}
	st.Name = name
	where := fmt.Sprintf("step %q", name)
	if st.Writes == nil {
		st.Writes = []StepWrite{}
	}
	if err = checkWrites(where, st.Writes); err != nil {
		return err
	}
	st.WaitUntil = strings.TrimSpace(st.WaitUntil)
	for _, d := range []int64{st.DelayMs, st.TimeoutMs} {
		if d < 0 || time.Duration(d)*time.Millisecond > MaxDelay {
			return invalid("%s: delays and timeouts between 0 and %d ms", where, MaxDelay.Milliseconds())
		}
	}
	if st.TimeoutMs > 0 && st.WaitUntil == "" {
		return invalid("%s: a timeout is for a wait condition (wait_until)", where)
	}
	st.OnTimeout = strings.ToLower(strings.TrimSpace(st.OnTimeout))
	switch st.OnTimeout {
	case "":
		st.OnTimeout = OnTimeoutHold
	case OnTimeoutHold, OnTimeoutAbort, OnTimeoutContinue:
	default:
		return invalid("%s: on_timeout is hold, abort or continue", where)
	}
	if len(st.ConfirmMessage) > 500 {
		return invalid("%s: the confirmation message is longer than 500 characters", where)
	}
	if len(st.Writes) == 0 && st.WaitUntil == "" && st.DelayMs == 0 && !st.Confirm {
		return invalid("%s does nothing: give it writes, a delay, a wait condition or a confirmation", where)
	}
	return nil
}

// Normalize checks a sequence as far as it can be checked without the
// database, filling the defaults.
func (s *Sequence) Normalize() error {
	var err error
	if s.Name, err = cleanName(s.Name); err != nil {
		return err
	}
	if len(s.Steps) == 0 || len(s.Steps) > MaxSteps {
		return invalid("a sequence has 1 to %d steps", MaxSteps)
	}
	for i := range s.Steps {
		if err = s.Steps[i].normalize(i); err != nil {
			return err
		}
	}
	if s.AbortWrites == nil {
		s.AbortWrites = []StepWrite{}
	}
	if err = checkWrites("abort", s.AbortWrites); err != nil {
		return err
	}
	s.OnRestart = strings.ToLower(strings.TrimSpace(s.OnRestart))
	switch s.OnRestart {
	case "":
		s.OnRestart = OnRestartHold
	case OnRestartHold, OnRestartResume, OnRestartAbort:
	default:
		return invalid("on_restart is hold, resume or abort")
	}
	s.Severity = strings.ToLower(strings.TrimSpace(s.Severity))
	if s.Severity == "" {
		s.Severity = "warning"
	}
	if !severities[s.Severity] {
		return invalid("unknown severity %q", s.Severity)
	}
	return nil
}

// TagIDs lists every tag the sequence writes.
func (s *Sequence) TagIDs() []int {
	seen := map[int]bool{}
	var out []int
	add := func(list []StepWrite) {
		for _, w := range list {
			if !seen[w.TagID] {
				seen[w.TagID] = true
				out = append(out, w.TagID)
			}
		}
	}
	for i := range s.Steps {
		add(s.Steps[i].Writes)
	}
	add(s.AbortWrites)
	if s.AlarmTagID != nil && *s.AlarmTagID > 0 && !seen[*s.AlarmTagID] {
		out = append(out, *s.AlarmTagID)
	}
	return out
}

// sameValue compares a value written with the safe value.
func sameValue(a, b float64) bool { return math.Abs(a-b) <= valueTolerance*math.Max(1, math.Abs(b)) }

// ms is a duration in milliseconds.
func ms(d int64) time.Duration { return time.Duration(d) * time.Millisecond }
