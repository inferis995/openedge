package handlers

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/chain"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/retention"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/signer"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/validation"
	"github.com/ralph/industrial-edge-middleware/internal/csvsafe"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// Signatures is the electronic signature service the handlers of the
// signature-required actions (recipes, tag writes, alarm close, orders,
// HACCP) ask before acting. Set by core-api; nil: nothing is ever required.
var Signatures *esign.Service

// ComplianceHandler serves the Compliance pack (docs/modules/COMPLIANCE.md): the
// audit trail and its chain, retention, integrity proofs, the validation
// pack (data_integrity), and the signatures, their settings, the account
// policy and the access reviews (esignature).
type ComplianceHandler struct {
	DB        *sql.DB
	Sign      *esign.Service
	Retention *retention.Store
	AnchorDir string
}

func cmpError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, retention.ErrNotFound), errors.Is(err, esign.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	case errors.Is(err, retention.ErrInvalid), errors.Is(err, esign.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, esign.ErrConflict):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	default:
		log.Printf("[COMPLIANCE] %s %s: %v", c.Request.Method, c.FullPath(), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}

// ── Audit trail ──────────────────────────────────────────────────────────

func auditFilter(c *gin.Context) (chain.Filter, bool) {
	f := chain.Filter{Action: c.Query("action"), Username: c.Query("username"), Text: c.Query("q"), Limit: intQuery(c, "limit")}
	f.BeforeSeq, _ = strconv.ParseInt(c.Query("before_seq"), 10, 64)
	for _, k := range []string{"from", "to"} {
		if s := c.Query(k); s != "" {
			t, err := parseHistoryTime(s)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": k + ": " + err.Error()})
				return f, false
			}
			if k == "from" {
				f.From = &t
			} else {
				f.To = &t
			}
		}
	}
	if s := c.Query("success"); s != "" {
		b := s == "true"
		f.Success = &b
	}
	return f, true
}

// AuditRecords GET /api/compliance/audit/records: the organization's
// trail, newest first, with each record's link in the chain.
func (h *ComplianceHandler) AuditRecords(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	f, ok := auditFilter(c)
	if !ok {
		return
	}
	list, err := chain.List(c.Request.Context(), h.DB, org, &f)
	if err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// AuditExport GET /api/compliance/audit/export?format=csv|jsonl: the
// trail with its hashes, for a copy outside the system.
func (h *ComplianceHandler) AuditExport(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	f, ok := auditFilter(c)
	if !ok {
		return
	}
	if chain.Sealing(c.Request.Context(), h.DB) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "an upgrade is still sealing the older audit records: the export would be incomplete, try again when it is done (System > Diagnostics)"})
		return
	}
	f.Limit = 1000
	var all []chain.Entry
	for len(all) < 100000 {
		page, err := chain.List(c.Request.Context(), h.DB, org, &f)
		if err != nil {
			cmpError(c, err)
			return
		}
		all = append(all, page...)
		if len(page) < f.Limit || page[len(page)-1].Seq <= 1 {
			break
		}
		f.BeforeSeq = page[len(page)-1].Seq
	}
	name := fmt.Sprintf("audit-trail-org%d-%s", org, time.Now().UTC().Format("20060102T150405Z"))
	if c.Query("format") == "jsonl" {
		var b bytes.Buffer
		for i := range all {
			raw, _ := json.Marshal(&all[i])
			b.Write(raw)
			b.WriteByte('\n')
		}
		c.Header("Content-Disposition", `attachment; filename="`+name+`.jsonl"`)
		c.Data(http.StatusOK, "application/x-ndjson", b.Bytes())
		return
	}
	var b bytes.Buffer
	w := csvsafe.NewWriter(&b)
	_ = w.Write([]string{"seq", "id", "time", "user_id", "username", "action", "ip_address", "success", "pre_existing", "details", "prev_hash", "hash"})
	for i := range all {
		e := &all[i]
		uid := ""
		if e.UserID != nil {
			uid = strconv.Itoa(*e.UserID)
		}
		_ = w.Write([]string{strconv.FormatInt(e.Seq, 10), strconv.FormatInt(e.ID, 10), e.At.UTC().Format(time.RFC3339Nano), uid,
			e.Username, e.Action, e.IP, strconv.FormatBool(e.Success), strconv.FormatBool(e.PreExisting), string(e.Details), e.PrevHash, e.Hash})
	}
	w.Flush()
	c.Header("Content-Disposition", `attachment; filename="`+name+`.csv"`)
	c.Data(http.StatusOK, "text/csv; charset=utf-8", b.Bytes())
}

