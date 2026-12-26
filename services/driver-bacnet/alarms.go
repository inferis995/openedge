package main

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

// alarms keeps the devices' own alarms as alarms of the platform, one for each
// occurrence: raised when an object leaves normal, cleared when it returns,
// acknowledged when the device says so; and it sends the device what an
// operator acknowledges here. A device tells them in notifications, to the
// recipients its notification class lists, and in the active events it gives
// to GetEventInformation: both are taken.
//
// One goroutine has the state; what arrives reaches it as jobs.
type alarms struct {
	n    *network
	jobs chan func()

	open   map[object]*openAlarm
	told   map[object]time.Time // when a notification last spoke of it
	asking map[uint32]bool
	lists  map[uint32]bool // whether a device has GetEventInformation, once it is known
}

type openAlarm struct {
	eventID int
	state   uint32
	stamp   []byte
	acked   bool // in the device
}

// event is the state an object of a device says it is in.
type event struct {
	state    uint32
	stamp    bacnet.TimeStamp
	priority uint32
	acked    bool // or needs no acknowledgement
	text     string
}

// dbLimit is how long the database can take for one thing.
const dbLimit = 10 * time.Second

func newAlarms(n *network) *alarms {
	return &alarms{n: n, jobs: make(chan func(), 256), open: map[object]*openAlarm{}, told: map[object]time.Time{},
		asking: map[uint32]bool{}, lists: map[uint32]bool{}}
}

