package handlers

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/mesroles"
)

// guarded is a handler behind its role, as the route has them.
func guarded(guard, h gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		guard(c)
		if !c.IsAborted() {
			h(c)
		}
	}
}

// An operator operates; who plans and who manages do so where their role is;
// who may only read touches nothing.
func TestProductionRoles(t *testing.T) {
	f := newLotsFix(t)
	ctx := context.Background()
	f.exec(`UPDATE assets SET area_id = NULL`)
	var paint, press, area, other int
	q := func(dst *int, sql string, args ...any) {
		t.Helper()
		if err := f.db.QueryRowContext(ctx, sql, args...).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	q(&area, `INSERT INTO areas (site_id, name) SELECT id, 'Presse' FROM sites WHERE org_id = 1 LIMIT 1 RETURNING id`)
	q(&other, `INSERT INTO areas (site_id, name) SELECT id, 'Verniciatura' FROM sites WHERE org_id = 1 LIMIT 1 RETURNING id`)
	q(&press, `INSERT INTO assets (org_id, name, area_id) VALUES (1, 'P', $1) RETURNING id`, area)
	q(&paint, `INSERT INTO assets (org_id, name, area_id) VALUES (1, 'V', $1) RETURNING id`, other)
	// bob manages the presses; carla has no role.
	f.exec(`INSERT INTO mes_user_roles (org_id, user_id, role, area_id) VALUES (1, 2, 'production_manager', $1)`, area)
	h := f.h
	want := func(what string, got, code int) {
		t.Helper()
		if got != code {
			t.Errorf("%s: %d, want %d", what, got, code)
		}
	}
	code, _ := f.call(h.CreateOrder, carla, 0, map[string]any{"code": "A", "asset_id": press})
	want("an operator creates", code, http.StatusForbidden)
	code, _ = f.call(h.CreateOrder, bob, 0, map[string]any{"code": "A", "asset_id": paint})
	want("a manager creates elsewhere", code, http.StatusForbidden)
	code, _ = f.call(h.CreateOrder, bob, 0, map[string]any{"code": "A"})
	want("a manager of an area creates on no machine", code, http.StatusForbidden)
	code, out := f.call(h.CreateOrder, bob, 0, map[string]any{"code": "A", "asset_id": press})
	want("a manager creates", code, http.StatusCreated)
	id := int64(out["id"].(float64))
	plan := h.OrderRole(mesroles.Plan)
	code, _ = f.call(guarded(plan, h.UpdateOrder), bob, id, map[string]any{"asset_id": paint})
	want("a manager moves an order out of the area", code, http.StatusForbidden)
	code, out = f.call(h.OrderAction, carla, id, map[string]any{"action": "start"})
	want("an operator starts", code, http.StatusOK)
	code, out = f.call(h.OrderAction, carla, id, map[string]any{"action": "cancel", "reason": "x"})
	want("an operator cancels", code, http.StatusForbidden)
	if out["code"] != "production_role" {
		t.Errorf("answer %v", out)
	}
	f.exec(`INSERT INTO mes_user_roles (org_id, user_id, role) VALUES (1, 3, 'production_viewer')`)
	enter := guarded(h.OrderRole(mesroles.Operate), h.OrderQuantity)
	code, _ = f.call(enter, carla, id, map[string]any{"good": 1})
	want("who only reads enters pieces", code, http.StatusForbidden)
	code, _ = f.call(enter, bob, id, map[string]any{"good": 1})
	want("the manager enters pieces", code, http.StatusOK)
	code, _ = f.call(h.OrderAction, carla, id, map[string]any{"action": "pause"})
	want("who only reads pauses", code, http.StatusForbidden)
	code, _ = f.call(h.OrderAction, bob, id, map[string]any{"action": "cancel", "reason": "x"})
	want("the manager cancels", code, http.StatusOK)
	if o, err := h.Store.GetOrder(ctx, 1, id); err != nil || o.Status != mes.StatusCancelled {
		t.Errorf("order %v %v", o, err)
	}

	// Only this module's roles are given and taken here.
	code, _ = f.call(h.AddRole, alice, 0, map[string]any{"user_id": bob, "role": "quality_manager"})
	want("a quality manager named here", code, http.StatusBadRequest)
	var quality int
	q(&quality, `SELECT id FROM mes_user_roles WHERE role = 'quality_manager'`)
	code, _ = f.call(h.DeleteRole, alice, int64(quality), nil)
	want("a quality manager removed here", code, http.StatusNotFound)
	code, out = f.call(h.AddRole, alice, 0, map[string]any{"user_id": carla, "role": "planner", "area_id": other})
	want("a planner named", code, http.StatusCreated)
	code, _ = f.call(h.DeleteRole, alice, int64(out["id"].(float64)), nil)
	want("and removed", code, http.StatusNoContent)
}
