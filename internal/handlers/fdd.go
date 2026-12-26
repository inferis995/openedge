// Package handlers — HVAC fault detection and diagnostics (docs/modules/BUILDINGS.md):
// the rule library, the units it watches, their faults sorted by cost, and
// the work order a fault opens in the CMMS. The logic is in internal/fdd.
package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/cmms"
	"github.com/ralph/industrial-edge-middleware/internal/equipment"
	"github.com/ralph/industrial-edge-middleware/internal/fdd"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// FDDHandler serves /api/fdd.
type FDDHandler struct {
	Store *fdd.Store
	CMMS  *cmms.Store
	// Fanout raises, clears and publishes what a fault transition calls
	// for (the alarm, the namespace): core-api's.
	Fanout func(ctx context.Context, org int, tr fdd.Transition)
	// Learn configures the learning detector run by POST …/learn.
	Learn fdd.LearnConfig
}

// orgOf is the caller's organization; FDD has no cross-organization view.
func orgOf(c *gin.Context) (int, bool) {
	org, ok := middleware.GetOrganizationID(c)
	if !ok || org <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "select an organization first"})
		return 0, false
	}
	return org, true
}

func username(c *gin.Context) string {
	u, _ := middleware.GetUsername(c)
	return u
}

func intParam(c *gin.Context, name string) (int, bool) {
	id, err := strconv.Atoi(c.Param(name))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid " + name})
		return 0, false
	}
	return id, true
}

// moduleOff answers the 403 of a module the request also needs.
func moduleOff(c *gin.Context, key string) {
	m, _ := modules.Get(key)
	c.JSON(http.StatusForbidden, gin.H{"error": "module '" + key + "' (" + m.Name.En + ") is disabled for this organization",
		"code": middleware.ModuleDisabledCode, "module": key})
}

// storeError answers an error of a pack's store.
func storeError(c *gin.Context, err error, notFound error, isValidation func(error) bool) {
	var ce *cmms.ConflictError
	var te *cmms.TransitionError
	switch {
	case errors.Is(err, notFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	case isValidation(err):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.As(err, &ce):
		body := gin.H{"error": ce.Msg}
		if ce.ID > 0 {
			body["work_order_id"] = ce.ID
		}
		c.JSON(http.StatusConflict, body)
	case errors.As(err, &te):
		c.JSON(http.StatusConflict, gin.H{"error": te.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}

func (h *FDDHandler) fail(c *gin.Context, err error) {
	storeError(c, err, fdd.ErrNotFound, fdd.IsValidation)
}

// Templates GET /api/fdd/templates: the templates with their roles and rules.
func (h *FDDHandler) Templates(c *gin.Context) { c.JSON(http.StatusOK, fdd.Templates()) }

// Rules GET /api/fdd/rules: the rule library.
func (h *FDDHandler) Rules(c *gin.Context) { c.JSON(http.StatusOK, fdd.Rules()) }

// FDDMatchRequest picks a unit's tags to recognize.
type FDDMatchRequest struct {
	GatewayID int    `json:"gateway_id" binding:"required"`
	Prefix    string `json:"prefix"`
	Template  string `json:"template" binding:"required"`
}

// Match POST /api/fdd/match: proposes the bindings of a unit's tags.
func (h *FDDHandler) Match(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var req FDDMatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if _, ok := fdd.Template(req.Template); !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown template " + req.Template})
		return
	}
	rows, err := h.Store.DB.QueryContext(c.Request.Context(), `
		SELECT t.id, t.code, t.alias, t.data_type, COALESCE(t.eu_unit, ''), t.value_labels IS NOT NULL
		FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE t.gateway_id = $1 AND s.org_id = $2
		  AND ($3 = '' OR lower(t.code) LIKE lower($3) || '%' OR lower(t.alias) LIKE lower($3) || '%')
		ORDER BY t.id LIMIT 2000`, req.GatewayID, org, strings.TrimSpace(req.Prefix))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the tags"})
		return
	}
	defer func() { _ = rows.Close() }()
	var cands []equipment.Candidate
	for rows.Next() {
		var cand equipment.Candidate
		if err := rows.Scan(&cand.ID, &cand.Code, &cand.Name, &cand.DataType, &cand.Unit, &cand.HasLabels); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the tags"})
			return
		}
		cands = append(cands, cand)
	}
	if len(cands) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "no tag of this gateway starts with that prefix"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"match": fdd.MatchTemplate(req.Template, cands), "tags": cands})
}

