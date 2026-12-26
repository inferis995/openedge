package mes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// Correcting a stop: its times, one stop that was two, one that never was.
// Every change stays in downtime_changes with the stop before and after.

// What was done to a stop.
const (
	StopJustified = "justify"
	StopCorrected = "correct"
	StopSplit     = "split"
	StopVoided    = "void"
)

// DowntimeEdit corrects a stop's times; nil leaves one as it is.
type DowntimeEdit struct {
	StartAt *time.Time `json:"start_at"`
	EndAt   *time.Time `json:"end_at"`
	Reason  string     `json:"reason"`
}

// DowntimeChange is one change of a stop.
type DowntimeChange struct {
	ID        int64          `json:"id"`
	EventID   int64          `json:"event_id"`
	AssetID   int            `json:"asset_id"`
	AssetName string         `json:"asset_name"`
	Action    string         `json:"action"`
	Before    *DowntimeEvent `json:"before"`
	After     *DowntimeEvent `json:"after,omitempty"`
	Reason    string         `json:"reason,omitempty"`
	User      string         `json:"by_user"`
	At        time.Time      `json:"at"`
}

func changeReason(s string, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" && required {
		return "", codedInvalid("reason_required", "say why")
	}
	if len(s) > 1000 {
		return "", invalid("reason: at most 1000 characters")
	}
	return s, nil
}

// changeStop runs a change on a stop with its machine held (nobody records
// another stop meanwhile), and writes it down. change answers the action's
// reason to keep and the ids whose losses change.
func (s *Store) changeStop(ctx context.Context, org int, id int64, action, reason, by string,
	change func(tx *sql.Tx, was *DowntimeEvent) (touched []int64, err error)) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var asset int
	err = tx.QueryRowContext(ctx, `SELECT asset_id FROM downtime_events WHERE id = $1 AND org_id = $2`, id, org).Scan(&asset)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err = lockMachine(ctx, tx, asset); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `SELECT 1 FROM downtime_events WHERE id = $1 FOR UPDATE`, id); err != nil {
		return err
	}
	was, err := s.stopIn(ctx, tx, org, id)
	if err != nil {
		return err
	}
	touched, err := change(tx, was)
	if err != nil {
		return err
	}
	var after interface{}
	if is, ierr := s.stopIn(ctx, tx, org, id); ierr == nil {
		after = asJSON(is)
	} else if !errors.Is(ierr, ErrNotFound) {
		return ierr
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO downtime_changes (org_id, event_id, asset_id, action, before, after, reason, by_user, at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, org, id, asset, action, asJSON(was), after, reason, by, s.now()); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if len(touched) > 0 {
		if err := s.populateLosses(ctx, s.now(), touched); err != nil {
			log.Printf("[MES] losses of stop %d: %v", id, err)
		}
	}
	return nil
}

func asJSON(e *DowntimeEvent) string {
	b, _ := json.Marshal(e)
	return string(b)
}

func (s *Store) stopIn(ctx context.Context, q querier, org int, id int64) (*DowntimeEvent, error) {
	e, err := scanDowntime(q.QueryRowContext(ctx, `SELECT `+downtimeCols+downtimeFrom+` WHERE e.id = $1 AND e.org_id = $2`, id, org), s.now())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return e, err
}

// stopSpanFree refuses a stop over another of the same machine: the minutes
// would count twice. A nil end is a stop still open.
func stopSpanFree(ctx context.Context, tx *sql.Tx, asset int, except int64, start time.Time, end *time.Time) error {
	var from time.Time
	var to sql.NullTime
	err := tx.QueryRowContext(ctx, `SELECT start_at, end_at FROM downtime_events WHERE asset_id = $1 AND id <> $2
		AND start_at < COALESCE($4::timestamptz, 'infinity') AND COALESCE(end_at, 'infinity') > $3 ORDER BY start_at LIMIT 1`,
		asset, except, start, end).Scan(&from, &to)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	other := from.UTC().Format(time.RFC3339) + " – "
	if to.Valid {
		other += to.Time.UTC().Format(time.RFC3339)
	} else {
		other += "now"
	}
	return &ConflictError{Msg: "the machine has another stop then: " + other}
}

