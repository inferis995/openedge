package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/i3x"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

func newI3XHistory(t *testing.T) *historyAPI {
	t.Helper()
	d := historytest.New(t)
	d.Exec(`UPDATE organizations SET timezone = 'Europe/Rome'`)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		var u login
		if json.Unmarshal([]byte(c.GetHeader("X-Test")), &[]any{&u.org, &u.user, &u.name, &u.role}) == nil && u.org > 0 {
			c.Set(middleware.ContextKeyOrganizationID, u.org)
		}
	})
	r.GET("/api/i3x/v1/properties/:id/history", NewI3XHandler(d.DB, nil, nil).GetPropertyHistory)
	return &historyAPI{DB: d, r: r}
}

// The newest samples come first in priority, page by page back to the start,
// and none is lost or given twice.
func TestI3XHistoryPages(t *testing.T) {
	api := newI3XHistory(t)
	t0 := time.Date(2026, 5, 20, 6, 0, 0, 0, time.UTC)
	api.Put(1, t0.Add(-3*time.Hour), 100)
	for i := range 25 {
		api.Put(1, t0.Add(time.Duration(i)*time.Second), float64(i))
	}
	query := url.Values{"from": {"2026-05-20 08:00"}, "to": {"2026-05-20T07:00:00Z"}, "limit": {"10"}} // eight in Rome
	var seen []float64
	for page := 1; ; page++ {
		var r i3x.PropertyHistory
		api.ok(boss, http.MethodGet, "/api/i3x/v1/properties/tag-1/history?"+query.Encode(), nil, &r)
		if !r.From.Equal(t0) || r.Count != len(r.Items) || r.Before == nil {
			t.Fatalf("page %d: %+v", page, r)
		}
		var values []float64
		for _, p := range r.Items {
			if p.Quality != i3x.QualityGood {
				t.Errorf("%+v", p)
			}
			values = append(values, p.Value.(float64))
		}
		seen = append(values, seen...)
		if !r.Truncated {
			if r.Next != nil || page != 3 || r.Before.Value != 100.0 || !r.Before.Timestamp.Equal(t0.Add(-3*time.Hour)) {
				t.Errorf("the last page, the %dth: %+v", page, r)
			}
			break
		}
		if r.Next == nil || len(r.Items) != 10 || r.Before.Value != values[0]-1 {
			t.Fatalf("page %d: %+v", page, r)
		}
		query.Set("to", r.Next.Format(time.RFC3339Nano))
	}
	if want := fmt.Sprint([]float64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24}); fmt.Sprint(seen) != want {
		t.Errorf("%v", seen)
	}
}

// Values are of the property's type, qualities on the i3X scale, and a value
// that did not change is there all the same.
func TestI3XHistoryValues(t *testing.T) {
	api := newI3XHistory(t)
	now := time.Now().Truncate(time.Second)
	at := func(minutes int) time.Time { return now.Add(time.Duration(minutes) * time.Minute) }
	ask := func(tag int) i3x.PropertyHistory {
		t.Helper()
		var r i3x.PropertyHistory
		api.ok(boss, http.MethodGet, fmt.Sprintf("/api/i3x/v1/properties/tag-%d/history", tag), nil, &r)
		return r
	}
	api.Put(1, at(-60*72), 75)
	if r := ask(1); len(r.Items) != 0 || r.Before == nil || r.Before.Value != 75.0 || r.Before.Quality != i3x.QualityGood || r.Truncated {
		t.Errorf("held for three days: %+v", r)
	}
	api.Put(2, at(-30), 4)
	api.DB.Exec(`UPDATE tag_history SET quality = 1 WHERE tag_id = 2`)
	api.Bad(2, at(-20))
	if r := ask(2); len(r.Items) != 2 || r.Before != nil || r.Items[0].Value != 4.0 || r.Items[0].Quality != i3x.QualityUncertain ||
		r.Items[1].Value != nil || r.Items[1].Quality != i3x.QualityBad || !r.Items[1].Timestamp.Equal(at(-20)) {
		t.Errorf("uncertain, then bad: %+v", r)
	}
	api.Put(3, at(-10), 1)
	if r := ask(3); len(r.Items) != 1 || r.Items[0].Value != true {
		t.Errorf("a boolean: %+v", r)
	}
	api.DB.Exec(`INSERT INTO tag_history (time, tag_id, text_value) VALUES ($1, 5, 'pane'), ($2, 5, 'pizza'), ($3, 5, 'pane')`, at(-90), at(-10), at(-5))
	if r := ask(5); len(r.Items) != 2 || r.Items[0].Value != "pizza" || r.Items[1].Value != "pane" || r.Before == nil || r.Before.Value != "pane" {
		t.Errorf("a text: %+v", r)
	}
}

func TestI3XHistoryRefusals(t *testing.T) {
	api := newI3XHistory(t)
	for query, want := range map[string]int{
		"tag-1/history?from=ieri":                      http.StatusBadRequest,
		"tag-1/history?to=2026-13-40":                  http.StatusBadRequest,
		"tag-1/history?limit=9000":                     http.StatusBadRequest,
		"tag-1/history?limit=0":                        http.StatusBadRequest,
		"tag-1/history?limit=tutti":                    http.StatusBadRequest,
		"tag-1/history?from=2026-05-02&to=2026-05-01":  http.StatusBadRequest,
		"1x/history":                                   http.StatusBadRequest,
		"tag-6/history":                                http.StatusForbidden,
		"tag-600/history":                              http.StatusNotFound,
		"tag-1/history?from=today-1d&to=now&limit=100": http.StatusOK,
		"tag-1/history?to=2026-05-01":                  http.StatusOK,
	} {
		if w := api.do(boss, http.MethodGet, "/api/i3x/v1/properties/"+query, nil); w.Code != want {
			t.Errorf("%s: %d, want %d: %s", query, w.Code, want, w.Body)
		}
	}
}
