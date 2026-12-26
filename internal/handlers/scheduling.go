// Package handlers — production scheduling (docs/modules/SCHEDULING.md): plans and
// their Gantt, moves, publishing, the machines' calendars, the setup
// matrix, blocks and the orders' scheduling terms. The logic is in
// internal/scheduling; every call is scoped to the caller's organization.
package handlers

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/memo"
	"github.com/ralph/industrial-edge-middleware/internal/mesroles"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/scheduling"
)

// SchedulingHandler serves /api/scheduling.
type SchedulingHandler struct {
	Store *scheduling.Store
	CF    *customfields.Service
	// Now is the clock (tests set it).
	Now func() time.Time
	// status keeps each organization's check of the published plan a few
	// seconds (StatusTTL; 0: none): it builds the whole scheduling problem
	// from the floor, and the Gantt page of every planner polls it.
	status    memo.Cache[int, *scheduling.Health]
	StatusTTL time.Duration
}

// NewSchedulingHandler makes the handler. OPENEDGE_SCHED_STATUS_TTL (a
// duration, 10s by default, 0 for none) is how long a check of the
// published plan is answered again.
func NewSchedulingHandler(st *scheduling.Store) *SchedulingHandler {
	ttl := 10 * time.Second
	if d, err := time.ParseDuration(os.Getenv("OPENEDGE_SCHED_STATUS_TTL")); err == nil && d >= 0 {
		ttl = d
	}
	h := &SchedulingHandler{Store: st, CF: customfields.For(st.DB), Now: time.Now, StatusTTL: ttl}
	// A check older than that is still answered, for four times as long,
	// while a new one is computed: the page never waits for it.
	h.status.TTL, h.status.Stale = ttl, 4*ttl
	return h
}

func isAdminRole(c *gin.Context) bool {
	claims, _ := c.Get(middleware.UserKey)
	if m, ok := claims.(jwt.MapClaims); ok {
		r, _ := m["role"].(string)
		return r == "admin"
	}
	return false
}

// canPlan: administrators, and the users the organization named planners.
func (h *SchedulingHandler) canPlan(c *gin.Context, org int) bool {
	if isAdminRole(c) {
		return true
	}
	uid, _ := middleware.GetUserID(c)
	if h.Store.IsPlanner(c.Request.Context(), org, uid) {
		return true
	}
	// A plan is of the whole plant: a role over one area is not enough.
	a, err := mesroles.AccessOf(c.Request.Context(), h.Store.DB, org, uid, false)
	return err == nil && a.May(mesroles.Plan, nil)
}

// RequirePlanner lets through administrators and the organization's planners.
func (h *SchedulingHandler) RequirePlanner() gin.HandlerFunc {
	return func(c *gin.Context) {
		org, ok := middleware.GetOrganizationID(c)
		if !ok || org <= 0 {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "select an organization first"})
			return
		}
		if !h.canPlan(c, org) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "planning is for administrators and the organization's planners", "code": "not_planner"})
			return
		}
		c.Next()
	}
}

func schedError(c *gin.Context, err error) {
	var ve *scheduling.ValidationError
	var ce *scheduling.ConflictError
	switch {
	case errors.Is(err, scheduling.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	case errors.As(err, &ve):
		c.JSON(http.StatusBadRequest, gin.H{"error": ve.Msg})
	case errors.As(err, &ce):
		body := gin.H{"error": ce.Msg, "code": "conflict"}
		if len(ce.Conflicts) > 0 {
			body["conflicts"] = ce.Conflicts
		}
		c.JSON(http.StatusConflict, body)
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}

func (h *SchedulingHandler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *SchedulingHandler) audit(c *gin.Context, action string, details map[string]interface{}) {
	audit.Log(c, h.Store.DB, audit.Entry{Action: action, Success: true, Details: details})
}

func planID(c *gin.Context) (int64, bool) { return idParam(c, "id") }

// Me answers GET /me: whether the caller may plan.
func (h *SchedulingHandler) Me(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"can_plan": h.canPlan(c, org), "admin": isAdminRole(c)})
}