// AuditStatus GET /api/compliance/audit/status: the chain's head, its last
// verification and its last anchor.
func (h *ComplianceHandler) AuditStatus(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	head, err := chain.ReadHead(ctx, h.DB, org)
	if err != nil {
		cmpError(c, err)
		return
	}
	last, err := chain.LastVerified(ctx, h.DB, org)
	if err != nil {
		cmpError(c, err)
		return
	}
	anchors, err := chain.ListAnchors(ctx, h.DB, org, 1)
	if err != nil {
		cmpError(c, err)
		return
	}
	out := gin.H{"head": head, "last_verification": last, "anchor_dir_configured": h.AnchorDir != "",
		"signing_key": gin.H{"public_key": signer.PublicKey(), "fingerprint": signer.Fingerprint(), "source": signer.Source()}}
	if len(anchors) > 0 {
		out["last_anchor"] = anchors[0]
	}
	if chain.Sealing(ctx, h.DB) {
		out["sealing"] = true
	}
	c.JSON(http.StatusOK, out)
}

// AuditVerify POST /api/compliance/audit/verify: walks the chain now and
// says where it is first broken. The body may carry an anchor kept
// outside the system ({"anchor": {...}}), which is checked too.
func (h *ComplianceHandler) AuditVerify(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var body struct {
		Anchor *chain.Anchor `json:"anchor"`
	}
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	res, err := chain.VerifyOrg(c.Request.Context(), h.DB, org, "api")
	if err != nil {
		cmpError(c, err)
		return
	}
	out := gin.H{"result": res}
	if body.Anchor != nil {
		if body.Anchor.Digest.Org != org {
			c.JSON(http.StatusBadRequest, gin.H{"error": "the anchor is another organization's"})
			return
		}
		chk, err := chain.CheckAnchor(c.Request.Context(), h.DB, body.Anchor)
		if err != nil {
			cmpError(c, err)
			return
		}
		out["anchor"] = chk
		if !chk.OK {
			res.OK = false
		}
	}
	audit.Log(c, h.DB, audit.Entry{Action: "audit.verify", Success: res.OK, Details: map[string]interface{}{
		"org_id": org, "checked": res.Checked, "head_seq": res.HeadSeq, "broken": res.Broken}})
	c.JSON(http.StatusOK, out)
}

// AuditAnchors GET /api/compliance/audit/anchors.
func (h *ComplianceHandler) AuditAnchors(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	limit := intQuery(c, "limit")
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	list, err := chain.ListAnchors(c.Request.Context(), h.DB, org, limit)
	if err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// AuditAnchorNow POST /api/compliance/audit/anchors: signs the head now
// (the job does it once a day).
func (h *ComplianceHandler) AuditAnchorNow(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	a, err := chain.MakeAnchor(c.Request.Context(), h.DB, org, h.AnchorDir)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, a)
}

// SigningKey GET /api/compliance/audit/signing-key: the public key that
// checks the anchors, archives and proofs.
func (h *ComplianceHandler) SigningKey(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"algorithm": "Ed25519", "public_key": signer.PublicKey(), "fingerprint": signer.Fingerprint(), "source": signer.Source()})
}

// ── Retention ────────────────────────────────────────────────────────────

