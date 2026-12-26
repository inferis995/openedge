package handlers

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// TrendViewsHandler keeps named trend views per organization: the pens,
// window, aggregation, comparison and axes of a trend, as the query string
// the page already keeps in its address. Anyone in the organization can save
// and open them; changing or deleting one is for its author or an admin.
type TrendViewsHandler struct {
	db    *sql.DB
	store *history.Store
}

func NewTrendViewsHandler(db *sql.DB) *TrendViewsHandler {
	return &TrendViewsHandler{db: db, store: history.New(db)}
}

type TrendView struct {
	ID        int       `json:"id"`
	Name      string    `json:"name"`
	Query     string    `json:"query"`
	CreatedBy *int      `json:"created_by,omitempty"`
	Author    string    `json:"author,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// maxTrendViewQuery is what the table takes.
const maxTrendViewQuery = 4096

// trendViewKeys are the parameters a trend view may carry (see the web UI's
// lib/trendView.ts). Anything else is refused rather than stored.
var trendViewKeys = map[string]bool{
	"pens": true, "range": true, "from": true, "to": true,
	"live": true, "cmp": true, "y": true, "lay": true, "fc": true, "show": true, "tab": true, "xy": true,
}

// trendViewTags are the tags of a view's pens: "12~c1.h,15" names 12 and 15.
func trendViewTags(q string) []int {
	vals, _ := url.ParseQuery(q)
	var out []int
	for _, pen := range strings.Split(vals.Get("pens"), ",") {
		n := 0
		for n < len(pen) && pen[n] >= '0' && pen[n] <= '9' {
			n++
		}
		if id, err := strconv.Atoi(pen[:n]); err == nil {
			out = append(out, id)
		}
	}
	return out
}

// validTrendViewQuery checks a saved view is a trend view: a query string of
// known parameters, each once, within a bound, naming at least one pen.
func validTrendViewQuery(q string) bool {
	if q == "" || len(q) > maxTrendViewQuery {
		return false
	}
	vals, err := url.ParseQuery(q)
	if err != nil || vals.Get("pens") == "" {
		return false
	}
	for k, v := range vals {
		if !trendViewKeys[k] || len(v) != 1 {
			return false
		}
	}
	return true
}

func callerIsAdmin(c *gin.Context) bool {
	raw, _ := c.Get(middleware.UserKey)
	claims, ok := raw.(jwt.MapClaims)
	if !ok {
		return false
	}
	role, _ := claims["role"].(string)
	return role == "admin"
}

// List handles GET /api/trend-views.
//
// @Summary Saved trend views
// @Description The views of the organization, by name. query is the view as the page has it in its address: pens (a tag id each, then ~ and what was chosen for it), range (5m to 365d, today, yesterday, week, lastweek, month, lastmonth) or from and to (ISO 8601), and the page's own choices.
// @Tags history
// @Produce json
// @Param X-Organization-ID header int false "Organization"
// @Success 200 {array} TrendView
// @Failure 403 {object} map[string]string
// @Router /api/trend-views [get]
func (h *TrendViewsHandler) List(c *gin.Context) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "organization context required"})
		return
	}
	rows, err := h.db.QueryContext(c.Request.Context(), `
		SELECT v.id, v.name, v.query, v.created_by, COALESCE(NULLIF(u.full_name, ''), u.username, ''), v.updated_at
		FROM trend_views v LEFT JOIN users u ON u.id = v.created_by
		WHERE v.org_id = $1 ORDER BY lower(v.name)`, orgID)
	if err != nil {
		log.Printf("[trend-views] list: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list trend views"})
		return
	}
	defer func() { _ = rows.Close() }()
	out := []TrendView{}
	for rows.Next() {
		var v TrendView
		var by sql.NullInt64
		if err := rows.Scan(&v.ID, &v.Name, &v.Query, &by, &v.Author, &v.UpdatedAt); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read trend views"})
			return
		}
		if by.Valid {
			id := int(by.Int64)
			v.CreatedBy = &id
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read trend views"})
		return
	}
	c.JSON(http.StatusOK, out)
}

// mayChange: a view is its author's, and the administrators'.
func mayChange(c *gin.Context, author sql.NullInt64) bool {
	userID, _ := middleware.GetUserID(c)
	return callerIsAdmin(c) || (author.Valid && int(author.Int64) == userID)
}

// Save handles POST /api/trend-views: creates a view, or replaces the one
// with the same name when the caller wrote it or is an admin. With the id of a
// view it gives that one another name, and leaves the rest of it as it is.
//
// @Summary Save a trend view
// @Description A name that is taken is refused (409, name_taken) unless replace is true; only its author or an administrator may replace a view. With the id of a view it only gives that one another name.
// @Tags history
// @Accept json
// @Produce json
// @Param X-Organization-ID header int false "Organization"
// @Param view body object{name=string,query=string,replace=boolean,id=integer} true "query as in GET /api/trend-views: pens is required"
// @Success 200 {object} object{id=integer} "Replaced, or renamed"
// @Success 201 {object} object{id=integer} "Created"
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string "Another user's view, or tags of another organization (tags_not_found)"
// @Failure 404 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Router /api/trend-views [post]
func (h *TrendViewsHandler) Save(c *gin.Context) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "organization context required"})
		return
	}
	var req struct {
		Name  string `json:"name"`
		Query string `json:"query"`
		// Replace a view that has the same name; without it that is a 409.
		Replace bool `json:"replace"`
		ID      int  `json:"id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name and query are required"})
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len([]rune(req.Name)) > 100 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the name must be 1 to 100 characters"})
		return
	}
	if req.ID != 0 {
		h.rename(c, orgID, req.ID, req.Name)
		return
	}
	if !validTrendViewQuery(req.Query) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "not a trend view"})
		return
	}
	userID, _ := middleware.GetUserID(c)
	ctx := c.Request.Context()
	pens := trendViewTags(req.Query)
	if len(pens) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "not a trend view"})
		return
	}
	who, ok := historyCaller(c)
	if !ok {
		return
	}
	if _, missing, err := h.store.Tags(ctx, who, pens); err != nil {
		log.Printf("[trend-views] tags: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the view"})
		return
	} else if len(missing) > 0 {
		c.JSON(http.StatusForbidden, gin.H{"error": "the view has tags that are not of this organization", "code": "tags_not_found", "tag_ids": missing})
		return
	}

	var existing int
	var author sql.NullInt64
	err := h.db.QueryRowContext(ctx, `SELECT id, created_by FROM trend_views WHERE org_id = $1 AND name = $2`,
		orgID, req.Name).Scan(&existing, &author)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		var id int
		if insErr := h.db.QueryRowContext(ctx, `
			INSERT INTO trend_views (org_id, name, query, created_by) VALUES ($1, $2, $3, $4) RETURNING id`,
			orgID, req.Name, req.Query, nullableUser(userID)).Scan(&id); insErr != nil {
			var pqErr *pq.Error
			if errors.As(insErr, &pqErr) && pqErr.Code == "23505" {
				c.JSON(http.StatusConflict, gin.H{"error": "a view with this name was just saved by someone else"})
				return
			}
			log.Printf("[trend-views] insert: %v", insErr)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the view"})
			return
		}
		c.JSON(http.StatusCreated, gin.H{"id": id})
	case err != nil:
		log.Printf("[trend-views] lookup: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the view"})
	default:
		if !mayChange(c, author) {
			c.JSON(http.StatusForbidden, gin.H{"error": "another user's view: save it under another name"})
			return
		}
		if !req.Replace {
			c.JSON(http.StatusConflict, gin.H{"error": "there is a view with this name already", "code": "name_taken", "id": existing})
			return
		}
		if _, err := h.db.ExecContext(ctx, `UPDATE trend_views SET query = $1, updated_at = NOW() WHERE id = $2 AND org_id = $3`,
			req.Query, existing, orgID); err != nil {
			log.Printf("[trend-views] update: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the view"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"id": existing})
	}
}

