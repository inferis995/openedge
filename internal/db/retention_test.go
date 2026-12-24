package db

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"
)

func TestShorterRetention(t *testing.T) {
	for _, c := range []struct {
		current, next int
		want          bool
	}{
		{365, 90, true}, {365, 365, false}, {365, 730, false},
		{365, 0, false}, // for ever deletes nothing
		{0, 3650, true}, // and is the longest window there is
		{0, 0, false},
	} {
		if got := ShorterRetention(c.current, c.next); got != c.want {
			t.Errorf("ShorterRetention(%d, %d) = %v", c.current, c.next, got)
		}
	}
}

// retentionDB is a TimescaleDB (OPENEDGE_TEST_DSN, skipped on a plain
// Postgres) holding a year of history and its rollups.
type retentionDB struct {
	*testing.T
	db  *sql.DB
	ctx context.Context
}

func newRetentionDB(t *testing.T) *retentionDB {
	t.Helper()
	r := &retentionDB{T: t, db: timescaleTestDB(t), ctx: context.Background()}
	db := r.db
	for _, q := range []string{
		`DROP MATERIALIZED VIEW IF EXISTS tag_history_1h`,
		`DROP MATERIALIZED VIEW IF EXISTS tag_history_1m`,
		`DROP TABLE IF EXISTS tag_history, global_settings CASCADE`,
		`CREATE TABLE global_settings (key TEXT PRIMARY KEY, value TEXT, description TEXT, updated_at TIMESTAMPTZ DEFAULT NOW())`,
		`CREATE TABLE tag_history (time TIMESTAMPTZ NOT NULL, tag_id INT, value DOUBLE PRECISION)`,
		`SELECT create_hypertable('tag_history', 'time')`,
		`CREATE MATERIALIZED VIEW tag_history_1m WITH (timescaledb.continuous) AS
			SELECT time_bucket('1 minute', time) AS bucket, tag_id, avg(value) FROM tag_history GROUP BY 1, 2 WITH NO DATA`,
		`CREATE MATERIALIZED VIEW tag_history_1h WITH (timescaledb.continuous) AS
			SELECT time_bucket('1 hour', time) AS bucket, tag_id, avg(value) FROM tag_history GROUP BY 1, 2 WITH NO DATA`,
		`INSERT INTO tag_history SELECT NOW() - (d || ' days')::interval, 1, d FROM generate_series(0, 359) d`,
	} {
		if _, err := db.ExecContext(r.ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(r.ctx, `DROP TABLE IF EXISTS tag_history, global_settings CASCADE`)
	})
	return r
}

// set stores the two settings ("" = missing).
func (r *retentionDB) set(historian, legacy string) {
	r.Helper()
	if _, err := r.db.ExecContext(r.ctx, `DELETE FROM global_settings`); err != nil {
		r.Fatal(err)
	}
	for k, v := range map[string]string{historianRetentionKey: historian, legacyRetentionKey: legacy} {
		if v == "" {
			continue
		}
		if _, err := r.db.ExecContext(r.ctx, `INSERT INTO global_settings (key, value) VALUES ($1, $2)`, k, v); err != nil {
			r.Fatal(err)
		}
	}
}

// startup applies the window as a service does when it starts.
func (r *retentionDB) startup() {
	r.Helper()
	if _, err := ApplyHistorianRetention(r.ctx, r.db); err != nil {
		r.Fatal(err)
	}
}

// check wants both settings and the three policies (days) as given.
func (r *retentionDB) check(what, setting string, raw, minute, hour int) {
	r.Helper()
	for _, k := range []string{historianRetentionKey, legacyRetentionKey} {
		var v string
		if err := r.db.QueryRowContext(r.ctx, `SELECT value FROM global_settings WHERE key = $1`, k).Scan(&v); err != nil || v != setting {
			r.Errorf("%s: %s = %q (%v), want %s", what, k, v, err, setting)
		}
	}
	for rel, want := range map[string]int{"tag_history": raw, "tag_history_1m": minute, "tag_history_1h": hour} {
		have, _, err := policyDays(r.ctx, r.db, rel)
		if err != nil || have != want {
			r.Errorf("%s: %s kept %d days (%v), want %d", what, rel, have, err, want)
		}
	}
}

