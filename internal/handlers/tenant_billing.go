package handlers

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
	"github.com/ralph/industrial-edge-middleware/internal/tenantbilling"
)

// TenantBillingHandler serves /api/tenant-billing (module tenant_billing,
// docs/modules/TENANT_BILLING.md): tenants, units, the meters' billing
// options and readings, allocation rules, tariffs and statements. Reading
// and previewing are every member's; changing the set-up, generating,
// issuing and correcting statements are the administrators'.
type TenantBillingHandler struct {
	Service *tenantbilling.Service
}

func (h *TenantBillingHandler) store() *tenantbilling.Store { return h.Service.Store }

func (h *TenantBillingHandler) fail(c *gin.Context, err error) {
	if errors.Is(err, tenantbilling.ErrLocked) {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "statement_locked"})
		return
	}
	storeError(c, err, tenantbilling.ErrNotFound, tenantbilling.IsValidation)
}

func (h *TenantBillingHandler) audit(c *gin.Context, action string, details map[string]interface{}) {
	audit.Log(c, h.store().DB, audit.Entry{Action: action, Success: true, Details: details})
}

// Meta GET /api/tenant-billing/meta: the utilities, methods, cycles.
func (h *TenantBillingHandler) Meta(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"utilities": tenantbilling.Utilities,
		"methods":   []string{tenantbilling.MethodShares, tenantbilling.MethodArea, tenantbilling.MethodConsumption},
		"cycles":    []string{tenantbilling.CycleMonthly, tenantbilling.CycleBimonthly, tenantbilling.CycleQuarterly, tenantbilling.CycleCustom},
		"calendars": reports.Presets})
}

// bindSave reads a create or replace request: the body into v and, on a
// PUT …/:id, the id into *id (0 on a POST). false: the answer is sent.
func bindSave(c *gin.Context, v interface{}, id *int) bool {
	if err := c.ShouldBindJSON(v); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return false
	}
	*id = 0
	if c.Param("id") == "" {
		return true
	}
	n, ok := intParam(c, "id")
	*id = n
	return ok
}

// ---- tenants and units ------------------------------------------------------

