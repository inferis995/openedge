package handlers

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
)

// Tags in error are those whose value now cannot be relied on, live or, for
// a tag that is not, as it was last stored.
func TestDashboardTagsInError(t *testing.T) {
	t.Setenv("OPENEDGE_OEE_OVERVIEW_TTL", "0")
	d := historytest.New(t)
	d.Exec(`ALTER TABLE gateways ADD connection_config JSONB, ADD enabled BOOL NOT NULL DEFAULT true`)
	d.Exec(`UPDATE gateways SET connection_config = '{"stale_after_minutes": 10}' WHERE id = 1`)
	now := time.Now()
	h := NewDashboardHandler(d.DB)
	store := &shadowStore{values: map[string]string{}}
	h.Redis = store
	live := func(tag, quality int, at time.Time) {
		store.values[fmt.Sprintf("tag_shadow:%d", tag)] = fmt.Sprintf(`{"tag_id":%d,"value":1,"quality":%d,"ts":%d,"source":"live"}`, tag, quality, at.UnixMilli())
	}
	check := func(what string, sc dashScope, want float64) {
		t.Helper()
		near(t, what, h.tagsInError(context.Background(), sc), want)
	}
	mine := dashScope{org: 1}
	check("no value yet is not an error", mine, 0)

	d.Bad(1, now.Add(-3*time.Hour)) // away for hours: no row in the last one
	d.Put(2, now.Add(-3*time.Hour), 7)
	d.Bad(3, now.Add(-30*time.Minute))
	d.Put(3, now.Add(-20*time.Minute), 1) // back
	check("as last stored", mine, 1)

	live(1, 0, now) // back, and its value is not stored yet
	live(2, 1, now)
	live(3, 2, now)
	live(4, 0, now.Add(-time.Hour)) // its gateway answers within ten minutes, or not at all
	check("uncertain, bad and too old", mine, 3)
	check("another organization", dashScope{org: 2}, 0)
	d.Bad(6, now)
	check("another organization's own", dashScope{org: 2}, 1)
	check("every organization", dashScope{all: true}, 4)

	d.Exec(`UPDATE gateways SET enabled = false WHERE id = 1`)
	check("a gateway switched off", mine, 0)
	d.Exec(`ALTER TABLE gateways DROP enabled`)
	check("not known is not zero", mine, math.NaN())
}

func TestKPITrend(t *testing.T) {
	v := func(f float64) *float64 { return &f }
	for _, c := range []struct {
		now, before *float64
		trend       string
		delta       float64
	}{
		{v(12), v(10), "up", 20},
		{v(8), v(10), "down", -20},
		{v(10.1), v(10), "flat", 1},
		{v(-5), v(-10), "up", 50},
		{v(3), v(0), "up", math.NaN()}, // from nothing there is no percentage
		{v(0), v(0), "flat", math.NaN()},
		{nil, v(3), "flat", math.NaN()},
		{v(3), nil, "flat", math.NaN()},
	} {
		w := kpi("k", "K", c.now, "", c.before, "up")
		if w.Trend != c.trend {
			t.Errorf("%+v: %s", c, w.Trend)
		}
		near(t, "delta", w.DeltaPct, c.delta)
	}
}
