// Package handlers — recipes.
//
// A recipe is a named (org-scoped) set of (tag, value) pairs. The
// "load" operation publishes a write command per pair, all under the
// same recipe_run row that the audit page can later show. Designed to
// be safe in multi-tenant: every tag in a recipe must belong to the
// caller's org, and the LOAD verifies that again at exec time (not just
// at create time) so a tag that has been moved to another org since the
// recipe was saved is never silently written.
package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// RecipesHandler owns the /api/recipes CRUD + load endpoints.
type RecipesHandler struct {
	db     *sql.DB
	writer *Writer
}

// NewRecipesHandler creates the recipes handler.
func NewRecipesHandler(db *sql.DB, writer *Writer) *RecipesHandler {
	h := &RecipesHandler{db: db, writer: writer}
	Recipes = h
	return h
}

// Recipe is the wire shape returned by the list/get endpoints. Values
// are joined in on Get; List returns the count for the index page.
type Recipe struct {
	ID          int           `json:"id"`
	OrgID       int           `json:"org_id"`
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	CreatedAt   time.Time     `json:"created_at"`
	UpdatedAt   time.Time     `json:"updated_at"`
	CreatedBy   *int          `json:"created_by,omitempty"`
	ValueCount  int           `json:"value_count"`
	Values      []RecipeValue `json:"values,omitempty"`
}

type RecipeValue struct {
	TagID     int    `json:"tag_id"`
	TagAlias  string `json:"tag_alias,omitempty"`
	TagCode   string `json:"tag_code,omitempty"`
	GatewayID int    `json:"gateway_id,omitempty"`
	DataType  string `json:"data_type,omitempty"`
	Value     string `json:"value"`

	// tag is loaded alongside so a recipe load can convert to raw before
	// publishing. Not serialized: the API speaks engineering units, as the UI
	// does.
	tag models.Tag
}

type RecipeRun struct {
	ID                int64           `json:"id"`
	RecipeID          int             `json:"recipe_id"`
	TriggeredBy       *int            `json:"triggered_by,omitempty"`
	TriggeredUsername string          `json:"triggered_username,omitempty"`
	TriggeredAt       time.Time       `json:"triggered_at"`
	Status            string          `json:"status"`
	Results           json.RawMessage `json:"results" swaggertype:"object"`
}

// CreateRecipeRequest is the body for POST /api/recipes and the
// "values" replace endpoint. An empty Values list is allowed at create
// time (an empty recipe is a valid placeholder) but the LOAD endpoint
// will refuse to fire it.
type CreateRecipeRequest struct {
	Name        string             `json:"name" binding:"required"`
	Description string             `json:"description"`
	Values      []recipeValueInput `json:"values"`
}

type recipeValueInput struct {
	TagID int    `json:"tag_id" binding:"required"`
	Value string `json:"value" binding:"required"`
}

// List returns the org's recipes (lightweight — no value rows).
func (h *RecipesHandler) List(c *gin.Context) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}
	rows, err := h.db.Query(`
		SELECT r.id, r.org_id, r.name, COALESCE(r.description,''), r.created_at, r.updated_at, r.created_by,
		       (SELECT COUNT(*) FROM recipe_values v WHERE v.recipe_id = r.id)
		FROM recipes r WHERE r.org_id = $1 ORDER BY r.name`, orgID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list recipes"})
		return
	}
	defer rows.Close()
	out := []Recipe{}
	for rows.Next() {
		var r Recipe
		if err := rows.Scan(&r.ID, &r.OrgID, &r.Name, &r.Description, &r.CreatedAt, &r.UpdatedAt, &r.CreatedBy, &r.ValueCount); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan recipe"})
			return
		}
		out = append(out, r)
	}
	c.JSON(http.StatusOK, out)
}

// Get returns one recipe with its full value list (joined with tag
// metadata for the UI).
func (h *RecipesHandler) Get(c *gin.Context) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid recipe id"})
		return
	}
	var r Recipe
	err = h.db.QueryRow(`
		SELECT id, org_id, name, COALESCE(description,''), created_at, updated_at, created_by
		FROM recipes WHERE id = $1 AND org_id = $2`, id, orgID).
		Scan(&r.ID, &r.OrgID, &r.Name, &r.Description, &r.CreatedAt, &r.UpdatedAt, &r.CreatedBy)
	if err == sql.ErrNoRows {
		c.JSON(http.StatusNotFound, gin.H{"error": "Recipe not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load recipe"})
		return
	}
	values, err := h.loadValues(r.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load values"})
		return
	}
	r.Values = values
	r.ValueCount = len(values)
	c.JSON(http.StatusOK, r)
}

