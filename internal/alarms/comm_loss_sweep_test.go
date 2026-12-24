package alarms

import (
	"context"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

// Silence is judged by when readings arrive: a value that does not change is
// not stored, and a tag may not be stored at all.
func TestSilenceIsNotWhatWasNotStored(t *testing.T) {
	d := historytest.New(t)
	d.Exec(`CREATE TABLE alarm_definitions (id SERIAL PRIMARY KEY, tag_id INT, alarm_type TEXT, severity TEXT DEFAULT 'warning', message TEXT, delay_seconds INT, enabled BOOL)`)
	d.Exec(`CREATE TABLE alarm_events (id SERIAL, tag_id INT, definition_id INT, status TEXT, alarm_type TEXT, severity TEXT, message TEXT,
		value_at_trigger FLOAT8, trigger_time TIMESTAMPTZ, clear_time TIMESTAMPTZ)`)
	d.Exec(`UPDATE tags SET created_at = now() - INTERVAL '1 year'`)
	d.Exec(`INSERT INTO alarm_definitions (tag_id, alarm_type, delay_seconds, enabled) VALUES (1, 'comm_loss', 3600, true), (2, 'comm_loss', 3600, true),
		(3, 'comm_loss', 3600, true), (4, 'comm_loss', 3600, false), (5, 'comm_loss', 3600, NULL)`)
	now := time.Now()
	d.Put(1, now.Add(-8*time.Hour), 5) // does not change since: heard
	d.Put(2, now.Add(-2*time.Hour), 5) // silent, whatever was written when the link came back
	d.Exec(`INSERT INTO tag_history (time, tag_id, value, source) VALUES (now() - INTERVAL '1 minute', 2, 5, 'held')`)
	d.Put(3, now.Add(-2*time.Minute), 1) // nobody remembers, but it was stored
	heard := map[int]time.Time{1: now.Add(-time.Minute), 2: now.Add(-2 * time.Hour)}
	listening := time.Duration(0)
	open := func() (tags []int) {
		t.Helper()
		if err := commLossSweep(d.DB, func(id int) time.Time { return heard[id] }, func(d time.Duration) bool { return listening >= d }); err != nil {
			t.Fatal(err)
		}
		rows, err := d.QueryContext(context.Background(), `SELECT tag_id FROM alarm_events WHERE clear_time IS NULL ORDER BY tag_id`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			tags = append(tags, id)
		}
		return tags
	}
	// Just started, or the standby of a pair: it has not heard them because
	// it was not listening.
	listening = 59 * time.Minute
	if got := open(); len(got) != 0 {
		t.Fatalf("silent: %v, for a process that was not listening", got)
	}
	listening = time.Hour
	for range 2 { // the second time finds them open
		if got := open(); len(got) != 2 || got[0] != 2 || got[1] != 5 {
			t.Fatalf("silent: %v, not 2 and 5", got)
		}
	}
	listening = 0 // what is heard again is over in any case
	heard[2] = time.Now()
	if got := open(); len(got) != 1 || got[0] != 5 {
		t.Fatalf("silent: %v, not 5 alone", got)
	}
}
