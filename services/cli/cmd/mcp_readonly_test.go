package cmd

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// sampleArg is a value a schema takes.
func sampleArg(name string, schema map[string]interface{}) interface{} {
	switch name {
	case "from", "start":
		return "2026-12-01"
	case "to", "end":
		return "2026-12-02"
	case "tz":
		return "Europe/Rome"
	case "interval":
		return "1h"
	case "what":
		return "backups"
	}
	if of, ok := schema["enum"].([]string); ok && len(of) > 0 {
		return of[0]
	}
	switch schema["type"] {
	case "integer", "number":
		return 7
	case "boolean":
		return true
	case "array":
		items, _ := schema["items"].(map[string]interface{})
		return []interface{}{sampleArg("", items)}
	case "object":
		return map[string]interface{}{}
	}
	return "7"
}

// needWrite are the read-only tools the server wants the write scope for all
// the same: the audit trail records who verified it, and when.
var needWrite = map[string]bool{"verify_audit_chain": true}

// A tool said to be read-only is offered to who granted read-only access: the
// server must not refuse it for the method it is asked with.
func TestReadOnlyToolsWorkWithAReadOnlyToken(t *testing.T) {
	number := regexp.MustCompile(`/7(/|$)`)
	var tool string
	calls := map[string]int{}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls[tool]++
		if route := number.ReplaceAllString(r.URL.Path, "/:id$1"); !middleware.ReadsOnly(r.Method, route) {
			t.Errorf("%s is said to be read-only and asks %s %s, which a read-only token may not", tool, r.Method, route)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer core.Close()
	for _, x := range classicTools() {
		if !isReadOnlyTool(x) || needWrite[x.Name] {
			continue
		}
		tool = x.Name
		schema, _ := x.InputSchema.(map[string]interface{})
		props, _ := schema["properties"].(map[string]interface{})
		args := map[string]interface{}{}
		for name, p := range props {
			prop, _ := p.(map[string]interface{})
			args[name] = sampleArg(name, prop)
		}
		delete(args, "refresh")                 // has the controller asked again, which is an action
		if tool == "get_forecast_suggestions" { // about a tag or a meter, not both
			delete(args, "meter_id")
		}
		res := callTool(t, &mcpServer{client: api.New(core.URL, "token", 0)}, tool, args)
		if calls[tool] == 0 {
			t.Errorf("%s asked nothing, so nothing was tested: %s", tool, res.Content[0].Text)
		}
	}
}
