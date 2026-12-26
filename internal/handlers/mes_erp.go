package handlers

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/mes"
)

// The exchange with the ERP (docs/modules/MES.md "Scambio con l'ERP"): the
// messages sent and what became of them, the orders that could not be taken,
// a connector's connection test.

// ERPMessages GET /api/erp/messages?status=open|all|…&connector_id=&order_id=&q=&before=&limit=
// — last first; open (the default) are those refused, without an answer or
// queued.
func (h *MESHandler) ERPMessages(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id := func(name string) int64 { v, _ := strconv.ParseInt(c.Query(name), 10, 64); return v }
	list, err := h.Store.ERPMessages(c.Request.Context(), org, mes.ERPMessageFilter{ConnectorID: intQuery(c, "connector_id"),
		OrderID: id("order_id"), Status: c.Query("status"), Query: c.Query("q"), Before: id("before"), Limit: intQuery(c, "limit")})
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// ResendERPMessage POST /api/erp/messages/:id/resend — sends one message
// again, now. One without an answer goes out only because the caller has
// checked that the ERP does not have it. 502: the ERP was not reached.
func (h *MESHandler) ResendERPMessage(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	m, err := h.Store.ResendMessage(c.Request.Context(), org, id)
	details := map[string]interface{}{"message_id": id}
	if m != nil {
		details["order"], details["status"] = m.OrderCode, m.Status
	}
	var away *mes.UnavailableError
	if errors.As(err, &away) {
		mesAudit(c, h, "mes.erp.resend", details)
		c.JSON(http.StatusBadGateway, gin.H{"error": away.Msg})
		return
	}
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.erp.resend", details)
	c.JSON(http.StatusOK, m)
}

// SettleERPMessage POST /api/erp/messages/:id/settle {external_id, note} —
// the message was settled in the ERP by hand: it counts as told and is not
// sent again.
func (h *MESHandler) SettleERPMessage(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in struct {
		ExternalID string `json:"external_id"`
		Note       string `json:"note"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	m, err := h.Store.HandleMessage(c.Request.Context(), org, id, in.ExternalID, in.Note, mesUser(c))
	if err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.erp.settle", map[string]interface{}{"message_id": id, "order": m.OrderCode, "external_id": m.ExternalID, "note": m.Note})
	c.JSON(http.StatusOK, m)
}

// ERPImportErrors GET /api/erp/import-errors?connector_id= — the ERP's
// records that did not become an order, and why.
func (h *MESHandler) ERPImportErrors(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Store.ERPImportErrors(c.Request.Context(), org, intQuery(c, "connector_id"))
	if err != nil {
		mesError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// DismissERPImportError DELETE /api/erp/import-errors/:id.
func (h *MESHandler) DismissERPImportError(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DismissImportError(c.Request.Context(), org, id); err != nil {
		mesError(c, err)
		return
	}
	mesAudit(c, h, "mes.erp.dismiss", map[string]interface{}{"import_error_id": id})
	c.Status(http.StatusNoContent)
}

// TestERPConnector POST /api/erp/connectors/:id/test — tries the login and
// the first page of orders; nothing is imported, nothing is booked.
func (h *MESHandler) TestERPConnector(c *gin.Context) {
	org, cn, ok := h.connector(c)
	if !ok {
		return
	}
	res := h.Store.TestConnection(c.Request.Context(), org, cn)
	mesAudit(c, h, "mes.erp.test", map[string]interface{}{"connector_id": cn.ID, "ok": res.OK})
	c.JSON(http.StatusOK, res)
}
