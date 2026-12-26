package sequences

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"
)

// The runs of the sequences: started by an operator or a rule, worked by the
// engine of the server that owns them.

func (e *Engine) tickRuns(ctx context.Context, off map[int]bool) {
	rows, err := e.DB.QueryContext(ctx, `SELECT id, org_id FROM sequence_runs WHERE status = 'running' ORDER BY id`)
	if err != nil {
		log.Printf("[SEQUENCES] runs: %v", err)
		return
	}
	type ref struct {
		id  int64
		org int
	}
	var list []ref
	for rows.Next() {
		var r ref
		if rows.Scan(&r.id, &r.org) == nil && !off[r.org] {
			list = append(list, r)
		}
	}
	_ = rows.Close()
	for _, r := range list {
		if err := e.StepRun(ctx, r.org, r.id); err != nil && !errors.Is(err, ErrNotFound) {
			log.Printf("[SEQUENCES] run %d: %v", r.id, err)
		}
	}
}

// ownerAlive says whether another engine works the run and is alive.
func (e *Engine) ownerAlive(ctx context.Context, q querier, owner string) bool {
	if owner == "" || owner == e.ID {
		return false
	}
	var alive bool
	err := q.QueryRowContext(ctx, `SELECT heartbeat_at > NOW() - $2::interval FROM sequence_engines WHERE id = $1`,
		owner, fmt.Sprintf("%d milliseconds", e.StaleAfter.Milliseconds())).Scan(&alive)
	return err == nil && alive
}

// StepRun works one running run once: under its row lock, taking it over
// from a stopped engine, advancing it and claiming its writes, which are sent
// after the commit.
func (e *Engine) StepRun(ctx context.Context, org int, id int64) error {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	r, err := lockRun(ctx, tx, org, id, true)
	if err != nil {
		return err
	}
	if r.Status != RunRunning || e.ownerAlive(ctx, tx, r.Owner) {
		return nil // another engine works it
	}
	if r.Phase == PhaseWriting && e.isWriting(r.ID) {
		return nil // waiting for the devices
	}
	now := e.now()
	p := &Plan{}
	if r.Owner != "" && r.Owner != e.ID {
		p.merge(r.Takeover(now))
	}
	r.Owner = e.ID
	if r.Status == RunRunning {
		def := r.Def
		p.merge(r.Advance(func(expr string) CondResult {
			return e.progs.evaluate(expr, def.Bindings, e.Hooks.Values, now)
		}, now))
	}
	if err = saveRun(ctx, tx, r); err != nil {
		return err
	}
	if err = addRunEvents(ctx, tx, r, p.Events, nil); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	e.execute(ctx, r, p, nil)
	return nil
}

// execute does what a plan asks, after its commit: the alarm, the writes
// (recorded in the run when they are its step's), the alarm to clear.
func (e *Engine) execute(ctx context.Context, r *Run, p *Plan, by *int) {
	if p.Alarm != "" && e.Hooks.Alarm != nil {
		if tag := r.Def.alarmTag(); tag > 0 {
			if aid, err := e.Hooks.Alarm(ctx, r.OrgID, tag, r.Def.Severity, p.Alarm, float64(r.Step+1)); err == nil {
				_, _ = e.DB.ExecContext(ctx, `UPDATE sequence_runs SET state = jsonb_set(state, '{alarm_id}', to_jsonb($2::int)) WHERE id = $1`,
					r.ID, aid)
				r.AlarmID = aid
			}
		}
	}
	if p.ClearAlarm && r.AlarmID > 0 && e.Hooks.ClearAlarm != nil {
		e.Hooks.ClearAlarm(ctx, r.OrgID, r.AlarmID)
		_, _ = e.DB.ExecContext(ctx, `UPDATE sequence_runs SET state = state - 'alarm_id' WHERE id = $1`, r.ID)
	}
	if len(p.Writes) == 0 {
		return
	}
	if p.WritesFor == WritesStep {
		e.setWriting(r.ID, true)
	}
	e.aside("sequence writes", time.Duration(len(p.Writes)+1)*writeLimit, func(ctx context.Context) {
		defer e.Kick()
		if p.WritesFor != WritesStep {
			results := e.write(ctx, r, p)
			_ = addRunEvents(ctx, e.DB, r, []RunEvent{{Kind: "abort_writes", Step: r.Step, Detail: resultsText(results)}}, by)
			return
		}
		defer e.setWriting(r.ID, false)
		next, err := e.recordWrites(ctx, r.OrgID, r.ID, e.write(ctx, r, p))
		if err != nil {
			log.Printf("[SEQUENCES] run %d: recording the writes: %v", r.ID, err)
			return
		}
		if next != nil {
			e.execute(ctx, next.run, next.plan, nil)
		}
	})
}

func (e *Engine) isWriting(run int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.writing[run]
}

func (e *Engine) setWriting(run int64, on bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !on {
		delete(e.writing, run)
		return
	}
	if e.writing == nil {
		e.writing = map[int64]bool{}
	}
	e.writing[run] = true
}

// write carries out a plan's writes, in order, each confirmed by its device
// before the next. A step stops at the first that fails: what follows was
// meant for a plant where it had worked. The writes of an abort are all
// tried: each brings its part to safety.
func (e *Engine) write(ctx context.Context, r *Run, p *Plan) []WriteResult {
	out := make([]WriteResult, 0, len(p.Writes))
	detail := fmt.Sprintf("sequence %d (%s) run %d", r.SequenceID, r.Def.Name, r.ID)
	if p.WritesFor == WritesStep && r.Step < len(r.Def.Steps) {
		detail += fmt.Sprintf(" step %d (%s)", r.Step+1, r.Def.Steps[r.Step].Name)
	}
	failed := false
	for _, w := range p.Writes {
		res := WriteResult{TagID: w.TagID, Value: w.Value, OK: true}
		switch {
		case failed && p.WritesFor == WritesStep:
			res.OK, res.Error = false, "not written: a write before it failed"
		case e.Hooks.Write == nil:
			res.OK, res.Error = false, "the write path is not ready"
		default:
			if err := e.Hooks.Write(ctx, r.OrgID, w.TagID, w.Value, "sequence", detail); err != nil {
				res.OK, res.Error = false, err.Error()
			}
		}
		failed = failed || !res.OK
		out = append(out, res)
	}
	return out
}

