package db

import (
	"context"
	"database/sql"
	"log"
	"math"
	"strconv"
	"time"
)

const tagBandsTable = `
	CREATE TABLE IF NOT EXISTS tag_bands (
		tag_id INTEGER PRIMARY KEY REFERENCES tags(id) ON DELETE CASCADE,
		band_low DOUBLE PRECISION NOT NULL,
		band_high DOUBLE PRECISION NOT NULL,
		samples BIGINT NOT NULL DEFAULT 0,
		learned_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`

// tagBandsTimeout is how long one tag may take.
var tagBandsTimeout = time.Minute

// How often a tag's band is learned again, and how often the learner looks for
// tags that are due.
const (
	tagBandsEvery = 24 * time.Hour
	tagBandsLook  = time.Hour
	// tagBandsLock keeps two servers on one database from learning together.
	tagBandsLock int64 = 0x0E_DB_5C_03
)

// A band is learned from this many days and at least this many good readings.
const (
	tagBandDays     = 30
	tagBandReadings = 50
)

// StartTagBandLearner learns the values every tag usually has: between which
// ones it spent the middle 90% of the last 30 days, widened by a margin. The
// OEE takes a line without a run tag to be running while its tags are in their
// band, so thresholds follow each sensor: a 2-bar line and a 9-bar line each
// get their own.
//
// The values are weighted by how long they lasted, not by how many readings
// say so: a tag stored when it changes has many readings of the minutes it
// moves and one of the hours it does not. The time under an open alarm is
// left out, or a pressure that has been low for days would teach that low is
// normal. A tag that only goes up is a counter: it has no usual value, and no
// band.
//
// It reads a month of history, so it runs beside the service and not before
// it: once a day per tag, one tag at a time, resting as long as it works. One
// statement for all the tags would not end within the 30 seconds a statement
// has on any plant with a real history.
func StartTagBandLearner(db *sql.DB) {
	go func() {
		time.Sleep(2 * time.Minute)
		skip := map[int]time.Time{}
		for {
			if err := learnTagBands(context.Background(), db, skip, true); err != nil {
				log.Printf("[DB] tag_bands: %v", err)
			}
			time.Sleep(tagBandsLook)
		}
	}()
}

// The values of the last month of tag $1, each with how many good readings it
// is of: by the minute where there are rollups, because a month of a tag read
// every second is millions of readings. The value of a minute that ends with a
// bad reading ends there: the gateway may be away for days after it.
const (
	bandReadings = `SELECT time AS at, CASE WHEN quality < 2 THEN value END AS value, (quality < 2)::int AS good
		FROM tag_history WHERE tag_id = $1 AND time > NOW() - $2 * INTERVAL '1 day' AND time <= NOW()`
	bandMinutes = `SELECT x.at, x.value, x.good
		FROM tag_history_1m m, LATERAL (VALUES (m.first_time, m.avg_value, m.good_count), (m.last_time, NULL, 0)) x (at, value, good)
		WHERE m.tag_id = $1 AND m.bucket > NOW() - $2 * INTERVAL '1 day' AND m.first_time <= NOW()
		  AND (x.good > 0 OR m.last_value IS NULL)`
)

// bandQuery is the band's two ends, the average, how many good readings they
// are from, and how many times the value went up and down.
//
// The readings and the ends of the alarms are gone through once, in the order
// of time: a month of a machine that trips all day is a million readings and
// thousands of alarms, and each looked up in the other would take longer than
// a tag is given.
func bandQuery(values string) string {
	return `
	WITH h AS (` + values + `),
	alarms AS (
		SELECT unnest(range_agg(tstzrange(trigger_time, clear_time) * tstzrange(NULL, NOW()))) AS during
		FROM alarm_events
		WHERE tag_id = $1 AND COALESCE(clear_time, NOW()) > NOW() - $2 * INTERVAL '1 day'
		  AND trigger_time < COALESCE(clear_time, 'infinity')
	),
	points AS (
		SELECT at, value, good, 1 AS reading, 0 AS alarm FROM h
		UNION ALL SELECT lower(during), NULL, NULL, 0, 1 FROM alarms
		UNION ALL SELECT upper(during), NULL, NULL, 0, -1 FROM alarms
	),
	parts AS (
		SELECT value, good, SUM(reading) OVER w AS n, SUM(alarm) OVER w AS alarms,
		       EXTRACT(EPOCH FROM LEAD(at, 1, NOW()) OVER w - at)::float8 AS secs
		FROM points WINDOW w AS (ORDER BY at ROWS UNBOUNDED PRECEDING)
	),
	held AS (
		SELECT n, MAX(value) AS value, MAX(good) AS good, COALESCE(SUM(secs) FILTER (WHERE alarms = 0), 0) AS secs
		FROM parts WHERE n > 0 GROUP BY n
	),
	weighted AS (
		SELECT value, good, secs, LEAD(value) OVER (ORDER BY n) AS next FROM held
	),
	ranked AS (
		SELECT value, SUM(secs) OVER (ORDER BY value) AS upto, SUM(secs) OVER () AS total
		FROM weighted WHERE value IS NOT NULL AND secs > 0
	)
	SELECT (SELECT MIN(value) FROM ranked WHERE upto >= 0.05 * total),
	       (SELECT MIN(value) FROM ranked WHERE upto >= 0.95 * total),
	       (SELECT SUM(value * secs) / NULLIF(SUM(secs), 0) FROM weighted WHERE value IS NOT NULL),
	       COALESCE((SELECT SUM(good) FROM weighted WHERE value IS NOT NULL AND secs > 0), 0),
	       (SELECT COUNT(*) FROM weighted WHERE next > value),
	       (SELECT COUNT(*) FROM weighted WHERE next < value)`
}

