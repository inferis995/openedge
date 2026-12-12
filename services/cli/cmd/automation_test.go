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

// The building automation tools call the right endpoints with the right
// bodies.
func TestAutomationTools(t *testing.T) {
	var calls []string
	var lastBody map[string]interface{}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		lastBody = nil
		if r.Body != nil {
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &lastBody)
		}
		_, _ = w.Write([]byte(`{"id":3,"name":"Uffici","now":{"value":21},"next":null,"weekly":[]}`))
	}))
	defer core.Close()
	s := &mcpServer{client: api.New(core.URL, "token", 2)}
	for _, c := range []struct {
		tool string
		args map[string]interface{}
		want string
	}{
		{"list_automation_schedules", map[string]interface{}{}, "GET /api/automation/schedules"},
		{"list_automation_schedules", map[string]interface{}{"schedule_id": float64(3)}, "GET /api/automation/schedules/3/preview"},
		{"get_schedule_value_now", map[string]interface{}{"schedule_id": float64(3)}, "GET /api/automation/schedules/3"},
		{"override_schedule", map[string]interface{}{"schedule_id": float64(3), "value": float64(23), "minutes": float64(30)}, "POST /api/automation/schedules/3/override"},
		{"override_schedule", map[string]interface{}{"schedule_id": float64(3), "cancel": true}, "DELETE /api/automation/schedules/3/override"},
		{"list_scenes", map[string]interface{}{"scene_id": float64(2)}, "GET /api/automation/scenes/2"},
		{"activate_scene", map[string]interface{}{"scene_id": float64(2)}, "POST /api/automation/scenes/2/activate"},
		{"activate_scene", map[string]interface{}{"scene_id": float64(2), "deactivate": true}, "POST /api/automation/scenes/2/deactivate"},
		{"list_automation_calendars", map[string]interface{}{"calendar_id": float64(1), "year": float64(2027)}, "GET /api/automation/calendars/1"},
		{"list_automation_runs", map[string]interface{}{"kind": "scene"}, "GET /api/automation/runs"},
	} {
		out, err := s.executeTool(c.tool, c.args)
		if err != nil {
			t.Fatalf("%s: %v", c.tool, err)
		}
		if got := calls[len(calls)-1]; got != c.want {
			t.Errorf("%s: %s, want %s", c.tool, got, c.want)
		}
		if c.tool == "get_schedule_value_now" && (!strings.Contains(out, `"now"`) || strings.Contains(out, "weekly")) {
			t.Errorf("value now: %s", out)
		}
		if c.tool == "override_schedule" && c.args["minutes"] != nil && (lastBody["value"] != float64(23) || lastBody["minutes"] != float64(30)) {
			t.Errorf("override body %v", lastBody)
		}
	}
	if _, err := s.executeTool("override_schedule", map[string]interface{}{"schedule_id": float64(3)}); err == nil {
		t.Error("an override without a value accepted")
	}
	if len(automationTools()) != 7 {
		t.Errorf("%d automation tools", len(automationTools()))
	}
}
