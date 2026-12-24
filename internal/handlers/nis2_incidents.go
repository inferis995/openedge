package handlers

import (
	"crypto/sha256"
	"encoding/json"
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
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/nis2"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// IncidentsHandler serves the NIS2 incident module of the Sicurezza OT pack
// (docs/modules/NIS2_INCIDENTS.md) under /api/incidents.
//
// Who may do what is decided per organization by the store: its
// administrators and the security officers of its incident team manage the
// incidents; its users read them and report new ones (from an alarm too);
// a user assigned to the organization as assessor reaches them only as a
// member of the team (the routes use AssessmentOrgContext, which keeps
// such a user an assessor there whatever its role at home).
type IncidentsHandler struct {
	Store   *nis2.Store
	Reports *reports.Service
}

//nolint:dupl // the module's own errors, like the assessment's
func (h *IncidentsHandler) fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, nis2.ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": "only the organization's administrators and its incident team's security officers may do this",
			"code": "incident_forbidden"})
	case errors.Is(err, nis2.ErrTooLarge):
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": fmt.Sprintf("the file is over %d MB", nis2.MaxEvidenceBytes>>20)})
	case nis2.IsState(err):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "incident_state"})
	default:
		storeError(c, err, nis2.ErrNotFound, nis2.IsValidation)
	}
}

// nis2Actor is the caller with its rights in the organization, for the
// incidents and for the registers (one team for both).
func nis2Actor(c *gin.Context, st *nis2.Store, org int) (*nis2.Actor, error) {
	m := claimsOf(c)
	a := &nis2.Actor{Global: middleware.IsGlobalAdmin(c)}
	if m != nil {
		if f, ok := m["user_id"].(float64); ok {
			a.UserID = int(f)
		}
		a.Username, _ = m["username"].(string)
		a.Role, _ = m["role"].(string)
	}
	a.Name = a.Username
	if a.UserID > 0 {
		var full string
		if st.DB.QueryRowContext(c.Request.Context(), `SELECT COALESCE(full_name, '') FROM users WHERE id = $1`, a.UserID).Scan(&full) == nil && full != "" {
			a.Name = full
		}
	}
	var home *int
	if o, ok := middleware.OrgIDFromJWT(c); ok {
		home = &o
	}
	return a, st.Access(c.Request.Context(), org, a, home)
}

// actor is the caller in the organization. A caller who is neither a
// member of the organization nor of its incident team is refused here.
func (h *IncidentsHandler) actor(c *gin.Context, org int) (*nis2.Actor, bool) {
	a, err := nis2Actor(c, h.Store, org)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return nil, false
	}
	if !a.Member {
		c.JSON(http.StatusForbidden, gin.H{"error": "incidents are visible to the organization and to its incident team", "code": "incident_forbidden"})
		return nil, false
	}
	return a, true
}

func (h *IncidentsHandler) ctx(c *gin.Context) (int, *nis2.Actor, bool) {
	org, ok := orgOf(c)
	if !ok {
		return 0, nil, false
	}
	a, ok := h.actor(c, org)
	return org, a, ok
}

func (h *IncidentsHandler) withID(c *gin.Context) (int, int64, *nis2.Actor, bool) {
	org, a, ok := h.ctx(c)
	if !ok {
		return 0, 0, nil, false
	}
	id, ok := id64(c, "id")
	return org, id, a, ok
}

// log writes the audit record of an incident change: its action starts
// with "incident." so the SIEM export files it under the incident
// category, with the severity of the incident.
func (h *IncidentsHandler) log(c *gin.Context, org int, action string, x *nis2.Incident, extra map[string]interface{}) {
	d := map[string]interface{}{"org_id": org}
	if x != nil {
		d["incident_id"], d["number"], d["severity"], d["status"], d["drill"] = x.ID, x.Number, x.Severity, x.Status, x.Drill
		if x.Significant != nil {
			d["significant"] = *x.Significant
		}
	}
	for k, v := range extra {
		d[k] = v
	}
	audit.Log(c, h.Store.DB, audit.Entry{Action: action, Success: true, Details: d})
}

// Me GET /api/incidents/me: what the caller may do.
func (h *IncidentsHandler) Me(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"org_id": org, "manager": a.Manager, "member": a.Member, "user_id": a.UserID, "name": a.Name})
}

