package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// Against Postgres: every active alarm carries the name of its tag — the
// alias, else the address — for an organization's user and for the global
// admin alike. Without it the console and the command palette looked the
// tag up in a second list and showed "#<id>" while that list loaded.
func TestActiveAlarmsCarryTheTagNameAgainstPostgres(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	for _, q := range []string{
		`DROP TABLE IF EXISTS alarm_events, tags, gateways, areas, sites, organizations CASCADE`,
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT REFERENCES organizations(id), name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT REFERENCES sites(id), name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT REFERENCES areas(id), name TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT REFERENCES gateways(id), code TEXT NOT NULL, alias TEXT)`,
		`CREATE TABLE alarm_events (id SERIAL PRIMARY KEY, tag_id INT, definition_id INT, status TEXT, alarm_type TEXT,
			severity TEXT, message TEXT, value_at_trigger DOUBLE PRECISION, trigger_time TIMESTAMPTZ DEFAULT NOW(),
			clear_time TIMESTAMPTZ, bg_ack_user TEXT, ack_time TIMESTAMPTZ)`,
		`INSERT INTO organizations (name) VALUES ('Acque'), ('Altro cliente')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'S'), (2, 'T')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'A'), (2, 'B')`,
		`INSERT INTO gateways (area_id, name) VALUES (1, 'plc'), (2, 'altro')`,
		`INSERT INTO tags (gateway_id, code, alias) VALUES (1, '40001', 'livello_vasca'), (1, '40003', ''), (2, '40005', 'loro')`,
		`INSERT INTO alarm_events (tag_id, status, alarm_type, severity, message, trigger_time) VALUES
			(1, 'ACTIVE', 'HIGH', 'critical', 'Livello alto', NOW() - INTERVAL '1 minute'),
			(2, 'ACKNOWLEDGED', 'LOW', 'warning', 'Senza alias', NOW() - INTERVAL '2 minutes'),
			(3, 'ACTIVE', 'HIGH', 'info', 'Altra organizzazione', NOW() - INTERVAL '3 minutes'),
			(1, 'CLEARED', 'HIGH', 'critical', 'Rientrato', NOW() - INTERVAL '4 minutes')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	list := func(claims jwt.MapClaims, orgID int) map[string]string {
		c, w := claimsContext(t, http.MethodGet, "/api/alarms/active", claims)
		if orgID > 0 {
			c.Set(middleware.ContextKeyOrganizationID, orgID)
		}
		NewAlarmHandler(db, nil).GetActiveAlarms(c)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		var events []struct {
			Message string `json:"message"`
			TagName string `json:"tag_name"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &events); err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, e := range events {
			out[e.Message] = e.TagName
		}
		return out
	}

	org := list(orgAdmin(), 1)
	want := map[string]string{"Livello alto": "livello_vasca", "Senza alias": "40003"}
	if len(org) != len(want) {
		t.Fatalf("an organization's user sees %v, want %v", org, want)
	}
	for msg, name := range want {
		if org[msg] != name {
			t.Errorf("%q: tag_name %q, want %q", msg, org[msg], name)
		}
	}

	all := list(jwt.MapClaims{"user_id": float64(1), "username": "admin", "role": "admin"}, 0)
	if len(all) != 3 || all["Altra organizzazione"] != "loro" || all["Livello alto"] != "livello_vasca" {
		t.Errorf("the global admin sees %v", all)
	}
}