func resultsText(results []WriteResult) string {
	s := ""
	for i, w := range results {
		if i > 0 {
			s += "; "
		}
		if w.OK {
			s += fmt.Sprintf("t%d=%v ok", w.TagID, w.Value)
		} else {
			s += fmt.Sprintf("t%d=%v refused: %s", w.TagID, w.Value, w.Error)
		}
	}
	return s
}

type followUp struct {
	run  *Run
	plan *Plan
}

// recordWrites keeps a step's write results in its run.
func (e *Engine) recordWrites(ctx context.Context, org int, id int64, results []WriteResult) (*followUp, error) {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	r, err := lockRun(ctx, tx, org, id, false)
	if err != nil {
		return nil, err
	}
	p := r.RecordWrites(results, e.now())
	if err = saveRun(ctx, tx, r); err != nil {
		return nil, err
	}
	if err = addRunEvents(ctx, tx, r, p.Events, nil); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	e.Kick()
	if p.Alarm == "" && len(p.Writes) == 0 && !p.ClearAlarm {
		return nil, nil
	}
	p.Events = nil
	return &followUp{run: r, plan: p}, nil
}

// Start starts a run of a sequence. by is the user (nil for a rule), source
// says who started it.
func (e *Engine) Start(ctx context.Context, org, sequenceID int, by *int, source string) (*Run, error) {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	s, err := scanSequence(tx.QueryRowContext(ctx, `SELECT id, org_id, definition, enabled, updated_at FROM sequences
		WHERE id = $1 AND org_id = $2 FOR UPDATE`, sequenceID, org))
	if err != nil {
		return nil, ErrNotFound
	}
	if !s.Enabled {
		return nil, ErrDisabled
	}
	var stale []int
	rows, err := tx.QueryContext(ctx, `SELECT status, COALESCE((state->>'alarm_id')::int, 0) FROM sequence_runs WHERE sequence_id = $1`, sequenceID)
	if err != nil {
		return nil, err
	}
	busy := false
	for rows.Next() {
		var status string
		var alarm int
		if rows.Scan(&status, &alarm) == nil {
			busy = busy || !Final(status)
			if status == RunFailed && alarm > 0 {
				stale = append(stale, alarm)
			}
		}
	}
	_ = rows.Close()
	if busy && !s.AllowConcurrent {
		return nil, ErrBusy
	}
	r, p := NewRun(s, by, source, e.now())
	if err = insertRun(ctx, tx, r); err != nil {
		return nil, err
	}
	if err = addRunEvents(ctx, tx, r, p.Events, by); err != nil {
		return nil, err
	}
	// The alarms of earlier failed runs end with a new start.
	if _, err = tx.ExecContext(ctx, `UPDATE sequence_runs SET state = state - 'alarm_id' WHERE sequence_id = $1 AND status = 'failed'`, sequenceID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	for _, a := range stale {
		if e.Hooks.ClearAlarm != nil {
			e.Hooks.ClearAlarm(ctx, org, a)
		}
	}
	e.Kick()
	return r, nil
}

// Command applies hold, resume, abort or confirm to a run.
func (e *Engine) Command(ctx context.Context, org int, id int64, cmd string, by *int) (*Run, error) {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	r, err := lockRun(ctx, tx, org, id, false)
	if err != nil {
		return nil, err
	}
	p, err := r.Command(cmd, e.now())
	if err != nil {
		return nil, err
	}
	// The command is the operator's decision: a run left by a stopped engine
	// is claimed afresh, without its on_restart.
	if !e.ownerAlive(ctx, tx, r.Owner) {
		r.Owner = ""
	}
	if err = saveRun(ctx, tx, r); err != nil {
		return nil, err
	}
	if err = addRunEvents(ctx, tx, r, p.Events, by); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	e.execute(ctx, r, p, by)
	e.Kick()
	return r, nil
}

// AbortSequence aborts every run under way of a sequence; it answers how many.
func (e *Engine) AbortSequence(ctx context.Context, org, sequenceID int, by *int) (int, error) {
	runs, err := e.queryRuns(ctx, `org_id = $1 AND sequence_id = $2 AND status IN ('running','held')`, 0, org, sequenceID)
	if err != nil {
		return 0, err
	}
	n := 0
	for i := range runs {
		if _, err := e.Command(ctx, org, runs[i].ID, CmdAbort, by); err == nil {
			n++
		}
	}
	return n, nil
}

// RuleCommand is a rule's sequence action: start or abort. It answers what
// it did.
func (e *Engine) RuleCommand(ctx context.Context, org, sequenceID int, cmd, source string) (string, error) {
	switch cmd {
	case "", CmdStart:
		r, err := e.Start(ctx, org, sequenceID, nil, source)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("run %d of sequence %d started", r.ID, sequenceID), nil
	case CmdAbort:
		n, err := e.AbortSequence(ctx, org, sequenceID, nil)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d runs of sequence %d aborted", n, sequenceID), nil
	}
	return "", fmt.Errorf("unknown sequence command %q (start, abort)", cmd)
}
