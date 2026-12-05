package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// Against Postgres: a unit's tags are read as an air handling unit, the
// synoptic drawn from the confirmed roles lands in the gateway's area, and a
// tag of another gateway cannot be bound.
func TestEquipmentMatchAndSynopticAgainstPostgres(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	for _, q := range []string{
		`DROP TABLE IF EXISTS synoptics, tags, gateways, areas, sites, organizations CASCADE`,
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT REFERENCES organizations(id), name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT REFERENCES sites(id), name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT REFERENCES areas(id), name TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT REFERENCES gateways(id), code TEXT, alias TEXT,
			data_type TEXT, eu_unit TEXT, value_labels JSONB)`,
		`CREATE TABLE synoptics (id SERIAL PRIMARY KEY, org_id INT, site_id INT, area_id INT, name TEXT, description TEXT,
			background_color TEXT, canvas_w INT, canvas_h INT, layout JSONB, created_by INT)`,
		`INSERT INTO organizations (name) VALUES ('Aeroporto'), ('Altro')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'Terminal'), (2, 'X')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Centrale'), (2, 'Y')`,
		`INSERT INTO gateways (area_id, name) VALUES (1, 'BMS'), (2, 'Loro')`,
		`INSERT INTO tags (gateway_id, code, alias, data_type, eu_unit, value_labels) VALUES
			(1, '1001/AI:1', 'AHU01''TSu', 'REAL', '°C', NULL),
			(1, '1001/AV:1', 'AHU01''TSuSp', 'REAL', '°C', NULL),
			(1, '1001/BI:1', 'AHU01''FanSu''Fb', 'BOOL', '', NULL),
			(1, '1001/BI:2', 'AHU01''Flt', 'BOOL', '', NULL),
			(1, '1001/MSV:1', 'AHU01''OpMod', 'DINT', '', '{"1":"Off","2":"Comfort"}'),
			(1, '2002/AI:1', 'CH1 CHWS Temp', 'REAL', '°C', NULL),
			(2, '9/AI:1', 'Loro TSu', 'REAL', '°C', NULL)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	h := NewEquipmentHandler(db)
	call := func(handler gin.HandlerFunc, body interface{}) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/equipment", bytes.NewReader(b))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set(middleware.UserKey, jwt.MapClaims{"user_id": float64(3), "username": "mario", "role": "admin", "org_id": float64(1)})
		c.Set(middleware.ContextKeyOrganizationID, 1)
		handler(c)
		return w
	}

	w := call(h.Match, map[string]interface{}{"gateway_id": 1, "prefix": "1001/"})
	if w.Code != http.StatusOK {
		t.Fatalf("match %d: %s", w.Code, w.Body.String())
	}
	var res struct {
		Matches []struct {
			Template string
			Assigned []struct {
				Role  string
				TagID int `json:"tag_id"`
			}
		}
	}
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if res.Matches[0].Template != "ahu" {
		t.Fatalf("read as %s", res.Matches[0].Template)
	}
	roles := map[string]int{}
	for _, a := range res.Matches[0].Assigned {
		roles[a.Role] = a.TagID
	}
	if roles["supply_temp"] != 1 || roles["supply_temp_sp"] != 2 || roles["supply_fan"] != 3 || roles["mode"] != 5 {
		t.Errorf("roles %v", roles)
	}

	w = call(h.Synoptic, map[string]interface{}{"gateway_id": 1, "template": "ahu", "roles": roles, "name": "UTA 01"})
	if w.Code != http.StatusCreated {
		t.Fatalf("synoptic %d: %s", w.Code, w.Body.String())
	}
	var area, site int
	var layout []map[string]interface{}
	var raw []byte
	if err := db.QueryRowContext(ctx, `SELECT area_id, site_id, layout FROM synoptics WHERE name = 'UTA 01'`).Scan(&area, &site, &raw); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(raw, &layout)
	if area != 1 || site != 1 || len(layout) < 5 {
		t.Errorf("synoptic in area %d site %d with %d widgets", area, site, len(layout))
	}

	// Another organization's tag, or another organization's gateway.
	if w = call(h.Synoptic, map[string]interface{}{"gateway_id": 1, "template": "ahu", "roles": map[string]int{"supply_temp": 7}, "name": "X"}); w.Code != http.StatusBadRequest {
		t.Errorf("foreign tag: %d", w.Code)
	}
	if w = call(h.Match, map[string]interface{}{"gateway_id": 2}); w.Code != http.StatusNotFound {
		t.Errorf("foreign gateway: %d", w.Code)
	}
	if w = call(h.Synoptic, map[string]interface{}{"gateway_id": 1, "template": "ahu", "roles": map[string]int{"nope": 1}, "name": "X"}); w.Code != http.StatusBadRequest {
		t.Errorf("unknown role: %d", w.Code)
	}
}
