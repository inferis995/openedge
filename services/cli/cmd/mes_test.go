package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// The MES tools call the right endpoints, resolve a lot code, and say that a
// switched-off module is switched off.
func TestMESTools(t *testing.T) {
	var calls []string
	var lastBody map[string]interface{}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		if r.Body != nil {
			b, _ := io.ReadAll(r.Body)
			lastBody = nil
			_ = json.Unmarshal(b, &lastBody)
		}
		switch {
		case r.URL.Path == "/api/traceability/lots":
			_, _ = w.Write([]byte(`[{"id":7,"code":"RAW-1"},{"id":8,"code":"RAW-10"}]`))
		case strings.HasPrefix(r.URL.Path, "/api/quality/"):
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"module 'quality' (SPC) is disabled for this organization","code":"module_disabled","module":"quality"}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer core.Close()
	s := &mcpServer{client: api.New(core.URL, "token", 2)}

	if _, err := s.executeTool("set_production_order_status", map[string]interface{}{"order_id": float64(5), "action": "start"}); err != nil {
		t.Fatal(err)
	}
	if calls[0] != "POST /api/production-orders/5/actions?" || lastBody["action"] != "start" {
		t.Errorf("status: %v %v", calls, lastBody)
	}
	if _, err := s.executeTool("get_lot_trace", map[string]interface{}{"lot": "RAW-1", "direction": "backward"}); err != nil {
		t.Fatal(err)
	}
	if got := calls[len(calls)-1]; got != "GET /api/traceability/lots/7/trace?direction=backward" {
		t.Errorf("trace: %s", got)
	}
	if _, err := s.executeTool("get_downtime_pareto", map[string]interface{}{"group_by": "machine", "from": "2026-12-01"}); err != nil {
		t.Fatal(err)
	}
	if got := calls[len(calls)-2]; got != "GET /api/downtime/pareto?from=2026-12-01&group_by=machine" {
		t.Errorf("pareto: %s", got)
	}
	_, err := s.executeTool("get_spc_chart", map[string]interface{}{"characteristic_id": float64(3)})
	if err == nil || !strings.Contains(err.Error(), `module "quality" is switched off`) {
		t.Fatalf("switched-off module: %v", err)
	}
	if _, err := s.executeTool("justify_downtime", map[string]interface{}{"reason_id": float64(2)}); err == nil {
		t.Error("justify without the event accepted")
	}
	names := map[string]bool{}
	for _, tool := range mesTools() {
		names[tool.Name] = true
	}
	if len(names) != 13 {
		t.Errorf("%d MES tools", len(names))
	}
}
