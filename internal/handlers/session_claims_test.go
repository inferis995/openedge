package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// A request as RequireAuth leaves it: the claims under UserKey, nothing else.
func claimsContext(t *testing.T, method, path string, claims jwt.MapClaims) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(context.Background(), method, path, http.NoBody)
	c.Set(middleware.UserKey, claims)
	return c, w
}

func orgAdmin() jwt.MapClaims {
	return jwt.MapClaims{"user_id": float64(7), "username": "mario", "role": "admin", "org_id": float64(1)}
}

// An administrator cannot delete their own account (refused before any
// query, so no database is needed).
func TestDeleteOwnAccountRefused(t *testing.T) {
	c, w := claimsContext(t, http.MethodDelete, "/api/users/7", orgAdmin())
	c.Params = gin.Params{{Key: "id", Value: "7"}}
	NewUsersHandler(nil).Delete(c)
	if w.Code != http.StatusForbidden {
		t.Errorf("status %d: %s", w.Code, w.Body.String())
	}
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// Against Postgres: an organization's administrator sees only that
// organization's gateways on the infrastructure page; the global admin sees
// all of them.
func TestInfrastructureScopedToTheCallersOrganizationAgainstPostgres(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	for _, q := range []string{
		`DROP TABLE IF EXISTS tags, gateways, areas, sites, organizations CASCADE`,
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT REFERENCES organizations(id), name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT REFERENCES sites(id), name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT REFERENCES areas(id), name TEXT, driver_type TEXT,
			connection_config JSONB, enabled BOOLEAN DEFAULT true, health_status TEXT, health_reported_at TIMESTAMPTZ,
			last_seen_at TIMESTAMPTZ, last_seen_ip INET, agent_version TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT REFERENCES gateways(id))`,
		`INSERT INTO organizations (name) VALUES ('Acque'), ('Altro cliente')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'S'), (2, 'T')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'A'), (2, 'B')`,
		`INSERT INTO gateways (area_id, name, driver_type, connection_config) VALUES
			(1, 'nostro', 'MODBUS_TCP', '{"ip_address":"10.0.0.1"}'),
			(2, 'loro', 'MQTT', '{"broker_host":"x","broker_password":"segreta"}')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	names := func(claims jwt.MapClaims) []string {
		c, w := claimsContext(t, http.MethodGet, "/api/infrastructure", claims)
		NewInfrastructureHandler(db).List(c)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		var r InfrastructureResponse
		if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		var out []string
		for i := range r.Gateways {
			out = append(out, r.Gateways[i].Name)
		}
		return out
	}
	if got := names(orgAdmin()); len(got) != 1 || got[0] != "nostro" {
		t.Errorf("an organization's admin sees %v", got)
	}
	if got := names(jwt.MapClaims{"user_id": float64(1), "username": "admin", "role": "admin"}); len(got) != 2 {
		t.Errorf("the global admin sees %v", got)
	}
	// Neither global nor in an organization: refused.
	c, w := claimsContext(t, http.MethodGet, "/api/infrastructure", jwt.MapClaims{"user_id": float64(9), "role": "user"})
	NewInfrastructureHandler(db).List(c)
	if w.Code != http.StatusForbidden {
		t.Errorf("no organization: status %d", w.Code)
	}
}

// Against Postgres: logging out answers 200 and is recorded with the user.
func TestLogoutIsRecordedAgainstPostgres(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	for _, q := range []string{
		`DROP TABLE IF EXISTS audit_logs CASCADE`,
		`CREATE TABLE audit_logs (id SERIAL PRIMARY KEY, user_id INT, username TEXT, action TEXT, ip_address TEXT,
			user_agent TEXT, details JSONB, success BOOLEAN, created_at TIMESTAMPTZ DEFAULT now())`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	c, w := claimsContext(t, http.MethodPost, "/api/auth/logout", orgAdmin())
	NewAuthHandler(auth.NewService(db), db).Logout(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var user string
	var id int
	for i := 0; i < 50; i++ { // the audit row is written in the background
		if db.QueryRowContext(ctx, `SELECT username, user_id FROM audit_logs WHERE action = 'logout'`).Scan(&user, &id) == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if user != "mario" || id != 7 {
		t.Errorf("logout recorded as %q (%d)", user, id)
	}
}
