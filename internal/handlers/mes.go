// Package handlers — the MES-lite (docs/modules/MES.md): production orders, downtime,
// SPC, lot traceability and the ERP connectors. The logic is in internal/mes;
// these are its HTTP faces, every one scoped to the caller's organization.
package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
	"github.com/ralph/industrial-edge-middleware/internal/mes/spc"
	"github.com/ralph/industrial-edge-middleware/internal/mesroles"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/pagecursor"
)

// MESHandler serves /api/production-orders, /api/downtime, /api/quality,
// /api/traceability and /api/erp.
type MESHandler struct {
	Store *mes.Store
	// OrderChanged: an order's fields changed (its custom values among
	// them): the namespace publishes it again.
	OrderChanged func(org int, o *mes.Order)
}

// NewMESHandler makes the handler.
func NewMESHandler(st *mes.Store) *MESHandler { return &MESHandler{Store: st} }

// cfVisible keeps, of a record's custom values, those the caller sees.
func (h *MESHandler) cfVisible(c *gin.Context, org int, entity string, m map[string]interface{}) map[string]interface{} {
	if len(m) == 0 {
		return map[string]interface{}{}
	}
	defs, err := h.Store.Fields().Definitions(c.Request.Context(), org, entity, false)
	if err != nil {
		return map[string]interface{}{}
	}
	return customfields.Visible(defs, cfRole(c), m)
}

func (h *MESHandler) redactOrder(c *gin.Context, org int, o *mes.Order) {
	if o == nil {
		return
	}
	o.Custom = h.cfVisible(c, org, customfields.ProductionOrder, o.Custom)
	if o.CurrentOperation != nil {
		o.CurrentOperation.Custom = h.cfVisible(c, org, customfields.OrderOperation, o.CurrentOperation.Custom)
	}
}

func (h *MESHandler) redactSummary(c *gin.Context, org int, s *mes.OrderSummary) {
	h.redactOrder(c, org, s.Order)
	for i := range s.Operations {
		s.Operations[i].Custom = h.cfVisible(c, org, customfields.OrderOperation, s.Operations[i].Custom)
	}
	for i := range s.Downtime {
		s.Downtime[i].Custom = h.cfVisible(c, org, customfields.DowntimeEvent, s.Downtime[i].Custom)
	}
}

// mesOrg is the caller's organization; the MES has no cross-organization
// view, so a global administrator selects one (X-Organization-ID).
func mesOrg(c *gin.Context) (int, bool) {
	org, ok := middleware.GetOrganizationID(c)
	if !ok || org <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "select an organization first"})
		return 0, false
	}
	return org, true
}

func mesUser(c *gin.Context) string {
	u, _ := middleware.GetUsername(c)
	return u
}

// mesError answers an error of the store.
func mesError(c *gin.Context, err error) {
	if cfError(c, err) {
		return
	}
	var conflict *mes.ConflictError
	switch {
	case errors.Is(err, mes.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	case mes.IsValidation(err):
		c.JSON(http.StatusBadRequest, coded(err.Error(), mes.ErrorCode(err)))
	case errors.As(err, &conflict):
		c.JSON(http.StatusConflict, coded(conflict.Msg, conflict.Code))
	case errors.Is(err, mes.ErrQualityRole):
		c.JSON(http.StatusForbidden, coded(err.Error(), "quality_role"))
	case errors.Is(err, crypto.ErrNoEncryptionKey):
		// A secret (an ERP token, SAP's password) is never stored in the
		// clear: without the key there is nothing to keep it with.
		c.JSON(http.StatusConflict, gin.H{"error": "ENCRYPTION_KEY is not configured: secrets cannot be stored", "code": "encryption_key_missing"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}

// quality: the caller answers for quality (its managers, the administrators).
func (h *MESHandler) quality(c *gin.Context, org int) bool {
	return mesroles.Has(c.Request.Context(), h.Store.DB, org, userIDOf(c), mesroles.QualityManager, isOrgAdmin(c))
}

// coded is an error body, with its code when it has one.
func coded(msg, code string) gin.H {
	body := gin.H{"error": msg}
	if code != "" {
		body["code"] = code
	}
	return body
}

func idParam(c *gin.Context, name string) (int64, bool) {
	// The size of an int: most ids become one, and none may change on the way.
	id, err := strconv.ParseInt(c.Param(name), 10, strconv.IntSize)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid " + name})
		return 0, false
	}
	return id, true
}

// numericParam is a parameter of the path that is an id, for a handler that
// passes it on as text, the way everybody writes it. PostgreSQL reads "0x15"
// and "2_1" as 21 too: what one check did not take for a number would be one
// to the query after it.
func numericParam(c *gin.Context, name string) (string, bool) {
	id, err := strconv.Atoi(c.Param(name))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid " + name})
		return "", false
	}
	return strconv.Itoa(id), true
}

func intQuery(c *gin.Context, name string) int {
	v, _ := strconv.Atoi(c.Query(name))
	return v
}

// periodQuery reads from/to (RFC 3339 or YYYY-MM-DD), defaulting to the
// last `def` up to now.
func periodQuery(c *gin.Context, def time.Duration) (time.Time, time.Time, bool) {
	to := time.Now()
	if s := c.Query("to"); s != "" {
		t, err := parseHistoryTime(s)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "to: " + err.Error()})
			return time.Time{}, time.Time{}, false
		}
		to = t
	}
	from := to.Add(-def)
	if s := c.Query("from"); s != "" {
		t, err := parseHistoryTime(s)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "from: " + err.Error()})
			return time.Time{}, time.Time{}, false
		}
		from = t
	}
	if !to.After(from) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "from must be before to"})
		return time.Time{}, time.Time{}, false
	}
	return from, to, true
}

