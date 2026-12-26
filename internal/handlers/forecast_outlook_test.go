package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/buildingstest"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/forecast"
	"github.com/ralph/industrial-edge-middleware/internal/history/historytest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// asUser runs a handler as a user of an organization with a role.
func asUser(h gin.HandlerFunc, org, user int, role, target, id, body string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodPost, target, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if id != "" {
		c.Params = gin.Params{{Key: "id", Value: id}}
	}
	c.Set(middleware.UserKey, jwt.MapClaims{"role": role, "org_id": float64(org), "user_id": float64(user)})
	c.Set(middleware.ContextKeyOrganizationID, org)
	h(c)
	return w
}

// questionDB is a real Postgres (OPENEDGE_TEST_DSN) where tag 1 of
// organization 1 has a history that goes down; organization 2 has tag 21.
func questionDB(t *testing.T) *ForecastHandler {
	t.Helper()
	conn := buildingstest.Open(t)
	historytest.Extend(t, conn)
	ctx := context.Background()
	for _, q := range []string{
		`ALTER TABLE organizations ADD COLUMN timezone TEXT`,
		`ALTER TABLE sites ADD COLUMN timezone TEXT`,
		`CREATE TABLE IF NOT EXISTS users (id SERIAL PRIMARY KEY, username TEXT, full_name TEXT)`,
		`INSERT INTO users (username) VALUES ('anna'), ('bruno')`,
		`CREATE TABLE tag_forecasts (tag_id INT PRIMARY KEY, status TEXT, kind TEXT, risks JSONB NOT NULL DEFAULT '[]')`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.MigrateEnergy(ctx, conn)
	db.MigrateMES(ctx, conn)
	db.MigrateForecastOutlook(ctx, conn)
	level := map[time.Time]float64{}
	for i := 0; i <= 24*20; i++ {
		level[time.Now().Add(-time.Duration(i)*time.Hour)] = 20 + 0.1*float64(i)
	}
	buildingstest.History(t, conn, 1, level)
	return NewForecastHandler(conn, nil)
}

const askLevel = `{"kind":"reach","tag_id":1,"target":10,"created_by":2,"id":77}`

func TestForecastQuestionPreview(t *testing.T) {
	h := questionDB(t)
	const ask = "/?kind=reach&tag_id=1&target=10"
	w := asUser(h.PreviewQuestion, 1, 1, "viewer", ask, "", "")
	var q forecast.Question
	if err := json.Unmarshal(w.Body.Bytes(), &q); err != nil || w.Code != http.StatusOK || q.Answer == nil || q.Answer.State != forecast.OutlookExpected {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	for _, q := range []string{ask, ask + "&OrgID=1", ask + "&org_id=1"} {
		if w = asUser(h.PreviewQuestion, 2, 3, "admin", q, "", ""); w.Code != http.StatusBadRequest {
			t.Errorf("another organization's tag, %s: %d %s", q, w.Code, w.Body)
		}
	}
	if w = asUser(h.PreviewQuestion, 1, 1, "admin", "/?kind=total&meter_id=1", "", ""); w.Code != http.StatusBadRequest {
		t.Errorf("energy module off: %d %s", w.Code, w.Body)
	}
	if w = asUser(h.SuggestQuestions, 1, 1, "viewer", "/?tag_id=0", "", ""); w.Code != http.StatusBadRequest {
		t.Errorf("no such tag: %d", w.Code)
	}
}

// Who may change and delete a saved question: its author, or an admin.
func TestForecastQuestionPermissions(t *testing.T) {
	h := questionDB(t)
	var q forecast.Question
	w := asUser(h.CreateQuestion, 1, 1, "operator", "/", "", askLevel)
	if err := json.Unmarshal(w.Body.Bytes(), &q); err != nil || w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if q.CreatedBy == nil || *q.CreatedBy != 1 || q.Author != "anna" || q.ID == 77 {
		t.Errorf("the author is who asks: %+v", q)
	}
	id := fmt.Sprint(q.ID)
	change := `{"kind":"reach","tag_id":1,"target":5}`
	for _, c := range []struct {
		name      string
		org, user int
		role      string
		update    int
	}{
		{"another user", 1, 2, "operator", http.StatusForbidden},
		{"another organization's admin", 2, 3, "admin", http.StatusNotFound},
		{"the author", 1, 1, "operator", http.StatusOK},
		{"an admin", 1, 2, "admin", http.StatusOK},
	} {
		body := change
		if c.org == 2 {
			body = `{"kind":"reach","tag_id":21,"target":5}`
		}
		if w := asUser(h.UpdateQuestion, c.org, c.user, c.role, "/", id, body); w.Code != c.update {
			t.Errorf("%s changes it: %d %s, want %d", c.name, w.Code, w.Body, c.update)
		}
	}
	// An admin's change leaves it its author's.
	if saved, err := h.outlooks().Question(context.Background(), 1, q.ID); err != nil || saved.Author != "anna" || *saved.Target != 5 {
		t.Errorf("after the admin: %+v, %v", saved, err)
	}
	if w := asUser(h.DeleteQuestion, 1, 2, "operator", "/", id, ""); w.Code != http.StatusForbidden {
		t.Errorf("another user deletes it: %d", w.Code)
	}
	if w := asUser(h.ListQuestions, 2, 3, "admin", "/", "", ""); w.Body.String() != "[]" {
		t.Errorf("organization 2 reads %s", w.Body)
	}
	if w := asUser(h.Upcoming, 1, 2, "viewer", "/", "", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"source":"question"`) {
		t.Errorf("upcoming: %d %s", w.Code, w.Body)
	}
	if w := asUser(h.DeleteQuestion, 1, 1, "operator", "/", id, ""); w.Code != http.StatusOK {
		t.Errorf("the author deletes it: %d", w.Code)
	}
}
