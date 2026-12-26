package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

type reloads []string

func (r *reloads) Publish(topic string, _ interface{}) error {
	*r = append(*r, topic)
	return nil
}

func (r *reloads) PublishWithQoS(topic string, payload interface{}, _ byte, _ bool) error {
	return r.Publish(topic, payload)
}

// The points a scan found become tags with their name, type, unit and texts:
// all of them, or none.
func TestBACnetImport(t *testing.T) {
	db := dbtest.Open(t)
	if _, err := db.ExecContext(t.Context(), `
		INSERT INTO organizations (id, name) VALUES (71, 'Org');
		INSERT INTO sites (id, org_id, name) VALUES (71, 71, 'Site');
		INSERT INTO areas (id, site_id, name) VALUES (71, 71, 'Area');
		INSERT INTO gateways (id, area_id, name, driver_type, connection_config) VALUES (71, 71, 'BMS', 'BACNET_IP', '{"device_instance": 1001}');
		INSERT INTO tags (gateway_id, code, alias, data_type) VALUES (71, 'analog-input:1', 'Mandata', 'REAL');
		INSERT INTO bacnet_objects (gateway_id, device_instance, object_type, object_instance, name, units, state_texts) VALUES
			(71, 1001, 0, 1, 'TSu', 62, NULL), (71, 1001, 0, 2, 'TRa', 62, NULL), (71, 1001, 19, 1, 'OpMod', NULL, '{"1": "Off", "2": "Comfort"}'),
			(71, 1002, 0, 2, 'TRa', 47907, NULL), (71, 1002, 46, 1, repeat('x', 200), 95, NULL)`); err != nil {
		t.Fatal(err)
	}
	var sent reloads
	h := NewBACnetHandler(db, &sent)
	call := func(body string) string {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(body))
		c.Request.Header.Set("User-Agent", "openedge-cli/1")
		c.Params = gin.Params{{Key: "id", Value: "71"}}
		c.Set(middleware.UserKey, jwt.MapClaims{"role": "admin", "org_id": float64(71), "username": "anna"})
		c.Set(middleware.ContextKeyOrganizationID, 71)
		h.Import(c)
		var out struct {
			Created, Skipped int
			Error            string
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %v", w.Body, err)
		}
		return fmt.Sprintf("%d %d %d %s", w.Code, out.Created, out.Skipped, out.Error)
	}

	// The name somebody typed is another tag's: nothing is saved.
	if got := call(`{"points": [{"device": 1001, "type": "AI", "instance": 2}, {"device": 1001, "type": "MSV", "instance": 1, "alias": "mandata"}]}`); !strings.HasPrefix(got, `400 0 0 1001/MSV:1: the gateway already has a tag named "mandata"`) {
		t.Error(got)
	}
	if len(sent) != 0 {
		t.Errorf("told to reload: %v", sent)
	}
	if got := call(`{"devices": [1001, 1002], "points": [{"device": 9, "type": "BV", "instance": 7}]}`); got != "200 5 1 " {
		t.Error(got)
	}
	if got := call(`{"devices": [1001, 1002]}`); got != "200 0 5 " {
		t.Error(got)
	}
	if len(sent) != 1 || sent[0] != "sys/command/reload/71" {
		t.Errorf("told to reload: %v", sent)
	}
	var got string
	if err := db.QueryRowContext(t.Context(), `
		SELECT string_agg(concat_ws(' ', t.code, left(t.alias, 20), t.data_type, t.eu_unit, t.value_labels, t.historize::text, r.username, r.source), E'\n' ORDER BY t.sort_order, t.id)
		FROM tags t JOIN tag_revisions r ON r.tag_id = t.id WHERE t.alias <> 'Mandata'`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := `1001/AI:2 TRa REAL °C true anna cli
1001/MSV:1 OpMod DINT  {"1": "Off", "2": "Comfort"} true anna cli
1002/AI:2 TRa 1002/AI:2 REAL psia true anna cli
1002/LAV:1 xxxxxxxxxxxxxxxxxxxx LREAL  true anna cli
9/BV:7 9/BV:7 BOOL  true anna cli`; got != want {
		t.Errorf("%s", got)
	}
}
