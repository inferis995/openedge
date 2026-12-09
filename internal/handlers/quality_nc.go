// Package handlers — non-conformities and CAPA (module quality_nc,
// docs/modules/QUALITY_NC.md). The logic is in internal/qms.
package handlers

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/mesroles"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/pagecursor"
	"github.com/ralph/industrial-edge-middleware/internal/qms"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// QualityHandler serves /api/nc and /api/capa.
type QualityHandler struct {
	Store *qms.Store
	// Reports renders the 8D report (the report registry).
	Reports *reports.Service
}

func (h *QualityHandler) fail(c *gin.Context, err error) {
	if cfError(c, err) {
		return
	}
	var ce *qms.ConflictError
	switch {
	case errors.Is(err, qms.ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": "only a quality manager, an administrator or the record's owner may do this"})
	case errors.Is(err, qms.ErrTooLarge):
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "the file is over the organization's limit"})
	case errors.As(err, &ce):
		c.JSON(http.StatusConflict, gin.H{"error": ce.Msg, "id": ce.ID})
	default:
		storeError(c, err, qms.ErrNotFound, qms.IsValidation)
	}
}

func (h *QualityHandler) audit(c *gin.Context, action string, details map[string]interface{}) {
	audit.Log(c, h.Store.DB, audit.Entry{Action: action, Success: true, Details: details})
}

// isOrgAdmin: the caller is an administrator (of the organization, or the
// global one acting in it).
func isOrgAdmin(c *gin.Context) bool {
	v, _ := c.Get(middleware.UserKey)
	if m, ok := v.(jwt.MapClaims); ok {
		r, _ := m["role"].(string)
		return r == "admin"
	}
	return false
}

func userIDOf(c *gin.Context) int {
	id, _ := middleware.GetUserID(c)
	return id
}

// actor is the caller as the store knows them.
func (h *QualityHandler) actor(c *gin.Context, org int) qms.Actor {
	uid := userIDOf(c)
	return qms.Actor{Name: username(c), UserID: uid, CF: cfActor(c),
		Manager: mesroles.Has(c.Request.Context(), h.Store.DB, org, uid, mesroles.QualityManager, isOrgAdmin(c))}
}

func (h *QualityHandler) visible(c *gin.Context, org int, entity string, m map[string]interface{}) map[string]interface{} {
	if len(m) == 0 {
		return map[string]interface{}{}
	}
	defs, err := h.Store.Fields().Definitions(c.Request.Context(), org, entity, false)
	if err != nil {
		return map[string]interface{}{}
	}
	return customfields.Visible(defs, cfRole(c), m)
}

func id64(c *gin.Context, name string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(name), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid " + name})
		return 0, false
	}
	return id, true
}

// period reads from/to (RFC 3339 or a date); the last n days by default.
func qPeriod(c *gin.Context, days int) (time.Time, time.Time, bool) {
	parse := func(s string) (time.Time, error) {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t, nil
		}
		return time.ParseInLocation("2006-01-02", s, time.Local)
	}
	to := time.Now()
	from := to.AddDate(0, 0, -days)
	var err error
	if s := c.Query("from"); s != "" {
		if from, err = parse(s); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "from: RFC 3339 or YYYY-MM-DD"})
			return from, to, false
		}
	}
	if s := c.Query("to"); s != "" {
		if to, err = parse(s); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "to: RFC 3339 or YYYY-MM-DD"})
			return from, to, false
		}
		if len(s) == 10 {
			to = to.AddDate(0, 0, 1)
		}
	}
	if !to.After(from) || to.Sub(from) > 3*366*24*time.Hour {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the period: from before to, at most three years"})
		return from, to, false
	}
	return from, to, true
}

// ── settings, people, roles, catalog ─────────────────────────────────────

// Me GET /api/nc/me: what the caller may do.
func (h *QualityHandler) Me(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	a := h.actor(c, org)
	c.JSON(http.StatusOK, gin.H{"user_id": a.UserID, "manager": a.Manager, "admin": isOrgAdmin(c)})
}

