package batch

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Deviation is something that went other than the recipe says: a value
// recorded out of its limits, a phase over its time, values the unit did
// not take, a material beyond its tolerance, or one an operator reports.
// It stays open until someone closes it with its resolution; a batch record
// with an open deviation cannot be released.
type Deviation struct {
	ID          int64      `json:"id"`
	BatchID     int64      `json:"batch_id"`
	PhaseKey    string     `json:"phase_key,omitempty"`
	Kind        string     `json:"kind"`
	Severity    string     `json:"severity"`
	Description string     `json:"description"`
	Status      string     `json:"status"`
	OpenedBy    string     `json:"opened_by"`
	OpenedAt    time.Time  `json:"opened_at"`
	ClosedBy    string     `json:"closed_by,omitempty"`
	ClosedAt    *time.Time `json:"closed_at,omitempty"`
	Resolution  string     `json:"resolution,omitempty"`
}

// Deviations lists a batch's deviations, the open ones first.
func (s *Store) Deviations(ctx context.Context, org int, batch int64) ([]Deviation, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, batch_id, phase_key, kind, severity, description, status, opened_by, opened_at,
			closed_by, closed_at, resolution
		FROM batch_deviations WHERE batch_id = $1 AND org_id = $2 ORDER BY (status = 'open') DESC, opened_at, id`, batch, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Deviation{}
	for rows.Next() {
		var d Deviation
		var closed sql.NullTime
		if err := rows.Scan(&d.ID, &d.BatchID, &d.PhaseKey, &d.Kind, &d.Severity, &d.Description, &d.Status, &d.OpenedBy, &d.OpenedAt,
			&d.ClosedBy, &closed, &d.Resolution); err != nil {
			return nil, err
		}
		if closed.Valid {
			t := closed.Time
			d.ClosedAt = &t
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeviationInput is a deviation an operator reports.
type DeviationInput struct {
	Phase       string `json:"phase"`
	Severity    string `json:"severity"`
	Description string `json:"description"`
}

// AddDeviation records a deviation an operator reports.
func (s *Store) AddDeviation(ctx context.Context, org int, id int64, in *DeviationInput, by Actor) (*Deviation, error) {
	desc, err := trimmed(in.Description, maxText, "description")
	if err != nil {
		return nil, err
	}
	if desc == "" {
		return nil, invalid("describe the deviation")
	}
	sev := in.Severity
	if sev == "" {
		sev = "minor"
	}
	if sev != "minor" && sev != "major" && sev != "critical" {
		return nil, invalid("severity: minor, major or critical")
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
	if in.Phase != "" {
		var n int
		_ = tx.QueryRowContext(ctx, `SELECT count(*) FROM batch_phases WHERE batch_id = $1 AND key = $2`, id, in.Phase).Scan(&n)
		if n == 0 {
			return nil, invalid("%q is not a phase of the batch", in.Phase)
		}
	}
	if err = s.deviate(ctx, tx, org, id, in.Phase, "manual", sev, desc, by, s.now()); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	list, err := s.Deviations(ctx, org, id)
	if err != nil {
		return nil, err
	}
	var last *Deviation
	for i := range list {
		if last == nil || list[i].ID > last.ID {
			last = &list[i]
		}
	}
	if last == nil {
		return nil, ErrNotFound
	}
	if nb, gerr := s.GetBatch(ctx, org, id); gerr == nil {
		s.changed(org, nb, EvDeviation, nil, "")
	}
	return last, nil
}

// CloseDeviation closes a deviation with its resolution.
func (s *Store) CloseDeviation(ctx context.Context, org int, id, dev int64, resolution string, by Actor) (*Deviation, error) {
	resolution, err := trimmed(resolution, maxText, "resolution")
	if err != nil {
		return nil, err
	}
	if resolution == "" {
		return nil, invalid("say how the deviation was resolved")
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
	var phase, status string
	err = tx.QueryRowContext(ctx, `SELECT phase_key, status FROM batch_deviations WHERE id = $1 AND batch_id = $2 AND org_id = $3`, dev, id, org).
		Scan(&phase, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if status != "open" {
		return nil, conflict("deviation_closed", "the deviation is already closed")
	}
	now := s.now()
	if _, err = tx.ExecContext(ctx, `UPDATE batch_deviations SET status = 'closed', closed_by = $2, closed_at = $3, resolution = $4 WHERE id = $1`,
		dev, by.Name, now, resolution); err != nil {
		return nil, err
	}
	if _, err = record(ctx, tx, org, id, EvDevClosed, phase, by, now, map[string]interface{}{"deviation_id": dev, "resolution": resolution}); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	list, err := s.Deviations(ctx, org, id)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == dev {
			return &list[i], nil
		}
	}
	return nil, ErrNotFound
}

// ReleaseContent is what the release of a batch record signs: the record
// up to the release, by its length and its head.
type ReleaseContent struct {
	ID      int64  `json:"id"`
	Code    string `json:"code"`
	Recipe  string `json:"recipe"`
	Version int    `json:"version"`
	Status  string `json:"status"`
	Events  int    `json:"events"`
	Head    string `json:"head"`
}

// ReleaseContentOf is a batch's record as its release signs it: as it is
// now, or as it was released.
func (s *Store) ReleaseContentOf(ctx context.Context, org int, id int64) (*ReleaseContent, int, error) {
	b, err := s.batchRow(ctx, s.DB, org, id)
	if err != nil {
		return nil, 0, err
	}
	c := &ReleaseContent{ID: b.ID, Code: b.Code, Recipe: b.RecipeCode, Version: b.Version, Status: b.Status, Events: b.EBRSeq, Head: b.EBRHash}
	if b.ReleasedAt != nil {
		var seq int
		var prev string
		if err := s.DB.QueryRowContext(ctx, `SELECT seq, prev_hash FROM batch_events WHERE batch_id = $1 AND kind = 'release' ORDER BY seq DESC LIMIT 1`,
			id).Scan(&seq, &prev); err == nil {
			c.Events, c.Head = seq-1, prev
		}
	}
	author := 0
	if b.StartedByID != nil {
		author = *b.StartedByID
	}
	return c, author, nil
}

// Release closes a batch record once reviewed: the batch has ended and its
// deviations are closed. signature is the reviewer's electronic signature
// (nil: none needed).
func (s *Store) Release(ctx context.Context, org int, id int64, comment string, by Actor, signature *int64) (*Batch, error) {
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
	if !Final(b.Status) {
		return nil, conflict("batch_not_ended", "the batch is %s: its record is released once it has ended", b.Status)
	}
	if !b.isUnreleased() {
		return nil, conflict("batch_released", "the batch record is already released")
	}
	if b.OpenDeviations > 0 {
		return nil, conflict("open_deviations", "%d deviations are still open: close them first", b.OpenDeviations)
	}
	now := s.now()
	if _, err = tx.ExecContext(ctx, `UPDATE batches SET released_by = $2, released_at = $3, release_signature_id = $4, updated_at = NOW()
		WHERE id = $1`, id, by.Name, now, signature); err != nil {
		return nil, err
	}
	if _, err = record(ctx, tx, org, id, EvRelease, "", by, now, map[string]interface{}{"comment": comment, "signature_id": signature,
		"status": b.Status, "record_events": b.EBRSeq, "record_head": b.EBRHash}); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	nb, err := s.GetBatch(ctx, org, id)
	if err == nil {
		s.changed(org, nb, EvRelease, nil, "")
	}
	return nb, err
}
