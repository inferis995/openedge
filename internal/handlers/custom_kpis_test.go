package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	appdb "github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"

	"github.com/ralph/industrial-edge-middleware/internal/history"
)

// newKPIs is the custom KPIs over a database of their own: Acme's plant is in
// Rome, Rival's in New York.
func newKPIs(t *testing.T) (*historyAPI, *CustomKPIsHandler) {
	t.Helper()
	t.Setenv("OPENEDGE_OEE_OVERVIEW_TTL", "0")
	d := historytest.New(t)
	d.Exec(`UPDATE organizations SET timezone = CASE id WHEN 1 THEN 'Europe/Rome' ELSE 'America/New_York' END`)
	d.Exec(`CREATE TABLE custom_kpis (id SERIAL PRIMARY KEY, name TEXT NOT NULL UNIQUE, tag_id INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
		aggregation TEXT NOT NULL CHECK (aggregation IN ('avg','sum','min','max','last','delta','count')),
		window_minutes INT NOT NULL DEFAULT 1440 CHECK (window_minutes > 0), unit TEXT DEFAULT '', multiplier DOUBLE PRECISION DEFAULT 1.0,
		good_when TEXT DEFAULT 'up' CHECK (good_when IN ('up','down')), target_value DOUBLE PRECISION, active BOOLEAN NOT NULL DEFAULT true)`)
	// Twice: a server that starts again finds them there.
	appdb.MigrateCustomKPIs(context.Background(), d.DB)
	appdb.MigrateCustomKPIs(context.Background(), d.DB)
	h := NewCustomKPIsHandler(d.DB)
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
	g := r.Group("/api/custom-kpis")
	g.GET("", h.List)
	g.POST("", h.Create)
	g.PUT("/:id", h.Update)
	g.DELETE("/:id", h.Delete)
	return &historyAPI{DB: d, r: r}, h
}

// Each function over a whole hour, worked out by hand.
func TestKPIFunctions(t *testing.T) {
	api, h := newKPIs(t)
	now := time.Now().Truncate(time.Second)
	h.now = func() time.Time { return now }
	at := func(minutes int) time.Time { return now.Add(time.Duration(minutes) * time.Minute) }

	// The pump, stored when it changes: on for 15 minutes of the last hour,
	// for 45 of the one before.
	api.Put(3, at(-200), 0)
	api.Put(3, at(-120), 1)
	api.Put(3, at(-75), 0)
	api.Put(3, at(-15), 1)
	// The meter, which starts again from zero half way through: 100, then 30.
	api.Put(4, at(-61), 900)
	api.Put(4, at(-60), 900)
	api.Put(4, at(-31), 1000)
	api.Put(4, at(-30), 0)
	api.Put(4, at(-1), 30)
	// The level, held at 75 since yesterday.
	api.Put(1, at(-60*20), 75)
	// The laboratory: 4 and 6 in the hour, and the instrument is away now.
	api.Put(2, at(-50), 4)
	api.Put(2, at(-40), 6)
	api.Bad(2, at(-20))
	d := api.DB
	d.Exec(`INSERT INTO tag_history (time, tag_id, text_value) VALUES ($1, 5, 'pane'), ($2, 5, 'pizza')`, at(-30), at(-20))

	none := math.NaN()
	for _, c := range []struct {
		name             string
		tag              int
		agg              string
		mult             float64
		value, previous  float64
		deltaPct, covers float64
		note, unit       string
	}{
		{"pump, share of the time on", 3, "avg", 100, 25, 75, -200.0 / 3, 100, "", ""},
		{"meter", 4, "increase", 1, 130, 0, none, 100, "", "kWh"},
		{"meter, start to end", 4, "delta", 1, -870, 0, none, 100, "", "kWh"},
		{"level held", 1, "avg", 1, 75, 75, 0, 100, "", "%"},
		{"level held, least", 1, "min", 1, 75, 75, 0, 100, "", "%"},
		{"level held, most", 1, "max", 2, 150, 150, 0, 100, "", ""},
		{"level now", 1, "last", 1, 75, 75, 0, none, "", "%"},
		{"level × hours", 1, "integral", 1, 75, 75, 0, 100, "", "%·h"},
		{"level, readings", 1, "count", 1, 0, 0, none, 100, "", ""},
		{"level, nothing to add", 1, "sum", 1, 0, 0, none, 100, "", "%"},
		{"samples", 2, "count", 1, 2, 0, none, 50, "", ""},
		{"samples added up", 2, "sum", 0.5, 5, none, none, 50, "", ""},
		{"laboratory now", 2, "last", 1, none, none, none, none, "offline", "g/l"},
		{"recipes", 5, "count", 1, 2, 0, none, 50, "", ""},
	} {
		w := api.do(boss, http.MethodPost, "/api/custom-kpis", map[string]any{
			"name": c.name, "tag_id": c.tag, "aggregation": c.agg, "window_minutes": 60, "multiplier": c.mult,
		})
		if w.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", c.name, w.Code, w.Body)
		}
		var made struct{ ID int }
		_ = json.Unmarshal(w.Body.Bytes(), &made)
		var list []CustomKPI
		api.ok(boss, http.MethodGet, "/api/custom-kpis", nil, &list)
		var f *KPIFigure
		for i := range list {
			if list[i].ID == made.ID {
				f = list[i].Current
			}
		}
		if f == nil {
			t.Fatalf("%s: no figure in %+v", c.name, list)
		}
		near(t, c.name, f.Value, c.value)
		near(t, c.name+", before", f.Previous, c.previous)
		near(t, c.name+", difference", f.DeltaPct, c.deltaPct)
		near(t, c.name+", coverage", f.Coverage, c.covers)
		if f.Note != c.note || f.Unit != c.unit {
			t.Errorf("%s: note %q unit %q, want %q %q", c.name, f.Note, f.Unit, c.note, c.unit)
		}
	}
}