// GetSettings GET /api/fdd/settings.
func (h *FDDHandler) GetSettings(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	s, err := h.Store.GetSettings(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, s)
}

// PutSettings PUT /api/fdd/settings.
func (h *FDDHandler) PutSettings(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	s := fdd.DefaultSettings()
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.Store.PutSettings(c.Request.Context(), org, s); err != nil {
		h.fail(c, err)
		return
	}
	audit.Log(c, h.Store.DB, audit.Entry{Action: "fdd.settings", Success: true, Details: map[string]interface{}{"org_id": org, "settings": s}})
	c.JSON(http.StatusOK, s)
}

// ListEquipment GET /api/fdd/equipment.
func (h *FDDHandler) ListEquipment(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.ListEquipment(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetEquipment GET /api/fdd/equipment/:id: the unit with its rules.
func (h *FDDHandler) GetEquipment(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	e, err := h.Store.GetEquipment(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, e)
}

// SaveEquipment POST /api/fdd/equipment, PUT /api/fdd/equipment/:id.
func (h *FDDHandler) SaveEquipment(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id := 0
	if c.Param("id") != "" {
		if id, ok = intParam(c, "id"); !ok {
			return
		}
	}
	var in fdd.EquipmentInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	e, err := h.Store.SaveEquipment(c.Request.Context(), org, id, &in)
	if err != nil {
		h.fail(c, err)
		return
	}
	audit.Log(c, h.Store.DB, audit.Entry{Action: "fdd.equipment.save", Success: true, Details: map[string]interface{}{
		"org_id": org, "equipment_id": e.ID, "name": e.Name, "template": e.Template, "roles": e.Roles}})
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, e)
}

// DeleteEquipment DELETE /api/fdd/equipment/:id: its rules leave the
// engine, the alarms of its faults clear.
func (h *FDDHandler) DeleteEquipment(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	open, err := h.Store.DeleteEquipment(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	if h.Fanout != nil {
		for i := range open {
			f := open[i]
			now := time.Now()
			f.Status, f.ClearedAt = "cleared", &now
			h.Fanout(ctx, org, fdd.Transition{Fault: &f, Action: "cleared"})
		}
	}
	audit.Log(c, h.Store.DB, audit.Entry{Action: "fdd.equipment.delete", Success: true, Details: map[string]interface{}{"org_id": org, "equipment_id": id}})
	c.Status(http.StatusNoContent)
}

// UpdateRule PUT /api/fdd/equipment/:id/rules/:key: a rule's enabled,
// severity, persistence and parameters on the unit.
func (h *FDDHandler) UpdateRule(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	var rs fdd.RuleSettings
	if err := c.ShouldBindJSON(&rs); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	e, err := h.Store.UpdateRule(c.Request.Context(), org, id, c.Param("key"), rs)
	if err != nil {
		h.fail(c, err)
		return
	}
	audit.Log(c, h.Store.DB, audit.Entry{Action: "fdd.rule.update", Success: true, Details: map[string]interface{}{
		"org_id": org, "equipment_id": id, "rule": c.Param("key")}})
	c.JSON(http.StatusOK, e)
}

// ReplayRequest is how far back to replay a unit's rules.
type ReplayRequest struct {
	Hours float64 `json:"hours"`
}

// Replay POST /api/fdd/equipment/:id/replay: the unit's rules judged on its
// history (default the last 24 hours, at most 7 days), as the engine would
// have: the episodes each would have raised. Nothing is stored.
func (h *FDDHandler) Replay(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	var req ReplayRequest
	_ = c.ShouldBindJSON(&req)
	if req.Hours <= 0 {
		req.Hours = 24
	}
	if req.Hours > 168 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "at most 168 hours"})
		return
	}
	ctx := c.Request.Context()
	e, err := h.Store.GetEquipment(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	to := time.Now()
	from := to.Add(-time.Duration(req.Hours * float64(time.Hour)))
	series := map[int][]calc.Sample{}
	for _, tag := range e.Roles {
		s, err := calc.History(ctx, h.Store.DB, tag, from.Add(-2*time.Hour).UnixMilli(), to.UnixMilli(), 200_000)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the history"})
			return
		}
		series[tag] = s
	}
	type result struct {
		Rule     string        `json:"rule_key"`
		Status   string        `json:"status"`
		Episodes []fdd.Episode `json:"episodes"`
	}
	out := []result{}
	for i := range e.Rules {
		ri := &e.Rules[i]
		r, ok := fdd.RuleByKey(ri.Key)
		if !ok {
			continue
		}
		params := map[string]float64{}
		for k, v := range e.Params {
			params[k] = v
		}
		for k, v := range ri.Params {
			params[k] = v
		}
		cond, missing := fdd.Build(&r, e.Template, e.Roles, params)
		res := result{Rule: ri.Key, Status: "ok", Episodes: []fdd.Episode{}}
		if len(missing) > 0 {
			res.Status = "missing: " + strings.Join(missing, ", ")
		} else if eps, err := fdd.Replay(cond, e.Roles, ri.ForS, series, from.UnixMilli(), to.UnixMilli(), 60_000); err != nil {
			res.Status = "invalid: " + err.Error()
		} else if eps != nil {
			res.Episodes = eps
		}
		out = append(out, res)
	}
	c.JSON(http.StatusOK, gin.H{"from": from, "to": to, "rules": out})
}

