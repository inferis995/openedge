package handlers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/nis2"
	"github.com/ralph/industrial-edge-middleware/internal/nis2reg"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// NIS2RegistersHandler serves the NIS2 registers of the Sicurezza OT pack
// (docs/modules/NIS2_REGISTERS.md) under /api/nis2-registers.
//
// The organization's users read; its administrators and the security
// officers of its incident team write (the incident module's rule). Closing a
// duty, attaching its receipt and approving a document are statements of a
// person: they are taken from a person's own session only.
//
// A PUT changes the fields it carries and leaves the others.
type NIS2RegistersHandler struct {
	Store   *nis2reg.Store
	Reports *reports.Service
}

//nolint:dupl // the module's own errors, like the assessment's
func (h *NIS2RegistersHandler) fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, nis2.ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": "only the organization's administrators and its incident team's security officers may do this",
			"code": "nis2_registers_forbidden"})
	case errors.Is(err, nis2.ErrTooLarge):
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": fmt.Sprintf("the file is over %d MB", nis2.MaxEvidenceBytes>>20)})
	case nis2.IsState(err):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "nis2_registers_state"})
	default:
		storeError(c, err, nis2.ErrNotFound, nis2.IsValidation)
	}
}

// ctx is the organization and the caller, who must belong to it or to its
// incident team.
func (h *NIS2RegistersHandler) ctx(c *gin.Context) (int, *nis2.Actor, bool) {
	org, ok := orgOf(c)
	if !ok {
		return 0, nil, false
	}
	a, err := nis2Actor(c, &nis2.Store{DB: h.Store.DB}, org)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return 0, nil, false
	}
	if !a.Member {
		c.JSON(http.StatusForbidden, gin.H{"error": "the registers are visible to the organization and to its incident team", "code": "nis2_registers_forbidden"})
		return 0, nil, false
	}
	return org, a, true
}

func (h *NIS2RegistersHandler) withID(c *gin.Context) (int, int64, *nis2.Actor, bool) {
	org, a, ok := h.ctx(c)
	if !ok {
		return 0, 0, nil, false
	}
	id, ok := id64(c, "id")
	return org, id, a, ok
}

// person lets only a person's own session through.
func (h *NIS2RegistersHandler) person(c *gin.Context, what string) bool {
	if esign.Interactive(c) {
		return true
	}
	c.JSON(http.StatusForbidden, gin.H{"error": what + " by a person in their own session, not by an agent or an API key", "code": esign.CodeNotInteractive})
	return false
}

func (h *NIS2RegistersHandler) bind(c *gin.Context, in interface{}) bool {
	if err := c.ShouldBindJSON(in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return false
	}
	return true
}

func (h *NIS2RegistersHandler) log(c *gin.Context, org int, action string, d gin.H) {
	d["org_id"] = org
	audit.Log(c, h.Store.DB, audit.Entry{Action: action, Success: true, Details: d})
}

// answer sends a result, or the error.
func (h *NIS2RegistersHandler) answer(c *gin.Context, v interface{}, err error) {
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, v)
}

// upload reads the file of a multipart request.
func (h *NIS2RegistersHandler) upload(c *gin.Context, limit int64) (string, []byte, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit+1<<20)
	fh, err := c.FormFile("file")
	if err != nil {
		if strings.Contains(err.Error(), "too large") {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": fmt.Sprintf("the file is over %d MB", limit>>20)})
			return "", nil, false
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "file is required (multipart)"})
		return "", nil, false
	}
	f, err := fh.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unreadable file"})
		return "", nil, false
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unreadable file"})
		return "", nil, false
	}
	if int64(len(data)) > limit {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": fmt.Sprintf("the file is over %d MB", limit>>20)})
		return "", nil, false
	}
	return fh.Filename, data, true
}

