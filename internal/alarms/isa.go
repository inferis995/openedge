package alarms

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// The alarm lifecycle of ISA-18.2 / IEC 62682, mapped onto alarm_events.
//
// An occurrence (one alarm_events row) is active until the process clears
// it (clear_time) and unacknowledged until an operator acknowledges it
// (ack_time). Those two facts give the four states of the core lifecycle:
//
//	UNACK  active, not acknowledged          (status ACTIVE)
//	ACKED  active, acknowledged              (status ACKNOWLEDGED)
//	RTNUN  returned to normal, not acknowledged (status CLEARED, ack_time NULL)
//	NORM   returned to normal and acknowledged, or one that needs no
//	       acknowledgement once cleared      (status CLEARED)
//
// On top of them an alarm POINT (a tag's alarm definition, or a tag's alarm
// of one type when no definition describes it: a rule's, a BACnet device's)
// can be taken off the operator's screen. The occurrence keeps its core
// state and shows the overlay instead, the strongest first:
//
//	OOSRV  out of service: removed by an administrator for maintenance
//	SHLVD  shelved: put aside by an operator for a while, with a reason
//	DSUPR  suppressed by design: the plant state says the alarm means
//	       nothing now (its machine is not running, or a rule says so)
//
// The legacy status column is kept as it was (ACTIVE, ACKNOWLEDGED,
// CLEARED) so that every existing reader and writer keeps working.
const (
	StateNormal        = "NORM"
	StateUnacked       = "UNACK"
	StateAcked         = "ACKED"
	StateRTNUnacked    = "RTNUN"
	StateShelved       = "SHLVD"
	StateSuppressed    = "DSUPR"
	StateOutOfService  = "OOSRV"
	HiddenNone         = ""
	HiddenShelved      = "shelved"
	HiddenDesign       = "design"
	HiddenOutOfService = "out_of_service"
)

// States lists every state, in the order a console shows them.
var States = []string{StateUnacked, StateRTNUnacked, StateAcked, StateShelved, StateSuppressed, StateOutOfService, StateNormal}

// ValidState says whether s is one of States.
func ValidState(s string) bool {
	for _, x := range States {
		if x == s {
			return true
		}
	}
	return false
}

// Transition kinds, as recorded in alarm_transitions and published on the
// namespace (…/_events/alarm, field "transition").
const (
	ActRaise           = "raise"
	ActClear           = "clear"
	ActAck             = "ack"
	ActClose           = "close"
	ActNote            = "note"
	ActShelve          = "shelve"
	ActUnshelve        = "unshelve"
	ActSuppress        = "suppress"
	ActUnsuppress      = "unsuppress"
	ActOutOfService    = "out_of_service"
	ActReturnToService = "return_to_service"
	ActEscalate        = "escalate"
)

// Occurrence is what the lifecycle of one alarm occurrence depends on.
type Occurrence struct {
	Active      bool   // not cleared yet
	Acked       bool   // acknowledged
	AckRequired bool   // a return to normal waits for an acknowledgement
	Hidden      string // HiddenNone, HiddenShelved, HiddenDesign, HiddenOutOfService
}

// State is the occurrence's ISA-18.2 state.
func (o Occurrence) State() string {
	switch o.Hidden {
	case HiddenOutOfService:
		return StateOutOfService
	case HiddenShelved:
		return StateShelved
	case HiddenDesign:
		return StateSuppressed
	}
	return o.CoreState()
}

// CoreState is the state without the overlay: what the operator will see
// when the point is back on the screen.
func (o Occurrence) CoreState() string {
	switch {
	case o.Active && !o.Acked:
		return StateUnacked
	case o.Active:
		return StateAcked
	case !o.Acked && o.AckRequired:
		return StateRTNUnacked
	}
	return StateNormal
}

// Open says whether the occurrence still asks for something: active, or
// back to normal and waiting for its acknowledgement.
func (o Occurrence) Open() bool { return o.CoreState() != StateNormal }

// Errors of the lifecycle.
var (
	ErrNothingToAck   = errors.New("nothing to acknowledge: the alarm is acknowledged already, or back to normal without needing it")
	ErrNotActive      = errors.New("the alarm is not active")
	ErrAlreadyActive  = errors.New("the alarm is active already")
	ErrClosed         = errors.New("the alarm is closed already")
	ErrOutOfService   = errors.New("the alarm is out of service: return it to service first")
	ErrCommentMissing = errors.New("a comment is required to acknowledge this alarm")
	ErrReasonMissing  = errors.New("a reason is required")
	ErrShelveTooLong  = errors.New("shelved for longer than its priority allows")
)

