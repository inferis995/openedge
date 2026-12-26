package cmd

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// The server's state is read, a backup can be started, and nothing here
// restores or deletes one.
func TestServerStateTools(t *testing.T) {
	var calls []string
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		_, _ = w.Write([]byte(`{}`))
	}))
	defer core.Close()
	s := &mcpServer{client: api.New(core.URL, "token", 0)}
	for _, what := range []string{"", "problems", "backups", "backup_files", "schema", "notifications"} {
		if _, err := s.executeTool("get_server_state", map[string]interface{}{"what": what}); err != nil {
			t.Errorf("%q: %v", what, err)
		}
	}
	if _, err := s.executeTool("run_backup", map[string]interface{}{}); err != nil {
		t.Error(err)
	}
	if _, err := s.executeTool("get_server_state", map[string]interface{}{"what": "restore"}); err == nil {
		t.Error("an unknown state was answered")
	}
	want := []string{"GET /api/system/problems", "GET /api/system/problems", "GET /api/system/backup/status", "GET /api/system/backup/catalog",
		"GET /api/system/schema", "GET /api/system/notifications/status", "POST /api/system/backup/run?async=1"}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("calls %q", calls)
	}
	readOnly := map[string]bool{}
	for _, tool := range serverStateTools() {
		a := annotateTool(tool.Name)
		readOnly[tool.Name] = a.ReadOnlyHint != nil && *a.ReadOnlyHint
	}
	if !reflect.DeepEqual(readOnly, map[string]bool{"get_server_state": true, "run_backup": false}) {
		t.Errorf("read only: %v", readOnly)
	}
}