// What came of learning the band of a tag.
type bandOutcome int

const (
	bandTooLittle bandOutcome = iota // the band it had, if any, is still the best guess
	bandLearned
	bandCounter
)

func learnTagBand(ctx context.Context, db *sql.Conn, tag int, query string) (bandOutcome, error) {
	var low, high, mean sql.NullFloat64
	var samples, ups, downs int64
	if err := db.QueryRowContext(ctx, query, tag, tagBandDays).Scan(&low, &high, &mean, &samples, &ups, &downs); err != nil {
		return bandTooLittle, err
	}
	if ups >= 20 && downs*50 <= ups {
		_, err := db.ExecContext(ctx, `DELETE FROM tag_bands WHERE tag_id = $1`, tag)
		return bandCounter, err
	}
	if !low.Valid || !high.Valid || samples < tagBandReadings {
		return bandTooLittle, nil
	}
	margin := max((high.Float64-low.Float64)*0.15, math.Abs(mean.Float64)*0.05, 0.05)
	_, err := db.ExecContext(ctx, `
		INSERT INTO tag_bands (tag_id, band_low, band_high, samples, learned_at)
		SELECT id, $2, $3, $4, NOW() FROM tags WHERE id = $1
		ON CONFLICT (tag_id) DO UPDATE SET band_low = EXCLUDED.band_low, band_high = EXCLUDED.band_high,
			samples = EXCLUDED.samples, learned_at = NOW()`,
		tag, low.Float64-margin, high.Float64+margin, samples)
	return bandLearned, err
}

// learnTagBands makes one pass. skip remembers the tags that are not looked at
// again before the next day: the ones that did not finish in tagBandsTimeout,
// and the counters.
func learnTagBands(ctx context.Context, pool *sql.DB, skip map[int]time.Time, rest bool) error {
	conn, err := longSession(ctx, pool)
	if err != nil {
		return err
	}
	defer discard(conn)
	var mine bool
	if err = conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, tagBandsLock).Scan(&mine); err != nil || !mine {
		return err
	}
	if _, err = conn.ExecContext(ctx, `SELECT set_config('statement_timeout', $1, false)`,
		strconv.FormatInt(tagBandsTimeout.Milliseconds(), 10)); err != nil {
		return err
	}
	var rollups bool
	if err = conn.QueryRowContext(ctx, `SELECT to_regclass('tag_history_1m') IS NOT NULL`).Scan(&rollups); err != nil {
		return err
	}
	query := bandQuery(bandReadings)
	if rollups {
		query = bandQuery(bandMinutes)
	}
	due, err := tagBandsDue(ctx, conn)
	if err != nil {
		return err
	}

	learned, slow := 0, 0
	for _, id := range due {
		began := time.Now()
		if began.Sub(skip[id]) < tagBandsEvery {
			continue
		}
		outcome, err := learnTagBand(ctx, conn, id, query)
		switch {
		case connectionLost(err):
			return err
		case err != nil:
			slow++
			skip[id] = began
			log.Printf("[DB] tag_bands: tag %d keeps its previous band: %v", id, err)
		case outcome == bandLearned:
			learned++
		case outcome == bandCounter:
			skip[id] = began
		}
		if rest {
			time.Sleep(time.Since(began))
		}
	}
	if learned > 0 || slow > 0 {
		log.Printf("[DB] tag_bands: learned bands for %d tags (%d skipped)", learned, slow)
	}
	return nil
}

// tagBandsDue are the tags whose band is a day old, the oldest first; a tag
// without one is looked at every time, which costs little: it has little
// history.
func tagBandsDue(ctx context.Context, conn *sql.Conn) ([]int, error) {
	rows, err := conn.QueryContext(ctx, `
		SELECT t.id FROM tags t LEFT JOIN tag_bands b ON b.tag_id = t.id
		WHERE UPPER(t.data_type) <> 'STRING'
		  AND (b.learned_at IS NULL OR b.learned_at < NOW() - make_interval(secs => $1))
		ORDER BY b.learned_at NULLS FIRST, t.id`, tagBandsEvery.Seconds())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var due []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		due = append(due, id)
	}
	return due, rows.Err()
}