// Apply runs one transition of the core lifecycle (raise, clear, ack,
// close). The overlays (shelve, suppress, out of service) belong to the
// point and are worked out by Overlay.
func Apply(o Occurrence, action string) (Occurrence, error) {
	switch action {
	case ActRaise:
		if o.Active {
			return o, ErrAlreadyActive
		}
		o.Active, o.Acked = true, false
	case ActClear:
		if !o.Active {
			return o, ErrNotActive
		}
		o.Active = false
	case ActAck:
		if o.Hidden == HiddenOutOfService {
			return o, ErrOutOfService
		}
		if o.Acked || (!o.Active && !o.AckRequired) {
			return o, ErrNothingToAck
		}
		o.Acked = true
	case ActClose:
		// An operator closes an occurrence the process will not clear (its
		// rule was deleted, its device is gone): it ends, acknowledged.
		if !o.Open() {
			return o, ErrClosed
		}
		o.Active, o.Acked = false, true
	default:
		return o, fmt.Errorf("unknown transition %q", action)
	}
	return o, nil
}

// Overlay is what hides a point: out of service beats shelved beats
// suppressed by design.
func Overlay(outOfService, shelved, suppressed bool) string {
	switch {
	case outOfService:
		return HiddenOutOfService
	case shelved:
		return HiddenShelved
	case suppressed:
		return HiddenDesign
	}
	return HiddenNone
}

// Priorities, ISA-18.2 style: 1 is the most urgent.
const (
	PriorityCritical = 1
	PriorityHigh     = 2
	PriorityMedium   = 3
	PriorityLow      = 4
)

// PriorityFromSeverity is the priority of an alarm whose definition sets
// none: critical 1, high 2, warning (medium) 3, info (low) 4.
func PriorityFromSeverity(severity string) int {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical", "urgent", "emergency":
		return PriorityCritical
	case "high", "major":
		return PriorityHigh
	case "warning", "medium", "minor":
		return PriorityMedium
	}
	return PriorityLow
}

// ValidPriority says whether p is 1 to 4.
func ValidPriority(p int) bool { return p >= PriorityCritical && p <= PriorityLow }

// PriorityName is the word for a priority.
func PriorityName(p int) string {
	switch p {
	case PriorityCritical:
		return "critical"
	case PriorityHigh:
		return "high"
	case PriorityMedium:
		return "medium"
	}
	return "low"
}

// Settings are an organization's alarm-management choices. Zero values are
// filled from DefaultSettings by Normalize.
type Settings struct {
	// AckCommentPriorities: acknowledging an alarm of these priorities needs
	// a comment (a definition can ask for one whatever its priority).
	AckCommentPriorities []int `json:"ack_comment_priorities"`
	// RTNAckRequired: an alarm back to normal stays on the console until it
	// is acknowledged (ISA-18.2's RTNUN). Off, it just ends.
	RTNAckRequired bool `json:"rtn_ack_required"`
	// ResponseTargetsS: seconds to acknowledge, by priority ("1".."4").
	ResponseTargetsS map[string]int `json:"response_targets_s"`
	// MaxShelveMinutes: the longest an alarm of each priority may be shelved.
	MaxShelveMinutes map[string]int `json:"max_shelve_minutes"`
	// KPI thresholds.
	FloodThreshold    int `json:"flood_threshold"`    // more alarms than this in 10 minutes is a flood
	StaleHours        int `json:"stale_hours"`        // active longer than this is stale
	ChatterCount      int `json:"chatter_count"`      // this many activations…
	ChatterWindowS    int `json:"chatter_window_s"`   // …within this many seconds is chattering
	FleetingSeconds   int `json:"fleeting_seconds"`   // cleared within this many seconds is fleeting
	OperatorPositions int `json:"operator_positions"` // operator consoles the rates are divided by
}

// DefaultSettings are the values of an organization that set none: the
// figures ISA-18.2 and EEMUA 191 use as references.
func DefaultSettings() Settings {
	return Settings{
		AckCommentPriorities: []int{},
		RTNAckRequired:       true,
		ResponseTargetsS:     map[string]int{"1": 300, "2": 900, "3": 1800, "4": 3600},
		MaxShelveMinutes:     map[string]int{"1": 60, "2": 240, "3": 480, "4": 1440},
		FloodThreshold:       10,
		StaleHours:           24,
		ChatterCount:         3,
		ChatterWindowS:       60,
		FleetingSeconds:      2,
		OperatorPositions:    1,
	}
}

