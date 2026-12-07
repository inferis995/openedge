package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/commands"
	"github.com/ralph/industrial-edge-middleware/internal/iec104"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/telecontrol"
)

// Commands: a write from the platform (gated by core-api: the gateway's
// writes_enabled, the user's rights, the organization) becomes a command
// to the station — select, then execute, each confirmed, then terminated.

// WriteResult is what a driver reports on cmd/write/result/{gateway}.
type WriteResult struct {
	TagID     int         `json:"tag_id"`
	Success   bool        `json:"success"`
	Message   string      `json:"message"`
	ReadBack  interface{} `json:"read_back,omitempty"`
	Timestamp int64       `json:"ts"`
}

func (d *Driver) publishWriteResult(tagID int, success bool, message string) {
	payload, _ := json.Marshal(WriteResult{TagID: tagID, Success: success, Message: message, Timestamp: time.Now().UnixMilli()})
	_ = d.mqtt.PublishWithQoS(fmt.Sprintf("cmd/write/result/%d", d.gatewayID), string(payload), 1, false)
}

func (d *Driver) handleWriteCommand(_ string, payload []byte) {
	var cmd models.WriteCommand
	if err := json.Unmarshal(payload, &cmd); err != nil {
		d.publishWriteResult(0, false, "invalid command payload")
		return
	}
	maxAge := commands.MaxAgeFromDB(context.Background(), d.database)
	if ok, age := commands.Fresh(cmd.IssuedAt, time.Now(), maxAge); !ok {
		d.publishWriteResult(cmd.TagID, false, commands.RefusalMessage(age, maxAge))
		return
	}
	go d.executeCommand(&cmd)
}

// commandTarget finds the tag and checks again, here, that commands are on.
func (d *Driver) commandTarget(cmd *models.WriteCommand) (*models.Tag, iec104.PointRef, error) {
	cfg := d.cfg()
	if cfg == nil {
		return nil, iec104.PointRef{}, fmt.Errorf("the driver has no configuration")
	}
	if !cfg.IEC.WritesEnabled {
		return nil, iec104.PointRef{}, fmt.Errorf("commands are off for this gateway (writes_enabled)")
	}
	if cmd.Release {
		return nil, iec104.PointRef{}, fmt.Errorf("IEC 104 has no command priorities to release: send the value wanted")
	}
	for i := range cfg.Tags {
		if cfg.Tags[i].ID == cmd.TagID {
			t := &cfg.Tags[i]
			ref, err := iec104.ParsePointRef(t.Code)
			return t, ref, err
		}
	}
	return nil, iec104.PointRef{}, fmt.Errorf("tag %d is not on this gateway", cmd.TagID)
}

func (d *Driver) executeCommand(cmd *models.WriteCommand) {
	tag, ref, err := d.commandTarget(cmd)
	if err != nil {
		log.Printf("%s refused command for tag %d: %v", logPrefix, cmd.TagID, err)
		d.publishWriteResult(cmd.TagID, false, err.Error())
		return
	}
	typ, ioa, err := ref.CommandType(tag.DataType)
	var value float64
	if err == nil {
		value, err = iec104.CommandValue(typ, cmd.Value)
	}
	c := d.currentClient()
	if err == nil && c == nil {
		err = fmt.Errorf("the gateway is disabled")
	}
	if err != nil {
		d.publishWriteResult(cmd.TagID, false, err.Error())
		d.audit(tag, cmd, false, err.Error())
		return
	}
	sbo := d.cfg().IEC.SBO
	timeout := d.cfg().IEC.CommandTimeout*3 + 5*time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	res, err := c.Command(ctx, typ, ref.CA, ioa, value, sbo)
	var msg string
	switch {
	case err != nil:
		msg = fmt.Sprintf("%s to %d/%d: %v", typ, ref.CA, ioa, err)
	case res.Terminated:
		msg = "confirmed and terminated by the station"
	default:
		msg = "confirmed by the station (no termination)"
	}
	if err == nil && sbo {
		msg = "selected, executed, " + msg
	}
	log.Printf("%s command %s (%s %v): %s", logPrefix, tag.Code, typ, value, msg)
	d.publishWriteResult(cmd.TagID, err == nil, msg)
	d.audit(tag, cmd, err == nil, msg)
}

// audit records what the station did with a command (who asked is in
// core-api's own entry).
func (d *Driver) audit(tag *models.Tag, cmd *models.WriteCommand, success bool, message string) {
	source := fmt.Sprintf("driver-iec104:%d", d.gatewayID)
	details, _ := json.Marshal(map[string]interface{}{"tag_id": tag.ID, "code": tag.Code, "value": cmd.Value,
		"result": message, "gateway_id": d.gatewayID})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := d.database.ExecContext(ctx, `
		INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success)
		VALUES (NULL, $1, 'iec104.command', '0.0.0.0', $2, $3, $4)`, source, "openedge/"+source, details, success); err != nil {
		log.Printf("%s audit: %v", logPrefix, err)
	}
}

// Discovery: on request (sys/iec104/discover/{gateway}) a general and a
// counter interrogation, then every point the station has reported since
// the driver started goes to telecontrol_points for import.

func (d *Driver) handleDiscover(_ string, _ []byte) {
	select {
	case d.discoverCh <- struct{}{}:
	default:
	}
}

func (d *Driver) discover() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	_ = telecontrol.SetDiscovery(ctx, d.database, d.gatewayID, "IEC_104", "running", "")
	c := d.currentClient()
	var err error
	if c == nil {
		err = fmt.Errorf("the gateway is disabled")
	} else if up, _ := c.Connected(); !up {
		err = fmt.Errorf("no connection to the station")
	}
	if err == nil {
		err = c.Interrogate(ctx)
	}
	if err == nil {
		if cerr := c.CounterInterrogate(ctx); cerr != nil {
			log.Printf("%s counter interrogation: %v", logPrefix, cerr)
		}
		time.Sleep(500 * time.Millisecond) // the last objects of the image
	}
	d.linkMu.Lock()
	pts := make([]telecontrol.Point, 0, len(d.seen))
	for k := range d.seen {
		pts = append(pts, d.seen[k])
	}
	d.linkMu.Unlock()
	sort.Slice(pts, func(i, j int) bool { return pts[i].Address < pts[j].Address })
	if serr := telecontrol.SavePoints(ctx, d.database, d.gatewayID, pts); serr != nil && err == nil {
		err = serr
	}
	status, msg := "done", ""
	if err != nil {
		status, msg = "error", err.Error()
	}
	_ = telecontrol.SetDiscovery(ctx, d.database, d.gatewayID, "IEC_104", status, msg)
	log.Printf("%s discovery %s: %d points", logPrefix, status, len(pts))
}
