package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
	"github.com/ralph/industrial-edge-middleware/internal/sequences"
)

// Interlocks and sequences (internal/sequences, docs/modules/SEQUENCES.md):
// definitions for the administrators; reset, bypass and the commands of the
// runs for whoever may write to the tags; reads for every member. Every query
// is limited to the request's organization.

// SequencesHandler serves /api/interlocks, /api/sequences and
// /api/sequence-runs.
type SequencesHandler struct {
	DB     *sql.DB
	Engine *sequences.Engine
}

func userPtr(c *gin.Context) *int {
	if user, _ := middleware.GetUserID(c); user > 0 {
		return &user
	}
	return nil
}

// seqError answers an error of the engine with its status and code.
func seqError(c *gin.Context, err error) {
	var b *sequences.BlockedError
	switch {
	case errors.As(err, &b):
		interlockRefused(c, err)
	case errors.Is(err, sequences.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found", "code": "not_found"})
	case errors.Is(err, calc.ErrSyntax):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_expression"})
	case errors.Is(err, sequences.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_definition"})
	case errors.Is(err, sequences.ErrBusy):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "sequence_busy"})
	case errors.Is(err, sequences.ErrDisabled):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "sequence_disabled"})
	case errors.Is(err, sequences.ErrCommand):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "invalid_command"})
	case errors.Is(err, sequences.ErrTripActive):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "interlock_trip_active"})
	case errors.Is(err, sequences.ErrNotTripped):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "interlock_not_tripped"})
	default:
		var ae *apiError
		if errors.As(err, &ae) {
			respondError(c, err)
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
}

// checkTags: each tag is the organization's and can be written with its value
// (the gateway takes writes, the value fits the tag's range).
func (h *SequencesHandler) checkTags(ctx context.Context, set *calc.TagSet, writes []sequences.StepWrite) error {
	for _, w := range writes {
		if !set.Has(w.TagID) {
			return failure(http.StatusBadRequest, fmt.Sprintf("tag %d is not a tag of this organization", w.TagID))
		}
		var gw int
		var code string
		if err := h.DB.QueryRowContext(ctx, `SELECT gateway_id, code FROM tags WHERE id = $1`, w.TagID).Scan(&gw, &code); err != nil {
			return failure(http.StatusBadRequest, fmt.Sprintf("tag %d: %v", w.TagID, err))
		}
		if err := GatewayAcceptsWrites(ctx, h.DB, gw, code); err != nil {
			return failure(http.StatusBadRequest, fmt.Sprintf("tag %d cannot be written: %v", w.TagID, err))
		}
		if _, err := ToDeviceValue(ctx, h.DB, w.TagID, w.Value); err != nil {
			return failure(http.StatusBadRequest, fmt.Sprintf("tag %d: %v", w.TagID, err))
		}
	}
	return nil
}

// ---- interlocks ---------------------------------------------------------------

