// Package handlers — maintenance management (docs/modules/CMMS.md): assets, spare
// parts, plans, work orders with their checklist, parts, labor and photos,
// the technician's flow, the KPIs. The logic is in internal/cmms.
package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/cmms"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/fdd"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// CMMSHandler serves /api/cmms.
type CMMSHandler struct {
	Store *cmms.Store
	FDD   *fdd.Store
}

func (h *CMMSHandler) fail(c *gin.Context, err error) {
	if cfError(c, err) {
		return
	}
	storeError(c, err, cmms.ErrNotFound, cmms.IsValidation)
}

// visible keeps, of a record's custom values, those the caller sees.
func (h *CMMSHandler) visible(c *gin.Context, org int, entity string, m map[string]interface{}) map[string]interface{} {
	if len(m) == 0 {
		return map[string]interface{}{}
	}
	defs, err := h.Store.Fields().Definitions(c.Request.Context(), org, entity, false)
	if err != nil {
		return map[string]interface{}{}
	}
	return customfields.Visible(defs, cfRole(c), m)
}

// redactWO keeps the custom values of a work order the caller sees.
func (h *CMMSHandler) redactWO(c *gin.Context, org int, w *cmms.WorkOrder) {
	if w != nil {
		w.Custom = h.visible(c, org, customfields.WorkOrder, w.Custom)
	}
}

func (h *CMMSHandler) audit(c *gin.Context, action string, details map[string]interface{}) {
	audit.Log(c, h.Store.DB, audit.Entry{Action: action, Success: true, Details: details})
}

func woParam(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return 0, false
	}
	return id, true
}

// GetSettings GET /api/cmms/settings.
func (h *CMMSHandler) GetSettings(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	s, err := h.Store.GetSettings(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, s)
}

// PutSettings PUT /api/cmms/settings.
func (h *CMMSHandler) PutSettings(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	s := cmms.DefaultSettings()
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.Store.PutSettings(c.Request.Context(), org, s); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "cmms.settings", map[string]interface{}{"org_id": org})
	c.JSON(http.StatusOK, s)
}

// ── assets ──────────────────────────────────────────────────────────────

// ListAssets GET /api/cmms/assets?q=.
func (h *CMMSHandler) ListAssets(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.FindAssets(c.Request.Context(), org, &cmms.AssetFilter{Query: c.Query("q"), Custom: cfQuery(c, ""), Role: cfRole(c)})
	if err != nil {
		h.fail(c, err)
		return
	}
	for i := range list {
		list[i].Custom = h.visible(c, org, customfields.CMMSAsset, list[i].Custom)
	}
	c.JSON(http.StatusOK, list)
}

