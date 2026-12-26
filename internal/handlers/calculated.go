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
	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// Calculated tags (internal/calc, docs/modules/CALCULATED_TAGS.md): a tag whose value
// is an expression over other tags of the same organization. The tag is an
// ordinary row of tags, on its area's gateway of driver type CALCULATED
// (made the first time), so its topic, history, trend, synoptics, forwards,
// i3X and alarm rules are those of any tag. engine-historian evaluates it.

// CurrentValues reads a tag's live value (realtime:{id} in Redis), for the
// test of an expression. ok false: no value.
type CurrentValues func(tagID int) (calc.Sample, bool)

// CalcHandler serves the calculated tags and the rules.
type CalcHandler struct {
	db      *sql.DB
	mqtt    MQTTClient
	current CurrentValues
}

// NewCalcHandler builds the handler. current may be nil (no Redis): a test
// then sees no live value.
func NewCalcHandler(db *sql.DB, mqtt MQTTClient, current CurrentValues) *CalcHandler {
	return &CalcHandler{db: db, mqtt: mqtt, current: current}
}

// RedisCurrentValues reads realtime:{id} through get.
func RedisCurrentValues(get func(key string) (string, error)) CurrentValues {
	return func(tagID int) (calc.Sample, bool) {
		raw, err := get(fmt.Sprintf("realtime:%d", tagID))
		if err != nil || raw == "" {
			return calc.Sample{}, false
		}
		var v struct {
			V  interface{} `json:"v"`
			Ts int64       `json:"ts"`
			Q  int         `json:"q"`
		}
		if json.Unmarshal([]byte(raw), &v) != nil {
			return calc.Sample{}, false
		}
		f, ok := calcFloat(v.V)
		q := v.Q
		if !ok {
			q = calc.Bad
		}
		return calc.Sample{Ts: v.Ts, V: f, Q: q}, true
	}
}

func calcFloat(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	}
	return 0, false
}

// calcOrg is the organization the request acts on; it answers false (and
// the response) when there is none.
func calcOrg(c *gin.Context) (int, bool) {
	org, ok := middleware.GetOrganizationID(c)
	if !ok || org <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "choose an organization (X-Organization-ID)"})
		return 0, false
	}
	return org, true
}

// reload asks the engine to read the definitions again. The namespace
// sync (the tag's topic and _meta) follows every change to
// /api/calculated-tags already (core-api's unsResyncOnChange).
func (h *CalcHandler) reload() {
	if h.mqtt != nil {
		_ = h.mqtt.Publish(calc.ReloadTopic, "reload")
	}
}

// CalcInput is a tag a definition reads.
type CalcInput struct {
	ID    int    `json:"id"`
	Alias string `json:"alias"`
	Calc  bool   `json:"calculated"`
}

// CalcTag is a calculated tag as the API shows it.
type CalcTag struct {
	TagID       int            `json:"tag_id"`
	Alias       string         `json:"alias"`
	Unit        string         `json:"unit"`
	Decimals    int            `json:"decimals"`
	Historize   bool           `json:"historize"`
	Deadband    float64        `json:"deadband"`
	GatewayID   int            `json:"gateway_id"`
	AreaID      int            `json:"area_id"`
	AreaName    string         `json:"area_name"`
	SiteName    string         `json:"site_name"`
	AssetID     *int           `json:"asset_id"`
	Expression  string         `json:"expression"`
	Inputs      []CalcInput    `json:"inputs"`
	Trigger     string         `json:"trigger"`
	PeriodMs    int64          `json:"period_ms"`
	Enabled     bool           `json:"enabled"`
	Description string         `json:"description"`
	UpdatedAt   time.Time      `json:"updated_at"`
	Status      CalcStatusView `json:"status"`
}

// CalcStatusView is what the evaluator last did.
type CalcStatusView struct {
	Value       *float64   `json:"last_value"`
	Quality     *int       `json:"last_quality"`
	EvalAt      *time.Time `json:"last_eval_at"`
	Error       string     `json:"last_error"`
	Evaluations int64      `json:"evaluations"`
}

