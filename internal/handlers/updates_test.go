package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// The routes /organizations/:id/… name the organization in the path: its own
// administrator uses them, another's does not.
func TestOrganizationAdministratorsUseTheirOwnRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := schemaDB(t,
		`CREATE TABLE webhooks (id SERIAL, org_id INT, url TEXT, secret TEXT, events TEXT[], enabled BOOLEAN DEFAULT TRUE,
			created_at TIMESTAMPTZ DEFAULT NOW(), last_triggered_at TIMESTAMPTZ, last_status_code INT, last_error TEXT)`,
		`CREATE TABLE edge_releases (id INT, version TEXT, release_notes TEXT, artifact_url TEXT, sha256_checksum TEXT, published_at TIMESTAMPTZ)`,
		`CREATE TABLE org_update_approvals (org_id INT, release_id INT, approved_by INT, approved_at TIMESTAMPTZ, status TEXT,
			started_at TIMESTAMPTZ, completed_at TIMESTAMPTZ, error_msg TEXT)`,
		`CREATE TABLE security_events (org_id INT, event_type TEXT, severity TEXT, actor TEXT, resource TEXT, detail JSONB)`,
		`CREATE TABLE audit_logs (id SERIAL)`,
		`INSERT INTO edge_releases VALUES (7, '2.0', '', 'https://example.test/a', 'x', NOW())`,
		`INSERT INTO org_update_approvals (org_id, release_id, status) VALUES (2, 7, 'pending')`)
	wh, up := NewWebhooksHandler(db), NewUpdatesHandler(db)
	claims := jwt.MapClaims{"user_id": float64(5), "role": "admin", "org_id": float64(2)}
	r := gin.New()
	g := r.Group("/organizations/:id", func(c *gin.Context) { c.Set(middleware.UserKey, claims) })
	g.GET("/webhooks", wh.List)
	g.GET("/update", up.GetPendingUpdate)
	g.POST("/approve-update", up.ApproveUpdate)
	box := r.Group("/edge", func(c *gin.Context) { c.Set(middleware.APIKeyContextKey, 2) })
	box.GET("/update-check", up.EdgeUpdateCheck)
	box.POST("/update-status", up.EdgeUpdateStatus)
	call := func(method, path, body string) (int, string) {
		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	for path, want := range map[string]int{
		"/organizations/2/webhooks": 200, "/organizations/2/update": 200,
		"/organizations/1/webhooks": 403, "/organizations/1/update": 403,
	} {
		if code, body := call(http.MethodGet, path, ""); code != want {
			t.Errorf("GET %s: %d %s, want %d", path, code, body, want)
		}
	}
	if code, _ := call(http.MethodPost, "/organizations/1/approve-update", `{"release_id": 7}`); code != 403 {
		t.Errorf("approving for another organization: %d", code)
	}

	// The box takes the update, fails to apply it and says so in the words of
	// an older agent: it is not offered the release again until it is
	// approved again.
	offered := func() bool {
		_, body := call(http.MethodGet, "/edge/update-check?current_version=1.0", "")
		return strings.Contains(body, `"update_available":true`)
	}
	approve := func() {
		t.Helper()
		if code, body := call(http.MethodPost, "/organizations/2/approve-update", `{"release_id": 7}`); code != 200 {
			t.Fatalf("approve: %d %s", code, body)
		}
	}
	approve()
	if !offered() {
		t.Fatal("an approved release is not offered")
	}
	if code, body := call(http.MethodPost, "/edge/update-status", `{"release_id": 7, "status": "updating"}`); code != 200 {
		t.Fatalf("updating: %d %s", code, body)
	}
	if code, body := call(http.MethodPost, "/edge/update-status", `{"release_id": 7, "status": "apply_failed", "error_msg": "no space"}`); code != 200 {
		t.Fatalf("apply_failed: %d %s", code, body)
	}
	if offered() {
		t.Error("a release that failed is offered again by itself")
	}
	if _, body := call(http.MethodGet, "/organizations/2/update", ""); !strings.Contains(body, `"status":"failed"`) || !strings.Contains(body, "no space") {
		t.Errorf("the administrator is not told: %s", body)
	}
	approve()
	if !offered() {
		t.Error("approved again, it is not offered")
	}
	var events int
	for end := time.Now().Add(5 * time.Second); events == 0 && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if err := db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM security_events WHERE org_id = 2 AND event_type = 'ota_failed'
			AND detail->>'error_msg' = 'no space'`).Scan(&events); err != nil {
			t.Fatal(err)
		}
	}
	if events != 1 {
		t.Errorf("%d security events of the failure", events)
	}
}

func TestStatementFilterRefusesWhatIsNotADate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for query, want := range map[string]bool{"": true, "from=2026-01-01&to=2026-02-01": true, `from=1'"`: false, "to=yesterday": false} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
		c.Request.URL.RawQuery = query
		if _, ok := statementFilter(c); ok != want || (!want && w.Code != http.StatusBadRequest) {
			t.Errorf("%q: %v, HTTP %d", query, ok, w.Code)
		}
	}
}
