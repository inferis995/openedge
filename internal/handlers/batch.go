// Package handlers — ISA-88 batch control (docs/modules/BATCH.md): equipment
// classes, master recipes with their versions and workflow, batches with
// their commands, confirmations, materials, deviations and record. The logic
// is in internal/batch; these are its HTTP faces, every one scoped to the
// caller's organization.
package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/batch"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// BatchHandler serves /api/batch-equipment, /api/batch-recipes and
// /api/batches.
type BatchHandler struct {
	Store *batch.Store
	// Reports renders the batch record's PDF.
	Reports *reports.Service
}

func batchActor(c *gin.Context) batch.Actor {
	id, _ := middleware.GetUserID(c)
	name, _ := middleware.GetUsername(c)
	return batch.Actor{ID: id, Name: name}
}

// batchError answers an error of the store.
func batchError(c *gin.Context, err error) {
	if cfError(c, err) {
		return
	}
	var inv *batch.InvalidError
	var conf *batch.ConflictError
	switch {
	case errors.Is(err, batch.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	case errors.As(err, &inv):
		body := gin.H{"error": inv.Msg}
		if inv.Code != "" {
			body["code"] = inv.Code
		}
		if len(inv.Problems) > 0 {
			body["problems"] = inv.Problems
		}
		c.JSON(http.StatusBadRequest, body)
	case errors.As(err, &conf):
		c.JSON(http.StatusConflict, gin.H{"error": conf.Msg, "code": conf.Code})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}

func batchBind(c *gin.Context, v interface{}) bool {
	if err := c.ShouldBindJSON(v); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return false
	}
	return true
}

// ── Equipment classes ────────────────────────────────────────────────────

// ListClasses GET /api/batch-equipment/classes.
func (h *BatchHandler) ListClasses(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Store.ListClasses(c.Request.Context(), org)
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetClass GET /api/batch-equipment/classes/:id.
func (h *BatchHandler) GetClass(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	cl, err := h.Store.GetClass(c.Request.Context(), org, id)
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, cl)
}

// SaveClass POST /api/batch-equipment/classes, PUT …/:id.
func (h *BatchHandler) SaveClass(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id := 0
	if c.Param("id") != "" {
		if id, ok = intParam(c, "id"); !ok {
			return
		}
	}
	var in batch.ClassInput
	if !batchBind(c, &in) {
		return
	}
	cl, err := h.Store.SaveClass(c.Request.Context(), org, id, &in)
	if err != nil {
		batchError(c, err)
		return
	}
	audit.Log(c, h.Store.DB, audit.Entry{Action: "batch.equipment.save", Success: true,
		Details: map[string]interface{}{"org_id": org, "class_id": cl.ID, "name": cl.Name, "units": len(cl.Units)}})
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, cl)
}

// DeleteClass DELETE /api/batch-equipment/classes/:id.
func (h *BatchHandler) DeleteClass(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteClass(c.Request.Context(), org, id); err != nil {
		batchError(c, err)
		return
	}
	audit.Log(c, h.Store.DB, audit.Entry{Action: "batch.equipment.delete", Success: true, Details: map[string]interface{}{"org_id": org, "class_id": id}})
	c.Status(http.StatusNoContent)
}

// ── Master recipes ───────────────────────────────────────────────────────

// ListRecipes GET /api/batch-recipes?q=.
func (h *BatchHandler) ListRecipes(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	list, err := h.Store.ListRecipes(c.Request.Context(), org, c.Query("q"))
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// CreateRecipe POST /api/batch-recipes: the recipe and its first draft.
func (h *BatchHandler) CreateRecipe(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var in batch.RecipeInput
	if !batchBind(c, &in) {
		return
	}
	r, v, err := h.Store.CreateRecipe(c.Request.Context(), org, &in, batchActor(c))
	if err != nil {
		batchError(c, err)
		return
	}
	audit.Log(c, h.Store.DB, audit.Entry{Action: "batch.recipe.create", Success: true,
		Details: map[string]interface{}{"org_id": org, "recipe_id": r.ID, "code": r.Code}})
	c.JSON(http.StatusCreated, gin.H{"recipe": r, "version": v})
}

// GetRecipe GET /api/batch-recipes/:id: with its versions and history.
func (h *BatchHandler) GetRecipe(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	r, err := h.Store.GetRecipe(c.Request.Context(), org, id)
	if err != nil {
		batchError(c, err)
		return
	}
	hist, err := h.Store.RecipeHistory(c.Request.Context(), org, id)
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"recipe": r, "history": hist})
}

