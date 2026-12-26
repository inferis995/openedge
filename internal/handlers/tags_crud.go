package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/pagecursor"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
	"github.com/ralph/industrial-edge-middleware/internal/tagaddr"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

// maxTagBody bounds a request about tags: a bulk change names thousands.
const maxTagBody = 4 << 20

// tagInScope reads a tag the caller may see, and its organization. It writes
// the error response itself. A tag of another organization is answered as one
// that does not exist.
func (h *TagsHandler) tagInScope(c *gin.Context, id int) (*models.Tag, int, bool) {
	filter := middleware.GetOrgFilterForQuery(c)
	if filter == nil && !middleware.IsGlobalAdmin(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return nil, 0, false
	}
	var t models.Tag
	var org int
	err := models.ScanTag(h.db.QueryRowContext(c.Request.Context(), `SELECT `+models.TagColumns("t")+`, s.org_id
		FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE t.id = $1 AND ($2::int IS NULL OR s.org_id = $2)`, id, filter), &t, &org)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Tag not found"})
		return nil, 0, false
	}
	if err != nil {
		log.Printf("[API] reading tag %d: %v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read the tag"})
		return nil, 0, false
	}
	return &t, org, true
}

// tagParam is tagInScope for the tag named in the path.
func (h *TagsHandler) tagParam(c *gin.Context) (*models.Tag, int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid tag ID"})
		return nil, 0, false
	}
	return h.tagInScope(c, id)
}

// tagError answers for an error of internal/tagstore.
func tagError(c *gin.Context, err error) {
	var inv tagstore.InvalidError
	switch {
	case heldBack(c, err):
	case errors.As(err, &inv):
		out := gin.H{"error": inv.Error()}
		if e := models.AsFieldError(err); e != nil {
			out["code"], out["field"] = e.Code, e.Field
			if e.Min != nil {
				out["min"] = *e.Min
			}
			if e.Max != nil {
				out["max"] = *e.Max
			}
		}
		c.JSON(http.StatusBadRequest, out)
	case errors.Is(err, tagstore.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Tag not found"})
	case errors.Is(err, tagstore.ErrChanged):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "tag_changed"})
	default:
		log.Printf("[API] tags: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save the tag"})
	}
}

// heldBack answers 409 when err is the database's refusal to delete a tag whose
// history is under a legal hold.
func heldBack(c *gin.Context, err error) bool {
	var refusal *pq.Error
	if !errors.As(err, &refusal) || refusal.Code != db.LegalHoldCode {
		return false
	}
	c.JSON(http.StatusConflict, gin.H{"error": refusal.Message, "code": "legal_hold", "hold": refusal.Detail})
	return true
}

// signedTx begins a transaction whose changes to the tags carry the caller's
// name in the tags' history.
func (h *TagsHandler) signedTx(c *gin.Context) (*sql.Tx, error) { return signedTx(c, h.db) }

func signedTx(c *gin.Context, db *sql.DB) (*sql.Tx, error) {
	tx, err := db.BeginTx(c.Request.Context(), nil)
	if err != nil {
		return nil, err
	}
	user, _ := middleware.GetUsername(c)
	if err := tagstore.As(c.Request.Context(), tx, user, changeSource(c)); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}

// changeSource names the program a change comes through, for the history: the
// CLI and the MCP server say who they are in the User-Agent.
func changeSource(c *gin.Context) string {
	switch ua := strings.ToLower(c.Request.UserAgent()); {
	case strings.HasPrefix(ua, "openedge-mcp"):
		return "mcp"
	case strings.HasPrefix(ua, "openedge-cli"):
		return "cli"
	case strings.Contains(ua, "mozilla"):
		return "web"
	}
	return "api"
}

// reloadGateways tells the drivers to read their configuration again. The tags
// are saved whether or not the message goes out: the driver also looks by
// itself (internal/configwatch).
func (h *TagsHandler) reloadGateways(ids ...int) {
	if h.mqttClient == nil {
		return
	}
	seen := map[int]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if err := h.mqttClient.Publish(fmt.Sprintf("sys/command/reload/%d", id), "reload"); err != nil {
			log.Printf("[API] tags saved, but gateway %d was not told to reload: %v", id, err)
		}
	}
}

