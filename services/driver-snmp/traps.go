package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/snmp"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

// traps keeps the traps the agent sends (snmp_traps, the last ones) and, by the
// rules of the gateway, makes alarms of them. An alarm has a BOOL tag of its
// own, trap:linkDown/3, made the first time it is raised: true while it is
// raised.
//
// One goroutine receives and one writes them down, in the order they came: the
// one that receives never waits for the database.
type traps struct {
	r *fielddriver.Runtime

	cfg     *snmp.GatewayConfig
	cancel  context.CancelFunc
	running sync.WaitGroup

	mu sync.Mutex
	// open are the tags with a raised alarm, nil when they are to be read from
	// the database.
	open map[int]bool
	// failed is why no trap is received.
	failed error
}

const (
	alarmType  = "SNMP_TRAP"
	keepTraps  = 1000
	waitingMax = 512
	dbLimit    = 10 * time.Second
	retryEvery = 5 * time.Second
)

func (t *traps) start(cfg *snmp.GatewayConfig) {
	t.cfg = cfg
	if cfg.TrapPort == 0 {
		return
	}
	var ctx context.Context
	ctx, t.cancel = context.WithCancel(context.Background())
	jobs := make(chan snmp.Trap, waitingMax)
	t.running.Go(func() { t.listen(ctx, cfg, jobs) })
	t.running.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case trap := <-jobs:
				bg.Guard("keeping a trap", func() { t.keep(ctx, cfg, &trap) })
			}
		}
	})
}

func (t *traps) stop() {
	if t.cancel != nil {
		t.cancel()
		t.running.Wait()
		t.cancel = nil
	}
}

// listen receives until ctx ends. A port that another program has is tried
// again.
func (t *traps) listen(ctx context.Context, cfg *snmp.GatewayConfig, jobs chan<- snmp.Trap) {
	for {
		r, err := snmp.Listen(cfg, t.r.GatewayID)
		t.fail(err)
		if err == nil {
			log.Printf("listening for traps on UDP port %d", cfg.TrapPort)
			err = r.Run(ctx, func(trap snmp.Trap) bool {
				select {
				case jobs <- trap:
					return true
				default:
					return false
				}
			})
			t.fail(err)
		}
		if ctx.Err() == nil {
			log.Printf("the traps are not received: %v", err)
		}
		if !pause(ctx, retryEvery) {
			return
		}
	}
}

func (t *traps) fail(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.failed = err
}

func pause(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// check says whether the gateway makes this alarm.
func (t *traps) check(key string) error {
	name, _, _ := strings.Cut(key, "/")
	if t.cfg.TrapPort == 0 {
		return errors.New("no trap is received: trap_port is not set")
	}
	for i := range t.cfg.TrapRules {
		if t.cfg.TrapRules[i].Name == name {
			return nil
		}
	}
	return fmt.Errorf("no rule for the traps is called %q (trap_alarms, standard_traps)", name)
}

// forget has the raised alarms read again: the tags have changed.
func (t *traps) forget() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.open = nil
}

// report says of each tag whether its alarm is raised.
func (t *traps) report(ctx context.Context, tags []int) {
	if len(tags) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	var err error
	if t.open == nil {
		if t.open, err = t.load(ctx); err != nil {
			err = fmt.Errorf("the open alarms: %w", err)
		}
	}
	if t.failed != nil {
		err = fmt.Errorf("the traps are not received: %w", t.failed)
	}
	if err != nil {
		err = fielddriver.Fault{Reason: models.ReasonComm, Err: err}
	}
	for _, id := range tags {
		t.r.Report(fielddriver.Reading{Tag: id, Value: t.open[id], Err: err})
	}
}

func (t *traps) load(ctx context.Context) (map[int]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, dbLimit)
	defer cancel()
	rows, err := t.r.DB.QueryContext(ctx, `SELECT DISTINCT e.tag_id FROM alarm_events e JOIN tags g ON g.id = e.tag_id
		WHERE g.gateway_id = $1 AND e.alarm_type = $2 AND e.clear_time IS NULL`, t.r.GatewayID, alarmType)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	open := map[int]bool{}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		open[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return open, nil
}

// keep writes a trap down. While the database does not answer it is tried
// again, and the next ones wait: a linkUp is not taken before its linkDown.
func (t *traps) keep(ctx context.Context, cfg *snmp.GatewayConfig, trap *snmp.Trap) {
	for {
		err := t.save(ctx, cfg, trap)
		if err == nil || ctx.Err() != nil {
			return
		}
		log.Printf("the trap %s of %s was not kept: %v", trap.OID, trap.Source, err)
		if refused(err) || !pause(ctx, retryEvery) {
			return
		}
	}
}

// refused says whether the database will never take it: it answered, and it was
// not that it is busy, closing or full.
func refused(err error) bool {
	var invalid tagstore.InvalidError
	var answer *pq.Error
	return errors.As(err, &invalid) ||
		errors.As(err, &answer) && !slices.Contains([]string{"08", "40", "53", "55", "57"}, string(answer.Code.Class()))
}

// alarm is one that was raised or cleared.
type alarm struct {
	id                int
	severity, message string
	status            string
}

