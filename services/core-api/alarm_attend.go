package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
)

// A raised alarm reaches people through a message on the broker. The row it
// is about is written before (by the driver), so an alarm raised while
// core-api restarts, or while the broker is away, is in the database and
// nobody has been told. alarm_events.attended_at says which ones core-api has
// taken charge of: whoever sets it, the message's handler or the sweep below,
// notifies; the other one does not.

const (
	attendEvery = 30 * time.Second
	// Longer than a message takes to arrive.
	attendAfter = 20 * time.Second
	// Older than this, telling somebody helps nobody.
	attendWithin = 24 * time.Hour
	// Per round: less than the notifications' limit per minute.
	attendBatch = 25
)

// attendAlarm takes charge of a raised alarm and answers whether it is up to
// the caller to notify it. A database that does not answer is a yes: twice is
// better than never.
func attendAlarm(db *sql.DB, eventID int) bool {
	if eventID <= 0 {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// An event whose row is not here (its publisher keeps its own) is nobody
	// else's to notify.
	var mine bool
	if err := db.QueryRowContext(ctx, `
		WITH taken AS (UPDATE alarm_events SET attended_at = NOW() WHERE id = $1 AND attended_at IS NULL RETURNING id)
		SELECT EXISTS (SELECT 1 FROM taken) OR NOT EXISTS (SELECT 1 FROM alarm_events WHERE id = $1)`, eventID).Scan(&mine); err != nil {
		log.Printf("[ALARM] taking charge of alarm %d: %v", eventID, err)
		return true
	}
	return mine
}

// watchMissedAlarms handles the open alarms nobody was told of, as if their
// message had arrived.
func watchMissedAlarms(db *sql.DB, active func(context.Context) bool) {
	bg.Loop(context.Background(), "missed alarms", func(ctx context.Context) {
		t := time.NewTicker(attendEvery)
		defer t.Stop()
		for {
			if active(ctx) {
				if err := attendMissedAlarms(ctx, db, handleAlarmEvent); err != nil {
					log.Printf("[ALARM] looking for alarms raised while away: %v", err)
				}
			}
			<-t.C
		}
	})
}

func attendMissedAlarms(ctx context.Context, db *sql.DB, handle func(topic string, payload []byte, db *sql.DB)) error {
	qctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rows, err := db.QueryContext(qctx, `
		SELECT e.id, e.tag_id, COALESCE(e.definition_id, 0), COALESCE(e.alarm_type, ''), COALESCE(e.severity, ''), COALESCE(e.message, ''),
		       COALESCE(e.value_at_trigger, 0), COALESCE(d.threshold, 0), COALESCE(NULLIF(t.alias, ''), t.code, ''), e.trigger_time, s.org_id
		FROM alarm_events e
		JOIN tags t ON t.id = e.tag_id JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		LEFT JOIN alarm_definitions d ON d.id = e.definition_id
		WHERE e.attended_at IS NULL AND e.status = 'ACTIVE' AND e.clear_time IS NULL AND e.ack_time IS NULL
		  AND e.trigger_time < NOW() - make_interval(secs => $1) AND e.trigger_time > NOW() - make_interval(secs => $2)
		ORDER BY e.id LIMIT $3`, attendAfter.Seconds(), attendWithin.Seconds(), attendBatch)
	if err != nil {
		return err
	}
	type missed struct {
		org     int
		payload []byte
	}
	var found []missed
	for rows.Next() {
		var id, tag, def, org int
		var kind, severity, message, alias string
		var value, threshold float64
		var at time.Time
		if err := rows.Scan(&id, &tag, &def, &kind, &severity, &message, &value, &threshold, &alias, &at, &org); err != nil {
			_ = rows.Close()
			return err
		}
		body, err := json.Marshal(map[string]interface{}{"event_id": id, "tag_id": tag, "definition_id": def, "status": "ACTIVE",
			"alarm_type": kind, "severity": severity, "message": message, "value_at_trigger": value, "threshold": threshold,
			"tag_alias": alias, "timestamp": at.UnixMilli()})
		if err != nil { // a value JSON has no word for
			log.Printf("[ALARM] alarm %d: %v", id, err)
			continue
		}
		found = append(found, missed{org: org, payload: body})
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(found) > 0 {
		log.Printf("[ALARM] %d open alarms were raised while nobody was listening: handling them now", len(found))
	}
	for _, m := range found {
		handle(fmt.Sprintf("sys/alarms/%d", m.org), m.payload, db)
	}
	return nil
}

// tagOrganization is the organization of a tag's site, 0 when unknown.
func tagOrganization(db *sql.DB, tagID int) int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var org int
	if err := db.QueryRowContext(ctx, `SELECT s.org_id FROM tags t JOIN gateways g ON t.gateway_id = g.id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE t.id = $1`, tagID).Scan(&org); err != nil {
		log.Printf("[ALARM] organization of tag %d: %v", tagID, err)
	}
	return org
}