// Create inserts the recipe + its values in a single transaction so a
// half-saved recipe is impossible. The actor + values are validated
// against the caller's org boundary.
func (h *RecipesHandler) Create(c *gin.Context) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}
	var req CreateRecipeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.checkTags(c.Request.Context(), req.Values, orgID, middleware.IsAdmin(c)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	actorID, _ := recipesActor(c)

	tx, err := h.db.Begin()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to start tx"})
		return
	}
	defer func() { _ = tx.Rollback() }()

	var recipeID int
	err = tx.QueryRow(`
		INSERT INTO recipes (org_id, name, description, created_by)
		VALUES ($1, $2, NULLIF($3,''), $4) RETURNING id`,
		orgID, req.Name, req.Description, nullableID(actorID)).Scan(&recipeID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to create (duplicate name?)"})
		return
	}
	for _, v := range req.Values {
		if _, err := tx.Exec(`
			INSERT INTO recipe_values (recipe_id, tag_id, value) VALUES ($1, $2, $3)`,
			recipeID, v.TagID, v.Value); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to insert value for tag %d", v.TagID)})
			return
		}
	}
	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to commit"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"id": recipeID})
}

// Update replaces name / description / values atomically. We always
// drop+reinsert values (instead of computing a diff) — keeps the
// handler simple and matches what the UI sends anyway (the operator
// edits the whole table, not individual rows).
func (h *RecipesHandler) Update(c *gin.Context) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid recipe id"})
		return
	}
	var req CreateRecipeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err = h.checkTags(c.Request.Context(), req.Values, orgID, middleware.IsAdmin(c)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tx, err := h.db.Begin()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to start tx"})
		return
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(`
		UPDATE recipes SET name = $1, description = NULLIF($2,''), updated_at = NOW()
		WHERE id = $3 AND org_id = $4`,
		req.Name, req.Description, id, orgID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to update (duplicate name?)"})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Recipe not found"})
		return
	}
	if _, err := tx.Exec(`DELETE FROM recipe_values WHERE recipe_id = $1`, id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to clear values"})
		return
	}
	for _, v := range req.Values {
		if _, err := tx.Exec(`
			INSERT INTO recipe_values (recipe_id, tag_id, value) VALUES ($1, $2, $3)`,
			id, v.TagID, v.Value); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to insert value for tag %d", v.TagID)})
			return
		}
	}
	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to commit"})
		return
	}
	// Who changed it last: the author the two-person rule keeps from
	// releasing it (docs/modules/COMPLIANCE.md).
	if uid, _ := recipesActor(c); uid > 0 {
		_, _ = h.db.ExecContext(c.Request.Context(), `UPDATE recipes SET updated_by = $1 WHERE id = $2 AND org_id = $3`, uid, id, orgID)
	}
	c.JSON(http.StatusOK, gin.H{"message": "Recipe updated"})
}

// Delete removes a recipe (and its values via ON DELETE CASCADE). Past
// runs are preserved — the audit trail outlives the recipe.
func (h *RecipesHandler) Delete(c *gin.Context) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid recipe id"})
		return
	}
	res, err := h.db.Exec(`DELETE FROM recipes WHERE id = $1 AND org_id = $2`, id, orgID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete"})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Recipe not found"})
		return
	}
	c.Status(http.StatusNoContent)
}

// RecipeLoaded is one load of a recipe, as OnRecipeRun hears of it.
type RecipeLoaded struct {
	OrgID, RecipeID, RunID int
	By, Status             string
	// TagIDs are the tags the load wrote.
	TagIDs []int
}

// OnRecipeRun is told of every recipe load: core-api publishes it on the
// Unified Namespace as an event of the machines it wrote to.
var OnRecipeRun func(*RecipeLoaded)

