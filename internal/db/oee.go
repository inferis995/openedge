package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"time"
)

// MigrateOEE gives the OEE's history the amounts its percentages come from,
// so that days, shifts and lines are added up and not averaged; a figure that
// is not known is NULL. It also makes the table of the bands (LearnTagBands).
// Idempotent; run after oee_profiles, oee_history and tags exist.
func MigrateOEE(ctx context.Context, db *sql.DB) {
	for _, m := range []struct{ what, stmt string }{
		// The values of the run tag that mean the line runs; NULL: above zero.
		{"run range", `ALTER TABLE oee_profiles
			ADD COLUMN IF NOT EXISTS run_from DOUBLE PRECISION,
			ADD COLUMN IF NOT EXISTS run_to DOUBLE PRECISION`},
		{"unknown figures", `ALTER TABLE oee_history
			ALTER COLUMN oee DROP NOT NULL, ALTER COLUMN availability DROP NOT NULL,
			ALTER COLUMN performance DROP NOT NULL, ALTER COLUMN quality DROP NOT NULL,
			ALTER COLUMN pieces_produced DROP DEFAULT, ALTER COLUMN pieces_good DROP DEFAULT`},
		// Minutes of planned production time, and pieces.
		{"amounts", `ALTER TABLE oee_history
			ADD COLUMN IF NOT EXISTS bucket_end TIMESTAMPTZ,
			ADD COLUMN IF NOT EXISTS known_min DOUBLE PRECISION,
			ADD COLUMN IF NOT EXISTS run_min DOUBLE PRECISION,
			ADD COLUMN IF NOT EXISTS timed_min DOUBLE PRECISION,
			ADD COLUMN IF NOT EXISTS ideal_min DOUBLE PRECISION,
			ADD COLUMN IF NOT EXISTS pieces_judged DOUBLE PRECISION,
			ADD COLUMN IF NOT EXISTS pieces_passed DOUBLE PRECISION,
			ADD COLUMN IF NOT EXISTS availability_source TEXT,
			ADD COLUMN IF NOT EXISTS performance_source TEXT,
			ADD COLUMN IF NOT EXISTS quality_source TEXT,
			ADD COLUMN IF NOT EXISTS notes TEXT[] NOT NULL DEFAULT '{}'`},
		// Two shifts may begin together: a row of a shift is unique by it.
		{"unique rows", `ALTER TABLE oee_history DROP CONSTRAINT IF EXISTS oee_history_profile_id_bucket_start_bucket_size_key`},
		{"unique periods", `CREATE UNIQUE INDEX IF NOT EXISTS uq_oee_history_period
			ON oee_history (profile_id, bucket_size, bucket_start) WHERE bucket_size <> 'shift'`},
		{"unique shifts", `CREATE UNIQUE INDEX IF NOT EXISTS uq_oee_history_shift
			ON oee_history (profile_id, shift_id, bucket_start) WHERE bucket_size = 'shift'`},
		{"tag_bands", `CREATE TABLE IF NOT EXISTS tag_bands (
			tag_id INTEGER PRIMARY KEY REFERENCES tags(id) ON DELETE CASCADE,
			band_low DOUBLE PRECISION NOT NULL,
			band_high DOUBLE PRECISION NOT NULL,
			samples BIGINT NOT NULL DEFAULT 0,
			learned_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`},
	} {
		if _, err := db.ExecContext(ctx, m.stmt); err != nil {
			log.Printf("Warning: OEE %s: %v", m.what, err)
		}
	}
}

// A tag's band is learned from this many days and at least this many good
// readings.
const (
	bandDays     = 30
	bandReadings = 50
)