// Policies GET /api/compliance/retention/policies.
func (h *ComplianceHandler) Policies(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Retention.Policies(c.Request.Context(), org)
	if err != nil {
		cmpError(c, err)
		return
	}
	var global string
	_ = h.DB.QueryRowContext(c.Request.Context(), `SELECT value FROM global_settings WHERE key = 'historian_retention_days'`).Scan(&global)
	c.JSON(http.StatusOK, gin.H{"policies": list, "historian_retention_days": global})
}

// SavePolicy POST /api/compliance/retention/policies, PUT …/:id.
func (h *ComplianceHandler) SavePolicy(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var p retention.Policy
	if err := c.ShouldBindJSON(&p); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	status := http.StatusCreated
	if c.Param("id") != "" {
		id, ok := idParam(c, "id")
		if !ok {
			return
		}
		p.ID, status = int(id), http.StatusOK
	} else {
		p.ID = 0
	}
	if err := h.Retention.SavePolicy(c.Request.Context(), org, &p, mesUser(c)); err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(status, p)
}

// DeletePolicy DELETE /api/compliance/retention/policies/:id.
func (h *ComplianceHandler) DeletePolicy(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.Retention.DeletePolicy(c.Request.Context(), org, int(id)); err != nil {
		cmpError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// RunPolicy POST /api/compliance/retention/policies/:id/run: archives and
// deletes now what the policy allows.
func (h *ComplianceHandler) RunPolicy(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	p, err := h.Retention.Policy(c.Request.Context(), org, int(id))
	if err != nil {
		cmpError(c, err)
		return
	}
	res, err := h.Retention.Run(c.Request.Context(), p)
	if err != nil {
		cmpError(c, err)
		return
	}
	audit.Log(c, h.DB, audit.Entry{Action: "retention.run", Success: true, Details: map[string]interface{}{
		"org_id": org, "policy_id": p.ID, "data_class": p.DataClass, "archived": res.Archived, "deleted": res.Deleted, "archive_id": res.ArchiveID}})
	c.JSON(http.StatusOK, res)
}

// Holds GET /api/compliance/retention/holds?all=true.
func (h *ComplianceHandler) Holds(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Retention.Holds(c.Request.Context(), org, c.Query("all") == "true")
	if err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// CreateHold POST /api/compliance/retention/holds.
func (h *ComplianceHandler) CreateHold(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var hold retention.Hold
	if err := c.ShouldBindJSON(&hold); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.Retention.CreateHold(c.Request.Context(), org, &hold, mesUser(c)); err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusCreated, hold)
}

// ReleaseHold POST /api/compliance/retention/holds/:id/release.
func (h *ComplianceHandler) ReleaseHold(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.Retention.ReleaseHold(c.Request.Context(), org, int(id), mesUser(c)); err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"released": id})
}

