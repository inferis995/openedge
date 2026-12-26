package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/mesroles"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
	"github.com/ralph/industrial-edge-middleware/internal/qms"
)

// Who may do what on orders and stops, the production report, the scrap
// reasons, the corrections of a stop (docs/modules/MES.md).

// may answers 403 when the caller has not the role a request needs on what is
// in these areas.
func (h *MESHandler) may(c *gin.Context, org int, l mesroles.Level, areas []int, err error) bool {
	if err != nil {
		mesError(c, err)
		return false
	}
	a, err := mesroles.AccessOf(c.Request.Context(), h.Store.DB, org, userIDOf(c), isOrgAdmin(c))
	if err != nil {
		mesError(c, err)
		return false
	}
	if a.May(l, areas) {
		return true
	}
	msg := map[mesroles.Level]string{
		mesroles.Operate: "you may only read here",
		mesroles.Plan:    "this is for the production managers and the planners of the area, and the administrators",
		mesroles.Manage:  "this is for the production managers of the area and the administrators",
	}[l]
	c.AbortWithStatusJSON(http.StatusForbidden, coded(msg, "production_role"))
	return false
}

// areasOf finds the areas of what a route's id names.
type areasOf func(ctx context.Context, org int, id int64) ([]int, error)

// OrderRole lets through who has a role on the order of the path.
func (h *MESHandler) OrderRole(l mesroles.Level) gin.HandlerFunc {
	return h.role(l, func(ctx context.Context, org int, id int64) ([]int, error) {
		return mesroles.OrderAreas(ctx, h.Store.DB, org, id)
	})
}

// StopRole lets through who has a role on the stop of the path.
func (h *MESHandler) StopRole(l mesroles.Level) gin.HandlerFunc {
	return h.role(l, func(ctx context.Context, org int, id int64) ([]int, error) {
		return mesroles.StopAreas(ctx, h.Store.DB, org, id)
	})
}

// OrgRole lets through who has a role over the whole organization.
func (h *MESHandler) OrgRole(l mesroles.Level) gin.HandlerFunc { return h.role(l, nil) }

func (h *MESHandler) role(l mesroles.Level, of areasOf) gin.HandlerFunc {
	return func(c *gin.Context) {
		org, ok := mesOrg(c)
		if !ok {
			c.Abort()
			return
		}
		var areas []int
		var err error
		if of != nil {
			id, ok := idParam(c, "id")
			if !ok {
				c.Abort()
				return
			}
			areas, err = of(c.Request.Context(), org, id)
		}
		if !h.may(c, org, l, areas, err) {
			c.Abort()
			return
		}
		c.Next()
	}
}

// actionLevel is the role an action of an order, or of an operation, needs.
func actionLevel(action string, operation bool) mesroles.Level {
	switch {
	case action == mes.ActionClose, action == mes.ActionReopen && operation:
		return mesroles.Manage
	case action == mes.ActionCancel, action == mes.ActionReopen:
		return mesroles.Plan
	}
	return mesroles.Operate
}

// mayAct checks the role of an action on an order.
func (h *MESHandler) mayAct(c *gin.Context, org int, order int64, action string, operation bool) bool {
	areas, err := mesroles.OrderAreas(c.Request.Context(), h.Store.DB, org, order)
	return h.may(c, org, actionLevel(action, operation), areas, err)
}

// mayPlanOn checks that the caller plans on a machine (0: on none, which is
// the whole organization's planners').
func (h *MESHandler) mayPlanOn(c *gin.Context, org, asset int) bool {
	areas, err := mesroles.MachineAreas(c.Request.Context(), h.Store.DB, org, asset)
	return h.may(c, org, mesroles.Plan, areas, err)
}

// Access GET /api/production-orders/access — what the caller may do.
func (h *MESHandler) Access(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	a, err := mesroles.AccessOf(c.Request.Context(), h.Store.DB, org, userIDOf(c), isOrgAdmin(c))
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, a)
}

// ListRoles GET /api/production-orders/roles.
func (h *MESHandler) ListRoles(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	all, err := mesroles.List(c.Request.Context(), h.Store.DB, org, "")
	if err != nil {
		mesError(c, err)
		return
	}
	out := []mesroles.Assignment{}
	for i := range all {
		if mesroles.Production(all[i].Role) {
			out = append(out, all[i])
		}
	}
	c.JSON(http.StatusOK, out)
}

