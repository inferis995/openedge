package handlers

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
	"github.com/ralph/industrial-edge-middleware/internal/shiftlog"
)

// The shift logbook (internal/shiftlog, docs/modules/SHIFT_LOG.md): every
// member reads it, operators write entries, corrections and handovers and
// acknowledge a handover, administrators set the automatic entries and
// verify the chain. Entries are never changed nor removed. Every query is
// limited to the request's organization.

// ShiftLogHandler serves /api/shift-log.
type ShiftLogHandler struct {
	DB    *sql.DB
	Store *shiftlog.Store
}

// NewShiftLogHandler builds the handler.
func NewShiftLogHandler(db *sql.DB) *ShiftLogHandler {
	return &ShiftLogHandler{DB: db, Store: &shiftlog.Store{DB: db}}
}

func shiftLogError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, shiftlog.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found", "code": "not_found"})
	case errors.Is(err, shiftlog.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_entry"})
	case errors.Is(err, shiftlog.ErrSelfAck):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "self_acknowledgement"})
	case errors.Is(err, shiftlog.ErrConflict):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "conflict"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
}

// requestVia says which client made a request: the MCP server, an API key,
// or a person's session.
func requestVia(c *gin.Context) string {
	if strings.EqualFold(strings.TrimSpace(c.GetHeader(esign.ClientHeader)), "mcp") {
		return "mcp"
	}
	if c.GetHeader("X-API-Key") != "" {
		return "api"
	}
	if _, ok := c.Get(middleware.APIKeyContextKey); ok {
		return "api"
	}
	return "web"
}

// shiftLogAuthor fills the entry's author from the request.
func shiftLogAuthor(c *gin.Context, in *shiftlog.NewEntry) {
	in.AuthorID = userPtr(c)
	in.Author, _ = middleware.GetUsername(c)
	if in.Author == "" && in.AuthorID != nil {
		in.Author = "user " + strconv.Itoa(*in.AuthorID)
	}
	in.Via = requestVia(c)
}

// parseWhen reads a time parameter: RFC 3339, or a day (YYYY-MM-DD) on loc's clock.
func parseWhen(v string, loc *time.Location) (*time.Time, error) {
	if v == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return &t, nil
	}
	t, err := time.ParseInLocation("2006-01-02", v, loc)
	if err != nil {
		return nil, fmt.Errorf("time %q: RFC 3339 or YYYY-MM-DD", v)
	}
	return &t, nil
}

// shiftLogFilter reads a list's filter; without from, the last 24 hours.
func (h *ShiftLogHandler) shiftLogFilter(c *gin.Context, org int) (*shiftlog.Filter, *time.Location, bool) {
	loc := orgzone.Load(c.Request.Context(), h.DB, org).Location(queryInt(c, "site_id"), time.Local)
	from, err := parseWhen(c.Query("from"), loc)
	if err == nil {
		var to *time.Time
		to, err = parseWhen(c.Query("to"), loc)
		if err == nil {
			f := &shiftlog.Filter{From: from, To: to, SiteID: queryInt(c, "site_id"), ShiftID: queryInt(c, "shift_id"),
				Category: c.Query("category"), Kind: c.Query("kind"), Text: strings.TrimSpace(c.Query("q")),
				PendingOnly: c.Query("pending") == "true", Limit: queryInt(c, "limit"), Ascending: c.Query("order") == "asc"}
			if f.From == nil && !f.PendingOnly {
				d := time.Now().Add(-24 * time.Hour)
				f.From = &d
			}
			if to != nil && len(c.Query("to")) == 10 {
				// A day names the whole day.
				end := to.AddDate(0, 0, 1)
				f.To = &end
			}
			return f, loc, true
		}
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	return nil, nil, false
}

// ListEntries handles GET /api/shift-log/entries.
func (h *ShiftLogHandler) ListEntries(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	f, _, ok := h.shiftLogFilter(c, org)
	if !ok {
		return
	}
	list, err := h.Store.List(c.Request.Context(), org, f)
	if err != nil {
		shiftLogError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetEntry handles GET /api/shift-log/entries/:id: the entry with its
// corrections and, for a handover, the acknowledgement.
func (h *ShiftLogHandler) GetEntry(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	thread, err := h.Store.Thread(c.Request.Context(), org, int64(id))
	if err != nil {
		shiftLogError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"entry": thread[0], "thread": thread})
}

// AddEntry handles POST /api/shift-log/entries: a note, a correction of an
// entry (ref_id) or a handover (open_items). An acknowledgement goes through
// /entries/:id/ack.
func (h *ShiftLogHandler) AddEntry(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	var in shiftlog.NewEntry
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if in.Kind == "" {
		in.Kind = shiftlog.KindNote
	}
	switch in.Kind {
	case shiftlog.KindNote, shiftlog.KindCorrection, shiftlog.KindHandover:
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "kind is note, correction or handover", "code": "invalid_entry"})
		return
	}
	shiftLogAuthor(c, &in)
	h.append(c, org, &in, http.StatusCreated)
}

func (h *ShiftLogHandler) append(c *gin.Context, org int, in *shiftlog.NewEntry, status int) {
	e, err := h.Store.Append(c.Request.Context(), org, in)
	if err != nil {
		shiftLogError(c, err)
		return
	}
	// The entry's hash in the audit trail: the logbook is anchored in the
	// audit chain (and its signed anchors) too.
	audit.Log(c, h.DB, audit.Entry{Action: "shiftlog." + e.Kind, Success: true, Details: map[string]interface{}{
		"org_id": org, "entry_id": e.ID, "seq": e.Seq, "hash": e.Hash, "ref_id": e.RefID, "category": e.Category}})
	c.JSON(status, e)
}