// GetSettings answers GET /settings.
func (h *SchedulingHandler) GetSettings(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	set, err := h.Store.Settings(c.Request.Context(), org)
	if err != nil {
		schedError(c, err)
		return
	}
	c.JSON(http.StatusOK, set)
}

// SaveSettings answers PUT /settings (administrators).
func (h *SchedulingHandler) SaveSettings(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	cur, err := h.Store.Settings(c.Request.Context(), org)
	if err != nil {
		schedError(c, err)
		return
	}
	if err = c.ShouldBindJSON(&cur); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	set, err := h.Store.SaveSettings(c.Request.Context(), org, &cur)
	if err != nil {
		schedError(c, err)
		return
	}
	h.audit(c, "scheduling.settings.update", map[string]interface{}{"org_id": org})
	c.JSON(http.StatusOK, set)
}

// ListMachines answers GET /resources.
func (h *SchedulingHandler) ListMachines(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Store.Machines(c.Request.Context(), org)
	if err != nil {
		schedError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveMachine answers PUT /resources/:id.
func (h *SchedulingHandler) SaveMachine(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in scheduling.ResourceInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	if err := h.Store.SaveResource(c.Request.Context(), org, int(id), in); err != nil {
		schedError(c, err)
		return
	}
	h.audit(c, "scheduling.resource.update", map[string]interface{}{"asset_id": id, "calendar": in.Calendar, "work_center": in.WorkCenter})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// GetMatrix answers GET /setup-matrix.
func (h *SchedulingHandler) GetMatrix(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Store.Matrix(c.Request.Context(), org)
	if err != nil {
		schedError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveMatrix answers PUT /setup-matrix (the whole matrix).
func (h *SchedulingHandler) SaveMatrix(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var list []scheduling.MatrixEntry
	if err := c.ShouldBindJSON(&list); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	if err := h.Store.ReplaceMatrix(c.Request.Context(), org, list); err != nil {
		schedError(c, err)
		return
	}
	h.audit(c, "scheduling.matrix.update", map[string]interface{}{"entries": len(list)})
	h.GetMatrix(c)
}

// ListBlocks answers GET /blocks.
func (h *SchedulingHandler) ListBlocks(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Store.Blocks(c.Request.Context(), org, h.now().Add(-7*24*time.Hour))
	if err != nil {
		schedError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// AddBlock answers POST /blocks.
func (h *SchedulingHandler) AddBlock(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var in scheduling.Block
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	b, err := h.Store.AddBlock(c.Request.Context(), org, &in, mesUser(c))
	if err != nil {
		schedError(c, err)
		return
	}
	h.audit(c, "scheduling.block.create", map[string]interface{}{"id": b.ID, "asset_id": b.AssetID, "start_at": b.StartAt, "end_at": b.EndAt})
	c.JSON(http.StatusCreated, b)
}

// DeleteBlock answers DELETE /blocks/:id.
func (h *SchedulingHandler) DeleteBlock(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteBlock(c.Request.Context(), org, int(id)); err != nil {
		schedError(c, err)
		return
	}
	h.audit(c, "scheduling.block.delete", map[string]interface{}{"id": id})
	c.Status(http.StatusNoContent)
}

// SetOrderTerms answers PUT /orders/:id.
func (h *SchedulingHandler) SetOrderTerms(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in scheduling.OrderTerms
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	if err := h.Store.SetOrderTerms(c.Request.Context(), org, id, in); err != nil {
		schedError(c, err)
		return
	}
	h.audit(c, "scheduling.order.terms", map[string]interface{}{"order_id": id, "priority": in.Priority, "due_at": in.DueAt, "release_at": in.ReleaseAt})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// SetOperationTerms answers PUT /operations/:id.
func (h *SchedulingHandler) SetOperationTerms(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in scheduling.OperationTerms
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	if err := h.Store.SetOperationTerms(c.Request.Context(), org, id, in); err != nil {
		schedError(c, err)
		return
	}
	h.audit(c, "scheduling.operation.terms", map[string]interface{}{"operation_id": id})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// GetMaterials answers GET /orders/:id/materials.
func (h *SchedulingHandler) GetMaterials(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	list, err := h.Store.Materials(c.Request.Context(), org, id)
	if err != nil {
		schedError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SetMaterials answers PUT /orders/:id/materials.
func (h *SchedulingHandler) SetMaterials(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var list []scheduling.Material
	if err := c.ShouldBindJSON(&list); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	if err := h.Store.SetMaterials(c.Request.Context(), org, id, list); err != nil {
		schedError(c, err)
		return
	}
	h.audit(c, "scheduling.order.materials", map[string]interface{}{"order_id": id, "materials": len(list)})
	h.GetMaterials(c)
}

// ListPlans answers GET /plans.
func (h *SchedulingHandler) ListPlans(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Store.ListPlans(c.Request.Context(), org)
	if err != nil {
		schedError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// redact keeps, of the orders' custom values, those the caller sees.
func (h *SchedulingHandler) redact(c *gin.Context, org int, v *scheduling.PlanView) {
	defs, err := h.CF.Definitions(c.Request.Context(), org, customfields.ProductionOrder, false)
	for i := range v.Orders {
		if err != nil {
			v.Orders[i].Custom = map[string]interface{}{}
			continue
		}
		v.Orders[i].Custom = customfields.Visible(defs, cfRole(c), v.Orders[i].Custom)
	}
}

func (h *SchedulingHandler) answerView(c *gin.Context, org int, v *scheduling.PlanView, status int) {
	h.redact(c, org, v)
	c.JSON(status, gin.H{"plan": v.Plan, "now": v.Now, "from": v.From, "to": v.To, "resources": v.Resources, "orders": v.Orders,
		"ops": v.Ops, "conflicts": v.Conflicts, "kpi": v.KPI, "settings": v.Settings, "can_plan": h.canPlan(c, org)})
}

// GetPlan answers GET /plans/:id ("published" for the published one).
func (h *SchedulingHandler) GetPlan(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var id int64
	if c.Param("id") == "published" {
		if id = h.Store.PublishedID(c.Request.Context(), org); id == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "no plan is published", "code": "no_published_plan"})
			return
		}
	} else if id, ok = planID(c); !ok {
		return
	}
	v, err := h.Store.View(c.Request.Context(), org, id, h.now())
	if err != nil {
		schedError(c, err)
		return
	}
	h.answerView(c, org, v, http.StatusOK)
}

// CreatePlan answers POST /plans: run the scheduler into a new draft
// (replan: from the published plan, from now).
func (h *SchedulingHandler) CreatePlan(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var in scheduling.CreateInput
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
			return
		}
	}
	start := time.Now()
	v, err := h.Store.Create(c.Request.Context(), org, &in, mesUser(c), h.now())
	if err != nil {
		schedError(c, err)
		return
	}
	h.audit(c, "scheduling.plan.create", map[string]interface{}{"plan_id": v.Plan.ID, "name": v.Plan.Name, "rule": v.Plan.Rule,
		"direction": v.Plan.Direction, "replan": in.Replan, "ops": v.KPI.Scheduled, "ms": time.Since(start).Milliseconds()})
	h.answerView(c, org, v, http.StatusCreated)
}

// UpdatePlan answers PUT /plans/:id (name, notes).
func (h *SchedulingHandler) UpdatePlan(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := planID(c)
	if !ok {
		return
	}
	var in struct {
		Name  *string `json:"name"`
		Notes *string `json:"notes"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	if err := h.Store.Rename(c.Request.Context(), org, id, in.Name, in.Notes); err != nil {
		schedError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// DeletePlan answers DELETE /plans/:id.
func (h *SchedulingHandler) DeletePlan(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := planID(c)
	if !ok {
		return
	}
	if err := h.Store.Delete(c.Request.Context(), org, id); err != nil {
		schedError(c, err)
		return
	}
	h.audit(c, "scheduling.plan.delete", map[string]interface{}{"plan_id": id})
	c.Status(http.StatusNoContent)
}

// RunPlan answers POST /plans/:id/run: schedule a draft again, keeping its
// pinned operations (rule and direction may change).
func (h *SchedulingHandler) RunPlan(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := planID(c)
	if !ok {
		return
	}
	var in struct {
		Rule      scheduling.Rule      `json:"rule"`
		Direction scheduling.Direction `json:"direction"`
	}
	_ = c.ShouldBindJSON(&in)
	v, err := h.Store.Rerun(c.Request.Context(), org, id, in.Rule, in.Direction, h.now())
	if err != nil {
		schedError(c, err)
		return
	}
	h.audit(c, "scheduling.plan.run", map[string]interface{}{"plan_id": id, "rule": v.Plan.Rule, "direction": v.Plan.Direction})
	h.answerView(c, org, v, http.StatusOK)
}

// MoveOp answers POST /plans/:id/moves {key, resource, start, dry_run}.
func (h *SchedulingHandler) MoveOp(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := planID(c)
	if !ok {
		return
	}
	var in scheduling.MoveInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	if strings.TrimSpace(in.Key) == "" || in.Resource <= 0 || in.Start.IsZero() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "key, resource and start are required"})
		return
	}
	res, err := h.Store.MoveOp(c.Request.Context(), org, id, in, h.now())
	if err != nil {
		var ce *scheduling.ConflictError
		if errors.As(err, &ce) && ce.Conflicts != nil {
			c.JSON(http.StatusConflict, gin.H{"error": ce.Msg, "code": "conflict", "conflicts": ce.Conflicts, "result": res})
			return
		}
		schedError(c, err)
		return
	}
	if !in.DryRun {
		h.audit(c, "scheduling.plan.move", map[string]interface{}{"plan_id": id, "key": in.Key, "asset_id": in.Resource, "start": in.Start})
	}
	c.JSON(http.StatusOK, res)
}

// PinOp answers POST /plans/:id/pins {key, pinned}.
func (h *SchedulingHandler) PinOp(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := planID(c)
	if !ok {
		return
	}
	var in struct {
		Key    string `json:"key"`
		Pinned bool   `json:"pinned"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Key == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "key is required"})
		return
	}
	if err := h.Store.Pin(c.Request.Context(), org, id, in.Key, in.Pinned, h.now()); err != nil {
		schedError(c, err)
		return
	}
	h.audit(c, "scheduling.plan.pin", map[string]interface{}{"plan_id": id, "key": in.Key, "pinned": in.Pinned})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// Publish answers POST /plans/:id/publish.
func (h *SchedulingHandler) Publish(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := planID(c)
	if !ok {
		return
	}
	row, err := h.Store.Publish(c.Request.Context(), org, id, mesUser(c), h.now())
	if err != nil {
		schedError(c, err)
		return
	}
	h.status.Forget(org)
	h.audit(c, "scheduling.plan.publish", map[string]interface{}{"plan_id": id, "name": row.Name, "late_orders": row.KPI.LateOrders})
	c.JSON(http.StatusOK, row)
}

// Compare answers GET /plans/compare?a=&b=.
func (h *SchedulingHandler) Compare(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	a, errA := strconv.ParseInt(c.Query("a"), 10, 64)
	b, errB := strconv.ParseInt(c.Query("b"), 10, 64)
	if errA != nil || errB != nil || a <= 0 || b <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "a and b are plan ids"})
		return
	}
	cmp, err := h.Store.Compare(c.Request.Context(), org, a, b)
	if err != nil {
		schedError(c, err)
		return
	}
	c.JSON(http.StatusOK, cmp)
}

// Status answers GET /status: the published plan against the plant now.
func (h *SchedulingHandler) Status(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	compute := func() (*scheduling.Health, error) {
		// Not the first caller's context: whoever waits for it may stay.
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return h.Store.Status(ctx, org, h.now())
	}
	var st *scheduling.Health
	var err error
	if h.StatusTTL > 0 {
		st, err = h.status.Get(org, compute)
	} else {
		st, err = compute()
	}
	if err != nil {
		schedError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

// Queue answers GET /machines/:id/queue: what the published plan has next
// on a machine (the operator panel).
func (h *SchedulingHandler) Queue(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	list, err := h.Store.Queue(c.Request.Context(), org, int(id), h.now(), intQuery(c, "limit"))
	if err != nil {
		schedError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}
