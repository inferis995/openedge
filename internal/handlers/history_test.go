package handlers

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/xuri/excelize/v2"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// historyAPI is the history routes over a database of their own.
type historyAPI struct {
	*historytest.DB
	r *gin.Engine
}

// login is who asks: a user of an organization, or a global administrator
// (org 0) who named none.
type login struct {
	org, user  int
	name, role string
}

var (
	anna   = login{org: 1, user: 10, name: "anna", role: "user"}
	bruno  = login{org: 1, user: 11, name: "bruno", role: "user"}
	boss   = login{org: 1, user: 12, name: "boss", role: "admin"}
	rival  = login{org: 2, user: 20, name: "rival", role: "admin"}
	global = login{user: 1, name: "root", role: "admin"}
)

func newHistoryAPI(t *testing.T) *historyAPI {
	t.Helper()
	d := historytest.New(t)
	d.Exec(`CREATE TABLE alarm_definitions (id SERIAL PRIMARY KEY, tag_id INT, alarm_type TEXT, threshold FLOAT8, enabled BOOL DEFAULT true)`)
	d.Exec(`CREATE TABLE system_events (id BIGSERIAL, time TIMESTAMPTZ NOT NULL, gateway_id INT, status TEXT, message TEXT)`)
	d.Exec(`CREATE TABLE audit_logs (user_id INT, username TEXT, action TEXT, ip_address TEXT, user_agent TEXT, details JSONB, success BOOL, org_id INT, created_at TIMESTAMP)`)
	d.Exec(`CREATE TABLE users (id INT PRIMARY KEY, username TEXT, full_name TEXT)`)
	d.Exec(`CREATE TABLE trend_views (id SERIAL PRIMARY KEY, org_id INT, name TEXT, query TEXT, created_by INT, updated_at TIMESTAMPTZ DEFAULT now(), UNIQUE (org_id, name))`)
	d.Exec(`UPDATE organizations SET timezone = 'Europe/Rome' WHERE id = 1`)
	return historyAPIOn(d)
}

// historyAPIOn is the routes on a database a test already has.
func historyAPIOn(d *historytest.DB) *historyAPI {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		var u login
		if json.Unmarshal([]byte(c.GetHeader("X-Test")), &[]any{&u.org, &u.user, &u.name, &u.role}) != nil {
			return
		}
		claims := jwt.MapClaims{"role": u.role, "user_id": float64(u.user), "username": u.name}
		if u.org > 0 {
			claims["org_id"] = float64(u.org)
			c.Set(middleware.ContextKeyOrganizationID, u.org)
		}
		c.Set(middleware.UserKey, claims)
	})
	h, s, v := NewHistoryHandler(d.DB), NewStorageHandler(d.DB), NewTrendViewsHandler(d.DB)
	g := r.Group("/api/history")
	g.GET("/query", h.Query)
	g.POST("/query", h.Query)
	g.GET("/analysis", h.Analysis)
	g.GET("/export", h.Export)
	g.POST("/export", h.Export)
	g.GET("/range", h.Range)
	g.GET("/events", h.QueryEvents)
	g.GET("/notes", h.ListNotes)
	g.POST("/notes", h.CreateNote)
	g.PUT("/notes/:id", h.UpdateNote)
	g.DELETE("/notes/:id", h.DeleteNote)
	g.GET("/storage", s.List)
	g.PUT("/storage", s.Update)
	r.POST("/api/trend-views", v.Save)
	return &historyAPI{DB: d, r: r}
}

func (a *historyAPI) do(u login, method, path string, body any) *httptest.ResponseRecorder {
	a.T.Helper()
	var b bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&b).Encode(body); err != nil {
			a.T.Fatal(err)
		}
	}
	return a.send(u, method, path, "application/json", &b)
}

// send is a request with a body that is not JSON: a form with a file.
func (a *historyAPI) send(u login, method, path, contentType string, b *bytes.Buffer) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, path, b)
	req.Header.Set("Content-Type", contentType)
	who, _ := json.Marshal([]any{u.org, u.user, u.name, u.role})
	req.Header.Set("X-Test", string(who))
	w := httptest.NewRecorder()
	a.r.ServeHTTP(w, req)
	return w
}