// LearnNow POST /api/fdd/equipment/:id/learn: (re)trains the unit's model
// on its history and judges its latest buckets now.
func (h *FDDHandler) LearnNow(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	e, err := h.Store.GetEquipment(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	s, err := h.Store.GetSettings(ctx, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	e.Model, e.ModelAt = nil, nil
	tr, f, err := h.Store.Learn(ctx, e, s, time.Now(), h.Learn)
	if err != nil {
		h.fail(c, err)
		return
	}
	if h.Fanout != nil && (tr.Action == "opened" || tr.Action == "cleared") {
		h.Fanout(ctx, org, tr)
	}
	e, _ = h.Store.GetEquipment(ctx, org, id)
	c.JSON(http.StatusOK, gin.H{"model": e.Model, "usable": e.Model.Usable(), "finding": f, "action": tr.Action})
}

// ListFaults GET /api/fdd/faults?status=active&equipment_id=&from=&to=:
// active faults by hourly cost, highest first.
func (h *FDDHandler) ListFaults(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	f := fdd.FaultFilter{Status: c.Query("status"), Limit: intQuery(c, "limit")}
	f.EquipmentID, _ = strconv.Atoi(c.Query("equipment_id"))
	if f.Status != "" && f.Status != "active" && f.Status != "cleared" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "status is active or cleared"})
		return
	}
	for _, p := range []struct {
		name string
		dst  **time.Time
	}{{"from", &f.From}, {"to", &f.To}} {
		if s := c.Query(p.name); s != "" {
			t, err := parseHistoryTime(s)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": p.name + ": " + err.Error()})
				return
			}
			*p.dst = &t
		}
	}
	list, err := h.Store.ListFaults(c.Request.Context(), org, f)
	if err != nil {
		h.fail(c, err)
		return
	}
	total := 0.0
	for i := range list {
		if list[i].Status == "active" {
			total += list[i].CostPerHour
		}
	}
	c.JSON(http.StatusOK, gin.H{"faults": list, "active_cost_per_hour": float64(int64(total*100+0.5)) / 100})
}

// GetFault GET /api/fdd/faults/:id.
func (h *FDDHandler) GetFault(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	f, err := h.Store.GetFault(c.Request.Context(), org, int64(id))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, f)
}

