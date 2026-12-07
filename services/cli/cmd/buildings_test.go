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

// The FDD, airport and CMMS tools call the right endpoints, and say that a
// switched-off module is switched off.
func TestBuildingsTools(t *testing.T) {
	var calls []string
	var lastBody map[string]interface{}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		lastBody = nil
		if r.Body != nil {
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &lastBody)
		}
		if strings.HasPrefix(r.URL.Path, "/api/airport/") {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"module 'airport' (Airport) is disabled for this organization","code":"module_disabled","module":"airport"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer core.Close()
	s := &mcpServer{client: api.New(core.URL, "token", 2)}
	for _, c := range []struct {
		tool string
		args map[string]interface{}
		want string
	}{
		{"list_fdd_faults", map[string]interface{}{"status": "active"}, "GET /api/fdd/faults?status=active"},
		{"create_work_order_from_fault", map[string]interface{}{"fault_id": float64(9), "assignee": "tecnico"}, "POST /api/fdd/faults/9/work-order?"},
		{"replay_fdd_rules", map[string]interface{}{"equipment_id": float64(3), "hours": float64(48)}, "POST /api/fdd/equipment/3/replay?"},
		{"list_work_orders", map[string]interface{}{"mine": true, "status": "assigned"}, "GET /api/cmms/work-orders?status=assigned&mine=1"},
		{"act_on_work_order", map[string]interface{}{"work_order_id": float64(4), "action": "complete", "notes": "fatto"}, "POST /api/cmms/work-orders/4/actions?"},
		{"get_cmms_kpis", map[string]interface{}{"from": "2026-11-01"}, "GET /api/cmms/kpis?from=2026-11-01"},
	} {
		if _, err := s.executeTool(c.tool, c.args); err != nil {
			t.Fatalf("%s: %v", c.tool, err)
		}
		if got := calls[len(calls)-1]; got != c.want {
			t.Errorf("%s: %s, want %s", c.tool, got, c.want)
		}
		if c.tool == "act_on_work_order" && (lastBody["action"] != "complete" || lastBody["notes"] != "fatto") {
			t.Errorf("action body %v", lastBody)
		}
	}
	_, err := s.executeTool("list_flights", map[string]interface{}{"gate": "B12"})
	if err == nil || !strings.Contains(err.Error(), `module "airport" is switched off`) {
		t.Fatalf("switched-off module: %v", err)
	}
	if _, err := s.executeTool("set_gate_hvac_mode", map[string]interface{}{"mode": "on"}); err == nil {
		t.Error("a mode without the gate accepted")
	}
	names := map[string]bool{}
	for _, tool := range buildingsTools() {
		names[tool.Name] = true
	}
	if len(names) != 19 {
		t.Errorf("%d buildings tools", len(names))
	}
}
