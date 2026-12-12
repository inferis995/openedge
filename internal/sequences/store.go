package sequences

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ErrNotFound: no such interlock, sequence or run in the organization.
var ErrNotFound = errors.New("not found")

// ErrBusy: the sequence already has a run under way.
var ErrBusy = errors.New("the sequence already has a run under way")

// ErrDisabled: the sequence is disabled.
var ErrDisabled = errors.New("the sequence is disabled")

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
	QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
}

// ---- interlocks ---------------------------------------------------------------

// InterlockView is an interlock with its live state.
type InterlockView struct {
	Interlock
	State InterlockState `json:"state"`
}

const interlockCols = `i.id, i.org_id, i.definition, i.enabled, i.updated_at, COALESCE(s.state, '{}'::jsonb)`

func scanInterlock(sc interface{ Scan(...interface{}) error }) (*InterlockView, error) {
	var v InterlockView
	var def, state []byte
	var id, org int
	var enabled bool
	var updated time.Time
	if err := sc.Scan(&id, &org, &def, &enabled, &updated, &state); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(def, &v.Interlock); err != nil {
		return nil, fmt.Errorf("interlock %d: %w", id, err)
	}
	_ = json.Unmarshal(state, &v.State)
	if v.State.Status == "" {
		v.State.Status = StatusHealthy
	}
	if v.State.Conditions == nil {
		v.State.Conditions = []CondState{}
	}
	v.ID, v.OrgID, v.Enabled, v.UpdatedAt = id, org, enabled, updated
	return &v, nil
}

func (e *Engine) queryInterlocks(ctx context.Context, where string, args ...interface{}) ([]InterlockView, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT `+interlockCols+` FROM interlocks i
		LEFT JOIN interlock_state s ON s.interlock_id = i.id WHERE `+where+` ORDER BY i.name`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []InterlockView{}
	for rows.Next() {
		v, err := scanInterlock(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}

// ListInterlocks lists the organization's interlocks with their state.
func (e *Engine) ListInterlocks(ctx context.Context, org int) ([]InterlockView, error) {
	return e.queryInterlocks(ctx, `i.org_id = $1`, org)
}

// GetInterlock is one interlock of the organization.
func (e *Engine) GetInterlock(ctx context.Context, org, id int) (*InterlockView, error) {
	list, err := e.queryInterlocks(ctx, `i.org_id = $1 AND i.id = $2`, org, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

// SaveInterlock creates (ID 0) or replaces an interlock, already checked.
func (e *Engine) SaveInterlock(ctx context.Context, in *Interlock, by *int) (int, error) {
	def, err := json.Marshal(in)
	if err != nil {
		return 0, err
	}
	if in.ID == 0 {
		err = e.DB.QueryRowContext(ctx, `INSERT INTO interlocks (org_id, name, target_tag_id, definition, enabled, created_by)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, in.OrgID, in.Name, in.TargetTagID, def, in.Enabled, by).Scan(&in.ID)
		return in.ID, err
	}
	res, err := e.DB.ExecContext(ctx, `UPDATE interlocks SET name = $3, target_tag_id = $4, definition = $5, enabled = $6, updated_at = NOW()
		WHERE id = $1 AND org_id = $2`, in.ID, in.OrgID, in.Name, in.TargetTagID, def, in.Enabled)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	e.Kick()
	return in.ID, nil
}

// DeleteInterlock deletes an interlock; the alarms it holds open are
// cleared by the caller (answered).
func (e *Engine) DeleteInterlock(ctx context.Context, org, id int) ([]int, error) {
	v, err := e.GetInterlock(ctx, org, id)
	if err != nil {
		return nil, err
	}
	if _, err = e.DB.ExecContext(ctx, `DELETE FROM interlocks WHERE id = $1 AND org_id = $2`, id, org); err != nil {
		return nil, err
	}
	var alarms []int
	for _, a := range []int{v.State.TripAlarmID, v.State.BypassAlarmID} {
		if a > 0 {
			alarms = append(alarms, a)
		}
	}
	return alarms, nil
}