// A period of which much less is known is nothing to compare with.
func TestKPIAfterAGap(t *testing.T) {
	api, h := newKPIs(t)
	now := time.Now().Truncate(time.Second)
	h.now = func() time.Time { return now }
	api.Put(4, now.Add(-70*time.Minute), 100) // nothing is known of most of the hour before
	api.Put(4, now.Add(-30*time.Minute), 140)
	api.ok(boss, http.MethodPost, "/api/custom-kpis", map[string]any{"name": "a", "tag_id": 4, "aggregation": "increase", "window_minutes": 60}, nil)
	list, err := h.widgets(context.Background(), dashScope{org: 1})
	if err != nil || len(list) != 1 || list[0].DeltaPct != nil || list[0].Trend != "flat" {
		t.Errorf("%v %+v", err, list)
	}
	api.Put(4, now.Add(-120*time.Minute), 80)
	list, _ = h.widgets(context.Background(), dashScope{org: 1})
	near(t, "from 20 to 40", list[0].DeltaPct, 100)
	if list[0].Trend != "up" {
		t.Errorf("%+v", list[0])
	}
}

// What a meter counted while the gateway was away is in its increase, and that
// time is known of. Still away, it is known up to when it was last read.
func TestKPIOfAMeterThatWasAway(t *testing.T) {
	api, h := newKPIs(t)
	now := time.Now().Truncate(time.Second)
	h.now = func() time.Time { return now }
	at := func(minutes int) time.Time { return now.Add(time.Duration(minutes) * time.Minute) }
	api.Put(4, at(-120), 100)
	api.Put(4, at(-61), 160)
	api.Put(4, at(-45), 175)
	api.Bad(4, at(-44))
	api.Put(4, at(-15), 215) // 40 of them while it was away
	api.Put(4, at(-5), 230)
	api.ok(boss, http.MethodPost, "/api/custom-kpis", map[string]any{"name": "a", "tag_id": 4, "aggregation": "increase", "window_minutes": 60, "multiplier": 2}, nil)
	figure := func() *KPIFigure {
		t.Helper()
		var list []CustomKPI
		api.ok(boss, http.MethodGet, "/api/custom-kpis", nil, &list)
		if len(list) != 1 || list[0].Current == nil {
			t.Fatalf("%+v", list)
		}
		return list[0].Current
	}
	f := figure()
	near(t, "counted", f.Value, 2*70)
	near(t, "coverage", f.Coverage, 100)
	near(t, "counted the hour before", f.Previous, 2*60)

	api.Bad(4, at(-3))
	f = figure()
	near(t, "counted until it went away", f.Value, 2*70)
	near(t, "coverage until it went away", f.Coverage, 95)
}

