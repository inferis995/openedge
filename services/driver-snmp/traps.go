package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/snmp"
)

// Traps and informs. The listener runs while the gateway has a trap_port;
// every trap that passes its checks (a source of the gateway, the trap
// community or the v3 user) is kept in snmp_traps (the last keepTraps), and
// the gateway's rules make alarms of them: raised by one trap, cleared by
// another, or raised and cleared at once for an event. An alarm lives on a
// BOOL tag of code trap:<key> (made the first time), true while raised:
// its state reaches the namespace, the history and Sparkplug like any value.
//
// One goroutine handles the traps in the order they came.

const keepTraps = 1000

type trapJob struct {
	trap snmp.Trap
	from *net.UDPAddr
}

type trapReceiver struct {
	d    *Driver
	jobs chan trapJob

	mu       sync.Mutex
	listener *gosnmp.TrapListener
	key      string
}

func newTrapReceiver(d *Driver) *trapReceiver {
	return &trapReceiver{d: d, jobs: make(chan trapJob, 512)}
}

// engineID is the listener's own SNMP engine id (the receiver of a v3
// inform is authoritative): enterprise 8072 (net-snmp's), text format,
// "openedge-{gateway}".
func engineID(gatewayID int) string {
	return string([]byte{0x80, 0x00, 0x1f, 0x88, 0x04}) + "openedge-" + strconv.Itoa(gatewayID)
}

// configure starts, stops or restarts the listener for the gateway's
// settings.
func (r *trapReceiver) configure(cfg *GatewayConfig) {
	sc := cfg.SNMP
	key := ""
	if cfg.Gateway.Enabled && sc.TrapPort > 0 {
		key = fmt.Sprintf("%d|%s|%s|%d|%s|%s|%v", sc.TrapPort, sc.TrapCommunity, sc.Username, sc.SecurityLevel,
			sc.AuthPassphrase, sc.PrivPassphrase, sc.TrapSources)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if key == r.key {
		return
	}
	if r.listener != nil {
		r.listener.Close()
		r.listener = nil
	}
	r.key = key
	if key == "" {
		return
	}
	tl := snmp.NewTrapListener(&sc, engineID(r.d.gatewayID), logPrefix, func(p *gosnmp.SnmpPacket, from *net.UDPAddr) {
		select {
		case r.jobs <- trapJob{trap: snmp.ParseTrap(p), from: from}:
		default:
			log.Printf("%s trap queue full: a trap from %v was dropped", logPrefix, from)
		}
	})
	r.listener = tl
	addr := net.JoinHostPort("0.0.0.0", strconv.Itoa(sc.TrapPort))
	go func() {
		if err := tl.Listen(addr); err != nil {
			log.Printf("%s traps on %s: %v", logPrefix, addr, err)
		}
	}()
	log.Printf("%s listening for traps and informs on UDP %d", logPrefix, sc.TrapPort)
}

func (r *trapReceiver) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.listener != nil {
		r.listener.Close()
		r.listener = nil
	}
}

func (r *trapReceiver) run(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case j := <-r.jobs:
			r.handle(&j)
		}
	}
}

func (r *trapReceiver) handle(j *trapJob) {
	cfg := r.d.cfg()
	if cfg == nil {
		return
	}
	t := j.trap
	t.Source = j.from.IP.String()
	name := t.Name
	if name == "" {
		name = snmp.NameOf(t.OID)
	}
	act, matched := snmp.Match(cfg.SNMP.TrapRules, &t)
	key, what := "", ""
	if matched {
		key = act.Key()
		switch {
		case act.Event:
			what = "event"
		case act.Raise:
			what = "raise"
		default:
			what = "clear"
		}
		r.apply(&act)
	}
	log.Printf("%s %s %s from %s (%s)%s", logPrefix, map[bool]string{true: "inform", false: "trap"}[t.Inform],
		strings.TrimPrefix(t.OID, "."), t.Source, name, map[bool]string{true: ": " + what + " " + key, false: ""}[matched])
	vars, _ := json.Marshal(t.Varbinds)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := r.d.database.ExecContext(ctx, `
		INSERT INTO snmp_traps (gateway_id, received_at, source, version, inform, trap_oid, trap_name, varbinds, alarm_key, action)
		VALUES ($1, now(), $2, $3, $4, $5, $6, $7, NULLIF($8, ''), NULLIF($9, ''))`,
		r.d.gatewayID, t.Source, t.Version, t.Inform, strings.TrimPrefix(t.OID, "."), name, vars, key, what); err != nil {
		log.Printf("%s keeping a trap: %v", logPrefix, err)
		return
	}
	_, _ = r.d.database.ExecContext(ctx, `
		DELETE FROM snmp_traps WHERE gateway_id = $1 AND id < (
			SELECT id FROM snmp_traps WHERE gateway_id = $1 ORDER BY id DESC OFFSET $2 LIMIT 1)`, r.d.gatewayID, keepTraps-1)
}

// apply raises or clears the rule's alarm.
func (r *trapReceiver) apply(a *snmp.TrapAction) {
	tag, err := r.d.trapTag(a)
	if err != nil {
		log.Printf("%s trap alarm %s: %v", logPrefix, a.Key(), err)
		return
	}
	if a.Raise {
		r.raise(tag, a)
		if a.Event {
			r.clear(tag, a)
		}
		return
	}
	r.clear(tag, a)
}