func (s *Store) checkSpan(start time.Time, end *time.Time) error {
	limit := s.now().Add(time.Minute)
	if start.After(limit) || (end != nil && end.After(limit)) {
		return invalid("a stop cannot be in the future")
	}
	if end != nil && !end.After(start) {
		return invalid("end must be after start")
	}
	return nil
}

// EditDowntime corrects a stop's times. The end of a stop still open is the
// machine's to say.
func (s *Store) EditDowntime(ctx context.Context, org int, id int64, in *DowntimeEdit, by string) (*DowntimeEvent, error) {
	reason, err := changeReason(in.Reason, true)
	if err != nil {
		return nil, err
	}
	if in.StartAt == nil && in.EndAt == nil {
		return nil, invalid("give start_at and/or end_at")
	}
	err = s.changeStop(ctx, org, id, StopCorrected, reason, by, func(tx *sql.Tx, was *DowntimeEvent) ([]int64, error) {
		start, end := was.StartAt, was.EndAt
		if in.StartAt != nil {
			start = *in.StartAt
		}
		if in.EndAt != nil {
			if was.EndAt == nil {
				return nil, invalid("the stop is still open: only its start can be corrected")
			}
			end = in.EndAt
		}
		if serr := s.checkSpan(start, end); serr != nil {
			return nil, serr
		}
		if serr := stopSpanFree(ctx, tx, was.AssetID, id, start, end); serr != nil {
			return nil, serr
		}
		shift, planned := s.shiftAt(ctx, org, start)
		_, uerr := tx.ExecContext(ctx, `UPDATE downtime_events SET start_at = $2, end_at = $3, shift_id = $4, planned_time = $5 WHERE id = $1`,
			id, start, end, nullInt(&shift), planned)
		return []int64{id}, uerr
	})
	if err != nil {
		return nil, err
	}
	return s.GetDowntime(ctx, org, id)
}

// SplitDowntime makes two stops of one, at a time inside it: the first keeps
// its reason, the second waits for its own. It answers both.
func (s *Store) SplitDowntime(ctx context.Context, org int, id int64, at time.Time, reason, by string) (first, second *DowntimeEvent, err error) {
	if reason, err = changeReason(reason, false); err != nil {
		return nil, nil, err
	}
	var other int64
	err = s.changeStop(ctx, org, id, StopSplit, reason, by, func(tx *sql.Tx, was *DowntimeEvent) ([]int64, error) {
		end := s.now()
		if was.EndAt != nil {
			end = *was.EndAt
		}
		if !at.After(was.StartAt) || !at.Before(end) {
			return nil, invalid("at must be inside the stop")
		}
		if _, uerr := tx.ExecContext(ctx, `UPDATE downtime_events SET end_at = $2 WHERE id = $1`, id, at); uerr != nil {
			return nil, uerr
		}
		shift, planned := s.shiftAt(ctx, org, at)
		ierr := tx.QueryRowContext(ctx, `INSERT INTO downtime_events (org_id, asset_id, order_id, operation_id, shift_id, start_at, end_at, state, source, planned_time, custom)
			SELECT org_id, asset_id, order_id, operation_id, $2, $3, $4, state, source, $5, custom FROM downtime_events WHERE id = $1 RETURNING id`,
			id, nullInt(&shift), at, was.EndAt, planned).Scan(&other)
		return []int64{id, other}, ierr
	})
	if err != nil {
		return nil, nil, err
	}
	if first, err = s.GetDowntime(ctx, org, id); err != nil {
		return nil, nil, err
	}
	second, err = s.GetDowntime(ctx, org, other)
	return first, second, err
}

