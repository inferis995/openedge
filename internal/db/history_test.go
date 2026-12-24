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
	if err := admin.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'timescaledb')`).Scan(&timescale); err != nil || !timescale {
		t.Skipf("no TimescaleDB (%v)", err)
	}
	schema := fmt.Sprintf("history_test_%d", time.Now().UnixNano())
	if _, err := admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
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

// A database with the rollups of an older release gets the new ones, filled
// from the oldest reading, and a second start has nothing left to do.
func TestRollupsAreMadeAgain(t *testing.T) {
	db := historySchema(t)
	ctx := context.Background()
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY)`,
		`CREATE TABLE global_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, description TEXT)`,
		`CREATE TABLE tag_history (id BIGSERIAL, time TIMESTAMPTZ NOT NULL, tag_id INT NOT NULL, value FLOAT8, source TEXT, PRIMARY KEY (time, id))`,
		`SELECT create_hypertable('tag_history', 'time', chunk_time_interval => INTERVAL '1 day')`,
		`ALTER TABLE tag_history SET (timescaledb.compress, timescaledb.compress_segmentby = 'tag_id', timescaledb.compress_orderby = 'time DESC')`,
		// 25 days, one reading an hour, the last one of each day bad.
		`INSERT INTO tag_history (time, tag_id, value)
			SELECT t, 1, CASE WHEN extract(hour FROM t AT TIME ZONE 'UTC') = 23 THEN NULL ELSE extract(hour FROM t AT TIME ZONE 'UTC') END
			FROM generate_series(date_trunc('day', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' - INTERVAL '25 days', now(), INTERVAL '1 hour') t`,
		`SELECT count(compress_chunk(c)) FROM show_chunks('tag_history', older_than => INTERVAL '5 days') c`,
		`CREATE MATERIALIZED VIEW tag_history_1h WITH (timescaledb.continuous) AS
			SELECT time_bucket('1 hour', time) AS bucket, tag_id, AVG(value) AS avg_value, 0 AS quality FROM tag_history GROUP BY 1, 2`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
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

	deadline := time.Now().Add(30 * time.Second)
	for {
		fill, err := migrateRollups(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		if len(fill) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still to be filled after 30 s: %v", fill)
		}
		time.Sleep(100 * time.Millisecond)
	}
	day("once they are filled")
	var buckets int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM tag_history_1h`).Scan(&buckets); err != nil || buckets < 25*24 {
		t.Fatalf("%d hours in the 1-hour rollup (%v)", buckets, err)
	}
}