// UpdateRecipe PUT /api/batch-recipes/:id: name, product, description.
func (h *BatchHandler) UpdateRecipe(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	var in batch.RecipeInput
	if !batchBind(c, &in) {
		return
	}
	r, err := h.Store.UpdateRecipe(c.Request.Context(), org, id, &in)
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, r)
}

// DeleteRecipe DELETE /api/batch-recipes/:id.
func (h *BatchHandler) DeleteRecipe(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	if err := h.Store.DeleteRecipe(c.Request.Context(), org, id); err != nil {
		batchError(c, err)
		return
	}
	audit.Log(c, h.Store.DB, audit.Entry{Action: "batch.recipe.delete", Success: true, Details: map[string]interface{}{"org_id": org, "recipe_id": id}})
	c.Status(http.StatusNoContent)
}

// GetVersion GET /api/batch-recipes/:id/versions/:v.
func (h *BatchHandler) GetVersion(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	v, ok := intParam(c, "v")
	if !ok {
		return
	}
	ver, err := h.Store.GetVersion(c.Request.Context(), org, id, v)
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, ver)
}

// UpdateVersion PUT /api/batch-recipes/:id/versions/:v: a draft.
func (h *BatchHandler) UpdateVersion(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	v, ok := intParam(c, "v")
	if !ok {
		return
	}
	var in batch.VersionInput
	if !batchBind(c, &in) {
		return
	}
	ver, err := h.Store.UpdateVersion(c.Request.Context(), org, id, v, &in, batchActor(c))
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, ver)
}

// NewVersion POST /api/batch-recipes/:id/versions {"from": n}.
func (h *BatchHandler) NewVersion(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	var in struct {
		From int `json:"from"`
	}
	if c.Request.ContentLength > 0 && !batchBind(c, &in) {
		return
	}
	ver, err := h.Store.NewVersion(c.Request.Context(), org, id, in.From, batchActor(c))
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusCreated, ver)
}

// DeleteVersion DELETE /api/batch-recipes/:id/versions/:v: a draft.
func (h *BatchHandler) DeleteVersion(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	v, ok := intParam(c, "v")
	if !ok {
		return
	}
	if err := h.Store.DeleteVersion(c.Request.Context(), org, id, v); err != nil {
		batchError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// VersionAction POST /api/batch-recipes/:id/versions/:v/actions
// {"action": submit|reject|approve|obsolete, "comment"}. Approving signs
// the version (batch_recipe.approve) when the organization wants it.
func (h *BatchHandler) VersionAction(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	v, ok := intParam(c, "v")
	if !ok {
		return
	}
	var in struct {
		Action  string `json:"action"`
		Comment string `json:"comment"`
	}
	if !batchBind(c, &in) {
		return
	}
	var sigID *int64
	if in.Action == batch.ActApprove {
		ver, err := h.Store.GetVersion(c.Request.Context(), org, id, v)
		if err != nil {
			batchError(c, err)
			return
		}
		if ver.Status != batch.VersionReview {
			batchError(c, &batch.ConflictError{Msg: fmt.Sprintf("a version in %s cannot be approved", ver.Status), Code: "version_transition"})
			return
		}
		if len(ver.Problems) > 0 {
			batchError(c, &batch.InvalidError{Msg: "the version is not complete: " + ver.Problems[0], Code: "recipe_invalid", Problems: ver.Problems})
			return
		}
		author := 0
		if ver.AuthorID != nil {
			author = *ver.AuthorID
		}
		sig, ok := signatureGate(c, org, &esign.Target{Action: batch.ActionRecipeApprove, RecordType: batch.RecordVersion,
			RecordID: strconv.FormatInt(ver.ID, 10), Content: ver.Content(), AuthorID: author})
		if !ok {
			return
		}
		if sig != nil {
			sigID = &sig.ID
		}
	}
	ver, err := h.Store.VersionAction(c.Request.Context(), org, id, v, in.Action, in.Comment, batchActor(c), sigID)
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, ver)
}

// Compare GET /api/batch-recipes/:id/compare?a=&b=.
func (h *BatchHandler) Compare(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := intParam(c, "id")
	if !ok {
		return
	}
	a, b := intQuery(c, "a"), intQuery(c, "b")
	if a <= 0 || b <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "a and b: the two versions"})
		return
	}
	changes, err := h.Store.Compare(c.Request.Context(), org, id, a, b)
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"a": a, "b": b, "changes": changes})
}

