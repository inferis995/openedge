package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// write_tag_value goes through POST /api/tags/{id}/write — the endpoint gated
// on the write-tags permission and audited — and carries false and 0 as such.
func TestWriteToolUsesThePlantWriteEndpoint(t *testing.T) {
	var got []string
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var b map[string]interface{}
		_ = json.Unmarshal(body, &b)
		raw, _ := json.Marshal(b["value"])
		got = append(got, r.Method+" "+r.URL.Path+" "+string(raw))
		_, _ = w.Write([]byte(`{"message":"Write command sent"}`))
	}))
	defer core.Close()

	s := &mcpServer{client: api.New(core.URL, "token", 1)}
	for _, v := range []interface{}{false, float64(0), 42.5} {
		if _, err := s.executeTool("write_tag_value", map[string]interface{}{"tag_id": float64(7), "value": v}); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"POST /api/tags/7/write false", "POST /api/tags/7/write 0", "POST /api/tags/7/write 42.5"}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("calls %v, want %v", got, want)
		}
	}
	if _, err := s.executeTool("write_tag_value", map[string]interface{}{"tag_id": float64(7)}); err == nil {
		t.Error("a write without a value was sent")
	}
}