// A tag with no history has no value, and a target is not judged on it.
func TestKPIWithoutData(t *testing.T) {
	api, h := newKPIs(t)
	for i, agg := range []string{"avg", "sum", "min", "max", "last", "delta", "increase", "integral"} {
		w := api.do(boss, http.MethodPost, "/api/custom-kpis", map[string]any{
			"name": agg, "tag_id": 1, "aggregation": agg, "target_value": 10, "good_when": "down", "period": []string{"day", "week", "month", "rolling"}[i%4],
		})
		if w.Code != http.StatusCreated {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	list, err := h.widgets(context.Background(), dashScope{org: 1})
	if err != nil || len(list) != 8 {
		t.Fatalf("%v: %+v", err, list)
	}
	for _, w := range list {
		if w.Value != nil || w.DeltaPct != nil || w.TargetMet != nil || w.Target == nil || w.Note != kpiNoData || w.Trend != "flat" {
			t.Errorf("%s: %+v", w.Label, w)
		}
	}
	// The bad quality of the whole period is another reason.
	api.Bad(1, time.Now().Add(-100*24*time.Hour))
	list, _ = h.widgets(context.Background(), dashScope{org: 1})
	for _, w := range list {
		if w.Value != nil || w.Note != kpiOffline {
			t.Errorf("%s: %+v", w.Label, w)
		}
	}
}

// The day, the week and the month are the plant's, and are compared with the
// same stretch of the one before.
func TestKPIPeriods(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Rome")
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04:05", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		period, now, from, to, before, until string
	}{
		{periodRolling, "2026-05-20 10:30:00", "2026-05-20 09:30:00", "2026-05-20 10:30:00", "2026-05-20 08:30:00", "2026-05-20 09:30:00"},
		{periodDay, "2026-05-20 10:30:00", "2026-05-20 00:00:00", "2026-05-20 10:30:00", "2026-05-19 00:00:00", "2026-05-19 10:30:00"},
		// the clocks went forward at two: the day began at midnight all the same
		{periodDay, "2026-03-29 10:00:00", "2026-03-29 00:00:00", "2026-03-29 10:00:00", "2026-03-28 00:00:00", "2026-03-28 10:00:00"},
		{periodDay, "2026-05-20 00:00:00", "2026-05-20 00:00:00", "2026-05-20 00:00:01", "2026-05-19 00:00:00", "2026-05-19 00:00:01"},
		// a Sunday is the seventh day
		{periodWeek, "2026-05-24 12:00:00", "2026-05-18 00:00:00", "2026-05-24 12:00:00", "2026-05-11 00:00:00", "2026-05-17 12:00:00"},
		{periodWeek, "2026-05-18 12:00:00", "2026-05-18 00:00:00", "2026-05-18 12:00:00", "2026-05-11 00:00:00", "2026-05-11 12:00:00"},
		{periodMonth, "2026-01-10 06:00:00", "2026-01-01 00:00:00", "2026-01-10 06:00:00", "2025-12-01 00:00:00", "2025-12-10 06:00:00"},
		// February had no 31st: all of it
		{periodMonth, "2026-03-31 06:00:00", "2026-03-01 00:00:00", "2026-03-31 06:00:00", "2026-02-01 00:00:00", "2026-03-01 00:00:00"},
	} {
		k := CustomKPI{Period: c.period, WindowMinutes: 60}
		cur, prev := k.periods(at(c.now))
		if !cur.From.Equal(at(c.from)) || !cur.To.Equal(at(c.to)) || !prev.From.Equal(at(c.before)) || !prev.To.Equal(at(c.until)) {
			t.Errorf("%s at %s: %v - %v, before %v - %v", c.period, c.now, cur.From, cur.To, prev.From, prev.To)
		}
	}
}

// Each organization's day is on its own clock.
func TestKPIZones(t *testing.T) {
	api, h := newKPIs(t)
	h.now = func() time.Time { return time.Date(2026, 5, 20, 10, 0, 0, 0, time.UTC) } // noon in Rome, six in New York
	for i, who := range []login{boss, rival} {
		tag := []int{1, 6}[i]
		if w := api.do(who, http.MethodPost, "/api/custom-kpis", map[string]any{"name": "Oggi", "tag_id": tag, "aggregation": "count", "period": "day"}); w.Code != http.StatusCreated {
			t.Fatalf("the same name in another organization: %d %s", w.Code, w.Body)
		}
	}
	var all []CustomKPI
	api.ok(global, http.MethodGet, "/api/custom-kpis", nil, &all)
	if len(all) != 2 {
		t.Fatalf("%+v", all)
	}
	for _, k := range all {
		want := map[int]string{1: "2026-05-19T22:00:00Z", 6: "2026-05-20T04:00:00Z"}[k.TagID]
		if got := k.Current.From.UTC().Format(time.RFC3339); got != want {
			t.Errorf("tag %d: the day began at %s, want %s", k.TagID, got, want)
		}
	}
}

func TestKPIRefusals(t *testing.T) {
	api, _ := newKPIs(t)
	post := func(who login, change map[string]any) int {
		t.Helper()
		body := map[string]any{"name": "Livello", "tag_id": 1, "aggregation": "avg"}
		for k, v := range change {
			body[k] = v
		}
		return api.do(who, http.MethodPost, "/api/custom-kpis", body).Code
	}
	if code := post(boss, nil); code != http.StatusCreated {
		t.Fatal(code)
	}
	for what, c := range map[string]struct {
		who    login
		change map[string]any
		want   int
	}{
		"the same name":                 {boss, map[string]any{"name": " livello "}, http.StatusConflict},
		"no name":                       {boss, map[string]any{"name": "  "}, http.StatusBadRequest},
		"another organization's tag":    {boss, map[string]any{"name": "a", "tag_id": 6}, http.StatusBadRequest},
		"a function there is not":       {boss, map[string]any{"name": "a", "aggregation": "median"}, http.StatusBadRequest},
		"a period there is not":         {boss, map[string]any{"name": "a", "period": "year"}, http.StatusBadRequest},
		"a window of more than a year":  {boss, map[string]any{"name": "a", "window_minutes": maxKPIWindow + 1}, http.StatusBadRequest},
		"a window before now":           {boss, map[string]any{"name": "a", "window_minutes": -1}, http.StatusBadRequest},
		"times nothing":                 {boss, map[string]any{"name": "a", "multiplier": 0}, http.StatusBadRequest},
		"the average of texts":          {boss, map[string]any{"name": "a", "tag_id": 5}, http.StatusBadRequest},
		"neither up nor down is good":   {boss, map[string]any{"name": "a", "good_when": "left"}, http.StatusBadRequest},
		"the tag of an unknown company": {login{org: 9, user: 1, role: "admin"}, nil, http.StatusBadRequest},
	} {
		if code := post(c.who, c.change); code != c.want {
			t.Errorf("%s: %d, want %d", what, code, c.want)
		}
	}
	var list []CustomKPI
	api.ok(boss, http.MethodGet, "/api/custom-kpis", nil, &list)
	if len(list) != 1 || list[0].Period != periodRolling || list[0].WindowMinutes != 1440 {
		t.Fatalf("%+v", list)
	}
	path := fmt.Sprintf("/api/custom-kpis/%d", list[0].ID)
	change := map[string]any{"name": "Livello", "tag_id": 1, "aggregation": "max", "period": "week"}
	if w := api.do(boss, http.MethodPut, path, change); w.Code != http.StatusOK {
		t.Errorf("its own name again: %d %s", w.Code, w.Body)
	}
	change["tag_id"] = 6
	if w := api.do(rival, http.MethodPut, path, change); w.Code != http.StatusNotFound {
		t.Errorf("another organization changed it: %d", w.Code)
	}
	if w := api.do(rival, http.MethodDelete, path, nil); w.Code != http.StatusNotFound {
		t.Errorf("another organization deleted it: %d", w.Code)
	}
	api.ok(boss, http.MethodGet, "/api/custom-kpis", nil, &list)
	if len(list) != 1 || list[0].Aggregation != "max" || list[0].Period != periodWeek {
		t.Errorf("%+v", list)
	}
	if w := api.do(boss, http.MethodDelete, path, nil); w.Code != http.StatusNoContent {
		t.Errorf("deleting: %d", w.Code)
	}
}

// A figure of whole numbers is written as one.
func TestKPIDecimals(t *testing.T) {
	low := 0.0
	counter, scaled := history.Tag{DataType: "DINT", Decimals: 2}, history.Tag{DataType: "INT", Decimals: 1, RangeMin: &low}
	measure := history.Tag{DataType: "REAL", Decimals: 2}
	for _, c := range []struct {
		name, aggregation string
		multiplier        float64
		tag               *history.Tag
		want              int
	}{
		{"pieces", "increase", 1, &counter, 0},
		{"pieces in thousands", "increase", 0.001, &counter, 2},
		{"the average of a counter", "avg", 1, &counter, 2},
		{"a scaled integer", "max", 1, &scaled, 1},
		{"a measure", "max", 1, &measure, 2},
		{"readings of a measure", "count", 1, &measure, 0},
	} {
		k := CustomKPI{Aggregation: c.aggregation, Multiplier: c.multiplier}
		if got := k.decimals(c.tag); got != c.want {
			t.Errorf("%s: %d decimals, want %d", c.name, got, c.want)
		}
	}
}