// LearnTagBands learns the values every tag usually has: between which ones
// it spent the middle 90% of the last 30 days, widened by a margin. The OEE
// takes a line without a run tag to be running while its tags are in their
// band, so each sensor has its own threshold: a 2-bar line and a 9-bar line
// each get theirs.
//
// The values are weighted by how long they lasted, not by how many readings
// say so: a tag stored when it changes has many readings of the minutes it
// moves and one of the hours it does not. The time under an open alarm is
// left out, or a pressure that has been low for days would teach that low is
// normal. A tag that only goes up is a counter: it has no usual value, and no
// band. It returns how many bands it learned.
func LearnTagBands(ctx context.Context, db *sql.DB) (int, error) {
	var rollups bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('tag_history_1m') IS NOT NULL`).Scan(&rollups); err != nil {
		return 0, err
	}
	ids, err := bandTags(ctx, db)
	if err != nil {
		return 0, fmt.Errorf("reading the tags: %w", err)
	}
	n := 0
	for _, id := range ids {
		learned, err := learnBand(ctx, db, id, rollups)
		if err != nil {
			return n, fmt.Errorf("the band of tag %d: %w", id, err)
		}
		if learned {
			n++
		}
	}
	return n, nil
}

func bandTags(ctx context.Context, db *sql.DB) ([]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM tags WHERE UPPER(data_type) <> 'STRING' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// learnBand learns the band of one tag. By the minute where there are
// rollups: a month of a tag read every second is millions of readings.
func learnBand(ctx context.Context, db *sql.DB, tag int, rollups bool) (bool, error) {
	from := `SELECT time AS at, CASE WHEN quality < 2 THEN value END AS value, (quality < 2)::int AS good
		FROM tag_history WHERE tag_id = $1 AND time > NOW() - $2 * INTERVAL '1 day' AND time <= NOW()`
	if rollups {
		from = `SELECT first_time AS at, avg_value AS value, good_count AS good
			FROM tag_history_1m WHERE tag_id = $1 AND bucket > NOW() - $2 * INTERVAL '1 day' AND first_time <= NOW()`
	}
	var low, high, avg sql.NullFloat64
	var samples, ups, downs int64
	//nolint:gosec // one of the two queries above
	err := db.QueryRowContext(ctx, `
		WITH h AS (`+from+`),
		held AS (
			SELECT at, value, good, LEAD(at, 1, NOW()) OVER w AS until, LEAD(value) OVER w AS next
			FROM h WINDOW w AS (ORDER BY at)
		),
		alarms AS (
			SELECT COALESCE(range_agg(tstzrange(trigger_time, clear_time)), '{}') AS open
			FROM alarm_events
			WHERE tag_id = $1 AND COALESCE(clear_time, NOW()) > NOW() - $2 * INTERVAL '1 day'
			  AND trigger_time < COALESCE(clear_time, 'infinity')
		),
		weighted AS (
			SELECT value, good, next, (
				SELECT COALESCE(SUM(EXTRACT(EPOCH FROM upper(r) - lower(r))), 0)
				FROM unnest(tstzmultirange(tstzrange(at, until)) - alarms.open) r
			)::float8 AS secs
			FROM held, alarms WHERE value IS NOT NULL
		),
		ranked AS (
			SELECT value, SUM(secs) OVER (ORDER BY value) AS upto, SUM(secs) OVER () AS total
			FROM weighted WHERE secs > 0
		)
		SELECT (SELECT MIN(value) FROM ranked WHERE upto >= 0.05 * total),
		       (SELECT MIN(value) FROM ranked WHERE upto >= 0.95 * total),
		       (SELECT SUM(value * secs) / NULLIF(SUM(secs), 0) FROM weighted),
		       COALESCE((SELECT SUM(good) FROM weighted WHERE secs > 0), 0),
		       (SELECT COUNT(*) FROM weighted WHERE next > value),
		       (SELECT COUNT(*) FROM weighted WHERE next < value)`, tag, bandDays).
		Scan(&low, &high, &avg, &samples, &ups, &downs)
	if err != nil {
		return false, err
	}
	if ups >= 20 && downs*50 <= ups {
		_, err := db.ExecContext(ctx, `DELETE FROM tag_bands WHERE tag_id = $1`, tag)
		return false, err
	}
	if !low.Valid || !high.Valid || samples < bandReadings {
		return false, nil // the band it had, if any, is still the best guess
	}
	margin := max((high.Float64-low.Float64)*0.15, math.Abs(avg.Float64)*0.05, 0.05)
	_, err = db.ExecContext(ctx, `
		INSERT INTO tag_bands (tag_id, band_low, band_high, samples, learned_at)
		SELECT id, $2, $3, $4, NOW() FROM tags WHERE id = $1
		ON CONFLICT (tag_id) DO UPDATE SET band_low = EXCLUDED.band_low, band_high = EXCLUDED.band_high,
			samples = EXCLUDED.samples, learned_at = NOW()`,
		tag, low.Float64-margin, high.Float64+margin, samples)
	return err == nil, err
}

// KeepTagBands learns the bands and logs how it went.
func KeepTagBands(db *sql.DB) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	switch n, err := LearnTagBands(ctx, db); {
	case errors.Is(err, context.DeadlineExceeded):
		log.Printf("[OEE] bands of %d tags learned in an hour, the others keep theirs", n)
	case err != nil:
		log.Printf("[OEE] learning the tags' bands: %v", err)
	case n > 0:
		log.Printf("[OEE] learned the bands of %d tags", n)
	}
}
