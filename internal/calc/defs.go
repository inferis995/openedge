package calc

import (
	"fmt"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Triggers of a calculated tag.
const (
	// OnChange: evaluated when one of its inputs changes.
	OnChange = "on_change"
	// Periodic: evaluated every period, whatever its inputs do (an energy
	// total every minute, an average every 15 minutes).
	Periodic = "periodic"
)

// Limits of the timing settings.
const (
	MinPeriod  = 500 * time.Millisecond
	MaxPeriod  = 24 * time.Hour
	MaxRuleFor = 7 * 24 * time.Hour
)

// Definition is a calculated tag as stored.
type Definition struct {
	TagID      int
	OrgID      int
	Expression string
	Bindings   Bindings
	Trigger    string
	PeriodMs   int64
	Enabled    bool
	UpdatedAt  time.Time
}

// RuleDef is a rule as stored.
type RuleDef struct {
	ID             int
	OrgID          int
	Name           string
	Condition      string
	ClearCondition string
	Bindings       Bindings
	Timing         RuleTiming
	Enabled        bool
	UpdatedAt      time.Time
}

// Action kinds of a rule.
const (
	ActionWrite   = "write"
	ActionAlarm   = "alarm"
	ActionNotify  = "notify"
	ActionWebhook = "webhook"
	// ActionFDD: the rule is a fault rule of the FDD module (internal/fdd),
	// which opens and clears the fault. Only the module writes it.
	ActionFDD = "fdd"
	// ActionScene activates a scene of the building automation module
	// (internal/automation): value false deactivates it instead.
	ActionScene = "scene"
)

// ActionSequence starts or aborts a sequence (internal/sequences,
// docs/modules/SEQUENCES.md): sequence_id, command (start, the default, or
// abort). core-api runs it like the other actions.
const ActionSequence = "sequence"

// When an action runs.
const (
	WhenActive  = "active"
	WhenCleared = "cleared"
	WhenBoth    = "both"
)

// Action is one thing a rule does. Which fields count depends on Type:
//
//	write    tag_id, value: written through the platform's write path (the
//	         tag's gateway must accept writes; audited as rule:org-{id})
//	alarm    tag_id (the tag the alarm is filed under), severity, message:
//	         opened when the rule activates, cleared when it clears (When is
//	         ignored)
//	notify   severity, message, channels (email, telegram, slack, teams,
//	         pagerduty; empty for every enabled one)
//	webhook  webhook_id (one of the organization's webhooks; 0 for every
//	         webhook subscribed to rule.active / rule.cleared)
//	scene    scene_id (one of the organization's scenes): activated, or
//	         deactivated when value is false
type Action struct {
	Type      string      `json:"type"`
	When      string      `json:"when,omitempty"`
	TagID     int         `json:"tag_id,omitempty"`
	Value     interface{} `json:"value,omitempty"`
	Severity  string      `json:"severity,omitempty"`
	Message   string      `json:"message,omitempty"`
	Channels  []string    `json:"channels,omitempty"`
	WebhookID int         `json:"webhook_id,omitempty"`
	// SequenceID and Command: a sequence action's.
	SequenceID int    `json:"sequence_id,omitempty"`
	Command    string `json:"command,omitempty"`
	SceneID    int    `json:"scene_id,omitempty"`
}

// RunsOn says whether the action runs on a transition to state.
func (a *Action) RunsOn(state string) bool {
	if a.Type == ActionAlarm || a.Type == ActionFDD {
		return state == StateActive || state == StateCleared
	}
	switch a.When {
	case "", WhenActive:
		return state == StateActive
	case WhenCleared:
		return state == StateCleared
	case WhenBoth:
		return state == StateActive || state == StateCleared
	}
	return false
}

// Severities an alarm or a notification may have.
var Severities = map[string]bool{"info": true, "warning": true, "critical": true, "low": true, "medium": true, "high": true}

// NotificationChannels are the channel names a notify action may pick.
var NotificationChannels = map[string]bool{"email": true, "telegram": true, "slack": true, "teams": true, "pagerduty": true}

// MaxActions is the most actions one rule may have.
const MaxActions = 10

// ValidateAction checks what can be checked of an action without the
// database (the tag and webhook belong to the organization: the caller).
func ValidateAction(a *Action) error {
	a.Type = strings.ToLower(strings.TrimSpace(a.Type))
	a.When = strings.ToLower(strings.TrimSpace(a.When))
	switch a.When {
	case "", WhenActive, WhenCleared, WhenBoth:
	default:
		return fmt.Errorf("when must be active, cleared or both, not %q", a.When)
	}
	if a.Severity != "" && !Severities[strings.ToLower(a.Severity)] {
		return fmt.Errorf("unknown severity %q (info, warning, critical)", a.Severity)
	}
	a.Severity = strings.ToLower(a.Severity)
	if len(a.Message) > 1000 {
		return fmt.Errorf("the message is longer than 1000 characters")
	}
	switch a.Type {
	case ActionFDD:
		return fmt.Errorf("fdd actions belong to the rules the FDD module makes")
	case ActionWrite:
		if a.TagID <= 0 {
			return fmt.Errorf("a write needs the tag to write (tag_id)")
		}
		switch a.Value.(type) {
		case float64, bool, int:
		case nil:
			return fmt.Errorf("a write needs the value to write")
		default:
			return fmt.Errorf("the value to write is a number or true/false")
		}
	case ActionAlarm:
		if a.TagID <= 0 {
			return fmt.Errorf("an alarm is filed under a tag (tag_id)")
		}
	case ActionNotify:
		for _, c := range a.Channels {
			if !NotificationChannels[strings.ToLower(c)] {
				return fmt.Errorf("unknown notification channel %q", c)
			}
		}
	case ActionWebhook:
		if a.WebhookID < 0 {
			return fmt.Errorf("webhook_id is an id")
		}
	case ActionSequence:
		a.Command = strings.ToLower(strings.TrimSpace(a.Command))
		if a.SequenceID <= 0 {
			return fmt.Errorf("a sequence action needs the sequence (sequence_id)")
		}
		if a.Command != "" && a.Command != "start" && a.Command != "abort" {
			return fmt.Errorf("a sequence action's command is start or abort, not %q", a.Command)
		}
	case ActionScene:
		if a.SceneID <= 0 {
			return fmt.Errorf("a scene action needs the scene (scene_id)")
		}
		switch a.Value.(type) {
		case nil, bool:
		default:
			return fmt.Errorf("a scene action's value is true (activate, the default) or false (deactivate)")
		}
	default:
		return fmt.Errorf("unknown action %q (write, alarm, notify, webhook, sequence, scene)", a.Type)
	}
	return nil
}

// ValidateTrigger checks a calculated tag's trigger and period.
func ValidateTrigger(trigger string, periodMs int64) error {
	switch trigger {
	case OnChange:
		if periodMs != 0 {
			return fmt.Errorf("period_ms is for a periodic trigger only")
		}
	case Periodic:
		p := time.Duration(periodMs) * time.Millisecond
		if p < MinPeriod || p > MaxPeriod {
			return fmt.Errorf("period_ms must be between %d and %d", MinPeriod.Milliseconds(), MaxPeriod.Milliseconds())
		}
	default:
		return fmt.Errorf("trigger must be on_change or periodic, not %q", trigger)
	}
	return nil
}

// Topics between core-api and the engine.
const (
	// ReloadTopic: core-api asks the engine to read the definitions again.
	ReloadTopic = "sys/command/calc-reload"
	// RuleEventFilter is what core-api subscribes to for transitions.
	RuleEventFilter = "sys/rules/#"
	// DriverType is the driver type of the gateways that hold calculated tags.
	DriverType = models.CalculatedDriver
)

// RuleEventTopic is where the engine tells core-api a rule of the
// organization moved: the payload names the recorded event (RuleEventMessage).
func RuleEventTopic(orgID int) string { return fmt.Sprintf("sys/rules/%d/event", orgID) }

// RuleEventMessage is the payload on RuleEventTopic. core-api takes the
// event from the database (rule_events), never from the message.
type RuleEventMessage struct {
	EventID int64 `json:"event_id"`
	RuleID  int   `json:"rule_id"`
}

// ValidateTiming checks a rule's for, clear for and throttle.
func ValidateTiming(t RuleTiming) error {
	max := MaxRuleFor.Milliseconds()
	if t.For < 0 || t.For > max || t.ClearFor < 0 || t.ClearFor > max || t.Throttle < 0 || t.Throttle > max {
		return fmt.Errorf("for_ms, clear_for_ms and throttle_ms are between 0 and %d (7 days)", max)
	}
	return nil
}
