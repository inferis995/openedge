// Custom fields (docs/modules/CUSTOM_FIELDS.md): an organization's own fields on its
// orders, lots, machines, articles, work orders… The definitions are the
// administrators'; the values are written by whoever may write the record,
// through the record's own API (its body's "custom") or the generic values
// routes below, and checked by internal/customfields either way.
package handlers

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// CustomFieldsHandler serves /api/custom-fields.
type CustomFieldsHandler struct {
	CF *customfields.Service
	// OnChange: a record's values changed through these routes (id 0: an
	// import changed many) — the namespace publishes the order again.
	OnChange func(org int, entity string, id int64)
	// CreateArticle makes the articles a CSV import names and the
	// organization has not got.
	CreateArticle func(org int, by string) customfields.Creator
}

// NewCustomFieldsHandler makes the handler.
func NewCustomFieldsHandler(cf *customfields.Service) *CustomFieldsHandler {
	return &CustomFieldsHandler{CF: cf}
}

// cfRole is the caller's role for custom fields: admin or user.
func cfRole(c *gin.Context) string {
	claims, _ := c.Get(middleware.UserKey)
	if m, ok := claims.(jwt.MapClaims); ok {
		if r, _ := m["role"].(string); r == customfields.RoleAdmin {
			return customfields.RoleAdmin
		}
	}
	return customfields.RoleUser
}

// cfActor is who writes values.
func cfActor(c *gin.Context) customfields.Actor {
	return customfields.Actor{Role: cfRole(c)}
}

