package servicereport

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

func plant(t *testing.T) *historytest.DB {
	t.Helper()
	d := historytest.New(t)
	d.Exec(`ALTER TABLE gateways ADD COLUMN IF NOT EXISTS connection_config JSONB,
		ADD COLUMN IF NOT EXISTS scan_rate_ms INT NOT NULL DEFAULT 1000, ADD COLUMN IF NOT EXISTS enabled BOOL NOT NULL DEFAULT true,
		ADD COLUMN IF NOT EXISTS health_status TEXT, ADD COLUMN IF NOT EXISTS health_reported_at TIMESTAMPTZ,
		ADD COLUMN IF NOT EXISTS agent_version TEXT, ADD COLUMN IF NOT EXISTS created_at TIMESTAMPTZ NOT NULL DEFAULT now()`)
	d.Exec(`CREATE TABLE alarm_definitions (id SERIAL PRIMARY KEY, tag_id INT, enabled BOOL)`)
	d.Exec(`CREATE TABLE alarm_events (id SERIAL PRIMARY KEY, tag_id INT, alarm_type TEXT, severity TEXT, trigger_time TIMESTAMPTZ,
		clear_time TIMESTAMPTZ, ack_time TIMESTAMPTZ)`)
	d.Exec(`CREATE TABLE backup_audit (action TEXT, created_at TIMESTAMPTZ)`)
	return d
}

// An outage writes a row of its own in the history: it is not a sample, and a
// tag that had nothing else in the month had no data.
func TestTheSamplesAreTheGoodReadings(t *testing.T) {
	d := plant(t)
	month := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	d.Put(1, month.Add(8*time.Hour), 20)
	d.Bad(1, month.Add(9*time.Hour))
	d.Put(1, month.Add(10*time.Hour), 21)
	d.Bad(2, month.Add(9*time.Hour))
	d.Exec(`INSERT INTO tag_history (time, tag_id, text_value) VALUES ($1, 5, 'BLUE')`, month.Add(time.Hour))
	d.Put(6, month.Add(8*time.Hour), 1) // another organization's

	for _, x := range []struct {
		org, tags int
		samples   int64
	}{{1, 2, 3}, {2, 1, 1}, {0, 3, 4}} {
		r, err := Build(context.Background(), d.DB, x.org, month, month.AddDate(0, 1, 0))
		if err != nil {
			t.Fatal(err)
		}
		if r.History.Samples != x.samples || r.History.Tags != x.tags {
			t.Errorf("organization %d: %d samples of %d tags, want %d of %d", x.org, r.History.Samples, r.History.Tags, x.samples, x.tags)
		}
	}
}

// The report of the month under way, on the 11th at midnight: an interruption
// open since the 10th at midnight has lasted a day, of the ten there have been.
func TestTheMonthUnderWayStopsNow(t *testing.T) {
	d := plant(t)
	month := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	now := month.AddDate(0, 0, 10)
	d.Exec(`INSERT INTO alarm_events (tag_id, alarm_type, severity, trigger_time) VALUES (1, 'comm_loss', 'critical', $1)`, now.AddDate(0, 0, -1))

	r, err := buildAt(context.Background(), d.DB, 1, month, month.AddDate(0, 1, 0), now)
	if err != nil {
		t.Fatal(err)
	}
	if r.Service.Downtime != 24*time.Hour || math.Abs(r.Service.FleetAvailability-0.9) > 1e-9 {
		t.Errorf("down %s, available %.4f, want 24h and 0.9", r.Service.Downtime, r.Service.FleetAvailability)
	}
	var page strings.Builder
	if err = Render(&page, r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page.String(), "i dati arrivano al 11/08/2026 00:00") {
		t.Error("the page does not say where the figures stop")
	}

	over, err := buildAt(context.Background(), d.DB, 1, month, month.AddDate(0, 1, 0), month.AddDate(0, 2, 0))
	if err != nil {
		t.Fatal(err)
	}
	if over.Open() || over.Service.Downtime != 22*24*time.Hour {
		t.Errorf("of a month that is over: open %v, down %s", over.Open(), over.Service.Downtime)
	}
}