const calcSelect = `
	SELECT c.tag_id, t.alias, COALESCE(t.eu_unit, ''), COALESCE(t.eu_decimals, 2), COALESCE(t.historize, false),
	       COALESCE(t.historize_deadband, 0), g.id, a.id, a.name, s.name,
	       (SELECT at.asset_id FROM asset_tags at WHERE at.tag_id = c.tag_id ORDER BY at.asset_id LIMIT 1),
	       c.expression, c.inputs, c.trigger, c.period_ms, c.enabled, c.description, c.updated_at,
	       st.last_value, st.last_quality, st.last_eval_at, COALESCE(st.last_error, ''), COALESCE(st.evaluations, 0)
	FROM calculated_tags c
	JOIN tags t ON t.id = c.tag_id
	JOIN gateways g ON g.id = t.gateway_id
	JOIN areas a ON a.id = g.area_id
	JOIN sites s ON s.id = a.site_id
	LEFT JOIN calc_status st ON st.tag_id = c.tag_id
	WHERE c.org_id = $1 AND s.org_id = $1`

func (h *CalcHandler) queryCalcs(ctx context.Context, org int, extra string, args ...interface{}) ([]CalcTag, error) {
	rows, err := h.db.QueryContext(ctx, calcSelect+extra+` ORDER BY t.alias, c.tag_id`, append([]interface{}{org}, args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []CalcTag{}
	var all []int64
	for rows.Next() {
		var x CalcTag
		var asset sql.NullInt64
		var inputs pq.Int64Array
		var lv sql.NullFloat64
		var lq sql.NullInt64
		var at sql.NullTime
		if err = rows.Scan(&x.TagID, &x.Alias, &x.Unit, &x.Decimals, &x.Historize, &x.Deadband, &x.GatewayID, &x.AreaID,
			&x.AreaName, &x.SiteName, &asset, &x.Expression, &inputs, &x.Trigger, &x.PeriodMs, &x.Enabled,
			&x.Description, &x.UpdatedAt, &lv, &lq, &at, &x.Status.Error, &x.Status.Evaluations); err != nil {
			return nil, err
		}
		if asset.Valid {
			a := int(asset.Int64)
			x.AssetID = &a
		}
		if lv.Valid {
			x.Status.Value = &lv.Float64
		}
		if lq.Valid {
			q := int(lq.Int64)
			x.Status.Quality = &q
		}
		if at.Valid {
			x.Status.EvalAt = &at.Time
		}
		for _, id := range inputs {
			x.Inputs = append(x.Inputs, CalcInput{ID: int(id)})
			all = append(all, id)
		}
		out = append(out, x)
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
		if out[i].Inputs == nil {
			out[i].Inputs = []CalcInput{}
		}
	}
	return out, nil
}

type tagName struct {
	alias string
	calc  bool
}

// tagNames reads the aliases of the organization's tags among ids.
func (h *CalcHandler) tagNames(ctx context.Context, org int, ids []int64) (map[int]tagName, error) {
	out := map[int]tagName{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := h.db.QueryContext(ctx, `
		SELECT t.id, t.alias, g.driver_type = $3 FROM tags t JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE t.id = ANY($1) AND s.org_id = $2`, pq.Array(ids), org, calc.DriverType)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		var n tagName
		if err := rows.Scan(&id, &n.alias, &n.calc); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// ListCalculated handles GET /api/calculated-tags.
func (h *CalcHandler) ListCalculated(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	list, err := h.queryCalcs(c.Request.Context(), org, "")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list the calculated tags"})
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetCalculated handles GET /api/calculated-tags/:id.
func (h *CalcHandler) GetCalculated(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	list, err := h.queryCalcs(c.Request.Context(), org, " AND c.tag_id = $2", id)
	respondOne(c, http.StatusOK, list, err, "calculated tag")
}

// orgAndID reads the organization and the :id of the request, answering the
// request when either is missing.
func orgAndID(c *gin.Context) (org, id int, ok bool) {
	if org, ok = calcOrg(c); !ok {
		return 0, 0, false
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return 0, 0, false
	}
	return org, id, true
}

// respondOne answers the one item of a query by id.
func respondOne[T any](c *gin.Context, status int, list []T, err error, what string) {
	switch {
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the " + what})
	case len(list) == 0:
		c.JSON(http.StatusNotFound, gin.H{"error": what + " not found"})
	default:
		c.JSON(status, list[0])
	}
}

// apiError is an answer other than a definition error (calcError).
type apiError struct {
	status int
	msg    string
	code   string
}

func (e *apiError) Error() string { return e.msg }

func failure(status int, msg string) error { return &apiError{status: status, msg: msg} }

// respondError answers an error of a change: its own status, or a 400 with
// the code of a definition error.
func respondError(c *gin.Context, err error) {
	var ae *apiError
	if errors.As(err, &ae) {
		body := gin.H{"error": ae.msg}
		if ae.code != "" {
			body["code"] = ae.code
		}
		c.JSON(ae.status, body)
		return
	}
	calcError(c, err)
}

// CalcRequest creates or changes a calculated tag; settle fills what it
// leaves out.
type CalcRequest struct {
	Alias       string   `json:"alias"`
	AreaID      int      `json:"area_id"`
	AssetID     *int     `json:"asset_id"`
	Unit        *string  `json:"unit"`
	Decimals    *int     `json:"decimals"`
	Historize   *bool    `json:"historize"`
	Deadband    *float64 `json:"deadband"`
	Expression  string   `json:"expression"`
	Trigger     string   `json:"trigger"`
	PeriodMs    int64    `json:"period_ms"`
	Enabled     *bool    `json:"enabled"`
	Description *string  `json:"description"`
}

// calcError answers an expression or definition error: 400 with a code the
// UI and the CLI can tell apart.
func calcError(c *gin.Context, err error) {
	var ce *calc.CycleError
	switch {
	case errors.As(err, &ce):
		c.JSON(http.StatusBadRequest, gin.H{"error": ce.Error(), "code": "dependency_cycle", "cycle": ce.Path})
	case errors.Is(err, calc.ErrSyntax):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_expression"})
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_definition"})
	}
}

// compileFor compiles an expression for the organization (fresh: names are
// resolved as the tags are named now).
func (h *CalcHandler) compileFor(ctx context.Context, org int, expression string) (*calc.Program, error) {
	set, err := calc.OrgTags(ctx, h.db, org)
	if err != nil {
		return nil, err
	}
	return calc.Compile(expression, set, nil)
}

func (r *CalcRequest) normalize() error {
	r.Alias = strings.TrimSpace(r.Alias)
	if r.Alias == "" || len(r.Alias) > 100 {
		return fmt.Errorf("alias is required (at most 100 characters)")
	}
	if r.Trigger == "" {
		r.Trigger = calc.OnChange
	}
	if err := calc.ValidateTrigger(r.Trigger, r.PeriodMs); err != nil {
		return err
	}
	if r.Decimals != nil && (*r.Decimals < 0 || *r.Decimals > 10) {
		return fmt.Errorf("decimals is between 0 and 10")
	}
	if r.Deadband != nil && *r.Deadband < 0 {
		return fmt.Errorf("deadband cannot be negative")
	}
	if r.Unit != nil && len(*r.Unit) > 32 || r.Description != nil && len(*r.Description) > 1000 {
		return fmt.Errorf("unit (32) or description (1000) too long")
	}
	return nil
}

// settle fills what the request leaves out: from the tag being changed, or
// the defaults of a new one.
func (r *CalcRequest) settle(old *CalcTag) {
	if old == nil {
		old = &CalcTag{Decimals: 2, Historize: true, Enabled: true}
	}
	fill(&r.Unit, old.Unit)
	fill(&r.Decimals, old.Decimals)
	fill(&r.Historize, old.Historize)
	fill(&r.Deadband, old.Deadband)
	fill(&r.Enabled, old.Enabled)
	fill(&r.Description, old.Description)
}

func fill[T any](p **T, v T) {
	if *p == nil {
		*p = &v
	}
}

func int64s(a []int) []int64 {
	out := make([]int64, len(a))
	for i, x := range a {
		out[i] = int64(x)
	}
	return out
}

func userOf(c *gin.Context) interface{} {
	if user, _ := middleware.GetUserID(c); user > 0 {
		return user
	}
	return nil
}

// CreateCalculated handles POST /api/calculated-tags.
func (h *CalcHandler) CreateCalculated(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	var req CalcRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	tagID, prog, err := h.create(ctx, org, &req, userOf(c))
	if err != nil {
		respondError(c, err)
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: "calc.create", Success: true, Details: map[string]interface{}{
		"tag_id": tagID, "alias": req.Alias, "expression": prog.Source, "org_id": org}})
	h.reload()
	list, err := h.queryCalcs(ctx, org, " AND c.tag_id = $2", tagID)
	respondOne(c, http.StatusCreated, list, err, "calculated tag")
}

// create checks a new calculated tag and stores it: its tag on the area's
// gateway of calculated tags (made the first time), its definition, its
// machine.
func (h *CalcHandler) create(ctx context.Context, org int, req *CalcRequest, by interface{}) (int, *calc.Program, error) {
	if err := req.normalize(); err != nil {
		return 0, nil, err
	}
	var areaOrg int
	if err := h.db.QueryRowContext(ctx, `SELECT s.org_id FROM areas a JOIN sites s ON s.id = a.site_id WHERE a.id = $1`,
		req.AreaID).Scan(&areaOrg); err != nil || areaOrg != org {
		return 0, nil, fmt.Errorf("area_id is not an area of this organization")
	}
	if req.AssetID != nil && !h.assetOfOrg(ctx, *req.AssetID, org) {
		return 0, nil, fmt.Errorf("asset_id is not a machine of this organization")
	}
	prog, err := h.compileFor(ctx, org, req.Expression)
	if err != nil {
		return 0, nil, err
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, nil, failure(http.StatusInternalServerError, "failed to start")
	}
	defer func() { _ = tx.Rollback() }()
	gw, err := calcGateway(ctx, tx, req.AreaID)
	if err != nil {
		return 0, nil, failure(http.StatusInternalServerError, "failed to prepare the area's calculated gateway")
	}
	if err = aliasFree(ctx, tx, gw, req.Alias, 0); err != nil {
		return 0, nil, err
	}
	req.settle(nil)
	var tagID int
	if err = tx.QueryRowContext(ctx, `
		INSERT INTO tags (gateway_id, code, alias, data_type, historize, historize_deadband, eu_unit, eu_decimals)
		VALUES ($1, 'calc', $2, 'REAL', $3, $4, $5, $6) RETURNING id`,
		gw, req.Alias, *req.Historize, *req.Deadband, *req.Unit, *req.Decimals).Scan(&tagID); err != nil {
		return 0, nil, failure(http.StatusInternalServerError, "failed to create the tag")
	}
	bindings, _ := json.Marshal(prog.Bindings)
	if _, err = tx.ExecContext(ctx, `
		INSERT INTO calculated_tags (tag_id, org_id, expression, inputs, bindings, trigger, period_ms, enabled, description, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		tagID, org, prog.Source, pq.Array(int64s(prog.Inputs)), bindings, req.Trigger, req.PeriodMs, *req.Enabled,
		*req.Description, by); err != nil {
		return 0, nil, failure(http.StatusInternalServerError, "failed to store the definition")
	}
	if err = bindMachine(ctx, tx, tagID, req.AssetID); err != nil {
		return 0, nil, err
	}
	if err = tx.Commit(); err != nil {
		return 0, nil, failure(http.StatusInternalServerError, "failed to save")
	}
	return tagID, prog, nil
}

// CreateFor makes a calculated tag for a vertical pack (a district's net
// inflow, a pump's kWh/m³): the same checks and storage as the API, then
// the engine reloads.
func (h *CalcHandler) CreateFor(ctx context.Context, org int, req *CalcRequest, by interface{}) (int, error) {
	id, _, err := h.create(ctx, org, req, by)
	if err == nil {
		h.reload()
	}
	return id, err
}

// calcGateway is the area's gateway of calculated tags, made the first time;
// an advisory lock keeps two creations at once from making two.
func calcGateway(ctx context.Context, tx *sql.Tx, areaID int) (int, error) {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('calc-gateway'), $1)`, areaID); err != nil {
		return 0, err
	}
	var gw int
	err := tx.QueryRowContext(ctx, `SELECT id FROM gateways WHERE area_id = $1 AND driver_type = $2 ORDER BY id LIMIT 1`,
		areaID, calc.DriverType).Scan(&gw)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `
			INSERT INTO gateways (area_id, name, driver_type, connection_config, scan_rate_ms, enabled)
			VALUES ($1, 'calculated', $2, '{}', 1000, true) RETURNING id`, areaID, calc.DriverType).Scan(&gw)
	}
	return gw, err
}

// aliasFree refuses an alias another tag of the gateway has (but self).
func aliasFree(ctx context.Context, q calc.Querier, gw int, alias string, self int) error {
	rows, err := q.QueryContext(ctx, `SELECT 1 FROM tags WHERE gateway_id = $1 AND lower(alias) = lower($2) AND id <> $3`,
		gw, alias, self)
	if err != nil {
		return failure(http.StatusInternalServerError, "failed to check the alias")
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		return failure(http.StatusConflict, fmt.Sprintf("the area already has a calculated tag named %q", alias))
	}
	return nil
}

// bindMachine puts the tag in its machine (its topic goes under it): asset
// nil leaves it as it is, 0 takes it out of any.
func bindMachine(ctx context.Context, tx *sql.Tx, tagID int, asset *int) error {
	if asset == nil {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM asset_tags WHERE tag_id = $1`, tagID); err != nil {
		return failure(http.StatusInternalServerError, "failed to bind the tag to its machine")
	}
	if *asset > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO asset_tags (asset_id, tag_id) VALUES ($1, $2)`, *asset, tagID); err != nil {
			return failure(http.StatusInternalServerError, "failed to bind the tag to its machine")
		}
	}
	return nil
}

func (h *CalcHandler) assetOfOrg(ctx context.Context, asset, org int) bool {
	var o int
	return h.db.QueryRowContext(ctx, `SELECT org_id FROM assets WHERE id = $1`, asset).Scan(&o) == nil && o == org
}

// UpdateCalculated handles PUT /api/calculated-tags/:id: the fields given
// change. The area does not (create another one there).
func (h *CalcHandler) UpdateCalculated(c *gin.Context) {
	org, id, ok := orgAndID(c)
	if !ok {
		return
	}
	var req CalcRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	cur, err := h.queryCalcs(ctx, org, " AND c.tag_id = $2", id)
	if err != nil || len(cur) == 0 {
		respondOne(c, http.StatusOK, cur, err, "calculated tag")
		return
	}
	prog, err := h.update(ctx, org, &cur[0], &req)
	if err != nil {
		respondError(c, err)
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: "calc.update", Success: true, Details: map[string]interface{}{
		"tag_id": id, "alias": req.Alias, "expression": prog.Source, "org_id": org}})
	h.reload()
	list, err := h.queryCalcs(ctx, org, " AND c.tag_id = $2", id)
	respondOne(c, http.StatusOK, list, err, "calculated tag")
}

