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

// Every report tool is listed, and each reaches the endpoint it names with
// the body the API expects.
func TestReportTools(t *testing.T) {
	type call struct {
		method, path string
		body         map[string]interface{}
	}
	var calls []call
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := call{method: r.Method, path: r.URL.RequestURI()}
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			_ = json.Unmarshal(b, &c.body)
		}
		calls = append(calls, c)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer core.Close()
	s := &mcpServer{client: api.New(core.URL, "token", 2)}

	listed := map[string]bool{}
	for _, tool := range reportTools() {
		listed[tool.Name] = true
	}
	cases := []struct {
		tool   string
		args   map[string]interface{}
		method string
		path   string
	}{
		{"list_report_templates", nil, "GET", "/api/reports/templates"},
		{"get_report_template", map[string]interface{}{"template_id": float64(4)}, "GET", "/api/reports/templates/4"},
		{"save_report_template", map[string]interface{}{"name": "x", "definition": map[string]interface{}{"title": "x"}}, "POST", "/api/reports/templates"},
		{"save_report_template", map[string]interface{}{"template_id": float64(4), "name": "x", "definition": map[string]interface{}{}}, "PUT", "/api/reports/templates/4"},
		{"list_report_schedules", nil, "GET", "/api/reports/schedules"},
		{"save_report_schedule", map[string]interface{}{"template_id": float64(4), "name": "d", "cron": "0 6 * * *",
			"period": map[string]interface{}{"kind": "day", "offset": float64(-1)}, "enabled": false}, "POST", "/api/reports/schedules"},
		{"run_report", map[string]interface{}{"schedule_id": float64(7)}, "POST", "/api/reports/schedules/7/run"},
		{"run_report", map[string]interface{}{"template_id": float64(4), "period": map[string]interface{}{"kind": "month"}}, "POST", "/api/reports/templates/4/run"},
		{"list_report_archive", nil, "GET", "/api/reports/archive?limit=50"},
		{"get_report_link", map[string]interface{}{"archive_id": float64(9)}, "POST", "/api/reports/archive/9/link"},
	}
	for _, c := range cases {
		if !listed[c.tool] {
			t.Errorf("%s is not listed", c.tool)
		}
		calls = nil
		if c.args == nil {
			c.args = map[string]interface{}{}
		}
		if _, err := s.executeTool(c.tool, c.args); err != nil {
			t.Fatalf("%s: %v", c.tool, err)
		}
		if len(calls) != 1 || calls[0].method != c.method || calls[0].path != c.path {
			t.Errorf("%s called %+v, want %s %s", c.tool, calls, c.method, c.path)
		}
	}
	// The schedule's enabled flag is passed through, not defaulted over.
	calls = nil
	_, _ = s.executeTool("save_report_schedule", cases[5].args)
	if calls[0].body["enabled"] != false {
		t.Errorf("enabled = %v", calls[0].body["enabled"])
	}
	if _, err := s.executeTool("run_report", map[string]interface{}{}); err == nil {
		t.Error("run_report with nothing to run accepted")
	}
}

// The period of a report is days of its plant, not of UTC.
func TestTheArchiveInTheZoneOfEachReport(t *testing.T) {
	var list []archivedReport
	if err := json.Unmarshal([]byte(`[{"id":1,"title":"Day","period_from":"2026-12-14T23:00:00Z","period_to":"2026-12-15T23:00:00Z",
		"timezone":"Europe/Rome","created_at":"2026-12-16T05:00:07.9Z","delivery_status":"sent","files":[{"format":"pdf","size":24000}]}]`), &list); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	printArchive(&b, list)
	wants(t, b.String(), "1  Day  2026-12-15 00:00 +01:00  2026-12-16 00:00 +01:00  2026-12-16 06:00 +01:00  sent  pdf 23KB")
}
