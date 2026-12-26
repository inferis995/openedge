package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
)

// gatewaySilent reports a gateway that has a stale window
// (stale_after_minutes, answered in minutes) and none of whose tags has had a
// usable value within it. A new gateway is given one window from its
// creation.
func gatewaySilent(ctx context.Context, db *sql.DB, rc *redis.Client, gatewayID int) (limit float64, silent bool, err error) {
	var (
		minutes sql.NullFloat64
		created sql.NullTime
		tags    pq.Int64Array
	)
	if err := db.QueryRowContext(ctx, `
		SELECT (g.connection_config->>'stale_after_minutes')::float, g.created_at, ARRAY(SELECT id FROM tags WHERE gateway_id = g.id)
		FROM gateways g WHERE g.id = $1`, gatewayID).Scan(&minutes, &created, &tags); err != nil {
		return 0, false, err
	}
	if minutes.Float64 <= 0 {
		return 0, false, nil
	}
	since := time.Now().Add(-time.Duration(minutes.Float64 * float64(time.Minute)))
	if created.Time.After(since) || heardSince(rc, tags, since) {
		return minutes.Float64, false, nil
	}
	// What was stored, for when nobody remembers: a value that does not
	// change is stored now and then, not each time it comes. One put back
	// when a link returned ('held') is not news from the device.
	var stored bool
	err = db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM unnest($1::int[]) AS t(id) WHERE EXISTS (
			SELECT 1 FROM tag_history h
			WHERE h.tag_id = t.id AND h.time > $2 AND h.time < now() + INTERVAL '1 minute'
			  AND h.quality < 2 AND (h.value IS NOT NULL OR h.text_value IS NOT NULL) AND h.source IS DISTINCT FROM 'held'))`,
		tags, since).Scan(&stored)
	return minutes.Float64, !stored, err
}

// heardSince reports whether a usable value of one of the tags came after
// since: as this process saw it arrive, or as the live value says.
func heardSince(rc *redis.Client, tags []int64, since time.Time) bool {
	keys := make([]string, len(tags))
	for i, id := range tags {
		if a, ok := goodArrivals.Get(int(id)); ok && a.At.After(since) {
			return true
		}
		keys[i] = fmt.Sprintf("realtime:%d", id)
	}
	if rc == nil || len(keys) == 0 {
		return false
	}
	live, err := rc.GetMany(keys)
	if err != nil {
		log.Printf("[HEALTH] live values not read: %v", err)
	}
	for _, raw := range live {
		var v models.TagPayload
		if json.Unmarshal([]byte(raw), &v) == nil && v.Quality < 2 && time.UnixMilli(v.Timestamp).After(since) {
			return true
		}
	}
	return false
}
