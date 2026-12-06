package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// An unknown key must never be written (a silent typo), nor a core one (the
// core cannot be switched off).
func TestValidateModuleChange(t *testing.T) {
	ok := []string{"oee", "shifts", "recipes", "maintenance", "kpis", "equipment", "schedules", "forecast"}
	if _, valid := validateModuleChange(&moduleChange{Disabled: &ok}); !valid {
		t.Error("vertical modules refused")
	}
	for _, bad := range []string{"trend", "synoptics", "reports", "i3x", "alarms", "map", "oee_profiles", "nope", "ha"} {
		list := []string{bad}
		if _, valid := validateModuleChange(&moduleChange{Disable: list}); valid {
			t.Errorf("%q accepted for disable", bad)
		}
		if _, valid := validateModuleChange(&moduleChange{Disabled: &list}); valid {
			t.Errorf("%q accepted in disabled", bad)
		}
	}
}

// The answer lists the whole catalog; core modules are always on whatever
// is stored.
func TestModuleStates(t *testing.T) {
	states := moduleStates([]string{"oee", "shifts", "synoptics"})
	if len(states) != len(modules.Catalog) {
		t.Fatalf("%d states for %d modules", len(states), len(modules.Catalog))
	}
	for _, s := range states {
		want := s.Key != "oee" && s.Key != "shifts"
		if s.Enabled != want {
			t.Errorf("%s enabled=%v, want %v", s.Key, s.Enabled, want)
		}
		if s.Core && !s.Enabled {
			t.Errorf("core module %s reported off", s.Key)
		}
	}
}

// Only a global administrator changes an organization's modules; the check
// comes before anything touches the database.
func TestSetModulesRefusesOrgAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &OrganizationsHandler{}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodPut, "/api/organizations/2/modules", bytes.NewBufferString(`{"disable":["oee"]}`))
	c.Params = gin.Params{{Key: "id", Value: "2"}}
	c.Set(middleware.UserKey, jwt.MapClaims{"role": "admin", "org_id": float64(2)})
	c.Set(middleware.ContextKeyOrganizationID, 2)
	h.SetModules(c)
	if w.Code != http.StatusForbidden {
		t.Fatalf("org admin got %d, want 403", w.Code)
	}
}

func TestGetModuleCatalog(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/modules/catalog", nil)
	GetModuleCatalog(c)
	var body struct {
		Packs   []modules.Pack   `json:"packs"`
		Modules []modules.Module `json:"modules"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Packs) != len(modules.Packs) || len(body.Modules) != len(modules.Catalog) {
		t.Fatalf("catalog answered %d packs, %d modules", len(body.Packs), len(body.Modules))
	}
	// Lists are lists, never null: the UI iterates them without checks.
	if !bytes.Contains(w.Body.Bytes(), []byte(`"requires":[]`)) || bytes.Contains(w.Body.Bytes(), []byte(`null`)) {
		t.Errorf("catalog has null lists: %s", w.Body.String()[:200])
	}
}
