package otids

import (
	"context"
	"database/sql"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
)

// DBAlarms files the detections' alarms as ordinary alarm_events rows
// (listed, acknowledged, escalated and exported like any other). core-api
// wraps it to send each change through the path every alarm takes
// (notifications, webhooks, the namespace, the workflow).
type DBAlarms struct {
	DB *sql.DB
	// Fanout, when set, is called after each change of an alarm's row.
	Fanout func(ctx context.Context, eventID, tagID int, status, severity, message string, value float64, at time.Time)
}

// AlarmType is the alarm_type of the IDS's alarms.
const AlarmType = "ot_ids"

// Open files an active alarm.
func (a *DBAlarms) Open(ctx context.Context, tagID int, severity, message string, value float64, at time.Time) (int, error) {
	id, err := alarms.OpenEvent(ctx, a.DB, tagID, AlarmType, severity, message, value, at)
	if err != nil {
		return 0, err
	}
	if a.Fanout != nil {
		a.Fanout(ctx, id, tagID, "ACTIVE", severity, message, value, at)
	}
	return id, nil
}

// Ack acknowledges an active alarm (one already acknowledged or cleared is
// left as it is).
func (a *DBAlarms) Ack(ctx context.Context, eventID int, by, comment string) error {
	_, err := a.DB.ExecContext(ctx, `UPDATE alarm_events SET status = 'ACKNOWLEDGED', bg_ack_user = $2, ack_time = NOW()
		WHERE id = $1 AND status = 'ACTIVE'`, eventID, by)
	if err == nil && comment != "" {
		// ack_comment exists on current schemas; an older one has no column.
		_, _ = a.DB.ExecContext(ctx, `UPDATE alarm_events SET ack_comment = $2 WHERE id = $1`, eventID, comment)
	}
	return err
}

// Clear clears an alarm.
func (a *DBAlarms) Clear(ctx context.Context, eventID int, message string) error {
	at := time.Now()
	if err := alarms.ClearEvent(ctx, a.DB, eventID, at); err != nil {
		return err
	}
	if a.Fanout != nil {
		var tag int
		var sev string
		if a.DB.QueryRowContext(ctx, `SELECT tag_id, severity FROM alarm_events WHERE id = $1`, eventID).Scan(&tag, &sev) == nil {
			a.Fanout(ctx, eventID, tag, "CLEARED", sev, message, 0, at)
		}
	}
	return nil
}
