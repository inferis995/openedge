package main

import (
	"context"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/utility"
)

// listeningFor is a server that has heard the plant for d.
func listeningFor(d time.Duration) *hearing {
	h := &hearing{}
	h.note(true)
	h.since = h.since.Add(-d)
	return h
}

// A gateway watched for five minutes of silence, with a history that stores
// a steady value again after ten.
func TestAGatewayIsSilentWhenNothingArrives(t *testing.T) {
	d := historytest.New(t)
	d.Exec(`ALTER TABLE gateways ADD connection_config JSONB NOT NULL DEFAULT '{"stale_after_minutes": 5}', ADD health_status TEXT,
		ADD health_reported_at TIMESTAMPTZ, ADD created_at TIMESTAMPTZ NOT NULL DEFAULT now() - INTERVAL '1 year'`)
	now := time.Now()
	d.Put(1, now.Add(-9*time.Minute), 5)

	kept, was := arrivals, plant
	t.Cleanup(func() { arrivals, plant = kept, was })
	status := func() (got string) {
		t.Helper()
		handleGatewayHealthUpdate("sys/health/1/1", []byte("online"), nil, d.DB)
		if err := d.QueryRowContext(context.Background(), `SELECT health_status FROM gateways WHERE id = 1`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, c := range []struct {
		what    string
		arrived bool
		listens time.Duration
		prepare string
		want    string
	}{
		{"a steady value arrives", true, time.Hour, ``, "online"},
		{"nobody remembers: the row vouches for its longest interval", false, time.Hour, ``, "online"},
		{"a shorter one, of the tag", false, time.Hour, `UPDATE tags SET historize_max_interval_s = 60 WHERE id = 1`, "offline"},
		{"still so after a restart", false, time.Second, ``, "offline"},
		{"it speaks again", true, time.Second, ``, "online"},
		{"just started: nothing heard yet", false, time.Second, ``, "online"},
		{"a whole window without hearing it", false, 6 * time.Minute, ``, "offline"},
		{"the longest interval of the installation", false, time.Hour,
			`UPDATE tags SET historize_max_interval_s = NULL; UPDATE gateways SET health_status = 'online';
			 INSERT INTO global_settings (key, value) VALUES ('historian_max_interval_s', '60')`, "offline"},
		{"held values are not readings", false, time.Hour,
			`INSERT INTO tag_history (time, tag_id, value, quality, source) VALUES (now(), 2, 5, 1, 'held')`, "offline"},
		{"a text is one", false, time.Hour,
			`INSERT INTO tag_history (time, tag_id, text_value, source) VALUES (now(), 5, 'ACME', 'mqtt')`, "online"},
		{"a new gateway", false, time.Hour, `TRUNCATE tag_history; UPDATE gateways SET created_at = now() - INTERVAL '4 minutes'`, "online"},
		{"not so new", false, time.Hour, `UPDATE gateways SET created_at = now() - INTERVAL '6 minutes'`, "offline"},
		{"not watched", false, time.Hour, `UPDATE gateways SET connection_config = '{}'`, "online"},
	} {
		if c.prepare != "" {
			d.Exec(c.prepare)
		}
		arrivals, plant = &utility.ArrivalTracker{}, listeningFor(c.listens)
		if c.arrived {
			arrivals.Observe(1, 0, true)
		}
		if got := status(); got != c.want {
			t.Errorf("%s: %s, want %s", c.what, got, c.want)
		}
	}
}

// Known, and long ago: the history has nothing to add.
func TestTheLastArrivalCountsBeforeTheHistory(t *testing.T) {
	d := historytest.New(t)
	d.Exec(`ALTER TABLE gateways ADD connection_config JSONB NOT NULL DEFAULT '{"stale_after_minutes": 5}', ADD health_status TEXT,
		ADD created_at TIMESTAMPTZ NOT NULL DEFAULT now() - INTERVAL '1 year'`)
	d.Put(1, time.Now().Add(-9*time.Minute), 5)
	heard := func(ago time.Duration) func(int) time.Time {
		return func(id int) time.Time {
			if id != 2 {
				return time.Time{}
			}
			return time.Now().Add(-ago)
		}
	}
	for ago, want := range map[time.Duration]bool{time.Minute: false, 9 * time.Minute: true} {
		if silent, err := silentGateway(context.Background(), d.DB, 1, heard(ago), listeningFor(time.Hour)); err != nil || silent != want {
			t.Errorf("last heard %s ago: silent %v, %v", ago, silent, err)
		}
	}
}