// ListInterlocks handles GET /api/interlocks: each interlock with its state
// (status, the last evaluation of each condition, bypass).
func (h *SequencesHandler) ListInterlocks(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	list, err := h.Engine.ListInterlocks(c.Request.Context(), org)
	if err != nil {
		seqError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// InterlockLive is an interlock with its conditions evaluated now.
type InterlockLive struct {
	sequences.InterlockView
	Live []sequences.CondState `json:"live"`
}

// GetInterlock handles GET /api/interlocks/:id: the interlock, its state and
// each condition evaluated now on the live values.
func (h *SequencesHandler) GetInterlock(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	v, err := h.Engine.GetInterlock(c.Request.Context(), org, id)
	if err != nil {
		seqError(c, err)
		return
	}
	perms, trips := h.Engine.Evaluate(v)
	out := InterlockLive{InterlockView: *v, Live: []sequences.CondState{}}
	for i, cnd := range v.Permissives {
		out.Live = append(out.Live, sequences.CondState{Kind: sequences.KindPermissive, Name: cnd.Name, Value: perms[i].Value, Error: perms[i].Error})
	}
	for i, cnd := range v.Trips {
		out.Live = append(out.Live, sequences.CondState{Kind: sequences.KindTrip, Name: cnd.Name, Value: trips[i].Value, Error: trips[i].Error})
	}
	c.JSON(http.StatusOK, out)
}

// InterlockEvents handles GET /api/interlocks/:id/events: trips, resets,
// bypasses and refused writes, newest first.
func (h *SequencesHandler) InterlockEvents(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "200"))
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	list, err := h.Engine.InterlockEvents(c.Request.Context(), org, id, limit)
	if err != nil {
		seqError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// tagsFor are the tags an account may name in an interlock or a sequence, by
// id or, in a condition, by name: the organization's, or those of the areas it
// is limited to.
func (h *SequencesHandler) tagsFor(ctx context.Context, org int, plant *plantscope.Scope) (*calc.TagSet, error) {
	set, err := calc.OrgTags(ctx, h.DB, org)
	if err != nil {
		return nil, err
	}
	keep, err := plant.TagIDs(ctx)
	if err != nil {
		return nil, err
	}
	return set.Only(keep), nil
}

func (h *SequencesHandler) prepareInterlock(ctx context.Context, org int, plant *plantscope.Scope, in *sequences.Interlock) error {
	if err := in.Normalize(); err != nil {
		return err
	}
	set, err := h.tagsFor(ctx, org, plant)
	if err != nil {
		return err
	}
	if !set.Has(in.TargetTagID) {
		return failure(http.StatusBadRequest, fmt.Sprintf("tag %d is not a tag of this organization", in.TargetTagID))
	}
	if err = h.checkTags(ctx, set, []sequences.StepWrite{{TagID: in.TargetTagID, Value: in.SafeValue}}); err != nil {
		return err
	}
	in.Bindings, err = sequences.Compile(set, in.Expressions())
	return err
}

// SaveInterlock handles POST /api/interlocks and PUT /api/interlocks/:id.
func (h *SequencesHandler) SaveInterlock(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	in := sequences.Interlock{Enabled: true, Latching: true} // what an absent field means
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	in.ID, in.OrgID = 0, org
	action, status := "interlock.create", http.StatusCreated
	if p := c.Param("id"); p != "" {
		id, err := strconv.Atoi(p)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
			return
		}
		in.ID, action, status = id, "interlock.update", http.StatusOK
	}
	ctx := c.Request.Context()
	if err := h.prepareInterlock(ctx, org, plantscope.From(c), &in); err != nil {
		seqError(c, err)
		return
	}
	id, err := h.Engine.SaveInterlock(ctx, &in, userPtr(c))
	if err != nil {
		if seqDuplicate(err) {
			c.JSON(http.StatusConflict, gin.H{"error": "an interlock with this name exists", "code": "duplicate_name"})
			return
		}
		seqError(c, err)
		return
	}
	audit.Log(c, h.DB, audit.Entry{Action: action, Success: true, Details: map[string]interface{}{
		"org_id": org, "interlock_id": id, "name": in.Name, "target_tag_id": in.TargetTagID, "safe_value": in.SafeValue}})
	v, err := h.Engine.GetInterlock(ctx, org, id)
	if err != nil {
		seqError(c, err)
		return
	}
	c.JSON(status, v)
}

// DeleteInterlock handles DELETE /api/interlocks/:id; the alarms it holds
// open are cleared.
func (h *SequencesHandler) DeleteInterlock(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	alarms, err := h.Engine.DeleteInterlock(c.Request.Context(), org, id)
	if err != nil {
		seqError(c, err)
		return
	}
	for _, a := range alarms {
		if h.Engine.Hooks.ClearAlarm != nil {
			h.Engine.Hooks.ClearAlarm(c.Request.Context(), org, a)
		}
	}
	audit.Log(c, h.DB, audit.Entry{Action: "interlock.delete", Success: true, Details: map[string]interface{}{"org_id": org, "interlock_id": id}})
	c.JSON(http.StatusOK, gin.H{"deleted": id})
}

// ResetInterlock handles POST /api/interlocks/:id/reset: a tripped interlock
// back to healthy, once no trip holds.
func (h *SequencesHandler) ResetInterlock(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	err := h.Engine.Reset(c.Request.Context(), org, id, userPtr(c))
	audit.Log(c, h.DB, audit.Entry{Action: "interlock.reset", Success: err == nil, Details: auditErr(map[string]interface{}{
		"org_id": org, "interlock_id": id}, err)})
	if err != nil {
		seqError(c, err)
		return
	}
	h.respondInterlock(c, org, id)
}

// BypassRequest bypasses an interlock.
type BypassRequest struct {
	Minutes int    `json:"minutes" binding:"required"`
	Reason  string `json:"reason" binding:"required"`
}

// BypassInterlock handles POST /api/interlocks/:id/bypass: the interlock
// suspended for minutes, with a reason; an alarm stays open meanwhile.
func (h *SequencesHandler) BypassInterlock(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	var req BypassRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "minutes and reason are required"})
		return
	}
	err := h.Engine.Bypass(c.Request.Context(), org, id, time.Duration(req.Minutes)*time.Minute, req.Reason, userPtr(c))
	audit.Log(c, h.DB, audit.Entry{Action: "interlock.bypass", Success: err == nil, Details: auditErr(map[string]interface{}{
		"org_id": org, "interlock_id": id, "minutes": req.Minutes, "reason": req.Reason}, err)})
	if err != nil {
		seqError(c, err)
		return
	}
	h.respondInterlock(c, org, id)
}