// Validate POST /api/batch-recipes/validate {"procedure"}: the problems.
func (h *BatchHandler) Validate(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var in struct {
		Procedure batch.Procedure `json:"procedure"`
	}
	if !batchBind(c, &in) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"problems": h.Store.Validate(c.Request.Context(), org, &in.Procedure)})
}

// ── Batches ──────────────────────────────────────────────────────────────

// ListBatches GET /api/batches?status=&recipe_id=&asset_id=&order_id=&q=&limit=.
func (h *BatchHandler) ListBatches(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	f := batch.BatchFilter{RecipeID: intQuery(c, "recipe_id"), AssetID: intQuery(c, "asset_id"), Q: c.Query("q"), Limit: intQuery(c, "limit")}
	f.OrderID, _ = strconv.ParseInt(c.Query("order_id"), 10, 64)
	if s := c.Query("status"); s != "" {
		for _, x := range strings.Split(s, ",") {
			if x = strings.TrimSpace(x); x != "" {
				f.Status = append(f.Status, x)
			}
		}
	}
	list, err := h.Store.ListBatches(c.Request.Context(), org, f)
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// ActiveOnUnit GET /api/batches/active?asset_id=: the batches running on a
// machine, with their phases (the operator panel).
func (h *BatchHandler) ActiveOnUnit(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	asset := intQuery(c, "asset_id")
	f := batch.BatchFilter{AssetID: asset, Status: []string{batch.StateRunning, batch.StateHeld, batch.StatePaused, batch.StateStopping,
		batch.StateAborting, batch.StateIdle}, Limit: 20}
	list, err := h.Store.ListBatches(c.Request.Context(), org, f)
	if err != nil {
		batchError(c, err)
		return
	}
	out := []batch.Batch{}
	for i := range list {
		b, err := h.Store.GetBatch(c.Request.Context(), org, list[i].ID)
		if err != nil {
			batchError(c, err)
			return
		}
		out = append(out, *b)
	}
	c.JSON(http.StatusOK, out)
}

// CreateBatch POST /api/batches.
func (h *BatchHandler) CreateBatch(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var in batch.BatchInput
	if !batchBind(c, &in) {
		return
	}
	in.Plant = plantscope.From(c)
	b, err := h.Store.CreateBatch(c.Request.Context(), org, &in, batchActor(c))
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusCreated, b)
}

// GetBatch GET /api/batches/:id.
func (h *BatchHandler) GetBatch(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	b, err := h.Store.GetBatch(c.Request.Context(), org, id)
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, b)
}

