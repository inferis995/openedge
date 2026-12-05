package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/commands"
	"github.com/ralph/industrial-edge-middleware/internal/knx"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Commands: a write from the platform (gated by core-api) becomes a
// GroupValueWrite to the tag's command address. The bus confirms it took
// the telegram; then the status is read back: the status address when the
// actuator has one (it reports what it did), else a GroupValueRead of the
// same address.

// WriteResult is what a driver reports on cmd/write/result/{gateway}.
type WriteResult struct {
	TagID     int         `json:"tag_id"`
	Success   bool        `json:"success"`
	Message   string      `json:"message"`
	ReadBack  interface{} `json:"read_back,omitempty"`
	Timestamp int64       `json:"ts"`
}

const readBackWait = 3 * time.Second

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

// commandTarget finds the tag and checks again, here, that commands are on.
func (d *Driver) commandTarget(cmd *models.WriteCommand) (*models.Tag, knx.PointRef, error) {
	cfg := d.cfg()
	if cfg == nil {
		return nil, knx.PointRef{}, fmt.Errorf("the driver has no configuration")
	}
	if !cfg.KNX.WritesEnabled {
		return nil, knx.PointRef{}, fmt.Errorf("commands are off for this gateway (writes_enabled)")
	}
	if cmd.Release {
		return nil, knx.PointRef{}, fmt.Errorf("KNX has no command priorities to release: write the value wanted")
	}
	for i := range cfg.Tags {
		if cfg.Tags[i].ID == cmd.TagID {
			t := &cfg.Tags[i]
			ref, err := knx.ParsePointRef(t.Code)
			return t, ref, err
		}
	}
	return nil, knx.PointRef{}, fmt.Errorf("tag %d is not on this gateway", cmd.TagID)
}

func (d *Driver) executeCommand(cmd *models.WriteCommand) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	tag, ref, err := d.commandTarget(cmd)
	if err != nil {
		log.Printf("%s refused command for tag %d: %v", logPrefix, cmd.TagID, err)
		d.publishWriteResult(cmd.TagID, false, err.Error(), nil)
		return
	}
	payload, err := ref.DPT.Encode(cmd.Value)
	if err != nil {
		d.publishWriteResult(cmd.TagID, false, fmt.Sprintf("%s: %v", ref.DPT, err), nil)
		return
	}
	c := d.currentClient()
	if c == nil {
		d.publishWriteResult(cmd.TagID, false, "the gateway is disabled", nil)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// Listen before writing: an actuator answers within milliseconds.
	status := d.waitFor(ref.Status)
	if err := c.Send(ctx, knx.Telegram{Dst: ref.Write, APCI: knx.APCIWrite, Payload: payload}); err != nil {
		log.Printf("%s command %s: %v", logPrefix, tag.Code, err)
		d.publishWriteResult(cmd.TagID, false, err.Error(), nil)
		d.audit(tag, cmd, false, err.Error())
		return
	}
	success, message, readBack := d.commandReadBack(ctx, c, tag, ref, cmd.Value, status)
	log.Printf("%s command %s: %s", logPrefix, tag.Code, message)
	d.publishWriteResult(cmd.TagID, success, message, readBack)
	d.audit(tag, cmd, success, message)
}

func (d *Driver) commandReadBack(ctx context.Context, c *knx.Client, tag *models.Tag, ref knx.PointRef, written interface{},
	status chan knx.Telegram) (success bool, message string, readBack interface{}) {
	var tg knx.Telegram
	got := false
	if ref.Write != ref.Status {
		select {
		case tg = <-status:
			got = true
		case <-time.After(readBackWait):
		}
	}
	if !got {
		// Same address, or the actuator did not report: ask.
		status = d.waitFor(ref.Status)
		if err := c.Send(ctx, knx.Telegram{Dst: ref.Status, APCI: knx.APCIRead}); err == nil {
			select {
			case tg = <-status:
				got = true
			case <-time.After(readBackWait):
			}
		}
	}
	if !got {
		return true, fmt.Sprintf("written to %s, the bus took it; no device answered the read of %s", ref.Write, ref.Status), nil
	}
	v, err := ref.DPT.Decode(tg.Payload)
	if err != nil {
		return true, fmt.Sprintf("written to %s; the status %s does not decode: %v", ref.Write, ref.Status, err), nil
	}
	want, _ := ref.DPT.Decode(mustEncode(ref.DPT, written))
	if !models.SameValue(numeric(want), numeric(v), tag.DataType) {
		return false, fmt.Sprintf("written to %s, but %s reports %v", ref.Write, ref.Status, v), v
	}
	if ref.Write != ref.Status {
		return true, fmt.Sprintf("written to %s and confirmed by %s", ref.Write, ref.Status), v
	}
	return true, fmt.Sprintf("written to %s and read back", ref.Write), v
}

func mustEncode(d knx.DPT, v interface{}) knx.Payload {
	p, _ := d.Encode(v)
	return p
}

// numeric is a decoded value as SameValue compares it.
func numeric(v interface{}) interface{} {
	switch x := v.(type) {
	case int64:
		return float64(x)
	case bool:
		return x
	}
	return v
}

// audit records what the bus did with a command (who asked is in core-api's
// own entry).
func (d *Driver) audit(tag *models.Tag, cmd *models.WriteCommand, success bool, message string) {
	source := fmt.Sprintf("driver-knx:%d", d.gatewayID)
	details, _ := json.Marshal(map[string]interface{}{"tag_id": tag.ID, "code": tag.Code, "value": cmd.Value,
		"result": message, "gateway_id": d.gatewayID})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := d.database.ExecContext(ctx, `
		INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success)
		VALUES (NULL, $1, 'knx.command', '0.0.0.0', $2, $3, $4)`, source, "openedge/"+source, details, success); err != nil {
		log.Printf("%s audit: %v", logPrefix, err)
	}
}
