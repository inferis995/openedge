package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
)

// Schedules and calendars of the devices: read on request into
// bacnet_schedules, where core-api shows them; changed on request, when the
// gateway allows commands, then read again. Asked on sys/bacnet/schedule/
// {gateway}:
//
//	{"op": "refresh", "device": 1001}
//	{"op": "write", "device": 1001, "kind": "schedule", "instance": 1, "doc": {...}, "user": "mario"}

type scheduleRequest struct {
	Op       string              `json:"op"`
	Device   uint32              `json:"device"`
	Kind     string              `json:"kind"`
	Instance uint32              `json:"instance"`
	Doc      *bacnet.ScheduleDoc `json:"doc"`
	User     string              `json:"user"`
}

var scheduleMu sync.Mutex // one schedule job at a time

func scheduleTopic(gatewayID int) string { return fmt.Sprintf("sys/bacnet/schedule/%d", gatewayID) }

func (d *Driver) handleScheduleRequest(_ string, payload []byte) {
	var req scheduleRequest
	if json.Unmarshal(payload, &req) != nil || req.Device >= bacnet.MaxInstance {
		return
	}
	go func() {
		scheduleMu.Lock()
		defer scheduleMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		switch req.Op {
		case "refresh":
			if err := d.refreshSchedules(ctx, req.Device); err != nil {
				log.Printf("%s schedules of device %d: %v", logPrefix, req.Device, err)
			}
		case "write":
			d.writeSchedule(ctx, &req)
		}
	}()
}

func (d *Driver) scheduleDevice(ctx context.Context, inst uint32) (*bacnet.Client, bacnet.Address, error) {
	c, _ := d.net.currentClient()
	if c == nil {
		return nil, bacnet.Address{}, fmt.Errorf("the BACnet client is not running")
	}
	st, err := d.net.resolve(ctx, c, inst)
	if err != nil {
		return nil, bacnet.Address{}, err
	}
	d.net.mu.Lock()
	addr := st.dev.Addr
	d.net.mu.Unlock()
	return c, addr, nil
}

// refreshSchedules reads every schedule and calendar of a device.
func (d *Driver) refreshSchedules(ctx context.Context, inst uint32) error {
	c, addr, err := d.scheduleDevice(ctx, inst)
	if err != nil {
		return err
	}
	d.net.mu.Lock()
	dev := d.net.devices[inst].dev
	d.net.mu.Unlock()
	list, err := c.ObjectList(ctx, dev)
	if err != nil {
		return err
	}
	seen := map[bacnet.ObjectID]bool{}
	for _, o := range list {
		if o.Type != bacnet.ObjectSchedule && o.Type != bacnet.ObjectCalendar {
			continue
		}
		seen[o] = true
		doc, rerr := readScheduleDoc(ctx, c, addr, o)
		d.saveSchedule(ctx, inst, o, &doc, rerr)
	}
	return d.dropMissingSchedules(ctx, inst, seen)
}

// readScheduleDoc reads a schedule's or calendar's properties.
func readScheduleDoc(ctx context.Context, c *bacnet.Client, addr bacnet.Address, o bacnet.ObjectID) (bacnet.ScheduleDoc, error) {
	name, _ := c.ReadProperty(ctx, addr, o, bacnet.PropObjectName, nil)
	pv, _ := c.ReadProperty(ctx, addr, o, bacnet.PropPresentValue, nil)
	if o.Type == bacnet.ObjectCalendar {
		raw, err := c.ReadPropertyRaw(ctx, addr, o, bacnet.PropDateList)
		if err != nil {
			return bacnet.ScheduleDoc{}, err
		}
		dates, err := bacnet.DecodeDateList(raw)
		if err != nil {
			return bacnet.ScheduleDoc{}, err
		}
		return bacnet.CalendarDocOf(o.Instance, text(name), pv, dates), nil
	}
	raw, err := c.ReadPropertyRaw(ctx, addr, o, bacnet.PropWeeklySchedule)
	if err != nil {
		return bacnet.ScheduleDoc{}, err
	}
	week, err := bacnet.DecodeWeeklySchedule(raw)
	if err != nil {
		return bacnet.ScheduleDoc{}, err
	}
	var exc []bacnet.SpecialEvent
	// The exception schedule is optional: a schedule without one is fine.
	if raw, eerr := c.ReadPropertyRaw(ctx, addr, o, bacnet.PropExceptionSchedule); eerr == nil {
		if exc, err = bacnet.DecodeExceptionSchedule(raw); err != nil {
			return bacnet.ScheduleDoc{}, err
		}
	}
	def, _ := c.ReadProperty(ctx, addr, o, bacnet.PropScheduleDefault, nil)
	return bacnet.ScheduleDocOf(o.Instance, text(name), pv, def, &week, exc), nil
}

func (d *Driver) saveSchedule(ctx context.Context, dev uint32, o bacnet.ObjectID, doc *bacnet.ScheduleDoc, readErr error) {
	errText := ""
	var raw []byte
	if readErr != nil {
		errText = readErr.Error()
	} else {
		raw, _ = json.Marshal(doc)
	}
	if _, err := d.database.ExecContext(ctx, `
		INSERT INTO bacnet_schedules (gateway_id, device_instance, object_type, object_instance, name, doc, read_at, error)
		VALUES ($1, $2, $3, $4, $5, $6, now(), NULLIF($7, ''))
		ON CONFLICT (gateway_id, device_instance, object_type, object_instance) DO UPDATE SET
			name = CASE WHEN EXCLUDED.doc IS NULL THEN bacnet_schedules.name ELSE EXCLUDED.name END,
			doc = COALESCE(EXCLUDED.doc, bacnet_schedules.doc),
			read_at = now(), error = EXCLUDED.error`,
		d.gatewayID, int64(dev), int(o.Type), int64(o.Instance), doc.Name, nullJSON(raw), errText); err != nil {
		log.Printf("%s saving schedule %s: %v", logPrefix, o, err)
	}
}