// AddRole POST /api/production-orders/roles {"user_id", "role", "area_id"}
// (no area: the whole organization).
func (h *MESHandler) AddRole(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var in struct {
		UserID int    `json:"user_id"`
		Role   string `json:"role"`
		AreaID *int   `json:"area_id"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || !mesroles.Production(in.Role) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: user_id, role (production_manager, planner or production_viewer), area_id"})
		return
	}
	id, err := mesroles.Add(c.Request.Context(), h.Store.DB, org, in.UserID, in.Role, in.AreaID)
	if errors.Is(err, mesroles.ErrInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.role.add", map[string]interface{}{"org_id": org, "user_id": in.UserID, "role": in.Role, "area_id": in.AreaID})
	c.JSON(http.StatusCreated, gin.H{"id": id})
}

// DeleteRole DELETE /api/production-orders/roles/:id.
func (h *MESHandler) DeleteRole(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	// Only a role of this module: the quality managers and the labor
	// supervisors have their own page.
	all, err := mesroles.List(c.Request.Context(), h.Store.DB, org, "")
	if err != nil {
		mesError(c, err)
		return
	}
	found := false
	for i := range all {
		found = found || (int64(all[i].ID) == id && mesroles.Production(all[i].Role))
	}
	if found {
		found, err = mesroles.Remove(c.Request.Context(), h.Store.DB, org, int(id))
	}
	if err != nil {
		mesError(c, err)
		return
	}
	if !found {
		mesError(c, mes.ErrNotFound)
		return
	}
	mesAudit(c, h, "mes.role.remove", map[string]interface{}{"org_id": org, "id": id})
	c.Status(http.StatusNoContent)
}

// ── Scrap reasons ────────────────────────────────────────────────────────

// The scrap reasons are the quality module's defect catalog, kept from here
// too by the production managers: a plant without that module has them.

func (h *MESHandler) reasons() *qms.Store { return &qms.Store{DB: h.Store.DB} }

func reasonError(c *gin.Context, err error) {
	switch {
	case qms.IsValidation(err):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, qms.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	default:
		mesError(c, err)
	}
}

// ListScrapReasons GET /api/production-orders/scrap-reasons?all=1.
func (h *MESHandler) ListScrapReasons(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.reasons().ListDefects(c.Request.Context(), org, c.Query("all") == "1")
	if err != nil {
		reasonError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveScrapReason POST /api/production-orders/scrap-reasons, PUT …/:id
// {"code", "name", "category", "active"}.
func (h *MESHandler) SaveScrapReason(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var id int64
	if c.Param("id") != "" {
		if id, ok = idParam(c, "id"); !ok {
			return
		}
	}
	d := qms.Defect{Category: "method", Severity: "major", Active: true}
	if err := c.ShouldBindJSON(&d); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	out, err := h.reasons().SaveDefect(c.Request.Context(), org, int(id), &d)
	if err != nil {
		reasonError(c, err)
		return
	}
	mesAudit(c, h, "mes.scrap_reason.save", map[string]interface{}{"org_id": org, "defect_id": out.ID, "code": out.Code})
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, out)
}

// DeleteScrapReason DELETE /api/production-orders/scrap-reasons/:id: one in
// use is only taken out of use.
func (h *MESHandler) DeleteScrapReason(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	kept, err := h.reasons().DeleteDefect(c.Request.Context(), org, int(id))
	if err != nil {
		reasonError(c, err)
		return
	}
	mesAudit(c, h, "mes.scrap_reason.delete", map[string]interface{}{"org_id": org, "defect_id": id, "deactivated": kept})
	c.JSON(http.StatusOK, gin.H{"deactivated": kept})
}

// SeedScrapReasons POST /api/production-orders/scrap-reasons/seed.
func (h *MESHandler) SeedScrapReasons(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	n, err := h.reasons().SeedDefects(c.Request.Context(), org)
	if err != nil {
		reasonError(c, err)
		return
	}
	mesAudit(c, h, "mes.scrap_reason.seed", map[string]interface{}{"org_id": org, "created": n})
	c.JSON(http.StatusCreated, gin.H{"created": n})
}

// ── Production report ────────────────────────────────────────────────────

// ProductionReport GET /api/production-orders/report?group_by=&asset_id=&order_id=&from=&to=
// — the pieces made, by shift, hour, day, order, item, machine, operator or
// scrap reason; the last 7 days without a period.
func (h *MESHandler) ProductionReport(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	from, to, ok := periodQuery(c, 7*24*time.Hour)
	if !ok {
		return
	}
	q := mes.ProductionQuery{GroupBy: strings.ToLower(c.Query("group_by")), From: from, To: to, OrderID: int64(intQuery(c, "order_id")),
		Plant: plantscope.From(c)}
	if a := intQuery(c, "asset_id"); a > 0 {
		q.AssetIDs = []int{a}
	}
	rep, err := h.Store.Production(c.Request.Context(), org, &q)
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, rep)
}

// ── Stops corrected ──────────────────────────────────────────────────────

// EditDowntime PUT /api/downtime/events/:id {"start_at", "end_at", "reason"}.
func (h *MESHandler) EditDowntime(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in mes.DowntimeEdit
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: start_at and/or end_at (RFC 3339), reason"})
		return
	}
	e, err := h.Store.EditDowntime(c.Request.Context(), org, id, &in, mesUser(c))
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.downtime.correct", map[string]interface{}{"org_id": org, "event_id": id, "reason": in.Reason})
	e.Custom = h.cfVisible(c, org, customfields.DowntimeEvent, e.Custom)
	c.JSON(http.StatusOK, e)
}

// SplitDowntime POST /api/downtime/events/:id/split {"at", "reason"}: the two
// stops it became.
func (h *MESHandler) SplitDowntime(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in struct {
		At     time.Time `json:"at"`
		Reason string    `json:"reason"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: at (RFC 3339), reason"})
		return
	}
	a, b, err := h.Store.SplitDowntime(c.Request.Context(), org, id, in.At, in.Reason, mesUser(c))
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.downtime.split", map[string]interface{}{"org_id": org, "event_id": id, "second_id": b.ID})
	list := []*mes.DowntimeEvent{a, b}
	for _, e := range list {
		e.Custom = h.cfVisible(c, org, customfields.DowntimeEvent, e.Custom)
	}
	c.JSON(http.StatusOK, list)
}

