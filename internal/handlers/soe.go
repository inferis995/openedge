package handlers

import (
	"bytes"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
	"github.com/ralph/industrial-edge-middleware/internal/soe"
)

// The sequence of events (internal/soe, docs/modules/SOE.md): every member
// reads it, administrators flag the tags. Read-only otherwise: the events are
// what the devices reported.

// SOEHandler serves /api/soe.
type SOEHandler struct {
	DB *sql.DB
	// Reload tells the recorder a flag changed (nil: it finds out within its refresh).
	Reload func()
}

// MaxSOEWindow is the longest window one query reads.
const MaxSOEWindow = 31 * 24 * time.Hour

// soeQuery reads the request's window and filters; the default window is
// the last hour, the default first-out window one second.
func (h *SOEHandler) soeQuery(c *gin.Context, org int) (*soe.Filter, time.Duration, *time.Location, bool) {
	loc := orgzone.Load(c.Request.Context(), h.DB, org).Location(queryInt(c, "site_id"), time.Local)
	to := time.Now()
	from := to.Add(-time.Hour)
	bad := func(msg string) (*soe.Filter, time.Duration, *time.Location, bool) {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return nil, 0, nil, false
	}
	if v := c.Query("from"); v != "" {
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return bad("from: RFC 3339")
		}
		from = t
	}
	if v := c.Query("to"); v != "" {
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return bad("to: RFC 3339")
		}
		to = t
	}
	if !to.After(from) || to.Sub(from) > MaxSOEWindow {
		return bad("the window is from < to, at most 31 days")
	}
	f := &soe.Filter{From: from, To: to, SiteID: queryInt(c, "site_id"), AreaID: queryInt(c, "area_id"), GatewayID: queryInt(c, "gateway_id"),
		Alarms: c.DefaultQuery("alarms", "true") != "false", Limit: queryInt(c, "limit")}
	for _, s := range strings.Split(c.Query("tag_ids"), ",") {
		if id, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && id > 0 {
			f.TagIDs = append(f.TagIDs, id)
		}
	}
	window := time.Second
	if v := c.Query("window_ms"); v != "" {
		ms, err := strconv.Atoi(v)
		if err != nil || ms < 0 || ms > 3_600_000 {
			return bad("window_ms: 0 to 3600000")
		}
		window = time.Duration(ms) * time.Millisecond
	}
	return f, window, loc, true
}

// Events handles GET /api/soe/events: the sequence in the window, ordered,
// with each burst's first event (first_out).
func (h *SOEHandler) Events(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	f, window, _, ok := h.soeQuery(c, org)
	if !ok {
		return
	}
	list, err := soe.Query(c.Request.Context(), h.DB, org, f)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	soe.Mark(list, window)
	limit := f.Limit
	if limit <= 0 || limit > soe.MaxEvents {
		limit = soe.MaxEvents
	}
	c.JSON(http.StatusOK, gin.H{"events": list, "from": f.From, "to": f.To, "window_ms": window.Milliseconds(),
		"truncated": len(list) >= limit})
}

// Export handles GET /api/soe/export.csv and /export.pdf.
func (h *SOEHandler) Export(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	f, window, loc, ok := h.soeQuery(c, org)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	list, err := soe.Query(ctx, h.DB, org, f)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	soe.Mark(list, window)
	stamp := time.Now().In(loc).Format("20060102-150405")
	if strings.HasSuffix(c.Request.URL.Path, ".csv") {
		var buf bytes.Buffer
		if werr := soe.WriteCSV(&buf, list, loc); werr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": werr.Error()})
			return
		}
		c.Header("Content-Disposition", `attachment; filename="soe-`+stamp+`.csv"`)
		c.Data(http.StatusOK, "text/csv; charset=utf-8", buf.Bytes())
		return
	}
	lang := c.DefaultQuery("lang", "it")
	var orgName string
	_ = h.DB.QueryRowContext(ctx, `SELECT name FROM organizations WHERE id = $1`, org).Scan(&orgName)
	title := "Sequenza eventi (SOE)"
	if lang == "en" {
		title = "Sequence of events (SOE)"
	}
	doc := &reports.Document{Title: title, Organization: orgName, From: f.From, To: f.To,
		Period: soe.TimeText(f.From, loc) + " – " + soe.TimeText(f.To, loc), Zone: loc.String(), GeneratedAt: time.Now(),
		Language: lang, Landscape: true, Blocks: []reports.Block{soe.Block(list, loc, lang, len(list) >= soe.MaxEvents)}}
	pdf, err := reports.RenderPDF(doc)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.Header("Content-Disposition", `attachment; filename="soe-`+stamp+`.pdf"`)
	c.Data(http.StatusOK, "application/pdf", pdf)
}

// Tags handles GET /api/soe/tags: the organization's tags with their soe
// flag (?flagged=true: only the flagged ones) and whether their protocol
// forwards the device's time.
func (h *SOEHandler) Tags(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	list, err := soe.Tags(c.Request.Context(), h.DB, org, c.Query("flagged") == "true")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, list)
}

// SetTag handles PUT /api/soe/tags/:id {"soe": true|false} (administrators).
func (h *SOEHandler) SetTag(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	var body struct {
		SOE *bool `json:"soe"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.SOE == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": `body: {"soe": true|false}`})
		return
	}
	tx, err := signedTx(c, h.DB)
	if err == nil {
		defer func() { _ = tx.Rollback() }()
		if err = soe.SetFlag(c.Request.Context(), tx, org, id, *body.SOE); err == nil {
			err = tx.Commit()
		}
	}
	if errors.Is(err, soe.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "tag not found", "code": "not_found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	audit.Log(c, h.DB, audit.Entry{Action: "soe.tag", Success: true, Details: map[string]interface{}{"org_id": org, "tag_id": id, "soe": *body.SOE}})
	if h.Reload != nil {
		h.Reload()
	}
	c.JSON(http.StatusOK, gin.H{"tag_id": id, "soe": *body.SOE})
}
