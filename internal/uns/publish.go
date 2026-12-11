package uns

import (
	"encoding/json"
	"fmt"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Publisher is the part of an MQTT client this package publishes with
// (internal/mqtt.Client satisfies it).
type Publisher interface {
	PublishWithQoS(topic string, payload interface{}, qos byte, retained bool) error
}

// ValueQoS is the QoS of values, metadata and events.
const ValueQoS = 1

// PublishValue publishes a measure's value on its topic, retained: a client
// that connects later reads every measure's current value at once, without
// waiting for it to change.
//
// The payload is the platform's TagPayload — tag_id, org_id, v, ts, q, eu —
// so every consumer keeps reading it as before.
func PublishValue(p Publisher, topic string, v models.TagPayload) error {
	if topic == "" {
		return fmt.Errorf("uns: tag %d has no topic yet", v.TagID)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return p.PublishWithQoS(topic, string(b), ValueQoS, true)
}

// Clear removes a retained topic: an empty retained payload is how MQTT
// deletes one.
func Clear(p Publisher, topic string) error {
	return p.PublishWithQoS(topic, "", ValueQoS, true)
}

// PublishRetained publishes a retained JSON document (metadata).
func PublishRetained(p Publisher, topic string, doc []byte) error {
	return p.PublishWithQoS(topic, string(doc), ValueQoS, true)
}

// PublishEvent publishes an event: not retained, an event is news, not state
// (a client that connects later learns the current state from the values,
// and the history of events from the platform).
func PublishEvent(p Publisher, topic string, payload interface{}) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return p.PublishWithQoS(topic, string(b), ValueQoS, false)
}

// AlarmEvent is the payload of …/_events/alarm: one transition of one alarm.
type AlarmEvent struct {
	EventID   int      `json:"event_id,omitempty"`
	TagID     int      `json:"tag_id"`
	Measure   string   `json:"measure,omitempty"`
	Status    string   `json:"status"` // ACTIVE, CLEARED, ACKNOWLEDGED
	Previous  string   `json:"previous,omitempty"`
	AlarmType string   `json:"alarm_type,omitempty"`
	Severity  string   `json:"severity,omitempty"`
	Message   string   `json:"message,omitempty"`
	Value     *float64 `json:"value,omitempty"`
	Threshold *float64 `json:"threshold,omitempty"`
	By        string   `json:"by,omitempty"`
	Ts        int64    `json:"ts"`

	// The alarm workflow (ISA-18.2, docs/modules/ALARMS.md), added to the fields
	// above: status keeps its old values for whoever reads them.
	// State and PreviousState: NORM, UNACK, ACKED, RTNUN, SHLVD, DSUPR, OOSRV.
	State         string `json:"state,omitempty"`
	PreviousState string `json:"previous_state,omitempty"`
	// Transition: raise, clear, ack, close, shelve, unshelve, suppress,
	// unsuppress, out_of_service, return_to_service, escalate.
	Transition      string `json:"transition,omitempty"`
	Priority        int    `json:"priority,omitempty"`
	Comment         string `json:"comment,omitempty"`
	Until           int64  `json:"until,omitempty"` // a shelf's end, ms
	EscalationLevel int    `json:"escalation_level,omitempty"`
	DefinitionID    int    `json:"definition_id,omitempty"`
}