// Command POST /api/batches/:id/commands {"command", "reason"}: start,
// hold, restart, pause, resume, stop, abort; signed (batch.command) when the
// organization wants it.
func (h *BatchHandler) Command(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in struct {
		Command string `json:"command"`
		Reason  string `json:"reason"`
	}
	if !batchBind(c, &in) {
		return
	}
	b, err := h.Store.GetBatch(c.Request.Context(), org, id)
	if err != nil {
		batchError(c, err)
		return
	}
	if _, terr := batch.Transition(b.Status, in.Command); terr != nil {
		batchError(c, &batch.ConflictError{Msg: terr.Error(), Code: "batch_transition"})
		return
	}
	sig, ok := signatureGate(c, org, &esign.Target{Action: batch.ActionCommand, RecordType: batch.RecordBatch, RecordID: strconv.FormatInt(id, 10),
		Content: map[string]interface{}{"batch": b.Code, "id": b.ID, "status": b.Status, "command": in.Command, "reason": in.Reason,
			"record_head": b.EBRHash}})
	if !ok {
		return
	}
	var sigID *int64
	if sig != nil {
		sigID = &sig.ID
	}
	nb, err := h.Store.Command(c.Request.Context(), org, id, in.Command, in.Reason, batchActor(c), sigID)
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, nb)
}

// SetParameters PUT /api/batches/:id/parameters {"values": {k: v}, "reason"}.
func (h *BatchHandler) SetParameters(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in struct {
		Values map[string]string `json:"values"`
		Reason string            `json:"reason"`
	}
	if !batchBind(c, &in) {
		return
	}
	b, err := h.Store.SetParameters(c.Request.Context(), org, id, in.Values, in.Reason, batchActor(c))
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, b)
}

// Confirm POST /api/batches/:id/phases/:phase/confirm {"values", "comment"}:
// the operator completes a phase waiting for them; signed (batch.confirm)
// when the organization wants it.
func (h *BatchHandler) Confirm(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	key := c.Param("phase")
	var in struct {
		Values  map[string]string `json:"values"`
		Comment string            `json:"comment"`
	}
	if c.Request.ContentLength > 0 && !batchBind(c, &in) {
		return
	}
	b, err := h.Store.GetBatch(c.Request.Context(), org, id)
	if err != nil {
		batchError(c, err)
		return
	}
	var ph *batch.PhaseRun
	for i := range b.Phases {
		if b.Phases[i].Key == key {
			ph = &b.Phases[i]
		}
	}
	if ph == nil {
		batchError(c, batch.ErrNotFound)
		return
	}
	if !ph.Waiting {
		batchError(c, &batch.ConflictError{Msg: fmt.Sprintf("phase %s is not waiting for a confirmation (it is %s)", ph.Name, ph.State),
			Code: "phase_not_waiting"})
		return
	}
	sig, ok := signatureGate(c, org, &esign.Target{Action: batch.ActionConfirm, RecordType: batch.RecordPhase,
		RecordID: fmt.Sprintf("%d:%s", id, key), Content: map[string]interface{}{"batch": b.Code, "phase": key, "name": ph.Name,
			"prompt": ph.Def.Complete.Prompt, "values": in.Values, "comment": in.Comment}})
	if !ok {
		return
	}
	var sigID *int64
	if sig != nil {
		sigID = &sig.ID
	}
	nb, err := h.Store.Confirm(c.Request.Context(), org, id, key, in.Values, in.Comment, batchActor(c), sigID)
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, nb)
}

// RecordMaterial POST /api/batches/:id/materials.
func (h *BatchHandler) RecordMaterial(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in batch.MaterialInput
	if !batchBind(c, &in) {
		return
	}
	b, err := h.Store.RecordMaterial(c.Request.Context(), org, id, &in, batchActor(c))
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, b)
}

// AddDeviation POST /api/batches/:id/deviations.
func (h *BatchHandler) AddDeviation(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in batch.DeviationInput
	if !batchBind(c, &in) {
		return
	}
	d, err := h.Store.AddDeviation(c.Request.Context(), org, id, &in, batchActor(c))
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusCreated, d)
}

// CloseDeviation POST /api/batches/:id/deviations/:dev/close {"resolution"}.
func (h *BatchHandler) CloseDeviation(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	dev, ok := idParam(c, "dev")
	if !ok {
		return
	}
	var in struct {
		Resolution string `json:"resolution"`
	}
	if !batchBind(c, &in) {
		return
	}
	d, err := h.Store.CloseDeviation(c.Request.Context(), org, id, dev, in.Resolution, batchActor(c))
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

// AddComment POST /api/batches/:id/comments {"text", "phase"}.
func (h *BatchHandler) AddComment(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in struct {
		Text  string `json:"text"`
		Phase string `json:"phase"`
	}
	if !batchBind(c, &in) {
		return
	}
	ev, err := h.Store.AddComment(c.Request.Context(), org, id, in.Text, in.Phase, batchActor(c))
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusCreated, ev)
}