// TagGroups GET /api/compliance/retention/tag-groups.
func (h *ComplianceHandler) TagGroups(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Retention.Groups(c.Request.Context(), org)
	if err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveTagGroup POST /api/compliance/retention/tag-groups, PUT …/:id.
func (h *ComplianceHandler) SaveTagGroup(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var g retention.TagGroup
	if err := c.ShouldBindJSON(&g); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	status := http.StatusCreated
	g.ID = 0
	if c.Param("id") != "" {
		id, ok := idParam(c, "id")
		if !ok {
			return
		}
		g.ID, status = int(id), http.StatusOK
	}
	if err := h.Retention.SaveGroup(c.Request.Context(), org, &g); err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(status, g)
}

// DeleteTagGroup DELETE /api/compliance/retention/tag-groups/:id.
func (h *ComplianceHandler) DeleteTagGroup(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.Retention.DeleteGroup(c.Request.Context(), org, int(id)); err != nil {
		cmpError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Archives GET /api/compliance/retention/archives.
func (h *ComplianceHandler) Archives(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Retention.Archives(c.Request.Context(), org)
	if err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// ArchiveDownload GET /api/compliance/retention/archives/:id/download.
func (h *ComplianceHandler) ArchiveDownload(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	data, a, err := h.Retention.ArchiveContent(c.Request.Context(), org, id)
	if err != nil {
		cmpError(c, err)
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="archive-%d-%s.zip"`, a.ID, a.DataClass))
	c.Header("X-Content-SHA256", a.SHA256)
	c.Data(http.StatusOK, "application/zip", data)
}

// ArchiveVerify GET /api/compliance/retention/archives/:id/verify: the
// stored archive checked on its own (signature, checksums).
func (h *ComplianceHandler) ArchiveVerify(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	data, _, err := h.Retention.ArchiveContent(c.Request.Context(), org, id)
	if err != nil {
		cmpError(c, err)
		return
	}
	chk, err := retention.VerifyArchive(data)
	if err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, chk)
}

// ArchiveVerifyUpload POST /api/compliance/retention/archives/verify: an
// archive kept elsewhere, uploaded as the body (application/zip).
func (h *ComplianceHandler) ArchiveVerifyUpload(c *gin.Context) {
	data, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<30))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	chk, err := retention.VerifyArchive(data)
	if err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, chk)
}

// ── Integrity proofs ─────────────────────────────────────────────────────

// Proofs GET /api/compliance/integrity/proofs.
func (h *ComplianceHandler) Proofs(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Retention.Proofs(c.Request.Context(), org, intQuery(c, "limit"))
	if err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// ComputeProofs POST /api/compliance/integrity/proofs {"day": "2026-12-01"}:
// proves a day (UTC) for every group, when it is not proven yet.
func (h *ComplianceHandler) ComputeProofs(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var body struct {
		Day string `json:"day"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	day, err := time.Parse("2006-01-02", body.Day)
	if err != nil || !day.Before(time.Now().UTC().Truncate(24*time.Hour)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "day: a past day, YYYY-MM-DD (UTC)"})
		return
	}
	groups, err := h.Retention.ProofGroups(c.Request.Context(), org)
	if err != nil {
		cmpError(c, err)
		return
	}
	out := []retention.Proof{}
	for i := range groups {
		p, made, err := h.Retention.ComputeProof(c.Request.Context(), org, &groups[i], day)
		if err != nil {
			cmpError(c, err)
			return
		}
		if made {
			p.PerTag = nil
			out = append(out, *p)
		}
	}
	c.JSON(http.StatusOK, out)
}

// VerifyProof POST /api/compliance/integrity/proofs/:id/verify.
func (h *ComplianceHandler) VerifyProof(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	chk, err := h.Retention.VerifyProof(c.Request.Context(), org, id)
	if err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusOK, chk)
}

// ── Validation pack ──────────────────────────────────────────────────────

// ValidationPack GET /api/compliance/validation-pack?format=md|pdf|json.
func (h *ComplianceHandler) ValidationPack(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	p, err := validation.Build(c.Request.Context(), h.DB, org)
	if err != nil {
		cmpError(c, err)
		return
	}
	name := fmt.Sprintf("openedge-iq-oq-pack-org%d-%s", org, p.GeneratedAt.Format("20060102"))
	switch c.DefaultQuery("format", "md") {
	case "pdf":
		pdf, err := p.PDF()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "rendering the PDF: " + err.Error()})
			return
		}
		c.Header("Content-Disposition", `attachment; filename="`+name+`.pdf"`)
		c.Data(http.StatusOK, "application/pdf", pdf)
	case "json":
		c.JSON(http.StatusOK, p)
	default:
		c.Header("Content-Disposition", `attachment; filename="`+name+`.md"`)
		c.Data(http.StatusOK, "text/markdown; charset=utf-8", p.Markdown())
	}
}

// ── Signatures ───────────────────────────────────────────────────────────

// SignatureActions GET /api/compliance/signature-actions: the catalog, the
// organization's settings and the meanings.
func (h *ComplianceHandler) SignatureActions(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Sign.Settings(c.Request.Context(), org)
	if err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"actions": esign.Actions, "settings": list, "meanings": esign.AllMeanings})
}