// Load executes the recipe: re-validates every tag belongs to the
// caller's org, writes every value and reports what each device made of it
// (Writer): a value not confirmed in time failed.
func (h *RecipesHandler) Load(c *gin.Context) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid recipe id"})
		return
	}

	var owns int
	err = h.db.QueryRow(`SELECT 1 FROM recipes WHERE id = $1 AND org_id = $2`, id, orgID).Scan(&owns)
	if err == sql.ErrNoRows {
		c.JSON(http.StatusNotFound, gin.H{"error": "Recipe not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load recipe"})
		return
	}
	values, err := h.loadValues(id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load values"})
		return
	}
	if len(values) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Recipe has no values to load"})
		return
	}
	tagInputs := make([]recipeValueInput, 0, len(values))
	for _, v := range values {
		tagInputs = append(tagInputs, recipeValueInput{TagID: v.TagID, Value: v.Value})
	}
	if err = h.checkTags(c.Request.Context(), tagInputs, orgID, true); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}

	// Electronic signatures (Compliance pack): the organization may want
	// only released recipes loaded, and the load itself signed. The
	// signature is linked to the recipe's content as it is loaded.
	var signatureID interface{}
	if Signatures != nil && Signatures.Enabled(c.Request.Context(), orgID) {
		rc, author, rerr := esign.LoadRecipe(c.Request.Context(), h.db, orgID, id)
		if rerr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load recipe"})
			return
		}
		if st, serr := Signatures.SettingFor(c.Request.Context(), orgID, esign.ActionRecipeLoad); serr == nil && st.RequireRelease &&
			!Signatures.Released(c.Request.Context(), orgID, id, esign.RecordHash(rc)) {
			c.JSON(http.StatusConflict, gin.H{"error": "this recipe's current content has not been released (signed recipe.release)", "code": "recipe_not_released"})
			return
		}
		sig, ok := signatureGate(c, orgID, &esign.Target{Action: esign.ActionRecipeLoad, RecordType: "recipe",
			RecordID: strconv.Itoa(id), Content: rc, AuthorID: author})
		if !ok {
			return
		}
		if sig != nil {
			signatureID = sig.ID
		}
	}

	actorID, actorName := recipesActor(c)

	var runID int64
	err = h.db.QueryRow(`
		INSERT INTO recipe_runs (recipe_id, org_id, triggered_by, triggered_username, status)
		VALUES ($1, $2, $3, NULLIF($4,''), 'pending') RETURNING id`,
		id, orgID, nullableID(actorID), actorName).Scan(&runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to record run"})
		return
	}

	results := h.writeValues(context.WithoutCancel(c.Request.Context()), orgID, values, runID)

	failures := 0
	for i := range results {
		if !results[i].OK {
			failures++
		}
	}

	status := "success"
	if failures == len(results) {
		status = "failed"
	} else if failures > 0 {
		status = "partial"
	}
	resultsJSON, _ := json.Marshal(results)
	if _, err := h.db.ExecContext(c.Request.Context(), `UPDATE recipe_runs SET status = $1, results = $2 WHERE id = $3`,
		status, resultsJSON, runID); err != nil {
		fmt.Printf("[RECIPES] failed to finalize run %d: %v\n", runID, err)
	}

	audit.Log(c, h.db, audit.Entry{
		Action:  "recipe.load",
		Success: failures == 0,
		Details: map[string]interface{}{
			"org_id":       orgID,
			"recipe_id":    id,
			"run_id":       runID,
			"written":      len(results) - failures,
			"failed":       failures,
			"signature_id": signatureID,
		},
	})

	if OnRecipeRun != nil {
		tagIDs := make([]int, 0, len(results))
		for i := range results {
			if results[i].OK {
				tagIDs = append(tagIDs, results[i].TagID)
			}
		}
		OnRecipeRun(&RecipeLoaded{OrgID: orgID, RecipeID: id, RunID: int(runID), By: actorName, Status: status, TagIDs: tagIDs})
	}

	c.JSON(http.StatusOK, gin.H{
		"run_id":  runID,
		"status":  status,
		"written": len(results) - failures,
		"failed":  failures,
		"results": results,
	})
}

// tagWriteResult is what became of one value written: confirmed by the
// device, or why not.
type tagWriteResult struct {
	TagID    int    `json:"tag_id"`
	TagAlias string `json:"tag_alias"`
	OK       bool   `json:"ok"`
	Error    string `json:"error,omitempty"`
	// ReadBack is what the device holds after the write, in engineering
	// units, when the driver could read it.
	ReadBack interface{} `json:"read_back,omitempty"`
}

// TagWriteResult is a tagWriteResult for the packages that write through
// the recipe path (the batch engine).
type TagWriteResult = tagWriteResult

// onTheirWay is how many values are on their way to one gateway at a time. A
// driver writes them one by one: all together, the last of a long list would
// run out of time before their turn, and pass for not written.
const onTheirWay = 4

