// Package handlers — operator labor time (module labor, docs/modules/LABOR.md).
// The logic is in internal/labor.
package handlers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/labor"
	"github.com/ralph/industrial-edge-middleware/internal/mesroles"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/pagecursor"
)

// LaborHandler serves /api/labor.
type LaborHandler struct {
	Store *labor.Store
}

func (h *LaborHandler) fail(c *gin.Context, err error) {
	if errors.Is(err, labor.ErrForbidden) {
		c.JSON(http.StatusForbidden, gin.H{"error": "only the operator, a supervisor of the area or an administrator may do this"})
		return
	}
	storeError(c, err, labor.ErrNotFound, labor.IsValidation)
}

func (h *LaborHandler) audit(c *gin.Context, action string, details map[string]interface{}) {
	audit.Log(c, h.Store.DB, audit.Entry{Action: action, Success: true, Details: details})
}

// viewer is the caller as the store knows them: their own operator, their
// supervisor scope, administrator or not.
func (h *LaborHandler) viewer(c *gin.Context, org int) (*labor.Viewer, error) {
	ctx := c.Request.Context()
	uid := userIDOf(c)
	admin := isOrgAdmin(c)
	scope, err := mesroles.ScopeOf(ctx, h.Store.DB, org, uid, mesroles.LaborSupervisor, admin)
	if err != nil {
		return nil, err
	}
	v := &labor.Viewer{UserID: uid, Admin: admin, Supervisor: scope}
	if uid > 0 {
		if op, err := h.Store.OperatorOfUser(ctx, org, uid, false); err == nil {
			v.OperatorID = op.ID
		}
	}
	return v, nil
}

func (h *LaborHandler) caller(c *gin.Context, org int) (*labor.Caller, bool) {
	v, err := h.viewer(c, org)
	if err != nil {
		h.fail(c, err)
		return nil, false
	}
	return &labor.Caller{UserID: v.UserID, Name: username(c), Viewer: v}, true
}

// GetSettings GET /api/labor/settings (the rate only for administrators).
func (h *LaborHandler) GetSettings(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	s, err := h.Store.GetSettings(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	if !isOrgAdmin(c) {
		s.DefaultRate = 0
	}
	c.JSON(http.StatusOK, s)
}

// PutSettings PUT /api/labor/settings.
func (h *LaborHandler) PutSettings(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	s := labor.DefaultSettings()
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.Store.PutSettings(c.Request.Context(), org, &s); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "labor.settings", map[string]interface{}{"org_id": org, "split_rule": s.SplitRule})
	c.JSON(http.StatusOK, s)
}