// The whole life of the setting. A year of history is there; nothing but a
// window an administrator shortens may touch it.
func TestHistorianRetentionAgainstTimescale(t *testing.T) {
	r := newRetentionDB(t)

	// A database of an older release: the page's 90 beside the real 365.
	r.set("365", "90")
	if days, err := ApplyHistorianRetention(r.ctx, r.db); err != nil || days != 365 {
		t.Fatalf("start-up applied %d (%v)", days, err)
	}
	r.check("upgrade", "365", 365, 365, 1095)

	// Somebody had asked for more in the page: they keep it.
	r.set("365", "730")
	r.startup()
	r.check("longer legacy value", "730", 730, 730, 2190)

	// A restart changes nothing, a rollup's longer policy included.
	r.set("365", "365")
	r.startup()
	r.check("restart", "365", 365, 730, 2190)

	// An unreadable setting is not a reason to delete.
	r.set("un anno", "")
	if _, err := ApplyHistorianRetention(r.ctx, r.db); err == nil {
		t.Error("an unreadable window was applied")
	}
	if have, _, _ := policyDays(r.ctx, r.db, "tag_history"); have != 365 {
		t.Errorf("unreadable setting: tag_history kept %d days", have)
	}

	// All of that, and the year is still there.
	time.Sleep(3 * time.Second)
	rows := func() (n int) {
		if err := r.db.QueryRowContext(r.ctx, `SELECT count(*) FROM tag_history`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := rows(); n != 360 {
		t.Fatalf("%d of 360 days left after upgrades and restarts", n)
	}

	r.set("365", "365")
	if err := SetHistorianRetention(r.ctx, r.db, 0); err != nil {
		t.Fatal(err)
	}
	r.check("for ever", "0", 0, 0, 0)
	if err := SetHistorianRetention(r.ctx, r.db, 90); err != nil {
		t.Fatal(err)
	}
	r.check("shortened", "90", 90, 90, 270)
	if err := SetHistorianRetention(r.ctx, r.db, 3651); err == nil {
		t.Error("a window over the maximum was accepted")
	}
}

// A value that arrives days late, from an edge box that was cut off, reaches
// the rollups the charts read; and widening their refresh never costs a rollup
// the stretch whose samples the retention has deleted.
func TestLateValuesReachTheRollups(t *testing.T) {
	db := timescaleTestDB(t)
	ctx := context.Background()
	exec := func(q string, args ...interface{}) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	job := func(view string) (id int) {
		t.Helper()
		if err := db.QueryRowContext(ctx, `
			SELECT j.job_id FROM timescaledb_information.jobs j JOIN timescaledb_information.continuous_aggregates ca
			  ON j.hypertable_name IN (ca.view_name, ca.materialization_hypertable_name)
			WHERE ca.view_name = $1 AND j.proc_name = 'policy_refresh_continuous_aggregate'`, view).Scan(&id); err != nil {
			t.Fatalf("policy of %s: %v", view, err)
		}
		return id
	}
	buckets := func(view string, daysAgo int) (n int) {
		t.Helper()
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+view+`
			WHERE bucket >= date_trunc('day', now()) - make_interval(days => $1) AND bucket < date_trunc('day', now()) - make_interval(days => $1 - 1)`,
			daysAgo).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, q := range []string{
		`DROP TABLE IF EXISTS tag_history, global_settings CASCADE`,
		`CREATE TABLE global_settings (key TEXT PRIMARY KEY, value TEXT, description TEXT, updated_at TIMESTAMPTZ DEFAULT NOW())`,
		`CREATE TABLE tag_history (time TIMESTAMPTZ NOT NULL, tag_id INT, value DOUBLE PRECISION)`,
		`SELECT create_hypertable('tag_history', 'time', chunk_time_interval => INTERVAL '1 day')`,
		`INSERT INTO tag_history SELECT date_trunc('day', now()) - make_interval(days => d) + interval '3 hours', 1, d FROM generate_series(1, 60) d`,
	} {
		exec(q)
	}
	t.Cleanup(func() { exec(`DROP TABLE IF EXISTS tag_history, global_settings CASCADE`) })
	for _, a := range []struct{ view, bucket, start, end, every string }{
		{"tag_history_1m", "1 minute", "2 hours", "1 minute", "1 minute"},
		{"tag_history_1h", "1 hour", "1 day", "1 hour", "5 minutes"},
		{"tag_history_1d", "1 day", "7 days", "1 day", "1 hour"},
	} { // as migrations/20250308_schema.sql makes them
		exec(`CREATE MATERIALIZED VIEW ` + a.view + ` WITH (timescaledb.continuous) AS SELECT time_bucket('` + a.bucket +
			`', time) AS bucket, tag_id, avg(value) AS avg_value FROM tag_history GROUP BY 1, 2 WITH NO DATA`)
		exec(`CALL refresh_continuous_aggregate('` + a.view + `', NULL, now() - INTERVAL '1 day')`)
		exec(`SELECT add_continuous_aggregate_policy('` + a.view + `', start_offset => INTERVAL '` + a.start + `', end_offset => INTERVAL '` +
			a.end + `', schedule_interval => INTERVAL '` + a.every + `')`)
		// Run by the test, not when the scheduler feels like it.
		exec(`SELECT alter_job($1, scheduled => false)`, job(a.view))
	}

	if err := SetHistorianRetention(ctx, db, 365); err != nil {
		t.Fatal(err)
	}
	// Ten days late.
	exec(`INSERT INTO tag_history SELECT date_trunc('day', now()) - INTERVAL '10 days' + INTERVAL '12 hours' + make_interval(mins => m), 1, 7 FROM generate_series(0, 119) m`)
	for _, v := range []string{"tag_history_1m", "tag_history_1h", "tag_history_1d"} {
		exec(`CALL run_job($1)`, job(v))
	}
	if m, h := buckets("tag_history_1m", 10), buckets("tag_history_1h", 10); m != 121 || h != 3 {
		t.Errorf("120 minutes of late values: %d one-minute and %d one-hour buckets on that day, want 121 and 3", m, h)
	}
	var avg float64
	if err := db.QueryRowContext(ctx, `SELECT avg_value FROM tag_history_1d WHERE bucket = date_trunc('day', now()) - INTERVAL '10 days'`).Scan(&avg); err != nil || avg < 7 || avg > 7.1 {
		t.Errorf("the day's average is %v (%v), want that of the late values too", avg, err)
	}

	// Five days of samples: the older ones go, their hours and days stay,
	// also when the window is made longer again.
	for _, days := range []int{5, 365} {
		if err := SetHistorianRetention(ctx, db, days); err != nil {
			t.Fatal(err)
		}
		exec(`SELECT drop_chunks('tag_history', INTERVAL '5 days')`)
		for _, v := range []string{"tag_history_1h", "tag_history_1d"} {
			exec(`CALL run_job($1)`, job(v))
			if n := buckets(v, 10); n == 0 {
				t.Errorf("retention %d days: %s lost the day whose samples were deleted", days, v)
			}
		}
	}
}

// timescaleTestDB is the test server's database with TimescaleDB on; a plain
// Postgres skips.
func timescaleTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	var available bool
	if err := db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'timescaledb')`).Scan(&available); err != nil {
		t.Fatal(err)
	}
	if !available {
		t.Skip("this Postgres has no TimescaleDB")
	}
	if _, err := db.ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS timescaledb`); err != nil {
		t.Fatal(err)
	}
	return db
}