func tagBody(c *gin.Context) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxTagBody))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "cannot read the request: " + err.Error()})
		return nil, false
	}
	return body, true
}

// Create handles POST /api/tags
// @Summary Create a tag
// @Description Create a tag. gateway_id, code, alias and data_type are required; every other field of a tag may be given. A field no tag has is refused.
// @Tags tags
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param request body models.Tag true "The tag"
// @Success 201 {object} models.Tag
// @Failure 400 {object} map[string]string "Invalid request"
// @Failure 403 {object} map[string]string "Forbidden"
// @Failure 404 {object} map[string]string "Gateway not found"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/tags [post]
func (h *TagsHandler) Create(c *gin.Context) {
	body, ok := tagBody(c)
	if !ok {
		return
	}
	tag := models.NewTag(0, "", "", "")
	if _, err := tagstore.Merge(&tag, body); err != nil {
		tagError(c, err)
		return
	}
	if tag.GatewayID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "gateway_id is required"})
		return
	}
	if _, ok := h.gatewayInScope(c, tag.GatewayID); !ok {
		return
	}
	tx, err := h.signedTx(c)
	if err != nil {
		tagError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	if err := tagaddr.CheckTag(c.Request.Context(), tx, &tag); err != nil {
		tagError(c, err)
		return
	}
	if err := tagstore.Insert(c.Request.Context(), tx, &tag); err != nil {
		tagError(c, err)
		return
	}
	if err := tx.Commit(); err != nil {
		tagError(c, err)
		return
	}
	h.reloadGateways(tag.GatewayID)
	c.JSON(http.StatusCreated, tag)
}

