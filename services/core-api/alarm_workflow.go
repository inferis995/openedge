package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/alarms/workflow"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/notifications"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// alarmFlow is the alarm management of ISA-18.2 (internal/alarms/workflow,
// docs/modules/ALARMS.md): handleAlarmEvent tells it of every raise and clear, the
// API acknowledges, shelves and escalates through it.
var alarmFlow *workflow.Service

// alarmRedis carries the alarm transitions to the screens (the realtime
// WebSocket's channel). nil without Redis.
var alarmRedis *redis.Client

// startAlarmWorkflow wires the workflow to the namespace, the WebSocket,
// the webhooks and the notification channels, and starts its worker. The
// worker runs on the active server only, observed (never taken: core-api
// must not compete with driver-manager for the role).
func startAlarmWorkflow(db *sql.DB, rc *redis.Client, node *cluster.Node) *workflow.Service {
	alarmRedis = rc
	f := workflow.New(db)
	f.Publish = func(t *workflow.Transition) { publishWorkflowTransition(db, t) }
	f.Announce = func(a workflow.Announcement) {
		if notifDispatcher == nil {
			return
		}
		ev := notifications.Event{AlarmID: a.EventID, TagAlias: a.TagAlias, Severity: a.Severity, Status: "ACTIVE",
			Value: a.Value, Description: a.Message, OccurredAt: a.At.UTC(), OrgID: a.OrgID}
		if a.DefinitionID != nil {
			ev.DefinitionID = *a.DefinitionID
		}
		notifDispatcher.Dispatch(ev)
	}
	f.Notify = alarmNotifier{db: db}
	f.MachineState = func(org, asset int) (string, bool) {
		if m := machineEventsNow(); m != nil {
			if st, ok := m.current(asset); ok && st.State != "" {
				return st.State, st.State != "unknown"
			}
		}
		var st string
		if db.QueryRowContext(context.Background(), `SELECT state FROM uns_machine_states WHERE asset_id = $1 AND org_id = $2`,
			asset, org).Scan(&st) == nil {
			return st, true
		}
		return "", false
	}
	alarmFlow = f
	handlers.AlarmWorkflow = f
	w := &workflow.Worker{Service: f, Active: func(ctx context.Context) bool {
		if node == nil {
			return true
		}
		role, err := node.Observe(ctx)
		return err == nil && role != cluster.Standby
	}}
	bg.Loop(context.Background(), "alarm workflow", w.Run)
	watchMissedAlarms(db, w.Active)
	return f
}

// alarmNotifier sends an escalation level: email through the platform's
// SMTP relay, the rest through the notification channels.
type alarmNotifier struct{ db *sql.DB }

func (n alarmNotifier) Email(ctx context.Context, to []string, subject, body string) error {
	if notifDispatcher != nil {
		return notifDispatcher.Mail(ctx, to, subject, body)
	}
	return notifications.SendMail(ctx, n.db, to, subject, body, nil)
}

func (n alarmNotifier) Channels(ctx context.Context, channels []string, m *workflow.EscalationMessage) error {
	if notifDispatcher == nil {
		return fmt.Errorf("no notification channels")
	}
	return notifDispatcher.Escalate(ctx, &notifications.Event{AlarmID: m.EventID, DefinitionID: m.DefinitionID, TagAlias: m.TagAlias,
		Severity: m.Severity, Status: "ACTIVE", Value: m.Value, OccurredAt: m.RaisedAt.UTC(), OrgID: m.OrgID, Channels: channels,
		Description: fmt.Sprintf("Escalation level %d (%s, P%d): %s", m.Level, m.Policy, m.Priority, m.Message)})
}

// Push sends an escalation to the phones of these users. Push off (no
// ENCRYPTION_KEY, or switched off) is no error: the escalation has gone by
// email already.
func (n alarmNotifier) Push(ctx context.Context, userIDs []int, m *workflow.EscalationMessage) error {
	if notifDispatcher == nil {
		return nil
	}
	err := notifDispatcher.Escalate(ctx, &notifications.Event{AlarmID: m.EventID, DefinitionID: m.DefinitionID, TagAlias: m.TagAlias,
		Severity: m.Severity, Status: "ACTIVE", Value: m.Value, OccurredAt: m.RaisedAt.UTC(), OrgID: m.OrgID,
		Channels: []string{"push"}, UserIDs: userIDs,
		Description: fmt.Sprintf("Escalation level %d (%s, P%d): %s", m.Level, m.Policy, m.Priority, m.Message)})
	if err != nil && strings.Contains(err.Error(), "not configured") {
		return nil
	}
	return err
}

// legacyPrevious is the old "previous" field of …/_events/alarm.
func legacyPrevious(t *workflow.Transition) string {
	switch t.Action {
	case alarms.ActRaise:
		return "NORMAL"
	case alarms.ActClear, alarms.ActAck, alarms.ActClose:
		return "ACTIVE"
	}
	return t.Status
}

// publishWorkflowTransition sends a transition to the namespace (under the
// machine of the alarm's tag), to the organization's screens (the realtime
// WebSocket, as {"kind": "alarm", …}) and to the webhooks.
func publishWorkflowTransition(db *sql.DB, t *workflow.Transition) {
	ev := &uns.AlarmEvent{EventID: t.EventID, TagID: t.TagID, Status: t.Status, Previous: legacyPrevious(t),
		AlarmType: t.AlarmType, Severity: t.Severity, Message: t.Message, Value: t.Value, By: t.By, Ts: t.At.UnixMilli(),
		State: t.State, PreviousState: t.Previous, Transition: t.Action, Priority: t.Priority, Comment: t.Comment,
		EscalationLevel: t.Level}
	if t.DefinitionID != nil {
		ev.DefinitionID = *t.DefinitionID
	}
	if t.Until != nil {
		ev.Until = t.Until.UnixMilli()
	}
	if ev.Ts == 0 {
		ev.Ts = time.Now().UnixMilli()
	}
	publishAlarmTransition(t.OrgID, ev)
	publishAlarmRealtime(t.OrgID, ev)
	hook := map[string]string{
		alarms.ActAck: "alarm.acknowledged", alarms.ActShelve: "alarm.shelved", alarms.ActOutOfService: "alarm.shelved",
		alarms.ActUnshelve: "alarm.unshelved", alarms.ActReturnToService: "alarm.unshelved", alarms.ActEscalate: "alarm.escalated",
	}[t.Action]
	if hook != "" {
		payload := map[string]interface{}{
			"alarm_id": t.EventID, "tag_id": t.TagID, "state": t.State, "previous_state": t.Previous, "transition": t.Action,
			"priority": t.Priority, "severity": t.Severity, "message": t.Message, "by": t.By, "comment": t.Comment,
			"escalation_level": t.Level, "occurred_at": t.At.UTC(),
		}
		bg.Go("webhook", func() { handlers.DeliverWebhookEvent(db, t.OrgID, hook, payload) })
	}
}

// publishAlarmRealtime sends an alarm transition to the organization's
// screens on the realtime WebSocket, as {"kind": "alarm", …} next to the
// tag values (which carry no kind).
func publishAlarmRealtime(orgID int, ev *uns.AlarmEvent) {
	if alarmRedis == nil || orgID <= 0 {
		return
	}
	b, _ := json.Marshal(ev)
	var m map[string]interface{}
	_ = json.Unmarshal(b, &m)
	m["kind"] = "alarm"
	msg, _ := json.Marshal(m)
	if err := alarmRedis.Publish(fmt.Sprintf("realtime_updates:%d", orgID), string(msg)); err != nil {
		log.Printf("[ALARM-WF] realtime: %v", err)
	}
}
