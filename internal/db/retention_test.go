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
	db := timescaleTestDB(t)
	r := &retentionDB{T: t, db: db, ctx: context.Background()}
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
