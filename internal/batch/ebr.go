package batch

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

// The electronic batch record (EBR): every change of a batch — its
// creation with the recipe version and the formula, each state and each
// phase's, each value downloaded and its acknowledgement, each value an
// operator recorded, each deviation, each material and lot, each signature
// — is an event of the batch, written in the transaction of the change.
//
// The record is append-only (the database refuses UPDATE and DELETE on
// batch_events) and chained: each event carries the hash of the one before
// it and its own, sha256(prev_hash || "\n" || canonical event), the first
// one's prev_hash the genesis. The batch keeps the head (ebr_seq, ebr_hash),
// so an event removed at the end is found too. Each event is also an audit
// record ("batch.<kind>") in the organization's own hash chain
// (docs/modules/COMPLIANCE.md).

// Event kinds of the record.
const (
	EvCreated   = "created"
	EvCommand   = "command"
	EvState     = "state"
	EvPhase     = "phase"
	EvDownload  = "download"
	EvWrite     = "write"
	EvConfirm   = "confirm"
	EvParameter = "parameter"
	EvDeviation = "deviation"
	EvDevClosed = "deviation_closed"
	EvMaterial  = "material"
	EvComment   = "comment"
	EvOrder     = "order"
	EvRelease   = "release"
)

// GenesisHash is the prev_hash of a batch's first event.
const GenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

const timeLayout = "2006-01-02T15:04:05.000000Z"

// Event is one record of a batch.
type Event struct {
	ID       int64                  `json:"id"`
	Seq      int                    `json:"seq"`
	Kind     string                 `json:"kind"`
	PhaseKey string                 `json:"phase_key,omitempty"`
	By       string                 `json:"by"`
	At       time.Time              `json:"at"`
	Data     map[string]interface{} `json:"data"`
	PrevHash string                 `json:"prev_hash"`
	Hash     string                 `json:"hash"`
}

