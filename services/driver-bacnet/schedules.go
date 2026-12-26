package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
)

// scheduleRequest is what core-api asks about the schedules and calendars of a
// device, on sys/bacnet/schedule/{gateway}:
//
//	{"op": "refresh", "device": 1001}
//	{"op": "write", "device": 1001, "kind": "schedule", "instance": 1, "doc": {...}, "user": "mario"}
//
// What they hold goes to bacnet_schedules, where core-api shows it.
type scheduleRequest struct {
	Op       string              `json:"op"`
	Device   uint32              `json:"device"`
	Kind     string              `json:"kind"`
	Instance uint32              `json:"instance"`
	Doc      *bacnet.ScheduleDoc `json:"doc"`
	User     string              `json:"user"`
}

func (p *protocol) onSchedule(_ string, payload []byte) {
	var req scheduleRequest
	if json.Unmarshal(payload, &req) != nil || req.Device >= bacnet.MaxInstance {
		return
	}
	n := p.network()
	if n == nil {
		log.Printf("the schedules of device %d: %v", req.Device, errOff)
		return
	}
	n.spawn("the schedules", func() {
		n.schedules.Lock()
		defer n.schedules.Unlock()
		ctx, cancel := context.WithTimeout(n.ctx, 5*time.Minute)
		defer cancel()
		switch req.Op {
		case "refresh":
			if err := n.refreshSchedules(ctx, req.Device); err != nil {
				log.Printf("the schedules of device %d: %v", req.Device, err)
			}
		case "write":
			n.changeSchedule(ctx, &req)
		}
	})
}

// refreshSchedules reads every schedule and calendar of a device.
func (n *network) refreshSchedules(ctx context.Context, id uint32) error {
	c, dev, err := n.speak(id)
	if err != nil {
		return err
	}
	list, err := c.ObjectList(ctx, dev)
	if err != nil {
		return err
	}
	seen := []string{}
	for _, o := range list {
		if o.Type == bacnet.ObjectSchedule || o.Type == bacnet.ObjectCalendar {
			seen = append(seen, fmt.Sprintf("%d:%d", o.Type, o.Instance))
			doc, err := readSchedule(ctx, c, dev.Addr, o)
			n.saveSchedule(ctx, id, o, &doc, err)
		}
	}
	_, err = n.r.DB.ExecContext(ctx, `DELETE FROM bacnet_schedules WHERE gateway_id = $1 AND device_instance = $2
		AND NOT object_type || ':' || object_instance = ANY($3)`, n.r.GatewayID, id, pq.Array(seen))
	return err
}

// readSchedule reads what a schedule or a calendar holds.
func readSchedule(ctx context.Context, c *bacnet.Client, addr bacnet.Address, o bacnet.ObjectID) (doc bacnet.ScheduleDoc, err error) {
	name, _ := c.ReadProperty(ctx, addr, o, bacnet.PropObjectName, nil)
	now, _ := c.ReadProperty(ctx, addr, o, bacnet.PropPresentValue, nil)
	if o.Type == bacnet.ObjectCalendar {
		raw, err := c.ReadPropertyRaw(ctx, addr, o, bacnet.PropDateList)
		if err != nil {
			return doc, err
		}
		dates, err := bacnet.DecodeDateList(raw)
		if err != nil {
			return doc, err
		}
		return bacnet.CalendarDocOf(o.Instance, text(name), now, dates), nil
	}
	raw, err := c.ReadPropertyRaw(ctx, addr, o, bacnet.PropWeeklySchedule)
	if err != nil {
		return doc, err
	}
	week, err := bacnet.DecodeWeeklySchedule(raw)
	if err != nil {
		return doc, err
	}
	var exceptions []bacnet.SpecialEvent
	raw, err = c.ReadPropertyRaw(ctx, addr, o, bacnet.PropExceptionSchedule)
	if err == nil {
		exceptions, err = bacnet.DecodeExceptionSchedule(raw)
	}
	if err != nil && !bacnet.IsMissing(err) { // a schedule can do without
		return doc, err
	}
	def, _ := c.ReadProperty(ctx, addr, o, bacnet.PropScheduleDefault, nil)
	return bacnet.ScheduleDocOf(o.Instance, text(name), now, def, &week, exceptions), nil
}

