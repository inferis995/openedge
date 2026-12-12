package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/automation"
	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// Rules (internal/calc, docs/modules/CALCULATED_TAGS.md): a condition over the
// organization's tags, with an optional duration ("for 5 minutes"), a clear
// condition (hysteresis), a throttle, and actions — write a tag, raise an
// alarm, notify, call a webhook. engine-historian judges them; core-api
// carries out the actions (services/core-api/rules.go).

// RuleView is a rule as the API shows it.
type RuleView struct {
	ID             int           `json:"id"`
	Name           string        `json:"name"`
	Description    string        `json:"description"`
	Condition      string        `json:"condition"`
	ClearCondition string        `json:"clear_condition"`
	ForMs          int64         `json:"for_ms"`
	ClearForMs     int64         `json:"clear_for_ms"`
	ThrottleMs     int64         `json:"throttle_ms"`
	Severity       string        `json:"severity"`
	Actions        []calc.Action `json:"actions"`
	Enabled        bool          `json:"enabled"`
	Template       string        `json:"template"`
	Inputs         []CalcInput   `json:"inputs"`
	UpdatedAt      time.Time     `json:"updated_at"`
	State          RuleStateView `json:"state"`
}

// RuleStateView is where the rule stands.
type RuleStateView struct {
	State        string     `json:"state"`
	Since        *time.Time `json:"since"`
	LastValue    *float64   `json:"last_value"`
	LastEvalAt   *time.Time `json:"last_eval_at"`
	Error        string     `json:"last_error"`
	LastFiredAt  *time.Time `json:"last_fired_at"`
	AlarmEventID *int       `json:"alarm_event_id"`
}

const ruleSelect = `
	SELECT r.id, r.name, r.description, r.condition, r.clear_condition, r.for_ms, r.clear_for_ms, r.throttle_ms,
	       r.severity, r.actions, r.enabled, r.template, r.inputs, r.updated_at,
	       COALESCE(st.state, 'inactive'), st.since, st.last_value, st.last_eval_at, COALESCE(st.last_error, ''),
	       st.last_fired_at, st.alarm_event_id
	FROM automation_rules r LEFT JOIN rule_state st ON st.rule_id = r.id
	WHERE r.org_id = $1`

