package sequences

import (
	"errors"
	"fmt"
	"time"
)

// A run's state machine, without the database: the engine locks the run's
// row, calls Advance (or a command), persists the run and its events, commits,
// and only then writes the values the plan claims and raises its alarms. A
// write is claimed (phase writing) in the same commit that decides it, so a
// second engine never sends it again; an engine that stops between the claim
// and the record leaves the run in writing, and whoever resumes it goes on to
// the step's wait condition — the condition is the feedback that tells
// whether the plant did what was asked.
//
//	running ──hold / timeout (hold) / write refused (hold) / restart (hold)──▶ held
//	held ──resume──▶ running
//	running, held ──abort──▶ aborted (abort writes)
//	running ──timeout (abort) / write refused (abort)──▶ failed (abort writes)
//	running ──last step done──▶ completed

// WriteResult is what one write of a step did.
type WriteResult struct {
	TagID int     `json:"tag_id"`
	Value float64 `json:"value"`
	OK    bool    `json:"ok"`
	Error string  `json:"error,omitempty"`
}

// StepRun is one step of a run: its timing and results.
type StepRun struct {
	Name      string        `json:"name"`
	Status    string        `json:"status"`
	StartedAt *time.Time    `json:"started_at"`
	EndedAt   *time.Time    `json:"ended_at"`
	Writes    []WriteResult `json:"writes"`
	Detail    string        `json:"detail,omitempty"`
}

// Run is one execution of a sequence. It carries the definition it started
// with: editing the sequence does not change a run under way.
type Run struct {
	ID         int64     `json:"id"`
	SequenceID int       `json:"sequence_id"`
	OrgID      int       `json:"org_id"`
	Status     string    `json:"status"`
	Step       int       `json:"step"`
	Phase      string    `json:"phase"`
	PhaseSince time.Time `json:"phase_since"`
	HeldReason string    `json:"held_reason,omitempty"`
	EndReason  string    `json:"end_reason,omitempty"`
	Steps      []StepRun `json:"steps"`
	Def        Sequence  `json:"definition"`
	StartedBy  *int      `json:"started_by"`
	Source     string    `json:"source"`
	StartedAt  time.Time `json:"started_at"`
	// EndedAt is set when the run reaches a final state.
	EndedAt *time.Time `json:"ended_at"`
	AlarmID int        `json:"alarm_id,omitempty"`
	Owner   string     `json:"owner,omitempty"`
}

// RunEvent is a line of the run's log.
type RunEvent struct {
	Kind   string `json:"kind"`
	Step   int    `json:"step"`
	Detail string `json:"detail"`
}

// Writes kinds of a plan.
const (
	WritesStep  = "step"
	WritesAbort = "abort"
)

// Plan is what the engine does after the commit.
type Plan struct {
	Writes    []StepWrite
	WritesFor string
	Events    []RunEvent
	// Alarm raises an alarm with this message (none open yet).
	Alarm string
	// ClearAlarm clears the run's alarm.
	ClearAlarm bool
}

func (p *Plan) merge(q *Plan) {
	if len(q.Writes) > 0 {
		p.Writes, p.WritesFor = q.Writes, q.WritesFor
	}
	p.Events = append(p.Events, q.Events...)
	if q.Alarm != "" {
		p.Alarm = q.Alarm
	}
	p.ClearAlarm = p.ClearAlarm || q.ClearAlarm
}

// ErrCommand is a command the run's state does not allow.
var ErrCommand = errors.New("command not allowed")

// Final says whether a run status is final.
func Final(status string) bool {
	return status == RunCompleted || status == RunAborted || status == RunFailed
}

// NewRun starts a run of def at now: its first step begins.
func NewRun(def *Sequence, by *int, source string, now time.Time) (*Run, *Plan) {
	r := &Run{SequenceID: def.ID, OrgID: def.OrgID, Status: RunRunning, Def: *def, StartedBy: by, Source: source, StartedAt: now}
	r.Steps = make([]StepRun, len(def.Steps))
	for i := range def.Steps {
		r.Steps[i] = StepRun{Name: def.Steps[i].Name, Status: StepPending, Writes: []WriteResult{}}
	}
	p := &Plan{Events: []RunEvent{{Kind: "started", Step: -1, Detail: source}}}
	r.startStep(p, now)
	return r, p
}

func (r *Run) step() (*Step, *StepRun) { return &r.Def.Steps[r.Step], &r.Steps[r.Step] }