func mesAudit(c *gin.Context, h *MESHandler, action string, details map[string]interface{}) {
	audit.Log(c, h.Store.DB, audit.Entry{Action: action, Success: true, Details: details})
}

// ── Production orders ───────────────────────────────────────────────────

// ListOrders GET /api/production-orders?status=running,paused&asset_id=&q=&limit=.
func (h *MESHandler) ListOrders(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	f := mes.OrderFilter{AssetID: intQuery(c, "asset_id"), Query: c.Query("q"), Limit: intQuery(c, "limit"),
		Custom: cfQuery(c, ""), Role: cfRole(c), Cursor: c.Query("cursor")}
	if s := strings.TrimSpace(c.Query("status")); s != "" {
		f.Status = strings.Split(s, ",")
	}
	list, err := h.Store.ListOrders(c.Request.Context(), org, f)
	if err != nil {
		mesError(c, err)
		return
	}
	for i := range list {
		h.redactOrder(c, org, &list[i])
	}
	// A full page in the default order: the next one starts after its last.
	if n := len(list); n > 0 && n == pageLimit(f.Limit, 200, 1000) && f.Custom.Sort == "" {
		setNextCursor(c, list[n-1].NextCursor())
	}
	c.JSON(http.StatusOK, list)
}

// GetOrder GET /api/production-orders/:id — the order with its history, its
// downtime, its OEE, its process values and its lots.
func (h *MESHandler) GetOrder(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	s, err := h.Store.Summary(c.Request.Context(), org, id)
	if err != nil {
		mesError(c, err)
		return
	}
	h.redactSummary(c, org, s)
	c.JSON(http.StatusOK, s)
}

// CurrentOrder GET /api/production-orders/current?asset_id= — the machine's
// running or paused order (null when none): the operator panel.
func (h *MESHandler) CurrentOrder(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	asset := intQuery(c, "asset_id")
	if asset <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "asset_id is required"})
		return
	}
	o, err := h.Store.ActiveOrderOn(c.Request.Context(), org, asset)
	if err != nil {
		mesError(c, err)
		return
	}
	if o == nil {
		c.JSON(http.StatusOK, gin.H{"order": nil})
		return
	}
	s, err := h.Store.SummaryOEE(c.Request.Context(), org, o.ID)
	if err != nil {
		mesError(c, err)
		return
	}
	h.redactSummary(c, org, s)
	c.JSON(http.StatusOK, s)
}

// CreateOrder POST /api/production-orders.
func (h *MESHandler) CreateOrder(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var in mes.OrderInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	asset := 0
	if in.AssetID != nil {
		asset = *in.AssetID
	}
	if !h.mayPlanOn(c, org, asset) {
		return
	}
	in.Actor = cfActor(c)
	o, err := h.Store.CreateOrder(c.Request.Context(), org, &in, mesUser(c), "manual", 0, "")
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.order.create", map[string]interface{}{"order_id": o.ID, "code": o.Code})
	h.redactOrder(c, org, o)
	c.JSON(http.StatusCreated, o)
}

// UpdateOrder PUT /api/production-orders/:id.
func (h *MESHandler) UpdateOrder(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in mes.OrderInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	if in.AssetID != nil && *in.AssetID > 0 && !h.mayPlanOn(c, org, *in.AssetID) {
		return
	}
	in.Actor = cfActor(c)
	o, err := h.Store.UpdateOrder(c.Request.Context(), org, id, &in)
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.order.update", map[string]interface{}{"order_id": id})
	if h.OrderChanged != nil {
		h.OrderChanged(org, o)
	}
	h.redactOrder(c, org, o)
	c.JSON(http.StatusOK, o)
}