// VoidDowntime POST /api/downtime/events/:id/void {"reason"}.
func (h *MESHandler) VoidDowntime(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: reason"})
		return
	}
	if err := h.Store.VoidDowntime(c.Request.Context(), org, id, in.Reason, mesUser(c)); err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.downtime.void", map[string]interface{}{"org_id": org, "event_id": id, "reason": in.Reason})
	c.Status(http.StatusNoContent)
}

// DowntimeChanges GET /api/downtime/changes?event_id=&asset_id=&from=&to=&limit=.
func (h *MESHandler) DowntimeChanges(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var from, to time.Time
	if c.Query("from") != "" || c.Query("to") != "" {
		if from, to, ok = periodQuery(c, 7*24*time.Hour); !ok {
			return
		}
	}
	list, err := h.Store.DowntimeChanges(c.Request.Context(), org, &mes.ChangeFilter{EventID: int64(intQuery(c, "event_id")),
		AssetID: intQuery(c, "asset_id"), From: from, To: to, Limit: intQuery(c, "limit"), Plant: plantscope.From(c)})
	if err != nil {
		mesError(c, err)
		return
	}
	for i := range list {
		for _, e := range []*mes.DowntimeEvent{list[i].Before, list[i].After} {
			if e != nil {
				e.Custom = h.cfVisible(c, org, customfields.DowntimeEvent, e.Custom)
			}
		}
	}
	c.JSON(http.StatusOK, list)
}

// MicroStops GET /api/downtime/micro-stops?asset_id=&from=&to=.
func (h *MESHandler) MicroStops(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	from, to, ok := periodQuery(c, 7*24*time.Hour)
	if !ok {
		return
	}
	list, err := h.Store.ListMicroStops(c.Request.Context(), org, intQuery(c, "asset_id"), from, to, plantscope.From(c))
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}
