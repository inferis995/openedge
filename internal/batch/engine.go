package batch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// The execution of batches.
//
// A command (start, hold, restart, pause, resume, stop, abort) moves a batch
// at once, in one transaction with its record. The engine does the rest, a
// batch at a time, each in a transaction that holds the batch's row
// (SELECT … FOR UPDATE SKIP LOCKED: with several core-api, one works a batch
// at a time and the others go on to the next): it starts the phases whose
// predecessors are complete and whose transition condition holds, claims
// their downloads, completes them on their tag condition, timer or once
// downloaded, raises the timeouts, ends a batch whose phases are all
// complete, and brings a stopping or aborting batch to its end. Values are
// written to the PLCs outside the transaction, through the platform's write
// path (the driver's acknowledgement for each), then recorded: a download
// that fails holds the batch with a deviation.

// notice is a change to tell the namespace after the commit.
type notice struct {
	event, previous string
	phase           *PhaseRun
}

// unitWrites are values for the unit of a phase, written after the commit.
type unitWrites struct {
	phase  string
	kind   string // download, on_hold, on_restart, on_stop, on_abort
	writes []TagWrite
}

func phaseWrites(p *PhaseRun, list []Write, params map[string]string) ([]TagWrite, error) {
	out := make([]TagWrite, 0, len(list))
	for _, w := range list {
		v, err := Resolve(w.Value, params)
		if err != nil {
			return nil, err
		}
		if w.TagID <= 0 {
			return nil, fmt.Errorf("phase %s: tag %q has no tag on the unit", p.Key, w.Tag)
		}
		out = append(out, TagWrite{TagID: w.TagID, Value: v})
	}
	return out, nil
}