// canonicalData is data as its hash covers it: JSON with sorted keys, the
// numbers as JSON reads them back.
func canonicalData(data map[string]interface{}) ([]byte, error) {
	if data == nil {
		data = map[string]interface{}{}
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	var tree interface{}
	if err := json.Unmarshal(raw, &tree); err != nil {
		return nil, err
	}
	return json.Marshal(tree)
}

// EventHash is the hash of an event after the one whose hash is prev.
func EventHash(prev string, batch int64, seq int, kind, phase, by string, at time.Time, canonical []byte) string {
	head, _ := json.Marshal(struct {
		Batch int64  `json:"batch"`
		Seq   int    `json:"seq"`
		Kind  string `json:"kind"`
		Phase string `json:"phase"`
		By    string `json:"by"`
		At    string `json:"at"`
	}{batch, seq, kind, phase, by, at.UTC().Format(timeLayout)})
	h := sha256.New()
	h.Write([]byte(prev))
	h.Write([]byte("\n"))
	h.Write(head)
	h.Write([]byte("\n"))
	h.Write(canonical)
	return hex.EncodeToString(h.Sum(nil))
}

// record appends an event to a batch's record. The batch row must be
// locked by tx (SELECT … FOR UPDATE): the chain has one writer at a time.
func record(ctx context.Context, tx *sql.Tx, org int, batch int64, kind, phase string, by Actor, at time.Time,
	data map[string]interface{}) (*Event, error) {
	canon, err := canonicalData(data)
	if err != nil {
		return nil, err
	}
	var seq int
	var prev string
	if err = tx.QueryRowContext(ctx, `SELECT ebr_seq, ebr_hash FROM batches WHERE id = $1 AND org_id = $2`, batch, org).Scan(&seq, &prev); err != nil {
		return nil, err
	}
	if prev == "" {
		prev = GenesisHash
	}
	seq++
	at = at.UTC().Truncate(time.Microsecond)
	name := by.Name
	if name == "" {
		name = System.Name
	}
	ev := &Event{Seq: seq, Kind: kind, PhaseKey: phase, By: name, At: at, PrevHash: prev}
	ev.Hash = EventHash(prev, batch, seq, kind, phase, name, at, canon)
	if err = tx.QueryRowContext(ctx, `INSERT INTO batch_events (org_id, batch_id, seq, kind, phase_key, by_user, at, data, prev_hash, hash)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, org, batch, seq, kind, phase, name, at, canon, prev, ev.Hash).Scan(&ev.ID); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE batches SET ebr_seq = $2, ebr_hash = $3, updated_at = NOW() WHERE id = $1`, batch, seq, ev.Hash); err != nil {
		return nil, err
	}
	details := map[string]interface{}{"batch_id": batch, "seq": seq, "hash": ev.Hash}
	if phase != "" {
		details["phase"] = phase
	}
	for k, v := range data {
		if _, taken := details[k]; !taken {
			details[k] = v
		}
	}
	if err = audit(ctx, tx, org, by, "batch."+kind, details); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(canon, &ev.Data)
	return ev, nil
}

// Events lists a batch's record in order.
func (s *Store) Events(ctx context.Context, org int, batch int64) ([]Event, error) {
	if _, err := s.batchRow(ctx, s.DB, org, batch); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, seq, kind, phase_key, by_user, at, data::text, prev_hash, hash
		FROM batch_events WHERE batch_id = $1 AND org_id = $2 ORDER BY seq`, batch, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Event{}
	for rows.Next() {
		var e Event
		var raw string
		if err := rows.Scan(&e.ID, &e.Seq, &e.Kind, &e.PhaseKey, &e.By, &e.At, &raw, &e.PrevHash, &e.Hash); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(raw), &e.Data)
		out = append(out, e)
	}
	return out, rows.Err()
}

// Verification is the result of checking a batch's record.
type Verification struct {
	OK     bool   `json:"ok"`
	Events int    `json:"events"`
	Head   string `json:"head"`
	// BrokenAt is the first event whose link, sequence or hash does not
	// hold (0: none); Reason says what.
	BrokenAt int    `json:"broken_at,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// Verify recomputes a batch's chain from the stored events and checks it
// against the head the batch keeps.
func (s *Store) Verify(ctx context.Context, org int, batch int64) (*Verification, error) {
	var seq int
	var head string
	err := s.DB.QueryRowContext(ctx, `SELECT ebr_seq, ebr_hash FROM batches WHERE id = $1 AND org_id = $2`, batch, org).Scan(&seq, &head)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT seq, kind, phase_key, by_user, at, data::text, prev_hash, hash
		FROM batch_events WHERE batch_id = $1 AND org_id = $2 ORDER BY seq`, batch, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	v := &Verification{OK: true, Head: head}
	prev := GenesisHash
	want := 1
	for rows.Next() {
		var e Event
		var raw string
		if err := rows.Scan(&e.Seq, &e.Kind, &e.PhaseKey, &e.By, &e.At, &raw, &e.PrevHash, &e.Hash); err != nil {
			return nil, err
		}
		v.Events++
		if !v.OK {
			continue
		}
		var data map[string]interface{}
		_ = json.Unmarshal([]byte(raw), &data)
		canon, _ := canonicalData(data)
		switch {
		case e.Seq != want:
			v.OK, v.BrokenAt, v.Reason = false, want, "an event is missing"
		case e.PrevHash != prev:
			v.OK, v.BrokenAt, v.Reason = false, e.Seq, "the link to the previous event does not hold"
		case EventHash(prev, batch, e.Seq, e.Kind, e.PhaseKey, e.By, e.At, canon) != e.Hash:
			v.OK, v.BrokenAt, v.Reason = false, e.Seq, "the event was altered"
		}
		prev = e.Hash
		want++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if v.OK && (v.Events != seq || prev != head && seq > 0) {
		v.OK, v.BrokenAt, v.Reason = false, v.Events+1, "events at the end of the record are missing"
	}
	return v, nil
}
