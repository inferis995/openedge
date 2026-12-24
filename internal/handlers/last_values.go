package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/lib/pq"
)

// The quality of a value everywhere but at the edges of the platform.
const (
	qualityGood      = 0
	qualityUncertain = 1
	qualityBad       = 2
)

// lastReading is the last thing the history says of a tag.
type lastReading struct {
	// Value is a number, or the text of a STRING tag; nil when there has
	// never been a usable one.
	Value any
	// Quality is that of the last reading. When it is bad, Value is the last
	// usable value before it.
	Quality int
	// At is when the last reading was made: of a bad one, since when nothing
	// is known.
	At time.Time
}

// lastReadings answers the last reading of each tag that has one. Readings
// with a time in the future (a clock that is wrong) are not the last.
func lastReadings(ctx context.Context, db *sql.DB, tags []int64) (map[int]lastReading, error) {
	out := make(map[int]lastReading, len(tags))
	if len(tags) == 0 {
		return out, nil
	}
	// LATERAL: one index probe per tag, newest chunk first. DISTINCT ON would
	// read the whole history of all of them.
	rows, err := db.QueryContext(ctx, `
		SELECT t.id, last.time, last.usable, last.quality, COALESCE(last.value, good.value), COALESCE(last.text_value, good.text_value)
		FROM unnest($1::int[]) AS t(id)
		CROSS JOIN LATERAL (
			SELECT time, quality, value, text_value, quality < 2 AND (text_value IS NOT NULL OR COALESCE(abs(value) < 'Infinity', false)) AS usable
			FROM tag_history WHERE tag_id = t.id AND time < now() + INTERVAL '1 minute' ORDER BY time DESC LIMIT 1
		) last
		LEFT JOIN LATERAL (
			SELECT value, text_value FROM tag_history
			WHERE NOT last.usable AND tag_id = t.id AND time < last.time AND quality < 2
			  AND (text_value IS NOT NULL OR abs(value) < 'Infinity')
			ORDER BY time DESC LIMIT 1
		) good ON true`, pq.Array(tags))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			id     int
			r      lastReading
			usable bool
			value  sql.NullFloat64
			text   sql.NullString
		)
		if err := rows.Scan(&id, &r.At, &usable, &r.Quality, &value, &text); err != nil {
			return nil, err
		}
		if !usable {
			r.Quality = qualityBad
		}
		switch {
		case text.Valid:
			r.Value = text.String
		case value.Valid && !math.IsNaN(value.Float64) && !math.IsInf(value.Float64, 0):
			r.Value = value.Float64
		}
		out[id] = r
	}
	return out, rows.Err()
}

// shadow is a last reading as a tag's current value. It is not live:
// at best its quality is uncertain.
func (r *lastReading) shadow(tag int) TagShadowResponse {
	return TagShadowResponse{
		TagID: tag, Value: r.Value, Quality: max(r.Quality, qualityUncertain), Ts: r.At.UnixMilli(), Source: "historic",
	}
}

// tagRef is a tag and the gateway it belongs to.
type tagRef struct{ id, gateway int }

// liveShadows reads the live values of some tags from Redis, all of them in a
// few round trips. A value its gateway's stale window calls too old is bad.
// What Redis does not have is not in the answer.
func liveShadows(ctx context.Context, db *sql.DB, store RedisClient, tags []tagRef) map[int]TagShadowResponse {
	out := make(map[int]TagShadowResponse, len(tags))
	if store == nil || len(tags) == 0 {
		return out
	}
	keys := make([]string, len(tags))
	for i, t := range tags {
		keys[i] = fmt.Sprintf("tag_shadow:%d", t.id)
	}
	stored, err := store.GetMany(keys)
	if err != nil {
		slog.Warn("live values: reading Redis", "error", err)
	}
	stale := staleWindows(ctx, db)
	now := time.Now().UnixMilli()
	for i, t := range tags {
		var s TagShadowResponse
		if raw, ok := stored[keys[i]]; !ok || json.Unmarshal([]byte(raw), &s) != nil {
			continue
		}
		// A silent device must not look alive.
		if m, ok := stale[t.gateway]; ok && s.Ts > 0 && float64(now-s.Ts)/60000 >= m {
			s.Quality, s.Source = qualityBad, "historic"
		}
		out[t.id] = s
	}
	return out
}

// staleWindows are the minutes after which a gateway's values are too old,
// for the gateways that have such a limit (stale_after_minutes).
func staleWindows(ctx context.Context, db *sql.DB) map[int]float64 {
	out := map[int]float64{}
	rows, err := db.QueryContext(ctx, `SELECT id, (connection_config->>'stale_after_minutes')::float FROM gateways
		WHERE (connection_config->>'stale_after_minutes')::float > 0`)
	if err != nil {
		slog.Warn("stale windows of the gateways", "error", err)
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		var minutes float64
		if err := rows.Scan(&id, &minutes); err != nil {
			slog.Warn("stale windows of the gateways", "error", err)
			return out
		}
		out[id] = minutes
	}
	if err := rows.Err(); err != nil {
		slog.Warn("stale windows of the gateways", "error", err)
	}
	return out
}
