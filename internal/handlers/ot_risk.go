package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/otrisk"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// OTRiskHandler serves the risk assessment of the Sicurezza OT pack under
// /api/ot-risk (docs/modules/OT_RISK.md). Who writes is the inventory's rule; the
// acceptance of a risk is a person's, in their own session: an electronic
// signature when the esignature module asks for one, an approval
// otherwise; never the MCP server or an API key.
type OTRiskHandler struct {
	*OTAssetsHandler
	Risk *otrisk.Store
}

func (h *OTRiskHandler) failRisk(c *gin.Context, err error) {
	if errors.Is(err, otrisk.ErrForbidden) {
		c.JSON(http.StatusForbidden, gin.H{"error": "only an administrator or an assessor assigned to this organization may do this", "code": "ot_read_only"})
		return
	}
	storeError(c, err, otrisk.ErrNotFound, otrisk.IsValidation)
}

func (h *OTRiskHandler) riskID(c *gin.Context) (int, int64, *otrisk.Actor, bool) {
	org, a, ok := h.ctx(c)
	if !ok {
		return 0, 0, nil, false
	}
	id, ok := id64(c, "rid")
	return org, id, a, ok
}

// Settings GET /api/ot-risk/settings: the scales.
func (h *OTRiskHandler) Settings(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	s, err := h.Risk.Settings(c.Request.Context(), org)
	if err != nil {
		h.failRisk(c, err)
		return
	}
	c.JSON(http.StatusOK, s)
}

// SaveSettings PUT /api/ot-risk/settings.
func (h *OTRiskHandler) SaveSettings(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in otrisk.Scales
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	s, err := h.Risk.SaveSettings(c.Request.Context(), org, &in, a)
	if err != nil {
		h.failRisk(c, err)
		return
	}
	h.audit(c, "ot_risk.settings", map[string]interface{}{"org_id": org, "tolerable": s.Tolerable})
	c.JSON(http.StatusOK, s)
}

