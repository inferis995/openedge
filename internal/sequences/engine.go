package sequences

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// The engine runs in core-api, next to the write path it acts through (its
// checks, scaling, signatures and audit) and the alarm fan-out; it reads the
// live values core-api keeps (Redis). It acts only on the active server of
// an active/standby pair (Hooks.Active), and:
//
//   - interlocks: one server evaluates them a tick at a time
//     (cluster.Exclusive), each under its state's row lock; a trip is
//     persisted before the safe value is written, so it is written once.
//   - runs: a run belongs to the engine that works it (owner); the others
//     leave it alone while that engine's heartbeat is fresh. When it is stale
//     (the server stopped, restarted or failed over) the next engine takes the
//     run over and applies the sequence's on_restart: hold (the default),
//     resume or abort. Each step works under the run's row lock (FOR UPDATE
//     SKIP LOCKED) and claims its writes in the same commit.

// Hooks is what the engine needs from core-api.
type Hooks struct {
	// Write writes value to a tag of org through the platform's write path;
	// via is the source audited (via:org-{id}), detail says what wrote.
	Write func(ctx context.Context, org, tagID int, value float64, via, detail string) error
	// Values reads the live values.
	Values Values
	// Alarm opens an alarm filed under tagID and answers its id; ClearAlarm
	// clears one.
	Alarm      func(ctx context.Context, org, tagID int, severity, message string, value float64) (int, error)
	ClearAlarm func(ctx context.Context, org, alarmID int)
	// Active says whether this server may act (the active server of a pair).
	Active func(ctx context.Context) bool
}

// Engine evaluates the interlocks, works the runs, and checks the writes.
type Engine struct {
	DB    *sql.DB
	Hooks Hooks
	// ID is this engine's, in sequence_runs.owner and sequence_engines.
	ID string
	// StaleAfter is how old an engine's heartbeat is when it is taken for
	// stopped.
	StaleAfter time.Duration
	Now        func() time.Time

	progs programs
	kick  chan struct{}
}

// New makes an engine with a fresh identity.
func New(db *sql.DB, hooks Hooks) *Engine {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	host := ""
	if h, err := os.Hostname(); err == nil {
		host = h + "-"
	}
	return &Engine{DB: db, Hooks: hooks, ID: host + hex.EncodeToString(b), StaleAfter: 15 * time.Second,
		Now: time.Now, kick: make(chan struct{}, 1)}
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// Kick asks for a tick now.
func (e *Engine) Kick() {
	if e.kick == nil {
		return
	}
	select {
	case e.kick <- struct{}{}:
	default:
	}
}

// Run is the engine: a tick every interval and whenever kicked, until ctx ends.
func (e *Engine) Run(ctx context.Context, interval time.Duration) {
	if e.kick == nil {
		e.kick = make(chan struct{}, 1)
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-e.kick:
		}
		tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		e.Tick(tctx)
		cancel()
	}
}

// Tick evaluates the interlocks and works the runs once.
func (e *Engine) Tick(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[SEQUENCES] tick: %v", r)
		}
	}()
	if e.Hooks.Active != nil && !e.Hooks.Active(ctx) {
		return
	}
	if _, err := e.DB.ExecContext(ctx, `INSERT INTO sequence_engines (id, heartbeat_at) VALUES ($1, NOW())
		ON CONFLICT (id) DO UPDATE SET heartbeat_at = NOW()`, e.ID); err != nil {
		log.Printf("[SEQUENCES] heartbeat: %v", err)
		return
	}
	off := modules.OrgsWithout(ctx, e.DB, modules.Sequences)
	if _, err := cluster.Exclusive(ctx, e.DB, "interlocks", func(ctx context.Context) { e.tickInterlocks(ctx, off) }); err != nil {
		log.Printf("[SEQUENCES] interlocks: %v", err)
	}
	e.tickRuns(ctx, off)
}

// ---- interlocks ---------------------------------------------------------------

func (e *Engine) tickInterlocks(ctx context.Context, off map[int]bool) {
	rows, err := e.DB.QueryContext(ctx, `SELECT id, org_id FROM interlocks WHERE enabled ORDER BY id`)
	if err != nil {
		log.Printf("[SEQUENCES] interlocks: %v", err)
		return
	}
	var ids [][2]int
	for rows.Next() {
		var id, org int
		if rows.Scan(&id, &org) == nil && !off[org] {
			ids = append(ids, [2]int{id, org})
		}
	}
	_ = rows.Close()
	if err = rows.Err(); err != nil {
		log.Printf("[SEQUENCES] interlocks: some are not evaluated until the next round: %v", err)
	}
	for _, x := range ids {
		if err := e.stepInterlock(ctx, x[1], x[0]); err != nil && !errors.Is(err, ErrNotFound) {
			log.Printf("[SEQUENCES] interlock %d: %v", x[0], err)
		}
	}
}

