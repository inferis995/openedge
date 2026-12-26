package handlers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/alarms/workflow"
	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// AlarmWorkflow is the alarm management of the platform (internal/alarms/
// workflow), set by core-api. The acknowledgement endpoints of this package
// (the alarms API and i3X) go through it when it is there.
var AlarmWorkflow *workflow.Service

// AlarmWorkflowHandler serves the alarm management API: the console,
// acknowledgements with comments, shelving, out of service, escalation
// policies, on-call schedules, settings and the KPIs (docs/modules/ALARMS.md).
type AlarmWorkflowHandler struct {
	db   *sql.DB
	flow *workflow.Service
	mqtt MQTTClient
}

// NewAlarmWorkflowHandler builds the handler.
func NewAlarmWorkflowHandler(db *sql.DB, flow *workflow.Service, mqtt MQTTClient) *AlarmWorkflowHandler {
	return &AlarmWorkflowHandler{db: db, flow: flow, mqtt: mqtt}
}

// flowError answers an error of the workflow.
func flowError(c *gin.Context, err error) {
	code := workflow.CodeOf(err)
	switch {
	case errors.Is(err, workflow.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error(), "code": "not_found"})
	case code != "":
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": code})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the alarm workflow failed"})
	}
}

func intList(raw string) ([]int, bool) {
	var out []int
	for _, p := range strings.Split(raw, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// Console lists the alarms that ask for something.
// GET /api/alarms/console?state=UNACK,RTNUN&priority=1,2&site_id=&area_id=&asset_id=&tag_id=&q=&include_hidden=true.
func (h *AlarmWorkflowHandler) Console(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	f := workflow.Filter{Query: c.Query("q"), IncludeHidden: c.Query("include_hidden") == "true", Plant: plantscope.From(c)}
	for _, st := range strings.Split(c.Query("state"), ",") {
		st = strings.ToUpper(strings.TrimSpace(st))
		if st == "" {
			continue
		}
		if !alarms.ValidState(st) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "state is one of " + strings.Join(alarms.States, ", ")})
			return
		}
		f.States = append(f.States, st)
	}
	var good bool
	if f.Priorities, good = intList(c.Query("priority")); !good {
		c.JSON(http.StatusBadRequest, gin.H{"error": "priority is a list of 1 to 4"})
		return
	}
	for key, dst := range map[string]*int{"site_id": &f.SiteID, "area_id": &f.AreaID, "asset_id": &f.AssetID, "tag_id": &f.TagID, "limit": &f.Limit} {
		if v := c.Query(key); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": key + " is a number"})
				return
			}
			*dst = n
		}
	}
	rows, err := h.flow.Console(c.Request.Context(), org, &f)
	if err != nil {
		flowError(c, err)
		return
	}
	c.JSON(http.StatusOK, rows)
}

func eventIDParam(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return 0, false
	}
	return id, true
}

type ackRequest struct {
	IDs     []int  `json:"ids"`
	Comment string `json:"comment"`
}

// ack acknowledges and forwards what went through.
func (h *AlarmWorkflowHandler) ack(c *gin.Context, org int, ids []int, comment string) ([]workflow.AckResult, bool) {
	by := sessionUsername(c)
	if by == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Cannot determine user from session"})
		return nil, false
	}
	res, done, err := h.flow.Ack(c.Request.Context(), org, ids, by, comment)
	if err != nil {
		flowError(c, err)
		return nil, false
	}
	for _, a := range done {
		forwardBACnetAck(c.Request.Context(), h.db, h.mqtt, a.EventID, by)
	}
	if len(done) > 0 {
		acked := make([]int, 0, len(done))
		for _, a := range done {
			acked = append(acked, a.EventID)
		}
		audit.Log(c, h.db, audit.Entry{Action: "alarm.ack", Success: true, Details: map[string]interface{}{
			"org_id": org, "alarm_ids": acked, "comment": comment}})
	}
	return res, true
}

