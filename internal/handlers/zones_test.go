package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	oedb "github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// ownSchema is an empty schema on OPENEDGE_TEST_DSN, gone after the test.
func ownSchema(t *testing.T, name string) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("%s_test_%d", name, time.Now().UnixNano())
	if _, cerr := admin.ExecContext(ctx, `CREATE SCHEMA `+schema); cerr != nil {
		t.Fatal(cerr)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	d, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// zonesDB has two organizations, a site each, and the time zone migration.
func zonesDB(t *testing.T) *sql.DB {
	t.Helper()
	d := ownSchema(t, "zones")
	ctx := context.Background()
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT, created_at TIMESTAMPTZ DEFAULT NOW(),
			theme_color TEXT DEFAULT '', mfa_required BOOLEAN NOT NULL DEFAULT false)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT REFERENCES organizations(id), name TEXT, created_at TIMESTAMPTZ DEFAULT NOW())`,
		`INSERT INTO organizations (name) VALUES ('Acque'), ('Beta')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'S1'), (2, 'B1')`,
	} {
		if _, qerr := d.ExecContext(ctx, q); qerr != nil {
			t.Fatalf("%s: %v", q, qerr)
		}
	}
	oedb.MigrateZones(ctx, d)
	oedb.MigrateZones(ctx, d) // idempotent
	return d
}

func zoneRequest(t *testing.T, method, path, id, body string, orgID int) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: id}}
	c.Set(middleware.UserKey, jwt.MapClaims{"role": "admin", "org_id": float64(orgID), "user_id": float64(1)})
	c.Set(middleware.ContextKeyOrganizationID, orgID)
	return c, w
}

func TestOrganizationTimezoneUpdate(t *testing.T) {
	d := zonesDB(t)
	h := NewOrganizationsHandler(d, nil, nil)
	put := func(body string) (int, models.Organization) {
		c, w := zoneRequest(t, http.MethodPut, "/api/organizations/1", "1", body, 1)
		h.Update(c)
		var o models.Organization
		_ = json.Unmarshal(w.Body.Bytes(), &o)
		return w.Code, o
	}
	if code, o := put(`{"name":"Acque","timezone":"Europe/Rome"}`); code != http.StatusOK || o.Timezone != "Europe/Rome" {
		t.Fatalf("set: %d %+v", code, o)
	}
	// Absent: unchanged.
	if code, o := put(`{"name":"Acque"}`); code != http.StatusOK || o.Timezone != "Europe/Rome" {
		t.Fatalf("absent: %d %+v", code, o)
	}
	for _, bad := range []string{`"Europe/Atlantide"`, `"Local"`, `"+01:00"`} {
		if code, _ := put(`{"name":"Acque","timezone":` + bad + `}`); code != http.StatusBadRequest {
			t.Errorf("%s accepted: %d", bad, code)
		}
	}
	// Empty clears it (NULL: the server's zone again).
	if code, o := put(`{"name":"Acque","timezone":""}`); code != http.StatusOK || o.Timezone != "" {
		t.Fatalf("clear: %d %+v", code, o)
	}
	var null bool
	if err := d.QueryRowContext(context.Background(), `SELECT timezone IS NULL FROM organizations WHERE id = 1`).Scan(&null); err != nil || !null {
		t.Fatalf("cleared zone stored as NULL: %v %v", null, err)
	}
	// An organization admin cannot set another organization's zone.
	c, w := zoneRequest(t, http.MethodPut, "/api/organizations/2", "2", `{"name":"Beta","timezone":"Asia/Tokyo"}`, 1)
	h.Update(c)
	if w.Code != http.StatusForbidden {
		t.Fatalf("other organization: %d", w.Code)
	}
}

func TestSiteTimezoneUpdate(t *testing.T) {
	d := zonesDB(t)
	h := NewSitesHandler(d, nil, nil)
	put := func(id, body string, org int) (int, models.Site) {
		c, w := zoneRequest(t, http.MethodPut, "/api/sites/"+id, id, body, org)
		h.Update(c)
		var s models.Site
		_ = json.Unmarshal(w.Body.Bytes(), &s)
		return w.Code, s
	}
	if code, s := put("1", `{"name":"S1","timezone":"America/New_York"}`, 1); code != http.StatusOK || s.Timezone != "America/New_York" {
		t.Fatalf("set: %d %+v", code, s)
	}
	if code, s := put("1", `{"name":"S1 bis"}`, 1); code != http.StatusOK || s.Timezone != "America/New_York" || s.Name != "S1 bis" {
		t.Fatalf("rename keeps the zone: %d %+v", code, s)
	}
	if code, _ := put("1", `{"name":"S1","timezone":"Mars/Olympus"}`, 1); code != http.StatusBadRequest {
		t.Fatalf("invalid zone: %d", code)
	}
	if code, _ := put("2", `{"name":"B1","timezone":"Asia/Tokyo"}`, 1); code != http.StatusForbidden {
		t.Fatalf("other organization's site: %d", code)
	}
	// Listed with the zone.
	c, w := zoneRequest(t, http.MethodGet, "/api/sites", "", "", 1)
	c.Set(middleware.UserKey, jwt.MapClaims{"role": "admin"}) // global admin: no site scope
	h.List(c)
	var list []models.Site
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list) != 1 || list[0].Timezone != "America/New_York" {
		t.Fatalf("list: %v %s", err, w.Body.String())
	}
	if code, s := put("1", `{"name":"S1","timezone":""}`, 1); code != http.StatusOK || s.Timezone != "" {
		t.Fatalf("clear: %d %+v", code, s)
	}
}
