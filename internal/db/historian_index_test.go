package db

import (
	"context"
	"testing"
)

// Every chunk of the history, from before the upgrade and from after it, finds
// a tag's last values through an index on (tag_id, time), and has no index on
// the time beside its primary key.
func TestHistoryIndexesReachEveryChunk(t *testing.T) {
	db := timescaleTestDB(t)
	ctx := context.Background()
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	drop := `DROP TABLE IF EXISTS tag_history, system_events, alarm_events, alarm_definitions, tags, gateways CASCADE`
	for _, q := range []string{
		drop,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT)`,
		`INSERT INTO tags (gateway_id) VALUES (1)`,
		`CREATE TABLE tag_history (id BIGSERIAL, time TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			tag_id INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE, value DOUBLE PRECISION, source VARCHAR(20), PRIMARY KEY (time, id))`,
		`SELECT create_hypertable('tag_history', 'time', chunk_time_interval => INTERVAL '1 day')`,
		// As an earlier release left it.
		`CREATE INDEX idx_tag_history_tag_time ON tag_history (tag_id, time DESC)`,
		`CREATE INDEX idx_tag_history_time ON tag_history (time DESC)`,
		`CREATE INDEX idx_tag_history_tag_id ON tag_history (tag_id, time DESC)`,
		`INSERT INTO tag_history (time, tag_id, value) VALUES (now() - INTERVAL '3 days', 1, 1)`,
	} {
		exec(q)
	}
	t.Cleanup(func() { exec(drop) })

	migrateHistorian(ctx, db)
	exec(`INSERT INTO tag_history (time, tag_id, value) VALUES (now(), 1, 2)`)

	rows, err := db.QueryContext(ctx, `
		SELECT c.chunk_name,
		       count(*) FILTER (WHERE pg_get_indexdef(i.indexrelid) LIKE '%(tag_id, "time" DESC)'),
		       count(*) FILTER (WHERE pg_get_indexdef(i.indexrelid) LIKE '%("time" DESC)')
		FROM timescaledb_information.chunks c
		LEFT JOIN pg_index i ON i.indrelid = format('%I.%I', c.chunk_schema, c.chunk_name)::regclass
		WHERE c.hypertable_name = 'tag_history'
		GROUP BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	chunks := 0
	for rows.Next() {
		var name string
		var byTag, byTime int
		if err := rows.Scan(&name, &byTag, &byTime); err != nil {
			t.Fatal(err)
		}
		chunks++
		if byTag == 0 || byTime != 0 {
			t.Errorf("%s: %d indexes on (tag_id, time), want one; %d on the time alone, want none", name, byTag, byTime)
		}
	}
	if err := rows.Err(); err != nil || chunks != 2 {
		t.Fatalf("%d chunks, want 2 (%v)", chunks, err)
	}
}
