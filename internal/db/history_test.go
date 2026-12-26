package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// historySchema is a schema of its own with the base tables, on TimescaleDB
// (skipped without it).
func historySchema(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	var timescale bool
	if err = admin.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'timescaledb')`).Scan(&timescale); err != nil || !timescale {
		t.Skipf("no TimescaleDB (%v)", err)
	}
	schema := fmt.Sprintf("history_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`) })
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := sql.Open("postgres", dsn+sep+"search_path="+schema+",public")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// oldReadings is an installation of 25 days without rollups: one reading an
// hour, the last one of each day bad, the older days compressed.
func oldReadings(t *testing.T) *sql.DB {
	t.Helper()
	db := historySchema(t)
	ctx := context.Background()
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY)`,
		`CREATE TABLE global_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, description TEXT)`,
		`CREATE TABLE tag_history (id BIGSERIAL, time TIMESTAMPTZ NOT NULL, tag_id INT NOT NULL, value FLOAT8, source TEXT, PRIMARY KEY (time, id))`,
		`SELECT create_hypertable('tag_history', 'time', chunk_time_interval => INTERVAL '1 day')`,
		`ALTER TABLE tag_history SET (timescaledb.compress, timescaledb.compress_segmentby = 'tag_id', timescaledb.compress_orderby = 'time DESC')`,
		`INSERT INTO tag_history (time, tag_id, value)
			SELECT t, 1, CASE WHEN extract(hour FROM t AT TIME ZONE 'UTC') = 23 THEN NULL ELSE extract(hour FROM t AT TIME ZONE 'UTC') END
			FROM generate_series(date_trunc('day', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' - INTERVAL '25 days', now(), INTERVAL '1 hour') t`,
		`SELECT count(compress_chunk(c)) FROM show_chunks('tag_history', older_than => INTERVAL '5 days') c`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

// filled waits until there is no rollup left to fill.
func filled(t *testing.T, db *sql.DB) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		fill, err := migrateRollups(context.Background(), db)
		if err != nil {
			t.Fatal(err)
		}
		if len(fill) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("still to be filled after 30 s: %v", fill)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// A database with the rollups of an older release gets the new ones, filled
// from the oldest reading, and a second start has nothing left to do.
func TestRollupsAreMadeAgain(t *testing.T) {
	db := oldReadings(t)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `CREATE MATERIALIZED VIEW tag_history_1h WITH (timescaledb.continuous) AS
		SELECT time_bucket('1 hour', time) AS bucket, tag_id, AVG(value) AS avg_value, 0 AS quality FROM tag_history GROUP BY 1, 2`); err != nil {
		t.Fatal(err)
	}

	MigrateHistory(ctx, db)

	// One whole day, 20 days ago: 23 good readings, 0 to 22, and a bad one.
	day := func(when string) {
		t.Helper()
		var n, good int
		var first, sumSq float64
		var last sql.NullFloat64
		var span float64
		if err := db.QueryRowContext(ctx, `
			SELECT sample_count, good_count, first_value, last_value, sum_sq, extract(epoch FROM last_time - first_time)
			FROM tag_history_1d WHERE tag_id = 1 AND bucket = date_trunc('day', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' - INTERVAL '20 days'`).
			Scan(&n, &good, &first, &last, &sumSq, &span); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if n != 24 || good != 23 || first != 0 || last.Valid || sumSq != 3795 || span != 23*3600 {
			t.Fatalf("%s: %d readings, %d good, first %v, last %v, squares %v, over %v s", when, n, good, first, last, sumSq, span)
		}
	}
	day("while they are being filled")

	filled(t, db)
	day("once they are filled")
	readings := func(view string) (n int) {
		t.Helper()
		if err := db.QueryRowContext(ctx, `SELECT sum(sample_count) FROM `+view).Scan(&n); err != nil {
			t.Fatalf("%s: %v", view, err)
		}
		return n
	}
	for _, r := range rollups {
		before := readings(r.view)
		if _, err := db.ExecContext(ctx, `INSERT INTO tag_history (time, tag_id, value) VALUES (now(), 1, 1)`); err != nil {
			t.Fatal(err)
		}
		if n := readings(r.view); n != before+1 {
			t.Errorf("%s: %d readings, and %d after one more in the bucket that is going on", r.view, before, n)
		}
	}
	var buckets int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM tag_history_1h`).Scan(&buckets); err != nil || buckets < 25*24 {
		t.Fatalf("%d hours in the 1-hour rollup (%v)", buckets, err)
	}
}

// The minutes are compressed after a week, also where they were there before
// this was done, and what arrives later than that is in them all the same.
func TestLateReadingsReachTheCompressedMinutes(t *testing.T) {
	db := oldReadings(t)
	ctx := context.Background()
	number := func(q string) (n float64) {
		t.Helper()
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	const (
		policies = `SELECT count(*) FROM timescaledb_information.jobs
			WHERE hypertable_schema = current_schema() AND hypertable_name = 'tag_history_1m' AND proc_name = 'policy_compression'`
		compressed = `SELECT count(*) FROM timescaledb_information.chunks c JOIN timescaledb_information.continuous_aggregates ca
			ON c.hypertable_name = ca.materialization_hypertable_name
			WHERE ca.view_name = 'tag_history_1m' AND ca.view_schema = current_schema() AND c.is_compressed`
		minutes = `SELECT count(*) FROM tag_history_1m`
		late    = `SELECT COALESCE(sum(sum_sq), 0) FROM tag_history_1m WHERE tag_id = 2`
	)
	compress := func() {
		t.Helper()
		var err error
		for range 50 { // again when the policy is at it
			if _, err = db.ExecContext(ctx, `SELECT count(compress_chunk(c)) FROM show_chunks('tag_history_1m', older_than => INTERVAL '7 days') c`); err == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal(err)
	}

	MigrateHistory(ctx, db)
	filled(t, db)
	for deadline := time.Now().Add(10 * time.Second); number(policies) != 1; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the minutes are not compressed on an installation that had none")
		}
	}
	had := number(minutes)
	compress()
	if number(compressed) == 0 || number(minutes) != had {
		t.Fatalf("%v chunks compressed, %v minutes of %v", number(compressed), number(minutes), had)
	}

	for _, q := range []string{
		// An edge box that was cut off: two days of readings, two weeks late,
		// and one more in a minute that has one.
		`INSERT INTO tag_history (time, tag_id, value) SELECT date_trunc('hour', now()) - make_interval(days => 14, mins => m), 2, 3 FROM generate_series(0, 2879) m`,
		`INSERT INTO tag_history (time, tag_id, value) SELECT date_trunc('day', now(), 'UTC') - INTERVAL '14 days' + INTERVAL '10 seconds', 1, 100`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string) {
		t.Helper()
		if n, sq := number(minutes), number(late); n != had+2880 || sq != 2880*9 {
			t.Errorf("%s: %v minutes, want %v; squares of the late ones %v, want %v", when, n, had+2880, sq, 2880*9)
		}
		if n := number(`SELECT sample_count FROM tag_history_1m WHERE tag_id = 1 AND bucket = date_trunc('day', now(), 'UTC') - INTERVAL '14 days'`); n != 2 {
			t.Errorf("%s: %v readings in the minute that got another, want 2", when, n)
		}
	}
	if err := RefreshRollup(ctx, db, "tag_history_1m", time.Now().Add(-lateDays*24*time.Hour), time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	check("computed again")
	compress()
	check("compressed again")

	// A database that has the rollup and not the compression.
	for _, q := range []string{
		`SELECT remove_compression_policy('tag_history_1m')`,
		`SELECT count(decompress_chunk(c, true)) FROM show_chunks('tag_history_1m') c`,
		`ALTER MATERIALIZED VIEW tag_history_1m SET (timescaledb.compress = false)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	MigrateHistory(ctx, db)
	if n := number(policies); n != 1 {
		t.Fatalf("%v compression policies where the rollup was already there", n)
	}
	if _, err := db.ExecContext(ctx, `SELECT remove_compression_policy('tag_history_1m')`); err != nil {
		t.Fatal(err)
	}
	MigrateHistory(ctx, db)
	if n := number(policies); n != 0 {
		t.Fatal("a policy an administrator took away is back")
	}
}