// List handles GET /api/tags
// @Summary List tags
// @Description List the organization's tags, or those of a gateway or an area. q searches in the name, the address and the description. With limit the answer is one page and the X-Total-Count header says how many there are.
// @Tags tags
// @Accept json
// @Produce json
// @Param X-Organization-ID header int false "Organization ID (optional for global admin)"
// @Param gateway_id query int false "Gateway ID"
// @Param area_id query int false "Area ID"
// @Param q query string false "Text to search for"
// @Param data_type query string false "Data type"
// @Param driver_type query string false "Driver of the gateway"
// @Param enabled query bool false "Only the tags read (true) or switched off (false)"
// @Param forced query bool false "Only the tags with a forced value"
// @Param historize query bool false "Only the tags with a history"
// @Param alarms query bool false "Only the tags with alarms configured"
// @Param in_alarm query bool false "Only the tags in alarm now"
// @Param sort query string false "alias or code, with a - in front for the other way round; without it, the order given to the tags"
// @Param limit query int false "Page size (at most 1000)"
// @Param offset query int false "How many to skip"
// @Success 200 {array} models.Tag
// @Failure 400 {object} map[string]string "Invalid request"
// @Failure 403 {object} map[string]string "Forbidden"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/tags [get]
//
//nolint:gocyclo // one filter after the other
func (h *TagsHandler) List(c *gin.Context) {
	ctx := c.Request.Context()
	from := `JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE ` +
		plantscope.From(c).Areas("g.area_id")
	var args []interface{}
	where := func(cond string, v interface{}) {
		args = append(args, v)
		from += " AND " + strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args)))
	}
	if org := middleware.GetOrgFilterForQuery(c); org != nil {
		where("s.org_id = ?", *org)
	} else if !middleware.IsGlobalAdmin(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}
	bad := func(name string) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid " + name + " parameter"})
	}
	if v := c.Query("gateway_id"); v != "" {
		id, err := strconv.Atoi(v)
		if err != nil {
			bad("gateway_id")
			return
		}
		if _, ok := h.gatewayInScope(c, id); !ok {
			return
		}
		where("t.gateway_id = ?", id)
	}
	if v := c.Query("area_id"); v != "" {
		id, err := strconv.Atoi(v)
		if err != nil {
			bad("area_id")
			return
		}
		where("g.area_id = ?", id)
	}
	if v := strings.TrimSpace(c.Query("q")); v != "" {
		where(`(t.alias ILIKE ? OR t.code ILIKE ? OR t.description ILIKE ?)`, "%"+likeEscape(v)+"%")
	}
	if v := c.Query("data_type"); v != "" {
		dt, ok := models.ParseDataType(v)
		if !ok {
			bad("data_type")
			return
		}
		where("t.data_type = ?", dt.Name)
	}
	if v := c.Query("driver_type"); v != "" {
		where("g.driver_type = ?", v)
	}
	for name, cond := range map[string]string{"enabled": "t.enabled = ?", "historize": "t.historize = ?",
		"forced":   "(t.forced_value IS NOT NULL AND (t.forced_until IS NULL OR t.forced_until > now())) = ?",
		"alarms":   "EXISTS (SELECT 1 FROM alarm_definitions d WHERE d.tag_id = t.id) = ?",
		"in_alarm": "EXISTS (SELECT 1 FROM alarm_events e WHERE e.tag_id = t.id AND e.status IN ('ACTIVE','ACKNOWLEDGED')) = ?"} {
		if v := c.Query(name); v != "" {
			b, err := strconv.ParseBool(v)
			if err != nil {
				bad(name)
				return
			}
			where(cond, b)
		}
	}

	order, ok := map[string]string{"": "t.sort_order", "alias": "lower(t.alias)", "-alias": "lower(t.alias) DESC",
		"code": "lower(t.code)", "-code": "lower(t.code) DESC"}[c.Query("sort")]
	if !ok {
		bad("sort")
		return
	}

	page := ""
	if v := c.Query("limit"); v != "" {
		limit, err := strconv.Atoi(v)
		if err != nil || limit < 1 || limit > 1000 {
			bad("limit")
			return
		}
		offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
		if err != nil || offset < 0 {
			bad("offset")
			return
		}
		var total int
		if err := h.db.QueryRowContext(ctx, `SELECT count(*) FROM tags t `+from, args...).Scan(&total); err != nil {
			log.Printf("[API] counting tags: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query tags"})
			return
		}
		c.Header(pagecursor.TotalHeader, strconv.Itoa(total))
		page = fmt.Sprintf(" LIMIT %d OFFSET %d", limit, offset)
	}
	tags, err := tagstore.List(ctx, h.db, from+` ORDER BY `+order+`, t.id`+page, args...)
	if err != nil {
		log.Printf("[API] listing tags: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query tags"})
		return
	}
	c.JSON(http.StatusOK, tags)
}

// likeEscape makes a text match itself in a LIKE.
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// Get handles GET /api/tags/{id}
// @Summary Get a tag
// @Description Get a single tag by ID
// @Tags tags
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Tag ID"
// @Success 200 {object} models.Tag
// @Failure 404 {object} map[string]string "Tag not found"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/tags/{id} [get]
func (h *TagsHandler) Get(c *gin.Context) {
	if tag, _, ok := h.tagParam(c); ok {
		c.JSON(http.StatusOK, tag)
	}
}

// Update handles PUT /api/tags/{id}
// @Summary Update a tag
// @Description Change the fields given, leave the others. A field no tag has is refused. With rev (the revision the change was made on) the answer is 409 when somebody else changed the tag in the meantime.
// @Tags tags
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Tag ID"
// @Param request body models.Tag true "The fields to change"
// @Success 200 {object} models.Tag
// @Failure 400 {object} map[string]string "Invalid request"
// @Failure 404 {object} map[string]string "Tag not found"
// @Failure 409 {object} map[string]string "Somebody else changed the tag"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/tags/{id} [put]
func (h *TagsHandler) Update(c *gin.Context) {
	tag, _, ok := h.tagParam(c)
	if !ok {
		return
	}
	body, ok := tagBody(c)
	if !ok {
		return
	}
	tags, ok := h.change(c, []int{tag.ID}, body)
	if ok {
		c.JSON(http.StatusOK, tags[0])
	}
}

