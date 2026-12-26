package models

import (
	"encoding/json"
	"time"
)

// AlarmDefinition represents a configured alarm rule for a tag
type AlarmDefinition struct {
	ID    int `json:"id" db:"id"`
	TagID int `json:"tag_id" db:"tag_id"`
	// AlarmType is either a value rule — 'bool_true', 'bool_false', 'high',
	// 'low', 'high_high', 'low_low' — judged against each incoming reading, or
	// a health rule — 'comm_loss', 'frozen' — judged on the clock because what
	// triggers it is the absence of a reading, or of a change. Health rules
	// carry no threshold and read DelaySeconds as their timeout.
	AlarmType    string    `json:"alarm_type" db:"alarm_type"`
	Threshold    *float64  `json:"threshold" db:"threshold"`         // Nil for boolean
	Deadband     float64   `json:"deadband" db:"deadband"`           // To prevent chattering
	DelaySeconds int       `json:"delay_seconds" db:"delay_seconds"` // Wait seconds before trigger
	Severity     string    `json:"severity" db:"severity"`           // 'info', 'warning', 'critical'
	Message      string    `json:"message" db:"message"`             // Custom message
	Enabled      bool      `json:"enabled" db:"enabled"`             // Is the rule active?
	CreatedAt    time.Time `json:"created_at" db:"created_at"`
	UpdatedAt    time.Time `json:"updated_at" db:"updated_at"`

	// The rationalization of the alarm (ISA-18.2's master alarm database,
	// docs/modules/ALARMS.md). All optional: the drivers judge an alarm without them.
	Priority           *int   `json:"priority,omitempty"` // 1 critical … 4 low; nil: from the severity
	Cause              string `json:"cause,omitempty"`
	Consequence        string `json:"consequence,omitempty"`
	CorrectiveAction   string `json:"corrective_action,omitempty"`
	ResponseTimeS      *int   `json:"response_time_s,omitempty"` // to acknowledge; nil: the priority's
	AckCommentRequired bool   `json:"ack_comment_required,omitempty"`
	EscalationPolicyID *int   `json:"escalation_policy_id,omitempty"`
	// Suppressed by design while its machine is not running, or while a
	// rule (internal/calc) is active.
	SuppressWhenNotRunning bool `json:"suppress_when_not_running,omitempty"`
	SuppressRuleID         *int `json:"suppress_rule_id,omitempty"`
}

// UnmarshalJSON takes an alarm that does not say whether it is enabled as
// enabled: who defines one wants it to ring.
func (d *AlarmDefinition) UnmarshalJSON(b []byte) error {
	type plain AlarmDefinition
	p := plain{Enabled: true}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*d = AlarmDefinition(p)
	return nil
}

// AlarmEvent represents an active or historical alarm instance
type AlarmEvent struct {
	ID             int        `json:"id" db:"id"`
	TagID          int        `json:"tag_id" db:"tag_id"`
	DefinitionID   *int       `json:"definition_id,omitempty" db:"definition_id"` // Nil if def was deleted
	Status         string     `json:"status" db:"status"`                         // 'ACTIVE', 'ACKNOWLEDGED', 'CLEARED'
	AlarmType      string     `json:"alarm_type" db:"alarm_type"`
	Severity       string     `json:"severity" db:"severity"`
	Message        string     `json:"message" db:"message"`
	ValueAtTrigger *float64   `json:"value_at_trigger,omitempty" db:"value_at_trigger"`
	TriggerTime    time.Time  `json:"trigger_time" db:"trigger_time"`
	ClearTime      *time.Time `json:"clear_time,omitempty" db:"clear_time"` // Nil if still active
	BgAckUser      *string    `json:"bg_ack_user,omitempty" db:"bg_ack_user"`
	AckTime        *time.Time `json:"ack_time,omitempty" db:"ack_time"` // Nil if unacknowledged
	// The tag's alias, else its address; filled by the active-alarm list.
	TagName string `json:"tag_name,omitempty" db:"-"`
}
