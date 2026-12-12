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

// The tenant billing, occupancy and special systems tools call the right
// endpoints, are all read-only, and offer no issue nor command.
func TestTenantsOccupancySpecialTools(t *testing.T) {
	var calls []string
	var lastBody map[string]interface{}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		lastBody = nil
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			_ = json.Unmarshal(b, &lastBody)
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer core.Close()
	s := &mcpServer{client: api.New(core.URL, "token", 2)}
	for _, c := range []struct {
		tool string
		args map[string]interface{}
		want string
	}{
		{"list_tenants", map[string]interface{}{"site_id": float64(1)}, "GET /api/tenant-billing/tenants?site_id=1"},
		{"list_tenant_statements", map[string]interface{}{"statement_id": float64(7)}, "GET /api/tenant-billing/statements/7"},
		{"list_tenant_statements", map[string]interface{}{"status": "issued"}, "GET /api/tenant-billing/statements?status=issued"},
		{"preview_tenant_statements", map[string]interface{}{"site_id": float64(1), "from": "2026-11-01", "to": "2026-11-30", "tenant_id": float64(3)},
			"POST /api/tenant-billing/preview"},
		{"get_occupancy", map[string]interface{}{}, "GET /api/occupancy/spaces"},
		{"get_occupancy", map[string]interface{}{"events": true, "space_id": float64(2)}, "GET /api/occupancy/events?space_id=2"},
		{"get_occupancy_analytics", map[string]interface{}{"from": "2026-11-01"}, "GET /api/occupancy/analytics?from=2026-11-01"},
		{"get_special_systems_dashboard", map[string]interface{}{"site_id": float64(1)}, "GET /api/special-systems/dashboard?site_id=1"},
		{"list_special_system_events", map[string]interface{}{"state": "alarm"}, "GET /api/special-systems/events?state=alarm"},
	} {
		if _, err := s.executeTool(c.tool, c.args); err != nil {
			t.Fatalf("%s: %v", c.tool, err)
		}
		if got := calls[len(calls)-1]; got != c.want {
			t.Errorf("%s: %s, want %s", c.tool, got, c.want)
		}
		if c.tool == "preview_tenant_statements" && (lastBody["site_id"] != float64(1) || lastBody["to"] != "2026-11-30") {
			t.Errorf("preview body %v", lastBody)
		}
	}
	if _, err := s.executeTool("preview_tenant_statements", map[string]interface{}{"site_id": float64(1)}); err == nil {
		t.Error("a preview without a period accepted")
	}
	tools := tenantsOccupancySpecialTools()
	if len(tools) != 7 {
		t.Errorf("%d tools", len(tools))
	}
	for _, tool := range tools {
		if a := annotateTool(tool.Name); a.ReadOnlyHint == nil || !*a.ReadOnlyHint {
			t.Errorf("%s is not read-only", tool.Name)
		}
		if strings.Contains(tool.Name, "issue") || strings.Contains(tool.Name, "command") {
			t.Errorf("%s: an agent does not issue statements nor command panels", tool.Name)
		}
	}
}
