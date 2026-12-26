package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// The writes that no person makes through the API: a rule, a sequence, an
// interlock, a protocol server's client; and those that arrive as messages
// (MQTT, the cloud broker, the namespace's _set, Sparkplug). All of them go
// through handlers.Writer, like the API's, and are audited with what the
// device made of them.

// writer carries out every write.
var writer *handlers.Writer

// writeTarget is the tag a write goes to.
type writeTarget struct {
	ID        int
	GatewayID int
	Code      string
	DataType  string
	// QuietFailure leaves the audit of a write that fails to the caller (one
	// that tries again at every round).
	QuietFailure bool
}

// arrivesAsMessage: anyone with a login on the broker can ask, and nobody
// waits for an answer.
func arrivesAsMessage(via string) bool {
	switch via {
	case "mqtt", "cloud", "uns", sparkplugSource:
		return true
	}
	return false
}

// sendWrite writes value to a tag and waits for the device: nil means that
// the device confirmed. issuedAt (ms, 0 for now) is when the caller issued
// it, so a write that sat in a queue upstream expires like any other; detail
// says what wrote, or the topic the request came on.
func sendWrite(db *sql.DB, _ *mqtt.Client, tag writeTarget, value interface{}, issuedAt int64, via string, orgID int, detail string) error {
	if issuedAt > 0 {
		issuedAt = normalizeMillis(issuedAt)
	}
	return carryOut(db, "tag.write", tag, &handlers.WriteOrder{OrgID: orgID, Value: value, IssuedAt: millis(issuedAt)}, via, detail)
}

// sendRelease gives back the command the platform holds on a BACnet point
// (the point returns to its schedule or relinquish default), with the same
// checks and audit as a write.
func sendRelease(db *sql.DB, _ *mqtt.Client, tag writeTarget, via string, orgID int, detail string) error {
	return carryOut(db, "tag.release", tag, &handlers.WriteOrder{OrgID: orgID, Release: true}, via, detail)
}

