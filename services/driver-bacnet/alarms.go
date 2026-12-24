package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// The devices' own alarms. A controller that detects a high temperature, a
// fan failure or a filter alarm reports it as a BACnet event: in a
// notification to the recipients its notification class lists, and in the
// active events it gives to GetEventInformation. Both are taken here and
// kept as OpenEdge alarms, one per occurrence: raised when the object leaves
// normal, cleared when it returns, acknowledged when the device says so —
// and an acknowledgement given in OpenEdge is sent to the device
// (AcknowledgeAlarm), which is where a building operator expects it.
//
// One goroutine owns the state; notifications, polls and acknowledgements
// reach it as jobs.

type alarmKey struct {
	device uint32
	obj    bacnet.ObjectID
}

type openAlarm struct {
	eventID     int
	state       uint32
	stamp       bacnet.TimeStamp
	ackRequired bool
	acked       bool
}

type alarmSync struct {
	d     *Driver
	jobs  chan func()
	open  map[alarmKey]*openAlarm
	noGEI map[uint32]bool // devices without GetEventInformation
}

func newAlarmSync(d *Driver) *alarmSync {
	return &alarmSync{d: d, jobs: make(chan func(), 256), open: map[alarmKey]*openAlarm{}, noGEI: map[uint32]bool{}}
}

// submit queues a job; a full queue drops it with a log line rather than
// blocking the receive goroutine.
func (a *alarmSync) submit(job func()) {
	select {
	case a.jobs <- job:
	default:
		log.Printf("%s alarm queue full: an event was dropped (the next poll picks it up)", logPrefix)
	}
}

func (a *alarmSync) run(stop <-chan struct{}) {
	// Without them, an alarm already filed would be filed again, and its
	// first row never cleared: nothing is taken from the devices before.
	for !a.loadOpen() {
		select {
		case <-stop:
			return
		case <-time.After(5 * time.Second):
		}
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var last time.Time
	for {
		select {
		case <-stop:
			return
		case job := <-a.jobs:
			job()
		case now := <-ticker.C:
			cfg := a.d.cfg()
			if cfg == nil || !cfg.BACnet.Alarms || cfg.BACnet.AlarmPoll == 0 || now.Sub(last) < cfg.BACnet.AlarmPoll {
				continue
			}
			last = now
			a.poll()
		}
	}
}

// loadOpen takes back the alarms still open from before a restart.
func (a *alarmSync) loadOpen() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rows, err := a.d.database.QueryContext(ctx, `
		SELECT b.alarm_event_id, b.device_instance, b.object_type, b.object_instance, b.event_state,
		       b.event_stamp, b.ack_required, b.acked_in_device
		FROM bacnet_alarms b JOIN alarm_events e ON e.id = b.alarm_event_id
		WHERE b.gateway_id = $1 AND e.clear_time IS NULL`, a.d.gatewayID)
	if err != nil {
		log.Printf("%s open alarms: %v", logPrefix, err)
		return false
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var o openAlarm
		var dev, inst int64
		var typ int
		if rows.Scan(&o.eventID, &dev, &typ, &inst, &o.state, &o.stamp.Raw, &o.ackRequired, &o.acked) != nil {
			continue
		}
		a.open[alarmKey{uint32(dev), bacnet.ObjectID{Type: uint16(typ), Instance: uint32(inst)}}] = &o
	}
	if err := rows.Err(); err != nil {
		log.Printf("%s open alarms: %v", logPrefix, err)
		return false
	}
	return true
}

// onNotification takes an event notification (from the client goroutine).
func (a *alarmSync) onNotification(note *bacnet.EventNotification, _ bacnet.Address) {
	n := *note
	cfg := a.d.cfg()
	if cfg == nil || !cfg.BACnet.Alarms {
		return
	}
	a.submit(func() {
		key := alarmKey{n.Device, n.Object}
		if n.NotifyType == bacnet.NotifyAckNotification {
			a.deviceAcked(key, "BACnet device")
			return
		}
		a.apply(key, n.ToState, &n.TimeStamp, n.Priority, !n.AckRequired, n.AckRequired, n.MessageText)
	})
}