func (a *alarms) run() {
	// Without those already open, they would be raised again and the first
	// ones never cleared.
	for {
		err := a.load()
		if err == nil {
			break
		}
		log.Printf("the open alarms: %v", err)
		select {
		case <-a.n.ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var last time.Time
	for {
		select {
		case <-a.n.ctx.Done():
			return
		case job := <-a.jobs:
			bg.Guard("an alarm", job)
		case now := <-tick.C:
			if every := a.n.cfg.AlarmPoll; every > 0 && now.Sub(last) >= every {
				last = now
				a.poll()
			}
		}
	}
}

// load takes back the alarms that were open.
func (a *alarms) load() error {
	ctx, cancel := context.WithTimeout(a.n.ctx, dbLimit)
	defer cancel()
	rows, err := a.n.r.DB.QueryContext(ctx, `
		SELECT b.alarm_event_id, b.device_instance, b.object_type, b.object_instance, b.event_state, b.event_stamp, b.acked_in_device
		FROM bacnet_alarms b JOIN alarm_events e ON e.id = b.alarm_event_id
		WHERE b.gateway_id = $1 AND e.clear_time IS NULL`, a.n.r.GatewayID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var o openAlarm
		var of object
		if err := rows.Scan(&o.eventID, &of.device, &of.Type, &of.Instance, &o.state, &o.stamp, &o.acked); err != nil {
			return err
		}
		a.open[of] = &o
	}
	return rows.Err()
}

// submit queues a job. The goroutine that receives from the network does not
// wait for the database.
func (a *alarms) submit(job func()) {
	select {
	case a.jobs <- job:
	default:
		log.Print("too many alarms at once: one was left for the next time the devices are asked")
	}
}

// onNotification takes an event a device reports.
func (a *alarms) onNotification(note *bacnet.EventNotification, _ bacnet.Address) {
	a.submit(func() {
		of := object{note.Device, note.Object}
		a.told[of] = time.Now()
		if note.NotifyType == bacnet.NotifyAckNotification {
			a.deviceAcked(of)
			return
		}
		a.apply(of, &event{note.ToState, note.TimeStamp, note.Priority, !note.AckRequired, strings.TrimSpace(note.MessageText)})
	})
}

// poll asks the devices that answer for their active events.
func (a *alarms) poll() {
	n := a.n
	var ask []*device
	n.mu.Lock()
	for id := range n.view.byDevice {
		has, known := a.lists[id]
		if d := n.devices[id]; d.up && !a.asking[id] && (has || !known) {
			ask = append(ask, d)
		}
	}
	n.mu.Unlock()
	for _, d := range ask {
		a.asking[d.id] = true
		n.spawn("asking a device for its alarms", func() { a.ask(d) })
	}
}

func (a *alarms) ask(d *device) {
	n := a.n
	start := time.Now()
	c, dev := n.clientAnd(d)
	list, err := c.GetEventInformation(n.ctx, dev.Addr)
	silent := errors.Is(err, bacnet.ErrTimeout)
	if silent && !c.Answers(n.ctx, dev) {
		n.down(d, fmt.Errorf("device %d at %s: %w", d.id, dev.Addr, err), true)
		silent = false
	}
	result := func() {
		delete(a.asking, d.id)
		switch {
		case err == nil:
			a.lists[d.id] = true
			a.reconcile(d.id, list, start)
		case bacnet.IsUnsupported(err), silent && !a.lists[d.id]:
			a.lists[d.id] = false
			log.Printf("device %d does not list its active events (%v): its alarms come with its notifications alone", d.id, err)
		default:
			log.Printf("the active events of device %d: %v", d.id, err)
		}
	}
	select {
	case a.jobs <- result:
	case <-n.ctx.Done():
	}
}

// reconcile applies the active events a device listed when it was asked at
// start: an open alarm it does not list is back to normal. What a notification
// has said since is newer.
func (a *alarms) reconcile(id uint32, list []bacnet.EventSummary, start time.Time) {
	listed := map[object]bool{}
	for i := range list {
		s := &list[i]
		of, tr := object{id, s.Object}, bacnet.TransitionOf(s.State)
		listed[of] = true
		if a.told[of].Before(start) {
			a.apply(of, &event{state: s.State, stamp: s.Stamps[tr], priority: s.Priorities[tr], acked: s.Acked[tr]})
		}
	}
	for of := range a.open {
		if of.device == id && !listed[of] && a.told[of].Before(start) {
			a.apply(of, &event{state: bacnet.EventStateNormal})
		}
	}
}

// apply brings an object's alarm to the state the device says.
func (a *alarms) apply(of object, e *event) {
	cur := a.open[of]
	if cur != nil && cur.state == e.state && (len(e.stamp.Raw) == 0 || bytes.Equal(cur.stamp, e.stamp.Raw)) {
		if e.acked {
			a.deviceAcked(of)
		}
		return
	}
	// Normal, another state, or the same once more.
	if cur != nil && !a.clear(of, cur) {
		return
	}
	if e.state != bacnet.EventStateNormal {
		if err := a.raise(of, e); err != nil {
			log.Printf("the alarm of device %d %s was not kept: %v", of.device, of.ObjectID, err)
		}
	}
}

// severityFor is the severity of a BACnet event priority, 0 the most urgent:
// the standard gives 0 to 63 to life and property safety, up to 127 to
// supervisory and trouble.
func severityFor(priority uint32) string {
	switch {
	case priority <= 63:
		return "critical"
	case priority <= 127:
		return "warning"
	}
	return "info"
}

func (a *alarms) raise(of object, e *event) error {
	ctx, cancel := context.WithTimeout(a.n.ctx, dbLimit)
	defer cancel()
	tag, err := a.tagFor(ctx, of)
	if err != nil {
		return err
	}
	state := bacnet.EventStateName(e.state)
	message := fmt.Sprintf("BACnet %s: %s", state, tag.Alias)
	if e.text != "" {
		message += " — " + e.text
	}
	def := models.AlarmDefinition{AlarmType: "BACNET_" + strings.ToUpper(strings.ReplaceAll(state, "-", "_")),
		Severity: severityFor(e.priority), Message: message}
	at := e.stamp.Go(a.n.zone(of.device))
	if at.IsZero() || at.After(time.Now().Add(time.Minute)) {
		at = time.Now()
	}
	value := a.n.lastValue(tag)
	tx, err := a.n.r.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	cur := &openAlarm{state: e.state, stamp: e.stamp.Raw}
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, value_at_trigger, trigger_time)
		VALUES ($1, 'ACTIVE', $2, $3, $4, $5, $6) RETURNING id`,
		tag.ID, def.AlarmType, def.Severity, message, value, at).Scan(&cur.eventID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO bacnet_alarms (alarm_event_id, gateway_id, device_instance, object_type, object_instance,
		                           event_state, event_stamp, ack_required, acked_in_device)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, false)`,
		cur.eventID, a.n.r.GatewayID, of.device, of.Type, of.Instance, e.state, e.stamp.Raw, !e.acked); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.open[of] = cur
	log.Printf("alarm %d: %s (device %d %s, priority %d)", cur.eventID, message, of.device, of.ObjectID, e.priority)
	a.n.r.PublishAlarm(cur.eventID, tag.ID, tag.Alias, def, value, "ACTIVE")
	if e.acked {
		a.deviceAcked(of)
	}
	return nil
}