func nullJSON(b []byte) interface{} {
	if len(b) == 0 {
		return nil
	}
	return b
}

func (d *Driver) dropMissingSchedules(ctx context.Context, dev uint32, seen map[bacnet.ObjectID]bool) error {
	rows, err := d.database.QueryContext(ctx, `SELECT object_type, object_instance FROM bacnet_schedules
		WHERE gateway_id = $1 AND device_instance = $2`, d.gatewayID, int64(dev))
	if err != nil {
		return err
	}
	var gone []bacnet.ObjectID
	for rows.Next() {
		var typ int
		var inst int64
		if rows.Scan(&typ, &inst) == nil {
			o := bacnet.ObjectID{Type: uint16(typ), Instance: uint32(inst)}
			if !seen[o] {
				gone = append(gone, o)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_ = rows.Close()
	for _, o := range gone {
		_, _ = d.database.ExecContext(ctx, `DELETE FROM bacnet_schedules WHERE gateway_id = $1 AND device_instance = $2
			AND object_type = $3 AND object_instance = $4`, d.gatewayID, int64(dev), int(o.Type), int64(o.Instance))
	}
	return nil
}

// writeSchedule changes a schedule (weekly and exceptions) or a calendar
// (dates), then reads it again so what is stored is what the device holds.
func (d *Driver) writeSchedule(ctx context.Context, req *scheduleRequest) {
	o := bacnet.ObjectID{Type: bacnet.ObjectSchedule, Instance: req.Instance}
	if req.Kind == "calendar" {
		o.Type = bacnet.ObjectCalendar
	}
	err := d.doWriteSchedule(ctx, req, o)
	status, errText := "written", ""
	if err != nil {
		status, errText = "failed", err.Error()
		log.Printf("%s writing %s of device %d: %v", logPrefix, o, req.Device, err)
	} else {
		log.Printf("%s %s of device %d written by %s", logPrefix, o, req.Device, req.User)
	}
	// Read back first, then say how it went: whoever sees "written" sees
	// what the device holds.
	if c, addr, rerr := d.scheduleDevice(ctx, req.Device); rerr == nil {
		doc, readErr := readScheduleDoc(ctx, c, addr, o)
		d.saveSchedule(ctx, req.Device, o, &doc, readErr)
	}
	if _, uerr := d.database.ExecContext(ctx, `
		UPDATE bacnet_schedules SET write_status = $5, write_error = NULLIF($6, ''), written_at = now(), written_by = $7
		WHERE gateway_id = $1 AND device_instance = $2 AND object_type = $3 AND object_instance = $4`,
		d.gatewayID, int64(req.Device), int(o.Type), int64(o.Instance), status, errText, req.User); uerr != nil {
		log.Printf("%s schedule status: %v", logPrefix, uerr)
	}
	d.auditSchedule(req, o, err)
}

func (d *Driver) doWriteSchedule(ctx context.Context, req *scheduleRequest, o bacnet.ObjectID) error {
	cfg := d.cfg()
	if cfg == nil || !cfg.BACnet.WritesEnabled {
		return fmt.Errorf("commands are off for this gateway (writes_enabled)")
	}
	if req.Doc == nil {
		return fmt.Errorf("no schedule to write")
	}
	c, addr, err := d.scheduleDevice(ctx, req.Device)
	if err != nil {
		return err
	}
	if o.Type == bacnet.ObjectCalendar {
		dates, derr := bacnet.DatesOf(req.Doc)
		if derr != nil {
			return derr
		}
		b, eerr := bacnet.EncodeDateList(dates)
		if eerr != nil {
			return eerr
		}
		return c.WritePropertyRaw(ctx, addr, o, bacnet.PropDateList, b)
	}
	// The values go in the type the schedule has in the device, whatever the
	// request says.
	current, err := readScheduleDoc(ctx, c, addr, o)
	if err != nil {
		return fmt.Errorf("reading the schedule first: %w", err)
	}
	week, events, err := bacnet.ScheduleOf(req.Doc, current.ValueType)
	if err != nil {
		return err
	}
	wb, err := bacnet.EncodeWeeklySchedule(&week)
	if err != nil {
		return err
	}
	if werr := c.WritePropertyRaw(ctx, addr, o, bacnet.PropWeeklySchedule, wb); werr != nil {
		return fmt.Errorf("weekly schedule: %w", werr)
	}
	eb, err := bacnet.EncodeExceptionSchedule(events)
	if err != nil {
		return err
	}
	if err := c.WritePropertyRaw(ctx, addr, o, bacnet.PropExceptionSchedule, eb); err != nil {
		return fmt.Errorf("exceptions: %w", err)
	}
	return nil
}

func (d *Driver) auditSchedule(req *scheduleRequest, o bacnet.ObjectID, err error) {
	source := fmt.Sprintf("driver-bacnet:%d", d.gatewayID)
	result := "written"
	if err != nil {
		result = err.Error()
	}
	details, _ := json.Marshal(map[string]interface{}{"device": req.Device, "object": o.String(), "user": req.User,
		"result": result, "gateway_id": d.gatewayID})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, aerr := d.database.ExecContext(ctx, `
		INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success)
		VALUES (NULL, $1, 'bacnet.schedule', '0.0.0.0', $2, $3, $4)`, source, "openedge/"+source, details, err == nil); aerr != nil {
		log.Printf("%s audit: %v", logPrefix, aerr)
	}
}
