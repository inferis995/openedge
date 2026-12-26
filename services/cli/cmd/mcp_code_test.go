package cmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// The stdio transport is one JSON message per line, and a notification gets
// no answer. The LSP-style Content-Length framing this server used to write
// is read by no MCP client: the official SDKs never finished initialize.
func TestMCPStdioWritesOneJSONMessagePerLine(t *testing.T) {
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	s := &mcpServer{
		client: api.New("http://core", "token", 0),
		reader: bufio.NewReader(strings.NewReader(in)),
		writer: bufio.NewWriter(&out),
	}
	s.serve()

	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 replies (the notification gets none), got %d: %q", len(lines), out.String())
	}
	for i, line := range lines {
		var resp map[string]interface{}
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("line %d is not one JSON message: %q", i, line)
		}
	}
	if strings.Contains(out.String(), "Content-Length") {
		t.Fatal("stdio must not use Content-Length framing")
	}
}

func TestMCPInitializeAnnouncesPromptsAndInstructions(t *testing.T) {
	s := &mcpServer{client: api.New("http://core", "token", 0)}
	resp := s.handle(&jsonRPCRequest{ID: 1, Method: "initialize", Params: json.RawMessage(`{}`)})
	raw, _ := json.Marshal(resp.Result)
	var res struct {
		Capabilities map[string]interface{} `json:"capabilities"`
		Instructions string                 `json:"instructions"`
		ResultType   string                 `json:"resultType"`
	}
	_ = json.Unmarshal(raw, &res)
	if _, ok := res.Capabilities["prompts"]; !ok {
		t.Fatalf("the prompts capability must be declared: %s", raw)
	}
	if !strings.Contains(res.Instructions, "org_id") {
		t.Fatalf("the instructions should explain org_id once: %q", res.Instructions)
	}
	if res.ResultType != "complete" {
		t.Fatalf("every result carries resultType: %s", raw)
	}
}

func TestMCPServerDiscover(t *testing.T) {
	s := &mcpServer{client: api.New("http://core", "token", 0)}
	resp := s.handle(&jsonRPCRequest{ID: 1, Method: "server/discover"})
	if resp.Error != nil {
		t.Fatalf("server/discover is required from 2026-07-28: %v", resp.Error.Message)
	}
	raw, _ := json.Marshal(resp.Result)
	var res struct {
		SupportedVersions []string               `json:"supportedVersions"`
		Meta              map[string]interface{} `json:"_meta"`
		TTLMs             int64                  `json:"ttlMs"`
		CacheScope        string                 `json:"cacheScope"`
	}
	_ = json.Unmarshal(raw, &res)
	if len(res.SupportedVersions) == 0 || res.SupportedVersions[0] != "2026-07-28" {
		t.Fatalf("supportedVersions: %v", res.SupportedVersions)
	}
	if res.Meta["io.modelcontextprotocol/serverInfo"] == nil || res.TTLMs == 0 || res.CacheScope == "" {
		t.Fatalf("serverInfo, ttlMs and cacheScope expected: %s", raw)
	}
}