func (a *alarms) clear(of object, cur *openAlarm) bool {
	ctx, cancel := context.WithTimeout(a.n.ctx, dbLimit)
	defer cancel()
	var tagID int
	var alias string
	var def models.AlarmDefinition
	err := a.n.r.DB.QueryRowContext(ctx, `
		UPDATE alarm_events e SET status = 'CLEARED', clear_time = now()
		FROM tags t WHERE e.id = $1 AND e.clear_time IS NULL AND t.id = e.tag_id
		RETURNING e.tag_id, t.alias, e.alarm_type, e.severity, COALESCE(e.message, '')`, cur.eventID).
		Scan(&tagID, &alias, &def.AlarmType, &def.Severity, &def.Message)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("alarm %d was not cleared: %v", cur.eventID, err)
		return false
	}
	delete(a.open, of)
	if err == nil {
		log.Printf("alarm %d cleared: device %d %s", cur.eventID, of.device, of.ObjectID)
		a.n.r.PublishAlarm(cur.eventID, tagID, alias, def, 0, "CLEARED")
	}
	return true
}

// deviceAcked keeps that an alarm was acknowledged in the device: here too,
// unless an operator already has.
func (a *alarms) deviceAcked(of object) {
	cur := a.open[of]
	if cur == nil || cur.acked {
		return
	}
	ctx, cancel := context.WithTimeout(a.n.ctx, dbLimit)
	defer cancel()
	if _, err := a.n.r.DB.ExecContext(ctx, `
		WITH device AS (UPDATE bacnet_alarms SET acked_in_device = true WHERE alarm_event_id = $1)
		UPDATE alarm_events SET status = 'ACKNOWLEDGED', bg_ack_user = 'BACnet device', ack_time = now()
		WHERE id = $1 AND ack_time IS NULL AND clear_time IS NULL`, cur.eventID); err != nil {
		log.Printf("alarm %d: %v", cur.eventID, err)
		return
	}
	cur.acked = true
}

// ackRequest is an operator's acknowledgement to send to the device, on
// sys/bacnet/ack/{gateway}.
type ackRequest struct {
	AlarmEventID int    `json:"alarm_event_id"`
	User         string `json:"user"`
}

func (p *protocol) onAcknowledge(_ string, payload []byte) {
	var req ackRequest
	if json.Unmarshal(payload, &req) != nil || req.AlarmEventID <= 0 {
		return
	}
	if n := p.network(); n != nil && n.alarms != nil {
		n.alarms.submit(func() { n.alarms.acknowledge(&req) })
	}
}

