package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// The Unified Namespace, core-api's side of it (docs/adr/0001-unified-
// namespace.md): the values that reach the screens, the write requests, the
// alarm events, and the sync that keeps the retained metadata true.

// unsSyncer keeps the namespace's retained metadata in step.
var unsSyncer *uns.Syncer

// unsPublisher is what the namespace is published with.
var unsPublisher *keptPublisher

// handleUNSMessage routes one message of the namespace: values to the live
// workers, write requests to the commands' one.
func handleUNSMessage(topic string, payload []byte, retained bool, live, commands *realtimeShards,
	redisClient *redis.Client, db *sql.DB, mqttClient *mqtt.Client) {
	a, ok := topics.ParseUNS(topic)
	if !ok || len(payload) == 0 {
		// Not of the namespace's shapes, or an empty retained message
		// clearing a topic.
		return
	}
	namespaceCheckNow.onMessage(&a, topic, payload, retained)
	switch a.Kind {
	case topics.KindValue:
		live.offer(topic, func() {
			// Once, for everything that uses the value.
			if !valueOfItsTag(topic, payload) {
				rejectedLive.Add(1)
				return
			}
			handleDataUpdate(topic, payload, retained, redisClient)
			machineEventsNow().onValue(topic, payload)
			mesOnValue(topic, payload, retained)
			soeObserve(payload, retained)
		})
	case topics.KindSet:
		commands.run("", func() { handleUNSSet(&a, topic, payload, retained, db, mqttClient) })
	}
}

// valueOfItsTag answers whether a value names the tag that lives on its
// topic. The payload is the publisher's word, the topic is what the broker
// let it publish on: a value that does not agree is nobody's reading.
func valueOfItsTag(topic string, payload []byte) bool {
	var v struct {
		TagID int `json:"tag_id"`
	}
	if json.Unmarshal(payload, &v) != nil || v.TagID <= 0 {
		return false
	}
	if owners == nil {
		return true
	}
	_, ok := owners.Check(v.TagID, topic)
	return ok
}

// handleUNSSet carries out a write request: …/{measure}/_set.
//
// Who may publish one is the broker's decision: only a login an
// administrator gave the write grant to (mqtt.SetExternalWriter), never the
// read-only logins, never an edge. Here the request is checked like every
// other write (the tag, its gateway accepts writes, the value fits) and
// audited, then handed to the tag's driver on cmd/write/{gateway}.
func handleUNSSet(a *topics.Address, topic string, payload []byte, retained bool, db *sql.DB, mqttClient *mqtt.Client) {
	if retained {
		// A retained request would be carried out again by every subscriber
		// that connects, core-api included at its next start: a setpoint
		// sent to the machine at every restart. Refused, and removed from
		// the broker.
		log.Printf("[UNS] REJECTED retained write request on %s", topic)
		_ = uns.Clear(mqttClient, topic)
		audit.LogSystem(db, fmt.Sprintf("uns:org-%d", a.Node.OrgID), audit.Entry{
			Action: "tag.write", Success: false,
			Details: map[string]interface{}{"topic": topic, "via": "uns", "error": "retained write request"},
		})
		return
	}
	// A request published with the retained flag reaches a subscriber that
	// is already there as a live one (MQTT clears the flag on delivery), so
	// it is carried out now — and removed at once, so that nobody, core-api
	// included at its next start, ever receives it again. Clearing a topic
	// that holds nothing is harmless.
	_ = uns.Clear(mqttClient, topic)
	if owners == nil {
		return
	}
	t, ok := owners.ByTopic(a.Node.Measure(a.Measure))
	if !ok {
		log.Printf("[UNS] REJECTED write request on %s: no tag lives there", topic)
		audit.LogSystem(db, fmt.Sprintf("uns:org-%d", a.Node.OrgID), audit.Entry{
			Action: "tag.write", Success: false,
			Details: map[string]interface{}{"topic": topic, "via": "uns", "error": "no tag on this topic"},
		})
		return
	}
	value, issuedAt, err := parseSetPayload(payload)
	if err != nil {
		log.Printf("[UNS] REJECTED write request on %s: %v", topic, err)
		audit.LogSystem(db, fmt.Sprintf("uns:org-%d", t.OrgID), audit.Entry{
			Action: "tag.write", Success: false,
			Details: map[string]interface{}{"topic": topic, "tag_id": t.ID, "via": "uns", "error": err.Error()},
		})
		return
	}
	_ = sendWrite(db, mqttClient, writeTarget{ID: t.ID, GatewayID: t.GatewayID, Code: t.Code, DataType: t.DataType},
		value, issuedAt, "uns", t.OrgID, topic)
}

