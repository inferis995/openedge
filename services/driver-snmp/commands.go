package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/commands"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/snmp"
)

// Commands: a write from the platform (gated by core-api: the gateway's
// writes_enabled) becomes a SET of the tag's OID, with the write community
// or the v3 user; the instance is then read back by GET.

// WriteResult is what a driver reports on cmd/write/result/{gateway}.
type WriteResult struct {
	TagID     int         `json:"tag_id"`
	Success   bool        `json:"success"`
	Message   string      `json:"message"`
	ReadBack  interface{} `json:"read_back,omitempty"`
	Timestamp int64       `json:"ts"`
}

func (d *Driver) publishWriteResult(tagID int, success bool, message string, readBack interface{}) {
	payload, _ := json.Marshal(WriteResult{TagID: tagID, Success: success, Message: message,
		ReadBack: readBack, Timestamp: time.Now().UnixMilli()})
	_ = d.mqtt.PublishWithQoS(fmt.Sprintf("cmd/write/result/%d", d.gatewayID), string(payload), 1, false)
}

func (d *Driver) handleWriteCommand(_ string, payload []byte) {
	var cmd models.WriteCommand
	if err := json.Unmarshal(payload, &cmd); err != nil {
		d.publishWriteResult(0, false, "invalid command payload", nil)
		return
	}
	maxAge := commands.MaxAgeFromDB(context.Background(), d.database)
	if ok, age := commands.Fresh(cmd.IssuedAt, time.Now(), maxAge); !ok {
		d.publishWriteResult(cmd.TagID, false, commands.RefusalMessage(age, maxAge), nil)
		return
	}
	go d.executeCommand(&cmd)
}

// commandTarget finds the tag and checks again, here, that SET is on.
func (d *Driver) commandTarget(cmd *models.WriteCommand) (*models.Tag, snmp.PointRef, error) {
	cfg := d.cfg()
	if cfg == nil {
		return nil, snmp.PointRef{}, fmt.Errorf("the driver has no configuration")
	}
	if !cfg.SNMP.WritesEnabled {
		return nil, snmp.PointRef{}, fmt.Errorf("SET is off for this gateway (writes_enabled)")
	}
	if cmd.Release {
		return nil, snmp.PointRef{}, fmt.Errorf("SNMP has no command priorities to release: write the value wanted")
	}
	for i := range cfg.Tags {
		if cfg.Tags[i].ID == cmd.TagID {
			t := &cfg.Tags[i]
			ref, err := snmp.ParsePointRef(t.Code)
			if err == nil && ref.Trap != "" {
				err = fmt.Errorf("%s is a trap alarm's state, not an object of the agent", t.Code)
			}
			return t, ref, err
		}
	}
	return nil, snmp.PointRef{}, fmt.Errorf("tag %d is not on this gateway", cmd.TagID)
}

func (d *Driver) executeCommand(cmd *models.WriteCommand) {
	tag, ref, err := d.commandTarget(cmd)
	if err != nil {
		log.Printf("%s refused command for tag %d: %v", logPrefix, cmd.TagID, err)
		d.publishWriteResult(cmd.TagID, false, err.Error(), nil)
		return
	}
	pdu, err := snmp.SetPDU(ref, tag.DataType, cmd.Value)
	if err != nil {
		d.publishWriteResult(cmd.TagID, false, err.Error(), nil)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d.agentMu.Lock()
	var setErr error
	if d.client == nil {
		setErr = fmt.Errorf("no agent")
	} else {
		_, setErr = d.client.Set(ctx, pdu)
		if setErr != nil {
			d.client.Reset()
		}
	}
	d.agentMu.Unlock()
	if setErr != nil {
		msg := fmt.Sprintf("SET %s: %v", tag.Code, setErr)
		log.Printf("%s %s", logPrefix, msg)
		d.publishWriteResult(cmd.TagID, false, msg, nil)
		d.audit(tag, cmd, false, msg)
		return
	}
	success, message, readBack := true, "written; the agent did not answer the read back", interface{}(nil)
	if vals, gerr := d.get(ctx, []string{ref.OID}); gerr == nil {
		if v, verr := snmp.Value(vals[ref.OID], ref, tag.DataType); verr == nil {
			readBack = v
			want := cmd.Value
			if models.SameValue(want, v, tag.DataType) || (tag.DataType == "STRING" && fmt.Sprint(want) == fmt.Sprint(v)) {
				message = "written and read back"
			} else {
				success, message = false, fmt.Sprintf("written, but the agent reports %v", v)
			}
			d.report(tag, v, qualityGood, time.Now())
		}
	}
	log.Printf("%s command %s: %s", logPrefix, tag.Code, message)
	d.publishWriteResult(cmd.TagID, success, message, readBack)
	d.audit(tag, cmd, success, message)
}

// audit records what the agent did with a command (who asked is in
// core-api's own entry).
func (d *Driver) audit(tag *models.Tag, cmd *models.WriteCommand, success bool, message string) {
	source := fmt.Sprintf("driver-snmp:%d", d.gatewayID)
	details, _ := json.Marshal(map[string]interface{}{"tag_id": tag.ID, "code": tag.Code, "value": cmd.Value,
		"result": message, "gateway_id": d.gatewayID})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := d.database.ExecContext(ctx, `
		INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success)
		VALUES (NULL, $1, 'snmp.set', '0.0.0.0', $2, $3, $4)`, source, "openedge/"+source, details, success); err != nil {
		log.Printf("%s audit: %v", logPrefix, err)
	}
}
