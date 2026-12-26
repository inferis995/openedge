package main

import (
	"context"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/utility"
)

// A gateway with a stale window is silent when none of its tags has had a
// usable value within it, whatever the type of the tags and however seldom
// their values are stored.
func TestGatewaySilent(t *testing.T) {
	d := historytest.New(t)
	d.Exec(`ALTER TABLE gateways ADD connection_config JSONB, ADD created_at TIMESTAMPTZ DEFAULT now() - INTERVAL '1 day'`)
	d.Exec(`UPDATE gateways SET created_at = now() - INTERVAL '1 day'`)
	ask := func(what string, want bool) {
		t.Helper()
		_, silent, err := gatewaySilent(context.Background(), d.DB, nil, 1)
		if err != nil {
			t.Fatal(err)
		}
		if silent != want {
			t.Errorf("%s: silent %v, want %v", what, silent, want)
		}
	}
	now := time.Now()
	ask("without a window", false)
	d.Exec(`UPDATE gateways SET connection_config = '{"stale_after_minutes": 10}'`)
	ask("nothing ever came", true)
	d.Put(1, now.Add(-time.Hour), 5)
	d.Bad(1, now.Add(-time.Minute))
	d.Put(6, now, 1)                   // of the other gateway
	d.Put(2, now.Add(48*time.Hour), 1) // a clock that is wrong
	d.Exec(`INSERT INTO tag_history (time, tag_id, value, source) VALUES (now(), 1, 5, 'held')`)
	ask("nothing usable in the window", true)

	goodArrivals.Observe(3, now.UnixMilli())
	ask("a value that came and was not stored, being the same", false)
	goodArrivals = &utility.ArrivalTracker{}
	d.Exec(`DELETE FROM tag_history WHERE tag_id = 1`)
	d.Exec(`INSERT INTO tag_history (time, tag_id, text_value, source) VALUES (now(), 5, 'pane', 'mqtt')`)
	ask("only a text tag", false)

	d.Exec(`DELETE FROM tag_history`)
	d.Exec(`UPDATE gateways SET created_at = now()`)
	ask("a new gateway", false)
}