// SaveSignatureAction PUT /api/compliance/signature-actions/:action.
func (h *ComplianceHandler) SaveSignatureAction(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var st esign.Setting
	if err := c.ShouldBindJSON(&st); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	st.Action = c.Param("action")
	if err := h.Sign.SaveSetting(c.Request.Context(), org, &st, mesUser(c)); err != nil {
		cmpError(c, err)
		return
	}
	saved, err := h.Sign.SettingFor(c.Request.Context(), org, st.Action)
	if err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusOK, saved)
}

// ListSignatures GET /api/compliance/signatures?record_type=&record_id=&action=&username=.
func (h *ComplianceHandler) ListSignatures(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Sign.List(c.Request.Context(), org, esign.ListFilter{RecordType: c.Query("record_type"), RecordID: c.Query("record_id"),
		Action: c.Query("action"), Username: c.Query("username"), Limit: intQuery(c, "limit")})
	if err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// ExportSignatures GET /api/compliance/signatures/export.csv.
func (h *ComplianceHandler) ExportSignatures(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Sign.List(c.Request.Context(), org, esign.ListFilter{RecordType: c.Query("record_type"), RecordID: c.Query("record_id"), Limit: 1000})
	if err != nil {
		cmpError(c, err)
		return
	}
	var b bytes.Buffer
	w := csvsafe.NewWriter(&b)
	_ = w.Write([]string{"id", "printed_name", "username", "meaning", "signed_at_utc", "local_time", "time_zone", "action",
		"record_type", "record_id", "record_sha256", "reason", "mfa", "manifest"})
	for i := range list {
		g := &list[i]
		_ = w.Write([]string{strconv.FormatInt(g.ID, 10), g.PrintedName, g.Username, g.Meaning, g.SignedAt.UTC().Format(time.RFC3339),
			g.LocalTime, g.TimeZone, g.Action, g.RecordType, g.RecordID, g.RecordHash, g.Reason, strconv.FormatBool(g.MFA), g.Manifest()})
	}
	w.Flush()
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="signatures-org%d.csv"`, org))
	c.Data(http.StatusOK, "text/csv; charset=utf-8", b.Bytes())
}

// GetSignature GET /api/compliance/signatures/:id: with whether the
// record still has the content signed.
func (h *ComplianceHandler) GetSignature(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	g, err := h.Sign.Get(c.Request.Context(), org, id)
	if err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"signature": g, "manifest": g.Manifest()})
}

// ApproveRecord POST /api/compliance/signatures {"record_type", "record_id",
// "signature": {...}}: signs a record (a recipe's release, a report, a
// day's HACCP log, the validation pack). Without a signature it answers 428
// with what the dialog needs.
func (h *ComplianceHandler) ApproveRecord(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var body struct {
		RecordType string `json:"record_type"`
		RecordID   string `json:"record_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.RecordType == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": `body: {"record_type": "recipe", "record_id": "3", "signature": {...}}`})
		return
	}
	content, author, err := esign.Record(c.Request.Context(), h.DB, org, body.RecordType, body.RecordID)
	if err != nil {
		cmpError(c, err)
		return
	}
	action := esign.ActionRecordApprove
	if body.RecordType == "recipe" {
		action = esign.ActionRecipeRelease
	}
	sig, ok := h.Sign.SignExplicit(c, org, &esign.Target{Action: action, RecordType: body.RecordType, RecordID: body.RecordID,
		Content: content, AuthorID: author})
	if !ok {
		return
	}
	c.JSON(http.StatusCreated, sig)
}

// ── Account policy ───────────────────────────────────────────────────────

// AccountPolicy GET /api/compliance/account-policy.
func (h *ComplianceHandler) AccountPolicy(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	p, err := esign.GetPolicy(c.Request.Context(), h.DB, org)
	if err != nil {
		cmpError(c, err)
		return
	}
	type shared struct {
		ID       int    `json:"id"`
		Username string `json:"username"`
	}
	list := []shared{}
	rows, err := h.DB.QueryContext(c.Request.Context(), `SELECT id, username FROM users WHERE org_id = $1 AND COALESCE(shared_account, false) ORDER BY username`, org)
	if err == nil {
		for rows.Next() {
			var s shared
			if rows.Scan(&s.ID, &s.Username) == nil {
				list = append(list, s)
			}
		}
		_ = rows.Close()
	}
	c.JSON(http.StatusOK, gin.H{"policy": p, "shared_accounts": list})
}