// GetSettings GET /api/nc/settings.
func (h *QualityHandler) GetSettings(c *gin.Context) {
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

// PutSettings PUT /api/nc/settings.
func (h *QualityHandler) PutSettings(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	s := qms.DefaultSettings()
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.Store.PutSettings(c.Request.Context(), org, &s); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.settings", map[string]interface{}{"org_id": org})
	c.JSON(http.StatusOK, s)
}

// People GET /api/nc/people: the organization's users (owners).
func (h *QualityHandler) People(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	p, err := h.Store.People(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

// ListRoles GET /api/nc/managers: the quality managers.
func (h *QualityHandler) ListRoles(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := mesroles.List(c.Request.Context(), h.Store.DB, org, mesroles.QualityManager)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// AddRole POST /api/nc/managers {user_id}.
func (h *QualityHandler) AddRole(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var in struct {
		UserID int `json:"user_id"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	id, err := mesroles.Add(c.Request.Context(), h.Store.DB, org, in.UserID, mesroles.QualityManager, nil)
	if errors.Is(err, mesroles.ErrInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.manager.add", map[string]interface{}{"org_id": org, "user_id": in.UserID})
	c.JSON(http.StatusCreated, gin.H{"id": id})
}

// DeleteRole DELETE /api/nc/managers/:id.
func (h *QualityHandler) DeleteRole(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	found, err := mesroles.Remove(c.Request.Context(), h.Store.DB, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	if !found {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	h.audit(c, "quality.manager.remove", map[string]interface{}{"org_id": org, "id": id})
	c.Status(http.StatusNoContent)
}

// ListDefects GET /api/nc/defects?all=1.
func (h *QualityHandler) ListDefects(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.ListDefects(c.Request.Context(), org, c.Query("all") == "1")
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *QualityHandler) manager(c *gin.Context, org int) bool {
	if !h.actor(c, org).Manager {
		h.fail(c, qms.ErrForbidden)
		return false
	}
	return true
}

// SaveDefect POST /api/nc/defects, PUT /api/nc/defects/:id.
func (h *QualityHandler) SaveDefect(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok || !h.manager(c, org) {
		return
	}
	id := 0
	if c.Param("id") != "" {
		if id, ok = intParam(c, "id"); !ok {
			return
		}
	}
	var d qms.Defect
	if err := c.ShouldBindJSON(&d); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	out, err := h.Store.SaveDefect(c.Request.Context(), org, id, &d)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.defect.save", map[string]interface{}{"org_id": org, "defect_id": out.ID, "code": out.Code})
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, out)
}

// DeleteDefect DELETE /api/nc/defects/:id (a code in use is deactivated).
func (h *QualityHandler) DeleteDefect(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok || !h.manager(c, org) {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	deactivated, err := h.Store.DeleteDefect(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.defect.delete", map[string]interface{}{"org_id": org, "defect_id": id, "deactivated": deactivated})
	c.JSON(http.StatusOK, gin.H{"deactivated": deactivated})
}

// SeedDefects POST /api/nc/defects/seed.
func (h *QualityHandler) SeedDefects(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok || !h.manager(c, org) {
		return
	}
	n, err := h.Store.SeedDefects(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.defect.seed", map[string]interface{}{"org_id": org, "added": n})
	c.JSON(http.StatusOK, gin.H{"added": n})
}

// ── non-conformities ─────────────────────────────────────────────────────

func splitList(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func (h *QualityHandler) redactNC(c *gin.Context, org int, n *qms.NC) {
	if n != nil {
		n.Custom = h.visible(c, org, qms.EntityNC, n.Custom)
	}
}

// ListNC GET /api/nc?status=&source=&severity=&asset_id=&lot_id=&order_id=&mine=1&overdue=1&q=&from=&to=.
func (h *QualityHandler) ListNC(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	f := &qms.NCFilter{Status: splitList(c.Query("status")), Source: c.Query("source"), Severity: c.Query("severity"),
		Article: c.Query("article"), Supplier: c.Query("supplier"), Overdue: c.Query("overdue") == "1",
		Custom: cfQuery(c, ""), Role: cfRole(c), Cursor: c.Query("cursor")}
	f.Query = c.Query("q")
	f.AssetID, _ = strconv.Atoi(c.Query("asset_id"))
	f.LotID, _ = strconv.ParseInt(c.Query("lot_id"), 10, 64)
	f.OrderID, _ = strconv.ParseInt(c.Query("order_id"), 10, 64)
	f.Limit, _ = strconv.Atoi(c.Query("limit"))
	if c.Query("mine") == "1" {
		f.OwnerID = userIDOf(c)
		if f.OwnerID == 0 {
			f.OwnerID = -1
		}
	}
	if c.Query("from") != "" || c.Query("to") != "" {
		from, to, ok := qPeriod(c, 30)
		if !ok {
			return
		}
		f.From, f.To = from, to
	}
	list, err := h.Store.ListNC(c.Request.Context(), org, f)
	if err != nil {
		h.fail(c, err)
		return
	}
	for i := range list {
		h.redactNC(c, org, &list[i])
	}
	if n := len(list); n > 0 && n == pageLimit(f.Limit, 500, 2000) && f.Custom.Sort == "" {
		setNextCursor(c, pagecursor.Encode(list[n-1].CreatedAt, list[n-1].ID))
	}
	c.JSON(http.StatusOK, list)
}

// GetNC GET /api/nc/:id.
func (h *QualityHandler) GetNC(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	n, err := h.Store.GetNC(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.redactNC(c, org, n)
	c.JSON(http.StatusOK, n)
}

// CreateNC POST /api/nc: any member reports an NC.
func (h *QualityHandler) CreateNC(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var in qms.NCInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	a := h.actor(c, org)
	if !a.Manager && (in.OwnerID != nil || in.DueAt != nil) {
		// An operator reports; the quality managers assign.
		in.OwnerID, in.DueAt = nil, nil
	}
	n, err := h.Store.CreateNC(c.Request.Context(), org, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.nc.create", map[string]interface{}{"org_id": org, "nc_id": n.ID, "number": n.Number, "source": n.Source})
	h.redactNC(c, org, n)
	c.JSON(http.StatusCreated, n)
}

// UpdateNC PUT /api/nc/:id: the quality managers, the owner, or whoever
// opened it while it is open.
func (h *QualityHandler) UpdateNC(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	var in qms.NCInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	a := h.actor(c, org)
	if !a.Manager {
		cur, err := h.Store.GetNC(ctx, org, id)
		if err != nil {
			h.fail(c, err)
			return
		}
		owner := cur.OwnerID != nil && *cur.OwnerID == a.UserID
		reporter := cur.Status == qms.StatusOpen && cur.CreatedBy == a.Name
		if !owner && !reporter {
			h.fail(c, qms.ErrForbidden)
			return
		}
	}
	n, err := h.Store.UpdateNC(ctx, org, id, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.nc.update", map[string]interface{}{"org_id": org, "nc_id": id})
	h.redactNC(c, org, n)
	c.JSON(http.StatusOK, n)
}

// DeleteNC DELETE /api/nc/:id (administrators: one opened by mistake).
func (h *QualityHandler) DeleteNC(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteNC(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.nc.delete", map[string]interface{}{"org_id": org, "nc_id": id})
	c.Status(http.StatusNoContent)
}

// Disposition PUT /api/nc/:id/disposition {lines, note}.
func (h *QualityHandler) Disposition(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	var in qms.DispositionInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	n, err := h.Store.ProposeDisposition(c.Request.Context(), org, id, &in, h.actor(c, org))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.nc.propose", map[string]interface{}{"org_id": org, "nc_id": id, "lines": len(in.Lines)})
	h.redactNC(c, org, n)
	c.JSON(http.StatusOK, n)
}

// ActNC POST /api/nc/:id/actions {action, note, owner_id, due_at}:
// assign, investigate, approve (signed when the Compliance pack wants it),
// reject, close, cancel.
func (h *QualityHandler) ActNC(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	var in qms.ActInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	a := h.actor(c, org)
	if in.Action == qms.ActApprove {
		if !a.Manager {
			h.fail(c, qms.ErrForbidden)
			return
		}
		cur, err := h.Store.GetNC(ctx, org, id)
		if err != nil {
			h.fail(c, err)
			return
		}
		if cur.Status != qms.StatusDisposition {
			c.JSON(http.StatusBadRequest, gin.H{"error": "approve is not possible on a " + cur.Status + " NC"})
			return
		}
		// The disposition is approved with an electronic signature when the
		// organization wants it (Compliance pack, nc.disposition).
		rid := strconv.FormatInt(id, 10)
		content, author, err := esign.Record(ctx, h.Store.DB, org, qms.RecordNC, rid)
		if err != nil {
			h.fail(c, err)
			return
		}
		sig, ok := signatureGate(c, org, &esign.Target{Action: qms.ActionNCDisposition, RecordType: qms.RecordNC, RecordID: rid,
			Content: content, AuthorID: author})
		if !ok {
			return
		}
		if sig != nil {
			in.SignatureID = &sig.ID
		}
	}
	n, err := h.Store.Act(ctx, org, id, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	details := map[string]interface{}{"org_id": org, "nc_id": id, "status": n.Status}
	if in.SignatureID != nil {
		details["signature_id"] = *in.SignatureID
	}
	if n.LotEffect != nil && in.Action == qms.ActApprove {
		details["lot_effect"] = n.LotEffect
	}
	h.audit(c, "quality.nc."+in.Action, details)
	h.redactNC(c, org, n)
	c.JSON(http.StatusOK, n)
}

// readUpload reads the multipart field "file" up to the organization's
// limit.
func (h *QualityHandler) readUpload(c *gin.Context, org int) (string, []byte, bool) {
	s, err := h.Store.GetSettings(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return "", nil, false
	}
	limit := int64(s.AttachmentMaxKB) * 1024
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit+64*1024)
	fh, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("send the file as the multipart field \"file\" (at most %d KB)", s.AttachmentMaxKB)})
		return "", nil, false
	}
	if fh.Size > limit {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": fmt.Sprintf("a file is at most %d KB", s.AttachmentMaxKB)})
		return "", nil, false
	}
	f, err := fh.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unreadable upload"})
		return "", nil, false
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unreadable upload"})
		return "", nil, false
	}
	return fh.Filename, data, true
}

// attachmentTarget is the record an attachment route names: an NC, a CAPA
// or a CAPA's action.
func attachmentTarget(c *gin.Context) (string, int64, bool) {
	id, ok := id64(c, "id")
	if !ok {
		return "", 0, false
	}
	switch {
	case strings.HasPrefix(c.FullPath(), "/api/nc/"):
		return "nc", id, true
	case c.Param("aid") != "":
		aid, ok := id64(c, "aid")
		return "action", aid, ok
	}
	return "capa", id, true
}

// AddAttachment POST …/attachments (multipart "file"): a photo or a
// document, any member.
func (h *QualityHandler) AddAttachment(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	entity, id, ok := attachmentTarget(c)
	if !ok {
		return
	}
	if entity == "action" && !h.actionOfCapa(c, org) {
		return
	}
	name, data, ok := h.readUpload(c, org)
	if !ok {
		return
	}
	a, err := h.Store.AddAttachment(c.Request.Context(), org, entity, id, name, data, username(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.attachment.add", map[string]interface{}{"org_id": org, "entity": entity, "record_id": id, "attachment_id": a.ID, "size": a.Size})
	c.JSON(http.StatusCreated, a)
}

// actionOfCapa checks the action named is the CAPA's.
func (h *QualityHandler) actionOfCapa(c *gin.Context, org int) bool {
	capa, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	aid, _ := strconv.ParseInt(c.Param("aid"), 10, 64)
	var ok bool
	if err := h.Store.DB.QueryRowContext(c.Request.Context(), `SELECT EXISTS (SELECT 1 FROM quality_capa_actions WHERE id = $1 AND capa_id = $2 AND org_id = $3)`,
		aid, capa, org).Scan(&ok); err != nil || !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return false
	}
	return true
}

// GetAttachment GET …/attachments/:att.
func (h *QualityHandler) GetAttachment(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	entity, id, ok := attachmentTarget(c)
	if !ok {
		return
	}
	if entity == "action" && !h.actionOfCapa(c, org) {
		return
	}
	att, ok := id64(c, "att")
	if !ok {
		return
	}
	a, data, err := h.Store.GetAttachment(c.Request.Context(), org, entity, id, att)
	if err != nil {
		h.fail(c, err)
		return
	}
	disp := "inline"
	if !strings.HasPrefix(a.ContentType, "image/") && a.ContentType != "application/pdf" {
		disp = "attachment"
	}
	c.Header("Content-Disposition", fmt.Sprintf("%s; filename=%q", disp, a.Filename))
	c.Header("Cache-Control", "private, max-age=300")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, a.ContentType, data)
}

// DeleteAttachment DELETE …/attachments/:att (the quality managers, or
// who uploaded it).
func (h *QualityHandler) DeleteAttachment(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	entity, id, ok := attachmentTarget(c)
	if !ok {
		return
	}
	if entity == "action" && !h.actionOfCapa(c, org) {
		return
	}
	att, ok := id64(c, "att")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	a, _, err := h.Store.GetAttachment(ctx, org, entity, id, att)
	if err != nil {
		h.fail(c, err)
		return
	}
	if a.UploadedBy != username(c) && !h.actor(c, org).Manager {
		h.fail(c, qms.ErrForbidden)
		return
	}
	if err = h.Store.DeleteAttachment(ctx, org, entity, id, att, username(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.attachment.delete", map[string]interface{}{"org_id": org, "entity": entity, "record_id": id, "attachment_id": att})
	c.Status(http.StatusNoContent)
}

// ── KPIs ──────────────────────────────────────────────────────────────────

// KPIs GET /api/nc/kpis?from=&to= (the last 90 days by default).
func (h *QualityHandler) KPIs(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	from, to, ok := qPeriod(c, 90)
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

// Pareto GET /api/nc/pareto?group_by=defect|machine|article|supplier|source|category&metric=count|qty|cost&from=&to=.
func (h *QualityHandler) Pareto(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	from, to, ok := qPeriod(c, 90)
	if !ok {
		return
	}
	group := c.DefaultQuery("group_by", "defect")
	bars, err := h.Store.Pareto(c.Request.Context(), org, group, c.Query("metric"), from, to)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"group_by": group, "metric": c.DefaultQuery("metric", "count"), "from": from, "to": to, "bars": bars})
}

// ── CAPA ──────────────────────────────────────────────────────────────────

func (h *QualityHandler) redactCAPA(c *gin.Context, org int, x *qms.CAPA) {
	if x != nil {
		x.Custom = h.visible(c, org, qms.EntityCAPA, x.Custom)
	}
}

// ListCAPA GET /api/capa?status=&mine=1&nc_id=&overdue=1&q=.
func (h *QualityHandler) ListCAPA(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	f := &qms.CapaFilter{Status: splitList(c.Query("status")), Overdue: c.Query("overdue") == "1", Query: c.Query("q"),
		Cursor: c.Query("cursor")}
	f.NCID, _ = strconv.ParseInt(c.Query("nc_id"), 10, 64)
	f.Limit, _ = strconv.Atoi(c.Query("limit"))
	if c.Query("mine") == "1" {
		f.OwnerID = userIDOf(c)
		if f.OwnerID == 0 {
			f.OwnerID = -1
		}
	}
	list, err := h.Store.ListCAPA(c.Request.Context(), org, f)
	if err != nil {
		h.fail(c, err)
		return
	}
	for i := range list {
		h.redactCAPA(c, org, &list[i])
	}
	if n := len(list); n > 0 && n == pageLimit(f.Limit, 300, 1000) {
		setNextCursor(c, pagecursor.Encode(list[n-1].CreatedAt, list[n-1].ID))
	}
	c.JSON(http.StatusOK, list)
}

// GetCAPA GET /api/capa/:id.
func (h *QualityHandler) GetCAPA(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	x, err := h.Store.GetCAPA(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.redactCAPA(c, org, x)
	c.JSON(http.StatusOK, x)
}

// CreateCAPA POST /api/capa {title, nc_ids, …} (quality managers).
func (h *QualityHandler) CreateCAPA(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var in qms.CapaInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	x, err := h.Store.CreateCAPA(c.Request.Context(), org, &in, h.actor(c, org))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.capa.create", map[string]interface{}{"org_id": org, "capa_id": x.ID, "number": x.Number, "nc_ids": in.NCIDs})
	h.redactCAPA(c, org, x)
	c.JSON(http.StatusCreated, x)
}

// UpdateCAPA PUT /api/capa/:id: the disciplines (problem, team,
// containment, 5 Whys, Ishikawa, root cause, recognition), owner, due date,
// NCs.
func (h *QualityHandler) UpdateCAPA(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	var in qms.CapaInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	x, err := h.Store.UpdateCAPA(c.Request.Context(), org, id, &in, h.actor(c, org))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.capa.update", map[string]interface{}{"org_id": org, "capa_id": id})
	h.redactCAPA(c, org, x)
	c.JSON(http.StatusOK, x)
}

// TransitionCAPA POST /api/capa/:id/transition {action, result, notes}:
// analyze, plan, verify, effectiveness, close (signed when the Compliance
// pack wants it), cancel.
func (h *QualityHandler) TransitionCAPA(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	var in qms.CapaActInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	a := h.actor(c, org)
	if in.Action == qms.CapaActClose {
		if !a.Manager {
			h.fail(c, qms.ErrForbidden)
			return
		}
		cur, err := h.Store.GetCAPA(ctx, org, id)
		if err != nil {
			h.fail(c, err)
			return
		}
		if cur.Status != qms.CapaVerification || cur.EffectivenessResult != "effective" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "the effectiveness check must find the actions effective before closing"})
			return
		}
		rid := strconv.FormatInt(id, 10)
		content, author, err := esign.Record(ctx, h.Store.DB, org, qms.RecordCAPA, rid)
		if err != nil {
			h.fail(c, err)
			return
		}
		sig, ok := signatureGate(c, org, &esign.Target{Action: qms.ActionCAPAClose, RecordType: qms.RecordCAPA, RecordID: rid,
			Content: content, AuthorID: author})
		if !ok {
			return
		}
		if sig != nil {
			in.SignatureID = &sig.ID
		}
	}
	x, err := h.Store.ActCAPA(ctx, org, id, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	details := map[string]interface{}{"org_id": org, "capa_id": id, "status": x.Status}
	if in.SignatureID != nil {
		details["signature_id"] = *in.SignatureID
	}
	if in.Result != "" {
		details["result"] = in.Result
	}
	h.audit(c, "quality.capa."+in.Action, details)
	h.redactCAPA(c, org, x)
	c.JSON(http.StatusOK, x)
}

// SaveAction POST /api/capa/:id/actions, PUT /api/capa/:id/actions/:aid.
func (h *QualityHandler) SaveAction(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	var aid int64
	if c.Param("aid") != "" {
		if aid, ok = id64(c, "aid"); !ok {
			return
		}
	}
	var in qms.ActionInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	a, err := h.Store.SaveAction(c.Request.Context(), org, id, aid, &in, h.actor(c, org))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.capa.action", map[string]interface{}{"org_id": org, "capa_id": id, "action_id": a.ID, "status": a.Status})
	status := http.StatusOK
	if aid == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, a)
}

// DeleteAction DELETE /api/capa/:id/actions/:aid.
func (h *QualityHandler) DeleteAction(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	aid, ok := id64(c, "aid")
	if !ok {
		return
	}
	if err := h.Store.DeleteAction(c.Request.Context(), org, id, aid, h.actor(c, org)); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "quality.capa.action.delete", map[string]interface{}{"org_id": org, "capa_id": id, "action_id": aid})
	c.Status(http.StatusNoContent)
}

// Report8D GET /api/capa/:id/8d.pdf?lang=: the 8D report through the
// report registry (template capa-8d).
func (h *QualityHandler) Report8D(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	x, err := h.Store.GetCAPA(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	lang := c.DefaultQuery("lang", "it")
	if lang != "en" {
		lang = "it"
	}
	def := qms.Template8DFor(id, lang)
	def.Title = map[string]string{"it": "Rapporto 8D", "en": "8D report"}[lang] + " · " + x.Number
	def.Header.Subtitle = x.Title
	svc := h.Reports
	if svc == nil {
		svc = &reports.Service{DB: h.Store.DB, Store: &reports.Store{DB: h.Store.DB}}
	}
	loc, err := svc.Zone(ctx, org, "", def)
	if err != nil {
		loc = time.UTC
	}
	to := time.Now()
	g, err := svc.Generate(ctx, org, def, reports.PeriodCustom, x.CreatedAt, to, loc, []string{"pdf"})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the report could not be generated"})
		return
	}
	data := g.Files["pdf"]
	h.audit(c, "report.generate", map[string]interface{}{"org_id": org, "template": qms.Template8D, "capa_id": id, "format": "pdf",
		"sha256": fmt.Sprintf("%x", sha256.Sum256(data))})
	sendReportFile(c, strings.ToLower(x.Number)+"-8d.pdf", "pdf", data)
}