// update checks the change of a calculated tag (its expression may not make
// a cycle) and stores it.
func (h *CalcHandler) update(ctx context.Context, org int, old *CalcTag, req *CalcRequest) (*calc.Program, error) {
	if req.Alias == "" {
		req.Alias = old.Alias
	}
	if req.Expression == "" {
		req.Expression = old.Expression
	}
	if req.Trigger == "" {
		req.Trigger, req.PeriodMs = old.Trigger, old.PeriodMs
	}
	if err := req.normalize(); err != nil {
		return nil, err
	}
	prog, err := h.compileFor(ctx, org, req.Expression)
	if err != nil {
		return nil, err
	}
	if req.AssetID != nil && *req.AssetID > 0 && !h.assetOfOrg(ctx, *req.AssetID, org) {
		return nil, fmt.Errorf("asset_id is not a machine of this organization")
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, failure(http.StatusInternalServerError, "failed to start")
	}
	defer func() { _ = tx.Rollback() }()
	// The cycle check inside the transaction, under a per-organization
	// lock: two updates at once must not build a cycle between them.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('calc-deps'), $1)`, org); err != nil {
		return nil, failure(http.StatusInternalServerError, "failed to lock")
	}
	deps, err := calc.OrgDependencies(ctx, tx, org)
	if err != nil {
		return nil, failure(http.StatusInternalServerError, "failed to read the dependencies")
	}
	if err = calc.CheckDefinition(deps, old.TagID, prog.Inputs); err != nil {
		return nil, err
	}
	if err = aliasFree(ctx, tx, old.GatewayID, req.Alias, old.TagID); err != nil {
		return nil, err
	}
	req.settle(old)
	if _, err = tx.ExecContext(ctx, `
		UPDATE tags SET alias = $2, historize = $3, historize_deadband = $4, eu_unit = $5, eu_decimals = $6 WHERE id = $1`,
		old.TagID, req.Alias, *req.Historize, *req.Deadband, *req.Unit, *req.Decimals); err != nil {
		return nil, failure(http.StatusInternalServerError, "failed to update the tag")
	}
	bindings, _ := json.Marshal(prog.Bindings)
	if _, err = tx.ExecContext(ctx, `
		UPDATE calculated_tags SET expression = $3, inputs = $4, bindings = $5, trigger = $6, period_ms = $7,
			enabled = $8, description = $9, updated_at = now()
		WHERE tag_id = $1 AND org_id = $2`,
		old.TagID, org, prog.Source, pq.Array(int64s(prog.Inputs)), bindings, req.Trigger, req.PeriodMs, *req.Enabled,
		*req.Description); err != nil {
		return nil, failure(http.StatusInternalServerError, "failed to update the definition")
	}
	if err = bindMachine(ctx, tx, old.TagID, req.AssetID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, failure(http.StatusInternalServerError, "failed to save")
	}
	return prog, nil
}