// Record GET /api/batches/:id/record: the EBR's events and their
// verification.
func (h *BatchHandler) Record(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	events, err := h.Store.Events(c.Request.Context(), org, id)
	if err != nil {
		batchError(c, err)
		return
	}
	v, err := h.Store.Verify(c.Request.Context(), org, id)
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"events": events, "verification": v})
}

// Release POST /api/batches/:id/release {"comment"}: the record reviewed
// and released, signed (batch.release) when the organization wants it.
func (h *BatchHandler) Release(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in struct {
		Comment string `json:"comment"`
	}
	if c.Request.ContentLength > 0 && !batchBind(c, &in) {
		return
	}
	b, err := h.Store.GetBatch(c.Request.Context(), org, id)
	if err != nil {
		batchError(c, err)
		return
	}
	switch {
	case !batch.Final(b.Status):
		batchError(c, &batch.ConflictError{Msg: "the batch is " + b.Status + ": its record is released once it has ended", Code: "batch_not_ended"})
		return
	case b.ReleasedAt != nil:
		batchError(c, &batch.ConflictError{Msg: "the batch record is already released", Code: "batch_released"})
		return
	case b.OpenDeviations > 0:
		batchError(c, &batch.ConflictError{Msg: fmt.Sprintf("%d deviations are still open: close them first", b.OpenDeviations), Code: "open_deviations"})
		return
	}
	content, author, err := h.Store.ReleaseContentOf(c.Request.Context(), org, id)
	if err != nil {
		batchError(c, err)
		return
	}
	sig, ok := signatureGate(c, org, &esign.Target{Action: batch.ActionRelease, RecordType: batch.RecordBatch, RecordID: strconv.FormatInt(id, 10),
		Content: content, AuthorID: author})
	if !ok {
		return
	}
	var sigID *int64
	if sig != nil {
		sigID = &sig.ID
	}
	nb, err := h.Store.Release(c.Request.Context(), org, id, in.Comment, batchActor(c), sigID)
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, nb)
}

// ReportPDF GET /api/batches/:id/report.pdf?lang=it|en: the batch record
// through the report engine (section batch_record).
func (h *BatchHandler) ReportPDF(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if h.Reports == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "reports are not available"})
		return
	}
	b, err := h.Store.GetBatch(c.Request.Context(), org, id)
	if err != nil {
		batchError(c, err)
		return
	}
	lang := c.DefaultQuery("lang", "it")
	if lang != "en" {
		lang = "it"
	}
	def := batch.RecordDefinition(b, lang)
	loc, err := h.Reports.Zone(c.Request.Context(), org, "", def)
	if err != nil || loc == nil {
		loc = time.UTC
	}
	from := b.CreatedAt
	to := time.Now()
	if b.EndedAt != nil && b.EndedAt.After(from) {
		to = b.EndedAt.Add(time.Second)
	}
	g, err := h.Reports.Generate(c.Request.Context(), org, def, reports.PeriodCustom, from, to, loc, []string{"pdf"})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "rendering the PDF: " + err.Error()})
		return
	}
	audit.Log(c, h.Store.DB, audit.Entry{Action: "batch.report", Success: true, Details: map[string]interface{}{"org_id": org, "batch_id": id}})
	c.Header("Content-Disposition", `attachment; filename="batch-record-`+safeName(b.Code)+`.pdf"`)
	c.Data(http.StatusOK, "application/pdf", g.Files["pdf"])
}

func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// LotBatches GET /api/batches/lots/:lot: the batches a lot went into or
// came out of.
func (h *BatchHandler) LotBatches(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "lot")
	if !ok {
		return
	}
	list, err := h.Store.BatchesOfLot(c.Request.Context(), org, id)
	if err != nil {
		batchError(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}