// AckMany acknowledges several alarms with one comment; each answers on
// its own.
// POST /api/alarms/ack {"ids": [..], "comment": "..."}.
func (h *AlarmWorkflowHandler) AckMany(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	var req ackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	res, ok := h.ack(c, org, req.IDs, req.Comment)
	if !ok {
		return
	}
	n := 0
	for _, r := range res {
		if r.OK {
			n++
		}
	}
	c.JSON(http.StatusOK, gin.H{"acknowledged": n, "results": res})
}

// AckOne acknowledges one alarm: POST /api/alarms/:id/ack, body optional.
// {"comment": "..."} (required where the settings or the definition say).
// The answer is the legacy one, with the state and a code on failure.
func (h *AlarmWorkflowHandler) AckOne(c *gin.Context) {
	id, ok := eventIDParam(c)
	if !ok {
		return
	}
	org, ok := middleware.GetOrganizationID(c)
	if !ok || org <= 0 {
		if !middleware.IsGlobalAdmin(c) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "choose an organization (X-Organization-ID)"})
			return
		}
		// A global administrator acknowledges in the alarm's organization.
		if d, err := h.flow.Get(c.Request.Context(), 0, id); err == nil {
			org = d.OrgID
		}
	}
	// The optional {"comment"} of the mobile form as of the console.
	comment, ok := ackComment(c)
	if !ok {
		return
	}
	res, ok := h.ack(c, org, []int{id}, comment)
	if !ok {
		return
	}
	r := res[0]
	switch {
	case r.OK:
		c.JSON(http.StatusOK, gin.H{"message": "Alarm acknowledged successfully", "state": r.State})
	case r.Code == "not_found":
		c.JSON(http.StatusNotFound, gin.H{"error": "Alarm not found", "code": r.Code})
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": r.Error, "code": r.Code})
	}
}

type noteRequest struct {
	Note string `json:"note"`
}

// Close ends an alarm the process will not clear, with a note.
// POST /api/alarms/:id/close {"note": "..."} (administrators).
func (h *AlarmWorkflowHandler) Close(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	id, ok := eventIDParam(c)
	if !ok {
		return
	}
	var req noteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// Closing may need an electronic signature (Compliance pack), linked to
	// the alarm and the note.
	sig, ok := signatureGate(c, org, &esign.Target{Action: esign.ActionAlarmClose, RecordType: "alarm",
		RecordID: strconv.Itoa(id), Content: map[string]interface{}{"alarm_id": id, "note": req.Note}})
	if !ok {
		return
	}
	st, err := h.flow.Close(c.Request.Context(), org, id, sessionUsername(c), req.Note)
	if err != nil {
		flowError(c, err)
		return
	}
	var sigID interface{}
	if sig != nil {
		sigID = sig.ID
	}
	audit.Log(c, h.db, audit.Entry{Action: "alarm.close", Success: true, Details: map[string]interface{}{"org_id": org, "alarm_id": id, "note": req.Note, "signature_id": sigID}})
	c.JSON(http.StatusOK, gin.H{"state": st})
}

// Note adds a note to an alarm's log.
// POST /api/alarms/:id/notes {"note": "..."}.
func (h *AlarmWorkflowHandler) Note(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	id, ok := eventIDParam(c)
	if !ok {
		return
	}
	var req noteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.flow.Note(c.Request.Context(), org, id, sessionUsername(c), req.Note); err != nil {
		flowError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"ok": true})
}

type shelveRequest struct {
	IDs       []int             `json:"ids"`
	Targets   []workflow.Target `json:"targets"`
	Minutes   float64           `json:"minutes"`
	DurationS int               `json:"duration_s"`
	Until     *time.Time        `json:"until"`
	Reason    string            `json:"reason"`
	ShelfIDs  []int             `json:"shelf_ids"`
}

func (r *shelveRequest) targets() []workflow.Target {
	out := append([]workflow.Target(nil), r.Targets...)
	for _, id := range r.IDs {
		out = append(out, workflow.Target{EventID: id})
	}
	return out
}