// readersOf names the calculated tags and rules of the organization that
// read tag.
func (h *CalcHandler) readersOf(ctx context.Context, org, tag int) ([]string, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT 'calculated tag ' || t.alias FROM calculated_tags c JOIN tags t ON t.id = c.tag_id
		WHERE c.org_id = $1 AND $2 = ANY(c.inputs) AND c.tag_id <> $2
		UNION ALL
		SELECT 'rule ' || r.name FROM automation_rules r WHERE r.org_id = $1 AND $2 = ANY(r.inputs)`, org, tag)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeleteCalculated handles DELETE /api/calculated-tags/:id: the tag and its
// history go. Refused while a calculated tag or a rule reads it.
func (h *CalcHandler) DeleteCalculated(c *gin.Context) {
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
	var gw int
	if err = h.db.QueryRowContext(ctx, `SELECT t.gateway_id FROM calculated_tags c JOIN tags t ON t.id = c.tag_id
		WHERE c.tag_id = $1 AND c.org_id = $2`, id, org).Scan(&gw); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "calculated tag not found"})
		return
	}
	readers, err := h.readersOf(ctx, org, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the dependencies"})
		return
	}
	if len(readers) > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "read by " + strings.Join(readers, ", ") + ": change those first",
			"code": "in_use", "readers": readers})
		return
	}
	if _, err := h.db.ExecContext(ctx, `DELETE FROM tags WHERE id = $1 AND gateway_id = $2`, id, gw); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete"})
		return
	}
	// The area's calculated gateway goes with its last tag.
	_, _ = h.db.ExecContext(ctx, `DELETE FROM gateways g WHERE g.id = $1 AND g.driver_type = $2
		AND NOT EXISTS (SELECT 1 FROM tags t WHERE t.gateway_id = g.id)`, gw, calc.DriverType)
	audit.Log(c, h.db, audit.Entry{Action: "calc.delete", Success: true, Details: map[string]interface{}{"tag_id": id, "org_id": org}})
	h.reload()
	c.Status(http.StatusNoContent)
}

// ---- test ----------------------------------------------------------------------

// liveSource reads the live values (Redis) and the history (tag_history),
// for a test from the API.
type liveSource struct {
	ctx     context.Context
	db      *sql.DB
	current CurrentValues
	err     error
}

func (s *liveSource) Current(id int) (calc.Sample, bool) {
	if s.current == nil {
		return calc.Sample{}, false
	}
	return s.current(id)
}

// Window is not asked for: Measure answers.
func (s *liveSource) Window(int, int64, int64) []calc.Sample { return nil }

// Measure reads the whole window from the history, and the live value on top
// when it is newer (a deadband kept it out).
func (s *liveSource) Measure(id int, from, to int64, top float64) calc.Figures {
	r := calc.NewSeries(to-from, top)
	err := calc.Samples(s.ctx, s.db, id, from, to, func(x calc.Sample) {
		x.Ts = max(x.Ts, from) // of the one held there, only that matters
		r.Add(x)
	})
	if err != nil && s.err == nil {
		s.err = err
	}
	if cur, ok := s.Current(id); ok && cur.Ts <= to && cur.Ts > r.Latest() {
		r.Add(cur)
	}
	return r.Measure(from, to, top)
}

// TestResult is the answer of a test.
type TestResult struct {
	Value   *float64          `json:"value"`
	IsBool  bool              `json:"is_bool"`
	Quality int               `json:"quality"`
	Error   string            `json:"error,omitempty"`
	At      int64             `json:"at"`
	Inputs  []TestInput       `json:"inputs"`
	Windows map[string]string `json:"windows,omitempty"`
}

// TestInput is a tag the expression read, as it stood.
type TestInput struct {
	ID      int      `json:"id"`
	Alias   string   `json:"alias"`
	Value   *float64 `json:"value"`
	Quality *int     `json:"quality"`
	Ts      int64    `json:"ts,omitempty"`
}

func (h *CalcHandler) evaluate(ctx context.Context, org int, prog *calc.Program) TestResult {
	now := time.Now().UnixMilli()
	src := &liveSource{ctx: ctx, db: h.db, current: h.current}
	r := prog.Eval(src, now)
	out := TestResult{IsBool: r.IsBool, Quality: r.Q, At: now, Inputs: []TestInput{}}
	if r.Err != nil {
		out.Error = r.Err.Error()
	}
	if r.Err == nil || r.Q != calc.Bad {
		v := r.V
		out.Value = &v
	}
	if src.err != nil {
		out.Value, out.Quality, out.Error = nil, calc.Bad, src.err.Error()
	}
	names, _ := h.tagNames(ctx, org, int64s(prog.Inputs))
	for _, id := range prog.Inputs {
		in := TestInput{ID: id, Alias: names[id].alias}
		if s, ok := src.Current(id); ok {
			v, q := s.V, s.Q
			in.Value, in.Quality, in.Ts = &v, &q, s.Ts
		}
		out.Inputs = append(out.Inputs, in)
	}
	if len(prog.Windows) > 0 {
		out.Windows = map[string]string{}
		for id, d := range prog.Windows {
			out.Windows[strconv.Itoa(id)] = d.String()
		}
	}
	return out
}

// TestCalculated handles POST /api/calculated-tags/test: compiles the
// expression and evaluates it now, on the live values and the history,
// saving nothing. With tag_id, the cycle check runs as if it were saved for
// that tag.
func (h *CalcHandler) TestCalculated(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	var req struct {
		Expression string `json:"expression"`
		TagID      int    `json:"tag_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	prog, err := h.compileFor(ctx, org, req.Expression)
	if err != nil {
		calcError(c, err)
		return
	}
	if req.TagID > 0 {
		deps, derr := calc.OrgDependencies(ctx, h.db, org)
		if derr == nil {
			if err := calc.CheckDefinition(deps, req.TagID, prog.Inputs); err != nil {
				calcError(c, err)
				return
			}
		}
	}
	c.JSON(http.StatusOK, h.evaluate(ctx, org, prog))
}