// Me GET /api/labor/me: the caller's operator, open entries, today's
// credited time, what they may do.
func (h *LaborHandler) Me(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	v, err := h.viewer(c, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	st, err := h.Store.GetSettings(ctx, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	out := gin.H{"admin": v.Admin, "supervisor": v.Supervisor.Any(), "supervisor_scope": v.Supervisor, "allow_kiosk": st.AllowKiosk,
		"split_rule": st.SplitRule, "open": []labor.Entry{}, "today_s": 0}
	if v.OperatorID > 0 {
		op, err := h.Store.GetOperator(ctx, org, v.OperatorID, false)
		if err == nil {
			out["operator"] = op
		}
		zone := orgzone.Load(ctx, h.Store.DB, org).Location(0, time.Local)
		now := time.Now().In(zone)
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
		own := &labor.Viewer{OperatorID: v.OperatorID}
		list, err := h.Store.ListEntries(ctx, org, &labor.EntryFilter{OperatorID: v.OperatorID, From: day}, own)
		if err != nil {
			h.fail(c, err)
			return
		}
		open := []labor.Entry{}
		total := 0.0
		for i := range list {
			e := &list[i]
			if e.Open {
				open = append(open, *e)
			}
			if !e.StartAt.Before(day) {
				total += e.CreditedS
			}
		}
		out["open"], out["today_s"] = open, total
	}
	c.JSON(http.StatusOK, out)
}

// Clock POST /api/labor/clock {action, operator_id|badge, activity,
// order_id, operation_id, work_order_id, asset_id, entry_id, source, note}.
func (h *LaborHandler) Clock(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var in labor.ClockInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	cl, ok := h.caller(c, org)
	if !ok {
		return
	}
	r, err := h.Store.Clock(c.Request.Context(), org, &in, cl)
	if err != nil {
		h.fail(c, err)
		return
	}
	ids := func(list []labor.Entry) []int64 {
		out := []int64{}
		for i := range list {
			out = append(out, list[i].ID)
		}
		return out
	}
	h.audit(c, "labor.clock."+in.Action, map[string]interface{}{"org_id": org, "operator_id": r.Operator.ID, "started": ids(r.Started),
		"stopped": ids(r.Stopped), "source": in.Source, "badge": strings.TrimSpace(in.Badge) != ""})
	c.JSON(http.StatusOK, r)
}

// Scan GET /api/labor/scan?code=: what a scanned code is (a badge, an
// operation, an order, a work order, an activity, a machine). Codes:
// OE:OP:<id>, OE:ORD:<id|code>, OE:WO:<id|number>, OE:ACT:<code>,
// OE:M:<machine id>, OE:B:<badge>; anything else is tried as a badge, an
// order code, a work order number and an activity code.
func (h *LaborHandler) Scan(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	code := strings.TrimSpace(c.Query("code"))
	if code == "" || len(code) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "code: what was scanned"})
		return
	}
	ctx := c.Request.Context()
	db := h.Store.DB
	type hit struct {
		Kind  string `json:"kind"`
		ID    int64  `json:"id"`
		Label string `json:"label"`
		// For an operation: its order; for an order or operation: its machine.
		OrderID *int64 `json:"order_id,omitempty"`
		AssetID *int64 `json:"asset_id,omitempty"`
		Code    string `json:"code,omitempty"`
	}
	find := func(kind, q string, arg interface{}) *hit {
		x := &hit{Kind: kind}
		var order, asset *int64
		if err := db.QueryRowContext(ctx, q, org, arg).Scan(&x.ID, &x.Label, &order, &asset); err != nil {
			return nil
		}
		x.OrderID, x.AssetID = order, asset
		return x
	}
	const qOp = `SELECT op.id, o.code || ' · ' || op.seq || ' ' || op.name, op.order_id, op.asset_id::bigint FROM production_order_operations op
		JOIN production_orders o ON o.id = op.order_id WHERE op.org_id = $1 AND op.id::text = $2`
	const qOrderID = `SELECT id, code || ' ' || item, NULL::bigint, asset_id::bigint FROM production_orders WHERE org_id = $1 AND id::text = $2`
	const qOrderCode = `SELECT id, code || ' ' || item, NULL::bigint, asset_id::bigint FROM production_orders WHERE org_id = $1 AND code = $2`
	const qWO = `SELECT w.id, w.number || ' ' || w.title, NULL::bigint, ca.machine_id::bigint FROM cmms_work_orders w
		LEFT JOIN cmms_assets ca ON ca.id = w.asset_id WHERE w.org_id = $1 AND (w.number = $2 OR w.id::text = $2)`
	const qBadge = `SELECT id, name, NULL::bigint, NULL::bigint FROM labor_operators WHERE org_id = $1 AND badge = $2 AND active`
	const qAct = `SELECT id, name, NULL::bigint, NULL::bigint FROM labor_activities WHERE org_id = $1 AND code = $2 AND active`
	const qMachine = `SELECT id, name, NULL::bigint, id::bigint FROM assets WHERE org_id = $1 AND id::text = $2`
	var x *hit
	up := strings.ToUpper(code)
	switch {
	case strings.HasPrefix(up, "OE:OP:"):
		x = find("operation", qOp, code[6:])
	case strings.HasPrefix(up, "OE:ORD:"):
		if x = find("order", qOrderID, code[7:]); x == nil {
			x = find("order", qOrderCode, code[7:])
		}
	case strings.HasPrefix(up, "OE:WO:"):
		x = find("work_order", qWO, code[6:])
	case strings.HasPrefix(up, "OE:ACT:"):
		x = find("activity", qAct, strings.ToLower(code[7:]))
	case strings.HasPrefix(up, "OE:M:"):
		x = find("machine", qMachine, code[5:])
	case strings.HasPrefix(up, "OE:B:"):
		x = find("operator", qBadge, code[5:])
	default:
		for _, try := range []func() *hit{
			func() *hit { return find("operator", qBadge, code) },
			func() *hit { return find("order", qOrderCode, code) },
			func() *hit { return find("work_order", qWO, code) },
			func() *hit { return find("activity", qAct, strings.ToLower(code)) },
		} {
			if x = try(); x != nil {
				break
			}
		}
	}
	if x == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "nothing of this organization has that code", "code": code})
		return
	}
	if x.Kind == "operator" {
		// A badge names a person: the panel learns who, nothing more.
		x.Code = ""
	}
	c.JSON(http.StatusOK, x)
}