// writeValues writes a value to each tag and waits for the devices: the
// gateways together, the values of each in order. A value not confirmed in time
// failed, and so do those that follow it on the same gateway, which are not
// sent.
func (h *RecipesHandler) writeValues(ctx context.Context, orgID int, values []RecipeValue, runID int64) []tagWriteResult {
	results := make([]tagWriteResult, len(values))
	gateways := map[int][]int{}
	for i := range values {
		results[i] = tagWriteResult{TagID: values[i].TagID, TagAlias: values[i].TagAlias}
		gateways[values[i].tag.GatewayID] = append(gateways[values[i].tag.GatewayID], i)
	}
	var wg sync.WaitGroup
	for _, list := range gateways {
		wg.Go(func() { h.writeGateway(ctx, orgID, values, list, runID, results) })
	}
	wg.Wait()
	return results
}

// writeGateway writes the values of one gateway: those of list.
func (h *RecipesHandler) writeGateway(ctx context.Context, orgID int, values []RecipeValue, list []int, runID int64, results []tagWriteResult) {
	type sent struct {
		i int
		p *PendingWrite
	}
	var waiting []sent
	silent := false
	settle := func(most int) {
		for len(waiting) > most {
			i, out := waiting[0].i, waiting[0].p.Wait(ctx)
			waiting = waiting[1:]
			results[i].OK, results[i].ReadBack = out.Err == nil, out.ReadBack
			if out.Err != nil {
				results[i].Error = out.Err.Error()
				silent = silent || errors.Is(out.Err, ErrNotConfirmed)
			}
		}
	}
	source := WriteSourceFrom(ctx, "recipe")
	for _, i := range list {
		settle(onTheirWay - 1)
		if silent {
			results[i].Error = "not sent: the gateway did not confirm the values before this one"
			continue
		}
		// What a recipe, a batch, a schedule or a scene writes was set up by
		// whoever may (and a load is signed as a whole).
		p, err := h.writer.Send(ctx, &WriteOrder{Tag: &values[i].tag, OrgID: orgID, Value: values[i].Value, Source: source,
			Admin: true, Signed: true, RecipeRunID: runID})
		if err != nil {
			results[i].Error = err.Error()
			continue
		}
		waiting = append(waiting, sent{i, p})
	}
	settle(0)
}

// TagValue is a value to write to a tag, in engineering units.
type TagValue struct {
	TagID int
	Value string
}

// WriteTagValues writes values to tags of an organization through the same
// path as a recipe load (Writer), for the batch engine (docs/modules/BATCH.md). A tag that is
// not the organization's fails; the others are written.
func (h *RecipesHandler) WriteTagValues(ctx context.Context, orgID int, list []TagValue) []TagWriteResult {
	out := make([]tagWriteResult, 0, len(list))
	ids := make([]int, len(list))
	for i := range list {
		ids[i] = list[i].TagID
	}
	rows, err := h.db.QueryContext(ctx, `
		SELECT `+models.TagColumns("t")+`
		FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE t.id = ANY($1) AND s.org_id = $2`, pq.Array(ids), orgID)
	if err != nil {
		for _, v := range list {
			out = append(out, tagWriteResult{TagID: v.TagID, Error: "reading the tag: " + err.Error()})
		}
		return out
	}
	known := map[int]RecipeValue{}
	for rows.Next() {
		var rv RecipeValue
		if err := models.ScanTag(rows, &rv.tag); err == nil {
			rv.fromTag()
			known[rv.TagID] = rv
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		for _, v := range list {
			out = append(out, tagWriteResult{TagID: v.TagID, Error: "reading the tag: " + err.Error()})
		}
		return out
	}
	var values []RecipeValue
	for i := range list {
		v := &list[i]
		rv, ok := known[v.TagID]
		if !ok {
			out = append(out, tagWriteResult{TagID: v.TagID, Error: "not a tag of this organization"})
			continue
		}
		rv.Value = v.Value
		values = append(values, rv)
	}
	return append(out, h.writeValues(ctx, orgID, values, 0)...)
}

// Recipes is the recipe handler core-api made, which the batch engine, the
// schedules and the scenes write through.
var Recipes *RecipesHandler

// Runs returns the recent runs for a recipe (newest first).
func (h *RecipesHandler) Runs(c *gin.Context) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid recipe id"})
		return
	}
	limit := 50
	if l, _ := strconv.Atoi(c.Query("limit")); l > 0 && l <= 500 {
		limit = l
	}
	rows, err := h.db.Query(`
		SELECT id, recipe_id, triggered_by, COALESCE(triggered_username,''), triggered_at, status, results
		FROM recipe_runs WHERE recipe_id = $1 AND org_id = $2
		ORDER BY triggered_at DESC LIMIT $3`, id, orgID, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load runs"})
		return
	}
	defer rows.Close()
	out := []RecipeRun{}
	for rows.Next() {
		var r RecipeRun
		var results []byte
		if err := rows.Scan(&r.ID, &r.RecipeID, &r.TriggeredBy, &r.TriggeredUsername, &r.TriggeredAt, &r.Status, &results); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan run"})
			return
		}
		r.Results = json.RawMessage(results)
		out = append(out, r)
	}
	c.JSON(http.StatusOK, out)
}

