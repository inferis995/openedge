package history

import (
	"context"
	"testing"
	"time"
)

// A tag sampled every second, inside the band for the first forty minutes of
// each hour: the time is right to the minute whichever the source is.
func TestTimeInBand(t *testing.T) {
	f := testStore(t)
	d := testNow.Add(-48 * time.Hour).Truncate(24 * time.Hour)
	f.h.Exec(`INSERT INTO tag_history (time, tag_id, value) SELECT $1::timestamptz + i * interval '1 second', 1,
		CASE WHEN i % 3600 < 2400 THEN 5 ELSE 50 END FROM generate_series(0, 6 * 3600) i`, d)
	f.h.Refresh()
	tags := []*Tag{f.tag(1), f.tag(2)}
	windows := []Window{{d, d.Add(2 * time.Hour)}, {d.Add(time.Hour), d.Add(6 * time.Hour)}}
	in := map[int]Band{1: {0, 10}}
	for name, rows := range map[string]int64{"from the readings": 1_000_000, "from the minutes": 1000} {
		out, err := f.TimeInBand(context.Background(), tags, windows, in, rows)
		if err != nil {
			t.Fatal(err)
		}
		for j, hours := range []int64{2, 5} {
			b := &out[0][j]
			if b.GoodMs != hours*msPerHour {
				t.Errorf("%s: known for %d ms", name, b.GoodMs)
			}
			if off := b.InMs - hours*40*60_000; off < -hours*60_000 || off > hours*60_000 {
				t.Errorf("%s: %d ms in the band in %d hours", name, b.InMs, hours)
			}
			if out[1][j].GoodMs != 0 {
				t.Errorf("%s: a tag without readings is known", name)
			}
		}
	}
	if _, err := f.TimeInBand(context.Background(), tags, []Window{{d, d}}, in, 1); err == nil {
		t.Error("a window of no length")
	}
	if out, err := f.TimeInBand(context.Background(), tags, nil, in, 1); err != nil || len(out) != 2 || out[0] != nil {
		t.Errorf("no windows: %v %v", out, err)
	}
}