// ---- dependencies --------------------------------------------------------------

// DepNode is a node of the dependency view.
type DepNode struct {
	ID    string `json:"id"`   // t{tag id} or r{rule id}
	Kind  string `json:"kind"` // tag, calculated, rule
	RefID int    `json:"ref_id"`
	Name  string `json:"name"`
	Error string `json:"error,omitempty"`
}

// DepEdge says From is read by To.
type DepEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Dependencies handles GET /api/calculated-tags/dependencies: what reads
// what, for the organization's calculated tags and rules, in evaluation
// order. ?tag_id= keeps what that tag reads and what reads it.
func (h *CalcHandler) Dependencies(c *gin.Context) {
	org, ok := calcOrg(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	calcs, err := h.queryCalcs(ctx, org, "")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the calculated tags"})
		return
	}
	rules, err := h.queryRules(ctx, org, "")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the rules"})
		return
	}
	nodes := map[string]*DepNode{}
	var edges []DepEdge
	deps := map[int][]int{}
	for i := range calcs {
		x := &calcs[i]
		nodes[fmt.Sprintf("t%d", x.TagID)] = &DepNode{ID: fmt.Sprintf("t%d", x.TagID), Kind: "calculated", RefID: x.TagID,
			Name: x.Alias, Error: x.Status.Error}
		for _, in := range x.Inputs {
			deps[x.TagID] = append(deps[x.TagID], in.ID)
			key := fmt.Sprintf("t%d", in.ID)
			if nodes[key] == nil {
				nodes[key] = &DepNode{ID: key, Kind: "tag", RefID: in.ID, Name: in.Alias}
			}
			edges = append(edges, DepEdge{From: key, To: fmt.Sprintf("t%d", x.TagID)})
		}
	}
	for i := range rules {
		r := &rules[i]
		key := fmt.Sprintf("r%d", r.ID)
		nodes[key] = &DepNode{ID: key, Kind: "rule", RefID: r.ID, Name: r.Name, Error: r.State.Error}
		for _, in := range r.Inputs {
			k := fmt.Sprintf("t%d", in.ID)
			if nodes[k] == nil {
				nodes[k] = &DepNode{ID: k, Kind: "tag", RefID: in.ID, Name: in.Alias}
			}
			edges = append(edges, DepEdge{From: k, To: key})
		}
	}
	if focus, err := strconv.Atoi(c.Query("tag_id")); err == nil && focus > 0 {
		keep := reachable(edges, fmt.Sprintf("t%d", focus))
		var fe []DepEdge
		for _, e := range edges {
			if keep[e.From] && keep[e.To] {
				fe = append(fe, e)
			}
		}
		edges = fe
		for k := range nodes {
			if !keep[k] {
				delete(nodes, k)
			}
		}
	}
	order := calc.TopoOrder(deps)
	list := make([]DepNode, 0, len(nodes))
	for _, n := range nodes {
		list = append(list, *n)
	}
	if edges == nil {
		edges = []DepEdge{}
	}
	c.JSON(http.StatusOK, gin.H{"nodes": list, "edges": edges, "order": order})
}

// reachable is what a node reads and what reads it, transitively.
func reachable(edges []DepEdge, start string) map[string]bool {
	keep := map[string]bool{start: true}
	for _, dir := range []bool{true, false} {
		queue := []string{start}
		seen := map[string]bool{start: true}
		for len(queue) > 0 {
			n := queue[0]
			queue = queue[1:]
			for _, e := range edges {
				from, to := e.From, e.To
				if !dir {
					from, to = to, from
				}
				if from == n && !seen[to] {
					seen[to], keep[to] = true, true
					queue = append(queue, to)
				}
			}
		}
	}
	return keep
}
