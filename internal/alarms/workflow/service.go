// Package workflow is the alarm management of ISA-18.2 / IEC 62682 on top
// of the alarms the drivers, the rules and the BACnet devices raise
// (docs/modules/ALARMS.md): acknowledgement with comments, shelving, out of
// service, suppression by design, escalation, on-call schedules and the
// performance figures. internal/alarms holds the rules (the state machine,
// the escalation timing, the rotations, the KPIs); this package keeps them in
// the database and runs them. Every query is scoped by organization.
//
// It runs in core-api: the handlers call the Service, core-api's alarm
// pipeline (handleAlarmEvent) tells it of every raise and clear, and its
// Worker expires shelves, judges suppression and sends the escalations on
// the active server.
package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
)

// Transition is one change of an alarm, as published on the Unified
// Namespace (…/_events/alarm), the WebSocket and the webhooks.
type Transition struct {
	OrgID        int
	EventID      int // 0: a point with no occurrence open (shelved while normal)
	TagID        int
	DefinitionID *int
	Action       string // alarms.Act*
	State        string // ISA-18.2 state after the transition
	Previous     string // before
	Status       string // the row's legacy status (ACTIVE, ACKNOWLEDGED, CLEARED); NORMAL for a point
	AlarmType    string
	Severity     string
	Message      string
	Priority     int
	Value        *float64
	By           string
	Comment      string
	Until        *time.Time
	Level        int
	At           time.Time
}

// Announcement is an alarm that comes onto the operator's screen later than
// it was raised (its point unshelved, returned to service or no longer
// suppressed while it is still active): the channels hear of it then.
type Announcement struct {
	OrgID        int
	EventID      int
	DefinitionID *int
	TagAlias     string
	Severity     string
	Message      string
	Value        float64
	At           time.Time
}

// Notifier sends what an escalation level says.
type Notifier interface {
	Email(ctx context.Context, to []string, subject, body string) error
	// Channels sends to the organization's notification channels by name
	// (slack, telegram, …).
	Channels(ctx context.Context, channels []string, m *EscalationMessage) error
	// Push sends to the phones of these users (the Web Push of the mobile
	// app, docs/modules/MOBILE.md); nothing when push is off.
	Push(ctx context.Context, userIDs []int, m *EscalationMessage) error
}

// EscalationMessage is an escalation level's notification.
type EscalationMessage struct {
	OrgID        int
	EventID      int
	DefinitionID int
	Level        int
	Cycle        int
	Policy       string
	TagAlias     string
	Severity     string
	Priority     int
	Message      string
	Value        float64
	RaisedAt     time.Time
	Subject      string
	Body         string
}

// Service is the alarm workflow of the platform.
type Service struct {
	DB *sql.DB
	// Now is the clock (tests replace it).
	Now func() time.Time
	// Publish is told of every transition.
	Publish func(*Transition)
	// Announce is told of an alarm that comes onto the screen late.
	Announce func(Announcement)
	// Notify sends the escalations; nil: they are recorded and not sent.
	Notify Notifier
	// MachineState says what a machine is doing now (running, stopped,
	// setup, …); ok is false when nobody knows.
	MachineState func(orgID, assetID int) (state string, ok bool)

	kick chan struct{}
}

