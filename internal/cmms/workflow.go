// Package cmms is the maintenance management of the platform (docs/modules/CMMS.md):
// an asset registry linked to the machines, the HVAC units and the resources;
// work orders from alarms, FDD faults, maintenance plans and by hand, with
// their states, priority, assignee, checklist, spare parts, labor and
// photos; plans by calendar, run hours or cycles; MTBF, MTTR and backlog.
// It extends the maintenance module (the maintenance windows) as the
// module cmms, which requires it.
package cmms

import (
	"fmt"
	"time"
)

// States of a work order.
const (
	StatusOpen       = "open"
	StatusAssigned   = "assigned"
	StatusInProgress = "in_progress"
	StatusOnHold     = "on_hold"
	StatusCompleted  = "completed"
	StatusClosed     = "closed"
	StatusCancelled  = "cancelled"
)

// Actions on a work order.
const (
	ActAssign   = "assign"
	ActStart    = "start"
	ActHold     = "hold"
	ActResume   = "resume"
	ActComplete = "complete"
	ActClose    = "close"
	ActReopen   = "reopen"
	ActCancel   = "cancel"
)

// Sources of a work order.
const (
	SourceManual    = "manual"
	SourceAlarm     = "alarm"
	SourceFDD       = "fdd"
	SourceSchedule  = "schedule"
	SourceCondition = "condition"
)

// Priorities, lowest first.
var Priorities = []string{"low", "medium", "high", "urgent"}

// ValidPriority says whether p is a priority.
func ValidPriority(p string) bool {
	for _, x := range Priorities {
		if x == p {
			return true
		}
	}
	return false
}

// PriorityFromSeverity maps an alarm's or a fault's severity to a work
// order's priority.
func PriorityFromSeverity(sev string) string {
	switch sev {
	case "critical", "high":
		return "urgent"
	case "warning", "medium":
		return "high"
	case "low":
		return "low"
	}
	return "medium"
}

// transitions: action → from-state → to-state.
var transitions = map[string]map[string]string{
	ActAssign: {StatusOpen: StatusAssigned, StatusAssigned: StatusAssigned, StatusInProgress: StatusInProgress,
		StatusOnHold: StatusOnHold},
	ActStart:    {StatusOpen: StatusInProgress, StatusAssigned: StatusInProgress},
	ActHold:     {StatusInProgress: StatusOnHold},
	ActResume:   {StatusOnHold: StatusInProgress},
	ActComplete: {StatusInProgress: StatusCompleted},
	ActClose:    {StatusCompleted: StatusClosed},
	ActReopen:   {StatusCompleted: StatusInProgress},
	ActCancel:   {StatusOpen: StatusCancelled, StatusAssigned: StatusCancelled, StatusOnHold: StatusCancelled},
}

// Actions lists the actions in the order a work order meets them.
var Actions = []string{ActAssign, ActStart, ActHold, ActResume, ActComplete, ActClose, ActReopen, ActCancel}

// TransitionError is an action a work order's state does not allow (409).
type TransitionError struct{ Action, From string }

func (e *TransitionError) Error() string {
	return fmt.Sprintf("a work order %s cannot %s", e.From, e.Action)
}

// Next is the state an action leads to from a state.
func Next(from, action string) (string, error) {
	m, ok := transitions[action]
	if !ok {
		return "", fmt.Errorf("unknown action %q", action)
	}
	to, ok := m[from]
	if !ok {
		return "", &TransitionError{Action: action, From: from}
	}
	return to, nil
}

// Allowed lists the actions a state allows.
func Allowed(from string) []string {
	var out []string
	for _, a := range Actions {
		if _, ok := transitions[a][from]; ok {
			out = append(out, a)
		}
	}
	return out
}

// Active says whether a work order still waits for work.
func Active(status string) bool {
	switch status {
	case StatusOpen, StatusAssigned, StatusInProgress, StatusOnHold:
		return true
	}
	return false
}

// Stamps are the times a transition sets: started on the first start,
// completed on completion (cleared on reopen), closed on close.
type Stamps struct {
	StartedAt   *time.Time
	CompletedAt *time.Time
	ClosedAt    *time.Time
}

// Apply works out the stamps after an action at t.
func (s Stamps) Apply(action string, t time.Time) Stamps {
	switch action {
	case ActStart:
		if s.StartedAt == nil {
			s.StartedAt = &t
		}
	case ActComplete:
		s.CompletedAt = &t
		if s.StartedAt == nil {
			s.StartedAt = &t
		}
	case ActReopen:
		s.CompletedAt = nil
	case ActClose:
		s.ClosedAt = &t
	}
	return s
}