// change applies the same fields to tags the caller may change, all of them or
// none. It writes the error response itself.
func (h *TagsHandler) change(c *gin.Context, ids []int, body []byte) ([]*models.Tag, bool) {
	ctx := c.Request.Context()
	tx, err := h.signedTx(c)
	if err != nil {
		tagError(c, err)
		return nil, false
	}
	defer func() { _ = tx.Rollback() }()
	out := make([]*models.Tag, 0, len(ids))
	var gateways []int
	for _, id := range ids {
		old, err := tagstore.GetForUpdate(ctx, tx, id)
		if err != nil {
			tagError(c, err)
			return nil, false
		}
		t := *old
		rev, err := tagstore.Merge(&t, body)
		if err == nil && rev != 0 && rev != old.Rev {
			err = tagstore.ErrChanged
		}
		if err == nil && t.GatewayID != old.GatewayID {
			err = tagstore.InvalidError{Err: errors.New("a tag stays on its gateway: create it on the other one")}
		}
		if err == nil && tagaddr.Moved(old, &t) {
			err = tagaddr.CheckTag(ctx, tx, &t)
		}
		if err == nil {
			err = tagstore.Update(ctx, tx, old, &t)
		}
		if err != nil {
			var inv tagstore.InvalidError
			if len(ids) > 1 && errors.As(err, &inv) {
				err = tagstore.InvalidError{Err: fmt.Errorf("%s: %w", old.Alias, inv.Err)}
			}
			tagError(c, err)
			return nil, false
		}
		out, gateways = append(out, &t), append(gateways, t.GatewayID)
	}
	if err := tx.Commit(); err != nil {
		tagError(c, err)
		return nil, false
	}
	h.reloadGateways(gateways...)
	return out, true
}

// BulkTagRequest changes many tags at once.
type BulkTagRequest struct {
	// IDs are the tags to change.
	IDs []int `json:"ids" binding:"required"`
	// Set is the fields to change, as in PUT /api/tags/{id}.
	Set json.RawMessage `json:"set" binding:"required" swaggertype:"object"`
}

// maxBulkTags bounds one bulk change.
const maxBulkTags = 5000

// BulkUpdate handles PUT /api/tags/bulk
// @Summary Change many tags at once
// @Description Give the same fields to many tags: all of them are changed, or none is.
// @Tags tags
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param request body BulkTagRequest true "The tags and the fields"
// @Success 200 {object} map[string]int
// @Failure 400 {object} map[string]string "Invalid request"
// @Failure 404 {object} map[string]interface{} "Some tags are not there, listed in missing: none was changed"
// @Router /api/tags/bulk [put]
func (h *TagsHandler) BulkUpdate(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxTagBody)
	var req BulkTagRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(req.Set, &fields) != nil || len(fields) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "set must have the fields to change"})
		return
	}
	for _, one := range []string{"alias", "code", "rev"} {
		if _, ok := fields[one]; ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": one + " belongs to one tag: it cannot be changed in bulk"})
			return
		}
	}
	list, ok := h.tagsInScope(c, req.IDs)
	if !ok {
		return
	}
	var missing []int
	for _, id := range req.IDs {
		if _, there := slices.BinarySearch(list, id); !there {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": fmt.Sprintf("Tags %v not found: none was changed", missing), "missing": missing})
		return
	}
	tags, ok := h.change(c, list, req.Set)
	if !ok {
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: "tag.bulk_update", Success: true,
		Details: map[string]interface{}{"tags": len(tags), "tag_ids": list, "set": req.Set}})
	c.JSON(http.StatusOK, gin.H{"updated": len(tags)})
}

// tagsInScope is tagInScope for the tags a bulk request names: the ids of the
// ones there are, each once. One the caller may not see is left out as one that
// does not exist.
func (h *TagsHandler) tagsInScope(c *gin.Context, asked []int) ([]int, bool) {
	if len(asked) == 0 || len(asked) > maxBulkTags {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("ids must name between 1 and %d tags", maxBulkTags)})
		return nil, false
	}
	filter := middleware.GetOrgFilterForQuery(c)
	if filter == nil && !middleware.IsGlobalAdmin(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return nil, false
	}
	var ids []int64
	if err := h.db.QueryRowContext(c.Request.Context(), `SELECT COALESCE(array_agg(t.id ORDER BY t.id), '{}')
		FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE t.id = ANY($1) AND ($2::int IS NULL OR s.org_id = $2)`, pq.Array(asked), filter).Scan(pq.Array(&ids)); err != nil {
		tagError(c, err)
		return nil, false
	}
	list := make([]int, len(ids))
	for i, id := range ids {
		list[i] = int(id)
	}
	return list, true
}