// download sends a file as a download, never rendered by the browser.
func (h *NIS2RegistersHandler) download(c *gin.Context, f *nis2reg.File, data []byte, err error) {
	if err != nil {
		h.fail(c, err)
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", f.Filename))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, f.ContentType, data)
}

func fileDetails(f *nis2reg.File, more gin.H) gin.H {
	more["file_id"], more["filename"], more["sha256"] = f.ID, f.Filename, f.SHA256
	return more
}

// ---- overview -------------------------------------------------------------------

// Me GET /api/nis2-registers/me: what the caller may do.
func (h *NIS2RegistersHandler) Me(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"org_id": org, "manager": a.Manager, "member": a.Member, "user_id": a.UserID, "name": a.Name})
}

// Meta GET /api/nis2-registers/meta: the calendar, the lists and their
// sources, and what the forms choose from.
func (h *NIS2RegistersHandler) Meta(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	people, err := (&nis2.Store{DB: h.Store.DB}).People(ctx, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	sites, err := h.Store.Sites(ctx, org, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	assets, err := h.Store.AssetChoices(ctx, org, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"catalog": nis2reg.MustCatalog(), "people": people, "sites": sites, "assets": assets,
		"assets_on": modules.Enabled(ctx, h.Store.DB, org, modules.OTAssets), "incidents_on": modules.Enabled(ctx, h.Store.DB, org, modules.NIS2Incidents)})
}

// Summary GET /api/nis2-registers/summary.
func (h *NIS2RegistersHandler) Summary(c *gin.Context) {
	if org, a, ok := h.ctx(c); ok {
		v, err := h.Store.Summary(c.Request.Context(), org, a)
		h.answer(c, v, err)
	}
}

// Deadlines GET /api/nis2-registers/deadlines?days=30: what is overdue or due
// within the days, from every register (0 or none: everything).
func (h *NIS2RegistersHandler) Deadlines(c *gin.Context) {
	if org, a, ok := h.ctx(c); ok {
		days, _ := strconv.Atoi(c.Query("days"))
		v, err := h.Store.Deadlines(c.Request.Context(), org, days, a)
		h.answer(c, v, err)
	}
}

// Evidence GET /api/nis2-registers/evidence: what the registers hold for
// each ACN measure code.
func (h *NIS2RegistersHandler) Evidence(c *gin.Context) {
	if org, a, ok := h.ctx(c); ok {
		v, err := h.Store.Evidence(c.Request.Context(), org, a)
		h.answer(c, v, err)
	}
}

// GetSettings GET /api/nis2-registers/settings.
func (h *NIS2RegistersHandler) GetSettings(c *gin.Context) {
	if org, _, ok := h.ctx(c); ok {
		v, err := h.Store.GetSettings(c.Request.Context(), org)
		h.answer(c, v, err)
	}
}

// PutSettings PUT /api/nis2-registers/settings (managers).
func (h *NIS2RegistersHandler) PutSettings(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in nis2reg.SettingsInput
	if !h.bind(c, &in) {
		return
	}
	st, err := h.Store.SaveSettings(c.Request.Context(), org, &in, a)
	if err == nil {
		h.log(c, org, "nis2.settings", gin.H{"listed_on": st.ListedOn, "acn_model": st.ACNModel, "reminders": st.RemindersOn, "alert_days": st.AlertDays})
	}
	h.answer(c, st, err)
}

// ---- duties ------------------------------------------------------------------------

// Duties GET /api/nis2-registers/duties?state=overdue&year=2027.
func (h *NIS2RegistersHandler) Duties(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Store.Duties(c.Request.Context(), org, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	state, year := c.Query("state"), c.Query("year")
	out := []nis2reg.Duty{}
	for i := range list {
		if (state == "" || list[i].State == state) && (year == "" || strings.HasPrefix(list[i].Due, year+"-")) {
			out = append(out, list[i])
		}
	}
	c.JSON(http.StatusOK, out)
}

// PutDuty PUT /api/nis2-registers/duties/:key/:occurrence {status, reason,
// owner_id, done_on, done_by, note, reference} (managers; done and not
// applicable by a person).
func (h *NIS2RegistersHandler) PutDuty(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in nis2reg.DutyInput
	if !h.bind(c, &in) {
		return
	}
	if in.Closes() && !h.person(c, "a duty is closed") {
		return
	}
	d, err := h.Store.SetDuty(c.Request.Context(), org, c.Param("key"), c.Param("occurrence"), &in, a)
	if err == nil {
		h.log(c, org, "nis2.duty.update", gin.H{"duty": d.Key, "occurrence": d.Occurrence, "status": d.Status, "done_on": d.DoneOn, "done_by": d.DoneBy,
			"reason": d.Reason, "reference": d.Reference})
	}
	h.answer(c, d, err)
}

// AddChange POST /api/nis2-registers/changes {duty, happened_on, note,
// owner_id}: a change to notify within the days of its duty (managers).
func (h *NIS2RegistersHandler) AddChange(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	in := struct {
		Duty       string `json:"duty"`
		HappenedOn string `json:"happened_on"`
		Note       string `json:"note"`
		OwnerID    *int   `json:"owner_id"`
	}{Duty: "change_14d"}
	if !h.bind(c, &in) {
		return
	}
	d, err := h.Store.AddEvent(c.Request.Context(), org, in.Duty, in.HappenedOn, in.Note, in.OwnerID, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "nis2.change.create", gin.H{"duty": d.Key, "occurrence": d.Occurrence, "due": d.Due, "note": d.EventNote})
	c.JSON(http.StatusCreated, d)
}

// DeleteChange DELETE /api/nis2-registers/changes/:key/:occurrence: a change
// recorded by mistake (managers).
func (h *NIS2RegistersHandler) DeleteChange(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	key, occ := c.Param("key"), c.Param("occurrence")
	if err := h.Store.DeleteEvent(c.Request.Context(), org, key, occ, a); err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "nis2.change.delete", gin.H{"duty": key, "occurrence": occ})
	c.Status(http.StatusNoContent)
}

// AddReceipt POST /api/nis2-registers/duties/:key/:occurrence/receipts
// (multipart file; managers, a person).
func (h *NIS2RegistersHandler) AddReceipt(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok || !h.person(c, "a receipt is attached") {
		return
	}
	name, data, ok := h.upload(c, nis2.MaxEvidenceBytes)
	if !ok {
		return
	}
	key, occ := c.Param("key"), c.Param("occurrence")
	f, err := h.Store.AddReceipt(c.Request.Context(), org, key, occ, name, data, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "nis2.duty.receipt", fileDetails(f, gin.H{"duty": key, "occurrence": occ}))
	c.JSON(http.StatusCreated, f)
}

// GetReceipt GET /api/nis2-registers/duties/:key/:occurrence/receipts/:id.
func (h *NIS2RegistersHandler) GetReceipt(c *gin.Context) {
	if org, id, a, ok := h.withID(c); ok {
		f, data, err := h.Store.Receipt(c.Request.Context(), org, c.Param("key"), c.Param("occurrence"), id, a)
		h.download(c, f, data, err)
	}
}

// DeleteReceipt DELETE /api/nis2-registers/duties/:key/:occurrence/receipts/:id
// (managers, while the duty is open).
func (h *NIS2RegistersHandler) DeleteReceipt(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok || !h.person(c, "a receipt is removed") {
		return
	}
	key, occ := c.Param("key"), c.Param("occurrence")
	if err := h.Store.DeleteReceipt(c.Request.Context(), org, key, occ, id, a); err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "nis2.duty.receipt.delete", gin.H{"duty": key, "occurrence": occ, "file_id": id})
	c.Status(http.StatusNoContent)
}