// AckHandover handles POST /api/shift-log/entries/:id/ack: the incoming
// operator acknowledges a handover. A person's own session only: never the
// MCP server, an API key or a delegated token, and never the author.
func (h *ShiftLogHandler) AckHandover(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	if !esign.Interactive(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "a handover is acknowledged by the incoming operator in person, from the web UI or the CLI: not by an agent, an API key or a delegated token",
			"code": "not_interactive"})
		return
	}
	var body struct {
		Comment string `json:"comment"`
	}
	_ = c.ShouldBindJSON(&body)
	ref := int64(id)
	in := shiftlog.NewEntry{Kind: shiftlog.KindAck, Text: body.Comment, RefID: &ref}
	shiftLogAuthor(c, &in)
	h.append(c, org, &in, http.StatusCreated)
}

// Current handles GET /api/shift-log/current: the shift running now, the
// handovers waiting for acknowledgement and the last handover.
func (h *ShiftLogHandler) Current(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var site *int
	if s := queryInt(c, "site_id"); s > 0 {
		site = &s
	}
	pending, err := h.Store.List(ctx, org, &shiftlog.Filter{PendingOnly: true, SiteID: queryInt(c, "site_id"), Limit: 50})
	if err != nil {
		shiftLogError(c, err)
		return
	}
	last, err := h.Store.List(ctx, org, &shiftlog.Filter{Kind: shiftlog.KindHandover, SiteID: queryInt(c, "site_id"), Limit: 1,
		From: &time.Time{}})
	if err != nil {
		shiftLogError(c, err)
		return
	}
	out := gin.H{"shift": h.Store.ShiftAt(ctx, org, site, time.Now()), "pending_handovers": pending, "last_handover": nil}
	if len(last) > 0 {
		out["last_handover"] = last[0]
	}
	c.JSON(http.StatusOK, out)
}

// Export handles GET /api/shift-log/export.csv and /export.pdf: the
// filtered entries, oldest first.
func (h *ShiftLogHandler) Export(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	f, loc, ok := h.shiftLogFilter(c, org)
	if !ok {
		return
	}
	f.Ascending = true
	if f.Limit <= 0 {
		f.Limit = 5000
	}
	ctx := c.Request.Context()
	list, err := h.Store.List(ctx, org, f)
	if err != nil {
		shiftLogError(c, err)
		return
	}
	stamp := time.Now().In(loc).Format("20060102-1504")
	if strings.HasSuffix(c.Request.URL.Path, ".csv") {
		var buf bytes.Buffer
		if werr := shiftlog.WriteCSV(&buf, list, loc); werr != nil {
			shiftLogError(c, werr)
			return
		}
		c.Header("Content-Disposition", `attachment; filename="giornale-turno-`+stamp+`.csv"`)
		c.Data(http.StatusOK, "text/csv; charset=utf-8", buf.Bytes())
		return
	}
	lang := c.DefaultQuery("lang", "it")
	var orgName string
	_ = h.DB.QueryRowContext(ctx, `SELECT name FROM organizations WHERE id = $1`, org).Scan(&orgName)
	doc := &reports.Document{Title: map[bool]string{true: "Shift logbook", false: "Giornale di turno"}[lang == "en"],
		Organization: orgName, Zone: loc.String(), GeneratedAt: time.Now(), Language: lang, Landscape: true,
		Blocks: []reports.Block{shiftlog.Block(list, loc, lang)}}
	if f.From != nil {
		doc.From = *f.From
		doc.Period = f.From.In(loc).Format("2006-01-02 15:04")
	}
	if f.To != nil {
		doc.To = *f.To
		doc.Period += " – " + f.To.In(loc).Format("2006-01-02 15:04")
	}
	pdf, err := reports.RenderPDF(doc)
	if err != nil {
		shiftLogError(c, err)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="giornale-turno-`+stamp+`.pdf"`)
	c.Data(http.StatusOK, "application/pdf", pdf)
}

// Verify handles GET /api/shift-log/verify: every entry's hash and link
// recomputed, the first broken one named.
func (h *ShiftLogHandler) Verify(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	res, err := h.Store.Verify(c.Request.Context(), org)
	if err != nil {
		shiftLogError(c, err)
		return
	}
	audit.Log(c, h.DB, audit.Entry{Action: "shiftlog.verify", Success: res.OK, Details: map[string]interface{}{
		"org_id": org, "checked": res.Checked, "head_seq": res.HeadSeq, "ok": res.OK}})
	c.JSON(http.StatusOK, res)
}

// GetSettings handles GET /api/shift-log/settings.
func (h *ShiftLogHandler) GetSettings(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	st, err := h.Store.GetSettings(c.Request.Context(), org)
	if err != nil {
		shiftLogError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

// SaveSettings handles PUT /api/shift-log/settings (administrators).
func (h *ShiftLogHandler) SaveSettings(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	var st shiftlog.Settings
	if err := c.ShouldBindJSON(&st); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.Store.SaveSettings(c.Request.Context(), org, &st); err != nil {
		shiftLogError(c, err)
		return
	}
	audit.Log(c, h.DB, audit.Entry{Action: "shiftlog.settings", Success: true, Details: map[string]interface{}{"org_id": org, "settings": st}})
	c.JSON(http.StatusOK, st)
}