func (h *CalcHandler) queryRules(ctx context.Context, org int, extra string, args ...interface{}) ([]RuleView, error) {
	rows, err := h.db.QueryContext(ctx, ruleSelect+extra+` ORDER BY r.name, r.id`, append([]interface{}{org}, args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []RuleView{}
	var all []int64
	for rows.Next() {
		var r RuleView
		var actions []byte
		var inputs pq.Int64Array
		var since, evalAt, firedAt sql.NullTime
		var lv sql.NullFloat64
		var alarm sql.NullInt64
		if err = rows.Scan(&r.ID, &r.Name, &r.Description, &r.Condition, &r.ClearCondition, &r.ForMs, &r.ClearForMs,
			&r.ThrottleMs, &r.Severity, &actions, &r.Enabled, &r.Template, &inputs, &r.UpdatedAt,
			&r.State.State, &since, &lv, &evalAt, &r.State.Error, &firedAt, &alarm); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(actions, &r.Actions)
		if r.Actions == nil {
			r.Actions = []calc.Action{}
		}
		if since.Valid {
			r.State.Since = &since.Time
		}
		if lv.Valid {
			r.State.LastValue = &lv.Float64
		}
		if evalAt.Valid {
			r.State.LastEvalAt = &evalAt.Time
		}
		if firedAt.Valid {
			r.State.LastFiredAt = &firedAt.Time
		}
		if alarm.Valid {
			a := int(alarm.Int64)
			r.State.AlarmEventID = &a
		}
		r.Inputs = []CalcInput{}
		for _, id := range inputs {
			r.Inputs = append(r.Inputs, CalcInput{ID: int(id)})
			all = append(all, id)
		}
		out = append(out, r)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	names, err := h.tagNames(ctx, org, all)
	if err != nil {
		return nil, err
	}
	for i := range out {
		for j := range out[i].Inputs {
			n := names[out[i].Inputs[j].ID]
			out[i].Inputs[j].Alias, out[i].Inputs[j].Calc = n.alias, n.calc
		}
	}
	return out, nil
}

// ListRules handles GET /api/rules.
func (h *CalcHandler) ListRules(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	list, err := h.queryRules(c.Request.Context(), org, "")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list the rules"})
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetRule handles GET /api/rules/:id.
func (h *CalcHandler) GetRule(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	list, err := h.queryRules(c.Request.Context(), org, " AND r.id = $2", id)
	respondOne(c, http.StatusOK, list, err, "rule")
}

// RuleRequest creates or changes a rule.
type RuleRequest struct {
	Name           string        `json:"name"`
	Description    string        `json:"description"`
	Condition      string        `json:"condition"`
	ClearCondition string        `json:"clear_condition"`
	ForMs          int64         `json:"for_ms"`
	ClearForMs     int64         `json:"clear_for_ms"`
	ThrottleMs     int64         `json:"throttle_ms"`
	Severity       string        `json:"severity"`
	Actions        []calc.Action `json:"actions"`
	Enabled        *bool         `json:"enabled"`
	Template       string        `json:"template"`
}

// ruleCompiled is a rule's request, checked.
type ruleCompiled struct {
	inputs   []int
	bindings map[string]int
}

// checkRule validates a rule for the organization: its expressions, its
// timing and every action (its tag, its webhook, whether the tag can be
// written).
func (h *CalcHandler) checkRule(ctx context.Context, org int, r *RuleRequest) (*ruleCompiled, error) {
	if err := r.normalize(); err != nil {
		return nil, err
	}
	set, err := calc.OrgTags(ctx, h.db, org)
	if err != nil {
		return nil, err
	}
	out, err := r.compile(set)
	if err != nil {
		return nil, err
	}
	if len(r.Actions) > calc.MaxActions {
		return nil, fmt.Errorf("at most %d actions", calc.MaxActions)
	}
	for i := range r.Actions {
		if err := h.checkAction(ctx, org, set, &r.Actions[i]); err != nil {
			return nil, fmt.Errorf("action %d: %w", i+1, err)
		}
	}
	if r.Actions == nil {
		r.Actions = []calc.Action{}
	}
	return out, nil
}

// normalize checks the fields of a rule that need no database.
func (r *RuleRequest) normalize() error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || len(r.Name) > 200 {
		return fmt.Errorf("name is required (at most 200 characters)")
	}
	if len(r.Description) > 2000 || len(r.Template) > 64 {
		return fmt.Errorf("description (2000) or template (64) too long")
	}
	if strings.HasPrefix(r.Template, fddTemplatePrefix) {
		return fmt.Errorf("templates starting with %q are the FDD module's", fddTemplatePrefix)
	}
	r.Severity = strings.ToLower(strings.TrimSpace(r.Severity))
	if r.Severity == "" {
		r.Severity = "warning"
	}
	if !calc.Severities[r.Severity] {
		return fmt.Errorf("unknown severity %q (info, warning, critical)", r.Severity)
	}
	r.ClearCondition = strings.TrimSpace(r.ClearCondition)
	return calc.ValidateTiming(calc.RuleTiming{For: r.ForMs, ClearFor: r.ClearForMs, Throttle: r.ThrottleMs})
}

// compile compiles the condition and the clear condition for the
// organization's tags: what they read, and how each name was resolved.
func (r *RuleRequest) compile(set *calc.TagSet) (*ruleCompiled, error) {
	cond, err := calc.Compile(r.Condition, set, nil)
	if err != nil {
		return nil, fmt.Errorf("condition: %w", err)
	}
	out := &ruleCompiled{inputs: cond.Inputs, bindings: cond.Bindings}
	if r.ClearCondition == "" {
		return out, nil
	}
	clr, err := calc.Compile(r.ClearCondition, set, nil)
	if err != nil {
		return nil, fmt.Errorf("clear condition: %w", err)
	}
	seen := map[int]bool{}
	for _, id := range out.inputs {
		seen[id] = true
	}
	for _, id := range clr.Inputs {
		if !seen[id] {
			out.inputs = append(out.inputs, id)
		}
	}
	for k, v := range clr.Bindings {
		out.bindings[k] = v
	}
	return out, nil
}

// checkAction checks one action for the organization: its tag is the
// organization's (and can be written, for a write), its webhook too.
func (h *CalcHandler) checkAction(ctx context.Context, org int, set *calc.TagSet, a *calc.Action) error {
	if err := calc.ValidateAction(a); err != nil {
		return err
	}
	switch a.Type {
	case calc.ActionWrite, calc.ActionAlarm:
		if !set.Has(a.TagID) {
			return fmt.Errorf("tag %d is not a tag of this organization", a.TagID)
		}
		if a.Type == calc.ActionWrite {
			return h.checkWritable(ctx, a)
		}
	case calc.ActionSequence:
		var o int
		if err := h.db.QueryRowContext(ctx, `SELECT org_id FROM sequences WHERE id = $1`, a.SequenceID).Scan(&o); err != nil || o != org {
			return fmt.Errorf("sequence %d is not a sequence of this organization", a.SequenceID)
		}
	case calc.ActionScene:
		if !automation.SceneOfOrg(ctx, h.db, org, a.SceneID) {
			return fmt.Errorf("scene %d is not a scene of this organization", a.SceneID)
		}
	case calc.ActionWebhook:
		if a.WebhookID > 0 {
			var o int
			if err := h.db.QueryRowContext(ctx, `SELECT org_id FROM webhooks WHERE id = $1`, a.WebhookID).Scan(&o); err != nil || o != org {
				return fmt.Errorf("webhook %d is not a webhook of this organization", a.WebhookID)
			}
		}
	}
	return nil
}

// checkWritable: the tag's gateway accepts writes and the value fits it.
func (h *CalcHandler) checkWritable(ctx context.Context, a *calc.Action) error {
	var gw int
	var code string
	if err := h.db.QueryRowContext(ctx, `SELECT gateway_id, code FROM tags WHERE id = $1`, a.TagID).Scan(&gw, &code); err != nil {
		return fmt.Errorf("tag %d: %v", a.TagID, err)
	}
	if err := GatewayAcceptsWrites(ctx, h.db, gw, code); err != nil {
		return fmt.Errorf("tag %d cannot be written: %v", a.TagID, err)
	}
	if v, ok := a.Value.(float64); ok {
		if _, err := ToDeviceValue(ctx, h.db, a.TagID, v); err != nil {
			return err
		}
	}
	return nil
}

func ruleError(c *gin.Context, err error) {
	if errors.Is(err, calc.ErrSyntax) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_expression"})
		return
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_definition"})
}

// CreateRule handles POST /api/rules.
func (h *CalcHandler) CreateRule(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	var req RuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	rc, err := h.checkRule(ctx, org, &req)
	if err != nil {
		ruleError(c, err)
		return
	}
	enabled := req.Enabled == nil || *req.Enabled
	actions, _ := json.Marshal(req.Actions)
	bindings, _ := json.Marshal(rc.bindings)
	user, _ := middleware.GetUserID(c)
	var by interface{}
	if user > 0 {
		by = user
	}
	var id int
	if err = h.db.QueryRowContext(ctx, `
		INSERT INTO automation_rules (org_id, name, description, condition, clear_condition, inputs, bindings, for_ms,
			clear_for_ms, throttle_ms, severity, actions, enabled, template, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15) RETURNING id`,
		org, req.Name, req.Description, strings.TrimSpace(req.Condition), req.ClearCondition, pq.Array(int64s(rc.inputs)),
		bindings, req.ForMs, req.ClearForMs, req.ThrottleMs, req.Severity, actions, enabled, req.Template, by).Scan(&id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create the rule"})
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: "rule.create", Success: true, Details: map[string]interface{}{
		"rule_id": id, "name": req.Name, "condition": req.Condition, "org_id": org}})
	h.reload()
	list, err := h.queryRules(ctx, org, " AND r.id = $2", id)
	if err != nil || len(list) == 0 {
		c.JSON(http.StatusCreated, gin.H{"id": id})
		return
	}
	c.JSON(http.StatusCreated, list[0])
}

// UpdateRule handles PUT /api/rules/:id: the whole rule is replaced. Where
// the rule stands is kept (an active rule stays active until it clears).
func (h *CalcHandler) UpdateRule(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var req RuleRequest
	if err = c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	if h.fddOwned(c, org, id) {
		return
	}
	rc, err := h.checkRule(ctx, org, &req)
	if err != nil {
		ruleError(c, err)
		return
	}
	enabled := req.Enabled == nil || *req.Enabled
	actions, _ := json.Marshal(req.Actions)
	bindings, _ := json.Marshal(rc.bindings)
	res, err := h.db.ExecContext(ctx, `
		UPDATE automation_rules SET name = $3, description = $4, condition = $5, clear_condition = $6, inputs = $7,
			bindings = $8, for_ms = $9, clear_for_ms = $10, throttle_ms = $11, severity = $12, actions = $13,
			enabled = $14, template = $15, updated_at = now()
		WHERE id = $1 AND org_id = $2`,
		id, org, req.Name, req.Description, strings.TrimSpace(req.Condition), req.ClearCondition, pq.Array(int64s(rc.inputs)),
		bindings, req.ForMs, req.ClearForMs, req.ThrottleMs, req.Severity, actions, enabled, req.Template)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update the rule"})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "rule not found"})
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: "rule.update", Success: true, Details: map[string]interface{}{
		"rule_id": id, "name": req.Name, "condition": req.Condition, "org_id": org}})
	h.reload()
	list, err := h.queryRules(ctx, org, " AND r.id = $2", id)
	if err != nil || len(list) == 0 {
		c.JSON(http.StatusOK, gin.H{"id": id})
		return
	}
	c.JSON(http.StatusOK, list[0])
}

