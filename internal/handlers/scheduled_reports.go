package handlers

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// ScheduledReportsHandler serves report templates, band calendars,
// schedules, the queue and the archive (internal/reports, docs/REPORTS.md).
// Everything is scoped to the organization of the request: a row of another
// organization answers 404, like one that does not exist.
type ScheduledReportsHandler struct {
	svc *reports.Service
}

func NewScheduledReportsHandler(svc *reports.Service) *ScheduledReportsHandler {
	return &ScheduledReportsHandler{svc: svc}
}

func reportOrg(c *gin.Context) (int, bool) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok || orgID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "choose an organization (X-Organization-ID)"})
		return 0, false
	}
	return orgID, true
}

func reportUser(c *gin.Context) string {
	if u, ok := middleware.GetUsername(c); ok {
		return u
	}
	return ""
}

func reportID(c *gin.Context, name string) (int, bool) {
	id, err := strconv.Atoi(c.Param(name))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid " + name})
		return 0, false
	}
	return id, true
}

// reportFail maps the package's errors to HTTP answers.
func reportFail(c *gin.Context, err error) {
	var ve *reports.ValidationError
	switch {
	case errors.As(err, &ve):
		c.JSON(http.StatusBadRequest, gin.H{"error": ve.Msg})
	case errors.Is(err, reports.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	default:
		log.Printf("[REPORTS] %s %s: %v", c.Request.Method, c.FullPath(), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the report could not be processed"})
	}
}

// Meta handles GET /api/reports/meta: what a template can contain — section
// types, aggregates, the shipped calendars and templates.
func (h *ScheduledReportsHandler) Meta(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"section_types":     []string{reports.SectionTable, reports.SectionChart, reports.SectionKPI, reports.SectionAlarms, reports.SectionText},
		"aggregates":        reports.Aggregates,
		"formats":           reports.Formats,
		"period_kinds":      []string{reports.PeriodDay, reports.PeriodWeek, reports.PeriodMonth, reports.PeriodCustom},
		"preset_calendars":  reports.Presets,
		"shipped_templates": reports.ShippedTemplates,
		"server_timezone":   reports.ServerZone().String(),
	})
}

// ---- settings -------------------------------------------------------------------

func (h *ScheduledReportsHandler) GetSettings(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	s, err := h.svc.Store.GetSettings(c.Request.Context(), org)
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusOK, s)
}

func (h *ScheduledReportsHandler) PutSettings(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	s := reports.DefaultSettings()
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.svc.Store.PutSettings(c.Request.Context(), org, s); err != nil {
		reportFail(c, err)
		return
	}
	h.GetSettings(c)
}

// ---- calendars ------------------------------------------------------------------

func (h *ScheduledReportsHandler) ListCalendars(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	list, err := h.svc.Store.ListCalendars(c.Request.Context(), org)
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"calendars": list, "presets": reports.Presets})
}

func (h *ScheduledReportsHandler) GetCalendar(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	id, ok := reportID(c, "id")
	if !ok {
		return
	}
	cal, err := h.svc.Store.GetCalendar(c.Request.Context(), org, id)
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusOK, cal)
}

func (h *ScheduledReportsHandler) saveCalendar(c *gin.Context, id int) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	var row reports.CalendarRow
	if err := c.ShouldBindJSON(&row); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	row.ID = id
	saved, err := h.svc.Store.SaveCalendar(c.Request.Context(), org, &row)
	if err != nil {
		reportFail(c, err)
		return
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, saved)
}

func (h *ScheduledReportsHandler) CreateCalendar(c *gin.Context) { h.saveCalendar(c, 0) }

func (h *ScheduledReportsHandler) UpdateCalendar(c *gin.Context) {
	if id, ok := reportID(c, "id"); ok {
		h.saveCalendar(c, id)
	}
}

func (h *ScheduledReportsHandler) DeleteCalendar(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	id, ok := reportID(c, "id")
	if !ok {
		return
	}
	if err := h.svc.Store.DeleteCalendar(c.Request.Context(), org, id); err != nil {
		reportFail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ---- templates ------------------------------------------------------------------

func (h *ScheduledReportsHandler) ListTemplates(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	list, err := h.svc.Store.ListTemplates(c.Request.Context(), org)
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *ScheduledReportsHandler) GetTemplate(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	id, ok := reportID(c, "id")
	if !ok {
		return
	}
	t, err := h.svc.Store.GetTemplate(c.Request.Context(), org, id)
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusOK, t)
}

func (h *ScheduledReportsHandler) saveTemplate(c *gin.Context, id int) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	var t reports.Template
	if err := c.ShouldBindJSON(&t); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	t.ID = id
	saved, err := h.svc.Store.SaveTemplate(c.Request.Context(), org, &t, reportUser(c))
	if err != nil {
		reportFail(c, err)
		return
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, saved)
}

