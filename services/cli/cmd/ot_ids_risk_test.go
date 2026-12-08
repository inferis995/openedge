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

// The IDS and risk tools are listed (the count is logged: README and the
// skill quote it), the read ones annotated read-only, none accepts a risk;
// detections are decided in bulk, a risk is created or changed, the
// overview gathers three reads; impacts parse.
//
//nolint:gocyclo // one scenario, step by step
func TestOTIDSRiskTools(t *testing.T) {
	s := &mcpServer{client: api.New("http://core", "token", 0)}
	resp := s.handleToolsList(&jsonRPCRequest{ID: 1})
	raw, _ := json.Marshal(resp.Result)
	var res struct {
		Tools []struct {
			Name        string `json:"name"`
			Annotations struct {
				ReadOnly *bool `json:"readOnlyHint"`
			} `json:"annotations"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	t.Logf("MCP tools: %d", len(res.Tools))
	seen, ro := map[string]bool{}, map[string]bool{}
	for _, tool := range res.Tools {
		if seen[tool.Name] {
			t.Errorf("tool %s listed twice", tool.Name)
		}
		seen[tool.Name] = true
		ro[tool.Name] = tool.Annotations.ReadOnly != nil && *tool.Annotations.ReadOnly
		if strings.Contains(tool.Name, "accept") && strings.Contains(tool.Name, "risk") {
			t.Errorf("tool %s accepts a risk", tool.Name)
		}
	}
	for _, n := range []string{"get_ot_ids_summary", "list_ot_ids_detections", "decide_ot_ids_detection", "list_ot_ids_baseline", "list_ot_risks",
		"list_ot_risk_threats", "save_ot_risk", "get_ot_risk_overview", "create_ot_risk_action", "export_ot_risk_report"} {
		if !seen[n] {
			t.Errorf("tool %s missing", n)
		}
	}
	if !ro["list_ot_ids_detections"] || !ro["get_ot_risk_overview"] || ro["save_ot_risk"] || ro["decide_ot_ids_detection"] {
		t.Error("annotations")
	}

	var calls []string
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" "+string(b))
		_, _ = w.Write([]byte(`{}`))
	}))
	defer core.Close()
	s = &mcpServer{client: api.New(core.URL, "token", 0)}
	for _, c := range []struct {
		name string
		args map[string]interface{}
	}{
		{"decide_ot_ids_detection", map[string]interface{}{"detection_ids": []interface{}{float64(4), float64(5)}, "action": "whitelist", "note": "ok"}},
		{"list_ot_ids_detections", map[string]interface{}{"severity": "high"}},
		{"save_ot_risk", map[string]interface{}{"zone_id": float64(2), "threat_key": "T01"}},
		{"save_ot_risk", map[string]interface{}{"risk_id": float64(7), "likelihood": float64(2)}},
		{"get_ot_risk_overview", map[string]interface{}{}},
	} {
		if _, err := s.runTool(c.name, c.args); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
	want := []string{"POST /api/ot-ids/detections/bulk? ", "GET /api/ot-ids/detections?", "POST /api/ot-risk/risks? ", "PUT /api/ot-risk/risks/7? ",
		"GET /api/ot-risk/heatmap", "GET /api/ot-risk/sl", "GET /api/ot-risk/reviews"}
	if len(calls) != len(want) {
		t.Fatalf("calls: %v", calls)
	}
	for i, w := range want {
		if !strings.HasPrefix(calls[i], w) {
			t.Errorf("call %d: %q, want %q", i, calls[i], w)
		}
	}
	if !strings.Contains(calls[0], `"action":"whitelist"`) || !strings.Contains(calls[1], "status=active") || !strings.Contains(calls[1], "severity=high") {
		t.Errorf("bodies: %v", calls[:2])
	}

	im, err := parseImpacts("production=5, safety=3")
	if err != nil || im["production"] != 5 || im["safety"] != 3 {
		t.Errorf("impacts: %v %v", im, err)
	}
	if _, err := parseImpacts("production=9"); err == nil {
		t.Error("impact 9 accepted")
	}
}
