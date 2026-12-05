package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// The bindings an agent gives ({prop, tag_id}) reach the synoptic in the
// shape the page reads ({prop, tagId}), writable kept.
func TestImportHTMLWidgetBindings(t *testing.T) {
	var body map[string]interface{}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer core.Close()
	s := &mcpServer{client: api.New(core.URL, "token", 2)}
	_, err := s.executeTool("import_html_widget", map[string]interface{}{
		"name": "UTA 1", "html_source": "<html></html>",
		"bindings": []interface{}{
			map[string]interface{}{"prop": "tMandata", "tag_id": float64(31)},
			map[string]interface{}{"prop": "setpoint", "tag_id": float64(32), "writable": true},
			map[string]interface{}{"prop": "libero", "tag_id": nil},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := body["layout"].([]interface{})[0].(map[string]interface{})["config"].(map[string]interface{})
	got, _ := json.Marshal(cfg["bindings"])
	want := `[{"prop":"tMandata","tagId":31},{"prop":"setpoint","tagId":32,"writable":true},{"prop":"libero","tagId":null}]`
	if string(got) != want {
		t.Errorf("bindings %s\nwant %s", got, want)
	}
	if _, err := s.executeTool("import_html_widget", map[string]interface{}{
		"name": "x", "html_source": "<p>", "bindings": []interface{}{map[string]interface{}{"tag_id": float64(1)}},
	}); err == nil {
		t.Error("a binding without prop accepted")
	}
}
