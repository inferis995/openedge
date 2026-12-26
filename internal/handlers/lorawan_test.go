package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

type loraBench struct {
	*testing.T
	*LoRaWANHandler
	broker *sunspecBroker
}

// newLoRaBench is gateway 71 of organization 71, which has heard two devices,
// and gateway 72, a controller.
func newLoRaBench(t *testing.T) *loraBench {
	db := dbtest.Open(t)
	if _, err := db.ExecContext(t.Context(), `INSERT INTO organizations (id, name) VALUES (71, 'Org'), (72, 'Other');
		INSERT INTO sites (id, org_id, name) VALUES (71, 71, 'Site');
		INSERT INTO areas (id, site_id, name) VALUES (71, 71, 'Area');
		INSERT INTO gateways (id, area_id, name, driver_type, connection_config) VALUES (71, 71, 'Sensors', 'LORAWAN', '{}'), (72, 71, 'PLC', 'S7', '{}');
		INSERT INTO lorawan_devices (gateway_id, device_id, dev_eui, last_seen, last_rssi, available_fields, raw_payload, uplink_count) VALUES
			(71, 'Cold room 1', '24e124136b502217', now(), -57, '{"temperature": 21.7, "door": "closed", "alarm": false, "co2": null,
				"energy": 9007199254740993, "probe.t": 4.2, "@f_cnt": 142}', '{"fPort": 85}', 142),
			(71, 'valve-1', '', now() - interval '1 hour', NULL, '{}', NULL, 0)`); err != nil {
		t.Fatal(err)
	}
	broker := &sunspecBroker{}
	return &loraBench{t, NewLoRaWANHandler(db, broker), broker}
}

func (b *loraBench) call(handler gin.HandlerFunc, org, gateway int, body string, to interface{}) int {
	b.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(b.Context(), http.MethodPost, "/", strings.NewReader(body))
	c.Request.Header.Set("User-Agent", "openedge-mcp/1")
	c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(gateway)}}
	c.Set(middleware.UserKey, jwt.MapClaims{"role": "admin", "org_id": float64(org), "username": "anna"})
	c.Set(middleware.ContextKeyOrganizationID, org)
	handler(c)
	if err := json.Unmarshal(w.Body.Bytes(), to); err != nil {
		b.Fatalf("%d %s: %v", w.Code, w.Body, err)
	}
	return w.Code
}

type jsonObject = map[string]interface{}

func TestLoRaWANDevices(t *testing.T) {
	b := newLoRaBench(t)
	for _, code := range []string{"cold room 1/temperature", "24E124136B502217/probe.t", "*/door"} {
		tag := models.NewTag(71, code, code, "REAL")
		if err := tagstore.Insert(t.Context(), b.db, &tag); err != nil {
			t.Fatal(err)
		}
	}
	var devices []LoRaWANDevice
	if code := b.call(b.ListDevices, 71, 71, "", &devices); code != http.StatusOK || len(devices) != 2 {
		t.Fatalf("%d %+v", code, devices)
	}
	d := devices[0]
	if want := map[string]string{"temperature": "21.7", "door": "closed", "alarm": "false", "co2": "null", "energy": "9007199254740993", "probe.t": "4.2",
		"@f_cnt": "142"}; !reflect.DeepEqual(d.AvailableFields, want) {
		t.Errorf("the fields are %v", d.AvailableFields)
	}
	if want := map[string]string{"temperature": "REAL", "door": "STRING", "alarm": "BOOL", "co2": "REAL", "energy": "LREAL", "probe.t": "REAL",
		"@f_cnt": "UDINT"}; !reflect.DeepEqual(d.FieldTypes, want) {
		t.Errorf("the types are %v", d.FieldTypes)
	}
	slices.Sort(d.ExistingTags)
	if want := []string{"Cold room 1/probe.t", "Cold room 1/temperature"}; !reflect.DeepEqual(d.ExistingTags, want) {
		t.Errorf("the tags are %v", d.ExistingTags)
	}
	if string(d.RawPayload) != `{"fPort":85}` || d.UplinkCount != 142 || *d.LastRSSI != -57 {
		t.Errorf("%+v", d)
	}
	if d := devices[1]; d.ExistingTags == nil || d.AvailableFields == nil || d.LastRSSI != nil {
		t.Errorf("a device that never sent a value is %+v", d)
	}
	for _, c := range []struct{ org, gateway, status int }{{72, 71, 404}, {71, 72, 400}, {71, 999, 404}} {
		var out jsonObject
		if code := b.call(b.ListDevices, c.org, c.gateway, "", &out); code != c.status {
			t.Errorf("gateway %d as organization %d: %d %v", c.gateway, c.org, code, out)
		}
	}
}