func (h *ScheduledReportsHandler) CreateTemplate(c *gin.Context) { h.saveTemplate(c, 0) }

func (h *ScheduledReportsHandler) UpdateTemplate(c *gin.Context) {
	if id, ok := reportID(c, "id"); ok {
		h.saveTemplate(c, id)
	}
}

func (h *ScheduledReportsHandler) DeleteTemplate(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	id, ok := reportID(c, "id")
	if !ok {
		return
	}
	if err := h.svc.Store.DeleteTemplate(c.Request.Context(), org, id); err != nil {
		reportFail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// runRequest is the body of preview and run.
type runRequest struct {
	Period     reports.PeriodSpec `json:"period"`
	Timezone   string             `json:"timezone"`
	Format     string             `json:"format"`  // preview: pdf (default) or xlsx
	Formats    []string           `json:"formats"` // run
	Recipients reports.Recipients `json:"recipients"`
	// Definition: preview an unsaved template (the editor's "preview").
	Definition *reports.Definition `json:"definition"`
}

func sendReportFile(c *gin.Context, name, format string, data []byte) {
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, reports.ContentTypes[format], data)
}

// preview generates a report now and returns the file: nothing is archived
// or sent.
func (h *ScheduledReportsHandler) preview(c *gin.Context, def *reports.Definition, req *runRequest) {
	org, _ := middleware.GetOrganizationID(c)
	ctx := c.Request.Context()
	format := req.Format
	if format == "" {
		format = "pdf"
	}
	if format != "pdf" && format != "xlsx" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "format is pdf or xlsx"})
		return
	}
	if req.Period.Kind == "" {
		req.Period = reports.PeriodSpec{Kind: reports.PeriodDay, Offset: -1}
	}
	if err := req.Period.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if _, err := reports.LoadZone(req.Timezone); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	loc, err := h.svc.Zone(ctx, org, req.Timezone, def)
	if err != nil {
		reportFail(c, err)
		return
	}
	from, to, err := req.Period.Resolve(time.Now(), loc)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	g, err := h.svc.Generate(ctx, org, def, req.Period.Kind, from, to, loc, []string{format})
	if err != nil {
		reportFail(c, err)
		return
	}
	sendReportFile(c, reports.FileName(def.Title, from, req.Period.Kind, format), format, g.Files[format])
}

// PreviewTemplate handles POST /api/reports/templates/:id/preview.
func (h *ScheduledReportsHandler) PreviewTemplate(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	id, ok := reportID(c, "id")
	if !ok {
		return
	}
	var req runRequest
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	t, err := h.svc.Store.GetTemplate(c.Request.Context(), org, id)
	if err != nil {
		reportFail(c, err)
		return
	}
	h.preview(c, &t.Definition, &req)
}

// Preview handles POST /api/reports/preview: an unsaved definition, checked
// like a saved one (tags of the organization only).
func (h *ScheduledReportsHandler) Preview(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	var req runRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.Definition == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "definition is required"})
		return
	}
	def := *req.Definition
	if err := h.svc.Store.CheckDefinition(c.Request.Context(), org, &def); err != nil {
		reportFail(c, err)
		return
	}
	h.preview(c, &def, &req)
}

// RunTemplate handles POST /api/reports/templates/:id/run: queue a run over a
// period, archived and sent to the recipients given.
func (h *ScheduledReportsHandler) RunTemplate(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	id, ok := reportID(c, "id")
	if !ok {
		return
	}
	var req runRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	j, err := h.svc.EnqueueTemplate(c.Request.Context(), org, id, req.Period, req.Timezone, req.Formats, req.Recipients, reportUser(c))
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusAccepted, j)
}

// ---- schedules ------------------------------------------------------------------

func (h *ScheduledReportsHandler) ListSchedules(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	tid, _ := strconv.Atoi(c.Query("template_id"))
	list, err := h.svc.Store.ListSchedules(c.Request.Context(), org, tid)
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *ScheduledReportsHandler) GetSchedule(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	id, ok := reportID(c, "id")
	if !ok {
		return
	}
	s, err := h.svc.Store.GetSchedule(c.Request.Context(), org, id)
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusOK, s)
}

func (h *ScheduledReportsHandler) saveSchedule(c *gin.Context, id int) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	s := reports.Schedule{Enabled: true}
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s.ID = id
	saved, err := h.svc.Store.SaveSchedule(c.Request.Context(), org, &s, reportUser(c), time.Now())
	if err != nil {
		reportFail(c, err)
		return
	}
	h.svc.Kick()
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, saved)
}

func (h *ScheduledReportsHandler) CreateSchedule(c *gin.Context) { h.saveSchedule(c, 0) }

