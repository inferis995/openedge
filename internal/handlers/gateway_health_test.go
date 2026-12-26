package handlers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/redistest"
)

func gatewayAPI(h *GatewaysHandler) func(r gin.IRoutes) {
	return func(r gin.IRoutes) {
		r.POST("/gateways", h.Create)
		r.GET("/gateways/:id", h.Get)
		r.PUT("/gateways/:id", h.Update)
		r.POST("/gateways/:id/copy", h.Copy)
		r.GET("/gateways/:id/diagnostics", h.Diagnostics)
	}
}

//nolint:gocyclo // one scenario against Postgres, step by step
func TestGatewayDiagnostics(t *testing.T) {
	conn := plantDB(t)
	srv := redistest.Start(t)
	rdb := srv.Client()
	t.Cleanup(func() { _ = rdb.Disconnect() })
	h := NewGatewaysHandler(conn, nil, rdb)
	acme, other := api("viewer", 101, gatewayAPI(h)), api("viewer", 102, gatewayAPI(h))

	get := func() GatewayDiagnostics {
		t.Helper()
		code, body := acme("GET", "/gateways/101/diagnostics", "")
		if code != 200 {
			t.Fatalf("%d %v", code, body)
		}
		b, _ := json.Marshal(body)
		var d GatewayDiagnostics
		if err := json.Unmarshal(b, &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := get(); d.ConnectionStatus != "offline" || d.Driver != nil || d.Current || d.Name != "PLC" {
		t.Errorf("a gateway that never reported: %+v", d)
	}

	health := func(s string) {
		b, _ := json.Marshal(GatewayHealthStatus{Status: s, LastSeen: time.Now().UnixMilli()})
		if err := rdb.Set(gatewayHealthKey(101), string(b), 0); err != nil {
			t.Fatal(err)
		}
	}
	// The clock of its machine is an hour behind.
	said := time.Now().Add(-time.Hour)
	st, _ := json.Marshal(fielddriver.Status{Gateway: 101, At: said, State: "error", Error: "no route to host",
		Tags:     fielddriver.TagCounts{Total: 3, Good: 1, Bad: 2},
		Problems: []fielddriver.Problem{{Tag: 7, Alias: "level", Reason: models.ReasonComm}}})
	if err := KeepGatewayStatus(rdb, 101, st); err != nil {
		t.Fatal(err)
	}
	health("error")
	if d := get(); d.ConnectionStatus != "error" || !d.Current || d.Silent || time.Since(*d.ReceivedAt) > time.Minute || !d.Driver.At.Equal(said) ||
		d.Driver.Tags.Bad != 2 || len(d.Driver.Problems) != 1 {
		t.Errorf("a gateway whose device does not answer: %+v", d)
	}
	// Two minutes without a word, and the same words again from the broker.
	b, _ := json.Marshal(keptStatus{Received: time.Now().Add(-2 * time.Minute), Status: fielddriver.Status{Gateway: 101, At: said}})
	if err := rdb.Set(gatewayStatusKey(101), string(b), 0); err != nil {
		t.Fatal(err)
	}
	if err := KeepGatewayStatus(rdb, 101, st); err != nil {
		t.Fatal(err)
	}
	if d := get(); !d.Silent || !d.Current || time.Since(*d.ReceivedAt) < time.Minute {
		t.Errorf("a driver that went silent: %+v", d)
	}
	if _, g := acme("GET", "/gateways/101", ""); g["state"] != "error" || g["state_error"] != "no route to host" {
		t.Errorf("the gateway does not say how it is: %v", g)
	}
	if code, _ := other("GET", "/gateways/101/diagnostics", ""); code != 404 {
		t.Errorf("another organization reads the diagnostics: %d", code)
	}

	// The driver died: what it said is of before.
	health("offline")
	if d := get(); d.Current || d.Driver == nil || d.ConnectionStatus != "offline" {
		t.Errorf("a gateway whose driver is gone: %+v", d)
	}
	if _, g := acme("GET", "/gateways/101", ""); g["state"] != nil || g["connection_status"] != "offline" {
		t.Errorf("a gateway that is gone still says %v", g)
	}

	if err := KeepGatewayStatus(rdb, 101, []byte("not json")); err == nil {
		t.Error("a status that cannot be read was kept")
	}
	if err := KeepGatewayStatus(rdb, 101, nil); err != nil {
		t.Fatal(err)
	}
	if d := get(); d.Driver != nil {
		t.Error("a cleared status is still there")
	}
}

func TestEveryKindOfGatewayIsMade(t *testing.T) {
	conn := plantDB(t)
	call := api("admin", 101, gatewayAPI(NewGatewaysHandler(conn, nil, nil)))
	code, g := call("POST", "/gateways", `{"area_id":101,"name":"Cache","driver_type":"REDIS","connection_config":{"host":"10.0.0.9","port":6379}}`)
	if code != 201 {
		t.Fatalf("%d %v", code, g)
	}
	if c, _ := g["connection_config"].(map[string]interface{}); c["host"] != "10.0.0.9" {
		t.Errorf("the address is stored as %v", c)
	}
	if code, body := call("PUT", "/gateways/101", `{"connection_config":{"host":"10.0.0.7"}}`); code != 200 ||
		body["connection_config"].(map[string]interface{})["host"] != "10.0.0.7" {
		t.Errorf("%d %v", code, body)
	}
	// What the driver would refuse is refused here, by name.
	if code, body := call("PUT", "/gateways/101", `{"connection_config":{"port":102}}`); code != 400 || !strings.Contains(fmt.Sprint(body["error"]), "host") {
		t.Errorf("a connection without an address: %d %v", code, body)
	}
	if code, body := call("POST", "/gateways", `{"area_id":101,"name":"X","driver_type":"PROFINET"}`); code != 400 {
		t.Errorf("%d %v", code, body)
	}

	// The table takes every kind the API does.
	for _, d := range models.DriverTypes() {
		if _, err := conn.ExecContext(t.Context(), `INSERT INTO gateways (area_id, name, driver_type, connection_config) VALUES (101, $1, $2, '{}')`, d, d); err != nil {
			t.Errorf("%s: %v", d, err)
		}
	}
}

// A machine like another: its gateway is copied with everything its tags
// have, but for what the request says is different.
func TestACopyOfAGateway(t *testing.T) {
	conn := plantDB(t)
	exec := func(q string, args ...interface{}) {
		t.Helper()
		if _, err := conn.ExecContext(t.Context(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO areas (id, site_id, name) VALUES (111, 101, 'Line 2')`)
	exec(`UPDATE gateways SET driver_type = 'OPC_UA', connection_config = '{"endpoint":"opc.tcp://10.0.0.1:4840","mode":"poll","auth_mode":"Username",
		"username":"oe","password":"s3cret"}', scan_rate_ms = 500, latitude = 45, longitude = 9 WHERE id = 101`)
	addTag(t, conn, 201, 101, "P01_Pressure", "ns=3;s=DB10.Pressure", "INT", `description = 'Pump P01', scaling_enabled = true, scaling_raw_max = 27648,
		eu_unit = 'bar', write_max = 6, value_labels = NULL, soe = true, forced_value = '3', forced_by = 'anna'`)
	addTag(t, conn, 202, 101, "P01_Run", "ns=3;s=DB10.Run", "BOOL", `value_labels = '{"0":"Stopped","1":"Running"}'`)
	exec(`INSERT INTO alarm_definitions (tag_id, alarm_type, threshold, severity, cause) VALUES (201, 'high', 5, 'critical', 'valve closed')`)
	call := api("admin", 101, gatewayAPI(NewGatewaysHandler(conn, nil, nil)))

	code, g := call("POST", "/gateways/101/copy", `{"name":"Pump 2","area_id":111,"connection_config":{"endpoint":"opc.tcp://10.0.0.2:4840","mode":null},
		"enabled":false,"replace_in_names":{"from":"P01","to":"P02"},"replace_in_addresses":{"from":"DB10.","to":"DB11."}}`)
	if code != 201 || g["tags"] != 2.0 || g["alarms"] != 1.0 || g["name"] != "Pump 2" || g["area_id"] != 111.0 || g["enabled"] != false ||
		g["scan_rate_ms"] != 500.0 || g["latitude"] != nil {
		t.Fatalf("%d %v", code, g)
	}
	if c := g["connection_config"].(map[string]interface{}); c["endpoint"] != "opc.tcp://10.0.0.2:4840" || c["mode"] != nil || c["password"] != models.SecretMask {
		t.Errorf("the copy connects with %v", c)
	}
	id := int(g["id"].(float64))
	var got string
	if err := conn.QueryRowContext(t.Context(), `SELECT string_agg(concat_ws('|', alias, code, data_type, description, scaling_raw_max, eu_unit, write_max,
		value_labels->>'1', soe, forced_value, forced_by), ' / ' ORDER BY sort_order) FROM tags WHERE gateway_id = $1`, id).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "P02_Pressure|ns=3;s=DB11.Pressure|INT|Pump P02|27648|bar|6|t| / P02_Run|ns=3;s=DB11.Run|BOOL||100||Running|f|"; got != want {
		t.Errorf("the tags of the copy:\n%s\nwant\n%s", got, want)
	}
	if err := conn.QueryRowContext(t.Context(), `SELECT concat_ws('|', a.alarm_type, a.threshold, a.severity, a.cause, g.connection_config->>'password')
		FROM alarm_definitions a JOIN tags t ON t.id = a.tag_id JOIN gateways g ON g.id = t.gateway_id WHERE g.id = $1`, id).Scan(&got); err != nil ||
		got != "high|5|critical|valve closed|s3cret" {
		t.Errorf("the alarm of the copy: %s %v", got, err)
	}
}

// What cannot work leaves nothing behind.
func TestACopyThatCannotWork(t *testing.T) {
	conn := plantDB(t)
	addTag(t, conn, 201, 101, "P01_Pressure", "DB10.DBW0", "INT", "")
	addTag(t, conn, 202, 101, "P01_Run", "DB10.DBX4.0", "BOOL", "")
	h := NewGatewaysHandler(conn, nil, nil)
	call, other := api("admin", 101, gatewayAPI(h)), api("admin", 102, gatewayAPI(h))
	for body, want := range map[string]string{
		`{"name":" "}`:                                                     "name",
		`{"name":"X","area_id":102}`:                                       "Area not found",
		`{"name":"X","area_id":99999}`:                                     "Area not found",
		`{"name":"X","connection_config":{"host":null}}`:                   "host",
		`{"name":"X","replace_in_addresses":{"from":"DB","to":""}}`:        "P01_Pressure",
		`{"name":"X","replace_in_names":{"from":"_Pressure","to":"_Run"}}`: "P01_Run",
	} {
		if code, r := call("POST", "/gateways/101/copy", body); code < 400 || code >= 500 || !strings.Contains(fmt.Sprint(r["error"]), want) {
			t.Errorf("%s: %d %v", body, code, r)
		}
	}
	if code, _ := other("POST", "/gateways/101/copy", `{"name":"Theirs"}`); code != 404 {
		t.Errorf("another organization copies the gateway: %d", code)
	}
	var n int
	if err := conn.QueryRowContext(t.Context(), `SELECT count(*) FROM gateways`).Scan(&n); err != nil || n != 3 {
		t.Errorf("%d gateways instead of 3, %v", n, err)
	}
}

func TestAGatewayMovesToAnotherArea(t *testing.T) {
	conn := plantDB(t)
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO areas (id, site_id, name) VALUES (111, 101, 'Line 2')`); err != nil {
		t.Fatal(err)
	}
	call := api("admin", 101, gatewayAPI(NewGatewaysHandler(conn, nil, nil)))
	if code, g := call("PUT", "/gateways/101", `{"area_id":111}`); code != 200 || g["area_id"] != 111.0 {
		t.Errorf("%d %v", code, g)
	}
	if code, r := call("PUT", "/gateways/101", `{"area_id":102}`); code != 404 {
		t.Errorf("moved to another organization's area: %d %v", code, r)
	}
	// The form sends every field back.
	if code, g := call("PUT", "/gateways/101", `{"area_id":111,"name":"PLC 1"}`); code != 200 || g["name"] != "PLC 1" {
		t.Errorf("%d %v", code, g)
	}
}

// A gateway is made as it was asked for: switched off, and in its place on the
// map, which it can also leave.
func TestAGatewaySwitchedOffAndOnTheMap(t *testing.T) {
	conn := plantDB(t)
	call := api("admin", 101, gatewayAPI(NewGatewaysHandler(conn, nil, nil)))
	code, g := call("POST", "/gateways", `{"area_id":101,"name":"New","driver_type":"S7","connection_config":{"host":"10.0.0.9"},"enabled":false,"latitude":45.5,"longitude":9.2}`)
	if code != 201 || g["enabled"] != false || g["latitude"] != 45.5 || g["longitude"] != 9.2 {
		t.Fatalf("%d %v", code, g)
	}
	path := fmt.Sprintf("/gateways/%v", g["id"])
	for body, want := range map[string]string{
		`{"latitude":45}`:                  "together",
		`{"latitude":45,"longitude":null}`: "together",
		`{"latitude":95,"longitude":9}`:    "from -90 to 90",
	} {
		if status, r := call("PUT", path, body); status != 400 || !strings.Contains(fmt.Sprint(r["error"]), want) {
			t.Errorf("%s: %d %v", body, status, r)
		}
	}
	if code, g = call("PUT", path, `{"name":"Newer"}`); code != 200 || g["latitude"] != 45.5 {
		t.Errorf("a new name moved it: %d %v", code, g)
	}
	if code, g = call("PUT", path, `{"latitude":null,"longitude":null}`); code != 200 || g["latitude"] != nil || g["longitude"] != nil {
		t.Errorf("it is still on the map: %d %v", code, g)
	}
}

func TestAnAreaKeepsItsPerimeter(t *testing.T) {
	conn := plantDB(t)
	h := NewAreasHandler(conn, nil)
	call := api("admin", 101, func(r gin.IRoutes) { r.PUT("/areas/:id", h.Update) })
	stored := func() (b string) {
		t.Helper()
		if err := conn.QueryRowContext(t.Context(), `SELECT COALESCE(boundary->>'type', '') FROM areas WHERE id = 101`).Scan(&b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	if code, r := call("PUT", "/areas/101", `{"name":"Line 1","boundary":{"type":"Polygon","coordinates":[[[9,45],[9.1,45],[9,45.1],[9,45]]]}}`); code != 200 || stored() != "Polygon" {
		t.Fatalf("%d %v", code, r)
	}
	if code, r := call("PUT", "/areas/101", `{"name":"Line One"}`); code != 200 || r["name"] != "Line One" || r["boundary"] == nil || stored() != "Polygon" {
		t.Errorf("a new name: %d %v", code, r)
	}
	if code, r := call("PUT", "/areas/101", `{"name":"Line One","boundary":{"type":"House"}}`); code != 400 || stored() != "Polygon" {
		t.Errorf("a perimeter that is not one: %d %v", code, r)
	}
	if code, r := call("PUT", "/areas/101", `{"name":"Line One","boundary":null}`); code != 200 || stored() != "" {
		t.Errorf("taken off the map: %d %v", code, r)
	}
}