// Normalize fills what is missing from the defaults.
func (s *Settings) Normalize() {
	d := DefaultSettings()
	if s.AckCommentPriorities == nil {
		s.AckCommentPriorities = []int{}
	}
	if s.ResponseTargetsS == nil {
		s.ResponseTargetsS = map[string]int{}
	}
	if s.MaxShelveMinutes == nil {
		s.MaxShelveMinutes = map[string]int{}
	}
	for k, v := range d.ResponseTargetsS {
		if s.ResponseTargetsS[k] <= 0 {
			s.ResponseTargetsS[k] = v
		}
	}
	for k, v := range d.MaxShelveMinutes {
		if s.MaxShelveMinutes[k] <= 0 {
			s.MaxShelveMinutes[k] = v
		}
	}
	def := func(p *int, v int) {
		if *p <= 0 {
			*p = v
		}
	}
	def(&s.FloodThreshold, d.FloodThreshold)
	def(&s.StaleHours, d.StaleHours)
	def(&s.ChatterCount, d.ChatterCount)
	def(&s.ChatterWindowS, d.ChatterWindowS)
	def(&s.FleetingSeconds, d.FleetingSeconds)
	def(&s.OperatorPositions, d.OperatorPositions)
}

// Validate checks the values a person can set.
func (s *Settings) Validate() error {
	for _, p := range s.AckCommentPriorities {
		if !ValidPriority(p) {
			return fmt.Errorf("ack_comment_priorities: %d is not a priority (1 to 4)", p)
		}
	}
	if !byPriority(s.ResponseTargetsS, 7*24*3600) {
		return fmt.Errorf("response_targets_s: priorities 1 to 4, at most a week")
	}
	if !byPriority(s.MaxShelveMinutes, 30*24*60) {
		return fmt.Errorf("max_shelve_minutes: priorities 1 to 4, at most 30 days")
	}
	for _, x := range []struct{ v, max int }{
		{s.FloodThreshold, 10000}, {s.StaleHours, 24 * 365}, {s.ChatterCount, 1000}, {s.ChatterWindowS, 86400},
		{s.FleetingSeconds, 3600}, {s.OperatorPositions, 1000},
	} {
		if x.v > x.max {
			return fmt.Errorf("a KPI threshold is out of range")
		}
	}
	return nil
}

// byPriority: the keys are priorities "1" to "4", the values 0 to max.
func byPriority(m map[string]int, max int) bool {
	for k, v := range m {
		if len(k) != 1 || k < "1" || k > "4" || v < 0 || v > max {
			return false
		}
	}
	return true
}

// CommentRequired says whether acknowledging an alarm of this priority, of
// a definition that asks for one or not, needs a comment.
func (s *Settings) CommentRequired(priority int, definitionAsks bool) bool {
	if definitionAsks {
		return true
	}
	for _, p := range s.AckCommentPriorities {
		if p == priority {
			return true
		}
	}
	return false
}

// ResponseTarget is the time an alarm of this priority should be
// acknowledged within; a definition's own target wins.
func (s *Settings) ResponseTarget(priority int, own *int) time.Duration {
	if own != nil && *own > 0 {
		return time.Duration(*own) * time.Second
	}
	return time.Duration(s.ResponseTargetsS[fmt.Sprint(priority)]) * time.Second
}

// MaxShelve is the longest an alarm of this priority may be shelved.
func (s *Settings) MaxShelve(priority int) time.Duration {
	return time.Duration(s.MaxShelveMinutes[fmt.Sprint(priority)]) * time.Minute
}

// CheckShelve validates a shelving request: a reason, a positive duration
// within the priority's maximum.
func (s *Settings) CheckShelve(priority int, d time.Duration, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return ErrReasonMissing
	}
	if d <= 0 {
		return fmt.Errorf("shelve for a positive time")
	}
	if max := s.MaxShelve(priority); max > 0 && d > max {
		return fmt.Errorf("%w: priority %d at most %s", ErrShelveTooLong, priority, max)
	}
	return nil
}

// PointKey names an alarm point: its definition, or the tag and alarm type
// of an alarm no definition describes.
func PointKey(tagID int, definitionID *int, alarmType string) string {
	if definitionID != nil && *definitionID > 0 {
		return fmt.Sprintf("d%d", *definitionID)
	}
	return fmt.Sprintf("t%d:%s", tagID, alarmType)
}
