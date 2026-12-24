package handlers

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestTheBucketFollowsTheChartWidth(t *testing.T) {
	t0 := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		span   time.Duration
		points int
		want   time.Duration
		table  string
	}{
		{time.Hour, 1000, 5 * time.Second, "tag_history"},         // 3.6 s → 5 s, raw
		{24 * time.Hour, 1000, 2 * time.Minute, "tag_history_1m"}, // 86.4 s → 2 min (was: 24 hourly averages)
		{30 * 24 * time.Hour, 1000, time.Hour, "tag_history_1h"},  // 43 min → 1 h (was: 30 daily averages)
		{365 * 24 * time.Hour, 300, 2 * 24 * time.Hour, "tag_history_1d"},
	}
	for _, c := range cases {
		b := chartBucket(t0, t0.Add(c.span), c.points)
		if b != c.want {
			t.Errorf("%v over %d points: bucket %v, want %v", c.span, c.points, b, c.want)
		}
		if table, _ := aggregateSource(b); table != c.table {
			t.Errorf("%v buckets read %s, want %s", b, table, c.table)
		}
	}
}

// A tag that was offline when the range starts has one marker, before it: the
// chart starts with a gap, not with the value from before the outage.
func TestTheChartStartsFromTheStateOfTheTag(t *testing.T) {
	db := zonesDB(t)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `CREATE TABLE tag_history (time TIMESTAMPTZ, tag_id INT, value FLOAT8, source TEXT)`); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Truncate(time.Hour)
	if _, err := db.ExecContext(ctx, `INSERT INTO tag_history VALUES
		($1::timestamptz - INTERVAL '3 hours', 1, 20, 'mqtt'), ($1::timestamptz - INTERVAL '2 hours', 1, NULL, 'offline'),
		($1::timestamptz - INTERVAL '3 hours', 2, NULL, 'offline'), ($1::timestamptz - INTERVAL '2 hours', 2, 21, 'mqtt')`, start); err != nil {
		t.Fatal(err)
	}
	h := NewHistoryHandler(db)
	if p, err := h.getSeedValue(1, start); err != nil || p == nil || p.Value != nil || p.Quality != QualityBad {
		t.Errorf("a tag offline at the start: %+v %v", p, err)
	}
	if p, err := h.getSeedValue(2, start); err != nil || p == nil || p.Value == nil || *p.Value != 21 || p.Quality != QualityGood {
		t.Errorf("a tag read at the start: %+v %v", p, err)
	}
	if p, err := h.getSeedValue(3, start); err != nil || p != nil {
		t.Errorf("a tag never heard of: %+v %v", p, err)
	}
}

// An outage is one row with no value, where it began. Between points drawn an
// interval at a time it still is a gap, whether or not the interval it began in
// also has values.
func TestAnOutageIsAGapHoweverWideTheIntervals(t *testing.T) {
	db := zonesDB(t)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `CREATE TABLE tag_history (time TIMESTAMPTZ, tag_id INT, value FLOAT8, source TEXT)`); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	// A value a minute; none from 1:05 to 1:45, and off again at 2:35.
	if _, err := db.ExecContext(ctx, `INSERT INTO tag_history
		SELECT ts, 1, 20, 'mqtt' FROM generate_series($1::timestamptz, $1::timestamptz + INTERVAL '154 minutes', INTERVAL '1 minute') ts
			WHERE ts < $1::timestamptz + INTERVAL '65 minutes' OR ts >= $1::timestamptz + INTERVAL '105 minutes'
		UNION ALL SELECT $1::timestamptz + m * INTERVAL '1 minute', 1, NULL, 'offline' FROM unnest(ARRAY[65, 155]) m`, start); err != nil {
		t.Fatal(err)
	}
	h := NewHistoryHandler(db)
	points, err := h.bucketsFromRaw(ctx, 1, start, start.Add(3*time.Hour), 10*time.Minute, "avg")
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, p := range points {
		minute := time.UnixMilli(p.Timestamp).Sub(start).Minutes()
		if p.Value == nil {
			got += fmt.Sprintf("[%.0f] ", minute)
		} else {
			got += fmt.Sprintf("%.0f ", minute)
		}
	}
	if want := "0 10 20 30 40 50 60 [70] 100 110 120 130 140 150 [160] "; got != want {
		t.Errorf("points at %s, want %s (gaps in brackets)", got, want)
	}
}