// DeleteRule handles DELETE /api/rules/:id. An alarm the rule holds open is
// cleared.
func (h *CalcHandler) DeleteRule(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	ctx := c.Request.Context()
	if h.fddOwned(c, org, id) {
		return
	}
	var alarm sql.NullInt64
	_ = h.db.QueryRowContext(ctx, `SELECT st.alarm_event_id FROM rule_state st JOIN automation_rules r ON r.id = st.rule_id
		WHERE r.id = $1 AND r.org_id = $2`, id, org).Scan(&alarm)
	res, err := h.db.ExecContext(ctx, `DELETE FROM automation_rules WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete the rule"})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "rule not found"})
		return
	}
	if alarm.Valid {
		_, _ = h.db.ExecContext(ctx, `UPDATE alarm_events SET status = 'CLEARED', clear_time = now()
			WHERE id = $1 AND clear_time IS NULL`, alarm.Int64)
	}
	audit.Log(c, h.db, audit.Entry{Action: "rule.delete", Success: true, Details: map[string]interface{}{"rule_id": id, "org_id": org}})
	h.reload()
	c.Status(http.StatusNoContent)
}

// RuleEvent is one transition of a rule, with what its actions did.
type RuleEvent struct {
	ID        int64           `json:"id"`
	From      string          `json:"from"`
	To        string          `json:"to"`
	Fired     bool            `json:"fired"`
	Value     *float64        `json:"value"`
	At        time.Time       `json:"at"`
	HandledAt *time.Time      `json:"handled_at"`
	Outcome   json.RawMessage `json:"outcome" swaggertype:"object"`
}

// RuleEvents handles GET /api/rules/:id/events: the latest transitions.
func (h *CalcHandler) RuleEvents(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := h.db.QueryContext(c.Request.Context(), `
		SELECT e.id, e.from_state, e.to_state, e.fired, e.value, e.at, e.handled_at, e.outcome
		FROM rule_events e WHERE e.rule_id = $1 AND e.org_id = $2 ORDER BY e.id DESC LIMIT $3`, id, org, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the events"})
		return
	}
	defer func() { _ = rows.Close() }()
	out := []RuleEvent{}
	for rows.Next() {
		var e RuleEvent
		var v sql.NullFloat64
		var handled sql.NullTime
		var outcome []byte
		if err := rows.Scan(&e.ID, &e.From, &e.To, &e.Fired, &v, &e.At, &handled, &outcome); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the events"})
			return
		}
		if v.Valid {
			e.Value = &v.Float64
		}
		if handled.Valid {
			e.HandledAt = &handled.Time
		}
		if len(outcome) > 0 {
			e.Outcome = outcome
		} else {
			e.Outcome = json.RawMessage("null")
		}
		out = append(out, e)
	}
	c.JSON(http.StatusOK, out)
}

// TestRule handles POST /api/rules/test: the condition (and the clear
// condition) evaluated now, saving nothing.
func (h *CalcHandler) TestRule(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	var req struct {
		Condition      string `json:"condition"`
		ClearCondition string `json:"clear_condition"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	set, err := calc.OrgTags(ctx, h.db, org)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the tags"})
		return
	}
	cond, err := calc.Compile(req.Condition, set, nil)
	if err != nil {
		ruleError(c, fmt.Errorf("condition: %w", err))
		return
	}
	out := gin.H{"condition": h.evaluate(ctx, org, cond)}
	if strings.TrimSpace(req.ClearCondition) != "" {
		clr, err := calc.Compile(req.ClearCondition, set, nil)
		if err != nil {
			ruleError(c, fmt.Errorf("clear condition: %w", err))
			return
		}
		out["clear_condition"] = h.evaluate(ctx, org, clr)
	}
	c.JSON(http.StatusOK, out)
}

// fddTemplatePrefix marks the rules the FDD module writes (internal/fdd,
// RuleTemplatePrefix): the module owns them.
const fddTemplatePrefix = "fdd:"

// fddOwned answers 409 for a rule the FDD module owns: it is changed
// through /api/fdd (the unit's rules), never here.
func (h *CalcHandler) fddOwned(c *gin.Context, org, id int) bool {
	var tmpl string
	if h.db.QueryRowContext(c.Request.Context(), `SELECT template FROM automation_rules WHERE id = $1 AND org_id = $2`, id, org).Scan(&tmpl) != nil {
		return false
	}
	if strings.HasPrefix(tmpl, fddTemplatePrefix) {
		c.JSON(http.StatusConflict, gin.H{"error": "this rule belongs to a unit of the FDD module: change it under /api/fdd",
			"code": "fdd_rule"})
		return true
	}
	return false
}
