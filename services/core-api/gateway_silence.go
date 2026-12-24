package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/gatewayhealth"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// silentGateway reports that a gateway whose driver is online is to be shown
// offline: nothing good came from its devices for its stale_after_minutes (0
// or absent: not watched). Otherwise every gateway looks alive from the link
// alone and nobody notices a silent device. A new gateway has one window from
// its creation, and so has all of them after this process started to listen:
// one that was already offline stays so until something comes.
//
// heard is lastHeard: what arrived, not what was stored. A steady value is
// stored again only after its longest interval, or never.
func silentGateway(ctx context.Context, db *sql.DB, gatewayID int, heard func(tagID int) time.Time, listening *hearing) (bool, error) {
	var minutes, age float64
	var status string
	if err := db.QueryRowContext(ctx, `
		SELECT COALESCE((connection_config->>'stale_after_minutes')::float, 0), COALESCE(EXTRACT(EPOCH FROM NOW() - created_at), 0) / 60,
		       COALESCE(health_status, '')
		FROM gateways WHERE id = $1`, gatewayID).Scan(&minutes, &age, &status); err != nil {
		return false, fmt.Errorf("freshness of gateway %d: %w", gatewayID, err)
	}
	if minutes <= 0 || age < minutes {
		return false, nil
	}
	window := time.Duration(minutes * float64(time.Minute))
	since := time.Now().Add(-window)

	tags, longest, err := tagsOfGateway(ctx, db, gatewayID)
	if err != nil {
		return false, err
	}
	var last time.Time
	for _, id := range tags {
		if at := heard(int(id)); at.After(last) {
			last = at
		}
		if last.After(since) {
			return false, nil
		}
	}
	was := "never"
	if last.IsZero() {
		if stored, err := storedSince(ctx, db, tags, longest, since); err != nil || stored {
			return false, err
		}
	} else {
		was = last.Format(time.RFC3339)
	}
	if status != gatewayhealth.StatusOffline && !listening.forAtLeast(window) {
		return false, nil
	}
	log.Printf("[HEALTH] gateway %d driver online but no data for more than %.0f min (last heard: %s): reporting offline", gatewayID, minutes, was)
	return true, nil
}

// tagsOfGateway is a gateway's tags with the longest interval of each, in
// seconds.
func tagsOfGateway(ctx context.Context, db *sql.DB, gatewayID int) (ids, longest pq.Int64Array, err error) {
	err = db.QueryRowContext(ctx, `
		SELECT array_agg(id ORDER BY id), array_agg(COALESCE(historize_max_interval_s,
			(SELECT value::int FROM global_settings WHERE key = 'historian_max_interval_s' AND value ~ '^[0-9]{1,9}$'), $2) ORDER BY id)
		FROM tags WHERE gateway_id = $1`, gatewayID, models.DefaultHistorizeMaxIntervalS).Scan(&ids, &longest)
	if err != nil {
		return nil, nil, fmt.Errorf("tags of gateway %d: %w", gatewayID, err)
	}
	return ids, longest, nil
}

// storedSince asks the history whether values could have been coming since
// then, for when nobody remembers. A row vouches for its value for as long as
// the tag's longest interval: until then it can have come, unchanged, without
// being stored again.
func storedSince(ctx context.Context, db *sql.DB, tags, longest pq.Int64Array, since time.Time) (stored bool, err error) {
	if len(tags) == 0 {
		return false, nil
	}
	// The second condition on the time spares the chunks no tag can need.
	earliest := since.Add(-time.Duration(slices.Max(longest)) * time.Second)
	err = db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM unnest($1::bigint[], $2::bigint[]) AS t(id, longest)
			JOIN tag_history h ON h.tag_id = t.id AND h.time > $3::timestamptz - make_interval(secs => t.longest) AND h.time > $4
			WHERE (h.value IS NOT NULL OR h.text_value IS NOT NULL)
			  AND COALESCE(h.quality, 0) = 0 AND h.source IS DISTINCT FROM 'held')`,
		tags, longest, since, earliest).Scan(&stored)
	if err != nil {
		return false, fmt.Errorf("stored values: %w", err)
	}
	return stored, nil
}