// BulkDeleteRequest deletes many tags at once.
type BulkDeleteRequest struct {
	// IDs are the tags to delete.
	IDs []int `json:"ids" binding:"required"`
	// Force deletes the tags that something uses too.
	Force bool `json:"force"`
}

// BulkDelete handles POST /api/tags/bulk-delete
// @Summary Delete many tags at once
// @Description Delete tags with their history, in one go. The tags that something uses (a synoptic, an alarm, a recipe…) stay and are listed in in_use with what uses them, unless force is true; a calculated tag deleted together with its inputs does not keep them. The tags whose history is under a legal hold always stay, listed in held. One that is no longer there is in none of the three.
// @Tags tags
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param request body BulkDeleteRequest true "The tags"
// @Success 200 {object} tagstore.Removal
// @Failure 400 {object} map[string]string "Invalid request"
// @Router /api/tags/bulk-delete [post]
func (h *TagsHandler) BulkDelete(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxTagBody)
	var req BulkDeleteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	list, ok := h.tagsInScope(c, req.IDs)
	if !ok {
		return
	}
	tx, err := h.signedTx(c)
	if err != nil {
		tagError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	out, err := tagstore.Delete(c.Request.Context(), tx, list, req.Force)
	for i := 0; err == nil && i < len(out.InUse); i++ {
		out.InUse[i].Uses, err = usesFor(c.Request.Context(), plantscope.From(c), out.InUse[i].Uses)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		tagError(c, err)
		return
	}
	if len(out.Deleted) > 0 {
		h.reloadGateways(out.Gateways...)
		audit.Log(c, h.db, audit.Entry{Action: "tag.bulk_delete", Success: true,
			Details: map[string]interface{}{"tags": len(out.Deleted), "tag_ids": out.Deleted, "force": req.Force}})
	}
	c.JSON(http.StatusOK, out)
}