func millis(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// carryOut checks an order and sends it. An order somebody waits for ends
// here with its outcome; one that came as a message is answered at once, and
// its outcome recorded when it is known: the next message must not wait for
// a device that does not answer.
func carryOut(db *sql.DB, action string, tag writeTarget, o *handlers.WriteOrder, via, detail string) error {
	tagID := tag.ID
	if err := refuseIncomplete(via); err != nil {
		log.Printf("[WRITE] refused, tag %d via %s: %v", tagID, via, err)
		return err
	}
	ctx := context.Background()
	record := func(out handlers.WriteOutcome) {
		details := map[string]interface{}{"org_id": o.OrgID, "tag_id": tagID, "via": via, "topic": detail}
		if !o.Release {
			details["value"] = o.Value
		}
		if o.Tag != nil {
			details["code"], details["data_type"], details["gateway_id"] = o.Tag.Code, o.Tag.DataType, o.Tag.GatewayID
		}
		out.Record(details)
		if out.Err != nil {
			log.Printf("[WRITE] tag %d via %s (%s): %v", tagID, via, detail, out.Err)
		}
		if out.Err == nil || !tag.QuietFailure {
			audit.LogSystem(db, o.Source, audit.Entry{Action: action, Success: out.Err == nil, Details: details})
		}
	}
	o.Source = fmt.Sprintf("%s:org-%d", via, o.OrgID)
	// A rule, a sequence, a point exposed writable were set up by an
	// administrator; a message is anybody's who has the login.
	o.Admin = !arrivesAsMessage(via)
	if writer == nil {
		return handlers.ErrNoBroker
	}
	found, err := writer.OrderFor(ctx, tagID)
	if err == nil && found.OrgID != o.OrgID {
		err = fmt.Errorf("tag %d is not a tag of this organization", tagID)
	}
	if err != nil {
		record(handlers.WriteOutcome{Err: err})
		return err
	}
	o.Tag = found.Tag
	pending, err := writer.Send(ctx, o)
	if err != nil {
		record(handlers.WriteOutcome{Err: err})
		return err
	}
	if arrivesAsMessage(via) {
		bg.Go("write outcome", func() {
			record(pending.Wait(ctx))
		})
		return nil
	}
	out := pending.Wait(ctx)
	record(out)
	return out.Err
}

// handleWriteCommand carries out a write request from outside, on
// sys/write/{org}/{site}/{area}/{gateway}/{tag alias}: {"value": x,
// "timestamp": ms} (also "v", "ts").
//
// The organization is the topic's, and the tag is looked for inside it alone.
// The site, the area and the gateway tell apart two tags with the same alias;
// sys/write/{org}/{tag alias} is enough where the alias is unique. A request
// that names no tag, or more than one, is refused: it moves a machine.
func handleWriteCommand(topic string, payload []byte, db *sql.DB, mqttClient *mqtt.Client, via string) {
	refuse := func(org int, why string) {
		log.Printf("[WRITE] refused on %s via %s: %s", topic, via, why)
		audit.LogSystem(db, fmt.Sprintf("%s:org-%d", via, org), audit.Entry{Action: "tag.write", Success: false,
			Details: map[string]interface{}{"org_id": org, "topic": topic, "via": via, "error": why}})
	}
	path, ok := strings.CutPrefix(topic, "sys/write/")
	parts := strings.Split(path, "/")
	org, err := strconv.Atoi(parts[0])
	if !ok || err != nil || org <= 0 || (len(parts) != 2 && len(parts) != 5) {
		log.Printf("[WRITE] refused on %q: want sys/write/{org}/{site}/{area}/{gateway}/{tag}", topic)
		return
	}
	value, issuedAt, err := parseSetPayload(payload)
	if err != nil {
		refuse(org, err.Error())
		return
	}
	tag, err := tagOfWriteTopic(context.Background(), db, org, parts[1:])
	if err != nil {
		refuse(org, err.Error())
		return
	}
	_ = sendWrite(db, mqttClient, tag, value, issuedAt, via, org, topic)
}

// tagOfWriteTopic is the one tag that the path of a write request names.
func tagOfWriteTopic(ctx context.Context, db *sql.DB, org int, path []string) (writeTarget, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT t.id, t.gateway_id, t.code, t.data_type, t.alias, s.name, a.name, g.name
		FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE s.org_id = $1 AND (LOWER(t.alias) = LOWER($2) OR LOWER(REPLACE(t.alias, ' ', '-')) = LOWER($2))`,
		org, path[len(path)-1])
	if err != nil {
		return writeTarget{}, err
	}
	defer func() { _ = rows.Close() }()
	var found []writeTarget
	for rows.Next() {
		var t writeTarget
		var alias, site, area, gateway string
		if err := rows.Scan(&t.ID, &t.GatewayID, &t.Code, &t.DataType, &alias, &site, &area, &gateway); err != nil {
			return writeTarget{}, err
		}
		if len(path) == 4 && !(sameName(site, path[0]) && sameName(area, path[1]) && sameName(gateway, path[2])) {
			continue
		}
		found = append(found, t)
	}
	if err := rows.Err(); err != nil {
		return writeTarget{}, err
	}
	switch len(found) {
	case 0:
		return writeTarget{}, errors.New("no tag with this name")
	case 1:
		return found[0], nil
	}
	return writeTarget{}, fmt.Errorf("%d tags have this name: name the site, the area and the gateway", len(found))
}

// sameName: a name of the plant and a segment of a topic name the same thing.
func sameName(name, segment string) bool {
	return strings.EqualFold(name, segment) || topics.Segment(name) == topics.Segment(segment)
}

// parseSetPayload reads a write request: {"value": x, "ts": ms} (also "v",
// "timestamp"), or the bare value (42, true, "text").
func parseSetPayload(payload []byte) (value interface{}, issuedAt int64, err error) {
	raw := json.RawMessage(payload)
	if s := strings.TrimSpace(string(payload)); strings.HasPrefix(s, "{") {
		var req struct {
			Value     json.RawMessage `json:"value"`
			V         json.RawMessage `json:"v"`
			Timestamp int64           `json:"timestamp"`
			Ts        int64           `json:"ts"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, 0, fmt.Errorf("unreadable request: %w", err)
		}
		if raw = req.Value; len(raw) == 0 {
			raw = req.V
		}
		if issuedAt = req.Timestamp; issuedAt <= 0 {
			issuedAt = req.Ts
		}
	}
	value, err = models.DecodeValue(raw)
	if err != nil {
		return nil, 0, fmt.Errorf("unreadable request: %w", err)
	}
	if value == nil {
		return nil, 0, errors.New("the request carries no value")
	}
	return value, issuedAt, nil
}
