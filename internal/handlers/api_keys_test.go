package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/apikeys"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// apiKeyRoutes are the keys' routes, as the administrator of the organization in
// X-Test-Org, and a route for each thing a key opens.
func apiKeyRoutes(t *testing.T) (conn *sql.DB, call func(method, path, body string, headers ...string) (int, string)) {
	t.Helper()
	conn = testDB(t)
	for _, q := range []string{
		`DROP TABLE IF EXISTS org_api_keys, edge_agents CASCADE`,
		`CREATE TABLE edge_agents (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE org_api_keys (id SERIAL PRIMARY KEY, org_id INT NOT NULL, name TEXT, key_prefix TEXT, key_hash TEXT, edge_agent_id INT,
			created_at TIMESTAMPTZ DEFAULT NOW(), last_used_at TIMESTAMPTZ, revoked_at TIMESTAMPTZ)`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	db.MigrateAPIKeys(t.Context(), conn)

	r := gin.New()
	h := NewAPIKeysHandler(conn)
	keys := r.Group("/organizations/:id/api-keys", func(c *gin.Context) {
		org, _ := strconv.ParseFloat(c.GetHeader("X-Test-Org"), 64)
		c.Set(middleware.UserKey, jwt.MapClaims{"user_id": 1.0, "username": "anna", "role": "admin", "org_id": org})
	})
	keys.POST("", h.Create)
	keys.GET("", h.List)
	keys.DELETE("/:key_id", h.Revoke)
	for _, scope := range apikeys.Scopes {
		r.GET("/open/"+scope, middleware.RequireAPIKey(conn, scope), func(c *gin.Context) { c.JSON(http.StatusOK, c.GetInt(middleware.APIKeyContextKey)) })
	}
	call = func(method, path, body string, headers ...string) (int, string) {
		req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	return conn, call
}

func TestAPIKeysThatCannotBeAsked(t *testing.T) {
	_, call := apiKeyRoutes(t)
	for body, says := range map[string]string{
		`{"name":"x"}`:                    "scopes",
		`{"name":"x","scopes":["admin"]}`: "admin",
		`{"scopes":["edge"]}`:             "name",
		`{"name":"x","scopes":["edge"],"expires_at":"2001-01-01T00:00:00Z"}`: "expires_at",
		`{"name":"x","scopes":["edge"],"expires_at":"tomorrow"}`:             "tomorrow",
	} {
		if code, out := call(http.MethodPost, "/organizations/7/api-keys", body, "X-Test-Org", "7"); code != http.StatusBadRequest || !strings.Contains(out, says) {
			t.Errorf("%s: %d %s", body, code, out)
		}
	}
}

// From the request that makes a key to the machine that uses it.
func TestAPIKeyFromTheRequestToTheMachine(t *testing.T) {
	conn, call := apiKeyRoutes(t)
	end := time.Now().Add(90 * 24 * time.Hour).UTC().Truncate(time.Second)
	code, out := call(http.MethodPost, "/organizations/7/api-keys",
		`{"name":"Calendar","scopes":["occupancy"],"expires_at":"`+end.Format(time.RFC3339)+`"}`, "X-Test-Org", "7")
	var made struct {
		ID        int       `json:"id"`
		Key       string    `json:"key"`
		Scopes    []string  `json:"scopes"`
		CreatedBy string    `json:"created_by"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal([]byte(out), &made); err != nil || code != http.StatusCreated || made.Key == "" || made.CreatedBy != "anna" || !made.ExpiresAt.Equal(end) {
		t.Fatalf("%d %s %v", code, out, err)
	}
	if _, out = call(http.MethodGet, "/organizations/7/api-keys", "", "X-Test-Org", "7"); !strings.Contains(out, `"Calendar"`) || strings.Contains(out, made.Key) {
		t.Errorf("the list: %s", out)
	}

	if code, out = call(http.MethodGet, "/open/occupancy", "", "X-API-Key", made.Key); code != http.StatusOK || out != "7" {
		t.Errorf("its own route: %d %s", code, out)
	}
	if code, out = call(http.MethodGet, "/open/edge", "", "X-API-Key", made.Key); code != http.StatusForbidden || !strings.Contains(out, "occupancy") {
		t.Errorf("a box's route: %d %s", code, out)
	}
	if code, _ = call(http.MethodGet, "/open/occupancy", ""); code != http.StatusUnauthorized {
		t.Errorf("no key: %d", code)
	}
	expire(t, conn, made.ID)
	if code, out = call(http.MethodGet, "/open/occupancy", "", "X-API-Key", made.Key); code != http.StatusUnauthorized || !strings.Contains(out, "expired on") {
		t.Errorf("after the end: %d %s", code, out)
	}

	path := "/organizations/7/api-keys/" + strconv.Itoa(made.ID)
	if code, _ = call(http.MethodDelete, path, "", "X-Test-Org", "8"); code != http.StatusForbidden {
		t.Errorf("an administrator of another organization revokes it: %d", code)
	}
	if code, _ = call(http.MethodDelete, path, "", "X-Test-Org", "7"); code != http.StatusNoContent {
		t.Errorf("revoking: %d", code)
	}
	if code, _ = call(http.MethodDelete, path, "", "X-Test-Org", "7"); code != http.StatusNotFound {
		t.Errorf("revoking again: %d", code)
	}
}

func expire(t *testing.T, conn *sql.DB, id int) {
	t.Helper()
	if _, err := conn.ExecContext(t.Context(), `UPDATE org_api_keys SET expires_at = NOW() - INTERVAL '1 second' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
}
