package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

func TestKNXImportBody(t *testing.T) {
	b, err := knxImportBody(nil, []string{"1/2/1:1.001>1/2/0=Luce cucina", "1/1/1:9.001"}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	points := b["points"].([]map[string]interface{})
	if len(points) != 2 || points[0]["write_address"] != "1/2/0" || points[0]["name"] != "Luce cucina" || points[1]["dpt"] != "9.001" {
		t.Errorf("points %v", points)
	}
	if _, perr := knxImportBody(nil, []string{"1/1/1"}, false, true); perr == nil {
		t.Error("a point without a type accepted")
	}
	f := filepath.Join(t.TempDir(), "ga.csv")
	if werr := os.WriteFile(f, []byte("Address\n1/1/1\n"), 0o600); werr != nil {
		t.Fatal(werr)
	}
	b, err = knxImportBody([]string{f}, nil, true, true)
	if err != nil || b["ets_base64"] != "QWRkcmVzcwoxLzEvMQo=" || b["preview"] != true {
		t.Errorf("file %v %v", b, err)
	}
}

// The KNX tools reach the endpoints they name.
func TestKNXTools(t *testing.T) {
	var calls []string
	var lastBody map[string]interface{}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		lastBody = nil
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			_ = json.Unmarshal(b, &lastBody)
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer core.Close()
	s := &mcpServer{client: api.New(core.URL, "token", 2)}
	if _, err := s.executeTool("import_knx_group_addresses", map[string]interface{}{"gateway_id": float64(7),
		"points": []interface{}{map[string]interface{}{"address": "1/1/1", "dpt": "9.001"}}}); err != nil {
		t.Fatal(err)
	}
	if p, _ := lastBody["points"].([]interface{}); len(p) != 1 || lastBody["historize"] != true {
		t.Errorf("body %v", lastBody)
	}
	if _, err := s.executeTool("import_knx_group_addresses", map[string]interface{}{"gateway_id": float64(7), "ets": "Address;\n1/1/1\n"}); err != nil ||
		lastBody["ets_base64"] != "QWRkcmVzczsKMS8xLzEK" {
		t.Errorf("an ETS export: %v, body %v", err, lastBody)
	}
	calls = calls[1:]
	if _, err := s.executeTool("list_knx_bus", map[string]interface{}{"gateway_id": float64(7)}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0] != "POST /api/gateways/7/knx/import" || calls[1] != "GET /api/gateways/7/knx/seen" {
		t.Errorf("calls %v", calls)
	}
	if _, err := s.executeTool("import_knx_group_addresses", map[string]interface{}{"gateway_id": float64(7)}); err == nil {
		t.Error("nothing to import accepted")
	}
}
