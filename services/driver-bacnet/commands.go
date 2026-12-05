package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/commands"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Commands: a write from the platform (API, i3X, CLI, MCP, recipes,
// sys/write, all gated by core-api) becomes a BACnet WriteProperty of the
// point's present value at the gateway's priority; a release relinquishes
// that priority. The device is read back, priority array included, and the
// result says who holds the point now.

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
	// A command is executed only while it is fresh: see internal/commands.
	maxAge := commands.MaxAgeFromDB(context.Background(), d.database)
	if ok, age := commands.Fresh(cmd.IssuedAt, time.Now(), maxAge); !ok {
		d.publishWriteResult(cmd.TagID, false, commands.RefusalMessage(age, maxAge), nil)
		return
	}
	go d.executeCommand(&cmd)
}

// commandTarget finds the tag a command is for and checks, again here, that
// its point may be commanded: the gateway's setting may have changed since
// core-api looked, and the driver is the last place that can say no.
func (d *Driver) commandTarget(cmd *models.WriteCommand) (*models.Tag, bacnet.PointRef, uint8, error) {
	cfg := d.cfg()
	if cfg == nil {
		return nil, bacnet.PointRef{}, 0, fmt.Errorf("the driver has no configuration")
	}
	if !cfg.BACnet.WritesEnabled {
		return nil, bacnet.PointRef{}, 0, fmt.Errorf("commands are off for this gateway (writes_enabled)")
	}
	var tag *models.Tag
	for i := range cfg.Tags {
		if cfg.Tags[i].ID == cmd.TagID {
			tag = &cfg.Tags[i]
		}
	}
	if tag == nil {
		return nil, bacnet.PointRef{}, 0, fmt.Errorf("tag %d is not on this gateway", cmd.TagID)
	}
	ref, err := bacnet.ParsePointRef(tag.Code)
	if err != nil {
		return nil, ref, 0, err
	}
	if ref.Device == bacnet.NoDevice {
		ref.Device = cfg.BACnet.DefaultDevice
	}
	switch {
	case ref.Device == bacnet.NoDevice:
		return nil, ref, 0, fmt.Errorf("tag %q names no device", tag.Code)
	case ref.Property != bacnet.PropPresentValue || ref.Index != nil:
		return nil, ref, 0, fmt.Errorf("only a present value is commanded")
	case !bacnet.IsCommandable(ref.Object.Type):
		return nil, ref, 0, fmt.Errorf("%s points are not commanded", bacnet.ObjectTypeName(ref.Object.Type))
	}
	return tag, ref, cfg.BACnet.WritePriority, nil
}

func (d *Driver) executeCommand(cmd *models.WriteCommand) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	tag, ref, prio, err := d.commandTarget(cmd)
	if err != nil {
		log.Printf("%s refused command for tag %d: %v", logPrefix, cmd.TagID, err)
		d.publishWriteResult(cmd.TagID, false, err.Error(), nil)
		return
	}
	var value interface{} // nil: release
	if !cmd.Release {
		if value, err = bacnet.PresentValueFor(ref.Object.Type, cmd.Value); err != nil {
			d.publishWriteResult(cmd.TagID, false, err.Error(), nil)
			return
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, _ := d.net.currentClient()
	if c == nil {
		d.publishWriteResult(cmd.TagID, false, "the BACnet client is not running", nil)
		return
	}
	st, err := d.net.resolve(ctx, c, ref.Device)
	if err != nil {
		d.publishWriteResult(cmd.TagID, false, err.Error(), nil)
		return
	}
	d.net.mu.Lock()
	addr := st.dev.Addr
	d.net.mu.Unlock()
	if err := c.WriteProperty(ctx, addr, ref.Object, bacnet.PropPresentValue, nil, value, prio); err != nil {
		log.Printf("%s command %s at priority %d: %v", logPrefix, tag.Code, prio, err)
		d.publishWriteResult(cmd.TagID, false, fmt.Sprintf("the device refused: %v", err), nil)
		return
	}
	success, message, readBack := d.commandReadBack(ctx, c, addr, ref.Object, prio, value, tag)
	log.Printf("%s command %s at priority %d: %s", logPrefix, tag.Code, prio, message)
	d.publishWriteResult(cmd.TagID, success, message, readBack)
	d.audit(tag, cmd, prio, success, message)
}

// commandReadBack reads the present value and the priority array: success is
// our slot holding what was written (or empty after a release). A higher
// priority holding the point is said, not hidden: the command is in place
// and takes effect when that priority is released.
func (d *Driver) commandReadBack(ctx context.Context, c *bacnet.Client, addr bacnet.Address, obj bacnet.ObjectID, prio uint8, written interface{}, tag *models.Tag) (success bool, message string, readBack interface{}) {
	res, err := c.ReadPropertyMultiple(ctx, addr, []bacnet.ReadRequest{{Object: obj, Properties: []bacnet.PropertyRef{
		{Property: bacnet.PropPresentValue}, {Property: bacnet.PropPriorityArray},
	}}})
	if err != nil || len(res) != 2 || res[0].Err != nil {
		return true, fmt.Sprintf("written at priority %d; could not read it back: %v", prio, err), nil
	}
	pv, _ := tagValue(res[0].Value, tag.DataType)
	slots, _ := res[1].Value.([]interface{})
	active := 0
	for i, v := range slots {
		if v != nil {
			active = i + 1
			break
		}
	}
	var ours interface{}
	if int(prio) <= len(slots) {
		ours = slots[prio-1]
	}
	if written == nil {
		if ours != nil {
			return false, fmt.Sprintf("released, but priority %d still holds %v", prio, ours), pv
		}
		if active == 0 {
			return true, fmt.Sprintf("released priority %d: the point is at its relinquish default, %v", prio, pv), pv
		}
		return true, fmt.Sprintf("released priority %d: priority %d now holds the point at %v", prio, active, pv), pv
	}
	want, _ := tagValue(written, tag.DataType)
	got, _ := tagValue(ours, tag.DataType)
	if ours == nil || !models.SameValue(want, got, tag.DataType) {
		return false, fmt.Sprintf("written, but priority %d holds %v", prio, ours), pv
	}
	if active != 0 && active < int(prio) {
		return true, fmt.Sprintf("written at priority %d; priority %d is higher and holds the point at %v", prio, active, pv), pv
	}
	return true, fmt.Sprintf("written at priority %d and read back", prio), pv
}

// audit records a command executed on a building system: who asked is in
// core-api's own entry; this one says what the device did with it. Written
// here rather than through internal/audit, which brings core-api's
// authentication (and its JWT_SECRET requirement) with it.
func (d *Driver) audit(tag *models.Tag, cmd *models.WriteCommand, prio uint8, success bool, message string) {
	action := "bacnet.command"
	if cmd.Release {
		action = "bacnet.release"
	}
	source := fmt.Sprintf("driver-bacnet:%d", d.gatewayID)
	details, _ := json.Marshal(map[string]interface{}{"tag_id": tag.ID, "code": tag.Code, "value": cmd.Value,
		"priority": prio, "result": message, "gateway_id": d.gatewayID})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := d.database.ExecContext(ctx, `
		INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success)
		VALUES (NULL, $1, $2, '0.0.0.0', $3, $4, $5)`, source, action, "openedge/"+source, details, success); err != nil {
		log.Printf("%s audit: %v", logPrefix, err)
	}
}
