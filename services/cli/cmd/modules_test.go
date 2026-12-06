package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

const testCatalog = `{"packs":[{"key":"core","core":true},{"key":"production"},{"key":"buildings"}],
"modules":[{"key":"trend","pack":"core","core":true,"requires":[]},
{"key":"oee","pack":"production","requires":["shifts"]},{"key":"shifts","pack":"production","requires":[]},
{"key":"equipment","pack":"buildings","requires":[]},{"key":"schedules","pack":"buildings","requires":[]}]}`

func TestCatalogKeysAndResolve(t *testing.T) {
	var cat moduleCatalog
	if err := json.Unmarshal([]byte(testCatalog), &cat); err != nil {
		t.Fatal(err)
	}
	if got, err := cat.expandModuleKeys([]string{"buildings", "oee"}); err != nil || !reflect.DeepEqual(got, []string{"equipment", "schedules", "oee"}) {
		t.Errorf("expand = %v, %v", got, err)
	}
	for _, bad := range []string{"trend", "core", "nope"} {
		if _, err := cat.expandModuleKeys([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if got := cat.resolve(nil, nil, []string{"shifts"}); !reflect.DeepEqual(got, []string{"oee", "shifts"}) {
		t.Errorf("disabling shifts = %v", got)
	}
	if got := cat.resolve([]string{"oee", "shifts"}, []string{"oee"}, nil); len(got) != 0 {
		t.Errorf("enabling oee = %v", got)
	}
}

// A tool of a switched-off module says so, instead of answering with
// nothing; set_org_modules sends the change with packs expanded.
func TestModuleToolsAndDisabledError(t *testing.T) {
	var lastPut map[string]interface{}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/modules/catalog":
			_, _ = w.Write([]byte(testCatalog))
		case r.URL.Path == "/api/equipment/templates":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"module 'equipment' (Equipment templates) is disabled for this organization","code":"module_disabled","module":"equipment"}`))
		case r.Method == http.MethodPut && r.URL.Path == "/api/organizations/3/modules":
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &lastPut)
			_, _ = w.Write([]byte(`{"disabled":["equipment","schedules"]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer core.Close()
	s := &mcpServer{client: api.New(core.URL, "token", 2)}

	_, err := s.executeTool("list_equipment_templates", map[string]interface{}{})
	if err == nil || !strings.Contains(err.Error(), `module "equipment" is switched off`) {
		t.Fatalf("disabled module error = %v", err)
	}
	if mod, ok := api.ModuleDisabled(err); !ok || mod != "equipment" {
		t.Errorf("ModuleDisabled = %q, %v", mod, ok)
	}

	if _, err := s.executeTool("set_org_modules", map[string]interface{}{"org_id": float64(3), "disable": "buildings"}); err != nil {
		t.Fatal(err)
	}
	if d, _ := lastPut["disable"].([]interface{}); len(d) != 2 || d[0] != "equipment" || d[1] != "schedules" {
		t.Errorf("PUT body %v", lastPut)
	}
	if _, err := s.executeTool("set_org_modules", map[string]interface{}{"org_id": float64(3), "disable": "trend"}); err == nil {
		t.Error("switching off a core module accepted")
	}
}