// ListTenants GET /api/tenant-billing/tenants?site_id=.
func (h *TenantBillingHandler) ListTenants(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.store().ListTenants(c.Request.Context(), org, queryInt(c, "site_id"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveTenant POST /api/tenant-billing/tenants and PUT …/:id.
func (h *TenantBillingHandler) SaveTenant(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var t tenantbilling.Tenant
	if !bindSave(c, &t, &t.ID) {
		return
	}
	out, err := h.store().SaveTenant(c.Request.Context(), org, &t)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "tenant_billing.tenant.save", map[string]interface{}{"org_id": org, "tenant_id": out.ID, "name": out.Name})
	c.JSON(http.StatusOK, out)
}

// DeleteTenant DELETE /api/tenant-billing/tenants/:id (refused once billed).
func (h *TenantBillingHandler) DeleteTenant(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.store().DeleteTenant(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "tenant_billing.tenant.delete", map[string]interface{}{"org_id": org, "tenant_id": id})
	c.Status(http.StatusNoContent)
}

// ListUnits GET /api/tenant-billing/units?site_id=.
func (h *TenantBillingHandler) ListUnits(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.store().ListUnits(c.Request.Context(), org, queryInt(c, "site_id"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveUnit POST /api/tenant-billing/units and PUT …/:id.
func (h *TenantBillingHandler) SaveUnit(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var u tenantbilling.Unit
	if !bindSave(c, &u, &u.ID) {
		return
	}
	out, err := h.store().SaveUnit(c.Request.Context(), org, &u)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// DeleteUnit DELETE /api/tenant-billing/units/:id.
func (h *TenantBillingHandler) DeleteUnit(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.store().DeleteUnit(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ---- meters and readings -----------------------------------------------------

// ListMeters GET /api/tenant-billing/meters?site_id=: the Energia pack's
// meters with their billing options.
func (h *TenantBillingHandler) ListMeters(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.store().ListMeters(c.Request.Context(), org, queryInt(c, "site_id"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveMeter PUT /api/tenant-billing/meters/:id: a meter's utility and
// rollover value.
func (h *TenantBillingHandler) SaveMeter(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	var o tenantbilling.MeterOptions
	if err := c.ShouldBindJSON(&o); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	o.MeterID = id
	if err := h.store().SaveMeterOptions(c.Request.Context(), org, &o); err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, o)
}

// ListReadings GET /api/tenant-billing/readings?meter_id=&from=&to=.
func (h *TenantBillingHandler) ListReadings(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	from, err1 := parseWhen(c.Query("from"), time.UTC)
	to, err2 := parseWhen(c.Query("to"), time.UTC)
	if err1 != nil || err2 != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "from and to are RFC 3339 or YYYY-MM-DD"})
		return
	}
	var f, t time.Time
	if from != nil {
		f = *from
	}
	if to != nil {
		t = *to
	}
	list, err := h.store().ListReadings(c.Request.Context(), org, queryInt(c, "meter_id"), f, t)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// AddReading POST /api/tenant-billing/readings: a manual reading, or one
// of the two readings of a meter replacement (replace_old, replace_new).
func (h *TenantBillingHandler) AddReading(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var r tenantbilling.ManualReading
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	r.By = username(c)
	out, err := h.store().AddReading(c.Request.Context(), org, &r)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "tenant_billing.reading.add", map[string]interface{}{"org_id": org, "meter_id": out.MeterID, "kind": out.Kind,
		"value": out.Value, "at": out.At})
	c.JSON(http.StatusOK, out)
}

// DeleteReading DELETE /api/tenant-billing/readings/:id.
func (h *TenantBillingHandler) DeleteReading(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.store().DeleteReading(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "tenant_billing.reading.delete", map[string]interface{}{"org_id": org, "reading_id": id})
	c.Status(http.StatusNoContent)
}

// ---- rules and tariffs --------------------------------------------------------

// ListRules GET /api/tenant-billing/rules?site_id=.
func (h *TenantBillingHandler) ListRules(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.store().ListRules(c.Request.Context(), org, queryInt(c, "site_id"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveRule POST /api/tenant-billing/rules and PUT …/:id.
func (h *TenantBillingHandler) SaveRule(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var r tenantbilling.Rule
	if !bindSave(c, &r, &r.ID) {
		return
	}
	out, err := h.store().SaveRule(c.Request.Context(), org, &r)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "tenant_billing.rule.save", map[string]interface{}{"org_id": org, "rule_id": out.ID, "name": out.Name, "method": out.Method})
	c.JSON(http.StatusOK, out)
}

// DeleteRule DELETE /api/tenant-billing/rules/:id.
func (h *TenantBillingHandler) DeleteRule(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.store().DeleteRule(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "tenant_billing.rule.delete", map[string]interface{}{"org_id": org, "rule_id": id})
	c.Status(http.StatusNoContent)
}

// ListTariffs GET /api/tenant-billing/tariffs.
func (h *TenantBillingHandler) ListTariffs(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.store().ListTariffs(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveTariff POST /api/tenant-billing/tariffs and PUT …/:id.
func (h *TenantBillingHandler) SaveTariff(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var t tenantbilling.Tariff
	if !bindSave(c, &t, &t.ID) {
		return
	}
	out, err := h.store().SaveTariff(c.Request.Context(), org, &t)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "tenant_billing.tariff.save", map[string]interface{}{"org_id": org, "tariff_id": out.ID, "name": out.Name})
	c.JSON(http.StatusOK, out)
}

// DeleteTariff DELETE /api/tenant-billing/tariffs/:id.
func (h *TenantBillingHandler) DeleteTariff(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.store().DeleteTariff(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "tenant_billing.tariff.delete", map[string]interface{}{"org_id": org, "tariff_id": id})
	c.Status(http.StatusNoContent)
}

// ---- statements -------------------------------------------------------------

func (h *TenantBillingHandler) bindPeriod(c *gin.Context) (*tenantbilling.ComputeRequest, bool) {
	var req tenantbilling.ComputeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return nil, false
	}
	if req.SiteID <= 0 || req.From == "" || req.To == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "site_id, from and to (YYYY-MM-DD, both included) are required"})
		return nil, false
	}
	req.By = username(c)
	return &req, true
}

// Preview POST /api/tenant-billing/preview: the statements a period would
// give, computed and not stored (any member).
func (h *TenantBillingHandler) Preview(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	req, ok := h.bindPeriod(c)
	if !ok {
		return
	}
	list, err := h.Service.Compute(c.Request.Context(), org, req)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// Generate POST /api/tenant-billing/statements/generate: the period's
// drafts, stored (a tenant whose statement is issued is skipped).
func (h *TenantBillingHandler) Generate(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	req, ok := h.bindPeriod(c)
	if !ok {
		return
	}
	list, skipped, err := h.Service.Generate(c.Request.Context(), org, req)
	if err != nil {
		h.fail(c, err)
		return
	}
	if skipped == nil {
		skipped = []string{}
	}
	h.audit(c, "tenant_billing.statements.generate", map[string]interface{}{"org_id": org, "site_id": req.SiteID, "from": req.From,
		"to": req.To, "drafts": len(list), "skipped": skipped})
	c.JSON(http.StatusOK, gin.H{"statements": list, "skipped_issued": skipped})
}

// statementFilter reads the filters. false: one is wrong, the answer is sent.
func statementFilter(c *gin.Context) (*tenantbilling.StatementFilter, bool) {
	f := &tenantbilling.StatementFilter{SiteID: queryInt(c, "site_id"), TenantID: queryInt(c, "tenant_id"), Status: c.Query("status"),
		Kind: c.Query("kind"), From: c.Query("from"), To: c.Query("to")}
	for name, v := range map[string]string{"from": f.From, "to": f.To} {
		if _, err := time.Parse(time.DateOnly, v); v != "" && err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": name + " must be a date, YYYY-MM-DD"})
			return nil, false
		}
	}
	return f, true
}

// ListStatements GET /api/tenant-billing/statements?site_id=&tenant_id=&status=&kind=&from=&to=.
func (h *TenantBillingHandler) ListStatements(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	f, ok := statementFilter(c)
	if !ok {
		return
	}
	list, err := h.store().ListStatements(c.Request.Context(), org, f)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// ExportCSV GET /api/tenant-billing/statements/export.csv: the statements
// for accounting (issued only unless status says otherwise), one row per
// VAT rate.
func (h *TenantBillingHandler) ExportCSV(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	f, ok := statementFilter(c)
	if !ok {
		return
	}
	if f.Status == "" {
		f.Status = tenantbilling.StatusIssued
	}
	list, err := h.store().ListStatements(c.Request.Context(), org, f)
	if err != nil {
		h.fail(c, err)
		return
	}
	var buf bytes.Buffer
	if err := tenantbilling.WriteCSV(&buf, list); err != nil {
		h.fail(c, err)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="rendiconti-inquilini.csv"`)
	c.Data(http.StatusOK, "text/csv; charset=utf-8", buf.Bytes())
}

// GetStatement GET /api/tenant-billing/statements/:id: with its notes.
func (h *TenantBillingHandler) GetStatement(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	st, err := h.store().GetStatement(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	notes, err := h.store().Notes(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"statement": st, "notes": notes})
}

// StatementPDF GET /api/tenant-billing/statements/:id/pdf?lang=it|en.
func (h *TenantBillingHandler) StatementPDF(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	st, err := h.store().GetStatement(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	lang := c.DefaultQuery("lang", "it")
	var orgName, siteName string
	_ = h.store().DB.QueryRowContext(ctx, `SELECT o.name, s.name FROM organizations o JOIN sites s ON s.org_id = o.id WHERE o.id = $1 AND s.id = $2`,
		org, st.SiteID).Scan(&orgName, &siteName)
	pdf, err := reports.RenderPDF(tenantbilling.Document(st, orgName, siteName, lang))
	if err != nil {
		h.fail(c, err)
		return
	}
	name := st.Number
	if name == "" {
		name = "bozza-" + strconv.Itoa(st.ID)
	}
	c.Header("Content-Disposition", `attachment; filename="rendiconto-`+name+`.pdf"`)
	c.Data(http.StatusOK, "application/pdf", pdf)
}

// Recompute POST /api/tenant-billing/statements/:id/recompute: a draft
// computed again (409 once issued).
func (h *TenantBillingHandler) Recompute(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	st, err := h.Service.Recompute(c.Request.Context(), org, id, username(c), c.DefaultQuery("lang", "it"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

// Issue POST /api/tenant-billing/statements/:id/issue: numbered and frozen.
func (h *TenantBillingHandler) Issue(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	st, err := h.store().Issue(c.Request.Context(), org, id, username(c), time.Now())
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "tenant_billing.statement.issue", map[string]interface{}{"org_id": org, "statement_id": id, "number": st.Number,
		"kind": st.Kind, "tenant_id": st.TenantID, "total": st.Totals.Total})
	c.JSON(http.StatusOK, st)
}

// Correct POST /api/tenant-billing/statements/:id/correct: the draft
// credit or debit note bringing an issued statement to what its period
// computes now, with hand adjustments.
func (h *TenantBillingHandler) Correct(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	var req tenantbilling.CorrectRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	note, err := h.Service.Correct(c.Request.Context(), org, id, &req, username(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "tenant_billing.statement.correct", map[string]interface{}{"org_id": org, "statement_id": id, "note_id": note.ID,
		"kind": note.Kind, "total": note.Totals.Total})
	c.JSON(http.StatusOK, note)
}

// DeleteStatement DELETE /api/tenant-billing/statements/:id: a draft only.
func (h *TenantBillingHandler) DeleteStatement(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.store().DeleteDraft(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