func (r *Run) enter(phase string, now time.Time) { r.Phase, r.PhaseSince = phase, now }

func (r *Run) startStep(p *Plan, now time.Time) {
	st, sr := r.step()
	t := now
	sr.Status, sr.StartedAt, sr.EndedAt, sr.Detail = StepRunning, &t, nil, ""
	if st.Confirm {
		r.enter(PhaseConfirm, now)
	} else {
		r.enter(PhaseWrite, now)
	}
	p.Events = append(p.Events, RunEvent{Kind: "step_started", Step: r.Step, Detail: st.Name})
}

// nextStep ends the current step with status and starts the next one, or
// completes the run.
func (r *Run) nextStep(p *Plan, status string, now time.Time) {
	_, sr := r.step()
	t := now
	sr.Status, sr.EndedAt = status, &t
	if status == StepDone { // a timeout or a failure is told by fail, with its reason
		p.Events = append(p.Events, RunEvent{Kind: "step_" + status, Step: r.Step, Detail: sr.Name})
	}
	r.Step++
	if r.Step >= len(r.Def.Steps) {
		r.Step = len(r.Def.Steps) - 1
		r.Status, r.EndedAt, r.Phase = RunCompleted, &t, ""
		p.Events = append(p.Events, RunEvent{Kind: "completed", Step: -1})
		p.ClearAlarm = true
		return
	}
	r.startStep(p, now)
}

// end brings the run to a final state; the abort writes follow.
func (r *Run) end(p *Plan, status, reason string, now time.Time) {
	t := now
	if r.Step < len(r.Steps) {
		if sr := &r.Steps[r.Step]; sr.Status == StepRunning || sr.Status == StepPending {
			sr.Status, sr.EndedAt = StepAborted, &t
		}
	}
	r.Status, r.EndReason, r.EndedAt, r.HeldReason = status, reason, &t, ""
	p.Events = append(p.Events, RunEvent{Kind: status, Step: r.Step, Detail: reason})
	if len(r.Def.AbortWrites) > 0 {
		p.Writes, p.WritesFor = r.Def.AbortWrites, WritesAbort
	}
}

// fail handles a timeout or a refused write by the step's on_timeout.
func (r *Run) fail(p *Plan, stepStatus, msg string, now time.Time) {
	st, sr := r.step()
	sr.Status, sr.Detail = stepStatus, msg
	p.Events = append(p.Events, RunEvent{Kind: "step_" + stepStatus, Step: r.Step, Detail: msg})
	if r.AlarmID == 0 {
		p.Alarm = fmt.Sprintf("%s: %s", r.Def.Name, msg)
	}
	switch st.OnTimeout {
	case OnTimeoutContinue:
		r.nextStep(p, stepStatus, now)
	case OnTimeoutAbort:
		r.end(p, RunFailed, msg, now)
	default:
		r.Status, r.HeldReason = RunHeld, msg
		if stepStatus == StepFailed {
			r.Phase = PhaseWrite // resume sends the writes again
		}
		p.Events = append(p.Events, RunEvent{Kind: "held", Step: r.Step, Detail: msg})
	}
}

// Evaluator evaluates a condition of the run's definition now.
type Evaluator func(expression string) CondResult

// Advance moves a running run as far as it can at now.
func (r *Run) Advance(eval Evaluator, now time.Time) *Plan {
	p := &Plan{}
	for guard := 0; guard < 4*len(r.Def.Steps)+4 && r.Status == RunRunning; guard++ {
		st, sr := r.step()
		switch r.Phase {
		case PhaseConfirm:
			return p
		case PhaseWrite:
			if len(st.Writes) == 0 {
				r.enter(PhaseDelay, now)
				continue
			}
			r.Phase = PhaseWriting
			p.Writes, p.WritesFor = st.Writes, WritesStep
			return p
		case PhaseWriting:
			// Claimed by an engine that stopped before recording them.
			p.Events = append(p.Events, RunEvent{Kind: "writes_unconfirmed", Step: r.Step,
				Detail: "the engine stopped while writing: going on to the wait condition"})
			r.enter(PhaseDelay, now)
		case PhaseDelay:
			if now.Sub(r.PhaseSince) < ms(st.DelayMs) {
				return p
			}
			r.enter(PhaseWait, now)
		case PhaseWait:
			if st.WaitUntil == "" {
				r.nextStep(p, StepDone, now)
				continue
			}
			res := eval(st.WaitUntil)
			if res.Value != nil && *res.Value {
				r.nextStep(p, StepDone, now)
				continue
			}
			if st.TimeoutMs > 0 && now.Sub(r.PhaseSince) >= ms(st.TimeoutMs) {
				r.fail(p, StepTimeout, fmt.Sprintf("step %q: %q not true within %s", st.Name, st.WaitUntil, ms(st.TimeoutMs)), now)
				continue
			}
			sr.Detail = res.Error
			return p
		default:
			r.enter(PhaseWrite, now)
		}
	}
	return p
}