func (h *ScheduledReportsHandler) UpdateSchedule(c *gin.Context) {
	if id, ok := reportID(c, "id"); ok {
		h.saveSchedule(c, id)
	}
}

func (h *ScheduledReportsHandler) DeleteSchedule(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	id, ok := reportID(c, "id")
	if !ok {
		return
	}
	if err := h.svc.Store.DeleteSchedule(c.Request.Context(), org, id); err != nil {
		reportFail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// RunSchedule handles POST /api/reports/schedules/:id/run: run it now.
func (h *ScheduledReportsHandler) RunSchedule(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	id, ok := reportID(c, "id")
	if !ok {
		return
	}
	j, err := h.svc.EnqueueSchedule(c.Request.Context(), org, id, reportUser(c))
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusAccepted, j)
}

// ---- jobs -----------------------------------------------------------------------

func (h *ScheduledReportsHandler) ListJobs(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	sid, _ := strconv.Atoi(c.Query("schedule_id"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	list, err := h.svc.Store.ListJobs(c.Request.Context(), org, sid, limit)
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *ScheduledReportsHandler) GetJob(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	j, err := h.svc.Store.GetJob(c.Request.Context(), org, id)
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusOK, j)
}

// ---- archive --------------------------------------------------------------------

func archiveID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return 0, false
	}
	return id, true
}

func (h *ScheduledReportsHandler) ListArchive(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	sid, _ := strconv.Atoi(c.Query("schedule_id"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	list, err := h.svc.Store.ListArchive(c.Request.Context(), org, sid, limit)
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *ScheduledReportsHandler) GetArchive(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	id, ok := archiveID(c)
	if !ok {
		return
	}
	a, err := h.svc.Store.GetArchive(c.Request.Context(), org, id)
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusOK, a)
}

// DownloadArchive handles GET /api/reports/archive/:id/files/:format.
func (h *ScheduledReportsHandler) DownloadArchive(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	id, ok := archiveID(c)
	if !ok {
		return
	}
	format := c.Param("format")
	data, a, err := h.svc.Store.File(c.Request.Context(), org, id, format)
	if err != nil {
		reportFail(c, err)
		return
	}
	loc, _ := reports.LoadZone(a.Timezone)
	sendReportFile(c, reports.FileName(a.Title, a.PeriodFrom.In(loc), a.PeriodKind, format), format, data)
}

// ArchiveLink handles POST /api/reports/archive/:id/link: a signed link to
// share a file with somebody who has no account.
func (h *ScheduledReportsHandler) ArchiveLink(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	id, ok := archiveID(c)
	if !ok {
		return
	}
	var req struct {
		Format     string `json:"format"`
		TTLHours   int    `json:"ttl_hours"`
		TTLSeconds int    `json:"ttl_seconds"` // a short-lived link ("for the next ten minutes")
	}
	_ = c.ShouldBindJSON(&req)
	if req.Format == "" {
		req.Format = "pdf"
	}
	ttl := time.Duration(req.TTLHours)*time.Hour + time.Duration(req.TTLSeconds)*time.Second
	if ttl <= 0 {
		s, err := h.svc.Store.GetSettings(c.Request.Context(), org)
		if err != nil {
			reportFail(c, err)
			return
		}
		ttl = time.Duration(s.LinkTTLHours) * time.Hour
	}
	if ttl > 90*24*time.Hour {
		c.JSON(http.StatusBadRequest, gin.H{"error": "a link lasts at most 90 days"})
		return
	}
	path, exp, err := h.svc.Link(c.Request.Context(), org, id, req.Format, ttl)
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"path": path, "expires_at": exp})
}

func (h *ScheduledReportsHandler) DeleteArchive(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	id, ok := archiveID(c)
	if !ok {
		return
	}
	if err := h.svc.Store.DeleteArchive(c.Request.Context(), org, id); err != nil {
		reportFail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Download handles GET /api/reports/download/:token, the signed link in a
// report email. No session: the token is the authorization.
func (h *ScheduledReportsHandler) Download(c *gin.Context) {
	data, format, name, err := h.svc.LinkFile(c.Request.Context(), c.Param("token"))
	if errors.Is(err, reports.ErrBadLink) {
		c.JSON(http.StatusGone, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		reportFail(c, err)
		return
	}
	sendReportFile(c, name, format, data)
}

// Recipients handles GET /api/reports/recipients: the organization's users a
// schedule can send to, with their address.
func (h *ScheduledReportsHandler) Recipients(c *gin.Context) {
	org, ok := reportOrg(c)
	if !ok {
		return
	}
	list, err := h.svc.Store.RecipientUsers(c.Request.Context(), org)
	if err != nil {
		reportFail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}
