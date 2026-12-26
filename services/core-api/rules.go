package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/notifications"
)

// The actions of the rules (internal/calc, docs/modules/CALCULATED_TAGS.md).
//
// engine-historian judges the rules and records every transition in
// rule_events; core-api carries out the actions, with what only it has: the
// write path with its checks and its audit, the alarm fan-out (notifications,
// webhooks, the namespace event), the notification channels, the webhooks.
//
// A transition is claimed once (handled_at), whichever way it arrives: the
// message the engine publishes on sys/rules/{org}/event, or the sweep that
// picks up what a message did not bring (core-api restarting). Past
// ruleActionMaxAge a transition is not acted on any more — a setpoint written
// minutes late is worse than one not written — and is marked expired.

const ruleActionMaxAge = 2 * time.Minute

// ruleOutcome is what one action did, kept in rule_events.outcome.
type ruleOutcome struct {
	Type   string `json:"type"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// startRuleActions subscribes to the engine's transitions and sweeps the
// ones a message did not bring.
func startRuleActions(db *sql.DB, mqttClient *mqtt.Client) {
	_ = mqttClient.Subscribe(calc.RuleEventFilter, func(topic string, payload []byte) {
		// sys/rules/{org}/event
		parts := strings.Split(topic, "/")
		if len(parts) != 4 || parts[3] != "event" {
			return
		}
		org, err := strconv.Atoi(parts[2])
		if err != nil || org <= 0 {
			return
		}
		var m calc.RuleEventMessage
		if json.Unmarshal(payload, &m) != nil || m.EventID <= 0 {
			return
		}
		bg.Go("rule action", func() { runRuleEvent(db, mqttClient, org, m.EventID) })
	})
	bg.Loop(context.Background(), "rule actions", func(context.Context) {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for range t.C {
			sweepRuleEvents(db, mqttClient)
		}
	})
}

// sweepRuleEvents acts on the transitions no message brought, and expires
// the ones too old to act on.
func sweepRuleEvents(db *sql.DB, mqttClient *mqtt.Client) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, _ = db.ExecContext(ctx, `
		UPDATE rule_events SET handled_at = now(), outcome = '[{"type":"expired","ok":false,"detail":"not acted on in time"}]'
		WHERE handled_at IS NULL AND created_at < now() - $1::interval`, fmt.Sprintf("%d seconds", int(ruleActionMaxAge.Seconds())))
	rows, err := db.QueryContext(ctx, `SELECT id, org_id, rule_id FROM rule_events WHERE handled_at IS NULL
		AND created_at < now() - interval '5 seconds' ORDER BY id LIMIT 500`)
	if err != nil {
		return
	}
	type ev struct {
		id  int64
		org int
	}
	var rules []int
	byRule := map[int][]ev{}
	for rows.Next() {
		var e ev
		var rule int
		if rows.Scan(&e.id, &e.org, &rule) == nil {
			if byRule[rule] == nil {
				rules = append(rules, rule)
			}
			byRule[rule] = append(byRule[rule], e)
		}
	}
	_ = rows.Close()
	// Several rules at a time, for one that writes waits for its device; the
	// transitions of one in their order, or its alarm would be cleared before
	// it is opened, and a pump switched off before it is switched on.
	var wg sync.WaitGroup
	free := make(chan struct{}, 16)
	for _, rule := range rules {
		free <- struct{}{}
		wg.Add(1)
		bg.Go("rule action", func() {
			defer func() { <-free; wg.Done() }()
			for _, e := range byRule[rule] {
				runRuleEvent(db, mqttClient, e.org, e.id)
			}
		})
	}
	wg.Wait()
}

// runRuleEvent claims a transition and carries out its rule's actions.
func runRuleEvent(db *sql.DB, mqttClient *mqtt.Client, org int, eventID int64) {
	// Each write waits for its device (handlers.WriteTimeout).
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var ruleID int
	var to string
	var fired bool
	var value sql.NullFloat64
	var at time.Time
	// Claimed here, once: the message and the sweep may both bring it. The
	// organization in the topic must be the event's.
	err := db.QueryRowContext(ctx, `
		UPDATE rule_events SET handled_at = now()
		WHERE id = $1 AND org_id = $2 AND handled_at IS NULL AND created_at > now() - $3::interval
		RETURNING rule_id, to_state, fired, value, at`, eventID, org,
		fmt.Sprintf("%d seconds", int(ruleActionMaxAge.Seconds()))).Scan(&ruleID, &to, &fired, &value, &at)
	if err != nil {
		return
	}
	var name, severity string
	var actionsJSON []byte
	if err := db.QueryRowContext(ctx, `SELECT name, severity, actions FROM automation_rules WHERE id = $1 AND org_id = $2`,
		ruleID, org).Scan(&name, &severity, &actionsJSON); err != nil {
		return
	}
	var actions []calc.Action
	_ = json.Unmarshal(actionsJSON, &actions)
	outcomes := []ruleOutcome{}
	switch {
	case to != calc.StateActive && to != calc.StateCleared:
		// pending, back to inactive: nothing to do.
	case !fired:
		outcomes = append(outcomes, ruleOutcome{Type: "throttled", OK: true, Detail: "within the throttle: no action"})
	default:
		for i := range actions {
			if !actions[i].RunsOn(to) {
				continue
			}
			outcomes = append(outcomes, runRuleAction(ctx, db, mqttClient, org, ruleID, name, severity, to, value.Float64, at, &actions[i]))
		}
	}
	b, _ := json.Marshal(outcomes)
	_, _ = db.ExecContext(context.WithoutCancel(ctx), `UPDATE rule_events SET outcome = $2 WHERE id = $1`, eventID, b)
	log.Printf("[RULES] rule %d (%s, org %d) %s: %s", ruleID, name, org, to, b)
}

func runRuleAction(ctx context.Context, db *sql.DB, mqttClient *mqtt.Client, org, ruleID int, name, ruleSeverity, to string,
	value float64, at time.Time, a *calc.Action) ruleOutcome {
	out := ruleOutcome{Type: a.Type}
	severity := a.Severity
	if severity == "" {
		severity = ruleSeverity
	}
	message := a.Message
	if message == "" {
		message = name
	}
	status := "ACTIVE"
	if to == calc.StateCleared {
		status = "CLEARED"
	}
	switch a.Type {
	case calc.ActionWrite:
		// The tag must still be the organization's.
		var t writeTarget
		var tagOrg int
		if err := db.QueryRowContext(ctx, `
			SELECT t.id, t.gateway_id, t.code, t.data_type, s.org_id FROM tags t JOIN gateways g ON g.id = t.gateway_id
			JOIN areas ar ON ar.id = g.area_id JOIN sites s ON s.id = ar.site_id WHERE t.id = $1`, a.TagID).
			Scan(&t.ID, &t.GatewayID, &t.Code, &t.DataType, &tagOrg); err != nil || tagOrg != org {
			out.Detail = fmt.Sprintf("tag %d is not a tag of this organization", a.TagID)
			return out
		}
		if err := sendWrite(db, mqttClient, t, a.Value, at.UnixMilli(), "rule", org, fmt.Sprintf("rule %d (%s)", ruleID, name)); err != nil {
			out.Detail = err.Error()
			return out
		}
		out.OK, out.Detail = true, fmt.Sprintf("wrote %v to tag %d", a.Value, a.TagID)
	case calc.ActionAlarm:
		return ruleAlarm(ctx, db, org, ruleID, a, severity, message, status, value, at)
	case calc.ActionFDD:
		return fddRuleAction(ctx, db, org, ruleID, to, at)
	case calc.ActionSequence:
		return sequenceRuleAction(ctx, org, ruleID, name, a.SequenceID, a.Command)
	case calc.ActionScene:
		return sceneRuleAction(ctx, db, org, ruleID, name, a)
	case calc.ActionNotify:
		if notifDispatcher == nil {
			out.Detail = "notifications are not available"
			return out
		}
		notifDispatcher.Dispatch(notifications.Event{TagAlias: name, Severity: severity, Status: status, Value: value,
			Description: message, OccurredAt: at.UTC(), OrgID: org, Channels: a.Channels})
		out.OK, out.Detail = true, "sent to the notification channels"
	case calc.ActionWebhook:
		payload := map[string]interface{}{"rule_id": ruleID, "rule": name, "state": to, "value": value,
			"severity": severity, "message": message, "at": at.UTC().Format(time.RFC3339Nano)}
		event := "rule." + to
		if a.WebhookID > 0 {
			if !handlers.DeliverWebhookTo(db, org, a.WebhookID, event, payload) {
				out.Detail = fmt.Sprintf("webhook %d is not an enabled webhook of this organization", a.WebhookID)
				return out
			}
		} else {
			handlers.DeliverWebhookEvent(db, org, event, payload)
		}
		out.OK, out.Detail = true, "delivered"
	default:
		out.Detail = "unknown action"
	}
	return out
}

// ruleAlarm opens the rule's alarm when it activates and clears it when it
// clears: an alarm_events row (internal/alarms) under the action's tag, fanned
// out like every alarm — notifications, webhooks, the namespace event.
func ruleAlarm(ctx context.Context, db *sql.DB, org, ruleID int, a *calc.Action, severity, message, status string,
	value float64, at time.Time) ruleOutcome {
	out := ruleOutcome{Type: a.Type}
	var alias, site, area, gw string
	var tagOrg int
	if err := db.QueryRowContext(ctx, `
		SELECT t.alias, s.name, ar.name, g.name, s.org_id FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas ar ON ar.id = g.area_id JOIN sites s ON s.id = ar.site_id WHERE t.id = $1`, a.TagID).
		Scan(&alias, &site, &area, &gw, &tagOrg); err != nil || tagOrg != org {
		out.Detail = fmt.Sprintf("tag %d is not a tag of this organization", a.TagID)
		return out
	}
	// The alarm sits under a tag and is read with its unit: the tag's own value,
	// not the 1 of a condition that came true.
	if v, ok := currentValue(a.TagID); ok {
		value = v
	}
	var eventID int
	if status == "ACTIVE" {
		id, err := alarms.OpenEvent(ctx, db, a.TagID, "rule", severity, message, value, at)
		if err != nil {
			out.Detail = err.Error()
			return out
		}
		eventID = id
		_, _ = db.ExecContext(ctx, `UPDATE rule_state SET alarm_event_id = $2 WHERE rule_id = $1`, ruleID, id)
		out.Detail = fmt.Sprintf("alarm %d opened", id)
	} else {
		var open sql.NullInt64
		_ = db.QueryRowContext(ctx, `SELECT alarm_event_id FROM rule_state WHERE rule_id = $1`, ruleID).Scan(&open)
		if !open.Valid {
			out.OK, out.Detail = true, "no alarm open"
			return out
		}
		eventID = int(open.Int64)
		if err := alarms.ClearEvent(ctx, db, eventID, at); err != nil {
			out.Detail = err.Error()
			return out
		}
		_, _ = db.ExecContext(ctx, `UPDATE rule_state SET alarm_event_id = NULL WHERE rule_id = $1`, ruleID)
		out.Detail = fmt.Sprintf("alarm %d cleared", eventID)
	}
	// The fan-out every alarm gets; the row is written already (event_id).
	payload, _ := json.Marshal(map[string]interface{}{
		"event_id": eventID, "tag_id": a.TagID, "status": status, "alarm_type": "rule", "severity": severity,
		"message": message, "value_at_trigger": value, "tag_alias": alias, "timestamp": at.UnixMilli(),
	})
	topic := fmt.Sprintf("sys/alarms/%d/%s/%s/%s/%s", org, naming.Slug(site), naming.Slug(area), naming.Slug(gw), naming.Slug(alias))
	handleAlarmEvent(topic, payload, db)
	out.OK = true
	return out
}