// Command gives a batch a command. signature is the electronic signature
// that authorized it (nil: none needed).
func (s *Store) Command(ctx context.Context, org int, id int64, cmd, reason string, by Actor, signature *int64) (*Batch, error) { //nolint:gocyclo // the command, the phases it moves, what follows
	reason, err := trimmed(reason, maxText, "reason")
	if err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	b, err := s.lock(ctx, tx, org, id)
	if err != nil {
		return nil, err
	}
	if !b.isUnreleased() {
		return nil, conflict("batch_released", "the batch record is released")
	}
	to, err := Transition(b.Status, cmd)
	if err != nil {
		return nil, conflict("batch_transition", "%s", err.Error())
	}
	if cmd == CmdStart {
		if err = s.orderOpen(ctx, tx, b); err != nil {
			return nil, err
		}
		if err = s.unitsFree(ctx, tx, org, b); err != nil {
			return nil, err
		}
	}
	now := s.now()
	phases, err := s.phases(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	params, err := s.parameters(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	values := paramValues(params)
	var post []unitWrites
	var notes []notice
	for i := range phases {
		p := &phases[i]
		switch {
		case cmd == CmdHold && p.State == StateRunning:
			if _, err = tx.ExecContext(ctx, `UPDATE batch_phases SET state = 'held', run_seconds = $2, run_since = NULL WHERE id = $1`,
				p.ID, p.elapsed(now)); err != nil {
				return nil, err
			}
			post = appendWrites(post, p, "on_hold", p.Def.OnHold, values)
			notes = append(notes, notice{EvPhase, StateRunning, p})
		case cmd == CmdRestart && p.State == StateHeld:
			dl, since := p.Download, interface{}(nil)
			switch p.Download {
			case "failed":
				dl = "pending"
			case "none", "done":
				since = now
			}
			if _, err = tx.ExecContext(ctx, `UPDATE batch_phases SET state = 'running', download = $2, run_since = $3 WHERE id = $1`,
				p.ID, dl, since); err != nil {
				return nil, err
			}
			post = appendWrites(post, p, "on_restart", p.Def.OnRestart, values)
			notes = append(notes, notice{EvPhase, StateHeld, p})
		default:
			continue
		}
		if _, err = record(ctx, tx, org, id, EvPhase, p.Key, by, now, map[string]interface{}{"from": p.State,
			"to": map[string]string{CmdHold: StateHeld, CmdRestart: StateRunning}[cmd], "name": p.Name, "command": cmd}); err != nil {
			return nil, err
		}
	}
	set := ""
	args := []interface{}{id, to}
	if cmd == CmdStart && b.StartedAt == nil {
		set = `, started_at = $3, started_by = $4, started_by_id = $5`
		args = append(args, now, by.Name, by.id())
	}
	if Final(to) {
		set = `, ended_at = $3`
		args = append(args, now)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE batches SET status = $2, updated_at = NOW()`+set+` WHERE id = $1`, args...); err != nil {
		return nil, err
	}
	if _, err = record(ctx, tx, org, id, EvCommand, "", by, now, map[string]interface{}{"command": cmd, "from": b.Status, "to": to,
		"reason": reason, "signature_id": signature}); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	for _, w := range post {
		s.writeAndRecord(ctx, org, id, w, by)
	}
	switch {
	case cmd == CmdStart:
		s.orderFollows(ctx, org, id, mes.ActionStart, by)
	case Final(to):
		s.orderFollows(ctx, org, id, "", by)
	}
	s.kick()
	nb, err := s.GetBatch(ctx, org, id)
	if err != nil {
		return nil, err
	}
	s.changed(org, nb, EvCommand, nil, b.Status)
	for _, n := range notes {
		s.changed(org, nb, n.event, s.phaseOf(nb, n.phase.Key), n.previous)
	}
	return nb, nil
}

func appendWrites(post []unitWrites, p *PhaseRun, kind string, list []Write, values map[string]string) []unitWrites {
	if len(list) == 0 {
		return post
	}
	w, err := phaseWrites(p, list, values)
	if err != nil {
		log.Printf("[BATCH] phase %s %s: %v", p.Key, kind, err)
		return post
	}
	return append(post, unitWrites{phase: p.Key, kind: kind, writes: w})
}

func (s *Store) phaseOf(b *Batch, key string) *PhaseRun {
	for i := range b.Phases {
		if b.Phases[i].Key == key {
			return &b.Phases[i]
		}
	}
	return nil
}

// unitsFree refuses to start a batch on a unit another active batch holds.
func (s *Store) unitsFree(ctx context.Context, tx *sql.Tx, org int, b *Batch) error {
	for up, asset := range b.Units {
		var other string
		err := tx.QueryRowContext(ctx, `SELECT b.code FROM batches b, jsonb_each_text(b.units) e
			WHERE b.org_id = $1 AND b.id <> $2 AND b.status IN ('running','held','paused','stopping','aborting')
			AND e.value = $3 LIMIT 1`, org, b.ID, strconv.Itoa(asset)).Scan(&other)
		if err == nil {
			return conflict("unit_busy", "the unit of %s is running batch %s", up, other)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}

// write sends values through the write hook.
func (s *Store) write(ctx context.Context, org int, w []TagWrite) []WriteResult {
	if s.Hooks.Write == nil {
		out := make([]WriteResult, len(w))
		for i := range w {
			out[i] = WriteResult{TagID: w[i].TagID, Value: w[i].Value, Error: "no write path to the PLCs"}
		}
		return out
	}
	return s.Hooks.Write(ctx, org, w)
}

func failed(results []WriteResult) []string {
	var out []string
	for _, r := range results {
		if !r.OK {
			name := r.Alias
			if name == "" {
				name = "tag " + strconv.Itoa(r.TagID)
			}
			out = append(out, name+": "+r.Error)
		}
	}
	return out
}

// writeAndRecord writes a phase's hold, restart, stop or abort values and
// records the result; a value the unit did not take is a deviation.
func (s *Store) writeAndRecord(ctx context.Context, org int, id int64, w unitWrites, by Actor) {
	// Written with the batch locked: see download.
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = s.lock(ctx, tx, org, id); err != nil {
		return
	}
	results := s.write(ctx, org, w.writes)
	now := s.now()
	bad := failed(results)
	if _, err = record(ctx, tx, org, id, EvWrite, w.phase, by, now, map[string]interface{}{"kind": w.kind, "values": results,
		"ok": len(bad) == 0}); err != nil {
		log.Printf("[BATCH] batch %d: record write: %v", id, err)
		return
	}
	if len(bad) > 0 {
		if err = s.deviate(ctx, tx, org, id, w.phase, "write_failed", "major",
			fmt.Sprintf("%s values not taken by the unit: %s", w.kind, strings.Join(bad, "; ")), System, now); err != nil {
			return
		}
	}
	_ = tx.Commit()
}

// orderBatches is what the batches of an order did, and what is left of them.
type orderBatches struct {
	made         float64  // the size of the complete ones
	uoms         []string // the units it is in
	complete     int
	idle, active int // not started; started and not ended
}

func (s *Store) batchesOf(ctx context.Context, org int, order int64) (orderBatches, error) {
	var x orderBatches
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(size) FILTER (WHERE status = 'complete'), 0),
			COALESCE(array_agg(DISTINCT uom) FILTER (WHERE status = 'complete'), '{}'), COUNT(*) FILTER (WHERE status = 'complete'),
			COUNT(*) FILTER (WHERE status = 'idle'), COUNT(*) FILTER (WHERE status NOT IN ('idle','complete','stopped','aborted'))
		FROM batches WHERE org_id = $1 AND order_id = $2`, org, order).
		Scan(&x.made, pq.Array(&x.uoms), &x.complete, &x.idle, &x.active)
	return x, err
}

// orderAction is what an order does when one of its batches ends (status).
// It is completed once its batches made its quantity and none is left; an
// order without a quantity, once none is left. A quantity in another unit
// than the batches' cannot be compared: a person completes that order. A
// batch stopped or aborted with nothing else running pauses it.
func orderAction(status string, o *mes.Order, b orderBatches) string {
	if !mes.Active(o.Status) {
		return ""
	}
	if b.idle+b.active == 0 && b.complete > 0 {
		done := b.made >= o.Quantity-1e-9
		for _, u := range b.uoms {
			done = done && (o.Quantity == 0 || o.UOM == "" || strings.EqualFold(u, o.UOM))
		}
		if done {
			return mes.ActionComplete
		}
	}
	if status != StateComplete && b.active == 0 && o.Status == mes.StatusRunning {
		return mes.ActionPause
	}
	return ""
}

// orderOpen refuses to start a batch of an order that ended.
func (s *Store) orderOpen(ctx context.Context, tx *sql.Tx, b *Batch) error {
	if b.OrderID == nil {
		return nil
	}
	var code, status string
	err := tx.QueryRowContext(ctx, `SELECT code, status FROM production_orders WHERE id = $1`, *b.OrderID).Scan(&code, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return orderEnded(code, status)
}

func orderEnded(code, status string) error {
	switch status {
	case mes.StatusCompleted:
		return conflict("order_closed", "order %s is completed: reopen it to make more of it", code)
	case mes.StatusClosed:
		return conflict("order_closed", "order %s is closed", code)
	case mes.StatusCancelled:
		return conflict("order_closed", "order %s is cancelled: reopen it to make it", code)
	}
	return nil
}

// orderFollows keeps the batch's production order with it: started (or
// resumed) with the batch, moved by orderAction when it ends. Best effort:
// the outcome is recorded either way.
func (s *Store) orderFollows(ctx context.Context, org int, id int64, action string, by Actor) {
	if s.MES == nil {
		return
	}
	b, err := s.batchRow(ctx, s.DB, org, id)
	if err != nil || b.OrderID == nil {
		return
	}
	o, err := s.MES.GetOrder(ctx, org, *b.OrderID)
	if err != nil {
		return
	}
	switch {
	case action == "":
		all, berr := s.batchesOf(ctx, org, o.ID)
		if berr != nil {
			log.Printf("[BATCH] order %d: its batches: %v", o.ID, berr)
			return
		}
		if action = orderAction(b.Status, o, all); action == "" {
			return
		}
	case action == mes.ActionStart && o.Status == mes.StatusPaused:
		action = mes.ActionResume
	case action == mes.ActionStart && o.Status != mes.StatusPlanned && o.Status != mes.StatusReleased:
		return
	}
	data := map[string]interface{}{"order_id": o.ID, "order": o.Code, "action": action, "from": o.Status}
	if no, aerr := s.MES.ApplyAction(ctx, org, o.ID, action, by.Name, "batch "+b.Code); aerr != nil {
		data["ok"], data["error"] = false, aerr.Error()
	} else {
		data["ok"], data["to"] = true, no.Status
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = s.lock(ctx, tx, org, id); err != nil {
		return
	}
	if _, err = record(ctx, tx, org, id, EvOrder, "", by, s.now(), data); err != nil {
		return
	}
	_ = tx.Commit()
}

// deviate opens a deviation in a transaction that holds the batch.
func (s *Store) deviate(ctx context.Context, tx *sql.Tx, org int, id int64, phase, kind, severity, desc string, by Actor, now time.Time) error {
	var did int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO batch_deviations (org_id, batch_id, phase_key, kind, severity, description, opened_by, opened_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`, org, id, phase, kind, severity, desc, by.Name, now).Scan(&did); err != nil {
		return err
	}
	_, err := record(ctx, tx, org, id, EvDeviation, phase, by, now, map[string]interface{}{"deviation_id": did, "kind": kind,
		"severity": severity, "description": desc})
	return err
}

// ---- the engine ------------------------------------------------------------

// ActiveBatches lists the batches the engine works: running, paused,
// stopping or aborting, of organizations with the module on.
func (s *Store) ActiveBatches(ctx context.Context) ([][2]int64, error) {
	off := modules.OrgsWithout(ctx, s.DB, modules.Batch)
	rows, err := s.DB.QueryContext(ctx, `SELECT id, org_id FROM batches WHERE status IN ('running','paused','stopping','aborting') ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out [][2]int64
	for rows.Next() {
		var id, org int64
		if err := rows.Scan(&id, &org); err != nil {
			return nil, err
		}
		if !off[int(org)] {
			out = append(out, [2]int64{id, org})
		}
	}
	return out, rows.Err()
}

// Tick works every active batch once.
func (s *Store) Tick(ctx context.Context) {
	list, err := s.ActiveBatches(ctx)
	if err != nil {
		log.Printf("[BATCH] engine: %v", err)
		return
	}
	for _, x := range list {
		if err := s.Step(ctx, int(x[1]), x[0]); err != nil && !errors.Is(err, ErrNotFound) {
			log.Printf("[BATCH] batch %d: %v", x[0], err)
		}
	}
}

// Run is the engine: a tick every interval and whenever kicked, until ctx
// ends.
func (s *Store) Run(ctx context.Context, interval time.Duration, kick <-chan struct{}) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-kick:
		}
		s.Tick(ctx)
	}
}

type download struct {
	phase  *PhaseRun
	writes []TagWrite
}

// Step works one batch once.
func (s *Store) Step(ctx context.Context, org int, id int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var got int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM batches WHERE id = $1 AND org_id = $2 FOR UPDATE SKIP LOCKED`, id, org).Scan(&got)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // another core-api works it, or it is gone
	}
	if err != nil {
		return err
	}
	b, err := s.batchRow(ctx, tx, org, id)
	if err != nil {
		return err
	}
	switch b.Status {
	case StateRunning, StatePaused, StateStopping, StateAborting:
	default:
		return nil
	}
	phases, err := s.phases(ctx, tx, id)
	if err != nil {
		return err
	}
	params, err := s.parameters(ctx, tx, id)
	if err != nil {
		return err
	}
	values := paramValues(params)
	w := &stepWork{s: s, tx: tx, org: org, b: b, now: s.now(), values: values, phases: phases}
	if err = w.run(ctx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for i := range w.downloads {
		s.download(ctx, org, id, w.downloads[i].phase.Key, w.downloads[i].writes)
	}
	for _, x := range w.post {
		s.writeAndRecord(ctx, org, id, x, System)
	}
	if Final(w.batchTo) {
		s.orderFollows(ctx, org, id, "", System)
	}
	if len(w.notes) > 0 || len(w.downloads) > 0 {
		nb, gerr := s.GetBatch(ctx, org, id)
		if gerr == nil {
			for _, n := range w.notes {
				var ph *PhaseRun
				if n.phase != nil {
					ph = s.phaseOf(nb, n.phase.Key)
				}
				s.changed(org, nb, n.event, ph, n.previous)
			}
		}
	}
	return nil
}

// stepWork is one step of one batch, in its transaction.
type stepWork struct {
	s         *Store
	tx        *sql.Tx
	org       int
	b         *Batch
	now       time.Time
	values    map[string]string
	phases    []PhaseRun
	downloads []download
	post      []unitWrites
	notes     []notice
	batchTo   string
}

func (w *stepWork) phaseEvent(ctx context.Context, p *PhaseRun, from, to string, data map[string]interface{}) error {
	if data == nil {
		data = map[string]interface{}{}
	}
	data["from"], data["to"], data["name"] = from, to, p.Name
	if _, err := record(ctx, w.tx, w.org, w.b.ID, EvPhase, p.Key, System, w.now, data); err != nil {
		return err
	}
	p.State = to
	w.notes = append(w.notes, notice{EvPhase, from, p})
	return nil
}

func (w *stepWork) run(ctx context.Context) error {
	switch w.b.Status {
	case StateStopping, StateAborting:
		return w.end(ctx)
	}
	held := false
	for i := range w.phases {
		p := &w.phases[i]
		if p.State != StateRunning {
			continue
		}
		hold, err := w.running(ctx, p)
		if err != nil {
			return err
		}
		held = held || hold
	}
	if held {
		return w.holdBatch(ctx)
	}
	if w.b.Status != StateRunning {
		return nil // paused: what runs finishes, nothing new starts
	}
	byKey := map[string]*PhaseRun{}
	for i := range w.phases {
		byKey[w.phases[i].Key] = &w.phases[i]
	}
	for i := range w.phases {
		p := &w.phases[i]
		if p.State != StateIdle || !w.ready(p, byKey) {
			continue
		}
		hold, err := w.start(ctx, p)
		if err != nil {
			return err
		}
		if hold {
			return w.holdBatch(ctx)
		}
		// A phase that completes as soon as it is downloaded, or that has
		// nothing to download, may complete in this same step.
		if p.State == StateRunning {
			if hold, err = w.running(ctx, p); err != nil || hold {
				if hold {
					return w.holdBatch(ctx)
				}
				return err
			}
		}
	}
	for i := range w.phases {
		if w.phases[i].State != StateComplete {
			return nil
		}
	}
	return w.finish(ctx, StateComplete)
}

// ready: its predecessors are complete and its transition condition holds.
func (w *stepWork) ready(p *PhaseRun, byKey map[string]*PhaseRun) bool {
	for _, k := range p.Predecessors {
		if q := byKey[k]; q == nil || q.State != StateComplete {
			return false
		}
	}
	if p.Def.Condition == nil {
		return true
	}
	ok, _ := w.holds(p.Def.Condition)
	return ok
}

// holds evaluates a condition on the tag's current value.
func (w *stepWork) holds(c *Condition) (bool, error) {
	if w.s.Hooks.Value == nil || c.TagID <= 0 {
		return false, nil
	}
	cur, ok := w.s.Hooks.Value(c.TagID)
	if !ok {
		return false, nil
	}
	target, err := Resolve(c.Value, w.values)
	if err != nil {
		return false, err
	}
	return Compare(cur, c.Op, target)
}

// start starts a phase: its parameters are claimed for download (written
// after the commit). hold reports a phase that cannot be started (a value
// missing): the batch holds.
func (w *stepWork) start(ctx context.Context, p *PhaseRun) (bool, error) {
	dl := "none"
	var since interface{} = w.now
	var writes []TagWrite
	if len(p.Def.Parameters) > 0 {
		var err error
		if writes, err = phaseWrites(p, p.Def.Parameters, w.values); err != nil {
			return true, w.failPhase(ctx, p, err.Error())
		}
		dl, since = "sending", nil
	}
	if _, err := w.tx.ExecContext(ctx, `UPDATE batch_phases SET state = 'running', download = $2, download_claimed = $3, started_at = $3,
		run_since = $4 WHERE id = $1`, p.ID, dl, w.now, since); err != nil {
		return false, err
	}
	p.Download = dl
	p.StartedAt = &w.now
	if since != nil {
		p.runSince = &w.now
	}
	if dl == "sending" {
		w.downloads = append(w.downloads, download{phase: p, writes: writes})
	}
	return false, w.phaseEvent(ctx, p, StateIdle, StateRunning, map[string]interface{}{"unit": p.AssetID, "download": len(writes)})
}

// running looks at a running phase: its download, its completion, its
// timeout. hold reports that the batch must hold.
func (w *stepWork) running(ctx context.Context, p *PhaseRun) (bool, error) {
	switch p.Download {
	case "pending":
		writes, err := phaseWrites(p, p.Def.Parameters, w.values)
		if err != nil {
			return true, w.failPhase(ctx, p, err.Error())
		}
		if _, err = w.tx.ExecContext(ctx, `UPDATE batch_phases SET download = 'sending', download_claimed = $2 WHERE id = $1`, p.ID, w.now); err != nil {
			return false, err
		}
		p.Download = "sending"
		w.downloads = append(w.downloads, download{phase: p, writes: writes})
		return false, nil
	case "sending":
		if p.claimed != nil && w.now.Sub(*p.claimed) > w.s.staleAfter() {
			return true, w.failPhase(ctx, p, "the download got no answer (the server sending it stopped?)")
		}
		return false, nil
	case "failed":
		return false, nil
	}
	done, err := w.completed(p)
	if err != nil {
		return true, w.failPhase(ctx, p, err.Error())
	}
	if done {
		el := p.elapsed(w.now)
		if _, err = w.tx.ExecContext(ctx, `UPDATE batch_phases SET state = 'complete', ended_at = $2, run_seconds = $3, run_since = NULL
			WHERE id = $1`, p.ID, w.now, el); err != nil {
			return false, err
		}
		p.EndedAt, p.RunSeconds, p.runSince = &w.now, el, nil
		return false, w.phaseEvent(ctx, p, StateRunning, StateComplete, map[string]interface{}{"seconds": round(el), "mode": p.Def.Complete.Mode})
	}
	if t := p.Def.TimeoutS; t > 0 && !p.TimedOut && p.elapsed(w.now) > t {
		if _, err = w.tx.ExecContext(ctx, `UPDATE batch_phases SET timed_out = true WHERE id = $1`, p.ID); err != nil {
			return false, err
		}
		p.TimedOut = true
		return false, w.s.deviate(ctx, w.tx, w.org, w.b.ID, p.Key, "timeout", "minor",
			fmt.Sprintf("phase %s has run more than its %s s", p.Name, fmtNum(t)), System, w.now)
	}
	return false, nil
}

func round(x float64) float64 { return float64(int64(x*1000+0.5)) / 1000 }

// completed says whether a running, downloaded phase is complete.
func (w *stepWork) completed(p *PhaseRun) (bool, error) {
	c := &p.Def.Complete
	switch c.Mode {
	case CompleteDownload:
		return true, nil
	case CompleteTag:
		if c.Condition == nil {
			return false, nil
		}
		return w.holds(c.Condition)
	case CompleteTimer:
		secs := c.Seconds
		if c.SecondsParam != "" {
			v, err := strconv.ParseFloat(w.values[c.SecondsParam], 64)
			if err != nil {
				return false, fmt.Errorf("the timer's parameter %s is not a number", c.SecondsParam)
			}
			secs = v
		}
		return p.elapsed(w.now) >= secs, nil
	}
	return false, nil // confirm: the operator completes it
}

// failPhase holds a phase that cannot go on, with a critical deviation.
func (w *stepWork) failPhase(ctx context.Context, p *PhaseRun, why string) error {
	from := p.State
	if _, err := w.tx.ExecContext(ctx, `UPDATE batch_phases SET state = 'held', download = 'failed', run_seconds = $2, run_since = NULL
		WHERE id = $1`, p.ID, p.elapsed(w.now)); err != nil {
		return err
	}
	p.Download = "failed"
	if err := w.s.deviate(ctx, w.tx, w.org, w.b.ID, p.Key, "download_failed", "critical",
		fmt.Sprintf("phase %s: %s", p.Name, why), System, w.now); err != nil {
		return err
	}
	return w.phaseEvent(ctx, p, from, StateHeld, map[string]interface{}{"reason": why})
}

// holdBatch holds the batch (a phase failed): every running phase holds.
func (w *stepWork) holdBatch(ctx context.Context) error {
	from := w.b.Status
	for i := range w.phases {
		p := &w.phases[i]
		if p.State != StateRunning {
			continue
		}
		if _, err := w.tx.ExecContext(ctx, `UPDATE batch_phases SET state = 'held', run_seconds = $2, run_since = NULL WHERE id = $1`,
			p.ID, p.elapsed(w.now)); err != nil {
			return err
		}
		w.post = appendWrites(w.post, p, "on_hold", p.Def.OnHold, w.values)
		if err := w.phaseEvent(ctx, p, StateRunning, StateHeld, nil); err != nil {
			return err
		}
	}
	if _, err := w.tx.ExecContext(ctx, `UPDATE batches SET status = 'held', updated_at = NOW() WHERE id = $1`, w.b.ID); err != nil {
		return err
	}
	if _, err := record(ctx, w.tx, w.org, w.b.ID, EvState, "", System, w.now, map[string]interface{}{"from": from, "to": StateHeld,
		"reason": "a phase failed"}); err != nil {
		return err
	}
	w.b.Status = StateHeld
	w.notes = append(w.notes, notice{EvState, from, nil})
	return nil
}

// end brings a stopping or aborting batch to its end: its running and held
// phases stop (or abort), with their stop (or abort) values written.
func (w *stepWork) end(ctx context.Context) error {
	to, kind := StateStopped, "on_stop"
	if w.b.Status == StateAborting {
		to, kind = StateAborted, "on_abort"
	}
	for i := range w.phases {
		p := &w.phases[i]
		if p.State != StateRunning && p.State != StateHeld {
			continue
		}
		el := p.elapsed(w.now)
		if _, err := w.tx.ExecContext(ctx, `UPDATE batch_phases SET state = $2, ended_at = $3, run_seconds = $4, run_since = NULL WHERE id = $1`,
			p.ID, to, w.now, el); err != nil {
			return err
		}
		list := p.Def.OnStop
		if to == StateAborted {
			list = p.Def.OnAbort
		}
		w.post = appendWrites(w.post, p, kind, list, w.values)
		if err := w.phaseEvent(ctx, p, p.State, to, nil); err != nil {
			return err
		}
	}
	return w.finish(ctx, to)
}

// finish ends the batch.
func (w *stepWork) finish(ctx context.Context, to string) error {
	from := w.b.Status
	if _, err := w.tx.ExecContext(ctx, `UPDATE batches SET status = $2, ended_at = $3, updated_at = NOW() WHERE id = $1`, w.b.ID, to, w.now); err != nil {
		return err
	}
	if _, err := record(ctx, w.tx, w.org, w.b.ID, EvState, "", System, w.now, map[string]interface{}{"from": from, "to": to}); err != nil {
		return err
	}
	w.b.Status, w.batchTo = to, to
	w.notes = append(w.notes, notice{EvState, from, nil})
	return nil
}

// download writes a phase's parameters and records what became of them:
// done, its timer starts; failed, the phase and the batch hold with a
// deviation. The values are written with the batch locked, so a command's
// writes (hold, restart, stop, abort) never cross them: the unit receives
// them in the order the batch went through its states. A download that a
// stop or an abort overtook is not written at all.
func (s *Store) download(ctx context.Context, org int, id int64, key string, writes []TagWrite) { //nolint:gocyclo // done, failed, or overtaken by a stop
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	b, err := s.lock(ctx, tx, org, id)
	if err != nil {
		return
	}
	if b.Status == StateStopping || b.Status == StateAborting || Final(b.Status) {
		return
	}
	phases, err := s.phases(ctx, tx, id)
	if err != nil {
		return
	}
	var p *PhaseRun
	for i := range phases {
		if phases[i].Key == key {
			p = &phases[i]
		}
	}
	if p == nil || (p.State != StateRunning && p.State != StateHeld) {
		return
	}
	results := s.write(ctx, org, writes)
	now := s.now()
	bad := failed(results)
	if _, err = record(ctx, tx, org, id, EvDownload, key, System, now, map[string]interface{}{"values": results, "ok": len(bad) == 0}); err != nil {
		log.Printf("[BATCH] batch %d: record download: %v", id, err)
		return
	}
	var notes []notice
	switch {
	case p.Download != "sending":
		// Stopped or aborted meanwhile: recorded, nothing else.
	case len(bad) == 0:
		var since interface{}
		if p.State == StateRunning {
			since = now
		}
		if _, err = tx.ExecContext(ctx, `UPDATE batch_phases SET download = 'done', run_since = $2 WHERE id = $1`, p.ID, since); err != nil {
			return
		}
	default:
		if _, err = tx.ExecContext(ctx, `UPDATE batch_phases SET download = 'failed', state = CASE WHEN state = 'running' THEN 'held' ELSE state END,
			run_since = NULL WHERE id = $1`, p.ID); err != nil {
			return
		}
		if err = s.deviate(ctx, tx, org, id, key, "download_failed", "critical",
			fmt.Sprintf("phase %s: parameters not taken by the unit: %s", p.Name, strings.Join(bad, "; ")), System, now); err != nil {
			return
		}
		if p.State == StateRunning {
			if _, err = record(ctx, tx, org, id, EvPhase, key, System, now, map[string]interface{}{"from": StateRunning, "to": StateHeld,
				"name": p.Name, "reason": "download failed"}); err != nil {
				return
			}
			notes = append(notes, notice{EvPhase, StateRunning, p})
		}
		if b.Status == StateRunning || b.Status == StatePaused {
			// The other running phases hold with it.
			for i := range phases {
				q := &phases[i]
				if q.State != StateRunning || q.Key == key {
					continue
				}
				if _, err = tx.ExecContext(ctx, `UPDATE batch_phases SET state = 'held', run_seconds = $2, run_since = NULL WHERE id = $1`,
					q.ID, q.elapsed(now)); err != nil {
					return
				}
				if _, err = record(ctx, tx, org, id, EvPhase, q.Key, System, now, map[string]interface{}{"from": StateRunning, "to": StateHeld,
					"name": q.Name}); err != nil {
					return
				}
				notes = append(notes, notice{EvPhase, StateRunning, q})
			}
			if _, err = tx.ExecContext(ctx, `UPDATE batches SET status = 'held', updated_at = NOW() WHERE id = $1`, id); err != nil {
				return
			}
			if _, err = record(ctx, tx, org, id, EvState, "", System, now, map[string]interface{}{"from": b.Status, "to": StateHeld,
				"reason": "download failed"}); err != nil {
				return
			}
			notes = append(notes, notice{EvState, b.Status, nil})
		}
	}
	if err = tx.Commit(); err != nil {
		return
	}
	if len(notes) > 0 {
		if nb, gerr := s.GetBatch(ctx, org, id); gerr == nil {
			for _, n := range notes {
				var ph *PhaseRun
				if n.phase != nil {
					ph = s.phaseOf(nb, n.phase.Key)
				}
				s.changed(org, nb, n.event, ph, n.previous)
			}
		}
	}
	s.kick()
}

// Confirm completes a phase waiting for the operator, with the values
// recorded; a value out of its limits is a deviation (the phase completes).
func (s *Store) Confirm(ctx context.Context, org int, id int64, key string, values map[string]string, comment string, by Actor, //nolint:gocyclo // each value checked against its field
	signature *int64) (*Batch, error) {
	comment, err := trimmed(comment, maxText, "comment")
	if err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	b, err := s.lock(ctx, tx, org, id)
	if err != nil {
		return nil, err
	}
	if b.Status != StateRunning && b.Status != StatePaused {
		return nil, conflict("batch_state", "the batch is %s: phases are confirmed while it runs", b.Status)
	}
	phases, err := s.phases(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	var p *PhaseRun
	for i := range phases {
		if phases[i].Key == key {
			p = &phases[i]
		}
	}
	if p == nil {
		return nil, ErrNotFound
	}
	if !p.Waiting {
		return nil, conflict("phase_not_waiting", "phase %s is not waiting for a confirmation (it is %s)", p.Name, p.State)
	}
	fields := map[string]*RecordField{}
	for i := range p.Def.Record {
		fields[p.Def.Record[i].Key] = &p.Def.Record[i]
	}
	for k := range values {
		if fields[k] == nil {
			return nil, invalid("%q is not a value phase %s records", k, p.Name)
		}
	}
	recorded := map[string]string{}
	var outside []string
	for i := range p.Def.Record {
		f := &p.Def.Record[i]
		v, given := values[f.Key]
		out, cerr := f.CheckRecord(v, given)
		if cerr != nil {
			return nil, invalidCode("record_invalid", "%s", cerr.Error())
		}
		if given && strings.TrimSpace(v) != "" {
			recorded[f.Key] = strings.TrimSpace(v)
		}
		if out {
			outside = append(outside, fmt.Sprintf("%s %s %s outside %s", f.Name, strings.TrimSpace(v), f.Unit, limitsText(f.Min, f.Max)))
		}
	}
	now := s.now()
	el := p.elapsed(now)
	recRaw, _ := json.Marshal(recorded)
	if _, err = tx.ExecContext(ctx, `UPDATE batch_phases SET state = 'complete', ended_at = $2, run_seconds = $3, run_since = NULL, records = $4,
		confirmed_by = $5 WHERE id = $1`, p.ID, now, el, recRaw, by.Name); err != nil {
		return nil, err
	}
	if _, err = record(ctx, tx, org, id, EvConfirm, key, by, now, map[string]interface{}{"values": recorded, "comment": comment,
		"prompt": p.Def.Complete.Prompt, "signature_id": signature}); err != nil {
		return nil, err
	}
	for _, o := range outside {
		if err = s.deviate(ctx, tx, org, id, key, "record_out_of_limits", "major", o, by, now); err != nil {
			return nil, err
		}
	}
	if _, err = record(ctx, tx, org, id, EvPhase, key, by, now, map[string]interface{}{"from": StateRunning, "to": StateComplete,
		"name": p.Name, "seconds": round(el), "mode": CompleteConfirm}); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.kick()
	nb, err := s.GetBatch(ctx, org, id)
	if err != nil {
		return nil, err
	}
	s.changed(org, nb, EvPhase, s.phaseOf(nb, key), StateRunning)
	return nb, nil
}

func limitsText(mn, mx *float64) string {
	switch {
	case mn != nil && mx != nil:
		return fmtNum(*mn) + "–" + fmtNum(*mx)
	case mn != nil:
		return "≥ " + fmtNum(*mn)
	case mx != nil:
		return "≤ " + fmtNum(*mx)
	}
	return ""
}
