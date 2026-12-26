package handlers

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

func newAIops(t *testing.T, now time.Time) *historyAPI {
	t.Helper()
	d := historytest.New(t)
	d.Exec(`UPDATE organizations SET timezone = 'Europe/Rome'`)
	d.Exec(`CREATE TABLE alarm_events (id SERIAL PRIMARY KEY, tag_id INT, severity TEXT, status TEXT, alarm_type TEXT, message TEXT,
		value_at_trigger FLOAT8, trigger_time TIMESTAMPTZ, clear_time TIMESTAMPTZ)`)
	h := NewAIopsHandler(d.DB)
	h.now = func() time.Time { return now }
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		var u login
		if json.Unmarshal([]byte(c.GetHeader("X-Test")), &[]any{&u.org, &u.user, &u.name, &u.role}) != nil {
			return
		}
		claims := jwt.MapClaims{"role": u.role, "user_id": float64(u.user)}
		if u.org > 0 {
			claims["org_id"] = float64(u.org)
			c.Set(middleware.ContextKeyOrganizationID, u.org)
		}
		c.Set(middleware.UserKey, claims)
	})
	r.GET("/api/aiops/summary", h.GetOrgSummary)
	r.GET("/api/aiops/anomalies", h.GetTagAnomalies)
	r.GET("/api/aiops/alarms/digest", h.GetAlarmDigest)
	return &historyAPI{DB: d, r: r}
}

// The summary covers the period to the minute, by time.
func TestAIopsSummary(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	api := newAIops(t, now)
	at := func(minutes int) time.Time { return now.Add(time.Duration(minutes) * time.Minute) }
	api.Put(3, at(-600), 1) // the pump: on until a quarter of an hour ago
	api.Put(3, at(-15), 0)
	api.Put(1, at(-60*24*3), 75) // held for three days
	api.Put(2, at(-45), 4)       // read from here on
	api.Put(2, at(-30), 4)
	api.Bad(2, at(-15))
	api.Exec(`INSERT INTO tag_history (time, tag_id, text_value) VALUES ($1, 5, 'pane')`, at(-30))
	api.Exec(`INSERT INTO alarm_events (tag_id, severity, status, alarm_type, trigger_time) VALUES
		(1, 'critical', 'ACTIVE', 'high', $1), (1, 'warning', 'CLEARED', 'high', $1), (1, 'warning', 'CLEARED', 'high', $2), (6, 'critical', 'ACTIVE', 'high', $1)`,
		at(-20), at(-120))
	api.Refresh()

	var s aiopsOrgSummary
	api.ok(boss, http.MethodGet, "/api/aiops/summary?hours=1", nil, &s)
	if s.OrgName != "Acme" || s.PeriodHours != 1 || s.Timezone != "Europe/Rome" || s.Method != "time-weighted" ||
		s.TotalGatewaysCount != 1 || s.ActiveAlarmsCount != 1 || s.CriticalAlarmsCount != 1 || len(s.Tags) != 5 {
		t.Fatalf("%+v", s)
	}
	aiopsTags(t, s.Tags)
	var all aiopsOrgSummary
	api.ok(global, http.MethodGet, "/api/aiops/summary", nil, &all)
	if all.OrgID != 0 || len(all.Tags) != 6 || all.TotalGatewaysCount != 2 || all.ActiveAlarmsCount != 2 {
		t.Errorf("every organization: %+v", all)
	}
}

// aiopsTags checks the figures of each tag of the summary.
func aiopsTags(t *testing.T, tags []aiopsTagSummary) {
	t.Helper()
	none := math.NaN()
	for _, w := range []struct {
		tag                 int
		avg, lo, hi, covers float64
		samples, alarms     int64
		last                any
		quality             int
	}{
		{3, 0.75, 0, 1, 100, 1, 0, 0.0, 0},
		{1, 75, 75, 75, 100, 0, 2, 75.0, 0},
		{2, 4, 4, 4, 50, 2, 0, 4.0, 2},
		{5, none, none, none, 50, 1, 0, "pane", 0},
		{4, none, none, none, 0, 0, 0, nil, -1},
	} {
		var g *aiopsTagSummary
		for i := range tags {
			if tags[i].TagID == w.tag {
				g = &tags[i]
			}
		}
		near(t, g.Alias+" average", g.AvgValue, w.avg)
		near(t, g.Alias+" min", g.MinValue, w.lo)
		near(t, g.Alias+" max", g.MaxValue, w.hi)
		near(t, g.Alias+" coverage", g.Coverage, w.covers)
		if g.SampleCount != w.samples || g.AlarmCount != w.alarms || g.HasAlarm != (w.alarms > 0) || g.LastValue != w.last {
			t.Errorf("%s: %+v", g.Alias, g)
		}
		if w.quality < 0 && g.LastQuality != nil || w.quality >= 0 && (g.LastQuality == nil || *g.LastQuality != w.quality) {
			t.Errorf("%s: last quality %v, want %d", g.Alias, g.LastQuality, w.quality)
		}
	}
}