// Current GET /api/labor/current?asset_id=: who is clocked on a machine.
func (h *LaborHandler) Current(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	asset, err := strconv.Atoi(c.Query("asset_id"))
	if err != nil || asset <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "asset_id: the machine"})
		return
	}
	v, err := h.viewer(c, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	crew, err := h.Store.CrewOn(c.Request.Context(), org, asset, v.OperatorID)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, crew)
}

func (h *LaborHandler) entryFilter(c *gin.Context) (*labor.EntryFilter, bool) {
	from, to, ok := qPeriod(c, 7)
	if !ok {
		return nil, false
	}
	f := &labor.EntryFilter{From: from, To: to, OpenOnly: c.Query("open") == "1", Voided: c.Query("voided") == "1"}
	f.OperatorID, _ = strconv.Atoi(c.Query("operator_id"))
	f.OrderID, _ = strconv.ParseInt(c.Query("order_id"), 10, 64)
	f.OperationID, _ = strconv.ParseInt(c.Query("operation_id"), 10, 64)
	f.WorkOrderID, _ = strconv.ParseInt(c.Query("work_order_id"), 10, 64)
	f.AssetID, _ = strconv.Atoi(c.Query("asset_id"))
	f.Limit, _ = strconv.Atoi(c.Query("limit"))
	f.Cursor = c.Query("cursor")
	if f.OrderID > 0 && c.Query("from") == "" {
		// An order's time: all of it.
		f.From = time.Time{}
	}
	return f, true
}

// ListEntries GET /api/labor/entries?from=&to=&operator_id=&order_id=&…&mine=1:
// what the caller sees (their own, their areas', everything).
func (h *LaborHandler) ListEntries(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	f, ok := h.entryFilter(c)
	if !ok {
		return
	}
	v, err := h.viewer(c, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	if c.Query("mine") == "1" {
		f.OperatorID = v.OperatorID
		if f.OperatorID == 0 {
			c.JSON(http.StatusOK, []labor.Entry{})
			return
		}
	}
	list, err := h.Store.ListEntries(c.Request.Context(), org, f, v)
	if err != nil {
		h.fail(c, err)
		return
	}
	if n := len(list); n > 0 && n == pageLimit(f.Limit, 2000, 20000) {
		setNextCursor(c, pagecursor.Encode(list[n-1].StartAt, list[n-1].ID))
	}
	c.JSON(http.StatusOK, list)
}

// ExportCSV GET /api/labor/entries.csv?…&delimiter=;: the entries the
// caller sees, costs for administrators.
func (h *LaborHandler) ExportCSV(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	f, ok := h.entryFilter(c)
	if !ok {
		return
	}
	v, err := h.viewer(c, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	if f.Limit <= 0 {
		f.Limit = 20000
	}
	ctx := c.Request.Context()
	list, err := h.Store.ListEntries(ctx, org, f, v)
	if err != nil {
		h.fail(c, err)
		return
	}
	comma := ';'
	if c.Query("delimiter") == "," {
		comma = ','
	}
	var b bytes.Buffer
	b.WriteString("\ufeff")
	zone := orgzone.Load(ctx, h.Store.DB, org).Location(0, time.Local)
	if err := labor.WriteCSV(&b, list, v.Admin, zone, comma); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "labor.export", map[string]interface{}{"org_id": org, "entries": len(list)})
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", "ore-operatore-"+time.Now().Format("2006-01-02")+".csv"))
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "text/csv; charset=utf-8", b.Bytes())
}