// EndBypass handles DELETE /api/interlocks/:id/bypass.
func (h *SequencesHandler) EndBypass(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	err := h.Engine.EndBypass(c.Request.Context(), org, id, userPtr(c))
	audit.Log(c, h.DB, audit.Entry{Action: "interlock.bypass_end", Success: err == nil, Details: auditErr(map[string]interface{}{
		"org_id": org, "interlock_id": id}, err)})
	if err != nil {
		seqError(c, err)
		return
	}
	h.respondInterlock(c, org, id)
}

func (h *SequencesHandler) respondInterlock(c *gin.Context, org, id int) {
	v, err := h.Engine.GetInterlock(c.Request.Context(), org, id)
	if err != nil {
		seqError(c, err)
		return
	}
	c.JSON(http.StatusOK, v)
}

func seqDuplicate(err error) bool {
	var pe *pq.Error
	return errors.As(err, &pe) && pe.Code == "23505"
}

func auditErr(d map[string]interface{}, err error) map[string]interface{} {
	if err != nil {
		d["error"] = err.Error()
	}
	return d
}

// ---- sequences ----------------------------------------------------------------

// ListSequences handles GET /api/sequences: each sequence with its runs
// under way and its last run.
func (h *SequencesHandler) ListSequences(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	list, err := h.Engine.ListSequences(c.Request.Context(), org)
	if err != nil {
		seqError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetSequence handles GET /api/sequences/:id.
func (h *SequencesHandler) GetSequence(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	s, err := h.Engine.GetSequence(c.Request.Context(), org, id)
	if err != nil {
		seqError(c, err)
		return
	}
	c.JSON(http.StatusOK, s)
}

func (h *SequencesHandler) prepareSequence(ctx context.Context, org int, plant *plantscope.Scope, s *sequences.Sequence) error {
	if err := s.Normalize(); err != nil {
		return err
	}
	set, err := h.tagsFor(ctx, org, plant)
	if err != nil {
		return err
	}
	for i := range s.Steps {
		if err = h.checkTags(ctx, set, s.Steps[i].Writes); err != nil {
			return err
		}
	}
	if err = h.checkTags(ctx, set, s.AbortWrites); err != nil {
		return err
	}
	if s.AlarmTagID != nil && *s.AlarmTagID > 0 && !set.Has(*s.AlarmTagID) {
		return failure(http.StatusBadRequest, fmt.Sprintf("tag %d is not a tag of this organization", *s.AlarmTagID))
	}
	s.Bindings, err = sequences.Compile(set, s.Expressions())
	return err
}

// SaveSequence handles POST /api/sequences and PUT /api/sequences/:id.
func (h *SequencesHandler) SaveSequence(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	s := sequences.Sequence{Enabled: true}
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s.ID, s.OrgID = 0, org
	action, status := "sequence.create", http.StatusCreated
	if p := c.Param("id"); p != "" {
		id, err := strconv.Atoi(p)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
			return
		}
		s.ID, action, status = id, "sequence.update", http.StatusOK
	}
	ctx := c.Request.Context()
	if err := h.prepareSequence(ctx, org, plantscope.From(c), &s); err != nil {
		seqError(c, err)
		return
	}
	id, err := h.Engine.SaveSequence(ctx, &s, userPtr(c))
	if err != nil {
		if seqDuplicate(err) {
			c.JSON(http.StatusConflict, gin.H{"error": "a sequence with this name exists", "code": "duplicate_name"})
			return
		}
		seqError(c, err)
		return
	}
	audit.Log(c, h.DB, audit.Entry{Action: action, Success: true, Details: map[string]interface{}{
		"org_id": org, "sequence_id": id, "name": s.Name, "steps": len(s.Steps)}})
	out, err := h.Engine.GetSequence(ctx, org, id)
	if err != nil {
		seqError(c, err)
		return
	}
	c.JSON(status, out)
}

// DeleteSequence handles DELETE /api/sequences/:id (409 while a run is under
// way).
func (h *SequencesHandler) DeleteSequence(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	if err := h.Engine.DeleteSequence(c.Request.Context(), org, id); err != nil {
		seqError(c, err)
		return
	}
	audit.Log(c, h.DB, audit.Entry{Action: "sequence.delete", Success: true, Details: map[string]interface{}{"org_id": org, "sequence_id": id}})
	c.JSON(http.StatusOK, gin.H{"deleted": id})
}

// StartSequence handles POST /api/sequences/:id/start.
func (h *SequencesHandler) StartSequence(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	r, err := h.Engine.Start(c.Request.Context(), org, id, userPtr(c), writeSource(c, "api"))
	audit.Log(c, h.DB, audit.Entry{Action: "sequence.start", Success: err == nil, Details: auditErr(map[string]interface{}{
		"org_id": org, "sequence_id": id}, err)})
	if err != nil {
		seqError(c, err)
		return
	}
	c.JSON(http.StatusCreated, r)
}

// AbortSequence handles POST /api/sequences/:id/abort: every run under way
// of the sequence is aborted.
func (h *SequencesHandler) AbortSequence(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	n, err := h.Engine.AbortSequence(c.Request.Context(), org, id, userPtr(c))
	audit.Log(c, h.DB, audit.Entry{Action: "sequence.abort", Success: err == nil, Details: auditErr(map[string]interface{}{
		"org_id": org, "sequence_id": id, "runs": n}, err)})
	if err != nil {
		seqError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"aborted": n})
}