func (h *AlarmWorkflowHandler) shelve(c *gin.Context, kind, action string) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	var req shelveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	d := time.Duration(req.DurationS) * time.Second
	if d == 0 {
		d = time.Duration(req.Minutes * float64(time.Minute))
	}
	if kind == alarms.HiddenShelved && d <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "shelve for minutes or duration_s", "code": "invalid"})
		return
	}
	res, err := h.flow.Shelve(c.Request.Context(), org, req.targets(), kind, d, req.Until, req.Reason, sessionUsername(c))
	if err != nil {
		flowError(c, err)
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: action, Success: true, Details: map[string]interface{}{
		"org_id": org, "results": res, "reason": req.Reason, "duration_s": int(d.Seconds())}})
	answerShelves(c, res)
}

func answerShelves(c *gin.Context, res []workflow.ShelfResult) {
	n := 0
	for _, r := range res {
		if r.OK {
			n++
		}
	}
	status := http.StatusOK
	if n == 0 && len(res) == 1 {
		// One alarm asked and refused: the answer is its error.
		if res[0].Code == "not_found" {
			status = http.StatusNotFound
		} else {
			status = http.StatusBadRequest
		}
		c.JSON(status, gin.H{"error": res[0].Error, "code": res[0].Code, "results": res})
		return
	}
	c.JSON(status, gin.H{"done": n, "results": res})
}

// Shelve puts alarms aside for a while, with a reason, within the longest
// time their priority allows.
// POST /api/alarms/shelve {"ids": [..] | "targets": [{tag_id, definition_id | alarm_type}], "minutes" | "duration_s", "reason"}.
func (h *AlarmWorkflowHandler) Shelve(c *gin.Context) {
	h.shelve(c, alarms.HiddenShelved, "alarm.shelve")
}

// OutOfService takes alarm points out of service (administrators).
// POST /api/alarms/out-of-service {"ids" | "targets", "reason", "until"?}.
func (h *AlarmWorkflowHandler) OutOfService(c *gin.Context) {
	h.shelve(c, alarms.HiddenOutOfService, "alarm.out_of_service")
}

func (h *AlarmWorkflowHandler) unshelve(c *gin.Context, kind, action string) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	var req shelveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "by hand"
	}
	res, err := h.flow.Unshelve(c.Request.Context(), org, req.ShelfIDs, req.targets(), kind, sessionUsername(c), reason)
	if err != nil {
		flowError(c, err)
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: action, Success: true, Details: map[string]interface{}{"org_id": org, "results": res}})
	answerShelves(c, res)
}

// Unshelve ends shelves.
// POST /api/alarms/unshelve {"ids" | "targets" | "shelf_ids", "reason"?}.
func (h *AlarmWorkflowHandler) Unshelve(c *gin.Context) {
	h.unshelve(c, alarms.HiddenShelved, "alarm.unshelve")
}

// ReturnToService returns points to service (administrators).
// POST /api/alarms/return-to-service {"ids" | "targets" | "shelf_ids"}.
func (h *AlarmWorkflowHandler) ReturnToService(c *gin.Context) {
	h.unshelve(c, alarms.HiddenOutOfService, "alarm.return_to_service")
}

// Shelved lists the open shelves and removals from service.
// GET /api/alarms/shelved.
func (h *AlarmWorkflowHandler) Shelved(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	rows, err := h.flow.Shelves(c.Request.Context(), org)
	if err != nil {
		flowError(c, err)
		return
	}
	c.JSON(http.StatusOK, rows)
}

// Definitions is the master alarm database: every definition with its
// rationalization.
// GET /api/alarms/definitions.
func (h *AlarmWorkflowHandler) Definitions(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	rows, err := h.flow.Definitions(c.Request.Context(), org)
	if err != nil {
		flowError(c, err)
		return
	}
	c.JSON(http.StatusOK, rows)
}

func parseTimeParam(c *gin.Context, key string, def time.Time) (time.Time, bool) {
	v := c.Query(key)
	if v == "" {
		return def, true
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": key + " must be RFC 3339"})
		return time.Time{}, false
	}
	return t, true
}