func (n *network) saveSchedule(ctx context.Context, id uint32, o bacnet.ObjectID, doc *bacnet.ScheduleDoc, failure error) {
	var body interface{}
	reason := ""
	if failure != nil {
		reason = failure.Error()
	} else if b, err := json.Marshal(doc); err == nil {
		body = b
	}
	if _, err := n.r.DB.ExecContext(ctx, `
		INSERT INTO bacnet_schedules AS s (gateway_id, device_instance, object_type, object_instance, name, doc, read_at, error)
		VALUES ($1, $2, $3, $4, $5, $6, now(), NULLIF($7, ''))
		ON CONFLICT (gateway_id, device_instance, object_type, object_instance) DO UPDATE SET
			name = CASE WHEN EXCLUDED.doc IS NULL THEN s.name ELSE EXCLUDED.name END,
			doc = COALESCE(EXCLUDED.doc, s.doc), read_at = now(), error = EXCLUDED.error`,
		n.r.GatewayID, id, o.Type, o.Instance, doc.Name, body, reason); err != nil {
		log.Printf("%s of device %d: %v", o, id, err)
	}
}

// changeSchedule changes a schedule (the week and the exceptions) or a calendar
// (the dates), and reads it back: what is stored is what the device holds.
func (n *network) changeSchedule(ctx context.Context, req *scheduleRequest) {
	o := bacnet.ObjectID{Type: bacnet.ObjectSchedule, Instance: req.Instance}
	if req.Kind == "calendar" {
		o.Type = bacnet.ObjectCalendar
	}
	c, dev, err := n.speak(req.Device)
	if err == nil {
		err = n.writeSchedule(ctx, c, dev.Addr, req, o)
		// Before the outcome: whoever sees "written" sees what it holds.
		doc, failure := readSchedule(ctx, c, dev.Addr, o)
		n.saveSchedule(ctx, req.Device, o, &doc, failure)
	}
	status, reason := "written", ""
	if err != nil {
		status, reason = "failed", err.Error()
	}
	log.Printf("%s of device %d, changed by %q: %s %s", o, req.Device, req.User, status, reason)
	if _, err := n.r.DB.ExecContext(ctx, `
		UPDATE bacnet_schedules SET write_status = $5, write_error = NULLIF($6, ''), written_at = now(), written_by = $7
		WHERE gateway_id = $1 AND device_instance = $2 AND object_type = $3 AND object_instance = $4`,
		n.r.GatewayID, req.Device, o.Type, o.Instance, status, reason, req.User); err != nil {
		log.Printf("%s of device %d: %v", o, req.Device, err)
	}
	n.auditEntry("bacnet.schedule", map[string]interface{}{"device": req.Device, "object": o.String(), "user": req.User,
		"result": cmp.Or(reason, status), "gateway_id": n.r.GatewayID}, err == nil)
}

func (n *network) writeSchedule(ctx context.Context, c *bacnet.Client, addr bacnet.Address, req *scheduleRequest, o bacnet.ObjectID) error {
	if !n.cfg.WritesEnabled {
		return errWritesOff
	}
	if req.Doc == nil {
		return errors.New("no schedule to write")
	}
	if o.Type == bacnet.ObjectCalendar {
		dates, err := bacnet.DatesOf(req.Doc)
		if err != nil {
			return err
		}
		raw, err := bacnet.EncodeDateList(dates)
		if err != nil {
			return err
		}
		return c.WritePropertyRaw(ctx, addr, o, bacnet.PropDateList, raw)
	}
	// The values are of the type the device's schedule has, whatever the
	// request says.
	current, err := readSchedule(ctx, c, addr, o)
	if err != nil {
		return fmt.Errorf("reading the schedule first: %w", err)
	}
	week, exceptions, err := bacnet.ScheduleOf(req.Doc, current.ValueType)
	if err != nil {
		return err
	}
	rawWeek, err := bacnet.EncodeWeeklySchedule(&week)
	if err != nil {
		return err
	}
	rawExceptions, err := bacnet.EncodeExceptionSchedule(exceptions)
	if err != nil {
		return err
	}
	if err := c.WritePropertyRaw(ctx, addr, o, bacnet.PropWeeklySchedule, rawWeek); err != nil {
		return fmt.Errorf("the week: %w", err)
	}
	if err := c.WritePropertyRaw(ctx, addr, o, bacnet.PropExceptionSchedule, rawExceptions); err != nil &&
		(len(exceptions) > 0 || !bacnet.IsMissing(err)) {
		return fmt.Errorf("the exceptions, after the week was written: %w", err)
	}
	return nil
}