func (h *TrendViewsHandler) rename(c *gin.Context, orgID, id int, name string) {
	ctx := c.Request.Context()
	var author sql.NullInt64
	err := h.db.QueryRowContext(ctx, `SELECT created_by FROM trend_views WHERE id = $1 AND org_id = $2`, id, orgID).Scan(&author)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "view not found"})
		return
	}
	if err == nil {
		if !mayChange(c, author) {
			c.JSON(http.StatusForbidden, gin.H{"error": "only its author or an admin can rename this view"})
			return
		}
		_, err = h.db.ExecContext(ctx, `UPDATE trend_views SET name = $1 WHERE id = $2 AND org_id = $3`, name, id, orgID)
	}
	var pqErr *pq.Error
	switch {
	case errors.As(err, &pqErr) && pqErr.Code == "23505":
		c.JSON(http.StatusConflict, gin.H{"error": "there is a view with this name already", "code": "name_taken"})
	case err != nil:
		log.Printf("[trend-views] rename: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to rename the view"})
	default:
		c.JSON(http.StatusOK, gin.H{"id": id})
	}
}

// Delete handles DELETE /api/trend-views/:id (its author or an admin).
//
// @Summary Delete a trend view
// @Tags history
// @Param X-Organization-ID header int false "Organization"
// @Param id path int true "View"
// @Success 204
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Router /api/trend-views/{id} [delete]
func (h *TrendViewsHandler) Delete(c *gin.Context) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "organization context required"})
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var author sql.NullInt64
	err = h.db.QueryRowContext(c.Request.Context(), `SELECT created_by FROM trend_views WHERE id = $1 AND org_id = $2`,
		id, orgID).Scan(&author)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "view not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete the view"})
		return
	}
	if !mayChange(c, author) {
		c.JSON(http.StatusForbidden, gin.H{"error": "only its author or an admin can delete this view"})
		return
	}
	if _, err := h.db.ExecContext(c.Request.Context(), `DELETE FROM trend_views WHERE id = $1 AND org_id = $2`, id, orgID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete the view"})
		return
	}
	c.Status(http.StatusNoContent)
}

func nullableUser(id int) interface{} {
	if id <= 0 {
		return nil
	}
	return id
}