func (t *traps) save(ctx context.Context, cfg *snmp.GatewayConfig, trap *snmp.Trap) error {
	ctx, cancel := context.WithTimeout(ctx, dbLimit)
	defer cancel()
	tx, err := t.r.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	act, matched := snmp.Match(cfg.TrapRules, trap)
	var tag *models.Tag
	var made bool
	var changed []alarm
	if matched {
		if tag, made, err = t.tagOf(ctx, tx, &act); err != nil {
			return fmt.Errorf("the tag of the alarm: %w", err)
		}
	}
	if tag != nil {
		if changed, err = apply(ctx, tx, tag.ID, &act, trap.At); err != nil {
			return fmt.Errorf("the alarm: %w", err)
		}
	}
	if err := t.record(ctx, tx, trap, &act); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, a := range changed {
		log.Printf("alarm %d %s: %s", a.id, strings.ToLower(a.status), a.message)
		value := 0.0
		if a.status == "ACTIVE" {
			value = 1
		}
		t.r.PublishAlarm(a.id, tag.ID, tag.Alias, models.AlarmDefinition{AlarmType: alarmType, Severity: a.severity, Message: a.message}, value, a.status)
	}
	if made {
		log.Printf("tag %d, %q, made for the alarm of a trap", tag.ID, tag.Alias)
		t.r.Reload() // which reports it
	}
	if len(changed) > 0 {
		t.changed(tag.ID, &act, trap.At)
	}
	return nil
}

// changed reports the tag of an alarm now, without waiting for the next scan.
func (t *traps) changed(tag int, act *snmp.TrapAction, at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.open != nil {
		t.open[tag] = act.Raise && !act.Event
	}
	if act.Raise {
		t.r.Report(fielddriver.Reading{Tag: tag, Value: true, At: at, Event: true})
		at = at.Add(time.Millisecond) // the history keeps one value for each instant
	}
	if !act.Raise || act.Event {
		t.r.Report(fielddriver.Reading{Tag: tag, Value: false, At: at, Event: true})
	}
}

// tagOf finds the tag of an alarm, and makes it when the alarm is raised for
// the first time.
func (t *traps) tagOf(ctx context.Context, tx *sql.Tx, act *snmp.TrapAction) (tag *models.Tag, made bool, err error) {
	n := models.NewTag(t.r.GatewayID, "trap:"+act.Key, "", "BOOL")
	tags, err := tagstore.List(ctx, tx, `WHERE t.gateway_id = $1 AND t.code = $2 ORDER BY t.id LIMIT 1`, n.GatewayID, n.Code)
	switch {
	case err != nil:
		return nil, false, err
	case len(tags) > 0:
		return &tags[0], false, nil
	case !act.Raise:
		return nil, false, nil // it was never raised
	}
	if err = tagstore.As(ctx, tx, fmt.Sprintf("driver-snmp:%d", t.r.GatewayID), "driver"); err != nil {
		return nil, false, err
	}
	alias := []rune(act.Message)
	n.Alias, n.Historize = strings.TrimSpace(string(alias[:min(len(alias), 100)])), true
	var taken tagstore.InvalidError
	if err = tagstore.Insert(ctx, tx, &n); errors.As(err, &taken) {
		n.Alias = n.Code // another tag has the name
		err = tagstore.Insert(ctx, tx, &n)
	}
	return &n, true, err
}

// apply raises or clears an alarm. One that is raised already stays as it is.
func apply(ctx context.Context, tx *sql.Tx, tag int, act *snmp.TrapAction, at time.Time) ([]alarm, error) {
	var changed []alarm
	if act.Raise {
		a := alarm{severity: act.Severity, message: act.Message, status: "ACTIVE"}
		// An event has nothing to acknowledge: it is over.
		err := tx.QueryRowContext(ctx, `
			INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, value_at_trigger, trigger_time)
			SELECT $1, 'ACTIVE', $2::text, $3, $4, 1, $5
			WHERE NOT EXISTS (SELECT 1 FROM alarm_events WHERE tag_id = $1 AND alarm_type = $2::text AND clear_time IS NULL)
			RETURNING id`, tag, alarmType, a.severity, a.message, at).Scan(&a.id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err == nil && act.Event {
			_, err = tx.ExecContext(ctx, `UPDATE alarm_events SET ack_required = FALSE WHERE id = $1`, a.id)
		}
		if err != nil {
			return nil, err
		}
		changed = append(changed, a)
		if !act.Event {
			return changed, nil
		}
	}
	rows, err := tx.QueryContext(ctx, `UPDATE alarm_events SET status = 'CLEARED', clear_time = $3
		WHERE tag_id = $1 AND alarm_type = $2 AND clear_time IS NULL RETURNING id, severity, COALESCE(message, '')`, tag, alarmType, at)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		a := alarm{status: "CLEARED"}
		if err := rows.Scan(&a.id, &a.severity, &a.message); err != nil {
			return nil, err
		}
		changed = append(changed, a)
	}
	return changed, rows.Err()
}

func (t *traps) record(ctx context.Context, tx *sql.Tx, trap *snmp.Trap, act *snmp.TrapAction) error {
	action := ""
	switch {
	case act.Key == "":
	case act.Event:
		action = "event"
	case act.Raise:
		action = "raise"
	default:
		action = "clear"
	}
	variables, err := json.Marshal(trap.Varbinds)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `
		INSERT INTO snmp_traps (gateway_id, received_at, source, version, inform, trap_oid, trap_name, varbinds, alarm_key, action)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, ''), NULLIF($10, ''))`,
		t.r.GatewayID, trap.At, trap.Source, trap.Version, trap.Inform, trap.OID[1:], trap.Name, variables, act.Key, action); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM snmp_traps WHERE gateway_id = $1 AND id < (
		SELECT id FROM snmp_traps WHERE gateway_id = $1 ORDER BY id DESC OFFSET $2 LIMIT 1)`, t.r.GatewayID, keepTraps-1)
	return err
}