// stepInterlock evaluates one interlock, persists what changed, then acts.
func (e *Engine) stepInterlock(ctx context.Context, org, id int) error {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	v, err := lockState(ctx, tx, org, id)
	if err != nil {
		return err
	}
	if !v.Enabled {
		return nil
	}
	now := e.now()
	perms := e.progs.evalAll(v.Permissives, v.Bindings, e.Hooks.Values, now)
	trips := e.progs.evalAll(v.Trips, v.Bindings, e.Hooks.Values, now)
	before, saved := stateKey(&v.State), v.State.EvaluatedAt
	fx := v.Advance(&v.State, perms, trips, now)
	if fx == (Effects{}) && stateKey(&v.State) == before && saved != nil && now.Sub(*saved) < 10*time.Second {
		return nil // nothing changed: the row is written at most every 10 s
	}
	if err = saveState(ctx, tx, id, &v.State); err != nil {
		return err
	}
	switch {
	case fx.Trip != "":
		addInterlockEvent(ctx, tx, org, id, "trip", map[string]interface{}{"condition": fx.Trip, "safe_value": v.SafeValue}, nil, "engine")
	case fx.Cleared:
		addInterlockEvent(ctx, tx, org, id, "cleared", nil, nil, "engine")
	}
	if fx.BypassEnded {
		addInterlockEvent(ctx, tx, org, id, "bypass_expired", nil, nil, "engine")
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	e.interlockEffects(ctx, &v.Interlock, &fx)
	return nil
}

// interlockEffects does what an interlock's transition asks, after the
// commit: the alarm, the safe value, the alarms to clear.
func (e *Engine) interlockEffects(ctx context.Context, in *Interlock, fx *Effects) {
	if fx.Trip != "" && e.Hooks.Alarm != nil {
		msg := fmt.Sprintf("Interblocco %q scattato: %s — scritto il valore sicuro %v", in.Name, fx.Trip, in.SafeValue)
		if aid, err := e.Hooks.Alarm(ctx, in.OrgID, in.TargetTagID, in.Severity, msg, in.SafeValue); err == nil {
			e.setInterlockField(ctx, in.ID, "trip_alarm_id", aid)
		} else {
			log.Printf("[SEQUENCES] interlock %d alarm: %v", in.ID, err)
		}
	}
	if fx.WriteSafe && e.Hooks.Write != nil {
		err := e.Hooks.Write(ctx, in.OrgID, in.TargetTagID, in.SafeValue, "interlock", fmt.Sprintf("interlock %d (%s)", in.ID, in.Name))
		e.recordSafeWrite(ctx, in, err)
	}
	for _, a := range []int{fx.ClearAlarm, fx.BypassAlarm} {
		if a > 0 && e.Hooks.ClearAlarm != nil {
			e.Hooks.ClearAlarm(ctx, in.OrgID, a)
		}
	}
}

// stateKey is the state without its evaluation time, to tell a change.
func stateKey(st *InterlockState) string {
	c := *st
	c.EvaluatedAt = nil
	b, _ := json.Marshal(&c)
	return string(b)
}

func (e *Engine) setInterlockField(ctx context.Context, id int, field string, v interface{}) {
	_, _ = e.DB.ExecContext(ctx, `UPDATE interlock_state SET state = jsonb_set(state, $2::text[], to_jsonb($3::int)) WHERE interlock_id = $1`,
		id, "{"+field+"}", v)
}

func (e *Engine) recordSafeWrite(ctx context.Context, in *Interlock, werr error) {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	v, err := lockState(ctx, tx, in.OrgID, in.ID)
	if err != nil {
		return
	}
	v.State.RecordWrite(werr)
	detail := map[string]interface{}{"tag_id": in.TargetTagID, "value": in.SafeValue, "ok": werr == nil}
	if werr != nil {
		detail["error"] = werr.Error()
	}
	if saveState(ctx, tx, in.ID, &v.State) == nil {
		addInterlockEvent(ctx, tx, in.OrgID, in.ID, "safe_write", detail, nil, "engine")
		_ = tx.Commit()
	}
}

// Reset resets a tripped interlock (an operator, with the permission).
func (e *Engine) Reset(ctx context.Context, org, id int, by *int) error {
	return e.operate(ctx, org, id, by, "reset", func(v *InterlockView, _ time.Time) (*Effects, map[string]interface{}, error) {
		fx, err := v.Reset(&v.State)
		return &fx, nil, err
	})
}

// Bypass bypasses an interlock for d, with a reason; an alarm stays open
// while it lasts.
func (e *Engine) Bypass(ctx context.Context, org, id int, d time.Duration, reason string, by *int) error {
	reason = strings.TrimSpace(reason)
	var raise bool
	var until time.Time
	err := e.operate(ctx, org, id, by, "bypass", func(v *InterlockView, now time.Time) (*Effects, map[string]interface{}, error) {
		if err := v.Bypass(&v.State, d, reason, by, now); err != nil {
			return nil, nil, err
		}
		raise, until = v.State.BypassAlarmID == 0, *v.State.BypassUntil
		return &Effects{}, map[string]interface{}{"until": until, "reason": reason, "minutes": int(d.Minutes())}, nil
	})
	if err != nil || !raise || e.Hooks.Alarm == nil {
		return err
	}
	if v, gerr := e.GetInterlock(ctx, org, id); gerr == nil {
		msg := fmt.Sprintf("Interblocco %q in bypass fino alle %s: %s", v.Name, until.Local().Format("02/01 15:04"), reason)
		if aid, aerr := e.Hooks.Alarm(ctx, org, v.TargetTagID, "warning", msg, 0); aerr == nil {
			e.setInterlockField(ctx, id, "bypass_alarm_id", aid)
		}
	}
	return nil
}

// EndBypass ends a bypass before its time.
func (e *Engine) EndBypass(ctx context.Context, org, id int, by *int) error {
	return e.operate(ctx, org, id, by, "bypass_end", func(v *InterlockView, _ time.Time) (*Effects, map[string]interface{}, error) {
		alarm, ok := v.State.EndBypass()
		if !ok {
			return nil, nil, invalid("the interlock is not bypassed")
		}
		return &Effects{BypassEnded: true, BypassAlarm: alarm}, nil, nil
	})
}

func (e *Engine) operate(ctx context.Context, org, id int, by *int, kind string,
	fn func(v *InterlockView, now time.Time) (*Effects, map[string]interface{}, error)) error {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	v, err := lockState(ctx, tx, org, id)
	if err != nil {
		return err
	}
	fx, detail, err := fn(v, e.now())
	if err != nil {
		return err
	}
	if err = saveState(ctx, tx, id, &v.State); err != nil {
		return err
	}
	addInterlockEvent(ctx, tx, org, id, kind, detail, by, "user")
	if err = tx.Commit(); err != nil {
		return err
	}
	e.interlockEffects(ctx, &v.Interlock, fx)
	e.Kick()
	return nil
}

// ---- the write check ----------------------------------------------------------

// Check decides a platform write of value to tagID: nil allows it, a
// *BlockedError names the interlock and the condition that refuse it. source
// says who wrote (kept in the interlock's log). A tag no enabled interlock
// protects costs one indexed query.
func (e *Engine) Check(ctx context.Context, tagID int, value interface{}, source string) error {
	list, err := e.queryInterlocks(ctx, `i.target_tag_id = $1 AND i.enabled`, tagID)
	var pe *pq.Error
	if errors.As(err, &pe) && pe.Code == "42P01" {
		return nil // no interlocks table yet: there can be no interlock
	}
	if err != nil {
		// The check could not be made: refuse rather than write past it.
		return &BlockedError{Interlock: "?", Condition: "?", Reason: "the interlocks could not be read: " + err.Error()}
	}
	if len(list) == 0 {
		return nil
	}
	f, numeric := toFloat(value)
	now := e.now()
	for i := range list {
		v := &list[i]
		if !modules.Enabled(ctx, e.DB, v.OrgID, modules.Sequences) {
			continue
		}
		if !numeric {
			f = v.SafeValue + 1 // not a number: not the safe value
		}
		perms := e.progs.evalAll(v.Permissives, v.Bindings, e.Hooks.Values, now)
		if b := v.Check(&v.State, perms, f, now); b != nil {
			addInterlockEvent(ctx, e.DB, v.OrgID, v.ID, "blocked", map[string]interface{}{"value": value, "condition": b.Condition,
				"reason": b.Reason}, nil, source)
			return b
		}
	}
	return nil
}

func toFloat(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case string:
		s := strings.TrimSpace(strings.ToLower(x))
		switch s {
		case "true", "on":
			return 1, true
		case "false", "off":
			return 0, true
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	case interface{ Float64() (float64, error) }:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

// Evaluate evaluates an interlock's conditions now, for a screen.
func (e *Engine) Evaluate(v *InterlockView) (perms, trips []CondResult) {
	now := e.now()
	return e.progs.evalAll(v.Permissives, v.Bindings, e.Hooks.Values, now), e.progs.evalAll(v.Trips, v.Bindings, e.Hooks.Values, now)
}
