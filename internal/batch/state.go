// Package batch is ISA-88 batch control on top of the MES (docs/modules/BATCH.md):
// master recipes with their procedure (unit procedures, operations, phases),
// formula and equipment requirements, versioned and approved; batches that
// execute a control recipe on the plant's units, phase by phase, through the
// platform's tag writes; and the electronic batch record of everything that
// happened, append-only and chained by hash.
package batch

import "fmt"

// Batch and phase states (ISA-88 procedural element states). A batch and
// each of its phases go through the same states.
const (
	StateIdle     = "idle"
	StateRunning  = "running"
	StateHeld     = "held"
	StatePaused   = "paused"
	StateStopping = "stopping"
	StateAborting = "aborting"
	StateComplete = "complete"
	StateStopped  = "stopped"
	StateAborted  = "aborted"
)

// AllStates lists the states in display order.
var AllStates = []string{StateIdle, StateRunning, StateHeld, StatePaused, StateStopping, StateAborting,
	StateComplete, StateStopped, StateAborted}

// Commands an operator (or a program through the API) gives a batch.
const (
	CmdStart   = "start"
	CmdHold    = "hold"
	CmdRestart = "restart"
	CmdPause   = "pause"
	CmdResume  = "resume"
	CmdStop    = "stop"
	CmdAbort   = "abort"
)

// AllCommands lists the commands.
var AllCommands = []string{CmdStart, CmdHold, CmdRestart, CmdPause, CmdResume, CmdStop, CmdAbort}

// Final reports whether a state is an end: nothing moves it any more.
func Final(s string) bool {
	return s == StateComplete || s == StateStopped || s == StateAborted
}

// Active reports whether a batch in this state occupies its units: it has
// started and not ended.
func Active(s string) bool {
	switch s {
	case StateRunning, StateHeld, StatePaused, StateStopping, StateAborting:
		return true
	}
	return false
}

// transitions is the batch state machine: from a state, a command goes to a
// state. Stopping and aborting are transient: the engine ends them (stopped,
// aborted) once the running phases have been brought to their end.
var transitions = map[string]map[string]string{
	StateIdle: {CmdStart: StateRunning, CmdStop: StateStopped, CmdAbort: StateAborted},
	StateRunning: {CmdHold: StateHeld, CmdPause: StatePaused, CmdStop: StateStopping,
		CmdAbort: StateAborting},
	StateHeld:     {CmdRestart: StateRunning, CmdStop: StateStopping, CmdAbort: StateAborting},
	StatePaused:   {CmdResume: StateRunning, CmdHold: StateHeld, CmdStop: StateStopping, CmdAbort: StateAborting},
	StateStopping: {CmdAbort: StateAborting},
}

// Transition is the state a command takes a batch to, or why it cannot.
func Transition(from, cmd string) (string, error) {
	if !validCommand(cmd) {
		return "", fmt.Errorf("unknown command %q: start, hold, restart, pause, resume, stop or abort", cmd)
	}
	to, ok := transitions[from][cmd]
	if !ok {
		return "", fmt.Errorf("a batch %s cannot %s", from, cmd)
	}
	return to, nil
}

// Allowed lists the commands a batch in this state accepts, in display order.
func Allowed(state string) []string {
	out := []string{}
	for _, c := range AllCommands {
		if _, ok := transitions[state][c]; ok {
			out = append(out, c)
		}
	}
	return out
}

func validCommand(c string) bool {
	for _, x := range AllCommands {
		if x == c {
			return true
		}
	}
	return false
}

// Recipe version states: a draft is edited, a version in review waits for
// its approval, an approved version is the only executable one, an
// obsolete one is kept for the batches that ran it.
const (
	VersionDraft    = "draft"
	VersionReview   = "review"
	VersionApproved = "approved"
	VersionObsolete = "obsolete"
)

// Recipe workflow actions.
const (
	ActSubmit   = "submit"
	ActReject   = "reject"
	ActApprove  = "approve"
	ActObsolete = "obsolete"
)

var versionFlow = map[string]map[string]string{
	VersionDraft:    {ActSubmit: VersionReview},
	VersionReview:   {ActReject: VersionDraft, ActApprove: VersionApproved},
	VersionApproved: {ActObsolete: VersionObsolete},
}

// VersionTransition is the state a workflow action takes a version to.
func VersionTransition(from, act string) (string, error) {
	switch act {
	case ActSubmit, ActReject, ActApprove, ActObsolete:
	default:
		return "", fmt.Errorf("unknown action %q: submit, reject, approve or obsolete", act)
	}
	to, ok := versionFlow[from][act]
	if !ok {
		past := map[string]string{ActSubmit: "submitted for review", ActReject: "sent back to draft",
			ActApprove: "approved", ActObsolete: "made obsolete"}[act]
		return "", fmt.Errorf("a version in %s cannot be %s", from, past)
	}
	return to, nil
}