// ok asks and decodes an answer that must be a good one.
func (a *historyAPI) ok(u login, method, path string, body, to any) {
	a.T.Helper()
	w := a.do(u, method, path, body)
	if w.Code/100 != 2 {
		a.T.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	if to != nil {
		reflect.ValueOf(to).Elem().SetZero() // what is left out is not what was there before
		if err := json.Unmarshal(w.Body.Bytes(), to); err != nil {
			a.T.Fatalf("%s: %v in %s", path, err, w.Body)
		}
	}
}

// refused asks something that must be refused with a status and a code.
func (a *historyAPI) refused(u login, method, path string, body any, status int, code string) {
	a.T.Helper()
	w := a.do(u, method, path, body)
	var e struct{ Code string }
	_ = json.Unmarshal(w.Body.Bytes(), &e)
	if w.Code != status || e.Code != code {
		a.T.Errorf("%s %s: %d %q, not %d %q: %s", method, path, w.Code, e.Code, status, code, w.Body)
	}
}

type seriesAnswer struct {
	Start, End, Now int64
	TZ              string
	Series          []struct {
		ID         int
		Name, Mode string
		Times      []int64
		Columns    map[string][]*float64
		Quality    []int
		Before     *struct {
			Time  int64
			Value *float64
		}
		KnownUntil int64 `json:"known_until"`
		Truncated  bool
		Next       int64
	}
}

// A laboratory value that arrives every eight hours: the chart of the last
// hour, in which nothing arrived, begins with the last one, and the average
// of a day counts each for the time it was in force.
func TestAValueEveryEightHoursIsAlwaysThere(t *testing.T) {
	a := newHistoryAPI(t)
	now := time.Now().Truncate(time.Second)
	a.Put(2, now.Add(-20*time.Hour), 10)
	a.Put(2, now.Add(-12*time.Hour), 20)
	a.Put(2, now.Add(-4*time.Hour), 40)

	var got seriesAnswer
	a.ok(anna, "GET", "/api/history/query?tag_ids=2&start=now-1h", nil, &got)
	s := got.Series[0]
	if len(s.Times) != 0 || s.Before == nil || *s.Before.Value != 40 || s.KnownUntil < got.Now-1000 {
		t.Errorf("the last hour: %+v", s)
	}
	if got.TZ != "Europe/Rome" {
		t.Errorf("the days are those of %s", got.TZ)
	}

	at := func(h int) string { return now.Add(time.Duration(h) * time.Hour).Format(time.RFC3339) }
	a.ok(anna, "POST", "/api/history/query", map[string]any{"tag_ids": []int{2}, "start": at(-18), "end": at(-2), "interval": "1y",
		"functions": []string{"average", "count", "percent_good"}, "line": "step"}, &got)
	c := got.Series[0].Columns
	// 6 h at 10, 8 h at 20, 2 h at 40.
	if want := (6*10 + 8*20 + 2*40) / 16.0; *c["average"][0] != want || *c["count"][0] != 2 || *c["percent_good"][0] != 100 {
		t.Errorf("average %v, count %v, good %v", *c["average"][0], *c["count"][0], *c["percent_good"][0])
	}
}

func TestHistoryRefusals(t *testing.T) {
	a := newHistoryAPI(t)
	a.Exec(`INSERT INTO sites (org_id, name) VALUES (1, 'Other')`)
	a.Exec(`INSERT INTO user_sites (user_id, site_id) VALUES (11, 3)`) // bruno
	for _, path := range []string{"query", "analysis", "export", "range"} {
		p := "/api/history/" + path
		a.refused(anna, "GET", p+"?tag_ids=1,6", nil, http.StatusForbidden, "tags_not_found")
		a.refused(bruno, "GET", p+"?tag_ids=1", nil, http.StatusForbidden, "tags_not_found")
		a.refused(rival, "GET", p+"?tag_ids=1", nil, http.StatusForbidden, "tags_not_found")
		a.refused(anna, "GET", p, nil, http.StatusBadRequest, "tag_count")
		a.refused(anna, "GET", p+"?tag_ids=1&tz=Europe/Roma", nil, http.StatusBadRequest, "time_zone")
		a.refused(anna, "GET", p+"?tag_ids=1&start=soon", nil, http.StatusBadRequest, "period")
		a.refused(anna, "GET", p+"?tag_ids=1&start=now&end=now-1h", nil, http.StatusBadRequest, "period")
		a.refused(anna, "GET", p+"?tag_ids=1&begin=now-1h", nil, http.StatusBadRequest, "bad_request")
	}
	a.refused(anna, "GET", "/api/history/query?tag_ids=1&mode=interval&functions=count(*)", nil, http.StatusBadRequest, "bad_request")
	a.refused(anna, "GET", "/api/history/query?tag_ids=1&interval=1s&start=now-30d", nil, http.StatusBadRequest, "too_many_intervals")
	a.refused(anna, "POST", "/api/history/query", map[string]any{"tag_ids": []int{1}, "aggregate": "avg"}, http.StatusBadRequest, "bad_request")
	many := strings.Repeat("1,", 50) + "1"
	a.refused(anna, "GET", "/api/history/query?tag_ids="+many, nil, http.StatusBadRequest, "tag_count")
	var both seriesAnswer
	a.ok(global, "GET", "/api/history/query?tag_ids=6,1", nil, &both)
	if len(both.Series) != 2 || both.Series[0].ID != 6 || both.TZ != "UTC" {
		t.Errorf("%+v", both)
	}
}

func TestRawPages(t *testing.T) {
	a := newHistoryAPI(t)
	start := time.Now().Add(-time.Hour).Truncate(time.Second)
	for i := range 5 {
		a.Put(1, start.Add(time.Duration(i)*100*time.Millisecond), float64(i))
	}
	a.Bad(1, start.Add(500*time.Millisecond))
	var got seriesAnswer
	path := "/api/history/query?mode=raw&limit=4&tag_ids=1&start="
	a.ok(anna, "GET", path+start.UTC().Format(time.RFC3339Nano), nil, &got)
	s := got.Series[0]
	if len(s.Times) != 4 || !s.Truncated || s.Next != start.UnixMilli()+400 || s.Times[3] != start.UnixMilli()+300 {
		t.Fatalf("%+v", s)
	}
	a.ok(anna, "GET", path+time.UnixMilli(s.Next).UTC().Format(time.RFC3339Nano), nil, &got)
	s = got.Series[0]
	if len(s.Times) != 2 || s.Truncated || s.Columns["value"][1] != nil || s.Quality[1] != 2 || *s.Before.Value != 3 {
		t.Fatalf("%+v", s)
	}
}

func TestExportFiles(t *testing.T) {
	a := newHistoryAPI(t)
	start := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	a.Put(2, start, 1.5)
	a.Put(2, start.Add(8*time.Hour), 2.5)
	q := "/api/history/export?tag_ids=2&start=2026-12-20&end=2026-12-21"

	w := a.do(anna, "GET", q, nil)
	rows, err := csv.NewReader(w.Body).ReadAll()
	if w.Code != 200 || err != nil || len(rows) != 3 || !strings.HasPrefix(rows[1][0], "2026-12-20T09:00:00.000+01:00") {
		t.Fatalf("%d %v %v", w.Code, err, rows)
	}
	if n := w.Header().Get("Content-Disposition"); n != `attachment; filename="lab_2026-12-20_0000_2026-12-21_0000.csv"` {
		t.Errorf("%s", n)
	}
	w = a.do(anna, "GET", q+"&lang=it", nil)
	if s := w.Body.String(); !strings.HasPrefix(s, "\ufeff") || !strings.Contains(s, ";1,5") {
		t.Errorf("%q", s)
	}
	w = a.do(anna, "POST", "/api/history/export", map[string]any{"tag_ids": []int{2}, "start": "2026-12-20", "end": "2026-12-21", "format": "xlsx", "interval": "1h", "lang": "it"})
	f, err := excelize.OpenReader(w.Body)
	if err != nil {
		t.Fatalf("%d %v", w.Code, err)
	}
	defer func() { _ = f.Close() }()
	if got := strings.Join(f.GetSheetList(), " "); !strings.HasPrefix(got, "Informazioni Riepilogo Dati") {
		t.Errorf("sheets %s", got)
	}
	a.refused(anna, "GET", q+"&separator=x", nil, http.StatusBadRequest, "bad_request")
	a.refused(anna, "GET", q+"&functions=average", nil, http.StatusBadRequest, "bad_request")
	a.refused(anna, "GET", "/api/history/export?tag_ids=2&start=now-1y&interval=1m&format=xlsx&layout=long&functions=average", nil, http.StatusBadRequest, "too_many_intervals")

	var n int
	for range 50 { // the record is written beside the answer
		if err := a.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_logs WHERE action = 'history.export' AND username = 'anna' AND org_id = 1`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 3 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("%d exports recorded, not 3", n)
}

func TestAnalysisUsesTheAlarmLimits(t *testing.T) {
	a := newHistoryAPI(t)
	now := time.Now()
	a.Exec(`INSERT INTO alarm_definitions (tag_id, alarm_type, threshold, enabled) VALUES (4, 'high', 50, true), (4, 'low', 5, false), (4, 'bool_true', NULL, true)`)
	a.Put(4, now.Add(-4*time.Hour), 10)
	a.Put(4, now.Add(-1*time.Hour), 80)
	var got struct {
		TZ   string
		Tags []struct {
			Average float64
			Limits  []struct {
				Name    string
				Seconds float64
				Times   int
			}
		}
	}
	a.ok(anna, "GET", "/api/history/analysis?tag_ids=4&start=now-2h", nil, &got)
	l := got.Tags[0].Limits
	if len(l) != 1 || l[0].Name != "high" || l[0].Seconds < 3590 || l[0].Seconds > 3610 || l[0].Times != 1 || got.Tags[0].Average < 44.9 || got.Tags[0].Average > 45.1 {
		t.Errorf("%+v", got)
	}
}

func TestRangeIsTheTagsOwn(t *testing.T) {
	a := newHistoryAPI(t)
	now := time.Now().Truncate(time.Second)
	a.Put(1, now.Add(-48*time.Hour), 1)
	a.Put(1, now.Add(-24*time.Hour), 2)
	a.Put(1, now.AddDate(10, 0, 0), 3) // a clock that is wrong
	a.Put(6, now, 9)                   // the other organization
	var got struct {
		First, Last *int64
		Tags        []struct {
			ID   int `json:"tag_id"`
			Last *struct{ Value float64 }
		}
	}
	a.ok(anna, "GET", "/api/history/range?tag_ids=1,2", nil, &got)
	if *got.First != now.Add(-48*time.Hour).UnixMilli() || *got.Last != now.Add(-24*time.Hour).UnixMilli() || got.Tags[0].Last.Value != 2 || got.Tags[1].Last != nil {
		t.Errorf("%+v", got)
	}
}

func TestEventsAreTheOrganizations(t *testing.T) {
	a := newHistoryAPI(t)
	now := time.Now()
	for i := range 4 {
		a.Exec(`INSERT INTO system_events (time, gateway_id, status, message) VALUES ($1, $2, 'online', 'x')`, now.Add(-time.Duration(4-i)*time.Minute), 1+i%2)
	}
	var got []HistoryEvent
	a.ok(anna, "GET", "/api/history/events?start=now-1h&end=now", nil, &got)
	if len(got) != 2 || got[0].Timestamp >= got[1].Timestamp || got[0].GatewayID != 1 {
		t.Errorf("%+v", got)
	}
	w := a.do(anna, "GET", "/api/history/events?limit=1", nil)
	if w.Header().Get("X-Truncated") != "true" {
		t.Errorf("cut in silence: %s", w.Body)
	}
}

// A day begins at the plant's midnight, and not at UTC's, also where no tag
// says which plant.
func TestADayOfEventsAndNotesIsThePlants(t *testing.T) {
	a := newHistoryAPI(t)
	for _, at := range []string{"2026-07-01T22:30:00Z", "2026-07-02T21:30:00Z", "2026-07-02T22:30:00Z"} {
		a.Exec(`INSERT INTO system_events (time, gateway_id, status) VALUES ($1, 1, 'online')`, at)
		a.Exec(`INSERT INTO trend_notes (org_id, start_time, body) VALUES (1, $1, 'x')`, at)
	}
	first := func(name, zone string, want string) {
		t.Helper()
		for _, what := range []string{"events", "notes"} {
			var got []struct{ Timestamp, Start int64 }
			a.ok(anna, "GET", "/api/history/"+what+"?start=2026-07-02&end=2026-07-03"+zone, nil, &got)
			if len(got) == 0 {
				t.Errorf("%s, %s: none", name, what)
				continue
			}
			if at := time.UnixMilli(max(got[0].Timestamp, got[0].Start)).UTC().Format(time.RFC3339); at != want {
				t.Errorf("%s: the %s of the day begin at %s, want %s", name, what, at, want)
			}
		}
	}
	const rome, utc = "2026-07-01T22:30:00Z", "2026-07-02T21:30:00Z"
	first("the organization's zone", "", rome)
	first("another one", "&tz=UTC", utc)
	a.Exec(`UPDATE organizations SET timezone = NULL`)
	first("nobody's zone", "", utc)
	a.Exec(`UPDATE sites SET timezone = 'Europe/Rome'`)
	first("its site's zone", "", rome)
	a.Exec(`INSERT INTO sites (org_id, name, timezone) VALUES (1, 'Far', 'America/New_York')`)
	first("sites in two zones", "", utc)
}

func TestNotes(t *testing.T) {
	a := newHistoryAPI(t)
	now := time.Now().UnixMilli()
	var made struct{ ID int }
	a.ok(anna, "POST", "/api/history/notes", map[string]any{"tag_id": 1, "start": now - 1000, "body": " filter changed "}, &made)
	a.ok(boss, "POST", "/api/history/notes", map[string]any{"start": now - 5000, "end": now - 4000, "body": "stop"}, nil)
	a.refused(anna, "POST", "/api/history/notes", map[string]any{"tag_id": 6, "start": now, "body": "x"}, http.StatusForbidden, "tags_not_found")
	a.refused(anna, "POST", "/api/history/notes", map[string]any{"start": now, "end": now - 1, "body": "x"}, http.StatusBadRequest, "period")

	var got []TrendNote
	a.ok(anna, "GET", "/api/history/notes?start=now-1h&tag_ids=1", nil, &got)
	if len(got) != 2 || got[0].Editable || !got[1].Editable || got[1].Body != "filter changed" || got[1].CreatedBy != "anna" {
		t.Errorf("%+v", got)
	}
	a.ok(anna, "GET", "/api/history/notes?start=now-1h&tag_ids=3", nil, &got)
	if len(got) != 1 {
		t.Errorf("another tag's note: %+v", got)
	}
	a.ok(rival, "GET", "/api/history/notes?start=now-1h", nil, &got)
	if len(got) != 0 {
		t.Errorf("another organization's notes: %+v", got)
	}
	one := fmt.Sprintf("/api/history/notes/%d", made.ID)
	if w := a.do(bruno, "PUT", one, map[string]any{"start": now, "body": "no"}); w.Code != http.StatusForbidden {
		t.Errorf("another user's note changed: %d", w.Code)
	}
	if w := a.do(rival, "DELETE", one, nil); w.Code != http.StatusNotFound {
		t.Errorf("another organization's note deleted: %d", w.Code)
	}
	a.ok(anna, "PUT", one, map[string]any{"start": now, "body": "new"}, nil)
	a.ok(boss, "DELETE", one, nil, nil)
}

func TestReadingLeavesNoAuditRecord(t *testing.T) {
	a := newHistoryAPI(t)
	h := NewHistoryHandler(a.DB.DB)
	g := a.r.Group("/api/recorded", audit.Changes(a.DB.DB))
	g.POST("/query", h.Query)
	g.POST("/analysis", h.Analysis)
	g.POST("/notes", h.CreateNote)
	period := map[string]any{"tag_ids": []int{1}, "start": "now-1h", "end": "now"}
	a.ok(anna, "POST", "/api/recorded/query", period, nil)
	a.ok(anna, "POST", "/api/recorded/analysis", period, nil)
	a.ok(anna, "POST", "/api/recorded/notes", map[string]any{"start": time.Now().UnixMilli(), "body": "filter changed"}, nil)
	var actions string
	for range 50 { // the record is written beside the answer
		if err := a.QueryRowContext(t.Context(), `SELECT COALESCE(string_agg(action, ' '), '') FROM audit_logs`).Scan(&actions); err != nil {
			t.Fatal(err)
		}
		if actions != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if actions != "recorded.notes.create" {
		t.Errorf("recorded: %q", actions)
	}
}

func TestTheLongestIntervalOfTheInstallation(t *testing.T) {
	a := newHistoryAPI(t)
	a.Exec(`ALTER TABLE global_settings ADD COLUMN updated_at TIMESTAMPTZ`)
	a.r.PUT("/api/system/settings", NewSystemHandler(a.DB.DB, nil).UpdateSettings)
	longest := func() int {
		var got struct {
			MaxInterval int `json:"default_max_interval_s"`
		}
		a.ok(boss, "GET", "/api/history/storage?limit=1", nil, &got)
		return got.MaxInterval
	}
	for _, want := range []int{3600, 0} {
		a.ok(global, "PUT", "/api/system/settings", map[string]any{"historian_max_interval_s": want}, nil)
		if got := longest(); got != want {
			t.Errorf("stored every %d s, asked for %d", got, want)
		}
	}
	for _, wrong := range []int{-1, 31_536_001} {
		if w := a.do(global, "PUT", "/api/system/settings", map[string]any{"historian_max_interval_s": wrong}); w.Code != http.StatusBadRequest {
			t.Errorf("%d taken: %d %s", wrong, w.Code, w.Body)
		}
	}
	// What else the request says of the history is refused before anything is stored.
	if w := a.do(global, "PUT", "/api/system/settings", map[string]any{"historian_max_interval_s": 60, "historian_retention_days": 10}); w.Code != http.StatusConflict || longest() != 0 {
		t.Errorf("half stored: %d %s, every %d s", w.Code, w.Body, longest())
	}
}

func TestStorageSettings(t *testing.T) {
	a := newHistoryAPI(t)
	a.Put(1, time.Now().Add(-time.Hour), 1)
	a.Refresh()
	a.Exec(`INSERT INTO global_settings (key, value) VALUES ('historian_max_interval_s', '900')`)
	var got struct {
		Tags          []TagStorage
		Total         int
		MaxInterval   int `json:"default_max_interval_s"`
		RetentionDays int `json:"retention_days"`
	}
	a.ok(boss, "PUT", "/api/history/storage", map[string]any{"tag_ids": []int{1, 2}, "mode": "interval", "min_interval_ms": 60000, "max_interval_s": 0, "deadband": 0.5}, nil)
	a.ok(boss, "PUT", "/api/history/storage", map[string]any{"tag_ids": []int{1}, "max_interval_s": nil, "trend_line": "step"}, nil)
	a.ok(anna, "GET", "/api/history/storage?q=l&limit=2", nil, &got)
	if got.Total != 5 || len(got.Tags) != 2 || got.MaxInterval != 900 || got.RetentionDays != 365 {
		t.Fatalf("%+v", got)
	}
	a.ok(anna, "GET", "/api/history/storage?tag_ids=1,2,6", nil, &got)
	if len(got.Tags) != 2 {
		t.Fatalf("%+v", got)
	}
	lab, level := got.Tags[0], got.Tags[1]
	if level.Mode != "interval" || level.MinIntervalMs != 60000 || level.MaxIntervalS != nil || level.Line != "step" || level.Deadband != 0.5 ||
		level.Readings24h != 1 || level.LastAt == nil {
		t.Errorf("level %+v", level)
	}
	if lab.MaxIntervalS == nil || *lab.MaxIntervalS != 0 || lab.Line != "linear" || lab.LastAt != nil {
		t.Errorf("lab %+v", lab)
	}
	for name, change := range map[string]map[string]any{
		"no tags":                 {"mode": "all"},
		"nothing":                 {"tag_ids": []int{1}},
		"another mode":            {"tag_ids": []int{1}, "mode": "sometimes"},
		"a negative deadband":     {"tag_ids": []int{1}, "deadband": -1},
		"an interval of nothing":  {"tag_ids": []int{1}, "min_interval_ms": 0},
		"a field that is not one": {"tag_ids": []int{1}, "deadband_value": 1},
		"text":                    {"tag_ids": []int{1}, "max_interval_s": "10"},
	} {
		if w := a.do(boss, "PUT", "/api/history/storage", change); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	a.refused(boss, "PUT", "/api/history/storage", map[string]any{"tag_ids": []int{1, 6}, "mode": "all"}, http.StatusForbidden, "tags_not_found")
	a.ok(anna, "GET", "/api/history/storage?tag_ids=1", nil, &got)
	if got.Tags[0].Mode != "interval" {
		t.Error("a refused change was made in part")
	}
}

func TestViewsAreOfTheOrganizationsTags(t *testing.T) {
	a := newHistoryAPI(t)
	view := func(name, q string, replace bool) map[string]any {
		return map[string]any{"name": name, "query": q, "replace": replace}
	}
	a.ok(anna, "POST", "/api/trend-views", view("line", "pens=1:3b82f6,2&range=8h&fc=1", false), nil)
	a.refused(anna, "POST", "/api/trend-views", view("line", "pens=1&range=1h", false), http.StatusConflict, "name_taken")
	a.ok(anna, "POST", "/api/trend-views", view("line", "pens=1&range=1h", true), nil)
	a.refused(anna, "POST", "/api/trend-views", view("other", "pens=1,6&range=1h", false), http.StatusForbidden, "tags_not_found")
}
