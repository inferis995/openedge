package main

import (
	"database/sql"
	"fmt"
	"log"
	"strconv"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// Sparkplug B, core-api's side (docs/adr/0002-sparkplug-on-every-driver.md):
// the drivers are the edge nodes; a host's write to a metric (DCMD) is
// carried out here, on the same path as the namespace's _set — the tag must
// be the gateway's, the gateway must accept writes, the value must fit, and
// it is audited — and handed to the driver on cmd/write/{gateway}.
//
// Who may publish a DCMD is the broker's decision: the write grant of an
// external login covers spBv1.0/org-{id}/DCMD/# of its organization only.

// sparkplugCommandFilter is every organization's device commands.
const sparkplugCommandFilter = sparkplug.Namespace + "/+/" + sparkplug.MessageTypeDCMD + "/+/+"

// sparkplugSource is how a Sparkplug write is audited: sparkplug:org-{id}.
const sparkplugSource = "sparkplug"

// handleSparkplugCommand carries out a DCMD.
func handleSparkplugCommand(topic string, payload []byte, retained bool, db *sql.DB, mqttClient *mqtt.Client) {
	info, err := sparkplug.ParseTopic(topic)
	if err != nil || info.MessageType != sparkplug.MessageTypeDCMD || len(payload) == 0 {
		return
	}
	org, ok := sparkplug.ParseGroupID(info.GroupID)
	gatewayID, gok := sparkplug.ParseEdgeNodeID(info.EdgeNodeID)
	if !ok || !gok {
		return // not an OpenEdge edge node
	}
	refuse := func(tagID int, why string) {
		log.Printf("[SPARKPLUG] REJECTED DCMD on %s: %s", topic, why)
		details := map[string]interface{}{"topic": topic, "via": sparkplugSource, "error": why}
		if tagID > 0 {
			details["tag_id"] = tagID
		}
		audit.LogSystem(db, fmt.Sprintf("%s:org-%d", sparkplugSource, org), audit.Entry{
			Action: "tag.write", Success: false, Details: details,
		})
	}
	if retained {
		// A retained command would be carried out by every subscriber that
		// connects, core-api at its next start included. Refused, removed.
		_ = mqttClient.PublishWithQoS(topic, "", 1, true)
		refuse(0, "retained command")
		return
	}
	p, err := sparkplug.DecodePayloadProtobuf(payload)
	if err != nil {
		refuse(0, "unreadable payload: "+err.Error())
		return
	}
	if owners == nil {
		return
	}
	tags := gatewayTags(owners.Org(org), gatewayID)
	if len(tags) == 0 {
		refuse(0, "no such edge node")
		return
	}
	for i := range p.Metrics {
		m := &p.Metrics[i]
		t, why := commandTarget(tags, info.DeviceID, m)
		if t == nil {
			refuse(int(m.Alias), why)
			continue
		}
		if m.IsNull || m.Value == nil {
			refuse(t.ID, "the command carries no value")
			continue
		}
		ts := m.Timestamp
		if ts <= 0 {
			ts = p.Timestamp
		}
		sendWrite(db, mqttClient, writeTarget{ID: t.ID, GatewayID: t.GatewayID, Code: t.Code, DataType: t.DataType},
			commandValue(m.Value), ts, sparkplugSource, t.OrgID, topic)
	}
}

// commandValue is a metric's value as the write path reads values (they
// come from JSON elsewhere): a number as float64, a boolean or a string as
// they are. A Float is read through its shortest decimal form, so 21.5
// stays 21.5 and 0.1 does not become 0.10000000149.
func commandValue(v interface{}) interface{} {
	switch x := v.(type) {
	case int32:
		return float64(x)
	case int64:
		return float64(x)
	case uint32:
		return float64(x)
	case uint64:
		return float64(x)
	case float32:
		f, _ := strconv.ParseFloat(strconv.FormatFloat(float64(x), 'g', -1, 32), 64)
		return f
	}
	return v
}

func gatewayTags(all []uns.Tag, gatewayID int) []uns.Tag {
	var out []uns.Tag
	for i := range all {
		if all[i].GatewayID == gatewayID {
			out = append(out, all[i])
		}
	}
	return out
}

// commandTarget is the tag a DCMD metric names: by its alias (the tag id),
// or by its name within the device of the topic. Either way it must be a
// measure of that device of that edge node, as its births declared it.
func commandTarget(tags []uns.Tag, device string, m *sparkplug.Metric) (*uns.Tag, string) {
	devices := sparkplug.Devices(tags)
	for i := range devices {
		d := &devices[i]
		if d.ID != device {
			continue
		}
		for _, def := range d.Metrics {
			if (m.Alias > 0 && uint64(def.TagID) == m.Alias) || (m.Alias == 0 && m.Name != "" && def.Name == m.Name) {
				for j := range tags {
					if tags[j].ID == def.TagID {
						return &tags[j], ""
					}
				}
			}
		}
		return nil, fmt.Sprintf("no metric %q (alias %d) on device %s", m.Name, m.Alias, device)
	}
	return nil, "no device " + device + " on this edge node"
}
