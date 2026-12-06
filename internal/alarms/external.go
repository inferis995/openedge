package alarms

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Alarms that no alarm definition describes: a rule's (internal/calc). The
// row is an ordinary alarm_events row — listed, acknowledged, notified and
// exported like any other — filed under a tag, with no definition_id.

// OpenEvent files an open alarm and answers its id.
func OpenEvent(ctx context.Context, db *sql.DB, tagID int, alarmType, severity, message string, value float64, at time.Time) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, alarmDBTimeout)
	defer cancel()
	var id int
	err := db.QueryRowContext(ctx, `
		INSERT INTO alarm_events (tag_id, definition_id, status, alarm_type, severity, message, value_at_trigger, trigger_time)
		VALUES ($1, NULL, 'ACTIVE', $2, $3, $4, $5, $6) RETURNING id`,
		tagID, alarmType, severity, message, value, at).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("opening the alarm: %w", err)
	}
	return id, nil
}

// ClearEvent clears an open alarm (an acknowledged one included).
func ClearEvent(ctx context.Context, db *sql.DB, eventID int, at time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, alarmDBTimeout)
	defer cancel()
	_, err := db.ExecContext(ctx, `
		UPDATE alarm_events SET status = 'CLEARED', clear_time = $2
		WHERE id = $1 AND clear_time IS NULL`, eventID, at)
	if err != nil {
		return fmt.Errorf("clearing the alarm: %w", err)
	}
	return nil
}
