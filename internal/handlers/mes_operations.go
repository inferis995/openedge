package handlers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
)

// The routing of an order executed step by step (docs/modules/MES.md "Routing"):
// its operations, their actions and quantities, the machine's current one.

// ListOperations GET /api/production-orders/:id/operations — the order's
// operations in routing order, each with its OEE and stops.
func (h *MESHandler) ListOperations(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	s, err := h.Store.SummaryOEE(c.Request.Context(), org, id)
	if err != nil {
		mesError(c, err)
		return
	}
	ops := s.Operations
	if ops == nil {
		ops = []mes.OperationSummary{}
	}
	for i := range ops {
		ops[i].Custom = h.cfVisible(c, org, customfields.OrderOperation, ops[i].Custom)
	}
	c.JSON(http.StatusOK, ops)
}

// OperationAction POST /api/production-orders/:id/operations/:op/actions
// {"action": "start", "reason": ""} — start (a ready operation), pause,
// resume, complete, reopen (a completed one). The operator's, like the order's actions; completing
// the last operation completes the order, so it asks for the order's
// electronic signature when the Compliance pack wants one.
func (h *MESHandler) OperationAction(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	opID, ok := idParam(c, "op")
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
	if !h.mayAct(c, org, id, action, true) {
		return
	}
	op, err := h.Store.GetOperation(c.Request.Context(), org, id, opID)
	if err != nil {
		mesError(c, err)
		return
	}
	var sigID interface{}
	if action == mes.ActionComplete && op.Last {
		if content, _, rerr := esign.Record(c.Request.Context(), h.Store.DB, org, "production_order", strconv.FormatInt(id, 10)); rerr == nil {
			sig, ok := signatureGate(c, org, &esign.Target{Action: esign.ActionOrderComplete, RecordType: "production_order",
				RecordID: strconv.FormatInt(id, 10), Content: map[string]interface{}{"order": content, "action": action,
					"operation": op.Name, "reason": req.Reason}})
			if !ok {
				return
			}
			if sig != nil {
				sigID = sig.ID
			}
		}
	}
	out, err := h.Store.ApplyOperationAction(c.Request.Context(), org, id, opID, action, mesUser(c), req.Reason)
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.operation."+action, map[string]interface{}{"org_id": org, "order_id": id, "operation_id": opID,
		"operation": out.Name, "status": out.Status, "signature_id": sigID})
	out.Custom = h.cfVisible(c, org, customfields.OrderOperation, out.Custom)
	c.JSON(http.StatusOK, out)
}

// OperationQuantity POST /api/production-orders/:id/operations/:op/quantities
// {"good": 10, "scrap": 2, "reason": "", "client_id": ""}.
func (h *MESHandler) OperationQuantity(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	opID, ok := idParam(c, "op")
	if !ok {
		return
	}
	var req mes.QuantityInput
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Reason) > 500 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: {\"good\": n, \"scrap\": n, \"reason\": \"…\"}"})
		return
	}
	out, err := h.Store.RecordOperationQuantity(c.Request.Context(), org, id, opID, &req, mesUser(c))
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.operation.quantity", map[string]interface{}{"order_id": id, "operation_id": opID, "good": req.Good, "scrap": req.Scrap, "rework": req.Rework, "defect_id": req.DefectID})
	out.Custom = h.cfVisible(c, org, customfields.OrderOperation, out.Custom)
	c.JSON(http.StatusOK, out)
}

// CurrentOperation GET /api/production-orders/current-operation?asset_id= —
// what the operator panel shows at a machine: its active operation (with
// its order) and the operations ready to start on it.
func (h *MESHandler) CurrentOperation(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	asset := intQuery(c, "asset_id")
	if asset <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "asset_id is required"})
		return
	}
	ctx := c.Request.Context()
	op, err := h.Store.OperationOn(ctx, org, asset)
	if err != nil {
		mesError(c, err)
		return
	}
	ready, err := h.Store.ReadyOperationsOn(ctx, org, asset)
	if err != nil {
		mesError(c, err)
		return
	}
	if op != nil {
		op.Custom = h.cfVisible(c, org, customfields.OrderOperation, op.Custom)
	}
	for i := range ready {
		ready[i].Custom = h.cfVisible(c, org, customfields.OrderOperation, ready[i].Custom)
	}
	out := gin.H{"operation": op, "ready": ready, "order": nil}
	if op != nil {
		if o, err := h.Store.GetOrder(ctx, org, op.OrderID); err == nil {
			h.redactOrder(c, org, o)
			out["order"] = o
		}
	}
	c.JSON(http.StatusOK, out)
}
