package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
)

// Against a real Postgres (OPENEDGE_TEST_DSN, wiped): the fleet status
// counts each organization's gateways through its sites and areas, and an
// organization with none is listed with zero.
func TestFleetStatusCountsGatewaysAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	for _, q := range []string{
		`DROP TABLE IF EXISTS gateways, areas, sites, organizations CASCADE`,
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT REFERENCES organizations(id), name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT REFERENCES sites(id), name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT REFERENCES areas(id), name TEXT)`,
		`INSERT INTO organizations (name) VALUES ('Acque'), ('Beta'), ('Vuota')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'S1'), (1, 'S2'), (2, 'B1')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'A'), (2, 'B'), (3, 'C')`,
		`INSERT INTO gateways (area_id, name) VALUES (1, 'g1'), (1, 'g2'), (2, 'g3'), (3, 'g4')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/fleet/status", http.NoBody)
	NewFleetHandler(db, nil, nil).GetFleetStatus(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var got []EdgeFleetStatus
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"Acque": 3, "Beta": 1, "Vuota": 0}
	if len(got) != len(want) {
		t.Fatalf("organizations %+v", got)
	}
	for _, o := range got {
		if want[o.OrgName] != o.GwCount {
			t.Errorf("%s: %d gateways, want %d", o.OrgName, o.GwCount, want[o.OrgName])
		}
	}
}
