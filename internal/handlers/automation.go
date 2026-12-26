package handlers

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/automation"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
)

// AutomationHandler serves /api/automation (module building_automation,
// docs/modules/AUTOMATION.md): calendars, schedules, scenes, overrides and
// the log. Reading is every member's; changing a definition is the
// administrators'; forcing, applying and activating write to the plant and
// need the permission of a tag write (the routes say which).
type AutomationHandler struct {
	Engine *automation.Engine
}

func (h *AutomationHandler) store() *automation.Store { return h.Engine.Store }

func (h *AutomationHandler) fail(c *gin.Context, err error) {
	var ce *automation.ConflictError
	if errors.As(err, &ce) {
		c.JSON(http.StatusConflict, gin.H{"error": ce.Msg})
		return
	}
	storeError(c, err, automation.ErrNotFound, automation.IsValidation)
}

func (h *AutomationHandler) audit(c *gin.Context, action string, details map[string]interface{}) {
	audit.Log(c, h.store().DB, audit.Entry{Action: action, Success: true, Details: details})
}

// ---- calendars -------------------------------------------------------------

// ListCalendars GET /api/automation/calendars.
func (h *AutomationHandler) ListCalendars(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.store().ListCalendars(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// CalendarPresets GET /api/automation/calendar-presets: the calendars
// OpenEdge ships (Italian national holidays), to copy.
func (h *AutomationHandler) CalendarPresets(c *gin.Context) {
	c.JSON(http.StatusOK, automation.Presets())
}

// GetCalendar GET /api/automation/calendars/:id?year=: the calendar and
// the days it holds in the year (default this year).
func (h *AutomationHandler) GetCalendar(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	cal, err := h.store().GetCalendar(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	year := time.Now().Year()
	if y, err := strconv.Atoi(c.Query("year")); err == nil && y >= 2000 && y <= 2100 {
		year = y
	}
	c.JSON(http.StatusOK, gin.H{"calendar": cal, "year": year, "days": cal.Days(year)})
}

type calendarRequest struct {
	Name        string                     `json:"name"`
	Description string                     `json:"description"`
	Entries     []automation.CalendarEntry `json:"entries"`
	Preset      string                     `json:"preset"`
}

// SaveCalendar POST /api/automation/calendars and PUT …/:id: a calendar,
// or a copy of a preset ({preset: "it-holidays"}, entries added to it).
func (h *AutomationHandler) SaveCalendar(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var req calendarRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	cal := &automation.Calendar{Name: req.Name, Description: req.Description, Entries: req.Entries}
	if req.Preset != "" {
		p, found := automation.PresetByKey(req.Preset)
		if !found {
			c.JSON(http.StatusBadRequest, gin.H{"error": "unknown preset " + req.Preset})
			return
		}
		cal.Entries = append(append([]automation.CalendarEntry{}, p.Entries...), req.Entries...)
		if cal.Name == "" {
			cal.Name = p.Name
		}
	}
	if c.Param("id") != "" {
		id, ok := intParam(c, "id")
		if !ok {
			return
		}
		cal.ID = id
	}
	out, err := h.store().SaveCalendar(c.Request.Context(), org, cal)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "automation.calendar.save", map[string]interface{}{"org_id": org, "calendar_id": out.ID, "name": out.Name, "entries": len(out.Entries)})
	c.JSON(http.StatusOK, out)
}

// DeleteCalendar DELETE /api/automation/calendars/:id (409 while a
// schedule refers to it).
func (h *AutomationHandler) DeleteCalendar(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.store().DeleteCalendar(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "automation.calendar.delete", map[string]interface{}{"org_id": org, "calendar_id": id})
	c.Status(http.StatusNoContent)
}

// ---- schedules -------------------------------------------------------------

// ScheduleView is a schedule with where it stands now.
type ScheduleView struct {
	automation.Schedule
	Zone string                 `json:"zone"`
	Now  automation.State       `json:"now"`
	Next *automation.Transition `json:"next,omitempty"`
}

func (h *AutomationHandler) view(ctx context.Context, s *automation.Schedule, cals automation.Calendars, now time.Time) ScheduleView {
	loc := h.store().Location(ctx, s)
	v := ScheduleView{Schedule: *s, Zone: loc.String(), Now: h.Engine.Effective(s, loc, cals, now)}
	if s.Enabled {
		v.Next = s.Next(now, loc, cals)
	}
	return v
}

// ListSchedules GET /api/automation/schedules: each with its value now
// and its next event.
func (h *AutomationHandler) ListSchedules(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	list, err := h.store().ListSchedules(ctx, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	cals, err := h.store().CalendarMap(ctx, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	now := time.Now()
	out := make([]ScheduleView, len(list))
	for i := range list {
		out[i] = h.view(ctx, &list[i], cals, now)
	}
	c.JSON(http.StatusOK, out)
}

// GetSchedule GET /api/automation/schedules/:id.
func (h *AutomationHandler) GetSchedule(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	s, err := h.store().GetSchedule(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	cals, err := h.store().CalendarMap(ctx, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, h.view(ctx, s, cals, time.Now()))
}

// Preview GET /api/automation/schedules/:id/preview?from=&to=: the
// transitions in a window (default the next 7 days, at most 62), each with
// its value and where it comes from (week, exception, default).
func (h *AutomationHandler) Preview(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	now := time.Now()
	from, to, ok := windowQuery(c, now, now.Add(7*24*time.Hour))
	if !ok {
		return
	}
	if to.Sub(from) > 62*24*time.Hour {
		c.JSON(http.StatusBadRequest, gin.H{"error": "a preview covers at most 62 days"})
		return
	}
	ctx := c.Request.Context()
	s, err := h.store().GetSchedule(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	cals, err := h.store().CalendarMap(ctx, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	loc := h.store().Location(ctx, s)
	trs := s.Transitions(from, to, loc, cals)
	if trs == nil {
		trs = []automation.Transition{}
	}
	c.JSON(http.StatusOK, gin.H{"zone": loc.String(), "from": from.In(loc), "to": to.In(loc), "start": s.ValueAt(from, loc, cals), "transitions": trs})
}

// SaveSchedule POST /api/automation/schedules and PUT …/:id.
func (h *AutomationHandler) SaveSchedule(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var s automation.Schedule
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s.ID = 0
	if c.Param("id") != "" {
		id, ok := intParam(c, "id")
		if !ok {
			return
		}
		s.ID = id
	}
	ctx := c.Request.Context()
	out, err := h.store().SaveSchedule(ctx, org, &s, username(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "automation.schedule.save", map[string]interface{}{"org_id": org, "schedule_id": out.ID, "name": out.Name,
		"tag_ids": out.TagIDs, "scene_id": out.SceneID, "enabled": out.Enabled})
	cals, _ := h.store().CalendarMap(ctx, org)
	c.JSON(http.StatusOK, h.view(ctx, out, cals, time.Now()))
}

// DeleteSchedule DELETE /api/automation/schedules/:id.
func (h *AutomationHandler) DeleteSchedule(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.store().DeleteSchedule(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "automation.schedule.delete", map[string]interface{}{"org_id": org, "schedule_id": id})
	c.Status(http.StatusNoContent)
}

// Override POST /api/automation/schedules/:id/override {value, minutes |
// until_next_event | until, reason}: the value is written at once and the
// program's events are held back until then.
func (h *AutomationHandler) Override(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	var req automation.OverrideRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s, run, err := h.Engine.SetOverride(c.Request.Context(), org, id, &req, username(c), time.Now())
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "automation.schedule.override", map[string]interface{}{"org_id": org, "schedule_id": id, "name": s.Name,
		"value": s.Override.Value, "until": s.Override.Until, "reason": s.Override.Reason, "run_id": run.ID, "status": run.Status})
	c.JSON(http.StatusOK, gin.H{"override": s.Override, "run": run})
}

// CancelOverride DELETE /api/automation/schedules/:id/override: back to
// the program, whose value in force is written at once.
func (h *AutomationHandler) CancelOverride(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	s, run, err := h.Engine.CancelOverride(c.Request.Context(), org, id, username(c), time.Now())
	if err != nil {
		h.fail(c, err)
		return
	}
	details := map[string]interface{}{"org_id": org, "schedule_id": id, "name": s.Name}
	if run != nil {
		details["run_id"], details["status"] = run.ID, run.Status
	}
	h.audit(c, "automation.schedule.override_cancel", details)
	c.JSON(http.StatusOK, gin.H{"run": run})
}

// Apply POST /api/automation/schedules/:id/apply: write the value in
// force now.
func (h *AutomationHandler) Apply(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	run, err := h.Engine.ApplyNow(c.Request.Context(), org, id, username(c), time.Now())
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "automation.schedule.apply", map[string]interface{}{"org_id": org, "schedule_id": id, "value": run.Value, "run_id": run.ID, "status": run.Status})
	c.JSON(http.StatusOK, run)
}

// ---- scenes ----------------------------------------------------------------

// ListScenes GET /api/automation/scenes.
func (h *AutomationHandler) ListScenes(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.store().ListScenes(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetScene GET /api/automation/scenes/:id.
func (h *AutomationHandler) GetScene(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	sc, err := h.store().GetScene(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, sc)
}

// SaveScene POST /api/automation/scenes and PUT …/:id.
func (h *AutomationHandler) SaveScene(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var sc automation.Scene
	if err := c.ShouldBindJSON(&sc); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	sc.ID = 0
	if c.Param("id") != "" {
		id, ok := intParam(c, "id")
		if !ok {
			return
		}
		sc.ID = id
	}
	out, err := h.store().SaveScene(c.Request.Context(), org, &sc)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "automation.scene.save", map[string]interface{}{"org_id": org, "scene_id": out.ID, "name": out.Name, "steps": len(out.Steps)})
	c.JSON(http.StatusOK, out)
}

// DeleteScene DELETE /api/automation/scenes/:id (409 while a schedule or a
// rule uses it).
func (h *AutomationHandler) DeleteScene(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.store().DeleteScene(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "automation.scene.delete", map[string]interface{}{"org_id": org, "scene_id": id})
	c.Status(http.StatusNoContent)
}

// sceneWait is how long a request waits for a scene with delays: past it
// the answer is 202 with the run, which the log completes.
const sceneWait = 15 * time.Second

// ActivateScene POST /api/automation/scenes/:id/activate and
// DeactivateScene POST …/deactivate.
func (h *AutomationHandler) ActivateScene(c *gin.Context)   { h.sceneAction(c, true) }
func (h *AutomationHandler) DeactivateScene(c *gin.Context) { h.sceneAction(c, false) }

func (h *AutomationHandler) sceneAction(c *gin.Context, activate bool) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if _, err := h.store().GetScene(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	by := username(c)
	type outcome struct {
		run *automation.Run
		err error
	}
	done := make(chan outcome, 1)
	// The writes go on if the client leaves: a scene half done is worse.
	go func() {
		o := outcome{err: errors.New("the scene stopped on an internal error")}
		bg.Guard("automation scene", func() {
			ctx, cancel := context.WithTimeout(context.Background(), automation.MaxSceneTotal+time.Minute)
			defer cancel()
			if activate {
				o.run, o.err = h.Engine.ActivateScene(ctx, org, id, automation.TriggerManual, by)
			} else {
				o.run, o.err = h.Engine.DeactivateScene(ctx, org, id, automation.TriggerManual, by)
			}
		})
		done <- o
	}()
	action := "automation.scene.activate"
	if !activate {
		action = "automation.scene.deactivate"
	}
	select {
	case o := <-done:
		if o.err != nil {
			h.fail(c, o.err)
			return
		}
		h.audit(c, action, map[string]interface{}{"org_id": org, "scene_id": id, "run_id": o.run.ID, "status": o.run.Status})
		c.JSON(http.StatusOK, o.run)
	case <-time.After(sceneWait):
		h.audit(c, action, map[string]interface{}{"org_id": org, "scene_id": id, "status": automation.StatusRunning})
		c.JSON(http.StatusAccepted, gin.H{"status": automation.StatusRunning, "detail": "the scene is still running: its result will be in the log"})
	}
}

// ---- log -------------------------------------------------------------------

// Runs GET /api/automation/runs?kind=&ref_id=&limit=: the execution log,
// newest first.
func (h *AutomationHandler) Runs(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	f := automation.RunFilter{Kind: c.Query("kind")}
	f.RefID, _ = strconv.Atoi(c.Query("ref_id"))
	f.Limit, _ = strconv.Atoi(c.Query("limit"))
	if f.Kind != "" && f.Kind != automation.KindSchedule && f.Kind != automation.KindScene {
		c.JSON(http.StatusBadRequest, gin.H{"error": "kind is schedule or scene"})
		return
	}
	list, err := h.store().ListRuns(c.Request.Context(), org, f)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}