// WorkOrderForFault POST /api/fdd/faults/:id/work-order: opens the
// fault's work order in the CMMS (module cmms), filled from the fault: its
// unit's asset, a priority from its severity, the recommended action as
// the checklist, the evidence in the description. A second call answers
// 409 with the work order already open.
func (h *FDDHandler) WorkOrderForFault(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if !middleware.IsGlobalAdmin(c) && !modules.Enabled(ctx, h.Store.DB, org, modules.CMMS) {
		moduleOff(c, modules.CMMS)
		return
	}
	var body struct {
		Assignee string     `json:"assignee"`
		DueAt    *time.Time `json:"due_at"`
	}
	_ = c.ShouldBindJSON(&body)
	w, err := WorkOrderFromFault(ctx, h.Store, h.CMMS, org, int64(id), body.Assignee, body.DueAt, username(c))
	if err != nil {
		if errors.Is(err, fdd.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		storeError(c, err, cmms.ErrNotFound, cmms.IsValidation)
		return
	}
	audit.Log(c, h.Store.DB, audit.Entry{Action: "cmms.work_order.create", Success: true, Details: map[string]interface{}{
		"org_id": org, "work_order_id": w.ID, "number": w.Number, "source": "fdd", "fault_id": id}})
	c.JSON(http.StatusCreated, w)
}

// WorkOrderFromFault makes a fault's work order and links it to the fault.
func WorkOrderFromFault(ctx context.Context, fs *fdd.Store, cs *cmms.Store, org int, faultID int64, assignee string, due *time.Time, by string) (*cmms.WorkOrder, error) {
	f, err := fs.GetFault(ctx, org, faultID)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	num := func(v float64, decimals int) string { return reports.FormatNumber(v, decimals, "it") }
	fmt.Fprintf(&b, "%s\n\n%s\n\nCosto stimato: %s %s/h (%s kW sprecati a %s €/kWh).\nInizio: %s.\nEvidenze:",
		f.DescIt, f.Message, num(f.CostPerHour, 2), f.Currency, num(f.WasteKW, 1), num(f.PriceEURKWh, 3),
		f.StartedAt.In(orgzone.Load(ctx, cs.DB, org).Location(0, time.Local)).Format("02/01/2006 15:04"))
	for _, t := range f.Evidence.Tags {
		fmt.Fprintf(&b, "\n- %s: %s (tag %d)", t.Role, t.Alias, t.TagID)
	}
	if f.Evidence.Condition != "" {
		fmt.Fprintf(&b, "\nCondizione: %s", f.Evidence.Condition)
	}
	eq := f.EquipmentID
	asset := cs.AssetFor(ctx, org, &eq, f.AssetID, nil)
	ref := f.ID
	w, err := cs.CreateWorkOrder(ctx, org, &cmms.WOInput{
		Title: truncateRunes(fmt.Sprintf("FDD: %s – %s", f.NameIt, f.Equipment), 200), Description: b.String(), AssetID: asset,
		Source: cmms.SourceFDD, SourceRef: &ref, Priority: cmms.PriorityFromSeverity(f.Severity), Assignee: assignee, DueAt: due,
		Checklist: []string{truncateRunes(f.ActionIt, 300), "Verificare che il guasto sia rientrato"},
	}, by)
	if err != nil {
		return nil, err
	}
	if err := fs.SetWorkOrder(ctx, org, f.ID, w.ID); err != nil {
		return w, err
	}
	return w, nil
}

// saveOne binds the body into v and saves it under the caller's organization
// (no :id creates, 201; an :id replaces, 200), auditing action with what
// details says of the result.
func saveOne[T any, R any](c *gin.Context, db *sql.DB, v *T, save func(ctx context.Context, org, id int, v *T) (R, error),
	fail func(*gin.Context, error), action string, details func(org int, r R) map[string]interface{}) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id := 0
	if c.Param("id") != "" {
		if id, ok = intParam(c, "id"); !ok {
			return
		}
	}
	if err := c.ShouldBindJSON(v); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	out, err := save(c.Request.Context(), org, id, v)
	if err != nil {
		fail(c, err)
		return
	}
	audit.Log(c, db, audit.Entry{Action: action, Success: true, Details: details(org, out)})
	if id == 0 {
		c.JSON(http.StatusCreated, out)
		return
	}
	c.JSON(http.StatusOK, out)
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
