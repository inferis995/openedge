package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// What a legal hold covers is not deleted with its tag, nor with what the tag
// is in, until the hold is released.
func TestATagUnderALegalHoldIsNotDeleted(t *testing.T) {
	d := dbtest.Open(t)
	run := func(q string) {
		t.Helper()
		if _, err := d.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	run(`TRUNCATE organizations, users RESTART IDENTITY CASCADE;
		INSERT INTO organizations (name) VALUES ('Acme'), ('Other');
		INSERT INTO sites (org_id, name) VALUES (1, 'Plant');
		INSERT INTO areas (site_id, name) VALUES (1, 'Line');
		INSERT INTO gateways (area_id, name, driver_type, connection_config) VALUES (1, 'PLC', 'S7', '{}');
		INSERT INTO tags (gateway_id, code, alias, data_type) VALUES (1, 'DB1.DBD0', 'level', 'REAL'), (1, 'DB1.DBD4', 'flow', 'REAL'), (1, 'DB1.DBD8', 'new', 'REAL');
		INSERT INTO tag_history (time, tag_id, value) VALUES (NOW() - INTERVAL '1 day', 1, 1), (NOW() - INTERVAL '1 day', 2, 1);
		INSERT INTO legal_holds (org_id, name, data_class, tag_ids) VALUES (1, 'Case 7', 'history', '{1}'), (1, 'Emails', 'reports', '{}'), (2, 'Not ours', 'all', '{}');
		INSERT INTO legal_holds (org_id, name, data_class, to_time) VALUES (1, 'Last year', 'all', NOW() - INTERVAL '300 days')`)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.UserKey, jwt.MapClaims{"role": "admin", "org_id": nil, "user_id": float64(1)})
		c.Set(middleware.ContextKeyOrganizationID, 1)
	})
	r.DELETE("/tags/:id", NewTagsHandler(d, nil, nil, nil).Delete)
	r.DELETE("/gateways/:id", NewGatewaysHandler(d, nil, nil).Delete)
	r.DELETE("/areas/:id", NewAreasHandler(d, nil).Delete)
	r.DELETE("/sites/:id", NewSitesHandler(d, nil, nil).Delete)
	r.DELETE("/organizations/:id", NewOrganizationsHandler(d, nil, nil).Delete)
	remove := func(path string) (int, string) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodDelete, path, http.NoBody))
		return w.Code, w.Body.String()
	}
	refused := func(hold string, paths ...string) {
		t.Helper()
		for _, path := range paths {
			if code, answer := remove(path); code != http.StatusConflict || !strings.Contains(answer, `"legal_hold"`) || !strings.Contains(answer, hold) {
				t.Errorf("%s: %d %s", path, code, answer)
			}
		}
	}
	refused("Case 7", "/tags/1?force=true", "/gateways/1", "/areas/1", "/sites/1", "/organizations/1")
	if code, answer := remove("/tags/2"); code != http.StatusNoContent {
		t.Errorf("a tag no hold covers: %d %s", code, answer)
	}

	// A hold without tags covers all those of its organization that have values.
	run(`UPDATE legal_holds SET released_at = NOW() WHERE name = 'Case 7'; INSERT INTO legal_holds (org_id, name, data_class) VALUES (1, 'Audit 2026', 'all')`)
	refused("Audit 2026", "/tags/1", "/gateways/1")
	if code, answer := remove("/tags/3"); code != http.StatusNoContent {
		t.Errorf("a tag without values: %d %s", code, answer)
	}
	run(`UPDATE legal_holds SET released_at = NOW() WHERE name = 'Audit 2026'`)
	if code, answer := remove("/organizations/1"); code >= 300 {
		t.Errorf("once released: %d %s", code, answer)
	}
}
