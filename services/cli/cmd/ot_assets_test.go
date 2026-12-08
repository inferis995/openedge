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

// The OT inventory's tools are listed (the count is logged: README and the
// skill quote it); a CSV import previews then commits with the suggested
// mapping corrected by the agent's; conduit rules and column mappings parse.
//
//nolint:gocyclo // one scenario, step by step
func TestOTAssetTools(t *testing.T) {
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
	seen := map[string]bool{}
	readOnly := map[string]bool{}
	for _, tool := range res.Tools {
		if seen[tool.Name] {
			t.Errorf("tool %s listed twice", tool.Name)
		}
		seen[tool.Name] = true
		readOnly[tool.Name] = tool.Annotations.ReadOnly != nil && *tool.Annotations.ReadOnly
	}
	for _, n := range []string{"list_ot_assets", "sync_ot_assets", "import_ot_assets", "import_zeek_logs", "import_csaf_advisories",
		"list_ot_vulnerabilities", "decide_ot_vulnerability", "create_vulnerability_action", "list_ot_zones", "save_ot_zone", "save_ot_conduit",
		"check_ot_conformance", "identify_ot_gateway", "export_ot_inventory_report"} {
		if !seen[n] {
			t.Errorf("tool %s missing", n)
		}
	}
	if !readOnly["check_ot_conformance"] || !readOnly["list_ot_assets"] || readOnly["import_ot_assets"] {
		t.Error("annotations")
	}

	var calls []string
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, r.Method+" "+r.URL.Path+" "+string(b))
		if r.URL.Path == "/api/ot-assets/import/preview" {
			_, _ = w.Write([]byte(`{"import_id":9,"headers":["Nome","IP","Tipo"],"mapping":{"0":"name","1":"ip"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"created":1}`))
	}))
	defer core.Close()
	t.Setenv("OPENEDGE_URL", core.URL)
	t.Setenv("OPENEDGE_TOKEN", "token")
	client, _ := getMCPClient()
	s = &mcpServer{client: client}
	if _, err := s.executeTool("import_ot_assets", map[string]interface{}{"content": "Nome,IP,Tipo\nPLC,10.0.0.1,PLC\n",
		"mapping": map[string]interface{}{"2": "role"}}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || !strings.HasPrefix(calls[1], "POST /api/ot-assets/import/9/commit") || !strings.Contains(calls[1], `"2":"role"`) ||
		!strings.Contains(calls[1], `"0":"name"`) {
		t.Errorf("calls %v", calls)
	}
	calls = nil
	if _, err := s.executeTool("decide_ot_vulnerability", map[string]interface{}{"match_id": float64(4), "status": "confirmed", "signature": "x"}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "PUT /api/ot-assets/vulnerabilities/4") || strings.Contains(calls[0], "signature") {
		t.Errorf("decide %v", calls)
	}

	rules, err := parseRules([]string{"s7comm:102/tcp", "https", "502", ":161/udp"})
	if err != nil || len(rules) != 4 || rules[0]["port"] != 102 || rules[2]["port"] != 502 || rules[3]["transport"] != "udp" || rules[1]["service"] != "https" {
		t.Errorf("rules %+v %v", rules, err)
	}
	m, err := parseMapping("Tipo=role, 1=ip", []string{"Nome", "IP", "Tipo"}, map[string]string{"0": "name"})
	if err != nil || m["2"] != "role" || m["1"] != "ip" || m["0"] != "name" {
		t.Errorf("mapping %+v %v", m, err)
	}
	if _, err := parseMapping("Altro=role", []string{"Nome"}, nil); err == nil {
		t.Error("an unknown column accepted")
	}
}