// poll asks every device with points on this gateway for its active events.
func (a *alarmSync) poll() {
	c, _ := a.d.net.currentClient()
	if c == nil {
		return
	}
	for _, inst := range a.d.net.deviceInstances() {
		if a.noGEI[inst] {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		st, err := a.d.net.resolve(ctx, c, inst)
		if err != nil {
			cancel()
			continue
		}
		a.d.net.mu.Lock()
		addr := st.dev.Addr
		a.d.net.mu.Unlock()
		list, err := c.GetEventInformation(ctx, addr)
		cancel()
		if err != nil {
			if bacnet.IsUnsupported(err) {
				a.noGEI[inst] = true
				log.Printf("%s device %d has no GetEventInformation: its alarms come only by notification", logPrefix, inst)
			}
			continue
		}
		a.reconcile(inst, list)
	}
}

// reconcile applies a device's active events, and returns to normal the
// open alarms it no longer lists.
func (a *alarmSync) reconcile(inst uint32, list []bacnet.EventSummary) {
	listed := map[bacnet.ObjectID]bool{}
	for i := range list {
		s := &list[i]
		listed[s.Object] = true
		tr := bacnet.TransitionOf(s.State)
		a.apply(alarmKey{inst, s.Object}, s.State, &s.Stamps[tr], s.Priorities[tr], s.Acked[tr], !s.Acked[tr], "")
	}
	for key := range a.open {
		if key.device == inst && !listed[key.obj] {
			a.apply(key, bacnet.EventStateNormal, &bacnet.TimeStamp{}, 0, true, false, "")
		}
	}
}

func sameStamp(x, y *bacnet.TimeStamp) bool { return bytes.Equal(x.Raw, y.Raw) }

// apply brings an object's alarm to the state the device reports.
func (a *alarmSync) apply(key alarmKey, state uint32, stamp *bacnet.TimeStamp, priority uint32, acked, ackRequired bool, text string) {
	cur := a.open[key]
	if state == bacnet.EventStateNormal {
		if cur != nil {
			a.clear(key, cur)
		}
		return
	}
	if cur != nil && cur.state == state && (len(stamp.Raw) == 0 || sameStamp(&cur.stamp, stamp)) {
		if acked && !cur.acked {
			a.deviceAcked(key, "BACnet device")
		}
		return
	}
	if cur != nil {
		a.clear(key, cur) // a new occurrence, or another state
	}
	a.raise(key, state, stamp, priority, acked, ackRequired, text)
}

// severityFor maps a BACnet event priority (0 most urgent) to OpenEdge's
// three: the standard's ranges for life and property safety (0–63) are
// critical, supervisory and trouble (64–127) warning, the rest info.
func severityFor(priority uint32) string {
	switch {
	case priority <= 63:
		return "critical"
	case priority <= 127:
		return "warning"
	}
	return "info"
}

func (a *alarmSync) raise(key alarmKey, state uint32, stamp *bacnet.TimeStamp, priority uint32, acked, ackRequired bool, text string) {
	tag, err := a.d.alarmTag(key)
	if err != nil || tag == nil {
		if err != nil {
			log.Printf("%s alarm on device %d %s: %v", logPrefix, key.device, key.obj, err)
		}
		return
	}
	at := stamp.Go(time.Local)
	if at.IsZero() || at.After(time.Now().Add(time.Minute)) {
		at = time.Now()
	}
	msg := fmt.Sprintf("BACnet %s: %s", bacnet.EventStateName(state), tag.Alias)
	if strings.TrimSpace(text) != "" {
		msg += " — " + strings.TrimSpace(text)
	}
	value := 0.0
	a.d.prevMu.Lock()
	if f, ok := toFloat(a.d.previous[tag.ID].value); ok {
		value = f
	}
	a.d.prevMu.Unlock()
	def := models.AlarmDefinition{AlarmType: "BACNET_" + strings.ToUpper(strings.ReplaceAll(bacnet.EventStateName(state), "-", "_")),
		Severity: severityFor(priority), Message: msg}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, err := a.d.database.BeginTx(ctx, nil)
	if err != nil {
		log.Printf("%s raising alarm: %v", logPrefix, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	var id int
	if err = tx.QueryRowContext(ctx, `
		INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, value_at_trigger, trigger_time)
		VALUES ($1, 'ACTIVE', $2, $3, $4, $5, $6) RETURNING id`,
		tag.ID, def.AlarmType, def.Severity, msg, value, at).Scan(&id); err != nil {
		log.Printf("%s raising alarm: %v", logPrefix, err)
		return
	}
	if _, err = tx.ExecContext(ctx, `
		INSERT INTO bacnet_alarms (alarm_event_id, gateway_id, device_instance, object_type, object_instance,
		                           event_state, event_stamp, ack_required, acked_in_device)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		id, a.d.gatewayID, int64(key.device), int(key.obj.Type), int64(key.obj.Instance), int64(state), stamp.Raw, ackRequired, acked); err != nil {
		log.Printf("%s raising alarm: %v", logPrefix, err)
		return
	}
	if err = tx.Commit(); err != nil {
		log.Printf("%s raising alarm: %v", logPrefix, err)
		return
	}
	a.open[key] = &openAlarm{eventID: id, state: state, stamp: *stamp, ackRequired: ackRequired, acked: acked}
	log.Printf("%s alarm %d raised: %s (device %d %s, priority %d)", logPrefix, id, msg, key.device, key.obj, priority)
	a.d.publishAlarmEvent(id, tag.ID, tag.Alias, def, value, "ACTIVE")
	if acked || !ackRequired {
		a.markAcked(id, "BACnet device")
	}
}

func (a *alarmSync) clear(key alarmKey, cur *openAlarm) {
	delete(a.open, key)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var tagID int
	var alias, typ, sev, msg string
	err := a.d.database.QueryRowContext(ctx, `
		UPDATE alarm_events e SET status = 'CLEARED', clear_time = now()
		FROM tags t WHERE e.id = $1 AND e.clear_time IS NULL AND t.id = e.tag_id
		RETURNING e.tag_id, t.alias, e.alarm_type, e.severity, COALESCE(e.message, '')`, cur.eventID).
		Scan(&tagID, &alias, &typ, &sev, &msg)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("%s clearing alarm %d: %v", logPrefix, cur.eventID, err)
		}
		return
	}
	log.Printf("%s alarm %d cleared (device %d %s back to normal)", logPrefix, cur.eventID, key.device, key.obj)
	a.d.publishAlarmEvent(cur.eventID, tagID, alias, models.AlarmDefinition{AlarmType: typ, Severity: sev, Message: msg}, 0, "CLEARED")
}

// deviceAcked records an acknowledgement the device reports.
func (a *alarmSync) deviceAcked(key alarmKey, who string) {
	cur := a.open[key]
	if cur == nil || cur.acked {
		return
	}
	cur.acked = true
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := a.d.database.ExecContext(ctx, `UPDATE bacnet_alarms SET acked_in_device = true WHERE alarm_event_id = $1`, cur.eventID); err != nil {
		log.Printf("%s alarm %d: %v", logPrefix, cur.eventID, err)
	}
	a.markAcked(cur.eventID, who)
}

// markAcked acknowledges the OpenEdge alarm, unless an operator already did.
func (a *alarmSync) markAcked(eventID int, who string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := a.d.database.ExecContext(ctx, `
		UPDATE alarm_events SET status = 'ACKNOWLEDGED', bg_ack_user = $2, ack_time = now()
		WHERE id = $1 AND ack_time IS NULL AND clear_time IS NULL`, eventID, who); err != nil {
		log.Printf("%s alarm %d: %v", logPrefix, eventID, err)
	}
}

// ackRequest is core-api asking, on sys/bacnet/ack/{gateway}, to send an
// operator's acknowledgement to the device.
type ackRequest struct {
	AlarmEventID int    `json:"alarm_event_id"`
	User         string `json:"user"`
}

func (a *alarmSync) onAckRequest(_ string, payload []byte) {
	var req ackRequest
	if json.Unmarshal(payload, &req) != nil || req.AlarmEventID <= 0 {
		return
	}
	a.submit(func() { a.acknowledgeInDevice(req) })
}

func (a *alarmSync) acknowledgeInDevice(req ackRequest) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var dev, inst int64
	var typ int
	var state uint32
	var stamp []byte
	var ackRequired, acked bool
	err := a.d.database.QueryRowContext(ctx, `
		SELECT device_instance, object_type, object_instance, event_state, event_stamp, ack_required, acked_in_device
		FROM bacnet_alarms WHERE alarm_event_id = $1 AND gateway_id = $2`, req.AlarmEventID, a.d.gatewayID).
		Scan(&dev, &typ, &inst, &state, &stamp, &ackRequired, &acked)
	if err != nil {
		log.Printf("%s acknowledging alarm %d: %v", logPrefix, req.AlarmEventID, err)
		return
	}
	if acked || !ackRequired {
		return
	}
	result := func(errText string) {
		if _, uerr := a.d.database.ExecContext(ctx, `
			UPDATE bacnet_alarms SET device_ack_at = now(), device_ack_error = NULLIF($2, ''),
			       acked_in_device = acked_in_device OR $2 = ''
			WHERE alarm_event_id = $1`, req.AlarmEventID, errText); uerr != nil {
			log.Printf("%s alarm %d: %v", logPrefix, req.AlarmEventID, uerr)
		}
	}
	c, _ := a.d.net.currentClient()
	if c == nil {
		result("the BACnet client is not running")
		return
	}
	st, err := a.d.net.resolve(ctx, c, uint32(dev))
	if err != nil {
		result(err.Error())
		return
	}
	a.d.net.mu.Lock()
	addr := st.dev.Addr
	a.d.net.mu.Unlock()
	obj := bacnet.ObjectID{Type: uint16(typ), Instance: uint32(inst)}
	source := "OpenEdge"
	if req.User != "" {
		source += ": " + req.User
	}
	if err := c.AcknowledgeAlarm(ctx, addr, uint32(a.d.gatewayID), obj, state, &bacnet.TimeStamp{Raw: stamp}, source, time.Now()); err != nil {
		log.Printf("%s device %d refused the acknowledgement of %s: %v", logPrefix, dev, obj, err)
		result(err.Error())
		return
	}
	log.Printf("%s alarm %d acknowledged in device %d by %s", logPrefix, req.AlarmEventID, dev, source)
	result("")
	if cur := a.open[alarmKey{uint32(dev), obj}]; cur != nil {
		cur.acked = true
	}
}

// alarmTag is the tag an object's alarm is kept on: the tag that reads its
// present value, or one made for it (alarm_auto_tags).
func (d *Driver) alarmTag(key alarmKey) (*models.Tag, error) {
	cfg := d.cfg()
	if cfg == nil {
		return nil, nil
	}
	want := bacnet.PointRef{Device: key.device, Object: key.obj, Property: bacnet.PropPresentValue}.Code()
	for i := range cfg.Tags {
		ref, err := bacnet.ParsePointRef(cfg.Tags[i].Code)
		if err != nil {
			continue
		}
		if ref.Device == bacnet.NoDevice {
			ref.Device = cfg.BACnet.DefaultDevice
		}
		if ref.Property == bacnet.PropPresentValue && ref.Index == nil && ref.Code() == want {
			return &cfg.Tags[i], nil
		}
	}
	if !cfg.BACnet.AlarmAutoTags {
		return nil, fmt.Errorf("no tag reads %s and alarm_auto_tags is off: the alarm is not kept", want)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	alias := want
	_ = d.database.QueryRowContext(ctx, `SELECT name FROM bacnet_objects WHERE gateway_id = $1 AND device_instance = $2
		AND object_type = $3 AND object_instance = $4 AND name <> ''`,
		d.gatewayID, int64(key.device), int(key.obj.Type), int64(key.obj.Instance)).Scan(&alias)
	if r := []rune(alias); len(r) > 100 {
		alias = string(r[:100])
	}
	t := models.Tag{GatewayID: d.gatewayID, Code: want, Alias: alias, DataType: bacnet.DataTypeFor(key.obj.Type), Historize: true}
	if err := d.database.QueryRowContext(ctx, `
		INSERT INTO tags (gateway_id, code, alias, data_type, historize, sort_order)
		VALUES ($1, $2, $3, $4, true, (SELECT COALESCE(MAX(sort_order), 0) + 1 FROM tags WHERE gateway_id = $1))
		RETURNING id`, d.gatewayID, want, alias, t.DataType).Scan(&t.ID); err != nil {
		return nil, fmt.Errorf("making a tag for the alarm: %w", err)
	}
	log.Printf("%s tag %d made for the alarms of %s (%s)", logPrefix, t.ID, want, alias)
	select {
	case d.reloadChan <- struct{}{}:
	default:
	}
	return &t, nil
}

func toFloat(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}
