package cmd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

func TestAPIKeyTools(t *testing.T) {
	var calls []string
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = w.Write([]byte(`[{"id":4}]`))
	}))
	defer core.Close()
	s := &mcpServer{client: api.New(core.URL, "token", 0)}
	if _, err := s.executeTool("list_api_keys", map[string]interface{}{}); err == nil {
		t.Error("no organization, and an answer")
	}
	if out, err := s.executeTool("list_api_keys", map[string]interface{}{"org_id": 7.0}); err != nil || !strings.Contains(out, "4") {
		t.Errorf("%s %v", out, err)
	}
	if out, err := s.executeTool("delete_api_key", map[string]interface{}{"org_id": 7.0, "key_id": 4.0}); err != nil || !strings.Contains(out, "revoked") {
		t.Errorf("%s %v", out, err)
	}
	if got := strings.Join(calls, ", "); got != "GET /api/organizations/7/api-keys, DELETE /api/organizations/7/api-keys/4" {
		t.Errorf("calls %s", got)
	}
	if a := annotateTool("delete_api_key"); a.DestructiveHint == nil || !*a.DestructiveHint {
		t.Error("revoking a key is not marked destructive")
	}
}

func TestKeyExpiry(t *testing.T) {
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	for in, want := range map[string]string{"90d": "2026-05-30T10:00:00Z", "2027-06-30": "2027-06-30T23:59:59Z", "never": "", "0d": "error", "": "error", "soon": "error"} {
		got, err := keyExpiry(in, now)
		s := ""
		switch {
		case err != nil:
			s = "error"
		case got != nil:
			s = got.Format(time.RFC3339)
		}
		if s != want {
			t.Errorf("%q: %s, want %s", in, s, want)
		}
	}
}
