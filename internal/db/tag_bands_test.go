package db

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// bandsDatabase has the tables the bands are learned from, with the rollups
// or without them, and six tags.
func bandsDatabase(t *testing.T, timescale bool) *sql.DB {
	t.Helper()
	db, _ := testDatabase(t)
	mustExec(t, db,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, data_type TEXT)`,
		`CREATE TABLE global_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, description TEXT)`,
		`CREATE TABLE tag_history (id BIGSERIAL, time TIMESTAMPTZ NOT NULL, tag_id INT NOT NULL, value FLOAT8, source TEXT, PRIMARY KEY (time, id))`,
		`CREATE TABLE alarm_events (tag_id INT, trigger_time TIMESTAMPTZ, clear_time TIMESTAMPTZ)`,
		`INSERT INTO tags (data_type) VALUES ('REAL'), ('REAL'), ('REAL'), ('DINT'), ('REAL'), ('STRING')`,
		tagBandsTable)
	if timescale {
		if _, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS timescaledb`); err != nil {
			t.Skipf("no TimescaleDB: %v", err)
		}
		mustExec(t, db, `SELECT create_hypertable('tag_history', 'time')`)
	}
	MigrateHistory(context.Background(), db)
	return db
}

func TestTagBandsAreLearnedPerTag(t *testing.T) {
	for name, timescale := range map[string]bool{"by the reading": false, "by the minute": true} {
		t.Run(name, func(t *testing.T) {
			db := bandsDatabase(t, timescale)
			mustExec(t, db,
				// 1: 10 to 11, and a day in alarm at 0.
				`INSERT INTO tag_history (time, tag_id, value) SELECT now() - i * interval '1 minute', 1, 10 + (i % 11) / 10.0 FROM generate_series(1, 2880) i`,
				`INSERT INTO tag_history (time, tag_id, value) SELECT now() - interval '3 days' - i * interval '1 minute', 1, 0 FROM generate_series(1, 1000) i`,
				`INSERT INTO alarm_events VALUES (1, now() - interval '4 days', now() - interval '2 days')`,
				// 2: too little.
				`INSERT INTO tag_history (time, tag_id, value) SELECT now() - i * interval '1 hour', 2, 5 FROM generate_series(1, 10) i`,
				// 3: stored when it changes. At 5 for ten days but for one hour in
				// which it swings from 0 to 100, which is where its readings are.
				`INSERT INTO tag_history (time, tag_id, value) VALUES (now() - interval '10 days', 3, 5), (now() - interval '3 days', 3, 5)`,
				`INSERT INTO tag_history (time, tag_id, value) SELECT now() - interval '3 days 1 hour' + i * interval '30 seconds', 3, 100 * (i / 2 % 2) FROM generate_series(1, 118) i`,
				// 4: a counter, which had a band from before.
				`INSERT INTO tag_history (time, tag_id, value) SELECT now() - interval '20 hours' + i * interval '1 minute', 4, i FROM generate_series(1, 1000) i`,
				`INSERT INTO tag_bands (tag_id, band_low, band_high, learned_at) VALUES (4, 0, 1, now() - interval '2 days')`,
				// 5: 50 for a day, then the gateway away for two and 0 since: a value
				// of no worth does not last until the next one.
				`INSERT INTO tag_history (time, tag_id, value) SELECT now() - interval '3 days' + i * interval '10 minutes', 5, 50 FROM generate_series(0, 143) i`,
				`INSERT INTO tag_history (time, tag_id, quality) VALUES (now() - interval '2 days', 5, 2)`,
				`INSERT INTO tag_history (time, tag_id, value) VALUES (now() - interval '1 minute', 5, 0)`)
			if timescale {
				mustExec(t, db, `CALL refresh_continuous_aggregate('tag_history_1m', NULL, NULL)`)
			}
			if err := learnTagBands(context.Background(), db, map[int]time.Time{}, false); err != nil {
				t.Fatal(err)
			}
			rows, err := db.QueryContext(t.Context(), `SELECT tag_id, band_low, band_high FROM tag_bands ORDER BY 1`)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			got := map[int][2]float64{}
			for rows.Next() {
				var id int
				var low, high float64
				if err := rows.Scan(&id, &low, &high); err != nil {
					t.Fatal(err)
				}
				got[id] = [2]float64{low, high}
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			for id, want := range map[int][2]float64{1: {9.475, 11.525}, 3: {4.7, 5.3}, 5: {47.5, 52.5}} {
				b, ok := got[id]
				if !ok || b[0] < want[0]-0.15 || b[0] > want[0]+0.15 || b[1] < want[1]-0.15 || b[1] > want[1]+0.15 {
					t.Errorf("tag %d: band %v (%v), want %v", id, b, ok, want)
				}
			}
			if len(got) != 3 {
				t.Errorf("bands of %d tags, want 3: %v", len(got), got)
			}
		})
	}
}
