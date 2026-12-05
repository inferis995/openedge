package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

func TestMBusImportBody(t *testing.T) {
	b, err := mbusImportBody([]string{"5"}, []string{"33000001/2=Tensione", "6/1"}, true)
	if err != nil {
		t.Fatal(err)
	}
	pts := b["points"].([]map[string]interface{})
	if len(pts) != 2 || pts[0]["address"] != "33000001" || pts[0]["record"] != 2 || pts[0]["name"] != "Tensione" {
		t.Errorf("%v", pts)
	}
	for _, bad := range [][]string{{"5"}, {"5/x"}, {"/1"}} {
		if _, perr := mbusImportBody(nil, bad, true); perr == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if _, perr := mbusImportBody(nil, nil, true); perr == nil {
		t.Error("nothing accepted")
	}
}

func TestMBusTools(t *testing.T) {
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
	}{
		{"scan_mbus_network", map[string]interface{}{"gateway_id": float64(9), "mode": "primary", "low": float64(1), "high": float64(10)}},
		{"list_mbus_meters", map[string]interface{}{"gateway_id": float64(9)}},
		{"import_mbus_points", map[string]interface{}{"gateway_id": float64(9), "meters": []interface{}{"5"}}},
	} {
		if _, err := s.executeTool(c.tool, c.args); err != nil {
			t.Fatalf("%s: %v", c.tool, err)
		}
	}
	want := []string{"POST /api/gateways/9/mbus/discover", "GET /api/gateways/9/mbus/meters", "POST /api/gateways/9/mbus/import"}
	for i, w := range want {
		if i >= len(calls) || calls[i] != w {
			t.Fatalf("calls %v", calls)
		}
	}
	if bodies[0]["mode"] != "primary" || bodies[0]["low"] != float64(1) || bodies[2]["meters"].([]interface{})[0] != "5" {
		t.Errorf("bodies %v", bodies)
	}
	if _, err := s.executeTool("import_mbus_points", map[string]interface{}{"gateway_id": float64(9)}); err == nil {
		t.Error("nothing to import accepted")
	}
}