// parseSetPayload reads a write request: {"value": x, "ts": ms} (also "v",
// "timestamp"), or the bare value (42, true, "text").
func parseSetPayload(payload []byte) (interface{}, int64, error) {
	payload = bytes.TrimSpace(payload)
	if len(payload) > 0 && payload[0] == '{' {
		var req struct {
			Value     interface{} `json:"value"`
			V         interface{} `json:"v"`
			Timestamp int64       `json:"timestamp"`
			Ts        int64       `json:"ts"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, 0, fmt.Errorf("unreadable request: %w", err)
		}
		v := req.Value
		if v == nil {
			v = req.V
		}
		if v == nil {
			return nil, 0, fmt.Errorf("the request carries no value")
		}
		ts := req.Ts
		if ts <= 0 {
			ts = req.Timestamp
		}
		return v, ts, nil
	}
	var v interface{}
	if err := json.Unmarshal(payload, &v); err != nil || v == nil {
		return nil, 0, fmt.Errorf("the request is neither a value nor {\"value\": …}")
	}
	return v, 0, nil
}

// startUNSSync starts the sync of the namespace's retained part.
func startUNSSync(db *sql.DB, mqttClient *mqtt.Client, redisClient *redis.Client) {
	unsPublisher = newKeptPublisher(mqttClient)
	unsSyncer = &uns.Syncer{
		DB:   db,
		MQTT: syncPublisher{Client: mqttClient, kept: unsPublisher},
		LastValue: func(tagID int) string {
			if redisClient == nil {
				return ""
			}
			v, err := redisClient.Get(fmt.Sprintf("realtime:%d", tagID))
			if err != nil {
				return ""
			}
			return v
		},
		Changed: func(orgID int) {
			if owners != nil {
				owners.Invalidate(orgID)
			}
		},
	}
	bg.Loop(context.Background(), "namespace sync", unsSyncer.Run)
	mqttClient.BeforeSubscribing(namespaceCheckNow.start)
	mqttClient.OnConnected(func() {
		unsPublisher.resend()
		checkNamespace(mqttClient, unsSyncer)
	})
}

// unsResyncOnChange asks for a namespace pass after a request that changed
// what the namespace is made of: tags, gateways, machines, the plant's
// hierarchy, alarm rules. A pass that finds nothing to do publishes nothing,
// so the list errs on the wide side; writes to a machine are left out, they
// change values, not the namespace.
func unsResyncOnChange() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if unsSyncer == nil || c.Writer.Status() >= http.StatusBadRequest {
			return
		}
		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			return
		}
		if !unsRelevant(c.Request.URL.Path) {
			return
		}
		org, _ := middleware.GetOrganizationID(c)
		unsSyncer.Request(org) // 0: a global administrator's change, every organization
		if unsPublisher != nil {
			// The historian keeps the tags in memory for a minute: a tag just
			// historised, or stored in another way, is so from now on.
			_ = unsPublisher.PublishWithQoS(topics.TagsChanged, strconv.Itoa(org), 1, false)
		}
	}
}

func unsRelevant(path string) bool {
	for _, skip := range []string{"/write", "/release", "/ack", "/acknowledge", "/test", "/downlink", "/discover", "/refresh", "/preview"} {
		if strings.HasSuffix(path, skip) {
			return false
		}
	}
	for _, p := range []string{
		"/api/tags", "/api/gateways", "/api/sites", "/api/areas", "/api/organizations",
		"/api/forecast/assets", "/api/alarms", "/api/equipment", "/api/inventory",
		"/api/calculated-tags", "/api/history/storage", "/api/engineering",
	} {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// publishAlarmTransition publishes an alarm state transition on the
// namespace, under the machine of the alarm's tag: …/{machine}/_events/alarm.
func publishAlarmTransition(orgID int, ev *uns.AlarmEvent) {
	if unsPublisher == nil || owners == nil || orgID <= 0 {
		return
	}
	t, ok := owners.Tag(orgID, ev.TagID)
	if !ok {
		return
	}
	ev.Measure = t.Measure
	if err := uns.PublishEvent(unsPublisher, t.Node.Event(topics.EventAlarm), ev); err != nil {
		log.Printf("[UNS] alarm event of tag %d: %v", ev.TagID, err)
	}
}

// previousAlarmState is the state an alarm leaves for the one reported.
func previousAlarmState(status string) string {
	switch status {
	case "ACTIVE":
		return "NORMAL"
	case "CLEARED", "ACKNOWLEDGED":
		return "ACTIVE"
	}
	return ""
}

func floatPtr(f float64) *float64 { return &f }

func nowMillis() int64 { return time.Now().UnixMilli() }

// alarmAcknowledged publishes an acknowledgement given in the web UI or the
// API (handlers.OnAlarmAcknowledged).
func alarmAcknowledged(db *sql.DB) func(eventID int, by string) {
	return func(eventID int, by string) {
		var tagID, orgID int
		err := db.QueryRowContext(context.Background(), `
			SELECT e.tag_id, s.org_id FROM alarm_events e JOIN tags t ON t.id = e.tag_id
			JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
			WHERE e.id = $1`, eventID).Scan(&tagID, &orgID)
		if err != nil {
			return
		}
		publishAlarmTransition(orgID, &uns.AlarmEvent{EventID: eventID, TagID: tagID, Status: "ACKNOWLEDGED",
			Previous: "ACTIVE", By: by, Ts: nowMillis()})
	}
}

// handlersHook wires the handlers' callbacks to the namespace.
func handlersHook(db *sql.DB) {
	handlers.OnAlarmAcknowledged = alarmAcknowledged(db)
}
