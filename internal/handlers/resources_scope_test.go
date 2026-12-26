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

	"github.com/ralph/industrial-edge-middleware/internal/buildingstest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
	"github.com/ralph/industrial-edge-middleware/internal/resources"
)

// An account limited to an area sees and books the resources of that area,
// though a booking names its resource by a code.
func TestResourcesOfALimitedAccount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	database := buildingstest.Open(t)
	ctx := context.Background()
	for _, q := range []string{
		`CREATE TABLE audit_logs (id BIGSERIAL PRIMARY KEY, user_id INT, username TEXT, action TEXT, ip_address TEXT, user_agent TEXT,
			details JSONB, success BOOLEAN, org_id INT, created_at TIMESTAMPTZ DEFAULT NOW())`,
		`CREATE TABLE users (id INT PRIMARY KEY, org_id INT)`,
		`CREATE TABLE user_sites (user_id INT, site_id INT)`,
		`CREATE TABLE user_areas (user_id INT, area_id INT)`,
		`INSERT INTO users VALUES (1, 1), (2, 1)`,
		`INSERT INTO user_areas VALUES (2, 1)`,
		`INSERT INTO areas (id, site_id, name) VALUES (30, 1, 'Piano 2')`,
		`INSERT INTO gateways (id, area_id, name, driver_type) VALUES (30, 30, 'BMS 2', 'BACNET')`,
		`INSERT INTO tags (id, gateway_id, code) VALUES (300, 30, 'BV:1')`,
		`INSERT INTO resources (org_id, code, site_id, command_tag_id) VALUES (1, 'MIA', 1, 1), (1, 'ALTRA', 1, 300)`,
		`INSERT INTO resources (org_id, code) VALUES (1, 'COMUNE')`,
	} {
		if _, err := database.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	h := &ResourcesHandler{Store: &resources.Store{DB: database}}
	user := 1
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set(middleware.ContextKeyOrganizationID, 1) },
		plantscope.Guard(database, func(*gin.Context) (int, bool) { return user, true }))
	g := r.Group("/api/resources")
	g.GET("", h.ListResources)
	g.PUT("/:id/mode", h.SetMode)
	g.GET("/:id/plan", h.Plan)
	g.GET("/bookings", h.ListBookings)
	g.POST("/bookings", h.SaveBooking)
	g.PUT("/bookings/:id", h.SaveBooking)
	g.DELETE("/bookings/:id", h.DeleteBooking)
	g.GET("/customers", h.Customers)
	g.GET("/kpis", h.KPIs)
	g.GET("/settings", h.GetSettings)
	g.PUT("/settings", h.PutSettings)
	call := func(method, path, body string) (int, string) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequestWithContext(ctx, method, "/api/resources"+path, strings.NewReader(body)))
		return w.Code, w.Body.String()
	}
	expect := func(what string, want int, method, path, body string) string {
		t.Helper()
		code, out := call(method, path, body)
		if code != want {
			t.Errorf("%s: %d, want %d: %s", what, code, want, out)
		}
		return out
	}
	names := func(doc, key string) string {
		var rows []map[string]any
		if err := json.Unmarshal([]byte(doc), &rows); err != nil {
			t.Fatalf("%v: %s", err, doc)
		}
		var out []string
		for _, r := range rows {
			out = append(out, fmt.Sprint(r[key]))
		}
		return strings.Join(out, " ")
	}
	same := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	at := time.Now().UTC().Truncate(time.Hour).Add(time.Hour)
	booking := func(id, code, customer string) string {
		at = at.Add(time.Minute)
		return fmt.Sprintf(`{"external_id":%q,"resource":%q,"customer":%q,"start":%q}`, id, code, customer, at.Format(time.RFC3339))
	}
	ids := map[string]string{}
	for _, b := range [][3]string{{"A", "mia", "Rossi"}, {"B", "altra", "Bianchi"}, {"C", "comune", "Verdi"}, {"D", "ignota", "Neri"}} {
		var saved struct{ ID int64 }
		_ = json.Unmarshal([]byte(expect("everything", http.StatusCreated, http.MethodPost, "/bookings", booking(b[0], b[1], b[2]))), &saved)
		ids[b[0]] = fmt.Sprint(saved.ID)
	}
	same("who has no limit", names(expect("list", 200, http.MethodGet, "/bookings", ""), "external_id"), "A B C D")

	user = 2
	same("the resources", names(expect("list", 200, http.MethodGet, "", ""), "code"), "COMUNE MIA")
	same("the bookings", names(expect("list", 200, http.MethodGet, "/bookings", ""), "external_id"), "A C D")
	same("those of the one elsewhere", expect("by code", 200, http.MethodGet, "/bookings?resource=altra", ""), "[]")
	same("the customers", expect("list", 200, http.MethodGet, "/customers", ""), `["Neri","Verdi","Rossi"]`)
	expect("its own, by hand", 200, http.MethodPut, "/1/mode", `{"mode":"off"}`)
	expect("the one elsewhere, by hand", 404, http.MethodPut, "/2/mode", `{"mode":"on"}`)
	expect("its plan", 404, http.MethodGet, "/2/plan", "")
	expect("a booking of its own", 201, http.MethodPost, "/bookings", booking("E", "Mia", "Rossi"))
	expect("one that switches on what is elsewhere", 403, http.MethodPost, "/bookings", booking("F", " altra ", "Rossi"))
	expect("a change of the one elsewhere, by its name", 403, http.MethodPost, "/bookings", booking("B", "mia", "Rossi"))
	expect("by its id", 403, http.MethodPut, "/bookings/"+ids["B"], `{"cancelled":true}`)
	expect("its own moved there", 403, http.MethodPut, "/bookings/"+ids["A"], `{"resource":"ALTRA"}`)
	expect("the one elsewhere deleted", 403, http.MethodDelete, "/bookings/"+ids["B"], "")
	expect("its own deleted", 204, http.MethodDelete, "/bookings/"+ids["A"], "")
	expect("the figures of everybody", 403, http.MethodGet, "/kpis", "")
	expect("the settings read", 200, http.MethodGet, "/settings", "")
	expect("the settings changed", 403, http.MethodPut, "/settings", `{"lead_min":5}`)

	user = 1
	same("what is elsewhere is as it was", names(expect("list", 200, http.MethodGet, "/bookings?resource=altra", ""), "customer"), "Bianchi")
}
