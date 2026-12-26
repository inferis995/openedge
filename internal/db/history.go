package db

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"
)

// MigrateHistory creates what the historian stores beyond a time and a value:
// a reading's quality, a text, how each tag is stored and drawn, the rollups
// the calculations read (internal/history), and the notes operators leave on
// a trend. Idempotent.
func MigrateHistory(ctx context.Context, db Execer) {
	for _, q := range []string{
		// 0 good, 1 uncertain, 2 bad. A bad reading has no value: it is where
		// the last good one stops being true.
		`ALTER TABLE tag_history ADD COLUMN IF NOT EXISTS quality SMALLINT NOT NULL DEFAULT 0`,
		// A STRING tag's value.
		`ALTER TABLE tag_history ADD COLUMN IF NOT EXISTS text_value TEXT`,

		// When a reading is stored: on change (beyond historize_deadband),
		// every one, or at a fixed interval.
		`ALTER TABLE tags ADD COLUMN IF NOT EXISTS historize_mode TEXT NOT NULL DEFAULT 'change'
			CHECK (historize_mode IN ('change', 'all', 'interval'))`,
		// Never more often than this (0: no limit).
		`ALTER TABLE tags ADD COLUMN IF NOT EXISTS historize_min_interval_ms INT NOT NULL DEFAULT 0
			CHECK (historize_min_interval_ms BETWEEN 0 AND 86400000)`,
		// And at least this often while readings arrive, even unchanged.
		// NULL: the installation's setting; 0: only when it changes.
		`ALTER TABLE tags ADD COLUMN IF NOT EXISTS historize_max_interval_s INT
			CHECK (historize_max_interval_s BETWEEN 0 AND 31536000)`,
		// How the value goes from one reading to the next. auto: straight for
		// a REAL, held for everything else.
		`ALTER TABLE tags ADD COLUMN IF NOT EXISTS trend_line TEXT NOT NULL DEFAULT 'auto'
			CHECK (trend_line IN ('auto', 'linear', 'step'))`,

		`CREATE TABLE IF NOT EXISTS trend_notes (
			id         SERIAL PRIMARY KEY,
			org_id     INT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			tag_id     INT REFERENCES tags(id) ON DELETE CASCADE,
			start_time TIMESTAMPTZ NOT NULL,
			end_time   TIMESTAMPTZ,
			body       TEXT NOT NULL,
			created_by TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			CHECK (end_time IS NULL OR end_time >= start_time))`,
		`CREATE INDEX IF NOT EXISTS idx_trend_notes_org_time ON trend_notes (org_id, start_time)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Printf("Warning: failed to migrate the historian: %v", err)
		}
	}
	fill, err := migrateRollups(ctx, optional(db, "the trends of long periods read every reading, and are slower"))
	if err != nil {
		log.Printf("Warning: failed to migrate the historian's rollups: %v", err)
	}
	if len(fill) == 0 {
		if err := compressMinutes(ctx, optional(db, "the 1-minute rollup takes four times the space")); err != nil {
			log.Printf("Warning: the minutes of the history are not compressed: %v", err)
		}
		return
	}
	if err := inBackground(ctx, db, "history: computing the rollups of the readings there are", func(ctx context.Context, conn *sql.Conn, progress func(string)) error {
		return fillRollups(ctx, conn, fill, progress)
	}); err != nil {
		log.Printf("[HISTORIAN] rollups not filled: %v", err)
	}
}

// rollup is a continuous aggregate of tag_history. What it keeps of each
// bucket is what internal/history needs to put buckets together again: the
// first and the last reading with their instants (a bucket does not begin
// with a reading), how many were good, and the sum of the squares.
type rollup struct {
	view, width       string
	start, end, every string // of its refresh policy
	bucket            time.Duration
}

var rollups = []rollup{
	{"tag_history_1m", "1 minute", "2 hours", "1 minute", "1 minute", time.Minute},
	{"tag_history_1h", "1 hour", "1 day", "1 hour", "5 minutes", time.Hour},
	{"tag_history_1d", "1 day", "7 days", "1 day", "1 hour", 24 * time.Hour},
}

func (r *rollup) create() string {
	return fmt.Sprintf(`CREATE MATERIALIZED VIEW %s
		WITH (timescaledb.continuous, timescaledb.materialized_only = false) AS
		SELECT time_bucket(INTERVAL '%s', time) AS bucket, tag_id,
			AVG(value) AS avg_value, MIN(value) AS min_value, MAX(value) AS max_value,
			FIRST(value, time) AS first_value, LAST(value, time) AS last_value,
			MIN(time) AS first_time, MAX(time) AS last_time,
			COUNT(*) AS sample_count, COUNT(value) AS good_count,
			COUNT(*) FILTER (WHERE quality = 1) AS uncertain_count,
			SUM(value * value) AS sum_sq
		FROM tag_history GROUP BY 1, 2 WITH NO DATA`, r.view, r.width)
}

// migrateRollups makes the rollups, and makes again those of a release that
// kept less in them (a continuous aggregate cannot be given a column). It
// returns the ones still to be filled from the readings.
func migrateRollups(ctx context.Context, db Execer) ([]rollup, error) {
	if !isHypertable(db, "tag_history") {
		return nil, nil // plain PostgreSQL: the readings are read directly
	}
	var fill []rollup
	for _, r := range rollups {
		var exists, current, refreshed bool
		if err := db.QueryRowContext(ctx, `
			SELECT to_regclass($1) IS NOT NULL,
			       EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = to_regclass($1) AND attname = 'good_count'),
			       EXISTS (SELECT 1 FROM timescaledb_information.continuous_aggregates ca
			               JOIN timescaledb_information.jobs j ON j.proc_name = 'policy_refresh_continuous_aggregate'
			                AND j.hypertable_name IN (ca.view_name, ca.materialization_hypertable_name)
			               WHERE ca.view_name = $1 AND ca.view_schema = current_schema())`,
			r.view).Scan(&exists, &current, &refreshed); err != nil {
			return fill, err
		}
		if current && refreshed {
			continue
		}
		if exists && !current {
			log.Printf("[HISTORIAN] %s keeps less than this release reads: made again from the readings", r.view)
			if _, err := db.ExecContext(ctx, `DROP MATERIALIZED VIEW `+r.view+` CASCADE`); err != nil {
				return fill, fmt.Errorf("%s: %w", r.view, err)
			}
		}
		if !current {
			for _, q := range []string{
				r.create(),
				fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%s_tag_bucket ON %s (tag_id, bucket DESC)`, r.view, r.view),
			} {
				if _, err := db.ExecContext(ctx, q); err != nil {
					return fill, fmt.Errorf("%s: %w", r.view, err)
				}
			}
		}
		fill = append(fill, r)
	}
	return fill, nil
}

