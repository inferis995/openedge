package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/haccp"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// HACCPHandler serves /api/haccp (the haccp module of the Compliance pack).
type HACCPHandler struct {
	Store *haccp.Store
}

func haccpError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, haccp.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	case errors.Is(err, haccp.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, haccp.ErrConflict):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}

func (h *HACCPHandler) audit(c *gin.Context, action string, details map[string]interface{}) {
	audit.Log(c, h.Store.DB, audit.Entry{Action: action, Success: true, Details: details})
}

// Status GET /api/haccp/status: every point now, and the deviations
// waiting for a corrective action.
func (h *HACCPHandler) Status(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	st, err := h.Store.Status(c.Request.Context(), org)
	if err != nil {
		haccpError(c, err)
		return
	}
	pending, err := h.Store.Deviations(c.Request.Context(), org, &haccp.DeviationFilter{Status: "open", Limit: 200})
	if err != nil {
		haccpError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"points": st, "actions_required": pending,
		"esignature": Signatures != nil && Signatures.Enabled(c.Request.Context(), org)})
}

// CCPs GET /api/haccp/ccps.
func (h *HACCPHandler) CCPs(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Store.CCPs(c.Request.Context(), org)
	if err != nil {
		haccpError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetCCP GET /api/haccp/ccps/:id.
func (h *HACCPHandler) GetCCP(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	p, err := h.Store.GetCCP(c.Request.Context(), org, int(id))
	if err != nil {
		haccpError(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

// SaveCCP POST /api/haccp/ccps, PUT /api/haccp/ccps/:id (administrators).
func (h *HACCPHandler) SaveCCP(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var p haccp.CCP
	if err := c.ShouldBindJSON(&p); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	status := http.StatusCreated
	p.ID = 0
	if c.Param("id") != "" {
		id, ok := idParam(c, "id")
		if !ok {
			return
		}
		p.ID, status = int(id), http.StatusOK
	}
	if err := h.Store.SaveCCP(c.Request.Context(), org, &p, mesUser(c)); err != nil {
		haccpError(c, err)
		return
	}
	saved, err := h.Store.GetCCP(c.Request.Context(), org, p.ID)
	if err != nil {
		haccpError(c, err)
		return
	}
	c.JSON(status, saved)
}

// DeleteCCP DELETE /api/haccp/ccps/:id (administrators).
func (h *HACCPHandler) DeleteCCP(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteCCP(c.Request.Context(), org, int(id)); err != nil {
		haccpError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Reading POST /api/haccp/ccps/:id/readings {"value": 3.5, "note": ""}: a
// reading taken by hand (the mobile form).
func (h *HACCPHandler) Reading(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		Value *float64 `json:"value"`
		Note  string   `json:"note"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Value == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": `body: {"value": 3.5, "note": "…"}`})
		return
	}
	rec, dev, err := h.Store.ManualReading(c.Request.Context(), org, int(id), *body.Value, mesUser(c), body.Note)
	if err != nil {
		haccpError(c, err)
		return
	}
	h.audit(c, "haccp.reading", map[string]interface{}{"org_id": org, "ccp_id": id, "record_id": rec.ID, "value": rec.Value, "within": rec.Within})
	c.JSON(http.StatusCreated, gin.H{"record": rec, "deviation": dev})
}

// Records GET /api/haccp/records?ccp_id=&from=&to=.
func (h *HACCPHandler) Records(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	from, to, ok := periodQuery(c, 7*24*time.Hour)
	if !ok {
		return
	}
	list, err := h.Store.Records(c.Request.Context(), org, &haccp.RecordFilter{CCPID: intQuery(c, "ccp_id"), From: from, To: to, Limit: intQuery(c, "limit")})
	if err != nil {
		haccpError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// Gaps GET /api/haccp/gaps?from=&to=: spans longer than each point's
// monitoring frequency without a record.
func (h *HACCPHandler) Gaps(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	from, to, ok := periodQuery(c, 24*time.Hour)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	ccps, err := h.Store.CCPs(ctx, org)
	if err != nil {
		haccpError(c, err)
		return
	}
	recs, err := h.Store.Records(ctx, org, &haccp.RecordFilter{From: from, To: to, Limit: 5000})
	if err != nil {
		haccpError(c, err)
		return
	}
	times := map[int][]time.Time{}
	for i := range recs {
		times[recs[i].CCPID] = append(times[recs[i].CCPID], recs[i].At)
	}
	if now := time.Now(); to.After(now) {
		to = now
	}
	out := []haccp.Gap{}
	for i := range ccps {
		if p := &ccps[i]; p.Enabled {
			out = append(out, haccp.Gaps(p.ID, times[p.ID], time.Duration(p.IntervalMinutes)*time.Minute, from, to)...)
		}
	}
	c.JSON(http.StatusOK, out)
}

// Deviations GET /api/haccp/deviations?status=&ccp_id=.
func (h *HACCPHandler) Deviations(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Store.Deviations(c.Request.Context(), org, &haccp.DeviationFilter{Status: c.Query("status"), CCPID: intQuery(c, "ccp_id"), Limit: intQuery(c, "limit")})
	if err != nil {
		haccpError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetDeviation GET /api/haccp/deviations/:id.
func (h *HACCPHandler) GetDeviation(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	d, err := h.Store.GetDeviation(c.Request.Context(), org, id)
	if err != nil {
		haccpError(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

// CorrectiveAction POST /api/haccp/deviations/:id/corrective-action
// {"action_taken", "product_disposition", "disposition_note", "signature"}:
// what was done, by whom, and what became of the product; signed when the
// organization uses electronic signatures.
func (h *HACCPHandler) CorrectiveAction(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in haccp.ActionInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := in.Validate(); err != nil {
		haccpError(c, err)
		return
	}
	ctx := c.Request.Context()
	d, err := h.Store.GetDeviation(ctx, org, id)
	if err != nil {
		haccpError(c, err)
		return
	}
	if d.Status == "closed" {
		c.JSON(http.StatusConflict, gin.H{"error": "the deviation is closed"})
		return
	}
	sig, ok := signatureGate(c, org, &esign.Target{Action: esign.ActionHACCPCorrective, RecordType: "haccp_deviation",
		RecordID: strconv.FormatInt(d.ID, 10), Content: haccp.ActionContent(d, &in)})
	if !ok {
		return
	}
	var sigID *int64
	name := ""
	if sig != nil {
		sigID, name = &sig.ID, sig.PrintedName
	}
	if name == "" {
		uid, _ := middleware.GetUserID(c)
		_ = h.Store.DB.QueryRowContext(ctx, `SELECT COALESCE(full_name, '') FROM users WHERE id = $1`, uid).Scan(&name)
	}
	a, err := h.Store.RecordAction(ctx, org, d, &in, mesUser(c), name, sigID)
	if err != nil {
		haccpError(c, err)
		return
	}
	h.audit(c, "haccp.corrective_action", map[string]interface{}{"org_id": org, "deviation_id": d.ID, "action_id": a.ID,
		"product_disposition": a.ProductDisposition, "signature_id": sigID})
	d, _ = h.Store.GetDeviation(ctx, org, d.ID)
	c.JSON(http.StatusCreated, gin.H{"action": a, "deviation": d, "signature": sig})
}

// Verifications GET /api/haccp/verifications?ccp_id=&from=&to=.
func (h *HACCPHandler) Verifications(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	from, to, ok := periodQuery(c, 90*24*time.Hour)
	if !ok {
		return
	}
	list, err := h.Store.Verifications(c.Request.Context(), org, intQuery(c, "ccp_id"), from, to)
	if err != nil {
		haccpError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// AddVerification POST /api/haccp/verifications {"ccp_id", "kind", "result", "note"}.
func (h *HACCPHandler) AddVerification(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var v haccp.Verification
	if err := c.ShouldBindJSON(&v); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	v.VerifiedBy = mesUser(c)
	if err := h.Store.AddVerification(c.Request.Context(), org, &v); err != nil {
		haccpError(c, err)
		return
	}
	h.audit(c, "haccp.verification", map[string]interface{}{"org_id": org, "ccp_id": v.CCPID, "verification_id": v.ID, "result": v.Result})
	c.JSON(http.StatusCreated, v)
}