// GetEntry GET /api/labor/entries/:id: an entry with its corrections.
func (h *LaborHandler) GetEntry(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	v, err := h.viewer(c, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	e, err := h.Store.GetEntry(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	if !v.Sees(e.OperatorID, e.AreaID) {
		// Someone else's time is not found, as another organization's.
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	changes, err := h.Store.Changes(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"entry": e, "changes": changes, "can_correct": v.CanCorrect(e.AreaID)})
}

// CorrectEntry PUT /api/labor/entries/:id {…, reason}: a supervisor of the
// area or an administrator; the reason and the before and after are kept.
func (h *LaborHandler) CorrectEntry(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := id64(c, "id")
	if !ok {
		return
	}
	var in labor.CorrectInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	cl, ok := h.caller(c, org)
	if !ok {
		return
	}
	e, err := h.Store.Correct(c.Request.Context(), org, id, &in, cl)
	if err != nil {
		h.fail(c, err)
		return
	}
	action := "labor.entry.correct"
	if in.Void {
		action = "labor.entry.void"
	}
	h.audit(c, action, map[string]interface{}{"org_id": org, "entry_id": id, "reason": strings.TrimSpace(in.Reason)})
	c.JSON(http.StatusOK, e)
}

// AddEntry POST /api/labor/entries {operator_id, activity, start_at, end_at,
// …, reason}: a forgotten clocking, by a supervisor or an administrator.
func (h *LaborHandler) AddEntry(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var in labor.CorrectInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	cl, ok := h.caller(c, org)
	if !ok {
		return
	}
	e, err := h.Store.AddEntry(c.Request.Context(), org, &in, cl)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "labor.entry.add", map[string]interface{}{"org_id": org, "entry_id": e.ID, "operator_id": e.OperatorID, "reason": strings.TrimSpace(in.Reason)})
	c.JSON(http.StatusCreated, e)
}

// Summary GET /api/labor/summary?group_by=operator|activity|order|machine|area|day&from=&to=.
func (h *LaborHandler) Summary(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	from, to, ok := qPeriod(c, 7)
	if !ok {
		return
	}
	v, err := h.viewer(c, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	group := c.DefaultQuery("group_by", "operator")
	rows, err := h.Store.Summary(c.Request.Context(), org, group, from, to, v)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"group_by": group, "from": from, "to": to, "rows": rows})
}