// lockState reads an interlock with its state, holding the state's row.
func lockState(ctx context.Context, tx *sql.Tx, org, id int) (*InterlockView, error) {
	if _, err := tx.ExecContext(ctx, `INSERT INTO interlock_state (interlock_id, org_id) SELECT id, org_id FROM interlocks
		WHERE id = $1 AND org_id = $2 ON CONFLICT (interlock_id) DO NOTHING`, id, org); err != nil {
		return nil, err
	}
	v, err := scanInterlock(tx.QueryRowContext(ctx, `SELECT `+interlockCols+` FROM interlocks i
		JOIN interlock_state s ON s.interlock_id = i.id WHERE i.id = $1 AND i.org_id = $2 FOR UPDATE OF s`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return v, err
}

func saveState(ctx context.Context, q querier, id int, st *InterlockState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `UPDATE interlock_state SET status = $2, state = $3, updated_at = NOW() WHERE interlock_id = $1`,
		id, st.Status, b)
	return err
}

// InterlockEvent is a line of an interlock's log.
type InterlockEvent struct {
	ID     int64                  `json:"id"`
	Kind   string                 `json:"kind"`
	Detail map[string]interface{} `json:"detail"`
	UserID *int                   `json:"user_id"`
	Source string                 `json:"source"`
	At     time.Time              `json:"at"`
}

func addInterlockEvent(ctx context.Context, q querier, org, id int, kind string, detail map[string]interface{}, by *int, source string) {
	if detail == nil {
		detail = map[string]interface{}{}
	}
	b, _ := json.Marshal(detail)
	_, _ = q.ExecContext(ctx, `INSERT INTO interlock_events (interlock_id, org_id, kind, detail, user_id, source)
		VALUES ($1, $2, $3, $4, $5, $6)`, id, org, kind, b, by, source)
}

// InterlockEvents is the latest of an interlock's log.
func (e *Engine) InterlockEvents(ctx context.Context, org, id, limit int) ([]InterlockEvent, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT id, kind, detail, user_id, source, at FROM interlock_events
		WHERE interlock_id = $1 AND org_id = $2 ORDER BY id DESC LIMIT $3`, id, org, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []InterlockEvent{}
	for rows.Next() {
		var ev InterlockEvent
		var detail []byte
		var uid sql.NullInt64
		if err := rows.Scan(&ev.ID, &ev.Kind, &detail, &uid, &ev.Source, &ev.At); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(detail, &ev.Detail)
		if uid.Valid {
			u := int(uid.Int64)
			ev.UserID = &u
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// ---- sequences ----------------------------------------------------------------

// SequenceView is a sequence with its active and latest runs.
type SequenceView struct {
	Sequence
	ActiveRuns []RunSummary `json:"active_runs"`
	LastRun    *RunSummary  `json:"last_run"`
}

// RunSummary is a run in a list.
type RunSummary struct {
	ID         int64      `json:"id"`
	SequenceID int        `json:"sequence_id"`
	Sequence   string     `json:"sequence"`
	Status     string     `json:"status"`
	Step       int        `json:"step"`
	StepName   string     `json:"step_name"`
	Steps      int        `json:"steps"`
	Phase      string     `json:"phase"`
	HeldReason string     `json:"held_reason,omitempty"`
	EndReason  string     `json:"end_reason,omitempty"`
	Source     string     `json:"source"`
	StartedAt  time.Time  `json:"started_at"`
	EndedAt    *time.Time `json:"ended_at"`
}

func summary(r *Run) RunSummary {
	s := RunSummary{ID: r.ID, SequenceID: r.SequenceID, Sequence: r.Def.Name, Status: r.Status, Step: r.Step, Steps: len(r.Def.Steps),
		Phase: r.Phase, HeldReason: r.HeldReason, EndReason: r.EndReason, Source: r.Source, StartedAt: r.StartedAt, EndedAt: r.EndedAt}
	if r.Step >= 0 && r.Step < len(r.Def.Steps) {
		s.StepName = r.Def.Steps[r.Step].Name
	}
	return s
}

func scanSequence(sc interface{ Scan(...interface{}) error }) (*Sequence, error) {
	var s Sequence
	var def []byte
	var id, org int
	var enabled bool
	var updated time.Time
	if err := sc.Scan(&id, &org, &def, &enabled, &updated); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(def, &s); err != nil {
		return nil, fmt.Errorf("sequence %d: %w", id, err)
	}
	s.ID, s.OrgID, s.Enabled, s.UpdatedAt = id, org, enabled, updated
	return &s, nil
}

// ListSequences lists the organization's sequences with their runs under way
// and their latest run.
func (e *Engine) ListSequences(ctx context.Context, org int) ([]SequenceView, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT id, org_id, definition, enabled, updated_at FROM sequences WHERE org_id = $1 ORDER BY name`, org)
	if err != nil {
		return nil, err
	}
	out := []SequenceView{}
	idx := map[int]int{}
	for rows.Next() {
		s, serr := scanSequence(rows)
		if serr != nil {
			_ = rows.Close()
			return nil, serr
		}
		idx[s.ID] = len(out)
		out = append(out, SequenceView{Sequence: *s, ActiveRuns: []RunSummary{}})
	}
	_ = rows.Close()
	runs, err := e.queryRuns(ctx, `org_id = $1 AND (status IN ('running','held') OR id IN
		(SELECT MAX(id) FROM sequence_runs WHERE org_id = $1 GROUP BY sequence_id))`, 0, org)
	if err != nil {
		return nil, err
	}
	for i := range runs {
		r := &runs[i]
		j, ok := idx[r.SequenceID]
		if !ok {
			continue
		}
		s := summary(r)
		if !Final(r.Status) {
			out[j].ActiveRuns = append(out[j].ActiveRuns, s)
		}
		if out[j].LastRun == nil || out[j].LastRun.ID < r.ID {
			out[j].LastRun = &s
		}
	}
	return out, nil
}