func (a *alarms) acknowledge(req *ackRequest) {
	ctx, cancel := context.WithTimeout(a.n.ctx, time.Minute)
	defer cancel()
	var of object
	var state uint32
	var stamp bacnet.TimeStamp
	var pending bool
	err := a.n.r.DB.QueryRowContext(ctx, `
		SELECT device_instance, object_type, object_instance, event_state, event_stamp, ack_required AND NOT acked_in_device
		FROM bacnet_alarms WHERE alarm_event_id = $1 AND gateway_id = $2`, req.AlarmEventID, a.n.r.GatewayID).
		Scan(&of.device, &of.Type, &of.Instance, &state, &stamp.Raw, &pending)
	if err != nil {
		log.Printf("acknowledging alarm %d: %v", req.AlarmEventID, err)
		return
	}
	if !pending {
		return
	}
	source, result := "OpenEdge", ""
	if req.User != "" {
		source += ": " + req.User
	}
	c, dev, err := a.n.speak(of.device)
	if err == nil {
		err = c.AcknowledgeAlarm(ctx, dev.Addr, uint32(a.n.r.GatewayID), of.ObjectID, state, &stamp, source, time.Now().In(a.n.zone(of.device)))
	}
	if err != nil {
		result = err.Error()
	} else if cur := a.open[of]; cur != nil && cur.eventID == req.AlarmEventID {
		cur.acked = true
	}
	log.Printf("alarm %d acknowledged in device %d by %q: %s", req.AlarmEventID, of.device, source, cmp.Or(result, "done"))
	if _, err := a.n.r.DB.ExecContext(ctx, `
		UPDATE bacnet_alarms SET device_ack_at = now(), device_ack_error = NULLIF($2, ''), acked_in_device = $2 = ''
		WHERE alarm_event_id = $1`, req.AlarmEventID, result); err != nil {
		log.Printf("alarm %d: %v", req.AlarmEventID, err)
	}
}

// tagFor is the tag an object's alarms are of: the one that reads its present
// value, or one made for them.
func (a *alarms) tagFor(ctx context.Context, of object) (*models.Tag, error) {
	n := a.n
	n.mu.Lock()
	points := n.view.byObject[of]
	n.mu.Unlock()
	for _, p := range points {
		if reportable(p) {
			return p.tag, nil
		}
	}
	// One that is switched off, or was made a moment ago.
	ref := bacnet.PointRef{Device: of.device, Object: of.ObjectID, Property: bacnet.PropPresentValue}
	tags, err := tagstore.List(ctx, n.r.DB, `WHERE t.gateway_id = $1 AND t.code LIKE $2 ORDER BY t.id`, n.r.GatewayID, fmt.Sprintf("%%:%%%d%%", of.Instance))
	if err != nil {
		return nil, err
	}
	for i := range tags {
		if r, err := n.refOf(tags[i].Code); err == nil && r == ref {
			return &tags[i], nil
		}
	}
	if !n.cfg.AlarmAutoTags {
		return nil, fmt.Errorf("no tag reads %s, and alarm_auto_tags is off", ref.Code())
	}
	return n.makeTag(ctx, ref)
}

// makeTag makes a tag for the alarms of a point, with the name the scan of the
// network found.
func (n *network) makeTag(ctx context.Context, ref bacnet.PointRef) (*models.Tag, error) {
	code, name := ref.Code(), ""
	if err := n.r.DB.QueryRowContext(ctx, `SELECT left(name, 100) FROM bacnet_objects WHERE gateway_id = $1 AND device_instance = $2
		AND object_type = $3 AND object_instance = $4`, n.r.GatewayID, ref.Device, ref.Object.Type, ref.Object.Instance).
		Scan(&name); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	t := models.NewTag(n.r.GatewayID, code, cmp.Or(strings.TrimSpace(name), code), bacnet.DataTypeFor(ref.Object.Type))
	t.Historize = true
	tx, err := n.r.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tagstore.As(ctx, tx, n.source(), "driver"); err != nil {
		return nil, err
	}
	var taken tagstore.InvalidError
	if err = tagstore.Insert(ctx, tx, &t); errors.As(err, &taken) {
		t.Alias = code // another point has the name
		err = tagstore.Insert(ctx, tx, &t)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return nil, fmt.Errorf("making a tag for it: %w", err)
	}
	log.Printf("tag %d, %q, made for the alarms of %s", t.ID, t.Alias, code)
	n.r.Reload()
	return &t, nil
}

// lastValue is what a tag was last read as, 0 when it is not a number.
func (n *network) lastValue(tag *models.Tag) float64 {
	n.out.Lock()
	defer n.out.Unlock()
	n.mu.Lock()
	p := n.view.points[tag.ID]
	n.mu.Unlock()
	if p == nil {
		return 0
	}
	v, _ := fielddriver.Number(p.value, p.tag)
	return v
}