// anomalyPlant is eight days of a signal around 60, of a machine that runs for
// an hour each day at nine, and of a meter that counts about 60 an hour.
func anomalyPlant(t *testing.T) (*historyAPI, time.Time) {
	t.Helper()
	now := time.Date(2026, 5, 20, 10, 20, 0, 0, time.UTC)
	api := newAIops(t, now)
	api.Exec(`INSERT INTO tag_history (time, tag_id, value)
		SELECT $1::timestamptz - make_interval(mins => i), 1, 60 + 8 * sin(i / 7.0) + mod(i * 7919, 101) / 50.0 FROM generate_series(1, 11520) i`, now)
	api.Exec(`INSERT INTO tag_history (time, tag_id, value)
		SELECT d + h, 3, v FROM generate_series($1::timestamptz - INTERVAL '8 days', $1, INTERVAL '1 day') d,
		       (VALUES (INTERVAL '9 hours', 1), (INTERVAL '10 hours', 0)) x(h, v) WHERE d + h < $1::timestamptz + INTERVAL '10 hours'`, now.Truncate(24*time.Hour))
	api.Exec(`INSERT INTO tag_history (time, tag_id, value)
		SELECT $1::timestamptz - make_interval(mins => i), 4, 11520 - i + mod(i * 31, 3) / 10.0 + CASE WHEN i < 200 THEN 900 ELSE 0 END
		FROM generate_series(1, 11520) i`, now)
	spike := now.Add(-5 * time.Hour).Add(40 * time.Minute).Add(17 * time.Second) // in the hour from six
	api.Put(1, spike, 95)
	api.Refresh()
	return api, now
}

func (a *historyAPI) anomalies(t *testing.T, query string) (r aiopsAnomaliesResponse) {
	t.Helper()
	a.ok(boss, http.MethodGet, "/api/aiops/anomalies?baseline_days=7&window_hours=24&"+query, nil, &r)
	return r
}

// A short spike shows in the highest value of its hour, not in its average. A
// steady signal has none, though its highest values are always well over its
// average.
func TestAIopsAnomalies(t *testing.T) {
	api, _ := anomalyPlant(t)
	r := api.anomalies(t, "tag_id=1")
	if r.Status != "ok" || r.Interval != "1h" || r.Threshold != 3.5 || r.Intervals != 25 || r.Readings != 1441 ||
		r.Baseline.Intervals != 167 || r.Baseline.Readings != 167*60 || r.AnomalyCount != 1 || len(r.Anomalies) != 1 {
		t.Fatalf("%+v", r)
	}
	a := r.Anomalies[0]
	if a.ZScore == nil || *a.ZScore < 10 || !strings.HasPrefix(a.At, "2026-05-20T08:00:") {
		t.Errorf("%+v", a)
	}
	if got, want := strings.Join(append(a.Statistics, a.Statistic, fmt.Sprint(a.Value), a.Direction, a.Bucket, a.Until), " "),
		"max max 95 high 2026-05-20T08:00:00+02:00 2026-05-20T09:00:00+02:00"; got != want {
		t.Errorf("the anomaly is %q, wanted %q", got, want)
	}
	if u := r.Baseline.Usual["max"]; u == nil || u.Median < 66 || u.Median > 71 {
		t.Errorf("the usual highest value: %+v", u)
	}
}

func TestAIopsWhatIsUsual(t *testing.T) {
	api, _ := anomalyPlant(t)
	// Once a day is not unusual, though the pump is off nearly always.
	if r := api.anomalies(t, "tag_id=3"); r.Status != "ok" || r.AnomalyCount != 0 || r.Baseline.Usual["average"] == nil {
		t.Errorf("the pump: %+v", r)
	}
	// Nor does it matter that its values have names. Of a recipe's number it
	// does.
	api.Exec(`UPDATE tags SET value_labels = '{"0": "ferma", "1": "in marcia"}' WHERE id IN (3, 4)`)
	if r := api.anomalies(t, "tag_id=3"); r.Status != "ok" || r.Baseline.Usual["average"] == nil {
		t.Errorf("the pump with named states: %+v", r)
	}
	if r := api.anomalies(t, "tag_id=4"); r.Status != "not_applicable" {
		t.Errorf("numbers that are names: %+v", r)
	}
	api.Exec(`UPDATE tags SET value_labels = NULL`)
	// Of a meter it is how much it counts that matters, not where it is.
	if r := api.anomalies(t, "tag_id=4"); r.AnomalyCount != 1 || r.Anomalies[0].Statistic != "increase" || r.Anomalies[0].Value < 900 {
		t.Errorf("the meter: %+v", r)
	}
}

