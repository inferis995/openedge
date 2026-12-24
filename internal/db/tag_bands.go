package db

import (
	"context"
	"database/sql"
	"log"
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

// How often a tag's band is learned again, how long one tag may take, and how
// often the learner looks for tags that are due.
var tagBandsTimeout = time.Minute

const (
	tagBandsEvery = 24 * time.Hour
	tagBandsLook  = time.Hour
	// tagBandsLock keeps two servers on one database from learning together.
	tagBandsLock int64 = 0x0E_DB_5C_03
)

// StartTagBandLearner learns the "normal" value band of every tag from its own
// history: 5th/95th percentile of the last 30 days widened by a margin. OEE
// availability is judged against these bands (value inside = running), so
// thresholds follow each sensor — a 2-bar line and a 9-bar line each get
// their own — instead of one global number that fits nobody.
//
// Two rules keep the learning honest. Readings taken while the tag sat under
// an open alarm are excluded: otherwise a pressure that has been low for days
// teaches the band that low is normal and the OEE reads 100% on a leaking
// line. Tags that learned a band but go silent afterwards count as stopped,
// not as missing: a dead sensor must lower availability, never vanish from it.
//
// It reads a month of raw history, so it runs beside the service and not
// before it: once a day per tag, one tag at a time, resting as long as it
// works. One statement for all the tags at every start used to be cut off by
// the 30 second limit on any plant with a real history, after holding up the
// start for those 30 seconds.
func StartTagBandLearner(db *sql.DB) {
	go func() {
		time.Sleep(2 * time.Minute)
		tooSlow := map[int]time.Time{}
		for {
			if err := learnTagBands(context.Background(), db, tooSlow, true); err != nil {
				log.Printf("[DB] tag_bands: %v", err)
			}
			time.Sleep(tagBandsLook)
		}
	}()
}

// tagBand is the learned band of one tag. Fewer than 50 good readings teach
// nothing.
//
// The alarms are put together first, as one set of intervals to look a reading
// up in: compared with every alarm one by one, a million readings of a tag with
// a few hundred alarms take longer than a tag is given.
const tagBand = `
	WITH alarm AS (
		SELECT COALESCE(range_agg(tstzrange(trigger_time, clear_time, '[]')), '{}') AS during
		FROM alarm_events
		WHERE tag_id = $1 AND (clear_time IS NULL OR clear_time >= trigger_time AND clear_time > NOW() - INTERVAL '30 days')
	)
	INSERT INTO tag_bands (tag_id, band_low, band_high, samples, learned_at)
	SELECT $1::int, p[1] - margin, p[2] + margin, n, NOW()
	FROM (
		SELECT p, n, GREATEST((p[2] - p[1]) * 0.15, ABS(mean) * 0.05, 0.05) AS margin
		FROM (
			SELECT PERCENTILE_CONT(ARRAY[0.05, 0.95]) WITHIN GROUP (ORDER BY h.value) AS p, AVG(h.value) AS mean, COUNT(*) AS n
			FROM tag_history h
			WHERE h.tag_id = $1 AND h.time > NOW() - INTERVAL '30 days'
			  AND NOT h.time <@ (SELECT during FROM alarm)
		) q WHERE n >= 50
	) b
	ON CONFLICT (tag_id) DO UPDATE SET
		band_low = EXCLUDED.band_low, band_high = EXCLUDED.band_high, samples = EXCLUDED.samples, learned_at = NOW()`

// learnTagBands makes one pass. tooSlow remembers the tags that did not finish
// in tagBandsTimeout, which are not tried again before the next day.
func learnTagBands(ctx context.Context, pool *sql.DB, tooSlow map[int]time.Time, rest bool) error {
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

	// The oldest band first; a tag without one is looked at every time, which
	// costs little: it has little history.
	var due []int
	rows, err := conn.QueryContext(ctx, `
		SELECT t.id FROM tags t LEFT JOIN tag_bands b ON b.tag_id = t.id
		WHERE b.learned_at IS NULL OR b.learned_at < NOW() - make_interval(secs => $1)
		ORDER BY b.learned_at NULLS FIRST, t.id`, tagBandsEvery.Seconds())
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		due = append(due, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}

	learned, slow := 0, 0
	for _, id := range due {
		began := time.Now()
		if began.Sub(tooSlow[id]) < tagBandsEvery {
			continue
		}
		res, err := conn.ExecContext(ctx, tagBand, id)
		switch {
		case err == nil:
			n, _ := res.RowsAffected()
			learned += int(n)
		case connectionLost(err):
			return err
		default:
			slow++
			tooSlow[id] = began
			log.Printf("[DB] tag_bands: tag %d keeps its previous band: %v", id, err)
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