// CustomDuties GET /api/nis2-registers/custom-duties.
func (h *NIS2RegistersHandler) CustomDuties(c *gin.Context) {
	if org, a, ok := h.ctx(c); ok {
		v, err := h.Store.CustomDuties(c.Request.Context(), org, a)
		h.answer(c, v, err)
	}
}

// SaveCustomDuty POST /api/nis2-registers/custom-duties, PUT …/:id
// (managers).
func (h *NIS2RegistersHandler) SaveCustomDuty(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	in := &nis2reg.CustomDutyInput{}
	var id int64
	if c.Param("id") != "" {
		if id, ok = id64(c, "id"); !ok {
			return
		}
		list, err := h.Store.CustomDuties(c.Request.Context(), org, a)
		if err != nil {
			h.fail(c, err)
			return
		}
		found := false
		for i := range list {
			if list[i].ID == id {
				in, found = list[i].Input(), true
			}
		}
		if !found {
			h.fail(c, nis2.ErrNotFound)
			return
		}
	}
	if !h.bind(c, in) {
		return
	}
	nid, err := h.Store.SaveCustomDuty(c.Request.Context(), org, id, in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "nis2.custom_duty.save", gin.H{"custom_duty_id": nid, "new": id == 0, "title": in.Title, "due_on": in.DueOn, "recurrence": in.Recurrence, "ended": in.Ended})
	c.JSON(http.StatusOK, gin.H{"id": nid})
}

