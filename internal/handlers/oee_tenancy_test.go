package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

func oeeTestContext(query string, claims jwt.MapClaims, org *int) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/oee/history-v2?"+query, nil)
	if claims != nil {
		c.Set(middleware.UserKey, claims)
	}
	if org != nil {
		c.Set(middleware.ContextKeyOrganizationID, *org)
	}
	return c, w
}

// The rollup a user reads is their organization's: it was every
// organization's lines averaged into one row.
func TestTheRollupIsTheCallersOrganizations(t *testing.T) {
	org := 7
	c, _ := oeeTestContext("", jwt.MapClaims{"role": "viewer", "org_id": float64(org)}, &org)
	target, ok := historyTargetOf(c, nil)
	if !ok {
		t.Fatal("the rollup was refused")
	}
	if target.profileID != nil || target.org == nil || *target.org != org {
		t.Fatalf("target = %+v, want organization %d's rollup", target, org)
	}
	pred, arg := target.where(4)
	if !strings.Contains(pred, "h.profile_id IS NULL") || !strings.Contains(pred, "h.org_id = $4") {
		t.Errorf("predicate %q does not select the organization's rollup", pred)
	}
	if p, ok := arg.(*int); !ok || p == nil || *p != org {
		t.Errorf("argument = %v, want %d", arg, org)
	}
}

// The global administrator with no organization selected keeps seeing
// every rollup; one who selected an organization sees that one's.
func TestTheGlobalAdministratorsRollup(t *testing.T) {
	global := jwt.MapClaims{"role": "admin"}
	c, _ := oeeTestContext("profile_id=0", global, nil)
	target, ok := historyTargetOf(c, nil)
	if !ok || target.org != nil || target.profileID != nil {
		t.Fatalf("global admin target = %+v, %v; want every organization's rollup", target, ok)
	}

	org := 3
	c, _ = oeeTestContext("", global, &org)
	target, _ = historyTargetOf(c, nil)
	if target.org == nil || *target.org != org {
		t.Fatalf("global admin with an organization selected: target = %+v", target)
	}
}

// Without an organization and not the global administrator, the filter
// matches nothing rather than everything.
func TestNoOrganizationReadsNoRollup(t *testing.T) {
	c, _ := oeeTestContext("", jwt.MapClaims{"role": "viewer"}, nil)
	target, _ := historyTargetOf(c, nil)
	if target.org == nil || *target.org != -1 {
		t.Fatalf("target = %+v, want the organization that matches nothing", target)
	}
}

func TestAnInvalidProfileIsRefusedBeforeTheDatabase(t *testing.T) {
	org := 1
	c, w := oeeTestContext("profile_id=abc", jwt.MapClaims{"role": "viewer", "org_id": float64(org)}, &org)
	if _, ok := historyTargetOf(c, nil); ok {
		t.Fatal("a non-numeric profile_id was accepted")
	}
	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
}

func TestAProfileTargetFiltersByProfileOnly(t *testing.T) {
	id := 12
	pred, arg := historyTarget{profileID: &id}.where(3)
	if pred != "h.profile_id = $3" || arg != 12 {
		t.Errorf("where = %q, %v", pred, arg)
	}
}

func TestAnAlertIsNotifiedWithItsOrganization(t *testing.T) {
	org := 4
	if idOrZero(&org) != 4 || idOrZero(nil) != 0 {
		t.Error("idOrZero")
	}
}

func TestALossRequestNeedsAValidProfile(t *testing.T) {
	org := 1
	for _, raw := range []string{"", "0", "x", "-3"} {
		c, w := oeeTestContext("", jwt.MapClaims{"role": "viewer", "org_id": float64(org)}, &org)
		if _, ok := NewLossesHandler(nil, NewOEEHandler(nil)).profileOf(c, raw); ok {
			t.Errorf("profile %q was accepted", raw)
		}
		if w.Code != http.StatusBadRequest {
			t.Errorf("profile %q: status %d, want 400", raw, w.Code)
		}
	}
}