// DeleteOrder DELETE /api/production-orders/:id.
func (h *MESHandler) DeleteOrder(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteOrder(c.Request.Context(), org, id); err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.order.delete", map[string]interface{}{"order_id": id})
	c.Status(http.StatusNoContent)
}

// OrderAction POST /api/production-orders/:id/actions {"action": "start", "reason": ""}
// — release, start, pause, resume, complete, close, cancel, reopen.
func (h *MESHandler) OrderAction(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Reason) > 500 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: {\"action\": \"start\", \"reason\": \"…\"} (reason up to 500 characters)"})
		return
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if !h.mayAct(c, org, id, action, false) {
		return
	}
	// Completing or closing an order (a batch) may need an electronic
	// signature (Compliance pack), linked to the order's quantities.
	var sigID interface{}
	if action == mes.ActionComplete || action == mes.ActionClose {
		if content, _, rerr := esign.Record(c.Request.Context(), h.Store.DB, org, "production_order", strconv.FormatInt(id, 10)); rerr == nil {
			sig, ok := signatureGate(c, org, &esign.Target{Action: esign.ActionOrderComplete, RecordType: "production_order",
				RecordID: strconv.FormatInt(id, 10), Content: map[string]interface{}{"order": content, "action": action, "reason": req.Reason}})
			if !ok {
				return
			}
			if sig != nil {
				sigID = sig.ID
			}
		}
	}
	o, err := h.Store.ApplyAction(c.Request.Context(), org, id, action, mesUser(c), req.Reason)
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.order."+req.Action, map[string]interface{}{"org_id": org, "order_id": id, "code": o.Code, "status": o.Status, "signature_id": sigID})
	h.redactOrder(c, org, o)
	c.JSON(http.StatusOK, o)
}

// OrderQuantity POST /api/production-orders/:id/quantities
// {"good": 10, "scrap": 2, "rework": 1, "defect_id": 3, "reason": "", "client_id": ""}: sent again with
// the same client_id, an entry is recorded once.
func (h *MESHandler) OrderQuantity(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req mes.QuantityInput
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Reason) > 500 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: {\"good\": n, \"scrap\": n, \"reason\": \"…\"}"})
		return
	}
	o, err := h.Store.RecordQuantity(c.Request.Context(), org, id, &req, mesUser(c))
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.order.quantity", map[string]interface{}{"order_id": id, "good": req.Good, "scrap": req.Scrap, "rework": req.Rework, "defect_id": req.DefectID})
	h.redactOrder(c, org, o)
	c.JSON(http.StatusOK, o)
}

// OrderEvents GET /api/production-orders/:id/events.
func (h *MESHandler) OrderEvents(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if _, err := h.Store.GetOrder(c.Request.Context(), org, id); err != nil {
		mesError(c, err)
		return
	}
	ev, err := h.Store.OrderEvents(c.Request.Context(), org, id)
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, ev)
}

// ── Downtime ─────────────────────────────────────────────────────────────

// ListDowntime GET /api/downtime/events?asset_id=&shift_id=&reason_id=&from=&to=&unjustified=true&open=true&all_time=true.
func (h *MESHandler) ListDowntime(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	f := mes.DowntimeFilter{AssetID: intQuery(c, "asset_id"), ShiftID: intQuery(c, "shift_id"), ReasonID: intQuery(c, "reason_id"),
		Unjustified: c.Query("unjustified") == "true", OpenOnly: c.Query("open") == "true",
		IncludeUnplannedTime: c.Query("all_time") == "true", Limit: intQuery(c, "limit"), Custom: cfQuery(c, ""), Role: cfRole(c),
		Cursor: c.Query("cursor")}
	if c.Query("from") != "" || c.Query("to") != "" {
		from, to, ok := periodQuery(c, 7*24*time.Hour)
		if !ok {
			return
		}
		f.From, f.To = from, to
	}
	list, err := h.Store.ListDowntime(c.Request.Context(), org, &f)
	if err != nil {
		mesError(c, err)
		return
	}
	for i := range list {
		list[i].Custom = h.cfVisible(c, org, customfields.DowntimeEvent, list[i].Custom)
	}
	if n := len(list); n > 0 && n == pageLimit(f.Limit, 500, 5000) && f.Custom.Sort == "" {
		setNextCursor(c, pagecursor.Encode(list[n-1].StartAt, list[n-1].ID))
	}
	c.JSON(http.StatusOK, list)
}

// GetDowntime GET /api/downtime/events/:id.
func (h *MESHandler) GetDowntime(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	e, err := h.Store.GetDowntime(c.Request.Context(), org, id)
	if err != nil {
		mesError(c, err)
		return
	}
	e.Custom = h.cfVisible(c, org, customfields.DowntimeEvent, e.Custom)
	c.JSON(http.StatusOK, e)
}