// VoidDowntime takes away a stop that never was. Its copy stays in the
// changes.
func (s *Store) VoidDowntime(ctx context.Context, org int, id int64, reason, by string) error {
	reason, err := changeReason(reason, true)
	if err != nil {
		return err
	}
	return s.changeStop(ctx, org, id, StopVoided, reason, by, func(tx *sql.Tx, was *DowntimeEvent) ([]int64, error) {
		if was.EndAt == nil {
			return nil, invalid("the stop is still open: it ends when the machine runs again")
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM downtime_events WHERE id = $1`, id)
		return []int64{id}, err
	})
}

// ChangeFilter narrows the changes: of one stop, of a machine, of a period.
type ChangeFilter struct {
	EventID  int64
	AssetID  int
	From, To time.Time
	Limit    int
	Plant    *plantscope.Scope
}

// DowntimeChanges lists the changes made to the stops, newest first.
func (s *Store) DowntimeChanges(ctx context.Context, org int, f *ChangeFilter) ([]DowntimeChange, error) {
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	//nolint:gosec // G202: the area filter is made of numbers
	rows, err := s.DB.QueryContext(ctx, `SELECT c.id, c.event_id, c.asset_id, a.name, c.action, c.before, c.after, c.reason, c.by_user, c.at
		FROM downtime_changes c JOIN assets a ON a.id = c.asset_id
		WHERE c.org_id = $1 AND ($2::bigint = 0 OR c.event_id = $2) AND ($3 = 0 OR c.asset_id = $3)
		AND ($4::timestamptz IS NULL OR c.at >= $4) AND ($5::timestamptz IS NULL OR c.at < $5)
		AND `+f.Plant.Areas("a.area_id")+` ORDER BY c.at DESC, c.id DESC LIMIT $6`, org, f.EventID, f.AssetID, nullTime(f.From), nullTime(f.To), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []DowntimeChange{}
	for rows.Next() {
		var c DowntimeChange
		var before, after []byte
		if err = rows.Scan(&c.ID, &c.EventID, &c.AssetID, &c.AssetName, &c.Action, &before, &after, &c.Reason, &c.User, &c.At); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(before, &c.Before); err != nil {
			return nil, err
		}
		if len(after) > 0 {
			if err = json.Unmarshal(after, &c.After); err != nil {
				return nil, err
			}
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func nullTime(t time.Time) interface{} {
	if t.IsZero() {
		return nil
	}
	return t
}

// MicroStops are a machine's stops shorter than its minimum, in a period:
// a loss of speed, not downtime.
type MicroStops struct {
	AssetID   int     `json:"asset_id"`
	AssetName string  `json:"asset_name"`
	Stops     int     `json:"stops"`
	Seconds   float64 `json:"seconds"`
}

// RecordMicroStop adds a stop too short to be one to its machine's hour. With
// two core-api watching the machine each sees it: the second one, within a
// second of the first, is the same.
func (s *Store) RecordMicroStop(ctx context.Context, org, asset int, start, end time.Time) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO downtime_micro_stops AS m (org_id, asset_id, hour, stops, seconds, last_start)
		VALUES ($1, $2, date_trunc('hour', $3::timestamptz), 1, $4, $3)
		ON CONFLICT (asset_id, hour) DO UPDATE SET stops = m.stops + 1, seconds = m.seconds + EXCLUDED.seconds, last_start = EXCLUDED.last_start
		WHERE EXCLUDED.last_start > m.last_start + INTERVAL '1 second'`, org, asset, start, end.Sub(start).Seconds())
	return err
}

// ListMicroStops adds up the micro-stops of a period by machine, most first.
func (s *Store) ListMicroStops(ctx context.Context, org, asset int, from, to time.Time, plant *plantscope.Scope) ([]MicroStops, error) {
	//nolint:gosec // G202: the area filter is made of numbers
	rows, err := s.DB.QueryContext(ctx, `SELECT m.asset_id, a.name, SUM(m.stops), SUM(m.seconds) FROM downtime_micro_stops m JOIN assets a ON a.id = m.asset_id
		WHERE m.org_id = $1 AND ($2 = 0 OR m.asset_id = $2) AND m.hour >= date_trunc('hour', $3::timestamptz) AND m.hour < $4
		AND `+plant.Areas("a.area_id")+` GROUP BY m.asset_id, a.name ORDER BY 3 DESC, a.name`, org, asset, from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []MicroStops{}
	for rows.Next() {
		var m MicroStops
		if err = rows.Scan(&m.AssetID, &m.AssetName, &m.Stops, &m.Seconds); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