// DeleteCustomDuty DELETE /api/nis2-registers/custom-duties/:id (managers).
func (h *NIS2RegistersHandler) DeleteCustomDuty(c *gin.Context) {
	h.remove(c, "nis2.custom_duty.delete", "custom_duty_id", h.Store.DeleteCustomDuty)
}

// ---- documents -------------------------------------------------------------------------

// Documents GET /api/nis2-registers/documents.
func (h *NIS2RegistersHandler) Documents(c *gin.Context) {
	if org, a, ok := h.ctx(c); ok {
		v, err := h.Store.Documents(c.Request.Context(), org, a)
		h.answer(c, v, err)
	}
}

// Document GET /api/nis2-registers/documents/:id.
func (h *NIS2RegistersHandler) Document(c *gin.Context) {
	if org, id, a, ok := h.withID(c); ok {
		v, err := h.Store.Document(c.Request.Context(), org, id, a)
		h.answer(c, v, err)
	}
}

// SaveDocument POST /api/nis2-registers/documents, PUT …/:id (managers).
func (h *NIS2RegistersHandler) SaveDocument(c *gin.Context) {
	saveRecord(h, c, "nis2.document.save", "document_id", h.Store.Document, h.Store.SaveDocument, func(d *nis2reg.Document) (int64, gin.H) {
		return d.ID, gin.H{"title": d.Title, "doc_type": d.Type, "next_review_on": d.NextReviewOn, "retired": d.Retired}
	})
}

// DeleteDocument DELETE /api/nis2-registers/documents/:id (managers; never
// one with an approved version).
func (h *NIS2RegistersHandler) DeleteDocument(c *gin.Context) {
	h.remove(c, "nis2.document.delete", "document_id", h.Store.DeleteDocument)
}

// SaveVersion POST /api/nis2-registers/documents/:id/versions, PUT
// …/versions/:vid (managers): a draft.
func (h *NIS2RegistersHandler) SaveVersion(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	in := &nis2reg.VersionInput{}
	var vid int64
	if c.Param("vid") != "" {
		if vid, ok = id64(c, "vid"); !ok {
			return
		}
		d, err := h.Store.Document(c.Request.Context(), org, id, a)
		if err != nil {
			h.fail(c, err)
			return
		}
		for i := range d.Versions {
			if d.Versions[i].ID == vid {
				in = d.Versions[i].Input()
			}
		}
	}
	if !h.bind(c, in) {
		return
	}
	d, nid, err := h.Store.SaveVersion(c.Request.Context(), org, id, vid, in, a)
	if err == nil {
		h.log(c, org, "nis2.document.version", gin.H{"document_id": id, "version_id": nid, "version": in.Version, "new": vid == 0})
	}
	h.answer(c, d, err)
}

func (h *NIS2RegistersHandler) version(c *gin.Context) (int, int64, int64, *nis2.Actor, bool) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return 0, 0, 0, nil, false
	}
	vid, ok := id64(c, "vid")
	return org, id, vid, a, ok
}

// DeleteVersion DELETE /api/nis2-registers/documents/:id/versions/:vid
// (managers; a draft).
func (h *NIS2RegistersHandler) DeleteVersion(c *gin.Context) {
	org, id, vid, a, ok := h.version(c)
	if !ok {
		return
	}
	if err := h.Store.DeleteVersion(c.Request.Context(), org, id, vid, a); err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "nis2.document.version.delete", gin.H{"document_id": id, "version_id": vid})
	c.Status(http.StatusNoContent)
}

