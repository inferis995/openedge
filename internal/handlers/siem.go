package handlers

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/siem"
)

// SIEMHandler serves the SIEM export of the Sicurezza OT pack (docs/modules/SIEM.md)
// under /api/siem: an organization's administrators manage its
// destinations; a global administrator manages the platform-wide ones
// (scope=platform), which receive every organization's events.
type SIEMHandler struct {
	Store  *siem.Store
	Sender *siem.Sender
}

func (h *SIEMHandler) fail(c *gin.Context, err error) {
	storeError(c, err, siem.ErrNotFound, siem.IsValidation)
}

// scope is the organization the request works on (0: the platform).
func (h *SIEMHandler) scope(c *gin.Context) (int, bool) {
	if c.Query("scope") == "platform" {
		if !middleware.IsGlobalAdmin(c) {
			c.JSON(http.StatusForbidden, gin.H{"error": "platform-wide destinations are the global administrator's"})
			return 0, false
		}
		return 0, true
	}
	org, ok := orgOf(c)
	if !ok {
		return 0, false
	}
	return org, true
}

func (h *SIEMHandler) log(c *gin.Context, org int, action string, d *siem.Destination, extra map[string]interface{}) {
	det := map[string]interface{}{}
	if org > 0 {
		det["org_id"] = org
	} else {
		det["scope"] = "platform"
	}
	if d != nil {
		det["destination_id"], det["name"], det["transport"], det["format"], det["enabled"] = d.ID, d.Name, d.Transport, d.Format, d.Enabled
	}
	for k, v := range extra {
		det[k] = v
	}
	audit.Log(c, h.Store.DB, audit.Entry{Action: action, Success: true, Details: det})
}

// Meta GET /api/siem/meta: transports, formats, categories, and an example
// event in every format (the field mapping, live).
func (h *SIEMHandler) Meta(c *gin.Context) {
	org, _ := middleware.GetOrganizationID(c)
	var op *int
	if org > 0 {
		op = &org
	}
	e := siem.TestEvent(op, "")
	e.Payload["username"], e.Payload["src_ip"], e.Payload["event"], e.Payload["action"], e.Payload["outcome"] = "mario.rossi", "192.0.2.10", "login_failed", "login", "failure"
	e.Category, e.Severity, e.UID = "auth", 5, "audit:12345"
	o := siem.Options{Hostname: "openedge.example", Version: "1"}
	examples := map[string]string{}
	for _, f := range []string{"rfc5424", "cef", "leef", "json", "splunk_hec", "elastic_bulk"} {
		examples[f] = siem.Format(f, &e, &o, false)
	}
	o.BOM = false
	examples["cef_syslog"] = siem.Format("cef", &e, &o, true)
	c.JSON(http.StatusOK, gin.H{"transports": siem.Transports, "syslog_formats": siem.SyslogFormats, "http_formats": siem.HTTPFormats,
		"categories": siem.Categories, "examples": examples, "global_admin": middleware.IsGlobalAdmin(c)})
}

// List GET /api/siem/destinations[?scope=platform].
func (h *SIEMHandler) List(c *gin.Context) {
	org, ok := h.scope(c)
	if !ok {
		return
	}
	list, err := h.Store.List(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// Get GET /api/siem/destinations/:id.
func (h *SIEMHandler) Get(c *gin.Context) {
	org, ok := h.scope(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	d, err := h.Store.Get(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

// Save POST /api/siem/destinations, PUT …/:id.
func (h *SIEMHandler) Save(c *gin.Context) {
	org, ok := h.scope(c)
	if !ok {
		return
	}
	var id int64
	if c.Param("id") != "" {
		if id, ok = id64(c, "id"); !ok {
			return
		}
	}
	var in siem.Input
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	d, err := h.Store.Save(c.Request.Context(), org, id, &in, username(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	if id == 0 {
		h.log(c, org, "siem.destination.create", d, nil)
		c.JSON(http.StatusCreated, d)
		return
	}
	h.log(c, org, "siem.destination.update", d, nil)
	c.JSON(http.StatusOK, d)
}

// Delete DELETE /api/siem/destinations/:id.
func (h *SIEMHandler) Delete(c *gin.Context) {
	org, ok := h.scope(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	d, err := h.Store.Get(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	if err := h.Store.Delete(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "siem.destination.delete", d, nil)
	c.Status(http.StatusNoContent)
}

// Test POST /api/siem/destinations/:id/test: one synthetic event now.
func (h *SIEMHandler) Test(c *gin.Context) {
	org, ok := h.scope(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	d, err := h.Store.Get(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	var op *int
	var name string
	if org > 0 {
		op = &org
		_ = h.Store.DB.QueryRowContext(ctx, `SELECT name FROM organizations WHERE id = $1`, org).Scan(&name)
	}
	took, err := h.Sender.Test(ctx, d, op, name)
	out := gin.H{"ok": err == nil, "latency_ms": took.Milliseconds()}
	if err != nil {
		out["error"] = err.Error()
	}
	h.log(c, org, "siem.destination.test", d, gin.H{"ok": err == nil})
	c.JSON(http.StatusOK, out)
}

// Retry POST /api/siem/destinations/:id/retry: try now, without waiting
// for the backoff.
func (h *SIEMHandler) Retry(c *gin.Context) {
	org, ok := h.scope(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if _, err := h.Store.Get(ctx, org, id); err != nil {
		h.fail(c, err)
		return
	}
	if _, err := h.Store.DB.ExecContext(ctx, `UPDATE siem_destinations SET next_attempt_at = NOW() WHERE id = $1`, id); err != nil {
		h.fail(c, err)
		return
	}
	res, err := h.Sender.Drain(ctx, id)
	out := gin.H{"sent": res.Sent, "rejected": res.Rejected, "ran": res.Ran}
	if err != nil {
		out["error"] = err.Error()
	}
	d, gerr := h.Store.Get(ctx, org, id)
	if gerr == nil {
		out["destination"] = d
	}
	c.JSON(http.StatusOK, out)
}

// Purge POST /api/siem/destinations/:id/purge: empty the queue (the
// events are counted as dropped).
func (h *SIEMHandler) Purge(c *gin.Context) {
	org, ok := h.scope(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	n, err := h.Store.Purge(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "siem.destination.purge", nil, gin.H{"destination_id": id, "dropped": n})
	c.JSON(http.StatusOK, gin.H{"dropped": n, "at": time.Now().UTC()})
}