// loadValues joins recipe_values with tags + gateways so the LOAD endpoint
// has everything it needs (alias, data_type, gateway_id) without extra
// per-row roundtrips.
func (h *RecipesHandler) loadValues(recipeID int) ([]RecipeValue, error) {
	rows, err := h.db.Query(`
		SELECT `+models.TagColumns("t")+`, v.value
		FROM recipe_values v JOIN tags t ON t.id = v.tag_id
		WHERE v.recipe_id = $1
		ORDER BY t.alias`, recipeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RecipeValue{}
	for rows.Next() {
		var rv RecipeValue
		if err := models.ScanTag(rows, &rv.tag, &rv.Value); err != nil {
			return nil, err
		}
		rv.fromTag()
		out = append(out, rv)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// fromTag fills in what the API shows of the tag.
func (rv *RecipeValue) fromTag() {
	rv.TagID, rv.TagAlias, rv.TagCode, rv.GatewayID, rv.DataType = rv.tag.ID, rv.tag.Alias, rv.tag.Code, rv.tag.GatewayID, rv.tag.DataType
}

// checkTags verifies that every tag of a recipe belongs to the organization
// and may be written: a recipe carries no tags of another tenant, nor one
// nobody may write. A tag only administrators write enters a recipe by an
// administrator's hand. Empty input is OK (an empty recipe is a valid draft).
func (h *RecipesHandler) checkTags(ctx context.Context, vals []recipeValueInput, orgID int, admin bool) error {
	ids := map[int]bool{}
	list := make([]int, 0, len(vals))
	for _, v := range vals {
		if !ids[v.TagID] {
			ids[v.TagID] = true
			list = append(list, v.TagID)
		}
	}
	if len(list) == 0 {
		return nil
	}
	rows, err := h.db.QueryContext(ctx, `
		SELECT t.alias, t.write_access FROM tags t JOIN gateways g ON t.gateway_id = g.id
		JOIN areas a ON g.area_id = a.id JOIN sites s ON a.site_id = s.id
		WHERE t.id = ANY($1) AND s.org_id = $2`, pq.Array(list), orgID)
	if err != nil {
		return fmt.Errorf("validate tags: %w", err)
	}
	defer func() { _ = rows.Close() }()
	found := 0
	for rows.Next() {
		var alias, access string
		if err := rows.Scan(&alias, &access); err != nil {
			return fmt.Errorf("validate tags: %w", err)
		}
		found++
		if access == models.WriteAccessNone {
			return fmt.Errorf("%s: %w", alias, ErrTagReadOnly)
		}
		if access == models.WriteAccessAdmin && !admin {
			return fmt.Errorf("%s: %w", alias, ErrWriteAdminOnly)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("validate tags: %w", err)
	}
	if found != len(list) {
		return fmt.Errorf("one or more tags do not belong to this organization")
	}
	return nil
}

// recipesActor pulls (user_id, username) from JWT claims. Returns
// zero/empty when no auth context (shouldn't happen on the protected
// routes but keeps the helper safe).
func recipesActor(c *gin.Context) (int, string) {
	v, ok := c.Get(middleware.UserKey)
	if !ok {
		return 0, ""
	}
	claims, ok := v.(jwt.MapClaims)
	if !ok {
		return 0, ""
	}
	id := 0
	switch n := claims["user_id"].(type) {
	case float64:
		id = int(n)
	case int:
		id = n
	case int64:
		id = int(n)
	}
	name, _ := claims["username"].(string)
	return id, name
}

func nullableID(id int) interface{} {
	if id == 0 {
		return nil
	}
	return id
}

// joinStr is strings.Join with the comma already chosen — kept inline so
// the package import list doesn't change for one trivial helper.
func joinStr(parts []string, sep string) string {
	if len(parts) == 0 {
		return ""
	}
	out := parts[0]
	for _, p := range parts[1:] {
		out += sep + p
	}
	return out
}
