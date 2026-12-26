package handlers

import (
	"context"
	"database/sql"
	"math"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// lastReading is the last thing the history says of a tag.
type lastReading struct {
	// Value is a number, or the text of a STRING tag; nil when there has
	// never been a usable one.
	Value any
	// Quality is that of the last reading: history.Good, Uncertain or Bad.
	// When it is bad, Value is the last usable value before it.
	Quality int
	// At is when the last reading was made: of a bad one, since when nothing
	// is known.
	At time.Time
	// Bool is true for a BOOL tag, whose states the history keeps as 1 and 0.
	Bool bool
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
		SELECT t.id, last.time, last.usable, last.quality, COALESCE(last.value, good.value), COALESCE(last.text_value, good.text_value),
			COALESCE((SELECT data_type = 'BOOL' FROM tags WHERE id = t.id), false)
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
		if err := rows.Scan(&id, &r.At, &usable, &r.Quality, &value, &text, &r.Bool); err != nil {
			return nil, err
		}
		if !usable {
			r.Quality = history.Bad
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
	value := r.Value
	if n, ok := value.(float64); ok && r.Bool {
		value = n != 0
	}
	return TagShadowResponse{
		TagID: tag, Value: value, Quality: max(r.Quality, history.Uncertain), Reason: models.ReasonStale, Ts: r.At.UnixMilli(), Source: SourceHistoric,
	}
}
