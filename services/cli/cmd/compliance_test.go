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

// The MCP server never signs (docs/modules/COMPLIANCE.md): no tool takes a
// signature or a password, a "signature" in a call's arguments never
// reaches the core API, and every request says it comes from the MCP
// server, so the core API refuses a signature even if one got through.
func TestMCPNeverSigns(t *testing.T) {
	s := &mcpServer{client: api.New("http://core", "token", 0)}
	resp := s.handleToolsList(&jsonRPCRequest{ID: 1})
	raw, _ := json.Marshal(resp.Result)
	var res struct {
		Tools []struct {
			Name        string `json:"name"`
			InputSchema struct {
				Properties map[string]interface{} `json:"properties"`
			} `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if strings.HasPrefix(tool.Name, "sign") || strings.HasPrefix(tool.Name, "approve") || strings.Contains(tool.Name, "_sign_") {
			t.Errorf("tool %s signs", tool.Name)
		}
		for p := range tool.InputSchema.Properties {
			if p == "signature" || p == "password" || p == "totp" {
				t.Errorf("tool %s takes %q", tool.Name, p)
			}
		}
	}

	var bodies []string
	var clients []string
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		clients = append(clients, r.Header.Get(api.ClientHeader))
		_, _ = w.Write([]byte(`{}`))
	}))
	defer core.Close()
	t.Setenv("OPENEDGE_URL", core.URL)
	t.Setenv("OPENEDGE_TOKEN", "token")
	client, _ := getMCPClient()
	s = &mcpServer{client: client}
	sig := map[string]interface{}{"password": "secret", "totp": "123456", "meaning": "approved"}
	for _, call := range []struct {
		name string
		args map[string]interface{}
	}{
		{"write_tag_value", map[string]interface{}{"tag_id": float64(1), "value": float64(5), "signature": sig}},
		{"verify_audit_chain", map[string]interface{}{"signature": sig}},
	} {
		if _, err := s.executeTool(call.name, call.args); err != nil {
			t.Fatalf("%s: %v", call.name, err)
		}
	}
	if len(bodies) < 2 {
		t.Fatalf("calls: %v", bodies)
	}
	for i, b := range bodies {
		if strings.Contains(b, "signature") || strings.Contains(b, "secret") {
			t.Errorf("call %d carried the signature: %s", i, b)
		}
		if clients[i] != "mcp" {
			t.Errorf("call %d without %s: mcp (got %q)", i, api.ClientHeader, clients[i])
		}
	}
}