// Threats GET /api/ot-risk/threats.
func (h *OTRiskHandler) Threats(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Risk.Threats(c.Request.Context(), org)
	if err != nil {
		h.failRisk(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveThreat POST /api/ot-risk/threats, PUT /api/ot-risk/threats/:tid.
func (h *OTRiskHandler) SaveThreat(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var id int64
	if c.Param("tid") != "" {
		if id, ok = id64(c, "tid"); !ok {
			return
		}
	}
	var in otrisk.ThreatInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	t, err := h.Risk.SaveThreat(c.Request.Context(), org, id, &in, a)
	if err != nil {
		h.failRisk(c, err)
		return
	}
	h.audit(c, "ot_risk.threat.save", map[string]interface{}{"org_id": org, "key": t.Key})
	if id == 0 {
		c.JSON(http.StatusCreated, t)
		return
	}
	c.JSON(http.StatusOK, t)
}

// DeleteThreat DELETE /api/ot-risk/threats/:tid.
func (h *OTRiskHandler) DeleteThreat(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	id, ok := id64(c, "tid")
	if !ok {
		return
	}
	if err := h.Risk.DeleteThreat(c.Request.Context(), org, id, a); err != nil {
		h.failRisk(c, err)
		return
	}
	h.audit(c, "ot_risk.threat.delete", map[string]interface{}{"org_id": org, "threat_id": id})
	c.Status(http.StatusNoContent)
}

// List GET /api/ot-risk/risks?zone_id=&conduit_id=&band=&status=&q=: the register.
func (h *OTRiskHandler) List(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Risk.List(c.Request.Context(), org, &otrisk.Filter{ZoneID: qInt64(c, "zone_id"), ConduitID: qInt64(c, "conduit_id"),
		Band: c.Query("band"), Status: c.Query("status"), Q: c.Query("q")})
	if err != nil {
		h.failRisk(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"risks": list, "summary": otrisk.Summarize(list), "writer": a.Writer})
}

// Get GET /api/ot-risk/risks/:rid.
func (h *OTRiskHandler) Get(c *gin.Context) {
	org, id, _, ok := h.riskID(c)
	if !ok {
		return
	}
	r, err := h.Risk.Get(c.Request.Context(), org, id)
	if err != nil {
		h.failRisk(c, err)
		return
	}
	c.JSON(http.StatusOK, r)
}

// Save POST /api/ot-risk/risks, PUT /api/ot-risk/risks/:rid.
func (h *OTRiskHandler) Save(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in otrisk.Input
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	var r *otrisk.Risk
	var err error
	created := c.Param("rid") == ""
	if created {
		r, err = h.Risk.Create(c.Request.Context(), org, &in, a)
	} else {
		id, ok := id64(c, "rid")
		if !ok {
			return
		}
		r, err = h.Risk.Update(c.Request.Context(), org, id, &in, a)
	}
	if err != nil {
		h.failRisk(c, err)
		return
	}
	h.audit(c, "ot_risk.save", map[string]interface{}{"org_id": org, "risk_id": r.ID, "number": r.Number, "inherent": r.Result.Inherent,
		"residual": r.Result.Residual})
	if created {
		c.JSON(http.StatusCreated, r)
		return
	}
	c.JSON(http.StatusOK, r)
}

// Delete DELETE /api/ot-risk/risks/:rid.
func (h *OTRiskHandler) Delete(c *gin.Context) {
	org, id, a, ok := h.riskID(c)
	if !ok {
		return
	}
	if err := h.Risk.Delete(c.Request.Context(), org, id, a); err != nil {
		h.failRisk(c, err)
		return
	}
	h.audit(c, "ot_risk.delete", map[string]interface{}{"org_id": org, "risk_id": id})
	c.Status(http.StatusNoContent)
}

// Accept POST /api/ot-risk/risks/:rid/accept {note, until, signature?}:
// the acceptance of the residual risk as it is now. With the Compliance
// pack's esignature module on, an electronic signature (ot_risk.accept,
// required by default; 428 until the request carries one); otherwise an
// approval by the caller. Only a person accepts a risk.
func (h *OTRiskHandler) Accept(c *gin.Context) {
	org, id, a, ok := h.riskID(c)
	if !ok {
		return
	}
	if !a.Writer {
		h.failRisk(c, otrisk.ErrForbidden)
		return
	}
	if !esign.Interactive(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "a risk is accepted by a person in their own session, not by an agent or an API key",
			"code": esign.CodeNotInteractive})
		return
	}
	var in struct {
		Note  string `json:"note"`
		Until string `json:"until"`
	}
	_ = c.ShouldBindJSON(&in)
	ctx := c.Request.Context()
	rid := strconv.FormatInt(id, 10)
	content, _, err := esign.Record(ctx, h.Risk.DB, org, otrisk.RecordType, rid)
	if err != nil {
		if errors.Is(err, esign.ErrNotFound) {
			h.failRisk(c, otrisk.ErrNotFound)
			return
		}
		h.failRisk(c, err)
		return
	}
	ap := otrisk.Approval{Kind: "approval", By: a.Username, Name: a.Name, Note: strings.TrimSpace(in.Note)}
	sig, ok := signatureGate(c, org, &esign.Target{Action: otrisk.ActionAccept, RecordType: otrisk.RecordType, RecordID: rid, Content: content})
	if !ok {
		return
	}
	if sig != nil {
		ap.Kind, ap.SignatureID, ap.Name, ap.Meaning = "signature", &sig.ID, sig.PrintedName, sig.Meaning
		if sig.Reason != "" && ap.Note == "" {
			ap.Note = sig.Reason
		}
	}
	r, err := h.Risk.Accept(ctx, org, id, &ap, in.Until, a)
	if err != nil {
		h.failRisk(c, err)
		return
	}
	h.audit(c, "ot_risk.accept", map[string]interface{}{"org_id": org, "risk_id": id, "residual": r.Result.Residual, "kind": ap.Kind})
	c.JSON(http.StatusOK, r)
}

// Revoke POST /api/ot-risk/risks/:rid/revoke: withdraw an acceptance.
func (h *OTRiskHandler) Revoke(c *gin.Context) {
	org, id, a, ok := h.riskID(c)
	if !ok {
		return
	}
	r, err := h.Risk.Revoke(c.Request.Context(), org, id, a)
	if err != nil {
		h.failRisk(c, err)
		return
	}
	h.audit(c, "ot_risk.revoke", map[string]interface{}{"org_id": org, "risk_id": id})
	c.JSON(http.StatusOK, r)
}

// AddAction POST /api/ot-risk/risks/:rid/actions {title, description, owner_id, due_at}.
func (h *OTRiskHandler) AddAction(c *gin.Context) {
	org, id, a, ok := h.riskID(c)
	if !ok {
		return
	}
	var in otrisk.ActionInput
	_ = c.ShouldBindJSON(&in)
	aid, err := h.Risk.AddAction(c.Request.Context(), org, id, &in, a)
	if err != nil {
		h.failRisk(c, err)
		return
	}
	h.audit(c, "ot_risk.action", map[string]interface{}{"org_id": org, "risk_id": id, "action_id": aid})
	c.JSON(http.StatusCreated, gin.H{"id": aid})
}

// Options GET /api/ot-risk/countermeasure-options?zone_id=&conduit_id=&lang=.
func (h *OTRiskHandler) Options(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Risk.Options(c.Request.Context(), org, qInt64(c, "zone_id"), qInt64(c, "conduit_id"), langOf(c, "it"))
	if err != nil {
		h.failRisk(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// HeatMap GET /api/ot-risk/heatmap?zone_id=: inherent and residual.
func (h *OTRiskHandler) HeatMap(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	sc, err := h.Risk.Settings(ctx, org)
	if err != nil {
		h.failRisk(c, err)
		return
	}
	list, err := h.Risk.List(ctx, org, &otrisk.Filter{ZoneID: qInt64(c, "zone_id")})
	if err != nil {
		h.failRisk(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"inherent": otrisk.HeatMap(sc, list, false), "residual": otrisk.HeatMap(sc, list, true), "bands": sc.Bands,
		"tolerable": sc.Tolerable})
}

// SL GET /api/ot-risk/sl?lang=: the SL-T each zone's risks call for.
func (h *OTRiskHandler) SL(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Risk.SLSuggestions(c.Request.Context(), org, langOf(c, "it"))
	if err != nil {
		h.failRisk(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// ApplySL POST /api/ot-risk/sl/:zid/apply: set the zone's SL-T to the suggested one.
func (h *OTRiskHandler) ApplySL(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	zid, ok := id64(c, "zid")
	if !ok {
		return
	}
	z, err := h.Risk.ApplySL(c.Request.Context(), org, zid, a)
	if err != nil {
		h.failRisk(c, err)
		return
	}
	h.audit(c, "ot_risk.apply_sl", map[string]interface{}{"org_id": org, "zone_id": zid, "sl_target": z.SLTarget})
	c.JSON(http.StatusOK, z)
}

// Reviews GET /api/ot-risk/reviews: the trend (with the register now as
// the last point).
func (h *OTRiskHandler) Reviews(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	list, err := h.Risk.Reviews(ctx, org)
	if err != nil {
		h.failRisk(c, err)
		return
	}
	cur, err := h.Risk.List(ctx, org, &otrisk.Filter{})
	if err != nil {
		h.failRisk(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"reviews": list, "current": otrisk.Summarize(cur)})
}

// Review GET /api/ot-risk/reviews/:vid.
func (h *OTRiskHandler) Review(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	id, ok := id64(c, "vid")
	if !ok {
		return
	}
	r, err := h.Risk.Review(c.Request.Context(), org, id)
	if err != nil {
		h.failRisk(c, err)
		return
	}
	c.JSON(http.StatusOK, r)
}

// CreateReview POST /api/ot-risk/reviews {title, note}: freeze the register.
func (h *OTRiskHandler) CreateReview(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in struct {
		Title string `json:"title"`
		Note  string `json:"note"`
	}
	_ = c.ShouldBindJSON(&in)
	r, err := h.Risk.CreateReview(c.Request.Context(), org, in.Title, in.Note, a)
	if err != nil {
		h.failRisk(c, err)
		return
	}
	h.audit(c, "ot_risk.review", map[string]interface{}{"org_id": org, "review_id": r.ID})
	c.JSON(http.StatusCreated, r)
}

func (h *OTRiskHandler) generate(c *gin.Context, org int, lang string, formats []string) (*reports.Generated, error) {
	d := reports.ShippedTemplates[otrisk.TemplateRisk]
	def := d
	def.Language = lang
	def.Title = map[string]string{"it": "Analisi del rischio OT (IEC 62443-3-2)", "en": "OT risk assessment (IEC 62443-3-2)"}[lang]
	def.Sections = make([]reports.Section, len(d.Sections))
	copy(def.Sections, d.Sections)
	titles := map[string][2]string{otrisk.SectionHeatMap: {"Mappa di calore e SL-T", "Heat map and SL-T"},
		otrisk.SectionRegister: {"Registro dei rischi", "Risk register"}}
	for i := range def.Sections {
		if t, ok := titles[def.Sections[i].Type]; ok {
			def.Sections[i].Title = t[0]
			if lang == "en" {
				def.Sections[i].Title = t[1]
			}
		}
	}
	ctx := c.Request.Context()
	svc := h.svc()
	loc, err := svc.Zone(ctx, org, "", &def)
	if err != nil {
		loc = time.UTC
	}
	to := time.Now()
	return svc.Generate(ctx, org, &def, reports.PeriodCustom, to.Add(-time.Hour), to, loc, formats)
}

// Report GET /api/ot-risk/report.pdf?lang=it|en&format=pdf|xlsx: the heat
// map with the SL-T and the register (template ot-risk-assessment).
func (h *OTRiskHandler) Report(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	format := c.DefaultQuery("format", "pdf")
	if format != "pdf" && format != "xlsx" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "format: pdf or xlsx"})
		return
	}
	g, err := h.generate(c, org, langOf(c, "it"), []string{format})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the report could not be generated"})
		return
	}
	sendReportFile(c, "ot-risk."+format, format, g.Files[format])
}

// ArchiveReport POST /api/ot-risk/report {lang, formats}: into the report
// archive with a signed link (what the CLI and the MCP server hand on).
func (h *OTRiskHandler) ArchiveReport(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in struct {
		Lang    string   `json:"lang"`
		Formats []string `json:"formats"`
	}
	_ = c.ShouldBindJSON(&in)
	if in.Lang != "en" {
		in.Lang = "it"
	}
	if len(in.Formats) == 0 {
		in.Formats = []string{"pdf"}
	}
	for _, f := range in.Formats {
		if f != "pdf" && f != "xlsx" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "formats: pdf, xlsx"})
			return
		}
	}
	g, err := h.generate(c, org, in.Lang, in.Formats)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the report could not be generated"})
		return
	}
	ctx := c.Request.Context()
	svc := h.svc()
	aid, err := svc.ArchiveRecord(ctx, org, g.Doc.Title, g.Doc.From, g.Doc.To, g, a.Username)
	if err != nil {
		h.failRisk(c, err)
		return
	}
	links := map[string]string{}
	sizes := map[string]int{}
	for f, data := range g.Files {
		sizes[f] = len(data)
		if path, _, err := svc.Link(ctx, org, aid, f, 24*time.Hour); err == nil {
			links[f] = path
		}
	}
	h.audit(c, "report.generate", map[string]interface{}{"org_id": org, "template": otrisk.TemplateRisk, "archive_id": aid})
	c.JSON(http.StatusCreated, gin.H{"archive_id": aid, "language": in.Lang, "files": sizes, "links": links,
		"download": fmt.Sprintf("/api/reports/archive/%d/files/{format}", aid)})
}
