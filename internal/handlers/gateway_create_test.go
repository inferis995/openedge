package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// "Active" off in the new gateway's form is stored: it was on, whatever the
// form said, and the driver started reading a plant nobody had asked for yet.
func TestAGatewayCanBeCreatedSwitchedOff(t *testing.T) {
	db := schemaDB(t,
		`CREATE TABLE sites (id INT PRIMARY KEY, org_id INT)`,
		`CREATE TABLE areas (id INT PRIMARY KEY, site_id INT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT, connection_config JSONB,
			scan_rate_ms INT, enabled BOOLEAN DEFAULT TRUE, zero_based BOOLEAN, created_at TIMESTAMPTZ DEFAULT now(),
			edge_agent_id INT, latitude DOUBLE PRECISION, longitude DOUBLE PRECISION)`,
		`INSERT INTO sites VALUES (1, 1)`,
		`INSERT INTO areas VALUES (1, 1)`,
	)
	gin.SetMode(gin.TestMode)
	h := NewGatewaysHandler(db, nil, nil)
	for _, tc := range []struct {
		field string
		want  bool
	}{{``, true}, {`,"enabled":true`, true}, {`,"enabled":false`, false}} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("organization_id", 1)
		c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/gateways", strings.NewReader(
			`{"area_id":1,"name":"PLC","driver_type":"MODBUS_TCP","connection_config":{"host":"192.0.2.10","port":502}`+tc.field+`}`))
		c.Request.Header.Set("Content-Type", "application/json")
		h.Create(c)
		var got struct {
			Enabled bool `json:"enabled"`
		}
		if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Enabled != tc.want {
			t.Errorf("%q: %d %s, want enabled %v", tc.field, w.Code, w.Body, tc.want)
		}
	}
}
