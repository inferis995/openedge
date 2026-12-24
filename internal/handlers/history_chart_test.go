package handlers

import (
	"context"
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