// cfError answers an error of the custom fields engine; false when err is
// not one (the caller answers it).
func cfError(c *gin.Context, err error) bool {
	var fe customfields.Errors
	var de *customfields.DefinitionError
	var qe *customfields.QueryError
	var ce *customfields.ConflictError
	var me *customfields.ModuleOffError
	switch {
	case errors.As(err, &fe):
		c.JSON(http.StatusBadRequest, gin.H{"error": fe.Error(), "code": "custom_field_invalid", "fields": []customfields.FieldError(fe)})
	case errors.As(err, &de):
		c.JSON(http.StatusBadRequest, gin.H{"error": de.Msg})
	case errors.As(err, &qe):
		c.JSON(http.StatusBadRequest, gin.H{"error": qe.Msg})
	case errors.As(err, &ce):
		c.JSON(http.StatusConflict, gin.H{"error": ce.Msg})
	case errors.As(err, &me):
		c.JSON(http.StatusForbidden, gin.H{"error": me.Error(), "code": middleware.ModuleDisabledCode, "module": me.Module})
	case errors.Is(err, customfields.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	default:
		return false
	}
	return true
}

func cfFail(c *gin.Context, err error) {
	if !cfError(c, err) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}

// cfQuery reads a list's custom-field filters, sort and search.
func cfQuery(c *gin.Context, search string) customfields.Query {
	return customfields.ParseQuery(c.Request.URL.Query(), search)
}

func (h *CustomFieldsHandler) audit(c *gin.Context, action string, details map[string]interface{}) {
	audit.Log(c, h.CF.DB, audit.Entry{Action: action, Success: true, Details: details})
}

func (h *CustomFieldsHandler) org(c *gin.Context) (int, bool) { return mesOrg(c) }

// plantEntities are the entity types whose records are things of the plant,
// with the table that says where each is: an account limited to some areas has
// only those of its own. The others (orders, lots, work orders, …) are
// documents of the organization.
var plantEntities = map[string]string{customfields.Machine: "assets", customfields.CMMSAsset: "cmms_assets"}

// within reports whether the caller may see a record, and answers when not.
func (h *CustomFieldsHandler) within(c *gin.Context, entity string, id int64) bool {
	table, plant := plantEntities[entity]
	if !plant {
		return true
	}
	mine, err := plantscope.From(c).MaySee(c.Request.Context(), table, int(id))
	if err != nil {
		log.Printf("[CUSTOM FIELDS] %s %d: %v", entity, id, err)
		cfFail(c, err)
		return false
	}
	if !mine {
		cfFail(c, customfields.ErrNotFound)
	}
	return mine
}

// wholeEntity refuses a limited account a file of all the records of a type
// that is of the plant: its rows do not say where each is.
func wholeEntity(c *gin.Context, entity string) bool {
	if _, plant := plantEntities[entity]; plant && plantscope.From(c).Limited() {
		plantscope.RefuseWhole(c)
		return false
	}
	return true
}

// entityInfo is an entity type as the settings page lists it.
type entityInfo struct {
	customfields.Entity
	Enabled bool `json:"enabled"`
	Fields  int  `json:"fields"`
}

// Entities GET /api/custom-fields/entities — the entity types, with their
// states, whether their module is on, how many fields each has; the field
// types; the link targets.
func (h *CustomFieldsHandler) Entities(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	counts := map[string]int{}
	rows, err := h.CF.DB.QueryContext(ctx, `SELECT entity, COUNT(*) FROM custom_field_definitions WHERE org_id = $1 AND deleted_at IS NULL GROUP BY entity`, org)
	if err == nil {
		for rows.Next() {
			var e string
			var n int
			if rows.Scan(&e, &n) == nil {
				counts[e] = n
			}
		}
		_ = rows.Close()
	}
	out := []entityInfo{}
	all := customfields.Entities()
	for i := range all {
		e := &all[i]
		out = append(out, entityInfo{Entity: *e, Enabled: h.CF.EntityEnabled(ctx, org, e) == nil, Fields: counts[e.Key]})
	}
	c.JSON(http.StatusOK, gin.H{"entities": out, "types": customfields.Types, "link_targets": customfields.LinkTargets(),
		"limits": gin.H{"fields_per_entity": customfields.MaxFieldsPerEntity, "options": customfields.MaxOptions,
			"text": customfields.MaxTextLen, "long_text": customfields.MaxLongTextLen}})
}

// List GET /api/custom-fields/definitions?entity=&deleted=1 — an entity's
// fields in their order. Members get the fields their role sees (what the
// forms render); administrators every field, the deleted ones with
// deleted=1, and each field's usage.
func (h *CustomFieldsHandler) List(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	entity := c.Query("entity")
	role := cfRole(c)
	deleted := role == customfields.RoleAdmin && (c.Query("deleted") == "1" || c.Query("deleted") == "true")
	defs, err := h.CF.Definitions(c.Request.Context(), org, entity, deleted)
	if err != nil {
		cfFail(c, err)
		return
	}
	if role != customfields.RoleAdmin {
		var mine []customfields.Definition
		for i := range defs {
			if defs[i].VisibleTo(role) {
				mine = append(mine, defs[i])
			}
		}
		if mine == nil {
			mine = []customfields.Definition{}
		}
		c.JSON(http.StatusOK, gin.H{"fields": mine})
		return
	}
	usage, _ := h.CF.UsageByKey(c.Request.Context(), org, entity)
	c.JSON(http.StatusOK, gin.H{"fields": defs, "usage": usage})
}

// definitionBody is a definition as a client sends it, with the version it
// was read at (optional: refuses a change over somebody else's).
type definitionBody struct {
	customfields.Definition
	ExpectVersion int `json:"expect_version"`
}

// Create POST /api/custom-fields/definitions.
func (h *CustomFieldsHandler) Create(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var in definitionBody
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	d, err := h.CF.Create(c.Request.Context(), org, &in.Definition, mesUser(c))
	if err != nil {
		cfFail(c, err)
		return
	}
	h.audit(c, "custom_fields.create", map[string]interface{}{"field_id": d.ID, "entity": d.Entity, "key": d.Key, "type": d.Type})
	c.JSON(http.StatusCreated, d)
}

func defID(c *gin.Context) (int64, bool) { return idParam(c, "id") }

// Get GET /api/custom-fields/definitions/:id.
func (h *CustomFieldsHandler) Get(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	id, ok := defID(c)
	if !ok {
		return
	}
	d, err := h.CF.Get(c.Request.Context(), org, id)
	if err == nil && (d.DeletedAt != nil || !d.VisibleTo(cfRole(c))) && cfRole(c) != customfields.RoleAdmin {
		err = customfields.ErrNotFound
	}
	if err != nil {
		cfFail(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

// Update PUT /api/custom-fields/definitions/:id — the key never changes.
func (h *CustomFieldsHandler) Update(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	id, ok := defID(c)
	if !ok {
		return
	}
	var in definitionBody
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	d, err := h.CF.Update(c.Request.Context(), org, id, &in.Definition, in.ExpectVersion, mesUser(c))
	if err != nil {
		cfFail(c, err)
		return
	}
	h.audit(c, "custom_fields.update", map[string]interface{}{"field_id": d.ID, "entity": d.Entity, "key": d.Key, "version": d.Version})
	c.JSON(http.StatusOK, d)
}

// Delete DELETE /api/custom-fields/definitions/:id — a soft delete: the
// values stay on the records, hidden, until the field is restored.
func (h *CustomFieldsHandler) Delete(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	id, ok := defID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	n, _ := h.CF.Usage(ctx, org, id)
	if err := h.CF.Delete(ctx, org, id, mesUser(c)); err != nil {
		cfFail(c, err)
		return
	}
	h.audit(c, "custom_fields.delete", map[string]interface{}{"field_id": id, "records_with_values": n})
	c.JSON(http.StatusOK, gin.H{"deleted": id, "records_with_values": n})
}

// Restore POST /api/custom-fields/definitions/:id/restore.
func (h *CustomFieldsHandler) Restore(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	id, ok := defID(c)
	if !ok {
		return
	}
	d, err := h.CF.Restore(c.Request.Context(), org, id, mesUser(c))
	if err != nil {
		cfFail(c, err)
		return
	}
	h.audit(c, "custom_fields.restore", map[string]interface{}{"field_id": id, "entity": d.Entity, "key": d.Key})
	c.JSON(http.StatusOK, d)
}

// Usage GET /api/custom-fields/definitions/:id/usage — how many records
// have a value: what a deletion would hide.
func (h *CustomFieldsHandler) Usage(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	id, ok := defID(c)
	if !ok {
		return
	}
	n, err := h.CF.Usage(c.Request.Context(), org, id)
	if err != nil {
		cfFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "records": n})
}

// History GET /api/custom-fields/definitions/:id/history — every version.
func (h *CustomFieldsHandler) History(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	id, ok := defID(c)
	if !ok {
		return
	}
	list, err := h.CF.History(c.Request.Context(), org, id)
	if err != nil {
		cfFail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// Reorder PUT /api/custom-fields/order {"entity": "…", "ids": [3, 1, 2]}.
func (h *CustomFieldsHandler) Reorder(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var in struct {
		Entity string  `json:"entity"`
		IDs    []int64 `json:"ids"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	defs, err := h.CF.Reorder(c.Request.Context(), org, in.Entity, in.IDs)
	if err != nil {
		cfFail(c, err)
		return
	}
	h.audit(c, "custom_fields.reorder", map[string]interface{}{"entity": in.Entity, "ids": in.IDs})
	c.JSON(http.StatusOK, gin.H{"fields": defs})
}

// Presets GET /api/custom-fields/presets — the starting sets.
func (h *CustomFieldsHandler) Presets(c *gin.Context) {
	c.JSON(http.StatusOK, customfields.Presets)
}

// ApplyPreset POST /api/custom-fields/presets/:key — adds the preset's
// fields the organization has not got (never overwrites one).
func (h *CustomFieldsHandler) ApplyPreset(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	res, err := h.CF.ApplyPreset(c.Request.Context(), org, c.Param("key"), mesUser(c))
	if err != nil {
		cfFail(c, err)
		return
	}
	h.audit(c, "custom_fields.preset", map[string]interface{}{"preset": c.Param("key"), "created": len(res.Created), "skipped": res.Skipped})
	c.JSON(http.StatusOK, res)
}

// Lookup GET /api/custom-fields/lookup?entity=lot&q=&ids=1,2 — records a
// link field can point at: the picker (q) and the labels of values (ids).
func (h *CustomFieldsHandler) Lookup(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var ids []int64
	for _, s := range strings.Split(c.Query("ids"), ",") {
		if n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil && n > 0 {
			ids = append(ids, n)
		}
	}
	within := "TRUE"
	if c.Query("entity") == customfields.Machine {
		within = plantscope.From(c).Row("area_id", "", "state_tag_id")
	}
	list, err := h.CF.LinkLookup(c.Request.Context(), org, c.Query("entity"), c.Query("q"), ids, within)
	if err != nil {
		cfFail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// GetValues GET /api/custom-fields/values/:entity/:id — a record's values
// the caller sees, with its state (what locks a field).
func (h *CustomFieldsHandler) GetValues(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if !h.within(c, c.Param("entity"), id) {
		return
	}
	vals, state, err := h.CF.Values(c.Request.Context(), org, c.Param("entity"), cfRole(c), id)
	if err != nil {
		cfFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"entity": c.Param("entity"), "id": id, "state": state, "custom": vals})
}

// SetValues PUT /api/custom-fields/values/:entity/:id {"custom": {…}} —
// changes the fields given (null clears one): the operator panel, the CLI,
// MCP. Any member of the organization; each field says who may change it
// and in which states it is locked.
func (h *CustomFieldsHandler) SetValues(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in struct {
		Custom map[string]interface{} `json:"custom"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Custom == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": `invalid body: {"custom": {"key": value}}`})
		return
	}
	entity := c.Param("entity")
	if !h.within(c, entity, id) {
		return
	}
	vals, err := h.CF.Set(c.Request.Context(), org, entity, cfActor(c), id, in.Custom)
	if err != nil {
		cfFail(c, err)
		return
	}
	keys := make([]string, 0, len(in.Custom))
	for k := range in.Custom {
		keys = append(keys, k)
	}
	h.audit(c, "custom_fields.values.set", map[string]interface{}{"entity": entity, "record_id": id, "keys": keys})
	if h.OnChange != nil {
		h.OnChange(org, entity, id)
	}
	c.JSON(http.StatusOK, gin.H{"entity": entity, "id": id, "custom": vals})
}

// Export GET /api/custom-fields/export/:entity?lang=it&cf.…= — the records
// with their code and the values the caller sees, as a CSV (";").
func (h *CustomFieldsHandler) Export(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	entity := c.Param("entity")
	if !wholeEntity(c, entity) {
		return
	}
	lang := c.DefaultQuery("lang", "it")
	// Streamed as it is read (up to the export's cap of records), not
	// built whole in memory first: tens of thousands of orders are MBs.
	// What fails before the first byte is an error answer; after it, the
	// file is cut short and the log says why.
	name := fmt.Sprintf("%s-%s.csv", strings.ReplaceAll(entity, "_", "-"), time.Now().Format("20060102"))
	w := &lazyCSV{c: c, name: name}
	n, err := h.CF.ExportCSV(c.Request.Context(), org, entity, cfRole(c), lang, cfQuery(c, c.Query("q")), w)
	if err != nil {
		if !w.started {
			cfFail(c, err)
			return
		}
		log.Printf("[CUSTOM FIELDS] export of %s cut short: %v", entity, err)
	}
	if !w.started {
		w.start()
	}
	h.audit(c, "custom_fields.export", map[string]interface{}{"entity": entity, "records": n})
}

// Import POST /api/custom-fields/import/:entity — a CSV (the body or the
// multipart field "file") sets the records' values: a column "id" or the
// code names each record, the other columns are fields by key or label.
// Articles named by a code the organization has not got are created.
func (h *CustomFieldsHandler) Import(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	entity := c.Param("entity")
	if !wholeEntity(c, entity) {
		return
	}
	body, err := csvBody(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var create customfields.Creator
	if entity == customfields.Article && h.CreateArticle != nil {
		create = h.CreateArticle(org, mesUser(c))
	}
	res, err := h.CF.ImportCSV(c.Request.Context(), org, entity, cfActor(c), bytes.NewReader(body), create)
	if err != nil {
		cfFail(c, err)
		return
	}
	h.audit(c, "custom_fields.import", map[string]interface{}{"entity": entity, "updated": res.Updated, "created": res.Created,
		"errors": len(res.Errors)})
	if h.OnChange != nil && res.Updated+res.Created > 0 {
		h.OnChange(org, entity, 0)
	}
	c.JSON(http.StatusOK, res)
}

// csvBody reads a CSV upload: the multipart field "file", or the body.
func csvBody(c *gin.Context) ([]byte, error) {
	if fh, err := c.FormFile("file"); err == nil {
		if fh.Size > 32<<20 {
			return nil, fmt.Errorf("the file is larger than 32 MB")
		}
		f, err := fh.Open()
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		var buf bytes.Buffer
		if _, err := buf.ReadFrom(f); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(http.MaxBytesReader(c.Writer, c.Request.Body, 32<<20)); err != nil {
		return nil, fmt.Errorf("the file is larger than 32 MB")
	}
	if buf.Len() == 0 {
		return nil, fmt.Errorf("no CSV: send it as the body or as the multipart field \"file\"")
	}
	return buf.Bytes(), nil
}

// lazyCSV writes a CSV download to the response, its headers sent with the
// first byte (so an error before it can still be an error answer).
type lazyCSV struct {
	c       *gin.Context
	name    string
	started bool
}

func (w *lazyCSV) start() {
	w.started = true
	w.c.Header("Content-Disposition", `attachment; filename="`+url.PathEscape(w.name)+`"`)
	w.c.Header("Content-Type", "text/csv; charset=utf-8")
	w.c.Status(http.StatusOK)
}

func (w *lazyCSV) Write(p []byte) (int, error) {
	if !w.started {
		w.start()
	}
	return w.c.Writer.Write(p)
}
