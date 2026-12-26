package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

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

// The plant is in Tokyo and the server is not: the shift that is on, who is on
// it and the days of the alarms are the plant's.
func TestTheDashboardIsOnThePlantsClock(t *testing.T) {
	d := historytest.New(t)
	for _, q := range []string{
		`UPDATE organizations SET timezone = 'Asia/Tokyo' WHERE id = 1`,
		`CREATE TABLE users (id SERIAL PRIMARY KEY, username TEXT, full_name TEXT, org_id INT)`,
		`INSERT INTO users (username, org_id) VALUES ('anna', 1), ('bruno', 1), ('carla', 2)`,
		`CREATE TABLE shifts (id SERIAL PRIMARY KEY, name TEXT, start_time TIME, end_time TIME, weekdays INT[], active BOOLEAN DEFAULT true, org_id INT)`,
		`CREATE TABLE shift_assignments (shift_id INT, user_id INT, valid_from DATE, valid_to DATE, id SERIAL)`,
		`CREATE TABLE alarm_events (id SERIAL PRIMARY KEY, tag_id INT, severity TEXT, status TEXT, message TEXT, trigger_time TIMESTAMPTZ)`,
	} {
		d.Exec(q)
	}
	loc, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(loc)
	start, end := now.Add(-time.Hour), now.Add(time.Hour)
	d.Exec(`INSERT INTO shifts (name, start_time, end_time, weekdays, org_id) VALUES ('Turno', $1, $2, '{0,1,2,3,4,5,6}', 1)`,
		start.Format("15:04"), end.Format("15:04"))
	d.Exec(`INSERT INTO shift_assignments VALUES (1, 1, $1, $1), (1, 2, $2, NULL), (1, 3, $1, $1)`,
		start.Format(time.DateOnly), start.AddDate(0, 0, 1).Format(time.DateOnly))
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	for _, at := range []time.Time{midnight, midnight.Add(-time.Minute), midnight.Add(-2 * time.Minute), midnight.AddDate(0, 0, -6), midnight.AddDate(0, 0, -6).Add(-time.Minute)} {
		d.Exec(`INSERT INTO alarm_events (tag_id, severity, status, trigger_time) VALUES (1, 'high', 'CLEARED', $1), (6, 'high', 'CLEARED', $1)`, at)
	}

	h, ctx, mine := NewDashboardHandler(d.DB), context.Background(), dashScope{org: 1}
	zone := h.zone(ctx, mine)
	sh := h.currentShift(ctx, mine, zone)
	if sh == nil || sh.Name != "Turno" || sh.TimeLeftMin < 58 || len(sh.Operators) != 1 || sh.Operators[0] != "anna" {
		t.Errorf("shift: %+v", sh)
	}
	org := 1
	c, w := oeeTestContext("", jwt.MapClaims{"user_id": float64(1), "role": "viewer", "org_id": float64(1)}, &org)
	NewShiftsHandler(d.DB).Current(c)
	var cur CurrentShift
	if err := json.Unmarshal(w.Body.Bytes(), &cur); err != nil || cur.Shift == nil || cur.TimeLeftMin < 58 || len(cur.Operators) != 1 || cur.Operators[0].Username != "anna" {
		t.Errorf("the shift of now: %s (%v)", w.Body, err)
	}
	days := h.alarms(ctx, mine, zone).Trend7d
	if len(days) != 7 || days[6].Date != now.Format(time.DateOnly) {
		t.Fatalf("days: %+v", days)
	}
	for i, want := range []int{1, 0, 0, 0, 0, 2, 1} {
		if days[i].Count != want {
			t.Errorf("%s: %d alarms, want %d", days[i].Date, days[i].Count, want)
		}
	}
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
