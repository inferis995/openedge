package handlers

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/forecast"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// Questions weeks ahead (internal/forecast, docs/modules/FORECASTING.md): when
// a value is reached, how much a period totals. Anyone in the organization can
// ask, save and read; changing or deleting a saved question is for its author
// or an admin, as for the trend views.

func (h *ForecastHandler) outlooks() *forecast.Outlooks {
	if h.runner != nil && h.runner.Outlooks != nil {
		return h.runner.Outlooks
	}
	return &forecast.Outlooks{DB: h.db}
}

// questionFailed answers for an error: the caller's mistake says what to
// change, anything else is ours and is logged.
func questionFailed(c *gin.Context, err error) {
	var bad *forecast.QuestionError
	switch {
	case errors.As(err, &bad):
		c.JSON(http.StatusBadRequest, gin.H{"error": bad.Msg})
	case errors.Is(err, forecast.ErrNoQuestion):
		c.JSON(http.StatusNotFound, gin.H{"error": "question not found"})
	default:
		log.Printf("[FORECAST] question: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to answer"})
	}
}

// Upcoming lists what is coming, soonest first: saved questions, maintenance
// due, spare parts running out, orders to finish, energy at the end of the
// month, alarms the forecasts see ahead.
func (h *ForecastHandler) Upcoming(c *gin.Context) {
	org, ok := orgFromContext(c)
	if !ok {
		return
	}
	items, err := h.outlooks().Upcoming(c.Request.Context(), org)
	if err != nil {
		log.Printf("[FORECAST] upcoming: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read what is coming"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// ListQuestions lists the saved questions with their latest answer.
func (h *ForecastHandler) ListQuestions(c *gin.Context) {
	org, ok := orgFromContext(c)
	if !ok {
		return
	}
	qs, err := h.outlooks().Questions(c.Request.Context(), org)
	if err != nil {
		questionFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, qs)
}

// readQuestion binds the body of a question of the caller's organization.
func readQuestion(c *gin.Context) (*forecast.Question, bool) {
	org, ok := orgFromContext(c)
	if !ok {
		return nil, false
	}
	q := forecast.Question{NotifyDays: 7}
	if err := c.ShouldBindJSON(&q); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return nil, false
	}
	// What the server says about a question is not the caller's to set.
	q.ID, q.OrgID, q.Answer, q.AnsweredAt, q.CreatedBy, q.Author = 0, org, nil, nil, nil, ""
	return &q, true
}

// energyOn: a question about a meter needs the energy module.
func (h *ForecastHandler) energyOn(c *gin.Context, org int, meter *int) bool {
	if meter == nil || modules.Enabled(c.Request.Context(), h.db, org, modules.Energy) {
		return true
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": "the energy module is off for this organization"})
	return false
}

// PreviewQuestion answers a question without saving it: a read, with the
// question in the query string, so that whoever may only read can ask.
func (h *ForecastHandler) PreviewQuestion(c *gin.Context) {
	org, ok := orgFromContext(c)
	if !ok {
		return
	}
	// Only these are the caller's to say: a query is bound by field name too.
	var ask struct {
		Kind      string   `form:"kind"`
		TagID     *int     `form:"tag_id"`
		MeterID   *int     `form:"meter_id"`
		Metric    string   `form:"metric"`
		Target    *float64 `form:"target"`
		Direction string   `form:"direction"`
		KeepJumps bool     `form:"keep_jumps"`
		Period    string   `form:"period"`
		From      string   `form:"from"`
		To        string   `form:"to"`
	}
	if err := c.ShouldBindQuery(&ask); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid question"})
		return
	}
	q := &forecast.Question{OrgID: org, Kind: ask.Kind, TagID: ask.TagID, MeterID: ask.MeterID, Metric: ask.Metric, Target: ask.Target,
		Direction: forecast.Direction(ask.Direction), KeepJumps: ask.KeepJumps, Period: ask.Period, From: ask.From, To: ask.To}
	if !h.energyOn(c, org, q.MeterID) {
		return
	}
	if err := h.outlooks().Ask(c.Request.Context(), q); err != nil {
		questionFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, q)
}

// CreateQuestion saves a question, answered.
func (h *ForecastHandler) CreateQuestion(c *gin.Context) {
	q, ok := readQuestion(c)
	if !ok || !h.energyOn(c, q.OrgID, q.MeterID) {
		return
	}
	if uid, ok := middleware.GetUserID(c); ok {
		q.CreatedBy = &uid
	}
	saved, err := h.outlooks().Save(c.Request.Context(), q)
	if err != nil {
		questionFailed(c, err)
		return
	}
	c.JSON(http.StatusCreated, saved)
}

// ownQuestion finds the question of the address and checks the caller may
// change it: its author, or an admin.
func (h *ForecastHandler) ownQuestion(c *gin.Context, org int) (*forecast.Question, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid question id"})
		return nil, false
	}
	q, err := h.outlooks().Question(c.Request.Context(), org, id)
	if err != nil {
		questionFailed(c, err)
		return nil, false
	}
	uid, known := middleware.GetUserID(c)
	if !callerIsAdmin(c) && (!known || q.CreatedBy == nil || *q.CreatedBy != uid) {
		c.JSON(http.StatusForbidden, gin.H{"error": "only its author or an administrator can change this question"})
		return nil, false
	}
	return q, true
}

// UpdateQuestion replaces a question and answers it again.
func (h *ForecastHandler) UpdateQuestion(c *gin.Context) {
	q, ok := readQuestion(c)
	if !ok || !h.energyOn(c, q.OrgID, q.MeterID) {
		return
	}
	old, ok := h.ownQuestion(c, q.OrgID)
	if !ok {
		return
	}
	q.ID = old.ID
	saved, err := h.outlooks().Save(c.Request.Context(), q)
	if err != nil {
		questionFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, saved)
}

// DeleteQuestion removes a question.
func (h *ForecastHandler) DeleteQuestion(c *gin.Context) {
	org, ok := orgFromContext(c)
	if !ok {
		return
	}
	q, ok := h.ownQuestion(c, org)
	if !ok {
		return
	}
	if err := h.outlooks().Delete(c.Request.Context(), org, q.ID); err != nil {
		questionFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "question deleted"})
}

// SuggestQuestions says what can be asked of a tag or an energy meter, with
// ready-made questions (its alarm limits, the end of the month).
func (h *ForecastHandler) SuggestQuestions(c *gin.Context) {
	org, ok := orgFromContext(c)
	if !ok {
		return
	}
	id := func(name string) (*int, bool) {
		raw := c.Query(name)
		if raw == "" {
			return nil, true
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid " + name})
			return nil, false
		}
		return &n, true
	}
	tag, ok := id("tag_id")
	if !ok {
		return
	}
	meter, ok := id("meter_id")
	if !ok || !h.energyOn(c, org, meter) {
		return
	}
	about, err := h.outlooks().Suggest(c.Request.Context(), org, tag, meter)
	if err != nil {
		questionFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, about)
}