// SaveAccountPolicy PUT /api/compliance/account-policy.
func (h *ComplianceHandler) SaveAccountPolicy(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var p esign.Policy
	if err := c.ShouldBindJSON(&p); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := esign.SavePolicy(c.Request.Context(), h.DB, org, &p, mesUser(c)); err != nil {
		cmpError(c, err)
		return
	}
	saved, _ := esign.GetPolicy(c.Request.Context(), h.DB, org)
	c.JSON(http.StatusOK, saved)
}

// SetSharedAccount PUT /api/compliance/account-policy/shared-accounts/:user_id
// {"shared": true}: marks an account as shared (it then cannot sign).
func (h *ComplianceHandler) SetSharedAccount(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	uid, ok := idParam(c, "user_id")
	if !ok {
		return
	}
	var body struct {
		Shared bool `json:"shared"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	res, err := h.DB.ExecContext(c.Request.Context(), `UPDATE users SET shared_account = $3 WHERE id = $1 AND org_id = $2`, uid, org, body.Shared)
	if err != nil {
		cmpError(c, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"user_id": uid, "shared": body.Shared})
}

// ── Access reviews ───────────────────────────────────────────────────────

// AccessReviews GET /api/compliance/access-reviews.
func (h *ComplianceHandler) AccessReviews(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := esign.ListReviews(c.Request.Context(), h.DB, org)
	if err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// OpenAccessReview POST /api/compliance/access-reviews: opens a review now.
func (h *ComplianceHandler) OpenAccessReview(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	r, err := esign.CreateReview(c.Request.Context(), h.DB, org, 14)
	if err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusCreated, r)
}

// GetAccessReview GET /api/compliance/access-reviews/:id.
func (h *ComplianceHandler) GetAccessReview(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	r, err := esign.GetReview(c.Request.Context(), h.DB, org, int(id))
	if err != nil {
		cmpError(c, err)
		return
	}
	c.JSON(http.StatusOK, r)
}

// SignAccessReview POST /api/compliance/access-reviews/:id/sign {"notes",
// "signature"}: the administrator signs the review off.
func (h *ComplianceHandler) SignAccessReview(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		Notes string `json:"notes"`
	}
	if c.Request.ContentLength > 0 {
		_ = c.ShouldBindJSON(&body)
	}
	if len(body.Notes) > 4000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "notes are at most 4000 characters"})
		return
	}
	r, err := esign.GetReview(c.Request.Context(), h.DB, org, int(id))
	if err != nil {
		cmpError(c, err)
		return
	}
	if r.Status != "open" {
		c.JSON(http.StatusConflict, gin.H{"error": "the review is already completed"})
		return
	}
	sig, ok := h.Sign.SignExplicit(c, org, &esign.Target{Action: esign.ActionAccessReviewSign, RecordType: "access_review",
		RecordID: strconv.Itoa(r.ID), Content: esign.ReviewContent(r)})
	if !ok {
		return
	}
	if err := esign.CompleteReview(c.Request.Context(), h.DB, org, r.ID, sig.ID, mesUser(c), strings.TrimSpace(body.Notes)); err != nil {
		cmpError(c, err)
		return
	}
	r, _ = esign.GetReview(c.Request.Context(), h.DB, org, r.ID)
	c.JSON(http.StatusOK, gin.H{"review": r, "signature": sig})
}

// signatureGate asks the signature service, when there is one, before an
// action: false means the request has been answered.
func signatureGate(c *gin.Context, org int, t *esign.Target) (*esign.Signature, bool) {
	if Signatures == nil || middleware.IsGlobalAdmin(c) && org <= 0 {
		return nil, true
	}
	return Signatures.Gate(c, org, t)
}