// ListRuns handles GET /api/sequence-runs (?sequence_id=, ?limit=).
func (h *SequencesHandler) ListRuns(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	seq, _ := strconv.Atoi(c.Query("sequence_id"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	list, err := h.Engine.ListRuns(c.Request.Context(), org, seq, limit)
	if err != nil {
		seqError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// RunDetail is a run with its log.
type RunDetail struct {
	*sequences.Run
	Log []sequences.RunLogEntry `json:"log"`
}

// GetRun handles GET /api/sequence-runs/:id: the run, each step's timing and
// results, its log.
func (h *SequencesHandler) GetRun(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	r, err := h.Engine.GetRun(c.Request.Context(), org, id)
	if err != nil {
		seqError(c, err)
		return
	}
	lg, err := h.Engine.RunLog(c.Request.Context(), org, id)
	if err != nil {
		seqError(c, err)
		return
	}
	c.JSON(http.StatusOK, RunDetail{Run: r, Log: lg})
}

// RunCommandRequest is a command to a run.
type RunCommandRequest struct {
	Command string `json:"command" binding:"required"`
}

// RunCommand handles POST /api/sequence-runs/:id/commands: hold, resume,
// abort, confirm.
func (h *SequencesHandler) RunCommand(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var req RunCommandRequest
	if err = c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "command is required (hold, resume, abort, confirm)"})
		return
	}
	switch req.Command {
	case sequences.CmdHold, sequences.CmdResume, sequences.CmdAbort, sequences.CmdConfirm:
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "command is hold, resume, abort or confirm", "code": "invalid_command"})
		return
	}
	r, err := h.Engine.Command(c.Request.Context(), org, id, req.Command, userPtr(c))
	audit.Log(c, h.DB, audit.Entry{Action: "sequence.run." + req.Command, Success: err == nil, Details: auditErr(map[string]interface{}{
		"org_id": org, "run_id": id}, err)})
	if err != nil {
		seqError(c, err)
		return
	}
	c.JSON(http.StatusOK, r)
}
