package cmd

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

func plantMCP(t *testing.T, answers map[string]string) (*mcpServer, *[]call) {
	t.Helper()
	srv, calls := plant(t, answers)
	return &mcpServer{client: api.New(srv.URL, "tok", 1).AsClient("mcp")}, calls
}

func TestTagAndGatewayToolsSendWhatTheAPIReads(t *testing.T) {
	type m = map[string]interface{}
	ids := func(n ...interface{}) []interface{} { return n }
	lorawan := ids(m{"device_id": "s1", "fields": ids(m{"name": "temperature"})})
	for _, c := range []struct {
		tool string
		args m
		want call // the last call, besides the one for the plant's time zone
	}{
		{"list_tags", m{"gateway_id": 3.0, "search": "press", "enabled": false}, call{"GET", "/api/tags?enabled=false&gateway_id=3&limit=100&q=press", nil}},
		{"get_tag_values", m{"tag_ids": ids(12.0, 13.0)}, call{"GET", "/api/tags/shadows?ids=12,13", nil}},
		{"write_tag_value", m{"tag_id": 7.0, "value": false}, call{"POST", "/api/tags/7/write", m{"value": false}}},
		{"write_tag_value", m{"tag_id": 7.0, "value": 0.0}, call{"POST", "/api/tags/7/write", m{"value": 0.0}}},
		{"force_tag_value", m{"tag_id": 7.0, "value": 5.0, "reason": "probe"}, call{"PUT", "/api/tags/7/force", m{"value": 5.0, "reason": "probe"}}},
		{"force_tag_value", m{"tag_id": 7.0, "lift": true}, call{"DELETE", "/api/tags/7/force", nil}},
		{"create_tag", m{"org_id": 1.0, "gateway_id": 3.0, "code": "40001", "alias": "P", "data_type": "INT", "scan_rate_ms": 500.0},
			call{"POST", "/api/tags", m{"gateway_id": 3.0, "code": "40001", "alias": "P", "data_type": "INT", "scan_rate_ms": 500.0}}},
		{"update_tags", m{"tag_ids": ids(7.0), "set": m{"alias": "Q"}, "rev": 3.0}, call{"PUT", "/api/tags/7", m{"alias": "Q", "rev": 3.0}}},
		{"update_tags", m{"tag_ids": ids(7.0, 8.0), "set": m{"stale_after_s": nil}},
			call{"PUT", "/api/tags/bulk", m{"ids": ids(7.0, 8.0), "set": m{"stale_after_s": nil}}}},
		{"restore_tag_revision", m{"tag_id": 7.0, "rev": 2.0}, call{"POST", "/api/tags/7/revisions/2/restore", nil}},
		{"delete_tags", m{"tag_ids": ids(7.0, 8.0)}, call{"POST", "/api/tags/bulk-delete", m{"ids": ids(7.0, 8.0), "force": false}}},
		{"get_tag_sheet", m{"gateway_id": 3.0}, call{"GET", "/api/tags/export?gateway_id=3&format=csv&lang=en", nil}},
		{"import_tags", m{"gateway_id": 3.0, "csv": "Name;Address;Type"}, call{"POST", "/api/tags/import/file", nil}},
		{"list_gateways", m{"area_id": 2.0}, call{"GET", "/api/gateways?area_id=2", nil}},
		{"get_gateway", m{"gateway_id": 3.0}, call{"GET", "/api/gateways/3/diagnostics", nil}},
		{"create_gateway", m{"name": "PLC", "area_id": 2.0, "driver_type": "S7", "connection_config": m{"host": "10.0.0.1"}},
			call{"POST", "/api/gateways", m{"name": "PLC", "area_id": 2.0, "driver_type": "S7", "connection_config": m{"host": "10.0.0.1"}}}},
		// The rest of the connection goes back as it was, its secrets masked.
		{"update_gateway", m{"gateway_id": 3.0, "scan_rate_ms": 500.0, "connection_config": m{"host": "10.0.0.2", "slot": nil}},
			call{"PUT", "/api/gateways/3", m{"scan_rate_ms": 500.0, "connection_config": m{"host": "10.0.0.2", "password": "********"}}}},
		{"update_gateway", m{"gateway_id": 3.0, "enabled": false}, call{"PUT", "/api/gateways/3", m{"enabled": false}}},
		{"copy_gateway", m{"gateway_id": 3.0, "name": "Pump 2", "connection_config": m{"host": "10.0.0.2"}, "replace_in_names": m{"from": "P01", "to": "P02"}},
			call{"POST", "/api/gateways/3/copy", m{"name": "Pump 2", "connection_config": m{"host": "10.0.0.2"}, "replace_in_names": m{"from": "P01", "to": "P02"}}}},
		{"delete_gateway", m{"gateway_id": 3.0, "force": true}, call{"DELETE", "/api/gateways/3", nil}},
		{"test_gateway", m{"gateway_id": 3.0}, call{"POST", "/api/gateways/3/test", nil}},
		{"browse_opcua_nodes", m{"gateway_id": 3.0, "node_id": "i=85"}, call{"POST", "/api/gateways/3/browse", m{"node_id": "i=85"}}},
		{"import_lorawan_tags", m{"gateway_id": 3.0, "devices": lorawan}, call{"POST", "/api/gateways/3/lorawan/devices/import", m{"devices": lorawan}}},
		{"send_lorawan_downlink", m{"gateway_id": 3.0, "device_id": "v2", "f_port": 10.0, "payload_hex": "01"},
			call{"POST", "/api/gateways/3/lorawan/downlink", m{"device_id": "v2", "f_port": 10.0, "payload_hex": "01"}}},
	} {
		s, calls := plantMCP(t, map[string]string{"GET /api/gateways": "200 []",
			"GET /api/gateways/3": `200 {"id":3,"connection_config":{"host":"10.0.0.1","slot":1,"password":"********"}}`})
		if _, err := s.executeTool(c.tool, c.args); err != nil {
			t.Errorf("%s: %v", c.tool, err)
			continue
		}
		made := slices.DeleteFunc(slices.Clone(*calls), func(c call) bool { return strings.HasPrefix(c.path, "/api/organizations/") || c.path == "/api/sites" })
		if got := made[len(made)-1]; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\ngot  %v\nwant %v", c.tool, got, c.want)
		}
	}
	s, calls := plantMCP(t, nil)
	for tool, args := range map[string]m{"write_tag_value": {"tag_id": 7.0}, "update_tags": {"tag_ids": ids(7.0)}, "delete_tags": {},
		"update_gateway": {"gateway_id": 3.0}, "import_tags": {"gateway_id": 3.0}} {
		if _, err := s.executeTool(tool, args); err == nil {
			t.Errorf("%s with %v accepted", tool, args)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("an incomplete call reached the API: %v", *calls)
	}
}

