package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/commands"
	"github.com/ralph/industrial-edge-middleware/internal/enip"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Commands: a write from the platform (gated by core-api: the gateway's
// writes_enabled) becomes a Write Tag with the type the controller has (a
// Read-Modify-Write for a bit, a Set_Attribute_Single for an attribute);
// the tag is then read back.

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

// commandTarget finds the tag and checks again, here, that writes are on.
func (d *Driver) commandTarget(cmd *models.WriteCommand) (*models.Tag, enip.PointRef, error) {
	cfg := d.cfg()
	if cfg == nil {
		return nil, enip.PointRef{}, fmt.Errorf("the driver has no configuration")
	}
	if !cfg.ENIP.WritesEnabled {
		return nil, enip.PointRef{}, fmt.Errorf("writes are off for this gateway (writes_enabled)")
	}
	if cmd.Release {
		return nil, enip.PointRef{}, fmt.Errorf("EtherNet/IP has no command priorities to release: write the value wanted")
	}
	for i := range cfg.Tags {
		if cfg.Tags[i].ID == cmd.TagID {
			t := &cfg.Tags[i]
			ref, err := enip.ParsePointRef(t.Code)
			return t, ref, err
		}
	}
	return nil, enip.PointRef{}, fmt.Errorf("tag %d is not on this gateway", cmd.TagID)
}

func (d *Driver) executeCommand(cmd *models.WriteCommand) {
	tag, ref, err := d.commandTarget(cmd)
	if err != nil {
		log.Printf("%s refused command for tag %d: %v", logPrefix, cmd.TagID, err)
		d.publishWriteResult(cmd.TagID, false, err.Error(), nil)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d.plcMu.Lock()
	err = d.client.Write(ctx, &ref, tag.DataType, cmd.Value)
	var res []enip.Result
	var rerr error
	if err == nil {
		res, rerr = d.client.Read(ctx, []*enip.PointRef{&ref}, []string{tag.DataType})
	}
	d.plcMu.Unlock()
	if err != nil {
		msg := fmt.Sprintf("write %s: %v", tag.Code, err)
		log.Printf("%s %s", logPrefix, msg)
		d.publishWriteResult(cmd.TagID, false, msg, nil)
		d.audit(tag, cmd, false, msg)
		return
	}
	success, message, readBack := true, "written; the read back failed", interface{}(nil)
	if rerr == nil && len(res) == 1 && res[0].Err == nil {
		if v, verr := toTagType(res[0].Value, tag.DataType); verr == nil {
			readBack = v
			if models.SameValue(cmd.Value, v, tag.DataType) || (tag.DataType == "STRING" && fmt.Sprint(cmd.Value) == fmt.Sprint(v)) {
				message = "written and read back"
			} else {
				success, message = false, fmt.Sprintf("written, but the controller reports %v", v)
			}
			d.report(tag, v, qualityGood, time.Now())
		}
	}
	log.Printf("%s command %s: %s", logPrefix, tag.Code, message)
	d.publishWriteResult(cmd.TagID, success, message, readBack)
	d.audit(tag, cmd, success, message)
}

// audit records what the controller did with a command (who asked is in
// core-api's own entry).
func (d *Driver) audit(tag *models.Tag, cmd *models.WriteCommand, success bool, message string) {
	source := fmt.Sprintf("driver-enip:%d", d.gatewayID)
	details, _ := json.Marshal(map[string]interface{}{"tag_id": tag.ID, "code": tag.Code, "value": cmd.Value,
		"result": message, "gateway_id": d.gatewayID})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := d.database.ExecContext(ctx, `
		INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success)
		VALUES (NULL, $1, 'enip.write', '0.0.0.0', $2, $3, $4)`, source, "openedge/"+source, details, success); err != nil {
		log.Printf("%s audit: %v", logPrefix, err)
	}
}