func TestAIopsAnomaliesOfNothing(t *testing.T) {
	api, now := anomalyPlant(t)
	if r := api.anomalies(t, "tag_id=5"); r.Status != "not_applicable" || r.Note == "" {
		t.Errorf("a text: %+v", r)
	}
	if r := api.anomalies(t, "tag_id=2"); r.Status != "no_data" || r.Note == "" {
		t.Errorf("without readings: %+v", r)
	}
	api.Put(2, now.Add(-30*time.Hour), 5)
	if r := api.anomalies(t, "tag_id=2"); r.Status != "not_enough_data" || !strings.Contains(r.Note, "only 5 hours") && !strings.Contains(r.Note, "only 6 hours") {
		t.Errorf("six hours to compare with: %+v", r)
	}
	for _, bad := range []string{"", "tag_id=x", "tag_id=1&window_hours=ieri", "tag_id=1&window_hours=0", "tag_id=1&baseline_days=1000"} {
		if w := api.do(boss, http.MethodGet, "/api/aiops/anomalies?"+bad, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%q: %d", bad, w.Code)
		}
	}
	if w := api.do(rival, http.MethodGet, "/api/aiops/anomalies?tag_id=1", nil); w.Code != http.StatusNotFound {
		t.Errorf("another organization's tag: %d", w.Code)
	}
}

// A value that never moved is unusual as soon as it does.
func TestUsual(t *testing.T) {
	flat := make([]float64, 100)
	if u := usual(flat); !math.IsInf(u.score(-1), -1) || u.score(0) != 0 || !u.rare(-1) || u.rare(0) {
		t.Errorf("always zero: %+v", u)
	}
	for i := range flat {
		flat[i] = 75
	}
	if u := usual(flat); u.score(80) < anomalyThreshold || u.score(75.001) > anomalyThreshold {
		t.Errorf("always 75: %+v", u)
	}
	// One in ten is far from the median, and usual.
	flat[3], flat[13], flat[23], flat[33] = 90, 90, 90, 90
	if u := usual(flat); u.rare(90) || !u.rare(91) || !u.rare(60) {
		t.Errorf("%+v", u)
	}
	if u := usual([]float64{5, 1, 3, 2, 4}); u.Median != 3 || u.Spread != 1.4826 {
		t.Errorf("%+v", u)
	}
}

// The counts are of all the alarms, the list is of the last ones.
func TestAIopsDigest(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	api := newAIops(t, now)
	api.Exec(`INSERT INTO alarm_events (tag_id, severity, status, alarm_type, trigger_time, clear_time)
		SELECT 1, CASE WHEN i <= 100 THEN 'critical' ELSE 'warning' END, CASE WHEN i <= 5 THEN 'ACTIVE' ELSE 'CLEARED' END, 'high',
		       $1::timestamptz - make_interval(mins => i), CASE WHEN i > 5 THEN $1::timestamptz END FROM generate_series(1, 1200) i`, now)
	api.Exec(`INSERT INTO alarm_events (tag_id, severity, status, alarm_type, trigger_time) VALUES (6, 'critical', 'ACTIVE', 'high', $1)`, now.Add(-time.Minute))
	var d aiopsAlarmDigest
	api.ok(boss, http.MethodGet, "/api/aiops/alarms/digest", nil, &d)
	if d.TotalFired != 1200 || d.StillActive != 5 || d.Cleared != 1195 || d.BySeverity["critical"] != 100 || d.BySeverity["warning"] != 1100 ||
		d.BySeverity["info"] != 0 || len(d.Alarms) != digestAlarms || !d.Truncated {
		t.Errorf("fired %d, active %d, cleared %d, %v, %d listed, truncated %v", d.TotalFired, d.StillActive, d.Cleared, d.BySeverity, len(d.Alarms), d.Truncated)
	}
	api.ok(boss, http.MethodGet, "/api/aiops/alarms/digest?hours=1", nil, &d)
	if d.TotalFired != 60 || d.Truncated || len(d.Alarms) != 60 {
		t.Errorf("the last hour: %d fired, %d listed", d.TotalFired, len(d.Alarms))
	}
	if w := api.do(boss, http.MethodGet, "/api/aiops/alarms/digest?hours=un-giorno", nil); w.Code != http.StatusBadRequest {
		t.Errorf("%d", w.Code)
	}
}