// RecordDowntime POST /api/downtime/events {"asset_id", "start_at", "end_at", "reason_id", "comment", "custom"}.
func (h *MESHandler) RecordDowntime(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var req struct {
		AssetID  int                    `json:"asset_id"`
		StartAt  time.Time              `json:"start_at"`
		EndAt    time.Time              `json:"end_at"`
		ReasonID int                    `json:"reason_id"`
		Comment  string                 `json:"comment"`
		Custom   map[string]interface{} `json:"custom"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: asset_id, start_at, end_at (RFC 3339), reason_id, comment"})
		return
	}
	ctx := c.Request.Context()
	areas, err := mesroles.MachineAreas(ctx, h.Store.DB, org, req.AssetID)
	if !h.may(c, org, mesroles.Operate, areas, err) {
		return
	}
	cf := h.Store.Fields()
	// The values are checked before the stop is recorded.
	custom, err := cf.Prepare(ctx, org, customfields.DowntimeEvent, cfActor(c), 0, "", req.Custom)
	if err != nil {
		mesError(c, err)
		return
	}
	e, err := h.Store.RecordDowntime(ctx, org, req.AssetID, req.StartAt, req.EndAt, req.ReasonID, req.Comment, mesUser(c))
	if err != nil {
		mesError(c, err)
		return
	}
	if err = cf.Save(ctx, org, customfields.DowntimeEvent, e.ID, custom); err != nil {
		mesError(c, err)
		return
	}
	e.Custom = h.cfVisible(c, org, customfields.DowntimeEvent, custom)
	mesAudit(c, h, "mes.downtime.record", map[string]interface{}{"event_id": e.ID, "asset_id": req.AssetID})
	c.JSON(http.StatusCreated, e)
}

// JustifyDowntime PUT /api/downtime/events/:id/justify {"reason_id": 3, "comment": "…"}.
func (h *MESHandler) JustifyDowntime(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		ReasonID int                    `json:"reason_id"`
		Comment  string                 `json:"comment"`
		Custom   map[string]interface{} `json:"custom"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: {\"reason_id\": n, \"comment\": \"…\", \"custom\": {…}}"})
		return
	}
	ctx := c.Request.Context()
	cf := h.Store.Fields()
	// The operator fills the stop's fields with its reason: checked first.
	var custom map[string]interface{}
	if req.Custom != nil {
		var err error
		if custom, err = cf.Prepare(ctx, org, customfields.DowntimeEvent, cfActor(c), id, "", req.Custom); err != nil {
			mesError(c, err)
			return
		}
	}
	e, err := h.Store.Justify(ctx, org, id, req.ReasonID, req.Comment, mesUser(c))
	if err != nil {
		mesError(c, err)
		return
	}
	if custom != nil {
		if err = cf.Save(ctx, org, customfields.DowntimeEvent, id, custom); err != nil {
			mesError(c, err)
			return
		}
		e.Custom = custom
	}
	e.Custom = h.cfVisible(c, org, customfields.DowntimeEvent, e.Custom)
	mesAudit(c, h, "mes.downtime.justify", map[string]interface{}{"event_id": id, "reason_id": req.ReasonID})
	c.JSON(http.StatusOK, e)
}

// ListReasons GET /api/downtime/reasons.
func (h *MESHandler) ListReasons(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Store.ListReasons(c.Request.Context(), org)
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"reasons": list, "oee_losses": mes.OEELosses})
}

// SaveReason POST /api/downtime/reasons, PUT /api/downtime/reasons/:id.
func (h *MESHandler) SaveReason(c *gin.Context) {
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
	r := mes.Reason{Active: true}
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	saved, err := h.Store.SaveReason(c.Request.Context(), org, int(id), &r)
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.reason.save", map[string]interface{}{"reason_id": saved.ID, "code": saved.Code})
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, saved)
}

// DeleteReason DELETE /api/downtime/reasons/:id.
func (h *MESHandler) DeleteReason(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteReason(c.Request.Context(), org, int(id)); err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.reason.delete", map[string]interface{}{"reason_id": id})
	c.Status(http.StatusNoContent)
}

// SeedReasons POST /api/downtime/reasons/seed — the default tree.
func (h *MESHandler) SeedReasons(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	n, err := h.Store.SeedReasons(c.Request.Context(), org)
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"created": n})
}

