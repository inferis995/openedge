package alarms

import (
	"context"
	"database/sql"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
)

// StartCommLossSweep opens and closes comm_loss events every interval. The
// drivers judge the same rules in memory, but a driver restart wipes their
// silence clock: a tag quiet for 12 days would never alarm if the driver
// rebooted yesterday. So the platform judges them too:
//
//   - silence >= delay and no open comm_loss event → open one (idempotent);
//   - data again and an open comm_loss event → close it.
//
// Both writers use the same open-row guard, so driver and sweep converge
// instead of duplicating.
//
// heard is when the last good reading of a tag came, zero when it is not
// known. The history alone cannot tell: a value that does not change is not
// stored again until its longest interval, a tag may not be stored at all,
// and neither is silence.
//
// listened says whether this process has been listening for at least that
// long: without it nothing is known of the silence of a tag, and no event is
// opened. One is closed all the same.
func StartCommLossSweep(db *sql.DB, heard func(tagID int) time.Time, listened func(time.Duration) bool, interval time.Duration, stop <-chan struct{}) {
	bg.Loop(context.Background(), "comm loss sweep", func(context.Context) {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			if err := commLossSweep(db, heard, listened); err != nil {
				log.Printf("[ALARMS] comm_loss sweep: %v", err)
			}
			select {
			case <-stop:
				return
			case <-t.C:
			}
		}
	})
}

func commLossSweep(db *sql.DB, heard func(tagID int) time.Time, listened func(time.Duration) bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	rows, err := db.QueryContext(ctx, `
		SELECT d.tag_id, d.id, d.severity, COALESCE(d.message, ''), d.delay_seconds, t.created_at
		FROM alarm_definitions d JOIN tags t ON t.id = d.tag_id
		WHERE d.alarm_type = 'comm_loss' AND COALESCE(d.enabled, true) AND d.delay_seconds > 0`)
	if err != nil {
		return err
	}
	type rule struct {
		tagID, defID int
		sev, msg     string
		delay        int
		created      sql.NullTime
	}
	var rules []rule
	for rows.Next() {
		var r rule
		if err := rows.Scan(&r.tagID, &r.defID, &r.sev, &r.msg, &r.delay, &r.created); err != nil {
			_ = rows.Close()
			return err
		}
		rules = append(rules, r)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	now := time.Now().UTC()
	for _, r := range rules {
		delay := time.Duration(r.delay) * time.Second
		since := now.Add(-delay)
		// Never heard from: silence counts from the tag's creation, so a
		// device mute since installation still alarms.
		alive := heard(r.tagID).After(since) || r.created.Time.After(since)
		if !alive {
			// What was stored, for when nobody remembers. A value held when a
			// link came back ('held') is not a reading.
			if err := db.QueryRowContext(ctx, `
				SELECT EXISTS (SELECT 1 FROM tag_history
				               WHERE tag_id = $1 AND time > $2 AND value IS NOT NULL AND COALESCE(quality, 0) = 0
				                 AND source IS DISTINCT FROM 'held')`,
				r.tagID, since).Scan(&alive); err != nil {
				return err
			}
		}
		if alive {
			// Data again: close any open comm_loss row for this definition.
			if _, err := db.ExecContext(ctx, `
				UPDATE alarm_events SET status = 'CLEARED', clear_time = NOW()
				WHERE tag_id = $1 AND definition_id = $2 AND status IN ('ACTIVE','ACKNOWLEDGED')
				  AND clear_time IS NULL`, r.tagID, r.defID); err != nil {
				return err
			}
			continue
		}
		if !listened(delay) {
			continue
		}
		msg := r.msg
		if msg == "" {
			msg = "no data received within the configured interval"
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO alarm_events (tag_id, definition_id, status, alarm_type, severity, message, value_at_trigger, trigger_time)
			SELECT $1, $2, 'ACTIVE', 'comm_loss', $3, $4, NULL, $5
			WHERE NOT EXISTS (
				SELECT 1 FROM alarm_events
				WHERE tag_id = $1 AND definition_id = $2 AND status IN ('ACTIVE','ACKNOWLEDGED') AND clear_time IS NULL
			)`, r.tagID, r.defID, r.sev, msg, now); err != nil {
			return err
		}
	}
	return nil
}