// What refused a change reaches the model whole: it can act on it.
func TestToolRefusals(t *testing.T) {
	s, calls := plantMCP(t, map[string]string{
		"POST /api/tags/bulk-delete": `200 {"deleted":[],"in_use":[{"id":7,"alias":"P","uses":[{"kind":"synoptic","id":4,"name":"Boilers"}]}],"held":[]}`})
	if out, err := s.executeTool("delete_tags", map[string]interface{}{"tag_ids": []interface{}{7.0}}); err != nil || !strings.Contains(out, "Boilers") {
		t.Errorf("where the tag is used is lost: %s %v", out, err)
	}
	*calls = nil
	if _, err := s.executeTool("delete_gateway", map[string]interface{}{"gateway_id": 3.0}); err == nil || !strings.Contains(err.Error(), "2300 tags") {
		t.Errorf("a gateway with tags: %v", err)
	}
	for _, c := range *calls {
		if c.method == "DELETE" {
			t.Error("a gateway with tags was deleted without force")
		}
	}
}

func TestGetTagIncludes(t *testing.T) {
	s, _ := plantMCP(t, map[string]string{"GET /api/tags/7/usage": `200 [{"kind":"alarm","id":1,"name":"high"}]`,
		"GET /api/tags/7/revisions": `200 [{"rev":2,"action":"updated","at":"2026-12-24T10:00:00Z","changes":[{"field":"alias","old":"a","new":"b"}],"tag":{"alias":"b"}}]`,
		"GET /api/tags/7/alarms":    `200 [{"threshold":90}]`})
	out, err := s.executeTool("get_tag", map[string]interface{}{"tag_id": 7.0, "include": []interface{}{"usage", "revisions", "alarms"}})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		ID        int                          `json:"id"`
		Rev       int                          `json:"rev"`
		Current   struct{ Quality string }     `json:"current"`
		Usage     []tagUse                     `json:"usage"`
		Revisions []map[string]json.RawMessage `json:"revisions"`
		Alarms    []interface{}                `json:"alarms"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.ID != 7 || got.Rev != 1 || got.Current.Quality != "good" ||
		len(got.Usage) != 1 || len(got.Revisions) != 1 || got.Revisions[0]["tag"] != nil || len(got.Alarms) != 1 {
		t.Errorf("%v %s", err, out)
	}
}

// What a client may run without asking, and what it must confirm.
func TestTagAndGatewayToolAnnotations(t *testing.T) {
	is := func(b *bool) bool { return b != nil && *b }
	for name, want := range map[string]string{"list_tags": "read", "get_tag": "read", "get_tag_values": "read", "get_tag_sheet": "read",
		"list_gateways": "read", "get_gateway": "read", "test_gateway": "read", "browse_opcua_nodes": "read",
		"write_tag_value": "destroy", "force_tag_value": "destroy", "delete_tags": "destroy", "delete_gateway": "destroy", "send_lorawan_downlink": "destroy",
		"create_tag": "write", "update_tags": "write", "import_tags": "write", "restore_tag_revision": "write", "create_gateway": "write", "update_gateway": "write", "copy_gateway": "write"} {
		tool, ok := classicTool(name)
		if !ok {
			t.Errorf("no tool %s", name)
			continue
		}
		got := "write"
		switch {
		case is(tool.Annotations.ReadOnlyHint):
			got = "read"
		case is(tool.Annotations.DestructiveHint):
			got = "destroy"
		}
		if got != want {
			t.Errorf("%s is annotated %s, not %s", name, got, want)
		}
	}
}

func TestLoRaWANImportTakesTheFieldsWithoutATag(t *testing.T) {
	devices := []lorawanDevice{
		{DeviceID: "s1", AvailableFields: map[string]string{"temperature": "21.5", "battery": "3.6", "door": "true"},
			FieldTypes: map[string]string{"temperature": "REAL", "battery": "REAL", "door": "BOOL"}, ExistingTags: []string{"s1/battery"}},
		{DeviceID: "s2", AvailableFields: map[string]string{"temperature": "20"}, FieldTypes: map[string]string{"temperature": "REAL"},
			ExistingTags: []string{"s2/temperature"}},
	}
	got := fmt.Sprint(lorawanImport(devices, nil, nil, true))
	if want := "[map[device_id:s1 fields:[map[data_type:BOOL historize:true name:door] map[data_type:REAL historize:true name:temperature]]]]"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := lorawanImport(devices, []string{"s1"}, []string{"battery"}, true); len(got) != 0 {
		t.Errorf("a field that has a tag: %v", got)
	}
}
