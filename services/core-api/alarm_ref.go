package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// alarmRef is what an alarm event refers to in this database.
type alarmRef struct {
	orgID        int
	definitionID int // 0: the rule named is not one of the tag's
	eventID      int // 0: the alarm_events row named is not one of the tag's
}

// resolveAlarmRef looks up what an event on sys/alarms/{org}/… refers to. The
// payload names rows by number, so each number is checked against the
// organization in the topic, which is the part of the message the broker
// checks (internal/mqtt/dynsec.go): the tag must belong to it, the rule and
// the event must be the tag's.
//
// An event row that is not the tag's is no error: a box with a database of its
// own numbers its alarms by itself.
func resolveAlarmRef(ctx context.Context, db *sql.DB, topic string, tagID, definitionID, eventID int) (alarmRef, error) {
	parts := strings.Split(topic, "/")
	if len(parts) < 3 {
		return alarmRef{}, errors.New("no organization in the topic")
	}
	topicOrg, err := strconv.Atoi(parts[2])
	if err != nil {
		return alarmRef{}, fmt.Errorf("organization %q in the topic: %w", parts[2], err)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var ref alarmRef
	err = db.QueryRowContext(ctx, `
		SELECT s.org_id,
		       COALESCE((SELECT d.id FROM alarm_definitions d WHERE d.id = $2 AND d.tag_id = t.id), 0),
		       COALESCE((SELECT e.id FROM alarm_events e WHERE e.id = $3 AND e.tag_id = t.id LIMIT 1), 0)
		FROM tags t
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE t.id = $1`, tagID, definitionID, eventID).Scan(&ref.orgID, &ref.definitionID, &ref.eventID)
	if errors.Is(err, sql.ErrNoRows) {
		return alarmRef{}, fmt.Errorf("tag %d does not exist", tagID)
	}
	if err != nil {
		return alarmRef{}, fmt.Errorf("tag %d: %w", tagID, err)
	}
	if ref.orgID != topicOrg {
		return alarmRef{}, fmt.Errorf("tag %d is not of organization %d", tagID, topicOrg)
	}
	return ref, nil
}

// clearAlarm closes the open alarm an event without a row of its own refers to
// and returns its id, 0 when none is open. An alarm without a rule is told
// apart by its type.
func clearAlarm(ctx context.Context, db *sql.DB, tagID, definitionID int, alarmType string, at time.Time) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var id int
	err := db.QueryRowContext(ctx, `
		WITH cleared AS (
			UPDATE alarm_events
			SET status = 'CLEARED', clear_time = $1
			WHERE tag_id = $2
			  AND definition_id IS NOT DISTINCT FROM NULLIF($3::int, 0)
			  AND ($3::int <> 0 OR alarm_type = $4)
			  AND clear_time IS NULL
			RETURNING id
		)
		SELECT id FROM cleared ORDER BY id DESC LIMIT 1`, at, tagID, definitionID, alarmType).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// gatewayOfOrg is nil when the gateway belongs to the organization.
func gatewayOfOrg(ctx context.Context, db *sql.DB, gatewayID, orgID int) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var owner int
	err := db.QueryRowContext(ctx, `
		SELECT s.org_id FROM gateways g
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE g.id = $1`, gatewayID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("gateway %d does not exist", gatewayID)
	}
	if err != nil {
		return fmt.Errorf("gateway %d: %w", gatewayID, err)
	}
	if owner != orgID {
		return fmt.Errorf("gateway %d is not of organization %d", gatewayID, orgID)
	}
	return nil
}