// Efficiency GET /api/labor/efficiency?order_id= (one order) or
// ?from=&to= (the orders with labor in the period): standard against
// actual labor; costs for administrators. An operator without a supervisor
// role sees only the efficiency, which names no one.
func (h *LaborHandler) Efficiency(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	admin := isOrgAdmin(c)
	if id, err := strconv.ParseInt(c.Query("order_id"), 10, 64); err == nil && id > 0 {
		e, err := h.Store.Efficiency(ctx, org, id, admin)
		if err != nil {
			h.fail(c, err)
			return
		}
		c.JSON(http.StatusOK, e)
		return
	}
	from, to, ok := qPeriod(c, 30)
	if !ok {
		return
	}
	list, err := h.Store.EfficiencyOver(ctx, org, from, to, admin)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// ── catalogs ─────────────────────────────────────────────────────────────

// ListActivities GET /api/labor/activities?all=1.
func (h *LaborHandler) ListActivities(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.ListActivities(c.Request.Context(), org, c.Query("all") == "1")
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// saveItem binds a catalog item (an activity, a role) and saves it: new
// on POST, changed on PUT /:id.
func (h *LaborHandler) saveItem(c *gin.Context, into interface{}, save func(ctx context.Context, org, id int) (interface{}, error),
	action string) {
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
	if err := c.ShouldBindJSON(into); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	out, err := save(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, action, map[string]interface{}{"org_id": org, "id": id, "item": out})
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, out)
}

// SaveActivity POST /api/labor/activities, PUT /api/labor/activities/:id.
func (h *LaborHandler) SaveActivity(c *gin.Context) {
	var a labor.Activity
	h.saveItem(c, &a, func(ctx context.Context, org, id int) (interface{}, error) {
		return h.Store.SaveActivity(ctx, org, id, &a)
	},
		"labor.activity.save")
}

// DeleteActivity DELETE /api/labor/activities/:id.
func (h *LaborHandler) DeleteActivity(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	deactivated, err := h.Store.DeleteActivity(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "labor.activity.delete", map[string]interface{}{"org_id": org, "activity_id": id, "deactivated": deactivated})
	c.JSON(http.StatusOK, gin.H{"deactivated": deactivated})
}

// ListRoles GET /api/labor/roles: rates for administrators only.
func (h *LaborHandler) ListRoles(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.ListRoles(c.Request.Context(), org, isOrgAdmin(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveRole POST /api/labor/roles, PUT /api/labor/roles/:id.
func (h *LaborHandler) SaveRole(c *gin.Context) {
	var r labor.Role
	h.saveItem(c, &r, func(ctx context.Context, org, id int) (interface{}, error) { return h.Store.SaveRole(ctx, org, id, &r) },
		"labor.role.save")
}

// DeleteRole DELETE /api/labor/roles/:id.
func (h *LaborHandler) DeleteRole(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteRole(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "labor.role.delete", map[string]interface{}{"org_id": org, "role_id": id})
	c.Status(http.StatusNoContent)
}

// ListOperators GET /api/labor/operators: administrators and supervisors
// (who correct their time); an operator gets themselves only. Rates for
// administrators only.
func (h *LaborHandler) ListOperators(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	v, err := h.viewer(c, org)
	if err != nil {
		h.fail(c, err)
		return
	}
	list, err := h.Store.ListOperators(ctx, org, v.Admin)
	if err != nil {
		h.fail(c, err)
		return
	}
	out := []labor.Operator{}
	for i := range list {
		o := list[i]
		switch {
		case v.SeesAll():
		case v.Supervisor.Covers(o.AreaID), o.ID == v.OperatorID:
			o.Badge = nil
		default:
			continue
		}
		out = append(out, o)
	}
	c.JSON(http.StatusOK, out)
}

// SaveOperator POST /api/labor/operators, PUT /api/labor/operators/:id.
func (h *LaborHandler) SaveOperator(c *gin.Context) {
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
	var o labor.Operator
	if err := c.ShouldBindJSON(&o); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if id == 0 {
		o.Active = true
	}
	out, err := h.Store.SaveOperator(c.Request.Context(), org, id, &o)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "labor.operator.save", map[string]interface{}{"org_id": org, "operator_id": out.ID})
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, out)
}

// DeleteOperator DELETE /api/labor/operators/:id (one with entries is
// deactivated).
func (h *LaborHandler) DeleteOperator(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	deactivated, err := h.Store.DeleteOperator(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "labor.operator.delete", map[string]interface{}{"org_id": org, "operator_id": id, "deactivated": deactivated})
	c.JSON(http.StatusOK, gin.H{"deactivated": deactivated})
}

// ListSupervisors GET /api/labor/supervisors.
func (h *LaborHandler) ListSupervisors(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := mesroles.List(c.Request.Context(), h.Store.DB, org, mesroles.LaborSupervisor)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// AddSupervisor POST /api/labor/supervisors {user_id, area_id?} (no area:
// the whole organization).
func (h *LaborHandler) AddSupervisor(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var in struct {
		UserID int  `json:"user_id"`
		AreaID *int `json:"area_id"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	id, err := mesroles.Add(c.Request.Context(), h.Store.DB, org, in.UserID, mesroles.LaborSupervisor, in.AreaID)
	if errors.Is(err, mesroles.ErrInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "labor.supervisor.add", map[string]interface{}{"org_id": org, "user_id": in.UserID, "area_id": in.AreaID})
	c.JSON(http.StatusCreated, gin.H{"id": id})
}

// DeleteSupervisor DELETE /api/labor/supervisors/:id.
func (h *LaborHandler) DeleteSupervisor(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	found, err := mesroles.Remove(c.Request.Context(), h.Store.DB, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	if !found {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	h.audit(c, "labor.supervisor.remove", map[string]interface{}{"org_id": org, "id": id})
	c.Status(http.StatusNoContent)
}