// KPI is the alarm system's performance over a period (the last 24 hours
// by default).
// GET /api/alarms/kpi?from=&to=&site_id=&area_id=.
func (h *AlarmWorkflowHandler) KPI(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	now := time.Now()
	to, ok := parseTimeParam(c, "to", now)
	if !ok {
		return
	}
	from, ok := parseTimeParam(c, "from", to.Add(-24*time.Hour))
	if !ok {
		return
	}
	if !to.After(from) || to.Sub(from) > 366*24*time.Hour {
		c.JSON(http.StatusBadRequest, gin.H{"error": "from must be before to, at most a year apart"})
		return
	}
	f := workflow.KPIFilter{Plant: plantscope.From(c)}
	f.SiteID, _ = strconv.Atoi(c.Query("site_id"))
	f.AreaID, _ = strconv.Atoi(c.Query("area_id"))
	r, err := h.flow.KPI(c.Request.Context(), org, from, to, f)
	if err != nil {
		flowError(c, err)
		return
	}
	c.JSON(http.StatusOK, r)
}

// GetSettings answers the organization's alarm settings.
// GET /api/alarms/settings.
func (h *AlarmWorkflowHandler) GetSettings(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	st, err := h.flow.Settings(c.Request.Context(), org)
	if err != nil {
		flowError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

// PutSettings changes them (administrators).
// PUT /api/alarms/settings.
func (h *AlarmWorkflowHandler) PutSettings(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	st, err := h.flow.Settings(c.Request.Context(), org)
	if err != nil {
		flowError(c, err)
		return
	}
	// Only the fields given change.
	if berr := c.ShouldBindJSON(&st); berr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": berr.Error()})
		return
	}
	saved, err := h.flow.SaveSettings(c.Request.Context(), org, &st, sessionUsername(c))
	if err != nil {
		flowError(c, err)
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: "alarm.settings", Success: true, Details: map[string]interface{}{"org_id": org}})
	c.JSON(http.StatusOK, saved)
}

// ── Escalation policies ────────────────────────────────────────────────

