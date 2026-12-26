package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	appdb "github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// The figures that are kept for everyone who asks (the OEE, the KPIs) and the
// history: an account limited to an area finds there its own part, also right
// after somebody without limits has asked, and the other way round.
func TestTheFiguresOfALimitedAccount(t *testing.T) {
	f := newOEE(t)
	t.Setenv("OPENEDGE_OEE_OVERVIEW_TTL", "1m")
	for _, q := range []string{
		`INSERT INTO areas (site_id, name) VALUES (1, 'Packing')`,                                                           // 3
		`INSERT INTO gateways (area_id, name) VALUES (3, 'PLC 2')`,                                                          // 3
		`INSERT INTO tags (gateway_id, code, alias, data_type) VALUES (3, '8', 'run2', 'BOOL'), (3, '9', 'level2', 'REAL')`, // 8, 9
		`CREATE TABLE users (id INT PRIMARY KEY, org_id INT, username TEXT)`,
		`INSERT INTO users VALUES (1, 1, 'all'), (2, 1, 'packing')`,
		`INSERT INTO user_areas VALUES (2, 3)`,
		`CREATE TABLE custom_kpis (id SERIAL PRIMARY KEY, name TEXT NOT NULL, tag_id INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			aggregation TEXT NOT NULL, window_minutes INT NOT NULL DEFAULT 1440, unit TEXT DEFAULT '', multiplier DOUBLE PRECISION DEFAULT 1.0,
			good_when TEXT DEFAULT 'up', target_value DOUBLE PRECISION, active BOOLEAN NOT NULL DEFAULT true)`,
	} {
		f.Exec(q)
	}
	appdb.MigrateCustomKPIs(context.Background(), f.DB.DB)
	f.Exec(`INSERT INTO custom_kpis (name, tag_id, aggregation) VALUES ('Level', 1, 'avg'), ('Level 2', 9, 'avg')`)
	f.profile("Line 1", runTag, 0, 0, 0)
	second := f.profile("Line 2", 8, 0, 0, 0)
	f.Exec(`UPDATE oee_profiles SET area_id = 3 WHERE id = $1`, second)
	f.profile("Of both", 8, producedTag, 0, 0)
	f.Exec(`UPDATE oee_profiles SET area_id = 3 WHERE name = 'Of both'`)
	now := time.Now()
	for _, tag := range []int{1, runTag, 8, 9} {
		f.Put(tag, now.Add(-time.Hour), 1)
	}

	oee, kpis, hist, storage := NewOEEHandler(f.DB.DB), NewCustomKPIsHandler(f.DB.DB), NewHistoryHandler(f.DB.DB), NewStorageHandler(f.DB.DB)
	export := NewOEEExportHandler(f.DB.DB, oee, NewLossesHandler(f.DB.DB, oee))
	user := 1
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.ContextKeyOrganizationID, 1)
		c.Set(middleware.UserKey, jwt.MapClaims{"role": "admin", "user_id": float64(user), "username": "x", "org_id": float64(1)})
	}, plantscope.Guard(f.DB.DB, func(*gin.Context) (int, bool) { return user, true }))
	r.GET("/api/oee", oee.Snapshot)
	r.GET("/api/oee/history", oee.History)
	r.GET("/api/oee/hierarchy", oee.Hierarchy)
	r.GET("/api/oee/export/profiles.csv", export.ExportProfilesCSV)
	r.POST("/api/oee/recompute", NewOEEHistoryHandler(f.DB.DB, oee).Recompute)
	r.GET("/api/custom-kpis", kpis.List)
	r.GET("/api/history/query", hist.Query)
	r.POST("/api/history/query", hist.Query)
	r.GET("/api/history/notes", hist.ListNotes)
	r.POST("/api/history/notes", hist.CreateNote)
	r.PUT("/api/history/notes/:id", hist.UpdateNote)
	r.DELETE("/api/history/notes/:id", hist.DeleteNote)
	r.GET("/api/history/storage", storage.List)
	r.PUT("/api/history/storage", storage.Update)
	do := func(method, path, body string) (int, string) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), method, "/api"+path, strings.NewReader(body)))
		return w.Code, w.Body.String()
	}
	expect := func(status int, method, path, body string) string {
		t.Helper()
		code, out := do(method, path, body)
		if code != status {
			t.Errorf("user %d, %s %s: %d, want %d: %s", user, method, path, code, status, out)
		}
		return out
	}
	// has: every word that must be there, and with a minus those that must not.
	has := func(path string, words ...string) {
		t.Helper()
		out := expect(200, http.MethodGet, path, "")
		for _, w := range words {
			if word, not := strings.CutPrefix(w, "-"); strings.Contains(out, word) == not {
				t.Errorf("user %d, %s: %q there: %v\n%s", user, path, word, !not, out)
			}
		}
	}
	days := func() (n int) {
		var out []OEEHistoryPoint
		if err := json.Unmarshal([]byte(expect(200, http.MethodGet, "/oee/history", "")), &out); err != nil {
			t.Fatal(err)
		}
		return len(out)
	}
	note := func(tag string) string {
		var made struct{ ID json.Number }
		_ = json.Unmarshal([]byte(expect(201, http.MethodPost, "/history/notes", `{"start":`+millis(now.Add(-time.Hour))+`,"body":"note of `+tag+`","tag_id":`+tag+`}`)), &made)
		return made.ID.String()
	}
	elsewhere, own := note("1"), note("9")
	for _, who := range []int{1, 2, 1, 2} {
		user = who
		lines := []string{`"Line 1"`, `"Line 2"`, `"Of both"`}
		csv := []string{"Line 1", "Line 2", "Of both"}
		figures := []string{`"Level"`, `"Level 2"`}
		notes := []string{"note of 1", "note of 9"}
		tags := []string{`"level"`, `"level2"`, `"total":8`}
		if who == 2 {
			lines[0], lines[2], csv[0], csv[2], figures[0], notes[0] = "-"+lines[0], "-"+lines[2], "-"+csv[0], "-"+csv[2], "-"+figures[0], "-"+notes[0]
			tags = []string{`-"level"`, `"level2"`, `"total":2`}
		}
		has("/oee", lines...)
		has("/oee/hierarchy", lines...)
		has("/oee/export/profiles.csv", csv...)
		has("/custom-kpis", figures...)
		has("/history/notes", notes...)
		has("/history/storage", tags...)
		if n := days(); n != trendDays {
			t.Errorf("user %d: a trend of %d days", who, n)
		}
	}
	has("/history/query?tag_ids=9", `"series"`)
	expect(404, http.MethodGet, "/history/query?tag_ids=1", "")
	expect(403, http.MethodGet, "/history/query?tag_ids=1,9", "")
	expect(403, http.MethodPost, "/history/query", `{"tag_ids":[1]}`)
	expect(403, http.MethodPut, "/history/storage", `{"tag_ids":[1],"historize":false}`)
	expect(200, http.MethodPut, "/history/storage", `{"tag_ids":[9],"trend_line":"step"}`)
	expect(403, http.MethodPost, "/oee/recompute", `{"from":"now-1d"}`)
	body := `{"start":` + millis(now) + `,"body":"changed"}`
	expect(404, http.MethodPut, "/history/notes/"+elsewhere, body)
	expect(404, http.MethodDelete, "/history/notes/"+elsewhere, "")
	expect(200, http.MethodPut, "/history/notes/"+own, body)

	// Without lines of its own it has no figure of the platform's settings.
	f.Exec(`DELETE FROM oee_profiles`)
	f.Exec(`DELETE FROM organizations WHERE id = 2`)
	f.Exec(`INSERT INTO global_settings (key, value) VALUES ('oee_run_time_tag', '3')`)
	has("/oee", `-"legacy":{`)
}

func millis(t time.Time) string { b, _ := json.Marshal(t.UnixMilli()); return string(b) }