// Meta GET /api/incidents/meta: the taxonomy, the significance criteria,
// the stages, the statuses — what the forms are built from.
func (h *IncidentsHandler) Meta(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	st, err := h.Store.GetSettings(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	stages := []nis2.StageInfo{}
	for _, s := range nis2.Stages {
		stages = append(stages, nis2.StageInfos[s])
	}
	c.JSON(http.StatusOK, gin.H{"taxonomy": st.Taxonomy, "default_taxonomy": nis2.DefaultTaxonomy, "criteria": nis2.Criteria, "stages": stages,
		"statuses": nis2.Statuses, "severities": nis2.Severities, "phases": nis2.Phases, "ioc_types": nis2.IOCTypes, "event_kinds": nis2.EventKinds,
		"channels": nis2.Channels, "alert_channels": nis2.AlertChannelNames, "entity_type": st.EntityType,
		"service_levels": st.ServiceLevels})
}

// GetSettings GET /api/incidents/settings.
func (h *IncidentsHandler) GetSettings(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	st, err := h.Store.GetSettings(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

// PutSettings PUT /api/incidents/settings (managers).
func (h *IncidentsHandler) PutSettings(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in nis2.SettingsInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	st, err := h.Store.SaveSettings(c.Request.Context(), org, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "incident.settings", nil, map[string]interface{}{"entity_type": st.EntityType, "taxonomy_custom": st.TaxonomyCustom})
	c.JSON(http.StatusOK, st)
}

// Team GET /api/incidents/team.
func (h *IncidentsHandler) Team(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	t, err := h.Store.Team(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, t)
}

// SetTeam PUT /api/incidents/team/:user_id {officer, contact} (managers).
func (h *IncidentsHandler) SetTeam(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	uid, ok := intParam(c, "user_id")
	if !ok {
		return
	}
	in := struct {
		Officer *bool `json:"officer"`
		Contact *bool `json:"contact"`
	}{}
	_ = c.ShouldBindJSON(&in)
	officer, contact := true, true
	if in.Officer != nil {
		officer = *in.Officer
	}
	if in.Contact != nil {
		contact = *in.Contact
	}
	if err := h.Store.SetTeamMember(c.Request.Context(), org, uid, officer, contact, a); err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "incident.team.set", nil, map[string]interface{}{"user_id": uid, "officer": officer, "contact": contact})
	h.Team(c)
}

// RemoveTeam DELETE /api/incidents/team/:user_id (managers).
func (h *IncidentsHandler) RemoveTeam(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	uid, ok := intParam(c, "user_id")
	if !ok {
		return
	}
	if err := h.Store.RemoveTeamMember(c.Request.Context(), org, uid, a); err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "incident.team.remove", nil, map[string]interface{}{"user_id": uid})
	c.Status(http.StatusNoContent)
}

// People GET /api/incidents/people.
func (h *IncidentsHandler) People(c *gin.Context) {
	org, _, ok := h.ctx(c)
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

// KPIs GET /api/incidents/kpis?from&to (default: the last 365 days).
func (h *IncidentsHandler) KPIs(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	from, to, ok := qPeriod(c, 365)
	if !ok {
		return
	}
	k, err := h.Store.KPIs(c.Request.Context(), org, from, to, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, k)
}

// List GET /api/incidents?status=open|…&severity=&drill=&q=.
func (h *IncidentsHandler) List(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	f := nis2.Filter{Status: c.Query("status"), Severity: c.Query("severity"), Search: c.Query("q")}
	if v := c.Query("drill"); v != "" {
		b := v == "true" || v == "1"
		f.Drill = &b
	}
	f.Limit, _ = strconv.Atoi(c.Query("limit"))
	list, err := h.Store.List(c.Request.Context(), org, f, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// Create POST /api/incidents.
func (h *IncidentsHandler) Create(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in nis2.Input
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	x, err := h.Store.Create(c.Request.Context(), org, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "incident.create", x, map[string]interface{}{"source": x.Source})
	c.JSON(http.StatusCreated, x)
}

// FromAlarm POST /api/incidents/from-alarm {alarm_event_id, …}: the
// incident of an alarm of the console (201), or the one it already opened
// (200).
func (h *IncidentsHandler) FromAlarm(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in struct {
		nis2.Input
		AlarmEventID int64 `json:"alarm_event_id"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.AlarmEventID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "alarm_event_id is required"})
		return
	}
	x, created, err := h.Store.FromAlarm(c.Request.Context(), org, in.AlarmEventID, &in.Input, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	if !created {
		c.JSON(http.StatusOK, x)
		return
	}
	h.log(c, org, "incident.create", x, map[string]interface{}{"source": "alarm", "alarm_event_id": in.AlarmEventID})
	c.JSON(http.StatusCreated, x)
}

// Get GET /api/incidents/:id.
func (h *IncidentsHandler) Get(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	x, err := h.Store.Get(c.Request.Context(), org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, x)
}

// Update PUT /api/incidents/:id (managers).
func (h *IncidentsHandler) Update(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	var in nis2.Input
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	x, changed, err := h.Store.Update(c.Request.Context(), org, id, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "incident.update", x, map[string]interface{}{"changed": changed})
	c.JSON(http.StatusOK, x)
}

// Delete DELETE /api/incidents/:id (managers; never once reports were sent).
func (h *IncidentsHandler) Delete(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	x, err := h.Store.Get(c.Request.Context(), org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	if err := h.Store.Delete(c.Request.Context(), org, id, a); err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "incident.delete", x, nil)
	c.Status(http.StatusNoContent)
}

// Significance PUT /api/incidents/:id/significance {answers, significant, rationale}.
func (h *IncidentsHandler) Significance(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	var in nis2.SignificanceInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	x, err := h.Store.SetSignificance(c.Request.Context(), org, id, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "incident.significance", x, map[string]interface{}{"decided": in.Significant != nil})
	c.JSON(http.StatusOK, x)
}

// Suggest POST /api/incidents/significance/suggest {answers}: the helper's
// reading of answers, without saving them.
func (h *IncidentsHandler) Suggest(c *gin.Context) {
	org, _, ok := h.ctx(c)
	if !ok {
		return
	}
	var in struct {
		Answers map[string]string `json:"answers"`
	}
	_ = c.ShouldBindJSON(&in)
	st, err := h.Store.GetSettings(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, nis2.Suggest(in.Answers, st.EntityType == "essential"))
}

// IntermediateRequest POST /api/incidents/:id/intermediate-request {requested_at, due_at, note}.
func (h *IncidentsHandler) IntermediateRequest(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	var in struct {
		RequestedAt *time.Time `json:"requested_at"`
		DueAt       *time.Time `json:"due_at"`
		Note        string     `json:"note"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.DueAt == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "due_at (RFC 3339) is required"})
		return
	}
	req := time.Now()
	if in.RequestedAt != nil {
		req = *in.RequestedAt
	}
	x, err := h.Store.RequestIntermediate(c.Request.Context(), org, id, req, *in.DueAt, in.Note, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "incident.intermediate_request", x, map[string]interface{}{"due_at": in.DueAt})
	c.JSON(http.StatusOK, x)
}

// Timeline GET /api/incidents/:id/timeline.
func (h *IncidentsHandler) Timeline(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	evs, err := h.Store.Timeline(c.Request.Context(), org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, evs)
}

// AddEvent POST /api/incidents/:id/timeline {kind, text, at}: any member.
func (h *IncidentsHandler) AddEvent(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	var in struct {
		Kind string     `json:"kind"`
		Text string     `json:"text"`
		At   *time.Time `json:"at"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	e, err := h.Store.AddEvent(c.Request.Context(), org, id, in.At, in.Kind, in.Text, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "incident.timeline", nil, map[string]interface{}{"incident_id": id, "kind": e.Kind})
	c.JSON(http.StatusCreated, e)
}

// ListEvidence GET /api/incidents/:id/evidence.
func (h *IncidentsHandler) ListEvidence(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	if _, err := h.Store.Get(c.Request.Context(), org, id, a); err != nil {
		h.fail(c, err)
		return
	}
	list, err := h.Store.ListEvidence(c.Request.Context(), org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// AddEvidence POST /api/incidents/:id/evidence (multipart: file, note, client_id).
func (h *IncidentsHandler) AddEvidence(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, nis2.MaxEvidenceBytes+1<<20)
	fh, err := c.FormFile("file")
	if err != nil {
		if strings.Contains(err.Error(), "too large") {
			h.fail(c, nis2.ErrTooLarge)
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "file is required (multipart)"})
		return
	}
	f, err := fh.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unreadable file"})
		return
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, nis2.MaxEvidenceBytes+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unreadable file"})
		return
	}
	e, err := h.Store.AddEvidence(c.Request.Context(), org, id, fh.Filename, data, c.PostForm("note"), c.PostForm("client_id"), a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "incident.evidence", nil, map[string]interface{}{"incident_id": id, "evidence_id": e.ID, "sha256": e.SHA256, "filename": e.Filename})
	c.JSON(http.StatusCreated, e)
}

// GetEvidence GET /api/incidents/:id/evidence/:eid: the file, as a
// download (never rendered by the browser).
func (h *IncidentsHandler) GetEvidence(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	eid, ok := id64(c, "eid")
	if !ok {
		return
	}
	e, data, err := h.Store.GetEvidence(c.Request.Context(), org, id, eid, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", e.Filename))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, e.ContentType, data)
}

// DeleteEvidence DELETE /api/incidents/:id/evidence/:eid (managers).
func (h *IncidentsHandler) DeleteEvidence(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	eid, ok := id64(c, "eid")
	if !ok {
		return
	}
	if err := h.Store.DeleteEvidence(c.Request.Context(), org, id, eid, a); err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "incident.evidence.delete", nil, map[string]interface{}{"incident_id": id, "evidence_id": eid})
	c.Status(http.StatusNoContent)
}

// ListActions GET /api/incidents/:id/actions.
func (h *IncidentsHandler) ListActions(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	if _, err := h.Store.Get(c.Request.Context(), org, id, a); err != nil {
		h.fail(c, err)
		return
	}
	list, err := h.Store.ListActions(c.Request.Context(), org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveAction POST /api/incidents/:id/actions, PUT …/actions/:aid.
func (h *IncidentsHandler) SaveAction(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	var aid int64
	if c.Param("aid") != "" {
		if aid, ok = id64(c, "aid"); !ok {
			return
		}
	}
	var in nis2.ActionInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	x, err := h.Store.SaveAction(c.Request.Context(), org, id, aid, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "incident.action", nil, map[string]interface{}{"incident_id": id, "action_id": x.ID, "phase": x.Phase, "status": x.Status})
	if aid == 0 {
		c.JSON(http.StatusCreated, x)
		return
	}
	c.JSON(http.StatusOK, x)
}

// DeleteAction DELETE /api/incidents/:id/actions/:aid (managers).
func (h *IncidentsHandler) DeleteAction(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	aid, ok := id64(c, "aid")
	if !ok {
		return
	}
	if err := h.Store.DeleteAction(c.Request.Context(), org, id, aid, a); err != nil {
		h.fail(c, err)
		return
	}
	h.log(c, org, "incident.action.delete", nil, map[string]interface{}{"incident_id": id, "action_id": aid})
	c.Status(http.StatusNoContent)
}

// Draft GET /api/incidents/:id/drafts/:stage?lang=it|en: the notification
// of a stage, filled from the record, with what is missing.
func (h *IncidentsHandler) Draft(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	d, err := h.Store.DraftOf(c.Request.Context(), org, id, c.Param("stage"), c.Query("lang"), a)
	if err != nil {
		h.fail(c, err)
		return
	}
	if c.Query("download") == "1" {
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", strings.ToLower(d.Number)+"-"+d.Stage+"-"+d.Language+".json"))
	}
	c.JSON(http.StatusOK, d)
}

func (h *IncidentsHandler) svc() *reports.Service {
	if h.Reports != nil {
		return h.Reports
	}
	return &reports.Service{DB: h.Store.DB, Store: &reports.Store{DB: h.Store.DB}}
}

// render makes the PDF of a stage (draft) or of a report sent.
func (h *IncidentsHandler) render(c *gin.Context, org int, x *nis2.Incident, stage string, reportID int64, lang string) (*reports.Generated, error) {
	ctx := c.Request.Context()
	if lang != "it" && lang != "en" {
		st, err := h.Store.GetSettings(ctx, org)
		if err != nil {
			return nil, err
		}
		lang = st.Language
	}
	def := nis2.TemplateFor(x.ID, stage, reportID, lang)
	def.Title = map[string]string{"it": "Incidente NIS2 — " + nis2.StageInfos[stage].Name.It, "en": "NIS2 incident — " + nis2.StageInfos[stage].Name.En}[lang]
	def.Header.Subtitle = x.Number + " · " + x.Title
	svc := h.svc()
	loc, err := svc.Zone(ctx, org, "", def)
	if err != nil {
		loc = time.UTC
	}
	to := time.Now()
	from := x.DetectedAt
	if !from.Before(to) {
		from = to.Add(-time.Hour)
	}
	g, err := svc.Generate(ctx, org, def, reports.PeriodCustom, from, to, loc, []string{"pdf"})
	if err != nil {
		return nil, err
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(g.Files["pdf"]))
	audit.Log(c, h.Store.DB, audit.Entry{Action: "report.generate", Success: true, Details: map[string]interface{}{"org_id": org,
		"template": nis2.TemplateReport, "incident_id": x.ID, "stage": stage, "report_id": reportID, "language": lang, "files_sha256": map[string]string{"pdf": sum}}})
	return g, nil
}

// DraftPDF GET /api/incidents/:id/drafts/:stage/report.pdf?lang=.
func (h *IncidentsHandler) DraftPDF(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	stage := c.Param("stage")
	if !nis2.ValidStage(stage) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "stage: " + strings.Join(nis2.Stages, ", ")})
		return
	}
	x, err := h.Store.Get(c.Request.Context(), org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	g, err := h.render(c, org, x, stage, 0, c.Query("lang"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the report could not be generated"})
		return
	}
	sendReportFile(c, strings.ToLower(x.Number)+"-"+stage+".pdf", "pdf", g.Files["pdf"])
}

// ArchiveDraft POST /api/incidents/:id/drafts/:stage/archive {lang}: the PDF
// into the report archive with a signed link (what the CLI and the MCP
// server hand to a person).
func (h *IncidentsHandler) ArchiveDraft(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	stage := c.Param("stage")
	if !nis2.ValidStage(stage) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "stage: " + strings.Join(nis2.Stages, ", ")})
		return
	}
	var in struct {
		Lang string `json:"lang"`
	}
	_ = c.ShouldBindJSON(&in)
	ctx := c.Request.Context()
	x, err := h.Store.Get(ctx, org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	g, err := h.render(c, org, x, stage, 0, in.Lang)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the report could not be generated"})
		return
	}
	svc := h.svc()
	aid, err := svc.ArchiveRecord(ctx, org, g.Doc.Title+" · "+x.Number, g.Doc.From, g.Doc.To, g, a.Username)
	if err != nil {
		h.fail(c, err)
		return
	}
	out := gin.H{"archive_id": aid, "stage": stage}
	if path, _, err := svc.Link(ctx, org, aid, "pdf", 24*time.Hour); err == nil {
		out["link"] = path
	}
	out["download"] = fmt.Sprintf("/api/reports/archive/%d/files/pdf", aid)
	c.JSON(http.StatusCreated, out)
}

// Submit POST /api/incidents/:id/reports {stage, language, submitted_at,
// protocol, channel, recipient, note}: a person records that it submitted
// a stage's report on the authority's platform. The draft is frozen into
// a hashed snapshot named by the audit trail. Never from the MCP server,
// an API key or a delegated token: OpenEdge does not submit, and no agent
// records a submission on a person's behalf.
func (h *IncidentsHandler) Submit(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	if !esign.Interactive(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "a submission to the authority is recorded by a person in their own session, not by an agent or an API key",
			"code": esign.CodeNotInteractive})
		return
	}
	var in nis2.SubmitInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	in.IP, in.UserAgent = c.ClientIP(), c.Request.UserAgent()
	r, err := h.Store.Submit(c.Request.Context(), org, id, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.Set("audit.logged", true) // the submission wrote its own record, in its transaction
	c.JSON(http.StatusCreated, r)
}

// ListReports GET /api/incidents/:id/reports.
func (h *IncidentsHandler) ListReports(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	if _, err := h.Store.Get(c.Request.Context(), org, id, a); err != nil {
		h.fail(c, err)
		return
	}
	list, err := h.Store.ListReports(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetReport GET /api/incidents/:id/reports/:rid: what was sent, and
// whether it still gives its hash and the audit trail names it.
func (h *IncidentsHandler) GetReport(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	rid, ok := id64(c, "rid")
	if !ok {
		return
	}
	r, err := h.Store.GetReport(c.Request.Context(), org, id, rid, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, r)
}

// ReportPDF GET /api/incidents/:id/reports/:rid/report.pdf: the PDF of what
// was sent (from the snapshot).
func (h *IncidentsHandler) ReportPDF(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	rid, ok := id64(c, "rid")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	r, err := h.Store.GetReport(ctx, org, id, rid, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	x, err := h.Store.Get(ctx, org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	g, err := h.render(c, org, x, r.Stage, rid, r.Language)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the report could not be generated"})
		return
	}
	sendReportFile(c, fmt.Sprintf("%s-%s-inviata-%d.pdf", strings.ToLower(x.Number), r.Stage, rid), "pdf", g.Files["pdf"])
}

// Export GET /api/incidents/:id/export.json: the whole incident as data.
func (h *IncidentsHandler) Export(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	x, err := h.Store.Get(ctx, org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	evs, _ := h.Store.Timeline(ctx, org, id, a)
	acts, _ := h.Store.ListActions(ctx, org, id, a)
	ev, _ := h.Store.ListEvidence(ctx, org, id, a)
	st, _ := h.Store.GetSettings(ctx, org)
	raw, _ := json.MarshalIndent(gin.H{"format": "openedge-nis2-incident-export-v1", "exported_at": time.Now().UTC(), "organization": st,
		"incident": x, "timeline": evs, "actions": acts, "evidence": ev}, "", "  ")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", strings.ToLower(x.Number)+".json"))
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}