// GetAsset GET /api/cmms/assets/:id: the asset, its work orders and plans.
func (h *CMMSHandler) GetAsset(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	a, err := h.Store.GetAsset(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	wos, err := h.Store.ListWorkOrders(ctx, org, &cmms.WOFilter{AssetID: id, Limit: 100})
	if err != nil {
		h.fail(c, err)
		return
	}
	plans, err := h.Store.ListPlans(ctx, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	mine := []cmms.Plan{}
	for i := range plans {
		if plans[i].AssetID == id {
			mine = append(mine, plans[i])
		}
	}
	a.Custom = h.visible(c, org, customfields.CMMSAsset, a.Custom)
	for i := range wos {
		h.redactWO(c, org, &wos[i])
	}
	c.JSON(http.StatusOK, gin.H{"asset": a, "work_orders": wos, "plans": mine})
}

// SaveAsset POST /api/cmms/assets, PUT /api/cmms/assets/:id — its custom
// values with it ("custom").
func (h *CMMSHandler) SaveAsset(c *gin.Context) {
	in := &cmms.Asset{Actor: cfActor(c)}
	save := func(ctx context.Context, org, id int, a *cmms.Asset) (*cmms.Asset, error) {
		a.Actor = cfActor(c)
		out, err := h.Store.SaveAsset(ctx, org, id, a)
		if err == nil {
			out.Custom = h.visible(c, org, customfields.CMMSAsset, out.Custom)
		}
		return out, err
	}
	saveOne(c, h.Store.DB, in, save, h.fail, "cmms.asset.save",
		func(org int, a *cmms.Asset) map[string]interface{} {
			return map[string]interface{}{"org_id": org, "asset_id": a.ID, "code": a.Code}
		})
}

// DeleteAsset DELETE /api/cmms/assets/:id.
func (h *CMMSHandler) DeleteAsset(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteAsset(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "cmms.asset.delete", map[string]interface{}{"org_id": org, "asset_id": id})
	c.Status(http.StatusNoContent)
}

// ── parts ───────────────────────────────────────────────────────────────

// ListParts GET /api/cmms/parts?low=1.
func (h *CMMSHandler) ListParts(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.ListParts(c.Request.Context(), org, c.Query("low") == "1" || c.Query("low") == "true")
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SavePart POST /api/cmms/parts, PUT /api/cmms/parts/:id.
func (h *CMMSHandler) SavePart(c *gin.Context) {
	saveOne(c, h.Store.DB, &cmms.Part{}, h.Store.SavePart, h.fail, "cmms.part.save",
		func(org int, p *cmms.Part) map[string]interface{} {
			return map[string]interface{}{"org_id": org, "part_id": p.ID, "code": p.Code, "stock": p.Stock}
		})
}

// DeletePart DELETE /api/cmms/parts/:id.
func (h *CMMSHandler) DeletePart(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeletePart(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "cmms.part.delete", map[string]interface{}{"org_id": org, "part_id": id})
	c.Status(http.StatusNoContent)
}

// AdjustStock POST /api/cmms/parts/:id/stock {delta}: a delivery or an
// inventory correction.
func (h *CMMSHandler) AdjustStock(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		Delta float64 `json:"delta"`
		Note  string  `json:"note"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	p, err := h.Store.AdjustStock(c.Request.Context(), org, id, body.Delta)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "cmms.part.stock", map[string]interface{}{"org_id": org, "part_id": id, "delta": body.Delta, "stock": p.Stock, "note": body.Note})
	c.JSON(http.StatusOK, p)
}

// ── plans ───────────────────────────────────────────────────────────────

// ListPlans GET /api/cmms/plans.
func (h *CMMSHandler) ListPlans(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.ListPlans(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SavePlan POST /api/cmms/plans, PUT /api/cmms/plans/:id.
func (h *CMMSHandler) SavePlan(c *gin.Context) {
	saveOne(c, h.Store.DB, &cmms.Plan{Enabled: true}, h.Store.SavePlan, h.fail, "cmms.plan.save",
		func(org int, p *cmms.Plan) map[string]interface{} {
			return map[string]interface{}{"org_id": org, "plan_id": p.ID, "kind": p.Kind}
		})
}

// DeletePlan DELETE /api/cmms/plans/:id.
func (h *CMMSHandler) DeletePlan(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeletePlan(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "cmms.plan.delete", map[string]interface{}{"org_id": org, "plan_id": id})
	c.Status(http.StatusNoContent)
}

// ── work orders ─────────────────────────────────────────────────────────

// ListWorkOrders GET /api/cmms/work-orders?status=&assignee=&mine=1&asset_id=&source=&q=.
func (h *CMMSHandler) ListWorkOrders(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	f := cmms.WOFilter{Assignee: c.Query("assignee"), Source: c.Query("source"), Query: c.Query("q"), Limit: intQuery(c, "limit"),
		Custom: cfQuery(c, ""), Role: cfRole(c)}
	f.AssetID, _ = strconv.Atoi(c.Query("asset_id"))
	if s := strings.TrimSpace(c.Query("status")); s != "" {
		f.Status = strings.Split(s, ",")
	}
	if c.Query("mine") == "1" || c.Query("mine") == "true" {
		f.Assignee = username(c)
	}
	list, err := h.Store.ListWorkOrders(c.Request.Context(), org, &f)
	if err != nil {
		h.fail(c, err)
		return
	}
	for i := range list {
		h.redactWO(c, org, &list[i])
	}
	c.JSON(http.StatusOK, list)
}

// GetWorkOrder GET /api/cmms/work-orders/:id.
func (h *CMMSHandler) GetWorkOrder(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := woParam(c)
	if !ok {
		return
	}
	w, err := h.Store.GetWorkOrder(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.redactWO(c, org, w)
	c.JSON(http.StatusOK, w)
}

// CreateWorkOrder POST /api/cmms/work-orders: by hand, or from an alarm
// (source "alarm", source_ref the alarm) or an FDD fault (source "fdd",
// source_ref the fault), filled from it.
func (h *CMMSHandler) CreateWorkOrder(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var in cmms.WOInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	in.Actor = cfActor(c)
	ctx := c.Request.Context()
	var w *cmms.WorkOrder
	var err error
	switch in.Source {
	case cmms.SourceFDD:
		if in.SourceRef == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "source_ref is the fault"})
			return
		}
		if !middleware.IsGlobalAdmin(c) && !modules.Enabled(ctx, h.Store.DB, org, modules.FDD) {
			moduleOff(c, modules.FDD)
			return
		}
		w, err = WorkOrderFromFault(ctx, h.FDD, h.Store, org, *in.SourceRef, in.Assignee, in.DueAt, username(c))
		if errors.Is(err, fdd.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "fault not found"})
			return
		}
	case cmms.SourceAlarm:
		if in.SourceRef == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "source_ref is the alarm"})
			return
		}
		w, err = h.fromAlarm(c, org, &in)
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "alarm not found"})
			return
		}
	case cmms.SourceSchedule, cmms.SourceCondition:
		c.JSON(http.StatusBadRequest, gin.H{"error": "plans make their own work orders"})
		return
	default:
		w, err = h.Store.CreateWorkOrder(ctx, org, &in, username(c))
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "cmms.work_order.create", map[string]interface{}{"org_id": org, "work_order_id": w.ID, "number": w.Number,
		"source": w.Source, "source_ref": w.SourceRef})
	h.redactWO(c, org, w)
	c.JSON(http.StatusCreated, w)
}

// fromAlarm fills a work order from an alarm of the organization: its
// message, its machine's asset, a priority from its severity.
func (h *CMMSHandler) fromAlarm(c *gin.Context, org int, in *cmms.WOInput) (*cmms.WorkOrder, error) {
	ctx := c.Request.Context()
	var tag int
	var alias, msg, severity, typ string
	var at time.Time
	if err := h.Store.DB.QueryRowContext(ctx, `SELECT ae.tag_id, t.alias, COALESCE(ae.message, ''), ae.severity, ae.alarm_type, ae.trigger_time
		FROM alarm_events ae JOIN tags t ON t.id = ae.tag_id JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id WHERE ae.id = $1 AND s.org_id = $2 ORDER BY ae.trigger_time DESC LIMIT 1`,
		*in.SourceRef, org).Scan(&tag, &alias, &msg, &severity, &typ, &at); err != nil {
		return nil, err
	}
	var machine sql.NullInt64
	_ = h.Store.DB.QueryRowContext(ctx, `SELECT asset_id FROM asset_tags WHERE tag_id = $1 ORDER BY asset_id LIMIT 1`, tag).Scan(&machine)
	if in.AssetID == nil && machine.Valid {
		m := int(machine.Int64)
		in.AssetID = h.Store.AssetFor(ctx, org, nil, &m, nil)
	}
	if in.Title == "" {
		in.Title = truncateRunes(fmt.Sprintf("Allarme %s: %s", alias, msg), 200)
	}
	if in.Description == "" {
		in.Description = fmt.Sprintf("Allarme %d (%s, %s) su %s alle %s.\n%s", *in.SourceRef, typ, severity, alias, at.Format(time.RFC3339), msg)
	}
	if in.Priority == "" {
		in.Priority = cmms.PriorityFromSeverity(severity)
	}
	return h.Store.CreateWorkOrder(ctx, org, in, username(c))
}

// UpdateWorkOrder PUT /api/cmms/work-orders/:id.
func (h *CMMSHandler) UpdateWorkOrder(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := woParam(c)
	if !ok {
		return
	}
	var in cmms.WOInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	in.Actor = cfActor(c)
	w, err := h.Store.UpdateWorkOrder(c.Request.Context(), org, id, &in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "cmms.work_order.update", map[string]interface{}{"org_id": org, "work_order_id": id})
	h.redactWO(c, org, w)
	c.JSON(http.StatusOK, w)
}

// DeleteWorkOrder DELETE /api/cmms/work-orders/:id.
func (h *CMMSHandler) DeleteWorkOrder(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := woParam(c)
	if !ok {
		return
	}
	if err := h.Store.DeleteWorkOrder(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "cmms.work_order.delete", map[string]interface{}{"org_id": org, "work_order_id": id})
	c.Status(http.StatusNoContent)
}

// Act POST /api/cmms/work-orders/:id/actions {action, assignee?, notes?}:
// assign, start, hold, resume, complete, close, reopen, cancel.
func (h *CMMSHandler) Act(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := woParam(c)
	if !ok {
		return
	}
	var in cmms.ActionInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// Closing a work order accepts the work done: the organization may want
	// it signed (Compliance pack, workorder.close), by someone other than
	// whoever completed it under the two-person rule.
	var sigID interface{}
	if in.Action == cmms.ActClose {
		rid := strconv.FormatInt(id, 10)
		if content, author, rerr := esign.Record(c.Request.Context(), h.Store.DB, org, cmmsRecordType, rid); rerr == nil {
			sig, ok := signatureGate(c, org, &esign.Target{Action: esign.ActionWorkOrderClose, RecordType: cmmsRecordType,
				RecordID: rid, Content: content, AuthorID: author})
			if !ok {
				return
			}
			if sig != nil {
				sigID = sig.ID
			}
		}
	}
	w, err := h.Store.Act(c.Request.Context(), org, id, in, username(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "cmms.work_order."+in.Action, map[string]interface{}{"org_id": org, "work_order_id": id, "status": w.Status, "signature_id": sigID})
	h.redactWO(c, org, w)
	c.JSON(http.StatusOK, w)
}

// AddCheckItem POST /api/cmms/work-orders/:id/checklist {text}.
func (h *CMMSHandler) AddCheckItem(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := woParam(c)
	if !ok {
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	w, err := h.Store.AddCheckItem(c.Request.Context(), org, id, body.Text)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.redactWO(c, org, w)
	c.JSON(http.StatusOK, w)
}

// CheckItem PUT /api/cmms/work-orders/:id/checklist/:item {done, note}.
func (h *CMMSHandler) CheckItem(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := woParam(c)
	if !ok {
		return
	}
	item, err := strconv.ParseInt(c.Param("item"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid item"})
		return
	}
	var body struct {
		Done bool   `json:"done"`
		Note string `json:"note"`
	}
	if err = c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	w, err := h.Store.CheckItem(c.Request.Context(), org, id, item, body.Done, body.Note, username(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.redactWO(c, org, w)
	c.JSON(http.StatusOK, w)
}

// UsePart POST /api/cmms/work-orders/:id/parts {part_id, qty, force}.
func (h *CMMSHandler) UsePart(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := woParam(c)
	if !ok {
		return
	}
	var body struct {
		PartID int     `json:"part_id"`
		Qty    float64 `json:"qty"`
		Force  bool    `json:"force"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	w, err := h.Store.UsePart(c.Request.Context(), org, id, body.PartID, body.Qty, body.Force, username(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "cmms.work_order.part", map[string]interface{}{"org_id": org, "work_order_id": id, "part_id": body.PartID, "qty": body.Qty})
	h.redactWO(c, org, w)
	c.JSON(http.StatusOK, w)
}

// ReturnPart DELETE /api/cmms/work-orders/:id/parts/:line.
func (h *CMMSHandler) ReturnPart(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := woParam(c)
	if !ok {
		return
	}
	line, err := strconv.ParseInt(c.Param("line"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid line"})
		return
	}
	w, err := h.Store.ReturnPart(c.Request.Context(), org, id, line)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.redactWO(c, org, w)
	c.JSON(http.StatusOK, w)
}

// AddLabor POST /api/cmms/work-orders/:id/labor {hours, who?, rate?, note?}.
func (h *CMMSHandler) AddLabor(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := woParam(c)
	if !ok {
		return
	}
	var body struct {
		Who   string   `json:"who"`
		Hours float64  `json:"hours"`
		Rate  *float64 `json:"rate"`
		Note  string   `json:"note"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if body.Who == "" {
		body.Who = username(c)
	}
	w, err := h.Store.AddLabor(c.Request.Context(), org, id, body.Who, body.Hours, body.Rate, body.Note)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.redactWO(c, org, w)
	c.JSON(http.StatusOK, w)
}

// AddPhoto POST /api/cmms/work-orders/:id/photos (multipart, field
// "photo"): stored on the server, within the organization's size limit.
func (h *CMMSHandler) AddPhoto(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := woParam(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	s, err := h.Store.GetSettings(ctx, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	limit := int64(s.PhotoMaxKB) * 1024
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit+64*1024)
	fh, err := c.FormFile("photo")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("send the photo as the multipart field \"photo\" (at most %d KB)", s.PhotoMaxKB)})
		return
	}
	if fh.Size > limit {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": fmt.Sprintf("a photo is at most %d KB", s.PhotoMaxKB)})
		return
	}
	f, err := fh.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unreadable upload"})
		return
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unreadable upload"})
		return
	}
	ct := http.DetectContentType(data)
	if strings.HasSuffix(strings.ToLower(fh.Filename), ".heic") {
		ct = "image/heic"
	}
	p, err := h.Store.AddPhoto(ctx, org, id, fh.Filename, ct, data, username(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "cmms.work_order.photo", map[string]interface{}{"org_id": org, "work_order_id": id, "photo_id": p.ID, "size": p.Size})
	c.JSON(http.StatusCreated, p)
}

// GetPhoto GET /api/cmms/work-orders/:id/photos/:photo.
func (h *CMMSHandler) GetPhoto(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := woParam(c)
	if !ok {
		return
	}
	pid, err := strconv.ParseInt(c.Param("photo"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid photo"})
		return
	}
	ct, data, err := h.Store.Photo(c.Request.Context(), org, id, pid)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.Header("Cache-Control", "private, max-age=3600")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, ct, data)
}

// DeletePhoto DELETE /api/cmms/work-orders/:id/photos/:photo.
func (h *CMMSHandler) DeletePhoto(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := woParam(c)
	if !ok {
		return
	}
	pid, err := strconv.ParseInt(c.Param("photo"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid photo"})
		return
	}
	if err := h.Store.DeletePhoto(c.Request.Context(), org, id, pid); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// KPIs GET /api/cmms/kpis?from=&to=: work orders, backlog, costs, MTBF and
// MTTR per asset over the period (default the last 30 days).
func (h *CMMSHandler) KPIs(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	from, to, ok := periodQuery(c, 30*24*time.Hour)
	if !ok {
		return
	}
	k, err := h.Store.KPIsOver(c.Request.Context(), org, from, to)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, k)
}

// cmmsRecordType is the record a work order is signed as (Compliance pack):
// on closing (workorder.close) or approved on its own (record.approve).
const cmmsRecordType = "cmms_work_order"

// WorkOrderRecord is a work order as signed: the work done, not its state,
// so the signature stays current once the order is closed and only a change
// to the work after a reopening makes it stale.
type WorkOrderRecord struct {
	ID          int64              `json:"id"`
	Number      string             `json:"number"`
	Title       string             `json:"title"`
	Asset       string             `json:"asset"`
	Kind        string             `json:"kind"`
	CompletedAt string             `json:"completed_at"`
	Notes       string             `json:"notes"`
	Checklist   []WorkOrderStep    `json:"checklist"`
	Parts       map[string]float64 `json:"parts"`
	LaborHours  float64            `json:"labor_hours"`
	TotalCost   float64            `json:"total_cost"`
	Photos      []int64            `json:"photos"`
}

// WorkOrderStep is a checklist step as signed.
type WorkOrderStep struct {
	Text   string `json:"text"`
	Done   bool   `json:"done"`
	DoneBy string `json:"done_by"`
}

// workOrderRecord reads a work order as signed, and its author: the user
// who completed it.
func workOrderRecord(ctx context.Context, db *sql.DB, org int, id string) (interface{}, int, error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return nil, 0, esign.ErrNotFound
	}
	w, err := (&cmms.Store{DB: db}).GetWorkOrder(ctx, org, n)
	if errors.Is(err, cmms.ErrNotFound) {
		return nil, 0, esign.ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	r := WorkOrderRecord{ID: w.ID, Number: w.Number, Title: w.Title, Asset: w.Asset, Kind: w.Kind, Notes: w.Notes,
		Checklist: []WorkOrderStep{}, Parts: map[string]float64{}, LaborHours: w.LaborHours, TotalCost: w.TotalCost, Photos: []int64{}}
	if w.CompletedAt != nil {
		r.CompletedAt = w.CompletedAt.UTC().Format(time.RFC3339)
	}
	for i := range w.Checklist {
		ci := &w.Checklist[i]
		r.Checklist = append(r.Checklist, WorkOrderStep{Text: ci.Text, Done: ci.Done, DoneBy: ci.DoneBy})
	}
	for i := range w.Parts {
		r.Parts[w.Parts[i].Code] += w.Parts[i].Qty
	}
	for i := range w.PhotoList {
		r.Photos = append(r.Photos, w.PhotoList[i].ID)
	}
	completer := ""
	for i := range w.Events {
		if w.Events[i].Action == cmms.ActComplete {
			completer = w.Events[i].By
		}
	}
	author := 0
	if completer != "" {
		_ = db.QueryRowContext(ctx, `SELECT id FROM users WHERE username = $1 AND (org_id = $2 OR org_id IS NULL)`, completer, org).Scan(&author)
	}
	return r, author, nil
}

func init() {
	esign.RegisterRecord(cmmsRecordType, workOrderRecord)
}
