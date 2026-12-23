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

// Against TimescaleDB (OPENEDGE_TEST_DSN, skipped on a plain Postgres): the
// whole life of the setting. A year of history is there; nothing but a window
// an administrator shortens may touch it.
func TestHistorianRetentionAgainstTimescale(t *testing.T) {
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
	for _, q := range []string{
		`CREATE EXTENSION IF NOT EXISTS timescaledb`,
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
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DROP TABLE IF EXISTS tag_history, global_settings CASCADE`)
	})
	set := func(historian, legacy string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, `DELETE FROM global_settings`); err != nil {
			t.Fatal(err)
		}
		for k, v := range map[string]string{historianRetentionKey: historian, legacyRetentionKey: legacy} {
			if v == "" {
				continue
			}
			if _, err := db.ExecContext(ctx, `INSERT INTO global_settings (key, value) VALUES ($1, $2)`, k, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	check := func(what string, setting string, raw, minute, hour int) {
		t.Helper()
		for _, k := range []string{historianRetentionKey, legacyRetentionKey} {
			var v string
			if err := db.QueryRowContext(ctx, `SELECT value FROM global_settings WHERE key = $1`, k).Scan(&v); err != nil || v != setting {
				t.Errorf("%s: %s = %q (%v), want %s", what, k, v, err, setting)
			}
		}
		for rel, want := range map[string]int{"tag_history": raw, "tag_history_1m": minute, "tag_history_1h": hour} {
			have, _, err := policyDays(ctx, db, rel)
			if err != nil || have != want {
				t.Errorf("%s: %s kept %d days (%v), want %d", what, rel, have, err, want)
			}
		}
	}

	// A database of an older release: the page's 90 beside the real 365.
	set("365", "90")
	if days, err := ApplyHistorianRetention(ctx, db); err != nil || days != 365 {
		t.Fatalf("start-up applied %d (%v)", days, err)
	}
	check("upgrade", "365", 365, 365, 1095)

	// Somebody had asked for more in the page: they keep it.
	set("365", "730")
	if _, err := ApplyHistorianRetention(ctx, db); err != nil {
		t.Fatal(err)
	}
	check("longer legacy value", "730", 730, 730, 2190)

	// A restart changes nothing, a rollup's longer policy included.
	set("365", "365")
	if _, err := ApplyHistorianRetention(ctx, db); err != nil {
		t.Fatal(err)
	}
	check("restart", "365", 365, 730, 2190)

	// An unreadable setting is not a reason to delete.
	set("un anno", "")
	if _, err := ApplyHistorianRetention(ctx, db); err == nil {
		t.Error("an unreadable window was applied")
	}
	if have, _, _ := policyDays(ctx, db, "tag_history"); have != 365 {
		t.Errorf("unreadable setting: tag_history kept %d days", have)
	}

	// All of that, and the year is still there.
	time.Sleep(3 * time.Second)
	rows := func() (n int) {
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM tag_history`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := rows(); n != 360 {
		t.Fatalf("%d of 360 days left after upgrades and restarts", n)
	}

	set("365", "365")
	if err := SetHistorianRetention(ctx, db, 0); err != nil {
		t.Fatal(err)
	}
	check("for ever", "0", 0, 0, 0)
	if err := SetHistorianRetention(ctx, db, 90); err != nil {
		t.Fatal(err)
	}
	check("shortened", "90", 90, 90, 270)
	if err := SetHistorianRetention(ctx, db, 3651); err == nil {
		t.Error("a window over the maximum was accepted")
	}
}