// RecordWrites keeps the results of the step's writes claimed earlier.
func (r *Run) RecordWrites(results []WriteResult, now time.Time) *Plan {
	p := &Plan{}
	if r.Step >= len(r.Steps) {
		return p
	}
	st, sr := r.step()
	sr.Writes = results
	var bad []string
	for _, w := range results {
		if !w.OK {
			bad = append(bad, fmt.Sprintf("tag %d: %s", w.TagID, w.Error))
		}
	}
	p.Events = append(p.Events, RunEvent{Kind: "writes", Step: r.Step, Detail: fmt.Sprintf("%d written, %d refused", len(results)-len(bad), len(bad))})
	if r.Phase != PhaseWriting || Final(r.Status) {
		return p
	}
	if len(bad) == 0 {
		r.enter(PhaseDelay, now)
		return p
	}
	msg := fmt.Sprintf("step %q: write refused: %s", st.Name, bad[0])
	if r.Status == RunHeld {
		r.Phase, sr.Status, sr.Detail = PhaseWrite, StepFailed, msg
		return p
	}
	r.fail(p, StepFailed, msg, now)
	return p
}

// Command applies an operator's (or a rule's) command.
func (r *Run) Command(cmd string, now time.Time) (*Plan, error) {
	p := &Plan{}
	switch {
	case cmd == CmdHold && r.Status == RunRunning:
		r.Status, r.HeldReason = RunHeld, "operator"
		p.Events = append(p.Events, RunEvent{Kind: "held", Step: r.Step, Detail: "operator"})
	case cmd == CmdResume && r.Status == RunHeld:
		r.Status, r.HeldReason = RunRunning, ""
		_, sr := r.step()
		if sr.Status == StepTimeout || sr.Status == StepFailed {
			sr.Status = StepRunning
		}
		if r.Phase == PhaseWait || r.Phase == PhaseDelay {
			r.PhaseSince = now
		}
		p.Events = append(p.Events, RunEvent{Kind: "resumed", Step: r.Step})
		p.ClearAlarm = true
	case cmd == CmdAbort && (r.Status == RunRunning || r.Status == RunHeld):
		r.end(p, RunAborted, "operator", now)
		p.ClearAlarm = true
	case cmd == CmdConfirm && r.Status == RunRunning && r.Phase == PhaseConfirm:
		r.enter(PhaseWrite, now)
		p.Events = append(p.Events, RunEvent{Kind: "confirmed", Step: r.Step, Detail: r.Def.Steps[r.Step].Name})
	default:
		return nil, fmt.Errorf("%w: %s on a %s run", ErrCommand, cmd, r.describe())
	}
	return p, nil
}

func (r *Run) describe() string {
	if r.Status == RunRunning && r.Phase == PhaseConfirm {
		return "running run waiting for confirmation"
	}
	if r.Status == RunRunning {
		return "running run not waiting for confirmation"
	}
	return r.Status
}

// Takeover applies the sequence's on_restart when another engine (one that
// stopped: a restart or a failover) worked the run.
func (r *Run) Takeover(now time.Time) *Plan {
	p := &Plan{}
	if Final(r.Status) {
		return p
	}
	const why = "the engine changed (a restart or a failover)"
	p.Events = append(p.Events, RunEvent{Kind: "engine_changed", Step: r.Step, Detail: r.Def.OnRestart})
	switch r.Def.OnRestart {
	case OnRestartResume:
		if r.Phase == PhaseWait {
			r.PhaseSince = now // the downtime does not count against the timeout
		}
	case OnRestartAbort:
		r.end(p, RunAborted, why, now)
		if r.AlarmID == 0 {
			p.Alarm = fmt.Sprintf("%s: aborted, %s", r.Def.Name, why)
		}
	default:
		if r.Status == RunRunning {
			r.Status, r.HeldReason = RunHeld, why
			p.Events = append(p.Events, RunEvent{Kind: "held", Step: r.Step, Detail: why})
		}
	}
	return p
}
