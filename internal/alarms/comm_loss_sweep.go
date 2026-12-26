package alarms

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
)

// CommLossSweep opens and closes comm_loss events from what the platform has
// received. The drivers judge the same rules in memory, but a driver restart
// wipes their silence clock: a tag quiet for 12 days would never alarm if the
// driver rebooted yesterday. So the sweep judges again, from the last good
// value core-api heard and the last one in the history:
//
//   - silence and no open comm_loss event → open one (idempotent);
//   - data again and an open comm_loss event → close it.
//
// Both writers use the same open-row guard, so driver and sweep converge
// instead of duplicating.
type CommLossSweep struct {
	DB *sql.DB
	// Heard is when a tag's last good value reached the platform, when known.
	Heard func(tagID int) (time.Time, bool)
	// Listening is since when values can arrive at all, zero while they
	// cannot: with the broker away, or on the standby of a pair, every tag is
	// silent, and none of them has lost its device.
	Listening func() time.Time
	// Cleared is told the events the sweep closed, as a driver would tell its.
	Cleared func(ev ClearedEvent)
}

// ClearedEvent is an alarm event the sweep closed.
type ClearedEvent struct {
	ID, TagID, DefinitionID, OrgID int
	Severity, Message, TagAlias    string
	At                             time.Time
}

// Shorter silences are the drivers' to judge: the sweep runs every few
// minutes.
const sweepLeast = 90 * time.Second

// Start sweeps every interval until ctx ends.
func (s *CommLossSweep) Start(ctx context.Context, interval time.Duration) {
	bg.Loop(ctx, "comm loss sweep", func(ctx context.Context) {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			if err := s.sweep(ctx, time.Now().UTC()); err != nil {
				log.Printf("[ALARMS] comm_loss sweep: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	})
}

type commLossRule struct {
	tagID, defID int
	sev, msg     string
	delay        time.Duration
	enabled      bool // the rule, and the tag and the gateway it listens to
	open         bool
	created      sql.NullTime
}

func (s *CommLossSweep) rules(ctx context.Context) ([]commLossRule, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT d.tag_id, d.id, d.severity, COALESCE(d.message, ''), COALESCE(d.delay_seconds, 0), COALESCE(d.enabled, true) AND t.enabled AND g.enabled, t.created_at,
		       EXISTS (SELECT 1 FROM alarm_events e WHERE e.tag_id = d.tag_id AND e.definition_id = d.id
		               AND e.status IN ('ACTIVE','ACKNOWLEDGED') AND e.clear_time IS NULL)
		FROM alarm_definitions d JOIN tags t ON t.id = d.tag_id JOIN gateways g ON g.id = t.gateway_id
		WHERE d.alarm_type = 'comm_loss' AND d.delay_seconds > 0`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []commLossRule
	for rows.Next() {
		var r commLossRule
		var delay int
		if err := rows.Scan(&r.tagID, &r.defID, &r.sev, &r.msg, &delay, &r.enabled, &r.created, &r.open); err != nil {
			return nil, err
		}
		r.delay = time.Duration(delay) * time.Second
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *CommLossSweep) sweep(ctx context.Context, now time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	since := s.Listening()
	if since.IsZero() {
		return nil
	}
	rules, err := s.rules(ctx)
	if err != nil {
		return err
	}
	failed := 0
	for i := range rules {
		if e := s.judge(ctx, &rules[i], since, now); e != nil {
			if failed++; err == nil {
				err = e
			}
		}
		if ctx.Err() != nil {
			break
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d rules not judged: %w", failed, err)
	}
	return nil
}

func (s *CommLossSweep) judge(ctx context.Context, r *commLossRule, since, now time.Time) error {
	if !r.enabled && !r.open {
		return nil
	}
	last, known, err := s.lastGood(ctx, r, now)
	if err != nil || !known {
		return err
	}
	silence := now.Sub(last)
	if silence < r.delay {
		if r.open {
			return s.close(ctx, r, now)
		}
		return nil
	}
	if r.enabled && !r.open && silence >= sweepLeast && listened(since, now, r.delay) {
		return s.open(ctx, r, now)
	}
	return nil
}

// listened reports whether the tag could have been heard for the whole delay
// of its rule. Its silence from before is not known: a value that came
// meanwhile may not have been stored, being the same or because the tag's
// history is off.
func listened(since, now time.Time, delay time.Duration) bool {
	return now.Sub(since) >= max(delay, sweepLeast)
}

// lastGood is when the tag's last good value came. The history alone cannot
// tell: a value that does not change is not stored again until its longest
// interval, a tag may not be stored at all, and neither is silence. One never
// heard from counts from the tag's creation, so a device mute since
// installation still alarms.
func (s *CommLossSweep) lastGood(ctx context.Context, r *commLossRule, now time.Time) (time.Time, bool, error) {
	heard, ok := s.Heard(r.tagID)
	if ok && now.Sub(heard) < r.delay {
		return heard, true, nil
	}
	// What was held through an interruption ('held') is not a reading, nor is
	// what a person put in the device's place ('manual').
	var stored sql.NullTime
	if err := s.DB.QueryRowContext(ctx, `
		SELECT MAX(time) FROM tag_history
		WHERE tag_id = $1 AND value IS NOT NULL AND COALESCE(quality, 0) = 0 AND COALESCE(source, '') NOT IN ('held', 'manual')`,
		r.tagID).Scan(&stored); err != nil {
		return time.Time{}, false, err
	}
	switch {
	case stored.Valid && (!ok || stored.Time.After(heard)):
		return stored.Time, true, nil
	case ok:
		return heard, true, nil
	}
	return r.created.Time, r.created.Valid, nil
}

func (s *CommLossSweep) open(ctx context.Context, r *commLossRule, now time.Time) error {
	msg := r.msg
	if msg == "" {
		msg = "Nessun dato ricevuto nel tempo previsto"
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO alarm_events (tag_id, definition_id, status, alarm_type, severity, message, value_at_trigger, trigger_time)
		SELECT $1, $2, 'ACTIVE', 'comm_loss', $3, $4, NULL, $5
		WHERE NOT EXISTS (
			SELECT 1 FROM alarm_events
			WHERE tag_id = $1 AND definition_id = $2 AND status IN ('ACTIVE','ACKNOWLEDGED') AND clear_time IS NULL
		)`, r.tagID, r.defID, r.sev, msg, now)
	var pe *pq.Error
	if errors.As(err, &pe) && pe.Code == "23505" { // the driver opened it meanwhile
		return nil
	}
	return err
}

func (s *CommLossSweep) close(ctx context.Context, r *commLossRule, now time.Time) error {
	rows, err := s.DB.QueryContext(ctx, `
		WITH closed AS (
			UPDATE alarm_events SET status = 'CLEARED', clear_time = $3
			WHERE tag_id = $1 AND definition_id = $2 AND status IN ('ACTIVE','ACKNOWLEDGED') AND clear_time IS NULL
			RETURNING id, tag_id)
		SELECT c.id, s.org_id, COALESCE(NULLIF(t.alias, ''), t.code, '')
		FROM closed c JOIN tags t ON t.id = c.tag_id JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id`, r.tagID, r.defID, now)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var done []ClearedEvent
	for rows.Next() {
		ev := ClearedEvent{TagID: r.tagID, DefinitionID: r.defID, Severity: r.sev, Message: r.msg, At: now}
		if err := rows.Scan(&ev.ID, &ev.OrgID, &ev.TagAlias); err != nil {
			return err
		}
		done = append(done, ev)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, ev := range done {
		s.Cleared(ev)
	}
	return nil
}