// New makes a service on db.
func New(db *sql.DB) *Service {
	return &Service{DB: db, Now: time.Now, kick: make(chan struct{}, 1)}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// wake asks the worker to look at the escalations now.
func (s *Service) wake() {
	if s.kick == nil {
		return
	}
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (s *Service) publish(t *Transition) {
	if s.Publish != nil {
		s.Publish(t)
	}
}

// Errors the handlers turn into answers.
var (
	ErrNotFound = errors.New("alarm not found")
	ErrInvalid  = errors.New("invalid request")
)

// Coded is an error with the code the API answers with.
type Coded struct {
	Code string
	Err  error
}

func (c *Coded) Error() string { return c.Err.Error() }
func (c *Coded) Unwrap() error { return c.Err }

func coded(code string, err error) error { return &Coded{Code: code, Err: err} }

// CodeOf is the API code of an error ("" for none).
func CodeOf(err error) string {
	var c *Coded
	if errors.As(err, &c) {
		return c.Code
	}
	switch {
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, alarms.ErrCommentMissing):
		return "comment_required"
	case errors.Is(err, alarms.ErrNothingToAck):
		return "nothing_to_acknowledge"
	case errors.Is(err, alarms.ErrOutOfService):
		return "out_of_service"
	case errors.Is(err, alarms.ErrShelveTooLong):
		return "shelve_too_long"
	case errors.Is(err, alarms.ErrReasonMissing):
		return "reason_required"
	case errors.Is(err, alarms.ErrClosed):
		return "closed"
	}
	return ""
}

// orgJoin is how an alarm reaches its organization: gateways have none.
const orgJoin = `
	JOIN tags t ON t.id = e.tag_id
	JOIN gateways g ON g.id = t.gateway_id
	JOIN areas a ON a.id = g.area_id
	JOIN sites s ON s.id = a.site_id`

// openCond: an occurrence that still asks for something.
const openCond = `(e.clear_time IS NULL OR (e.ack_time IS NULL AND e.ack_required))`

// event is one alarm_events row with what the workflow needs of it.
type event struct {
	ID, TagID, OrgID    int
	DefinitionID        *int
	Status, AlarmType   string
	Severity, Message   string
	Value               *float64
	Raised              time.Time
	Cleared, Acked      *time.Time
	AckUser, AckComment string
	Priority            int
	AckRequired         bool
	Hidden              string
	Annunciated         bool
	Alias               string
	DefComment          bool
	DefResponse         *int
	DefPolicy           *int
}

func (e *event) occ() alarms.Occurrence {
	return alarms.Occurrence{Active: e.Cleared == nil, Acked: e.Acked != nil, AckRequired: e.AckRequired, Hidden: e.Hidden}
}

func (e *event) transition(action, previous, by, comment string, at time.Time) Transition {
	return Transition{OrgID: e.OrgID, EventID: e.ID, TagID: e.TagID, DefinitionID: e.DefinitionID, Action: action,
		State: e.occ().State(), Previous: previous, Status: e.Status, AlarmType: e.AlarmType, Severity: e.Severity,
		Message: e.Message, Priority: e.Priority, Value: e.Value, By: by, Comment: comment, At: at}
}

type querier interface {
	QueryRowContext(ctx context.Context, q string, args ...interface{}) *sql.Row
	QueryContext(ctx context.Context, q string, args ...interface{}) (*sql.Rows, error)
	ExecContext(ctx context.Context, q string, args ...interface{}) (sql.Result, error)
}

const eventSelect = `
	SELECT e.id, e.tag_id, s.org_id, e.definition_id, e.status, e.alarm_type, e.severity, COALESCE(e.message, ''),
	       e.value_at_trigger, e.trigger_time, e.clear_time, e.ack_time, COALESCE(e.bg_ack_user, ''), COALESCE(e.ack_comment, ''),
	       COALESCE(e.priority, 4), e.ack_required, e.hidden_by, e.annunciated, t.alias,
	       COALESCE(d.ack_comment_required, FALSE), d.response_time_s, d.escalation_policy_id
	FROM alarm_events e` + orgJoin + `
	LEFT JOIN alarm_definitions d ON d.id = e.definition_id`

func scanEvent(row interface{ Scan(...interface{}) error }) (*event, error) {
	var e event
	var def, resp, pol sql.NullInt64
	var val sql.NullFloat64
	var cleared, acked sql.NullTime
	if err := row.Scan(&e.ID, &e.TagID, &e.OrgID, &def, &e.Status, &e.AlarmType, &e.Severity, &e.Message,
		&val, &e.Raised, &cleared, &acked, &e.AckUser, &e.AckComment,
		&e.Priority, &e.AckRequired, &e.Hidden, &e.Annunciated, &e.Alias,
		&e.DefComment, &resp, &pol); err != nil {
		return nil, err
	}
	if def.Valid {
		v := int(def.Int64)
		e.DefinitionID = &v
	}
	if resp.Valid {
		v := int(resp.Int64)
		e.DefResponse = &v
	}
	if pol.Valid {
		v := int(pol.Int64)
		e.DefPolicy = &v
	}
	if val.Valid {
		e.Value = &val.Float64
	}
	if cleared.Valid {
		e.Cleared = &cleared.Time
	}
	if acked.Valid {
		e.Acked = &acked.Time
	}
	return &e, nil
}

// loadEvent reads an occurrence; org 0 is the platform's own calls.
func loadEvent(ctx context.Context, q querier, org, id int) (*event, error) {
	e, err := scanEvent(q.QueryRowContext(ctx, eventSelect+` WHERE e.id = $1 AND ($2 = 0 OR s.org_id = $2)`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return e, err
}

// record writes a transition to the log.
func record(ctx context.Context, q querier, t *Transition, detail interface{}) {
	var d []byte
	if detail != nil {
		d, _ = json.Marshal(detail)
	}
	var event, tag interface{}
	if t.EventID > 0 {
		event = t.EventID
	}
	if t.TagID > 0 {
		tag = t.TagID
	}
	if _, err := q.ExecContext(ctx, `
		INSERT INTO alarm_transitions (org_id, event_id, tag_id, definition_id, alarm_type, action, from_state, to_state, by, comment, detail, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		t.OrgID, event, tag, t.DefinitionID, t.AlarmType, t.Action, t.Previous, t.State, t.By, t.Comment, nullJSON(d), t.At); err != nil {
		log.Printf("[ALARM-WF] recording %s of alarm %d: %v", t.Action, t.EventID, err)
	}
}

func nullJSON(b []byte) interface{} {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

// Settings reads an organization's settings, with the defaults filled in.
func (s *Service) Settings(ctx context.Context, org int) (alarms.Settings, error) {
	var raw []byte
	st := alarms.DefaultSettings()
	err := s.DB.QueryRowContext(ctx, `SELECT settings FROM alarm_settings WHERE org_id = $1`, org).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return st, err
	}
	if len(raw) > 0 {
		if jerr := json.Unmarshal(raw, &st); jerr != nil {
			log.Printf("[ALARM-WF] settings of organization %d: %v", org, jerr)
		}
	}
	st.Normalize()
	return st, nil
}

// SaveSettings stores an organization's settings.
func (s *Service) SaveSettings(ctx context.Context, org int, st *alarms.Settings, by string) (*alarms.Settings, error) {
	if err := st.Validate(); err != nil {
		return nil, coded("invalid_settings", err)
	}
	st.Normalize()
	raw, _ := json.Marshal(st)
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO alarm_settings (org_id, settings, updated_by, updated_at) VALUES ($1, $2, $3, NOW())
		ON CONFLICT (org_id) DO UPDATE SET settings = EXCLUDED.settings, updated_by = EXCLUDED.updated_by, updated_at = NOW()`,
		org, string(raw), by)
	return st, err
}

// tagOrg is the organization of a tag (0 when it has none).
func tagOrg(ctx context.Context, q querier, tagID int) int {
	var org int
	_ = q.QueryRowContext(ctx, `SELECT s.org_id FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE t.id = $1`, tagID).Scan(&org)
	return org
}

func fmtPriority(p int) string { return fmt.Sprintf("P%d", p) }