// Delete handles DELETE /api/tags/{id}
// @Summary Delete a tag
// @Description Delete a tag with its history. When something still uses it (a synoptic, an alarm, a recipe…) the answer is 409 with the list, unless force=true.
// @Tags tags
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Tag ID"
// @Param force query bool false "Delete it even if it is used"
// @Success 204 "Tag deleted"
// @Failure 404 {object} map[string]string "Tag not found"
// @Failure 409 {object} map[string]interface{} "The tag is used (tag_in_use: used_by lists where), or its history is under a legal hold (legal_hold)"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/tags/{id} [delete]
func (h *TagsHandler) Delete(c *gin.Context) {
	tag, _, ok := h.tagParam(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if c.Query("force") != "true" {
		uses, err := tagstore.Usage(ctx, h.db, tag.ID)
		if err != nil {
			tagError(c, err)
			return
		}
		if uses, err = usesFor(ctx, plantscope.From(c), uses); err != nil {
			tagError(c, err)
			return
		}
		if len(uses) > 0 {
			c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("%q is used in %d places: delete it with force=true to go ahead", tag.Alias, len(uses)),
				"code": "tag_in_use", "used_by": uses})
			return
		}
	}
	tx, err := h.signedTx(c)
	if err != nil {
		tagError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	// The tag's retained topics on the Unified Namespace (value, metadata)
	// are cleared by core-api's namespace sync, which runs after every change
	// and knows every topic it published (internal/uns).
	if _, err = tx.ExecContext(ctx, "DELETE FROM tags WHERE id = $1", tag.ID); err == nil {
		err = tx.Commit()
	}
	if err != nil {
		if !heldBack(c, err) {
			log.Printf("[API] deleting tag %d: %v", tag.ID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete tag"})
		}
		return
	}
	h.reloadGateways(tag.GatewayID)
	c.Status(http.StatusNoContent)
}

// Usage handles GET /api/tags/{id}/usage
// @Summary Where a tag is used
// @Description The synoptics, alarms, recipes, sequences, rules, calculated tags, OEE and energy settings that name a tag
// @Tags tags
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Tag ID"
// @Success 200 {array} tagstore.Use
// @Failure 404 {object} map[string]string "Tag not found"
// @Router /api/tags/{id}/usage [get]
func (h *TagsHandler) Usage(c *gin.Context) {
	tag, _, ok := h.tagParam(c)
	if !ok {
		return
	}
	uses, err := tagstore.Usage(c.Request.Context(), h.db, tag.ID)
	if err == nil {
		uses, err = usesFor(c.Request.Context(), plantscope.From(c), uses)
	}
	if err != nil {
		tagError(c, err)
		return
	}
	c.JSON(http.StatusOK, uses)
}

// useTables says where to look a use up, for an account limited to a part of
// the plant, when it is not called as its table (plantscope.Documents).
var useTables = map[string]string{
	"calculated_tag": "tags", "schedule": "automation_schedules", "scene": "automation_scenes",
	"interlock": "interlocks", "sequence": "sequences", "kpi": "custom_kpis", "alarm": "alarm_definitions",
	"diagnosis": "fdd_equipment", "space": "occupancy_spaces", "batch_unit": "assets", "batch_recipe": "batch_recipes", "machine": "assets",
}

// usesFor is what an account is told of the uses of a tag: all of them, for
// that is what stops working, but which ones only of those it may open.
func usesFor(ctx context.Context, sc *plantscope.Scope, uses []tagstore.Use) ([]tagstore.Use, error) {
	if !sc.Limited() {
		return uses, nil
	}
	out := make([]tagstore.Use, len(uses))
	for i, u := range uses {
		out[i] = u
		table := useTables[u.Kind]
		if table == "" {
			table = u.Kind
		}
		// A drawing and a recipe that are also about elsewhere may be opened
		// (plantscope.Route.Partly), and this tag is in them; a legal hold is
		// named to whoever cannot delete the tag for it.
		mine := u.Kind == "synoptic" || u.Kind == "recipe" || u.Kind == "legal_hold"
		if !mine && (table == "tags" || plantscope.Documents[table] != "") {
			var err error
			if mine, err = sc.MaySee(ctx, table, int(u.ID)); err != nil {
				return nil, err
			}
		}
		if !mine {
			out[i] = tagstore.Use{Kind: u.Kind}
		}
	}
	return out, nil
}

// Revisions handles GET /api/tags/{id}/revisions
// @Summary The history of a tag's configuration
// @Description Who changed what, when and through what, the newest first
// @Tags tags
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Tag ID"
// @Param limit query int false "How many (default 50, at most 500)"
// @Success 200 {array} tagstore.Revision
// @Failure 404 {object} map[string]string "Tag not found"
// @Router /api/tags/{id}/revisions [get]
func (h *TagsHandler) Revisions(c *gin.Context) {
	tag, _, ok := h.tagParam(c)
	if !ok {
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if err != nil || limit < 1 || limit > 500 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid limit parameter"})
		return
	}
	revs, err := tagstore.Revisions(c.Request.Context(), h.db, tag.ID, limit)
	if err != nil {
		tagError(c, err)
		return
	}
	c.JSON(http.StatusOK, revs)
}

// Restore handles POST /api/tags/{id}/revisions/{rev}/restore
// @Summary Go back to an earlier configuration of a tag
// @Tags tags
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Tag ID"
// @Param rev path int true "The revision to go back to"
// @Success 200 {object} models.Tag
// @Failure 404 {object} map[string]string "Tag or revision not found"
// @Router /api/tags/{id}/revisions/{rev}/restore [post]
func (h *TagsHandler) Restore(c *gin.Context) {
	tag, _, ok := h.tagParam(c)
	if !ok {
		return
	}
	rev, err := strconv.Atoi(c.Param("rev"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid revision"})
		return
	}
	tx, err := h.signedTx(c)
	if err != nil {
		tagError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	restored, err := tagstore.Restore(c.Request.Context(), tx, tag.ID, rev, func(now, then *models.Tag) error {
		if !tagaddr.Moved(now, then) {
			return nil
		}
		return tagaddr.CheckTag(c.Request.Context(), tx, then)
	})
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		tagError(c, err)
		return
	}
	h.reloadGateways(tag.GatewayID)
	c.JSON(http.StatusOK, restored)
}

// ForceTagRequest puts a value in place of the device's.
type ForceTagRequest struct {
	// Value, in engineering units.
	Value interface{} `json:"value"`
	// Reason is why, for whoever sees the forced value.
	Reason string `json:"reason"`
	// Minutes until the device's value comes back by itself; 0: until
	// somebody lifts it.
	Minutes int `json:"minutes"`
}

// maxForceMinutes is how long a force with an end can last: one year.
const maxForceMinutes = 366 * 24 * 60

// Force handles PUT /api/tags/{id}/force
// @Summary Force a tag's value
// @Description Put a value in place of what the device says, for a sensor under maintenance. The value is published as good, with the reason "manual"; the device is not written.
// @Tags tags
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Tag ID"
// @Param request body ForceTagRequest true "The value and why"
// @Success 200 {object} models.Tag
// @Failure 400 {object} map[string]string "Invalid request"
// @Failure 404 {object} map[string]string "Tag not found"
// @Router /api/tags/{id}/force [put]
func (h *TagsHandler) Force(c *gin.Context) {
	tag, _, ok := h.tagParam(c)
	if !ok {
		return
	}
	var req ForceTagRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	switch {
	case req.Value == nil:
		c.JSON(http.StatusBadRequest, gin.H{"error": "value is required"})
		return
	case req.Reason == "" || len(req.Reason) > 500:
		c.JSON(http.StatusBadRequest, gin.H{"error": "say why the value is forced, in at most 500 characters (reason)"})
		return
	case req.Minutes < 0 || req.Minutes > maxForceMinutes:
		c.JSON(http.StatusBadRequest, gin.H{"error": "minutes must be between 0 (no end) and one year"})
		return
	}
	text, err := models.ForcedText(req.Value, tag)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	user, _ := middleware.GetUsername(c)
	now := time.Now()
	var until interface{}
	if req.Minutes > 0 {
		until = now.Add(time.Duration(req.Minutes) * time.Minute)
	}
	h.setForce(c, tag, "tag.force", map[string]interface{}{"value": text, "reason": req.Reason, "minutes": req.Minutes},
		`forced_value = $2, forced_until = $3, forced_by = $4, forced_reason = $5, forced_at = $6`, text, until, user, req.Reason, now)
}

// Unforce handles DELETE /api/tags/{id}/force
// @Summary Give a tag back the device's value
// @Tags tags
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Tag ID"
// @Success 200 {object} models.Tag
// @Failure 404 {object} map[string]string "Tag not found"
// @Router /api/tags/{id}/force [delete]
func (h *TagsHandler) Unforce(c *gin.Context) {
	if tag, _, ok := h.tagParam(c); ok {
		h.setForce(c, tag, "tag.unforce", map[string]interface{}{},
			`forced_value = NULL, forced_until = NULL, forced_by = '', forced_reason = '', forced_at = NULL`)
	}
}

func (h *TagsHandler) setForce(c *gin.Context, tag *models.Tag, action string, details map[string]interface{}, set string, args ...interface{}) {
	tx, err := h.signedTx(c)
	if err != nil {
		tagError(c, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	// #nosec G202 -- set is one of the two constants above.
	err = models.ScanTag(tx.QueryRowContext(c.Request.Context(), `UPDATE tags SET `+set+` WHERE id = $1 RETURNING `+models.TagColumns(""),
		append([]interface{}{tag.ID}, args...)...), tag)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		tagError(c, err)
		return
	}
	h.reloadGateways(tag.GatewayID)
	details["tag_id"], details["alias"] = tag.ID, tag.Alias
	audit.Log(c, h.db, audit.Entry{Action: action, Success: true, Details: details})
	c.JSON(http.StatusOK, tag)
}