// PutVersionFile POST /api/nis2-registers/documents/:id/versions/:vid/file
// (multipart file; managers; a draft).
func (h *NIS2RegistersHandler) PutVersionFile(c *gin.Context) {
	org, id, vid, a, ok := h.version(c)
	if !ok {
		return
	}
	name, data, ok := h.upload(c, nis2.MaxEvidenceBytes)
	if !ok {
		return
	}
	f, err := h.Store.SetVersionFile(c.Request.Context(), org, id, vid, name, data, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "nis2.document.file", fileDetails(f, gin.H{"document_id": id, "version_id": vid}))
	c.JSON(http.StatusCreated, f)
}

// GetVersionFile GET /api/nis2-registers/documents/:id/versions/:vid/file.
func (h *NIS2RegistersHandler) GetVersionFile(c *gin.Context) {
	if org, id, vid, a, ok := h.version(c); ok {
		f, data, err := h.Store.VersionFile(c.Request.Context(), org, id, vid, a)
		h.download(c, f, data, err)
	}
}

// ApproveVersion POST /api/nis2-registers/documents/:id/versions/:vid/approve
// {approver_name, approver_role, approved_on, note, next_review_on}: records
// the approval of the management bodies (managers, a person). With the
// electronic signature module on, the person signs it (record.approve).
func (h *NIS2RegistersHandler) ApproveVersion(c *gin.Context) {
	org, id, vid, a, ok := h.version(c)
	if !ok {
		return
	}
	if !a.Manager {
		h.fail(c, nis2.ErrForbidden)
		return
	}
	if !h.person(c, "an approval is recorded") {
		return
	}
	var in nis2reg.Approval
	if !h.bind(c, &in) {
		return
	}
	ctx := c.Request.Context()
	v, err := h.Store.CheckApproval(ctx, org, id, vid, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	rid := strconv.FormatInt(vid, 10)
	content, _, err := esign.Record(ctx, h.Store.DB, org, nis2reg.RecordType, rid)
	if err != nil {
		if errors.Is(err, esign.ErrNotFound) {
			err = nis2.ErrNotFound
		}
		h.fail(c, err)
		return
	}
	sig, ok := signatureGate(c, org, &esign.Target{Action: esign.ActionRecordApprove, RecordType: nis2reg.RecordType, RecordID: rid, Content: content, AuthorID: v.AuthorID()})
	if !ok {
		return
	}
	if sig != nil {
		in.SignatureID, in.SignatureName, in.Meaning, in.SignedHash = &sig.ID, sig.PrintedName, sig.Meaning, sig.RecordHash
		if in.Note == "" {
			in.Note = sig.Reason
		}
	}
	d, err := h.Store.Approve(ctx, org, id, vid, &in, a)
	if err == nil {
		det := gin.H{"document_id": id, "version_id": vid, "version": v.Version, "title": d.Title, "approver_name": in.ApproverName, "approver_role": in.ApproverRole,
			"approved_on": in.ApprovedOn, "next_review_on": d.NextReviewOn}
		if v.File != nil {
			det["sha256"] = v.File.SHA256
		}
		if sig != nil {
			det["signature_id"] = sig.ID
		}
		h.log(c, org, "nis2.document.approve", det)
	}
	h.answer(c, d, err)
}

// ---- suppliers ---------------------------------------------------------------------------

// Suppliers GET /api/nis2-registers/suppliers?relevance=ict|non_fungible|
// none|unset|relevant&q=.
func (h *NIS2RegistersHandler) Suppliers(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Store.Suppliers(c.Request.Context(), org, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	rel, q := c.Query("relevance"), strings.ToLower(strings.TrimSpace(c.Query("q")))
	out := []nis2reg.Supplier{}
	for i := range list {
		x := &list[i]
		if match := rel == "" || rel == x.Relevance || rel == "relevant" && x.Relevant() || rel == "unset" && x.Relevance == ""; !match {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(x.Name+" "+x.TaxCode+" "+x.VATNumber+" "+x.Services), q) {
			continue
		}
		out = append(out, *x)
	}
	c.JSON(http.StatusOK, out)
}

// Supplier GET /api/nis2-registers/suppliers/:id: with its reviews.
func (h *NIS2RegistersHandler) Supplier(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	x, err := h.Store.Supplier(c.Request.Context(), org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	revs, err := h.Store.Reviews(c.Request.Context(), org, id, a)
	h.answer(c, struct {
		*nis2reg.Supplier
		Reviews []nis2reg.Review `json:"reviews"`
	}{x, revs}, err)
}

// SaveSupplier POST /api/nis2-registers/suppliers, PUT …/:id (managers).
func (h *NIS2RegistersHandler) SaveSupplier(c *gin.Context) {
	saveRecord(h, c, "nis2.supplier.save", "supplier_id", h.Store.Supplier, h.Store.SaveSupplier, func(x *nis2reg.Supplier) (int64, gin.H) {
		return x.ID, gin.H{"name": x.Name, "relevance": x.Relevance, "remote_access": x.RemoteAccess, "clauses": x.Clauses, "ended": x.Ended}
	})
}

// DeleteSupplier DELETE /api/nis2-registers/suppliers/:id (managers; one
// never reviewed).
func (h *NIS2RegistersHandler) DeleteSupplier(c *gin.Context) {
	h.remove(c, "nis2.supplier.delete", "supplier_id", h.Store.DeleteSupplier)
}

// AddReview POST /api/nis2-registers/suppliers/:id/reviews {reviewed_on,
// outcome, note, reviewed_by, next_review_on} (managers).
func (h *NIS2RegistersHandler) AddReview(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	var in nis2reg.ReviewInput
	if !h.bind(c, &in) {
		return
	}
	x, err := h.Store.AddReview(c.Request.Context(), org, id, &in, a)
	if err == nil {
		h.log(c, org, "nis2.supplier.review", gin.H{"supplier_id": id, "name": x.Name, "reviewed_on": in.ReviewedOn, "outcome": in.Outcome, "next_review_on": x.NextReviewOn})
	}
	h.answer(c, x, err)
}

// csvColumns reads ?columns=acn|full.
func csvColumns(c *gin.Context) string {
	if c.Query("columns") == nis2reg.ColumnsACN {
		return nis2reg.ColumnsACN
	}
	return nis2reg.ColumnsFull
}

func (h *NIS2RegistersHandler) sendCSV(c *gin.Context, org int, action, name string, data []byte, rows int, err error) {
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, action, gin.H{"rows": rows, "columns": csvColumns(c)})
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "text/csv; charset=utf-8", data)
}

// ExportSuppliers GET /api/nis2-registers/suppliers/export?columns=acn|full&lang=it|en.
func (h *NIS2RegistersHandler) ExportSuppliers(c *gin.Context) {
	if org, a, ok := h.ctx(c); ok {
		data, n, err := h.Store.SuppliersCSV(c.Request.Context(), org, csvColumns(c), langOf(c, "it"), a)
		h.sendCSV(c, org, "nis2.supplier.export", "nis2-suppliers.csv", data, n, err)
	}
}

// ImportSuppliers POST /api/nis2-registers/suppliers/import?dry_run=true
// (multipart file, CSV or XLSX; managers).
func (h *NIS2RegistersHandler) ImportSuppliers(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	name, data, ok := h.upload(c, 5<<20)
	if !ok {
		return
	}
	res, err := h.Store.ImportSuppliers(c.Request.Context(), org, name, data, c.Query("dry_run") == "true", a)
	if err == nil && !res.DryRun && len(res.Errors) == 0 {
		h.log(c, org, "nis2.supplier.import", gin.H{"created": res.Created, "updated": res.Updated})
	}
	h.answer(c, res, err)
}

// ---- training --------------------------------------------------------------------------------

// Trainings GET /api/nis2-registers/training?group=management|staff|
// specialist&valid=true|false.
func (h *NIS2RegistersHandler) Trainings(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Store.Trainings(c.Request.Context(), org, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	group, valid := c.Query("group"), c.Query("valid")
	out := []nis2reg.Training{}
	for i := range list {
		if (group == "" || list[i].RoleGroup == group) && (valid == "" || strconv.FormatBool(list[i].Valid) == valid) {
			out = append(out, list[i])
		}
	}
	c.JSON(http.StatusOK, out)
}

// Coverage GET /api/nis2-registers/training/coverage.
func (h *NIS2RegistersHandler) Coverage(c *gin.Context) {
	if org, a, ok := h.ctx(c); ok {
		v, err := h.Store.Coverage(c.Request.Context(), org, a)
		h.answer(c, v, err)
	}
}

// SaveTraining POST /api/nis2-registers/training, PUT …/:id (managers).
func (h *NIS2RegistersHandler) SaveTraining(c *gin.Context) {
	saveRecord(h, c, "nis2.training.save", "training_id", h.Store.Training, h.Store.SaveTraining, func(t *nis2reg.Training) (int64, gin.H) {
		// Not whose: the audit trail is never shortened.
		return t.ID, gin.H{"course": t.Course, "held_on": t.HeldOn, "expires_on": t.ExpiresOn}
	})
}

// DeleteTraining DELETE /api/nis2-registers/training/:id (managers).
func (h *NIS2RegistersHandler) DeleteTraining(c *gin.Context) {
	h.remove(c, "nis2.training.delete", "training_id", h.Store.DeleteTraining)
}

// AddTrainingFile POST /api/nis2-registers/training/:id/files (multipart
// file; managers).
func (h *NIS2RegistersHandler) AddTrainingFile(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	name, data, ok := h.upload(c, nis2.MaxEvidenceBytes)
	if !ok {
		return
	}
	f, err := h.Store.AddTrainingFile(c.Request.Context(), org, id, name, data, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "nis2.training.file", fileDetails(f, gin.H{"training_id": id}))
	c.JSON(http.StatusCreated, f)
}

// GetTrainingFile GET /api/nis2-registers/training/:id/files/:fid.
func (h *NIS2RegistersHandler) GetTrainingFile(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	if fid, ok := id64(c, "fid"); ok {
		f, data, err := h.Store.TrainingFile(c.Request.Context(), org, id, fid, a)
		h.download(c, f, data, err)
	}
}

// DeleteTrainingFile DELETE /api/nis2-registers/training/:id/files/:fid
// (managers).
func (h *NIS2RegistersHandler) DeleteTrainingFile(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	fid, ok := id64(c, "fid")
	if !ok {
		return
	}
	if err := h.Store.DeleteTrainingFile(c.Request.Context(), org, id, fid, a); err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "nis2.training.file.delete", gin.H{"training_id": id, "file_id": fid})
	c.Status(http.StatusNoContent)
}

// ---- services ----------------------------------------------------------------------------------

// Services GET /api/nis2-registers/services.
func (h *NIS2RegistersHandler) Services(c *gin.Context) {
	if org, a, ok := h.ctx(c); ok {
		v, err := h.Store.Services(c.Request.Context(), org, a)
		h.answer(c, v, err)
	}
}

// SaveService POST /api/nis2-registers/services, PUT …/:id (managers).
func (h *NIS2RegistersHandler) SaveService(c *gin.Context) {
	saveRecord(h, c, "nis2.service.save", "service_id", h.Store.Service, h.Store.SaveService, func(x *nis2reg.Service) (int64, gin.H) {
		return x.ID, gin.H{"name": x.Name, "macro_area": x.MacroArea, "category": x.Category, "category_reason": x.CategoryReason, "level_name": x.LevelName}
	})
}

// DeleteService DELETE /api/nis2-registers/services/:id (managers).
func (h *NIS2RegistersHandler) DeleteService(c *gin.Context) {
	h.remove(c, "nis2.service.delete", "service_id", h.Store.DeleteService)
}

// ExportServices GET /api/nis2-registers/services/export?columns=acn|full&lang=it|en.
func (h *NIS2RegistersHandler) ExportServices(c *gin.Context) {
	if org, a, ok := h.ctx(c); ok {
		data, n, err := h.Store.ServicesCSV(c.Request.Context(), org, csvColumns(c), langOf(c, "it"), a)
		h.sendCSV(c, org, "nis2.service.export", "nis2-services.csv", data, n, err)
	}
}

// ---- report --------------------------------------------------------------------------------------

func (h *NIS2RegistersHandler) svc() *reports.Service {
	if h.Reports != nil {
		return h.Reports
	}
	return &reports.Service{DB: h.Store.DB, Store: &reports.Store{DB: h.Store.DB}}
}

func (h *NIS2RegistersHandler) generate(c *gin.Context, org int, lang string, formats []string) (*reports.Generated, error) {
	ctx := c.Request.Context()
	svc := h.svc()
	def := nis2reg.Template(lang)
	loc, err := svc.Zone(ctx, org, "", def)
	if err != nil {
		loc = time.UTC
	}
	to := time.Now()
	return svc.Generate(ctx, org, def, reports.PeriodCustom, to.Add(-time.Hour), to, loc, formats)
}

// Report GET /api/nis2-registers/report.pdf?lang=it|en&format=pdf|xlsx: the
// five registers (template nis2-registers).
func (h *NIS2RegistersHandler) Report(c *gin.Context) {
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
	h.log(c, org, "nis2.report.export", gin.H{"format": format})
	sendReportFile(c, "nis2-registers."+format, format, g.Files[format])
}

// ArchiveReport POST /api/nis2-registers/report {lang, formats}: into the
// report archive, with a signed link (what the CLI and the MCP server hand
// on).
func (h *NIS2RegistersHandler) ArchiveReport(c *gin.Context) {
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
	svc := h.svc()
	ctx := c.Request.Context()
	aid, err := svc.ArchiveRecord(ctx, org, g.Doc.Title, g.Doc.From, g.Doc.To, g, a.Username)
	if err != nil {
		h.fail(c, err)
		return
	}
	links, sizes := map[string]string{}, map[string]int{}
	for f, data := range g.Files {
		sizes[f] = len(data)
		if path, _, err := svc.Link(ctx, org, aid, f, 24*time.Hour); err == nil {
			links[f] = path
		}
	}
	h.log(c, org, "report.generate", gin.H{"template": nis2reg.TemplateRegisters, "archive_id": aid})
	c.JSON(http.StatusCreated, gin.H{"archive_id": aid, "language": in.Lang, "files": sizes, "links": links,
		"download": fmt.Sprintf("/api/reports/archive/%d/files/{format}", aid)})
}

// ---- common -----------------------------------------------------------------------------------------

// saveRecord is the POST and the PUT of a register: the PUT starts from the
// record as it is, so the body needs only what changes.
func saveRecord[In any, Out interface{ Input() *In }](h *NIS2RegistersHandler, c *gin.Context, action, idName string,
	get func(ctx context.Context, org int, id int64, a *nis2.Actor) (Out, error),
	save func(ctx context.Context, org int, id int64, in *In, a *nis2.Actor) (Out, error), details func(Out) (int64, gin.H)) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	in := new(In)
	var id int64
	if c.Param("id") != "" {
		if id, ok = id64(c, "id"); !ok {
			return
		}
		cur, err := get(ctx, org, id, a)
		if err != nil {
			h.fail(c, err)
			return
		}
		in = cur.Input()
	}
	if !h.bind(c, in) {
		return
	}
	out, err := save(ctx, org, id, in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	nid, d := details(out)
	d[idName], d["new"] = nid, id == 0
	h.log(c, org, action, d)
	if id == 0 {
		c.JSON(http.StatusCreated, out)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *NIS2RegistersHandler) remove(c *gin.Context, action, idName string, del func(ctx context.Context, org int, id int64, a *nis2.Actor) error) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	if err := del(c.Request.Context(), org, id, a); err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, action, gin.H{idName: id})
	c.Status(http.StatusNoContent)
}