// batch is how many buckets of a rollup are computed in one transaction. By
// itself TimescaleDB takes ten: a year of minutes is fifty thousand of them,
// and takes twelve times as long as a day at a time (a day is one chunk of the
// readings). It counts when a table is filled, and when a gateway comes back
// with a week of readings.
func batch(view string) int {
	switch view {
	case "tag_history_1m":
		return 24 * 60
	case "tag_history_1h":
		return 24
	}
	return 10
}

// RefreshRollup computes a rollup again from the readings between two
// instants; a zero one is the first, or the last.
func RefreshRollup(ctx context.Context, db Execer, view string, from, to time.Time) error {
	at := func(t time.Time) string {
		if t.IsZero() {
			return "NULL"
		}
		return "'" + t.UTC().Format(time.RFC3339Nano) + "'::timestamptz"
	}
	args := fmt.Sprintf(`'%s', %s, %s`, view, at(from), at(to))
	var options bool // older releases have none
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_proc
		WHERE proname = 'refresh_continuous_aggregate' AND 'options' = ANY (proargnames))`).Scan(&options); err != nil {
		return err
	}
	if options {
		args += fmt.Sprintf(`, options => '{"buckets_per_batch": %d}'`, batch(view))
	}
	_, err := db.ExecContext(ctx, `CALL refresh_continuous_aggregate(`+args+`)`)
	return err
}

// compressMinutes has the 1-minute rollup compressed after a week, as the
// readings are: a row of it takes 200 bytes, a hundred megabytes a year for a
// tag that never stands still. What arrives later than that is computed into
// the compressed chunks all the same, and compressed at the policy's next run.
// Done once: a policy an administrator took away does not come back.
func compressMinutes(ctx context.Context, db Execer) error {
	if !isHypertable(db, "tag_history") {
		return nil
	}
	var due bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM timescaledb_information.continuous_aggregates
		WHERE view_name = 'tag_history_1m' AND view_schema = current_schema() AND NOT compression_enabled)`).Scan(&due); err != nil || !due {
		return err
	}
	return inTx(ctx, db, "tag_history_1m: compressed after a week", func(tx *sql.Tx) error {
		for _, q := range []string{
			`ALTER MATERIALIZED VIEW tag_history_1m SET (timescaledb.compress,
				timescaledb.compress_segmentby = 'tag_id', timescaledb.compress_orderby = 'bucket DESC')`,
			`SELECT add_compression_policy('tag_history_1m', INTERVAL '7 days', if_not_exists => TRUE)`,
		} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
}

// fillRollups computes rollups over the readings there already are and then
// has them kept up to date.
//
// From the oldest reading to the newest, and the refresh policy last:
// TimescaleDB computes on the fly what comes after the newest bucket it has
// stored, and takes what comes before it as it is. A policy that refreshed the
// last two hours first would leave a year of charts empty until the rest was
// done; this way they are slower until then, and never wrong. Interrupted, it
// starts again at the next start, because the policy is not there.
func fillRollups(ctx context.Context, conn *sql.Conn, fill []rollup, progress func(string)) error {
	// One core-api of several.
	const lock = 0x4f45_4849 // "OEHI"
	var mine bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, lock).Scan(&mine); err != nil || !mine {
		return err
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, lock) }()

	var oldest sql.NullTime
	if err := conn.QueryRowContext(ctx, `SELECT min(time) FROM tag_history`).Scan(&oldest); err != nil {
		return err
	}
	const slice = 10 * 24 * time.Hour
	for _, r := range fill {
		began := time.Now()
		if oldest.Valid {
			// Not the bucket that is still going on: once stored it would stay
			// as it is until it is over.
			end := began.UTC().Truncate(r.bucket)
			for from := oldest.Time.UTC().Truncate(24 * time.Hour); from.Before(end); from = from.Add(slice) {
				progress(r.view + " from " + from.Format(time.DateOnly))
				to := from.Add(slice)
				if to.After(end) {
					to = end
				}
				if err := RefreshRollup(ctx, connExecer{conn}, r.view, from, to); err != nil {
					return fmt.Errorf("%s: %w", r.view, err)
				}
			}
		}
		if _, err := conn.ExecContext(ctx, fmt.Sprintf(`SELECT add_continuous_aggregate_policy('%s', start_offset => INTERVAL '%s',
			end_offset => INTERVAL '%s', schedule_interval => INTERVAL '%s', if_not_exists => TRUE)`,
			r.view, r.start, r.end, r.every)); err != nil {
			return fmt.Errorf("%s: %w", r.view, err)
		}
		if _, err := conn.ExecContext(ctx, `
			SELECT alter_job(j.job_id, config => j.config || jsonb_build_object('buckets_per_batch', $2::int))
			FROM timescaledb_information.continuous_aggregates ca
			JOIN timescaledb_information.jobs j ON j.proc_name = 'policy_refresh_continuous_aggregate'
			 AND j.hypertable_name IN (ca.view_name, ca.materialization_hypertable_name)
			WHERE ca.view_name = $1`, r.view, batch(r.view)); err != nil {
			log.Printf("[HISTORIAN] %s is refreshed in small steps: %v", r.view, err)
		}
		if d := time.Since(began); oldest.Valid && d > time.Second {
			log.Printf("[HISTORIAN] %s filled in %s", r.view, d.Round(time.Second))
		}
	}
	if days, err := HistorianRetentionDays(ctx, connExecer{conn}); err == nil {
		applyRefreshWindows(ctx, connExecer{conn}, days)
	}
	return compressMinutes(ctx, connExecer{conn})
}