// ListPolicies GET /api/alarms/escalation-policies.
func (h *AlarmWorkflowHandler) ListPolicies(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	list, err := h.flow.Policies(c.Request.Context(), org)
	if err != nil {
		flowError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetPolicy GET /api/alarms/escalation-policies/:id.
func (h *AlarmWorkflowHandler) GetPolicy(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	id, ok := eventIDParam(c)
	if !ok {
		return
	}
	p, err := h.flow.Policy(c.Request.Context(), org, id)
	if err != nil {
		flowError(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

// SavePolicy creates (POST /api/alarms/escalation-policies) or replaces.
// (PUT …/:id) a policy; administrators.
func (h *AlarmWorkflowHandler) SavePolicy(c *gin.Context) {
	var p alarms.EscalationPolicy
	h.upsert(c, &p, func(id int) { p.ID = id }, func(ctx context.Context, org int) (int, interface{}, error) {
		saved, err := h.flow.SavePolicy(ctx, org, &p)
		if err != nil {
			return 0, nil, err
		}
		return saved.ID, saved, nil
	}, "alarm.escalation_policy.save", "policy_id")
}

// upsert binds the body, takes the id from the path when there is one (a
// PUT, answered 200; a POST is answered 201), saves and audits.
func (h *AlarmWorkflowHandler) upsert(c *gin.Context, body interface{}, setID func(int),
	save func(ctx context.Context, org int) (int, interface{}, error), action, idKey string) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	if err := c.ShouldBindJSON(body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	setID(0)
	status := http.StatusCreated
	if c.Param("id") != "" {
		id, ok := eventIDParam(c)
		if !ok {
			return
		}
		setID(id)
		status = http.StatusOK
	}
	id, saved, err := save(c.Request.Context(), org)
	if err != nil {
		flowError(c, err)
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: action, Success: true, Details: map[string]interface{}{"org_id": org, idKey: id}})
	c.JSON(status, saved)
}

// DeletePolicy DELETE /api/alarms/escalation-policies/:id (administrators).
func (h *AlarmWorkflowHandler) DeletePolicy(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	id, ok := eventIDParam(c)
	if !ok {
		return
	}
	if err := h.flow.DeletePolicy(c.Request.Context(), org, id); err != nil {
		flowError(c, err)
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: "alarm.escalation_policy.delete", Success: true, Details: map[string]interface{}{"org_id": org, "policy_id": id}})
	c.Status(http.StatusNoContent)
}

// ── On-call schedules ──────────────────────────────────────────────────

// ListSchedules GET /api/alarms/oncall/schedules.
func (h *AlarmWorkflowHandler) ListSchedules(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	list, err := h.flow.Schedules(c.Request.Context(), org)
	if err != nil {
		flowError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetSchedule GET /api/alarms/oncall/schedules/:id.
func (h *AlarmWorkflowHandler) GetSchedule(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	id, ok := eventIDParam(c)
	if !ok {
		return
	}
	sc, err := h.flow.GetSchedule(c.Request.Context(), org, id)
	if err != nil {
		flowError(c, err)
		return
	}
	c.JSON(http.StatusOK, sc)
}

// SaveSchedule creates (POST /api/alarms/oncall/schedules) or replaces.
// (PUT …/:id) a schedule; administrators.
func (h *AlarmWorkflowHandler) SaveSchedule(c *gin.Context) {
	var sc workflow.Schedule
	h.upsert(c, &sc, func(id int) { sc.ID = id }, func(ctx context.Context, org int) (int, interface{}, error) {
		saved, err := h.flow.SaveSchedule(ctx, org, &sc)
		if err != nil {
			return 0, nil, err
		}
		return saved.ID, saved, nil
	}, "alarm.oncall_schedule.save", "schedule_id")
}

// DeleteSchedule DELETE /api/alarms/oncall/schedules/:id (administrators).
func (h *AlarmWorkflowHandler) DeleteSchedule(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	id, ok := eventIDParam(c)
	if !ok {
		return
	}
	if err := h.flow.DeleteSchedule(c.Request.Context(), org, id); err != nil {
		flowError(c, err)
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: "alarm.oncall_schedule.delete", Success: true, Details: map[string]interface{}{"org_id": org, "schedule_id": id}})
	c.Status(http.StatusNoContent)
}

// AddOverride POST /api/alarms/oncall/schedules/:id/overrides {user_id, starts_at, ends_at, reason} (administrators).
func (h *AlarmWorkflowHandler) AddOverride(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	id, ok := eventIDParam(c)
	if !ok {
		return
	}
	var o workflow.Override
	if err := c.ShouldBindJSON(&o); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	saved, err := h.flow.AddOverride(c.Request.Context(), org, id, &o, sessionUsername(c))
	if err != nil {
		flowError(c, err)
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: "alarm.oncall_override.add", Success: true, Details: map[string]interface{}{
		"org_id": org, "schedule_id": id, "override_id": saved.ID, "user_id": saved.UserID}})
	c.JSON(http.StatusCreated, saved)
}

// DeleteOverride DELETE /api/alarms/oncall/schedules/:id/overrides/:oid (administrators).
func (h *AlarmWorkflowHandler) DeleteOverride(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	id, ok := eventIDParam(c)
	if !ok {
		return
	}
	oid, err := strconv.Atoi(c.Param("oid"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid override id"})
		return
	}
	if err := h.flow.DeleteOverride(c.Request.Context(), org, id, oid); err != nil {
		flowError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// OnCallNow says who is on call, in every enabled schedule or one, now or
// at a given instant.
// GET /api/alarms/oncall/now?schedule_id=&at=.
func (h *AlarmWorkflowHandler) OnCallNow(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	at, ok := parseTimeParam(c, "at", time.Now())
	if !ok {
		return
	}
	sid, _ := strconv.Atoi(c.Query("schedule_id"))
	list, err := h.flow.WhoIsOnCall(c.Request.Context(), org, sid, at)
	if err != nil {
		flowError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}
