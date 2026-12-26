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
				// 5: 50 for a day, 90 for half a minute, then the gateway away for
				// two days and 0 since: a value of no worth does not last until the
				// next one, nor does the one before it.
				`INSERT INTO tag_history (time, tag_id, value) SELECT now() - interval '3 days' + i * interval '10 minutes', 5, 50 FROM generate_series(0, 143) i`,
				`INSERT INTO tag_history (time, tag_id, value) VALUES (date_trunc('minute', now()) - interval '2 days' + interval '1 second', 5, 90)`,
				`INSERT INTO tag_history (time, tag_id, quality) VALUES (date_trunc('minute', now()) - interval '2 days' + interval '31 seconds', 5, 2)`,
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

// The machines with the most alarms are the ones that need a band.
func TestATagWithManyAlarmsGetsItsBand(t *testing.T) {
	db := bandsDatabase(t, false)
	limit := tagBandsTimeout
	tagBandsTimeout = 5 * time.Second
	t.Cleanup(func() { tagBandsTimeout = limit })
	mustExec(t, db,
		// Twenty days, a reading every 10 s; an alarm of a minute every 10,
		// with the value at 0, and one open now.
		`INSERT INTO tag_history (time, tag_id, value) SELECT now() - i * interval '10 seconds', 1, CASE WHEN i % 60 < 6 THEN 0 ELSE 10 END FROM generate_series(60, 172800) i`,
		`INSERT INTO tag_history (time, tag_id, value) SELECT now() - i * interval '1 second', 1, 0 FROM generate_series(1, 200) i`,
		`INSERT INTO alarm_events SELECT 1, now() - i * interval '10 minutes' - interval '55 seconds', now() - i * interval '10 minutes' + interval '1 second' FROM generate_series(1, 2880) i`,
		`INSERT INTO alarm_events VALUES (1, now() - interval '5 minutes', NULL)`,
		// Cleared before it was raised, by a clock that was set back: no time at all.
		`INSERT INTO alarm_events VALUES (1, now(), now() - interval '1 day')`)
	began := time.Now()
	if err := learnTagBands(context.Background(), db, map[int]time.Time{}, false); err != nil {
		t.Fatal(err)
	}
	t.Logf("learned in %s", time.Since(began))
	var low float64
	if err := db.QueryRowContext(t.Context(), `SELECT band_low FROM tag_bands WHERE tag_id = 1`).Scan(&low); err != nil || low < 9 {
		t.Fatalf("band from %g (%v)", low, err)
	}
}