// ListDetectors GET /api/downtime/detectors.
func (h *MESHandler) ListDetectors(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Store.ListDetectors(c.Request.Context(), org)
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveDetector PUT /api/downtime/detectors {"asset_id", "source", "run_tag_id", "min_seconds", "enabled"}.
func (h *MESHandler) SaveDetector(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	d := mes.DetectorConfig{Enabled: true, MinSeconds: 60}
	if err := c.ShouldBindJSON(&d); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	saved, err := h.Store.SaveDetector(c.Request.Context(), org, &d)
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.detector.save", map[string]interface{}{"asset_id": saved.AssetID, "source": saved.Source})
	c.JSON(http.StatusOK, saved)
}

// DeleteDetector DELETE /api/downtime/detectors/:id.
func (h *MESHandler) DeleteDetector(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteDetector(c.Request.Context(), org, int(id)); err != nil {
		mesError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// DowntimePareto GET /api/downtime/pareto?group_by=reason|machine|shift|category|loss&asset_id=&shift_id=&from=&to=.
func (h *MESHandler) DowntimePareto(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	from, to, ok := periodQuery(c, 7*24*time.Hour)
	if !ok {
		return
	}
	res, err := h.Store.DowntimePareto(c.Request.Context(), org, &mes.ParetoQuery{GroupBy: c.Query("group_by"),
		AssetID: intQuery(c, "asset_id"), ShiftID: intQuery(c, "shift_id"), From: from, To: to})
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// DowntimeReliability GET /api/downtime/reliability?asset_id=&from=&to= — MTBF/MTTR.
func (h *MESHandler) DowntimeReliability(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	from, to, ok := periodQuery(c, 30*24*time.Hour)
	if !ok {
		return
	}
	planned := h.Store.PlannedSeconds(c.Request.Context(), org, from, to)
	r, err := h.Store.MachineReliability(c.Request.Context(), org, &mes.ParetoQuery{AssetID: intQuery(c, "asset_id"), From: from, To: to}, planned)
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"asset_id": intQuery(c, "asset_id"), "from": from, "to": to, "planned_seconds": planned,
		"failures": r.Failures, "uptime_seconds": r.UptimeSeconds, "repair_seconds": r.RepairSeconds,
		"mtbf_seconds": r.MTBFSeconds, "mttr_seconds": r.MTTRSeconds})
}

// ── Quality (SPC) ────────────────────────────────────────────────────────

// ListCharacteristics GET /api/quality/characteristics.
func (h *MESHandler) ListCharacteristics(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Store.ListCharacteristics(c.Request.Context(), org)
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetCharacteristic GET /api/quality/characteristics/:id.
func (h *MESHandler) GetCharacteristic(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	ch, err := h.Store.GetCharacteristic(c.Request.Context(), org, int(id))
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, ch)
}

// SaveCharacteristic POST /api/quality/characteristics, PUT …/:id.
func (h *MESHandler) SaveCharacteristic(c *gin.Context) {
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
	ch := mes.Characteristic{Enabled: true, Chart: spc.XbarR, SubgroupSize: 5, Decimals: 3}
	if err := c.ShouldBindJSON(&ch); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	saved, err := h.Store.SaveCharacteristic(c.Request.Context(), org, int(id), &ch)
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.characteristic.save", map[string]interface{}{"characteristic_id": saved.ID, "name": saved.Name})
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, saved)
}

// DeleteCharacteristic DELETE /api/quality/characteristics/:id.
func (h *MESHandler) DeleteCharacteristic(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteCharacteristic(c.Request.Context(), org, int(id)); err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.characteristic.delete", map[string]interface{}{"characteristic_id": id})
	c.Status(http.StatusNoContent)
}

// AddSample POST /api/quality/characteristics/:id/samples {"values": [...]} or {"sample_size", "defects"}.
func (h *MESHandler) AddSample(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in mes.SampleInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	in.Actor = cfActor(c)
	res, err := h.Store.AddSample(c.Request.Context(), org, int(id), &in, "manual", mesUser(c))
	if err != nil {
		mesError(c, err)
		return
	}
	res.Sample.Custom = h.cfVisible(c, org, customfields.QualitySample, res.Sample.Custom)
	c.JSON(http.StatusCreated, res)
}

// SetBaseline POST /api/quality/characteristics/:id/baseline {"from", "to"} — the control limits from that window.
func (h *MESHandler) SetBaseline(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		From time.Time `json:"from"`
		To   time.Time `json:"to"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: {\"from\": RFC 3339, \"to\": RFC 3339}"})
		return
	}
	ch, err := h.Store.SetBaseline(c.Request.Context(), org, int(id), req.From, req.To)
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.characteristic.baseline", map[string]interface{}{"characteristic_id": id, "from": req.From, "to": req.To})
	c.JSON(http.StatusOK, ch)
}

// Chart GET /api/quality/characteristics/:id/chart?from=&to=&limit= — points, limits, rules broken, capability.
func (h *MESHandler) Chart(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var from, to time.Time
	if c.Query("from") != "" || c.Query("to") != "" {
		if from, to, ok = periodQuery(c, 30*24*time.Hour); !ok {
			return
		}
	}
	d, err := h.Store.Chart(c.Request.Context(), org, int(id), from, to, intQuery(c, "limit"))
	if err != nil {
		mesError(c, err)
		return
	}
	for i := range d.Points {
		d.Points[i].Custom = h.cfVisible(c, org, customfields.QualitySample, d.Points[i].Custom)
	}
	c.JSON(http.StatusOK, d)
}

// DueSamples GET /api/quality/due — the manual characteristics whose
// interval has passed since their last sample: what the operator panel asks
// to fill.
func (h *MESHandler) DueSamples(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Store.ListCharacteristics(c.Request.Context(), org)
	if err != nil {
		mesError(c, err)
		return
	}
	asset := intQuery(c, "asset_id")
	now := time.Now()
	out := []mes.Characteristic{}
	for i := range list {
		ch := &list[i]
		if !ch.Enabled || ch.Sampling != "manual" || (asset > 0 && (ch.AssetID == nil || *ch.AssetID != asset)) {
			continue
		}
		if ch.IntervalS > 0 && ch.LastSampledAt != nil && now.Sub(*ch.LastSampledAt) < time.Duration(ch.IntervalS)*time.Second {
			continue
		}
		out = append(out, *ch)
	}
	c.JSON(http.StatusOK, out)
}

// ── Traceability ─────────────────────────────────────────────────────────

// ListLots GET /api/traceability/lots?q=&code=&kind=&limit=&cf.<key>=&sort=cf.<key>.
func (h *MESHandler) ListLots(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	f := &mes.LotFilter{Query: c.Query("q"), Kind: c.Query("kind"), Code: c.Query("code"),
		Limit: intQuery(c, "limit"), Custom: cfQuery(c, ""), Role: cfRole(c), Cursor: c.Query("cursor")}
	list, err := h.Store.FindLots(c.Request.Context(), org, f)
	if err != nil {
		mesError(c, err)
		return
	}
	for i := range list {
		list[i].Custom = h.cfVisible(c, org, customfields.Lot, list[i].Custom)
	}
	if n := len(list); n > 0 && n == pageLimit(f.Limit, 200, 2000) && f.Custom.Sort == "" {
		setNextCursor(c, pagecursor.Encode(list[n-1].CreatedAt, list[n-1].ID))
	}
	c.JSON(http.StatusOK, list)
}

// GetLot GET /api/traceability/lots/:id — the lot and its links.
func (h *MESHandler) GetLot(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	l, err := h.Store.GetLot(c.Request.Context(), org, id)
	if err != nil {
		mesError(c, err)
		return
	}
	links, err := h.Store.LotLinks(c.Request.Context(), org, id)
	if err != nil {
		mesError(c, err)
		return
	}
	l.Custom = h.cfVisible(c, org, customfields.Lot, l.Custom)
	c.JSON(http.StatusOK, gin.H{"lot": l, "links": links})
}

// SaveLot POST /api/traceability/lots, PUT …/:id.
func (h *MESHandler) SaveLot(c *gin.Context) {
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
	body, err := c.GetRawData()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	l, err := mes.ParseLotChange(body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	l.Actor = cfActor(c)
	var saved, was *mes.Lot
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
		saved, err = h.Store.SaveLot(c.Request.Context(), org, 0, l)
	} else {
		saved, was, err = h.Store.ChangeLot(c.Request.Context(), org, id, l, h.quality(c, org))
	}
	if err != nil {
		mesError(c, err)
		return
	}
	saved.Custom = h.cfVisible(c, org, customfields.Lot, saved.Custom)
	mesAudit(c, h, "mes.lot.save", lotChanged(saved, was))
	c.JSON(status, saved)
}

// lotChanged is what the audit trail keeps of a lot saved: its state, its
// quantity, its expiry date and its code when they changed (was: nil for a
// new one).
func lotChanged(l, was *mes.Lot) map[string]interface{} {
	details := map[string]interface{}{"lot_id": l.ID, "code": l.Code}
	if was == nil {
		return details
	}
	if was.Status != l.Status {
		details["from"], details["to"] = was.Status, l.Status
	}
	if was.Code != l.Code {
		details["was"] = was.Code
	}
	if was.Quantity != l.Quantity {
		details["quantity"] = []float64{was.Quantity, l.Quantity}
	}
	date := func(d *string) string {
		if d == nil {
			return ""
		}
		return *d
	}
	if a, b := date(was.ExpiryDate), date(l.ExpiryDate); a != b {
		details["expiry_date"] = []string{a, b}
	}
	return details
}

// DeleteLot DELETE /api/traceability/lots/:id.
func (h *MESHandler) DeleteLot(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	l, links, err := h.Store.DeleteLot(c.Request.Context(), org, id)
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.lot.delete", map[string]interface{}{"lot_id": id, "code": l.Code, "item": l.Item, "quantity": l.Quantity, "uom": l.UOM,
		"status": l.Status, "links": links})
	c.Status(http.StatusNoContent)
}

// AddLink POST /api/traceability/links {"kind": "consumed", "order_id", "lot_id" | "lot_code", "quantity"}.
func (h *MESHandler) AddLink(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var in mes.LinkInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	in.Quality = in.Override != "" && h.quality(c, org)
	l, err := h.Store.AddLink(c.Request.Context(), org, &in, mesUser(c))
	if err != nil {
		mesError(c, err)
		return
	}
	details := map[string]interface{}{"lot_id": l.LotID, "order_id": l.OrderID, "quantity": l.Quantity}
	if l.Override != "" {
		details["override"] = l.Override
	}
	mesAudit(c, h, "mes.lot."+in.Kind, details)
	c.JSON(http.StatusCreated, l)
}

// DeleteLink DELETE /api/traceability/links/:id.
func (h *MESHandler) DeleteLink(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	v, err := h.Store.DeleteLink(c.Request.Context(), org, id)
	if err != nil {
		mesError(c, err)
		return
	}
	// The link is gone: the audit trail is where it can still be read.
	mesAudit(c, h, "mes.lot.link_delete", map[string]interface{}{"link_id": v.ID, "kind": v.Kind, "lot_id": v.LotID, "lot": v.LotCode,
		"order_id": v.OrderID, "order": v.OrderCode, "quantity": v.Quantity, "uom": v.UOM, "recorded_by": v.By, "recorded_at": v.At})
	c.Status(http.StatusNoContent)
}

// TraceLot GET /api/traceability/lots/:id/trace?direction=forward|backward&depth=&values=true.
func (h *MESHandler) TraceLot(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	res, err := h.Store.TraceLot(c.Request.Context(), org, id, c.Query("direction"), intQuery(c, "depth"), c.Query("values") != "false")
	if err != nil {
		mesError(c, err)
		return
	}
	if res.Start != nil {
		res.Start.Custom = h.cfVisible(c, org, customfields.Lot, res.Start.Custom)
	}
	for i := range res.Nodes {
		if n := &res.Nodes[i]; n.Lot != nil {
			n.Lot.Custom = h.cfVisible(c, org, customfields.Lot, n.Lot.Custom)
		} else if n.Order != nil {
			h.redactOrder(c, org, n.Order)
		}
	}
	c.JSON(http.StatusOK, res)
}

// ── ERP connectors ───────────────────────────────────────────────────────

// ERPFields GET /api/erp/fields — what a mapping can name: OpenEdge's
// fields and the organization's custom fields of orders and operations
// (custom.<key>, with their labels).
func (h *MESHandler) ERPFields(c *gin.Context) {
	out := gin.H{"orders": append(append([]string{}, erp.OrderFields...), erp.FieldOperations),
		"confirmations": erp.ConfirmationFields, "operations": erp.OperationFields,
		"operation_confirmations": erp.OperationConfirmationFields, "directory": mes.ERPDir}
	type customField struct {
		Field string `json:"field"`
		Label string `json:"label"`
		Type  string `json:"type"`
	}
	if org, ok := middleware.GetOrganizationID(c); ok && org > 0 {
		for key, entity := range map[string]string{"custom_orders": customfields.ProductionOrder, "custom_operations": customfields.OrderOperation} {
			list := []customField{}
			if defs, err := h.Store.Fields().Definitions(c.Request.Context(), org, entity, false); err == nil {
				for i := range defs {
					list = append(list, customField{Field: erp.CustomPrefix + defs[i].Key, Label: defs[i].Label, Type: defs[i].Type})
				}
			}
			out[key] = list
		}
	}
	c.JSON(http.StatusOK, out)
}

// ERPPresets GET /api/erp/presets: the starting points for connectors to
// well-known ERPs (a preset is data: "config": {"preset": id} with
// "preset_params" on create fills the connector from it).
func (h *MESHandler) ERPPresets(c *gin.Context) {
	c.JSON(http.StatusOK, mes.Presets())
}

// ListConnectors GET /api/erp/connectors.
func (h *MESHandler) ListConnectors(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Store.ListConnectors(c.Request.Context(), org)
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetConnector GET /api/erp/connectors/:id.
func (h *MESHandler) GetConnector(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	cn, err := h.Store.GetConnector(c.Request.Context(), org, int(id))
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, cn)
}

// SaveConnector POST /api/erp/connectors, PUT …/:id.
func (h *MESHandler) SaveConnector(c *gin.Context) {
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
	cn := mes.Connector{Enabled: true}
	if err := c.ShouldBindJSON(&cn); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	saved, err := h.Store.SaveConnector(c.Request.Context(), org, int(id), &cn)
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.erp.save", map[string]interface{}{"connector_id": saved.ID, "name": saved.Name, "kind": saved.Kind})
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, saved)
}

// DeleteConnector DELETE /api/erp/connectors/:id.
func (h *MESHandler) DeleteConnector(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteConnector(c.Request.Context(), org, int(id)); err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.erp.delete", map[string]interface{}{"connector_id": id})
	c.Status(http.StatusNoContent)
}

func (h *MESHandler) connector(c *gin.Context) (int, *mes.Connector, bool) {
	org, ok := mesOrg(c)
	if !ok {
		return 0, nil, false
	}
	id, ok := idParam(c, "id")
	if !ok {
		return 0, nil, false
	}
	cn, err := h.Store.GetConnector(c.Request.Context(), org, int(id))
	if err != nil {
		mesError(c, err)
		return 0, nil, false
	}
	return org, cn, true
}

// RunConnector POST /api/erp/connectors/:id/run — import and export now.
func (h *MESHandler) RunConnector(c *gin.Context) {
	org, cn, ok := h.connector(c)
	if !ok {
		return
	}
	res, err := h.Store.Run(c.Request.Context(), org, cn, mesUser(c))
	mesAudit(c, h, "mes.erp.run", map[string]interface{}{"connector_id": cn.ID})
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error(), "results": res})
		return
	}
	c.JSON(http.StatusOK, gin.H{"results": res})
}

// RequeueConfirmations POST /api/erp/connectors/:id/requeue — the
// confirmations whose outcome is unknown (sent, no answer) go back to
// pending: the next run sends them again. Only after checking the ERP does
// not have them (docs/modules/MES.md).
func (h *MESHandler) RequeueConfirmations(c *gin.Context) {
	org, cn, ok := h.connector(c)
	if !ok {
		return
	}
	n, err := h.Store.RequeueConfirmations(c.Request.Context(), org, cn.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the confirmations could not be requeued"})
		return
	}
	mesAudit(c, h, "mes.erp.requeue", map[string]interface{}{"connector_id": cn.ID, "requeued": n})
	c.JSON(http.StatusOK, gin.H{"requeued": n})
}

// ImportCSV POST /api/erp/connectors/:id/import — a CSV of orders as the body
// (text/csv) or as the multipart field "file".
func (h *MESHandler) ImportCSV(c *gin.Context) {
	org, cn, ok := h.connector(c)
	if !ok {
		return
	}
	body := c.Request.Body
	if strings.HasPrefix(c.ContentType(), "multipart/") {
		f, _, err := c.Request.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "multipart field \"file\" is missing"})
			return
		}
		defer func() { _ = f.Close() }()
		body = f
	}
	res, err := h.Store.ImportCSV(c.Request.Context(), org, cn, body, mesUser(c))
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.erp.import", map[string]interface{}{"connector_id": cn.ID, "created": res.Created, "updated": res.Updated,
		"skipped": res.Skipped, "errors": res.Errors})
	c.JSON(http.StatusOK, res)
}

// ExportCSV GET /api/erp/connectors/:id/export.csv?mark=true — the pending
// confirmations; with mark they count as sent and are not exported again.
func (h *MESHandler) ExportCSV(c *gin.Context) {
	org, cn, ok := h.connector(c)
	if !ok {
		return
	}
	mark := c.Query("mark") == "true"
	export, name := h.Store.ExportCSV, "confirmations"
	if c.Query("kind") == "operations" {
		// The confirmations of single operations (confirm_operations).
		export, name = h.Store.ExportOperationsCSV, "operations"
	}
	b, res, err := export(c.Request.Context(), org, cn, mark)
	if err != nil {
		mesError(c, err)
		return
	}
	if mark {
		mesAudit(c, h, "mes.erp.export", map[string]interface{}{"connector_id": cn.ID, "kind": name, "orders": res.Orders})
	}
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s-%d.csv\"", name, cn.ID))
	c.Data(http.StatusOK, "text/csv; charset=utf-8", b)
}

// ConnectorRuns GET /api/erp/connectors/:id/runs.
func (h *MESHandler) ConnectorRuns(c *gin.Context) {
	org, cn, ok := h.connector(c)
	if !ok {
		return
	}
	runs, err := h.Store.Runs(c.Request.Context(), org, cn.ID)
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, runs)
}

// pageLimit is the page size a list uses for a limit asked: def when none
// or more than max.
func pageLimit(asked, def, max int) int {
	if asked <= 0 || asked > max {
		return def
	}
	return asked
}

// setNextCursor tells the client where the list continues: the header
// X-Next-Cursor (exposed to the browser by core-api's CORS settings), given
// back as ?cursor= for the next page. The body stays the page (an array),
// as before.
func setNextCursor(c *gin.Context, cursor string) {
	c.Header(pagecursor.Header, cursor)
}