func (r *trapReceiver) raise(tag *models.Tag, a *snmp.TrapAction) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	msg := a.Message
	if a.Instance != "" {
		msg += ": " + a.Instance
	}
	def := models.AlarmDefinition{AlarmType: "SNMP_TRAP", Severity: a.Severity, Message: msg}
	var id int
	err := r.d.database.QueryRowContext(ctx, `
		INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, value_at_trigger, trigger_time)
		SELECT $1::int, 'ACTIVE', $2::text, $3::text, $4::text, 1, now()
		WHERE NOT EXISTS (SELECT 1 FROM alarm_events WHERE tag_id = $1::int AND alarm_type = $2::text AND clear_time IS NULL)
		RETURNING id`, tag.ID, def.AlarmType, def.Severity, msg).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return // raised already: a repeated trap
	}
	if err != nil {
		log.Printf("%s raising %s: %v", logPrefix, a.Key(), err)
		return
	}
	log.Printf("%s alarm %d raised: %s", logPrefix, id, msg)
	r.d.publishAlarmEvent(id, tag.ID, tag.Alias, def, 1, "ACTIVE")
	r.d.reportTrapState(tag, true)
}

func (r *trapReceiver) clear(tag *models.Tag, a *snmp.TrapAction) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rows, err := r.d.database.QueryContext(ctx, `
		UPDATE alarm_events SET status = 'CLEARED', clear_time = now()
		WHERE tag_id = $1 AND alarm_type = 'SNMP_TRAP' AND clear_time IS NULL
		RETURNING id, severity, COALESCE(message, '')`, tag.ID)
	if err != nil {
		log.Printf("%s clearing %s: %v", logPrefix, a.Key(), err)
		return
	}
	type cleared struct {
		id       int
		sev, msg string
	}
	var list []cleared
	for rows.Next() {
		var c cleared
		if rows.Scan(&c.id, &c.sev, &c.msg) == nil {
			list = append(list, c)
		}
	}
	_ = rows.Close()
	for _, c := range list {
		log.Printf("%s alarm %d cleared (%s)", logPrefix, c.id, a.Key())
		r.d.publishAlarmEvent(c.id, tag.ID, tag.Alias, models.AlarmDefinition{AlarmType: "SNMP_TRAP", Severity: c.sev, Message: c.msg}, 0, "CLEARED")
	}
	r.d.reportTrapState(tag, false)
}

// reportTrapState publishes a trap alarm tag's state; a tag just made is
// not placed in the namespace yet: the reload it asked for publishes it.
func (d *Driver) reportTrapState(tag *models.Tag, raised bool) {
	if d.pub.Topic(tag.ID) == "" {
		return
	}
	d.report(tag, raised, qualityGood, time.Now())
}

// trapTag is the tag a trap alarm is kept on, made the first time.
func (d *Driver) trapTag(a *snmp.TrapAction) (*models.Tag, error) {
	key := a.Key()
	d.configMu.RLock()
	p, ok := d.trapTags[key]
	d.configMu.RUnlock()
	if ok {
		return p.tag, nil
	}
	alias := a.Message
	if a.Instance != "" {
		alias += " " + a.Instance
	}
	if r := []rune(alias); len(r) > 100 {
		alias = string(r[:100])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	t := models.Tag{GatewayID: d.gatewayID, Code: "trap:" + key, Alias: alias, DataType: "BOOL", Historize: true}
	err := d.database.QueryRowContext(ctx, `SELECT id, alias FROM tags WHERE gateway_id = $1 AND code = $2`, d.gatewayID, t.Code).
		Scan(&t.ID, &t.Alias)
	if errors.Is(err, sql.ErrNoRows) {
		err = d.database.QueryRowContext(ctx, `
			INSERT INTO tags (gateway_id, code, alias, data_type, historize, sort_order)
			VALUES ($1, $2, $3, 'BOOL', true, (SELECT COALESCE(MAX(sort_order), 0) + 1 FROM tags WHERE gateway_id = $1))
			RETURNING id`, d.gatewayID, t.Code, alias).Scan(&t.ID)
		if err == nil {
			log.Printf("%s tag %d made for the trap alarm %s", logPrefix, t.ID, key)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("the alarm's tag: %w", err)
	}
	// Known from now on; the reload places it in the namespace and
	// publishes its state (syncTrapStates).
	d.configMu.Lock()
	if d.trapTags != nil {
		d.trapTags[key] = point{tag: &t, ref: snmp.PointRef{Trap: key, Factor: 1}}
	}
	d.configMu.Unlock()
	select {
	case d.reloadChan <- struct{}{}:
	default:
	}
	return &t, nil
}

// syncTrapStates publishes every trap alarm tag's state: true while its
// alarm is open (after a restart, a reload, a tag just made).
func (d *Driver) syncTrapStates() {
	d.configMu.RLock()
	list := make([]point, 0, len(d.trapTags))
	for _, p := range d.trapTags {
		list = append(list, p)
	}
	d.configMu.RUnlock()
	if len(list) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	open := map[int]bool{}
	rows, err := d.database.QueryContext(ctx, `
		SELECT DISTINCT e.tag_id FROM alarm_events e JOIN tags t ON t.id = e.tag_id
		WHERE t.gateway_id = $1 AND e.alarm_type = 'SNMP_TRAP' AND e.clear_time IS NULL`, d.gatewayID)
	if err != nil {
		log.Printf("%s trap alarms: %v", logPrefix, err)
		return
	}
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			open[id] = true
		}
	}
	_ = rows.Close()
	now := time.Now()
	for _, p := range list {
		d.report(p.tag, open[p.tag.ID], qualityGood, now)
	}
}