// GetSequence is one sequence of the organization.
func (e *Engine) GetSequence(ctx context.Context, org, id int) (*Sequence, error) {
	s, err := scanSequence(e.DB.QueryRowContext(ctx, `SELECT id, org_id, definition, enabled, updated_at FROM sequences
		WHERE id = $1 AND org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return s, err
}

// SaveSequence creates (ID 0) or replaces a sequence, already checked. A run
// under way keeps the definition it started with.
func (e *Engine) SaveSequence(ctx context.Context, s *Sequence, by *int) (int, error) {
	def, err := json.Marshal(s)
	if err != nil {
		return 0, err
	}
	if s.ID == 0 {
		err = e.DB.QueryRowContext(ctx, `INSERT INTO sequences (org_id, name, definition, enabled, created_by)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`, s.OrgID, s.Name, def, s.Enabled, by).Scan(&s.ID)
		return s.ID, err
	}
	res, err := e.DB.ExecContext(ctx, `UPDATE sequences SET name = $3, definition = $4, enabled = $5, updated_at = NOW()
		WHERE id = $1 AND org_id = $2`, s.ID, s.OrgID, s.Name, def, s.Enabled)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	return s.ID, nil
}

// DeleteSequence deletes a sequence and its runs; refused while a run is
// under way.
func (e *Engine) DeleteSequence(ctx context.Context, org, id int) error {
	res, err := e.DB.ExecContext(ctx, `DELETE FROM sequences WHERE id = $1 AND org_id = $2
		AND NOT EXISTS (SELECT 1 FROM sequence_runs WHERE sequence_id = $1 AND status IN ('running','held'))`, id, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, gerr := e.GetSequence(ctx, org, id); gerr != nil {
			return gerr
		}
		return ErrBusy
	}
	return nil
}

// ---- runs ---------------------------------------------------------------------

func (e *Engine) queryRuns(ctx context.Context, where string, limit int, args ...interface{}) ([]Run, error) {
	q := `SELECT id, owner, state FROM sequence_runs WHERE ` + where + ` ORDER BY id DESC`
	if limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", limit)
	}
	rows, err := e.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Run{}
	for rows.Next() {
		var r Run
		var id int64
		var owner string
		var state []byte
		if err := rows.Scan(&id, &owner, &state); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(state, &r); err != nil {
			return nil, fmt.Errorf("run %d: %w", id, err)
		}
		r.ID, r.Owner = id, owner
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListRuns lists the organization's runs, newest first; sequence 0 for all.
func (e *Engine) ListRuns(ctx context.Context, org, sequence, limit int) ([]RunSummary, error) {
	where, args := `org_id = $1`, []interface{}{org}
	if sequence > 0 {
		where, args = where+` AND sequence_id = $2`, append(args, sequence)
	}
	runs, err := e.queryRuns(ctx, where, limit, args...)
	if err != nil {
		return nil, err
	}
	out := make([]RunSummary, len(runs))
	for i := range runs {
		out[i] = summary(&runs[i])
	}
	return out, nil
}

// GetRun is one run of the organization, with its steps.
func (e *Engine) GetRun(ctx context.Context, org int, id int64) (*Run, error) {
	runs, err := e.queryRuns(ctx, `org_id = $1 AND id = $2`, 1, org, id)
	if err != nil {
		return nil, err
	}
	if len(runs) == 0 {
		return nil, ErrNotFound
	}
	return &runs[0], nil
}

func insertRun(ctx context.Context, tx *sql.Tx, r *Run) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return tx.QueryRowContext(ctx, `INSERT INTO sequence_runs (sequence_id, org_id, status, owner, state, started_at)
		VALUES ($1, $2, $3, '', $4, $5) RETURNING id`, r.SequenceID, r.OrgID, r.Status, b, r.StartedAt).Scan(&r.ID)
}

func saveRun(ctx context.Context, q querier, r *Run) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `UPDATE sequence_runs SET status = $2, owner = $3, state = $4, ended_at = $5, updated_at = NOW()
		WHERE id = $1`, r.ID, r.Status, r.Owner, b, r.EndedAt)
	return err
}

// lockRun reads a run holding its row; skip: give up if another holds it.
func lockRun(ctx context.Context, tx *sql.Tx, org int, id int64, skip bool) (*Run, error) {
	q := `SELECT owner, state FROM sequence_runs WHERE id = $1 AND org_id = $2 FOR UPDATE`
	if skip {
		q += ` SKIP LOCKED`
	}
	var owner string
	var state []byte
	if err := tx.QueryRowContext(ctx, q, id, org).Scan(&owner, &state); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var r Run
	if err := json.Unmarshal(state, &r); err != nil {
		return nil, err
	}
	r.ID, r.Owner = id, owner
	return &r, nil
}

func addRunEvents(ctx context.Context, q querier, r *Run, events []RunEvent, by *int) error {
	for _, ev := range events {
		if _, err := q.ExecContext(ctx, `INSERT INTO sequence_run_events (run_id, org_id, kind, step, detail, user_id)
			VALUES ($1, $2, $3, $4, $5, $6)`, r.ID, r.OrgID, ev.Kind, ev.Step, ev.Detail, by); err != nil {
			return err
		}
	}
	return nil
}

// RunLogEntry is a line of a run's log.
type RunLogEntry struct {
	ID     int64     `json:"id"`
	Kind   string    `json:"kind"`
	Step   int       `json:"step"`
	Detail string    `json:"detail"`
	UserID *int      `json:"user_id"`
	At     time.Time `json:"at"`
}

// RunLog is a run's log, oldest first.
func (e *Engine) RunLog(ctx context.Context, org int, id int64) ([]RunLogEntry, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT id, kind, step, detail, user_id, at FROM sequence_run_events
		WHERE run_id = $1 AND org_id = $2 ORDER BY id LIMIT 2000`, id, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []RunLogEntry{}
	for rows.Next() {
		var ev RunLogEntry
		var uid sql.NullInt64
		if err := rows.Scan(&ev.ID, &ev.Kind, &ev.Step, &ev.Detail, &uid, &ev.At); err != nil {
			return nil, err
		}
		if uid.Valid {
			u := int(uid.Int64)
			ev.UserID = &u
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
