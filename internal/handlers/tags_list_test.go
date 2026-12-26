package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// The list of the tags is filtered and put in order by the database, page by page.
func TestTheListOfTagsIsFilteredAndSorted(t *testing.T) {
	conn := plantDB(t)
	addTag(t, conn, 201, 101, "pump", "M4.0", "BOOL", "historize = false, sort_order = 2")
	addTag(t, conn, 202, 101, "Level", "MD0", "REAL", "historize = true, sort_order = 1")
	addTag(t, conn, 203, 103, "energy", "5/1", "REAL", "historize = true, sort_order = 3")
	for _, q := range []string{
		`INSERT INTO alarm_definitions (tag_id, alarm_type, severity, message) VALUES (201, 'bool_true', 'warning', 'on'), (202, 'high', 'warning', 'high')`,
		`INSERT INTO alarm_events (tag_id, alarm_type, severity, message, status) VALUES (201, 'bool_true', 'warning', 'on', 'ACTIVE'), (202, 'high', 'warning', 'high', 'CLEARED')`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	h := NewTagsHandler(conn, nil, nil, nil)
	r := gin.New()
	r.GET("/tags", func(c *gin.Context) {
		c.Set(middleware.UserKey, jwt.MapClaims{"role": "admin", "org_id": float64(101)})
	},
		middleware.OrganizationContext(), h.List)
	for query, want := range map[string]string{
		"":                            "Level pump energy",
		"sort=alias":                  "energy Level pump",
		"sort=-alias":                 "pump Level energy",
		"sort=code":                   "energy pump Level",
		"driver_type=MBUS":            "energy",
		"historize=true&sort=alias":   "energy Level",
		"alarms=true":                 "Level pump",
		"alarms=false":                "energy",
		"in_alarm=true":               "pump",
		"sort=alias&limit=1&offset=1": "Level",
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/tags?"+query, http.NoBody))
		var tags []struct{ Alias string }
		if err := json.Unmarshal(w.Body.Bytes(), &tags); err != nil {
			t.Fatalf("%s: %d %s", query, w.Code, w.Body)
		}
		got := make([]string, len(tags))
		for i, tag := range tags {
			got[i] = tag.Alias
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%q gives %q, not %q", query, s, want)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/tags?sort=id", http.NoBody))
	if w.Code != http.StatusBadRequest {
		t.Errorf("an order that is not there: %d", w.Code)
	}
}