// fakeAlarmsCore answers every call with a list of alarms, indented as the
// core API does, and records the methods it was called with.
func fakeAlarmsCore(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
  {"tag_name": "T1", "severity": "critical"},
  {"tag_name": "T2", "severity": "warning"},
  {"tag_name": "T3", "severity": "critical"}
]`))
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func callTool(t *testing.T, s *mcpServer, name string, args map[string]interface{}) mcpCallResult {
	t.Helper()
	params, _ := json.Marshal(map[string]interface{}{"name": name, "arguments": args})
	resp := s.handle(&jsonRPCRequest{ID: 1, Method: "tools/call", Params: params})
	if resp.Error != nil {
		t.Fatalf("%s: protocol error %v", name, resp.Error.Message)
	}
	raw, _ := json.Marshal(resp.Result)
	var res mcpCallResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	return res
}

func TestMCPToolResultsAreCompactAndErrorsFlagged(t *testing.T) {
	core, _ := fakeAlarmsCore(t)
	s := &mcpServer{client: api.New(core.URL, "token", 0)}

	ok := callTool(t, s, "list_active_alarms", map[string]interface{}{})
	if ok.IsError || strings.Contains(ok.Content[0].Text, "\n") {
		t.Fatalf("a result should be compact JSON: %q", ok.Content[0].Text)
	}
	bad := callTool(t, s, "no_such_tool", map[string]interface{}{})
	if !bad.IsError {
		t.Fatal("a failed call must carry isError: true")
	}
}

// A result that is too long is shortened to JSON that can still be read, with
// what was left out.
func TestMCPOutputCap(t *testing.T) {
	old := mcpMaxOutputBytes
	mcpMaxOutputBytes = 1500
	defer func() { mcpMaxOutputBytes = old }()

	rows := make([]map[string]int, 1000)
	for i := range rows {
		rows[i] = map[string]int{"id": i}
	}
	list, _ := json.Marshal(map[string]interface{}{"total": 1000, "items": rows})
	series, _ := json.Marshal(map[string]interface{}{"series": []interface{}{
		map[string]interface{}{"tag_id": 1, "rows": rows}, map[string]interface{}{"tag_id": 2, "rows": rows}}})
	for name, in := range map[string]string{"list": string(list), "series": string(series), "text": strings.Repeat("à", 5000)} {
		out := capOutput(in)
		var got struct {
			Truncated cutNote
			Result    interface{}
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || len(out) > mcpMaxOutputBytes || !utf8.ValidString(out) || got.Truncated.Note == "" {
			t.Fatalf("%s: %v, %d bytes: %s", name, err, len(out), out)
		}
		switch name {
		case "list":
			r := got.Result.(map[string]interface{})
			if n := len(r["items"].([]interface{})); r["total"] != 1000.0 || n < 20 || got.Truncated.Lists[0] != (cutList{"$.items", n, 1000}) {
				t.Errorf("list: %s", out)
			}
		case "series":
			r := got.Result.(map[string]interface{})["series"].([]interface{})
			if len(r) != 2 || len(got.Truncated.Lists) != 2 || got.Truncated.Lists[1].Path != "$.series[1].rows" {
				t.Errorf("each series keeps its first rows: %s", out)
			}
		case "text":
			if !strings.HasPrefix(got.Result.(string), strings.Repeat("à", 100)) {
				t.Errorf("text: %s", out)
			}
		}
	}
	if got := capOutput(`{"a": 1}`); got != `{"a": 1}` {
		t.Errorf("a short answer is touched: %s", got)
	}
}

func TestCodeModeListsTwoTools(t *testing.T) {
	s := &mcpServer{client: api.New("http://core", "token", 0), mode: mcpModeCode}
	resp := s.handle(&jsonRPCRequest{ID: 1, Method: "tools/list"})
	raw, _ := json.Marshal(resp.Result)
	var res mcpToolsListResult
	_ = json.Unmarshal(raw, &res)
	if len(res.Tools) != 2 || res.Tools[0].Name != "search" || res.Tools[1].Name != "execute" {
		t.Fatalf("code mode offers search and execute, got %d tools", len(res.Tools))
	}
	if len(raw) > 8000 {
		t.Fatalf("code mode's tools/list should stay small, it is %d bytes", len(raw))
	}
}

func TestCodeModeSearch(t *testing.T) {
	s := &mcpServer{client: api.New("http://core", "token", 0), mode: mcpModeCode}

	res := callTool(t, s, "search", map[string]interface{}{"query": "active alarms"})
	if res.IsError || !strings.Contains(res.Content[0].Text, `"list_active_alarms"`) {
		t.Fatalf("keyword search: %q", res.Content[0].Text)
	}
	res = callTool(t, s, "search", map[string]interface{}{"code": "catalog => catalog.filter(t => t.name === 'delete_tags').map(t => t.readOnly)"})
	if res.IsError || res.Content[0].Text != "[false]" {
		t.Fatalf("code search: %q", res.Content[0].Text)
	}
	res = callTool(t, s, "search", map[string]interface{}{"names": []interface{}{"list_tags"}})
	if res.IsError || !strings.Contains(res.Content[0].Text, `"inputSchema"`) {
		t.Fatalf("names search: %q", res.Content[0].Text)
	}
}

func TestCodeModeExecuteFiltersOnTheServer(t *testing.T) {
	core, _ := fakeAlarmsCore(t)
	s := &mcpServer{client: api.New(core.URL, "token", 0), mode: mcpModeCode}

	res := callTool(t, s, "execute", map[string]interface{}{
		"code": "const a = openedge.call('list_active_alarms', {}); a.filter(x => x.severity === 'critical').map(x => x.tag_name)",
	})
	if res.IsError || res.Content[0].Text != `["T1","T3"]` {
		t.Fatalf("got %q", res.Content[0].Text)
	}
	// A function body with return and await works as well.
	res = callTool(t, s, "execute", map[string]interface{}{
		"code": "const a = await openedge.call('list_active_alarms'); console.log('seen', a.length); return a.length",
	})
	if res.IsError || res.Content[0].Text != `{"logs":["seen 3"],"result":3}` {
		t.Fatalf("got %q", res.Content[0].Text)
	}
	// A failed call is an Error the script can catch.
	res = callTool(t, s, "execute", map[string]interface{}{
		"code": "try { openedge.call('nope', {}) } catch (e) { e.message }",
	})
	if !strings.Contains(res.Content[0].Text, "find it with search") {
		t.Fatalf("got %q", res.Content[0].Text)
	}
}

func TestCodeModeExecuteIsReadOnlyByDefault(t *testing.T) {
	core, seen := fakeAlarmsCore(t)
	s := &mcpServer{client: api.New(core.URL, "token", 0), mode: mcpModeCode}

	for _, name := range []string{"delete_tags", "write_tag_value", "create_gateway", "test_siem_destination"} {
		res := callTool(t, s, "execute", map[string]interface{}{"code": "openedge.call('" + name + "', {tag_id: 1, gateway_id: 1, id: 1})"})
		if !res.IsError || !strings.Contains(res.Content[0].Text, "read-only") {
			t.Fatalf("%s must be refused in read-only code mode: %q", name, res.Content[0].Text)
		}
	}
	if len(*seen) != 0 {
		t.Fatalf("a refused write must not reach the API: %v", *seen)
	}

	s.codeAllowWrites = true
	res := callTool(t, s, "execute", map[string]interface{}{"code": "openedge.call('delete_tags', {tag_ids: [7]}); 'done'"})
	if res.IsError {
		t.Fatalf("with --code-allow-writes the write goes through: %q", res.Content[0].Text)
	}
	if len(*seen) != 1 || (*seen)[0] != "POST /api/tags/bulk-delete" {
		t.Fatalf("expected one deletion, got %v", *seen)
	}
}

func TestCodeModeExecuteLimits(t *testing.T) {
	core, _ := fakeAlarmsCore(t)
	s := &mcpServer{client: api.New(core.URL, "token", 0), mode: mcpModeCode}

	res := callTool(t, s, "execute", map[string]interface{}{"code": "for (let i = 0; i < 1000; i++) openedge.call('list_active_alarms', {})"})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "calls in one execute") {
		t.Fatalf("the call limit must stop a runaway loop: %q", res.Content[0].Text)
	}
	// Nothing to reach outside the sandbox.
	res = callTool(t, s, "execute", map[string]interface{}{"code": "[typeof require, typeof fetch, typeof setTimeout, typeof process]"})
	if res.Content[0].Text != `["undefined","undefined","undefined","undefined"]` {
		t.Fatalf("the sandbox exposes more than openedge and console: %q", res.Content[0].Text)
	}
}

func TestCodeModeHidesClassicToolsFromCalls(t *testing.T) {
	core, _ := fakeAlarmsCore(t)
	s := &mcpServer{client: api.New(core.URL, "token", 0), mode: mcpModeCode}
	res := callTool(t, s, "delete_tags", map[string]interface{}{"tag_ids": []interface{}{1}})
	if !res.IsError {
		t.Fatal("in code mode a classic tool is reached through execute, not directly")
	}
}
