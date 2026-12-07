package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

func TestNewDriverImportBodies(t *testing.T) {
	b, err := snmpImportBody([]string{"ups"}, []string{"1.3.6.1.2.1.33.1.2.5.0*0.1=Tensione batteria", "1.3.6.1.2.1.1.3.0"}, true)
	if err != nil {
		t.Fatal(err)
	}
	pts := b["points"].([]map[string]interface{})
	if len(pts) != 2 || pts[0]["factor"] != 0.1 || pts[0]["name"] != "Tensione batteria" || pts[1]["factor"] != nil {
		t.Errorf("%v", pts)
	}
	if _, err = snmpImportBody(nil, []string{"1.3.6*0"}, true); err == nil {
		t.Error("factor 0 accepted")
	}
	if _, err = snmpImportBody(nil, nil, true); err == nil {
		t.Error("nothing accepted")
	}
	b, err = enipImportBody([]string{"Motor"}, []string{"Program:Main.Counter=Contapezzi", "@1/1/7:SHORT_STRING"}, false)
	if err != nil || b["historize"] != false || len(b["points"].([]map[string]interface{})) != 2 {
		t.Errorf("%v %v", b, err)
	}
	if _, err = enipImportBody(nil, []string{"=x"}, true); err == nil {
		t.Error("an empty code accepted")
	}
	b, err = wmbusImportBody(nil, []string{"12345678/2=Volume"}, true)
	if err != nil || b["points"].([]map[string]interface{})[0]["record"] != 2 {
		t.Errorf("%v %v", b, err)
	}
	for _, bad := range []string{"5/0", "12345678", "12345678/x"} {
		if _, err := wmbusImportBody(nil, []string{bad}, true); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestNewDriverTools(t *testing.T) {
	var calls []string
	var bodies []map[string]interface{}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		var b map[string]interface{}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			_ = json.Unmarshal(raw, &b)
		}
		bodies = append(bodies, b)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer core.Close()
	s := &mcpServer{client: api.New(core.URL, "token", 2)}
	for _, c := range []struct {
		tool string
		args map[string]interface{}
		want string
	}{
		{"scan_snmp_agent", map[string]interface{}{"gateway_id": float64(7), "presets": []interface{}{"ups"}}, "POST /api/gateways/7/snmp/discover"},
		{"list_snmp_objects", map[string]interface{}{"gateway_id": float64(7), "preset": "ups"}, "GET /api/gateways/7/snmp/objects?preset=ups"},
		{"import_snmp_points", map[string]interface{}{"gateway_id": float64(7), "presets": []interface{}{"ups"}}, "POST /api/gateways/7/snmp/import"},
		{"list_snmp_traps", map[string]interface{}{"gateway_id": float64(7)}, "GET /api/gateways/7/snmp/traps?limit=100"},
		{"upload_enip_tags", map[string]interface{}{"gateway_id": float64(8)}, "POST /api/gateways/8/enip/discover"},
		{"list_enip_tags", map[string]interface{}{"gateway_id": float64(8), "q": "motor"}, "GET /api/gateways/8/enip/tags?q=motor"},
		{"import_enip_tags", map[string]interface{}{"gateway_id": float64(8), "tags": []interface{}{"Motor"}}, "POST /api/gateways/8/enip/import"},
		{"list_wmbus_meters", map[string]interface{}{"gateway_id": float64(9)}, "GET /api/gateways/9/wmbus/meters"},
		{"set_wmbus_key", map[string]interface{}{"gateway_id": float64(9), "meter": "12345678", "key": "00112233445566778899AABBCCDDEEFF"}, "PUT /api/gateways/9/wmbus/meters/12345678/key"},
		{"set_wmbus_key", map[string]interface{}{"gateway_id": float64(9), "meter": "12345678", "delete": true}, "DELETE /api/gateways/9/wmbus/meters/12345678/key"},
		{"import_wmbus_points", map[string]interface{}{"gateway_id": float64(9), "meters": []interface{}{"12345678"}}, "POST /api/gateways/9/wmbus/import"},
	} {
		if _, err := s.executeTool(c.tool, c.args); err != nil {
			t.Fatalf("%s: %v", c.tool, err)
		}
		if got := calls[len(calls)-1]; got != c.want {
			t.Errorf("%s: %s, want %s", c.tool, got, c.want)
		}
	}
	if bodies[0]["presets"].([]interface{})[0] != "ups" || bodies[8]["key"] != "00112233445566778899AABBCCDDEEFF" {
		t.Errorf("bodies %v", bodies)
	}
	for _, bad := range []struct {
		tool string
		args map[string]interface{}
	}{
		{"import_snmp_points", map[string]interface{}{"gateway_id": float64(7)}},
		{"import_enip_tags", map[string]interface{}{"gateway_id": float64(8)}},
		{"set_wmbus_key", map[string]interface{}{"gateway_id": float64(9), "meter": "123"}},
		{"set_wmbus_key", map[string]interface{}{"gateway_id": float64(9), "meter": "12345678"}},
		{"list_wmbus_meters", map[string]interface{}{}},
	} {
		if _, err := s.executeTool(bad.tool, bad.args); err == nil {
			t.Errorf("%s %v accepted", bad.tool, bad.args)
		}
	}
}