func TestLoRaWANImport(t *testing.T) {
	b := newLoRaBench(t)
	want := func(what, body string, created, skipped int, refused string) {
		t.Helper()
		var out jsonObject
		code := b.call(b.ImportTags, 71, 71, body, &out)
		list, _ := out["errors"].([]interface{})
		if code != http.StatusOK || out["created"] != float64(created) || out["skipped"] != float64(skipped) || list == nil ||
			(len(list) > 0) != (refused != "") || !strings.Contains(fmt.Sprint(out["message"]), refused) {
			t.Errorf("%s: %d %v; want %d created, %d skipped, refused %q", what, code, out, created, skipped, refused)
		}
	}
	want("some fields", `{"devices":[{"device_id":"Cold room 1","fields":[{"name":"temperature","alias":"T1","historize":true},
		{"name":"door","data_type":"string"},{"name":"@f_cnt"}]},{"device_id":"24e124136b502217","fields":[{"name":"probe.t","data_type":"LREAL"}]}]}`, 4, 0, "")
	want("the same again, twice, and one more", `{"devices":[{"device_id":"Cold room 1","fields":[{"name":"temperature"},{"name":"humidity"},{"name":"humidity"}]}]}`, 1, 2, "")
	// One that cannot be saved does not take the others with it.
	want("bad ones and a good one", `{"devices":[{"device_id":"Cold room 1","fields":[{"name":"@margins"},{"name":"probe..t"},{"name":"co2","alias":"t1"},
		{"name":"alarm","data_type":"BOOL"}]}]}`, 1, 0, "there is no @margins")
	want("only what is there", `{"devices":[{"device_id":"Cold room 1","fields":[{"name":"alarm"}]}]}`, 0, 1, "")
	if want := slices.Repeat([]string{"sys/command/reload/71 reload"}, 3); !reflect.DeepEqual([]string(*b.broker), want) {
		t.Errorf("published %q, want %q", *b.broker, want)
	}
	var out jsonObject
	if code := b.call(b.ImportTags, 71, 71, `[{"device_id":"Cold room 1"}]`, &out); code != http.StatusBadRequest {
		t.Errorf("without devices: %d %v", code, out)
	}

	tags, err := tagstore.List(t.Context(), b.db, `WHERE t.gateway_id = 71 ORDER BY t.sort_order`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i := range tags {
		x := &tags[i]
		got = append(got, fmt.Sprintf("%s %s %s %v %s", x.Code, x.Alias, x.DataType, x.Historize, x.WriteAccess))
	}
	if want := []string{"Cold room 1/temperature T1 REAL true none", "Cold room 1/door Cold room 1 door STRING false none",
		"Cold room 1/@f_cnt Cold room 1 @f_cnt UDINT false none", "24e124136b502217/probe.t 24e124136b502217 probe.t LREAL false none",
		"Cold room 1/humidity Cold room 1 humidity REAL false none", "Cold room 1/alarm Cold room 1 alarm BOOL false none"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the tags are\n%s", strings.Join(got, "\n"))
	}
	var user, source string
	if err := b.db.QueryRowContext(t.Context(), `SELECT username, source FROM tag_revisions WHERE tag_id = $1`, tags[0].ID).Scan(&user, &source); err != nil || user != "anna" || source != "mcp" {
		t.Errorf("the history says %q, %q, %v", user, source, err)
	}
}

func TestLoRaWANDownlink(t *testing.T) {
	b := newLoRaBench(t)
	for _, c := range []struct {
		body   string
		status int
		want   string // in the message to the driver, or in the error
	}{
		{`{"device_id":"Cold room 1","payload_hex":"01 ff","confirmed":true}`, 200, `sys/lorawan/down/71 {"device_id":"Cold room 1","dev_eui":"24e124136b502217","f_port":1,"payload_hex":"01 ff","confirmed":true}`},
		{`{"device_id":"valve-1","f_port":10,"payload_hex":"01"}`, 200, `sys/lorawan/down/71 {"device_id":"valve-1","dev_eui":"","f_port":10,"payload_hex":"01","confirmed":false}`},
		{`{"device_id":"new","dev_eui":"24e124136b502299","f_port":10,"payload_hex":"01"}`, 200, "24e124136b502299"},
		{`{"device_id":"new","payload_hex":"01"}`, 400, "has not heard"},
		{`{"payload_hex":"01"}`, 400, "device_id"},
		{`{"device_id":"valve-1"}`, 400, "bytes"},
		{`{"device_id":"valve-1","payload_hex":"xyz"}`, 400, "hexadecimal"},
		{`{"device_id":"valve-1","f_port":300,"payload_hex":"01"}`, 400, "f_port"},
	} {
		*b.broker = nil
		var out jsonObject
		code := b.call(b.Downlink, 71, 71, c.body, &out)
		if got := fmt.Sprint(out["error"], *b.broker); code != c.status || !strings.Contains(got, c.want) || (len(*b.broker) == 1) != (code == 200) {
			t.Errorf("%s: %d %v, sent %q", c.body, code, out, *b.broker)
		}
	}
}
