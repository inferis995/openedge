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
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/gs1"
)

// Articles: the item master (docs/modules/CUSTOM_FIELDS.md). Code, name,
// description, unit; whatever else a company keeps on an article — the
// customer, the drawing, the material — is a custom field.

// Article is one item of the master.
type Article struct {
	ID          int64  `json:"id"`
	Code        string `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description"`
	UOM         string `json:"uom"`
	// GTIN on 14 digits (docs/modules/GS1.md); "" when the article has none.
	GTIN      string                 `json:"gtin"`
	Active    bool                   `json:"active"`
	Custom    map[string]interface{} `json:"custom"`
	CreatedBy string                 `json:"created_by,omitempty"`
	CreatedAt time.Time              `json:"created_at"`
	UpdatedAt time.Time              `json:"updated_at"`
}

// ArticleInput is what a client may set.
type ArticleInput struct {
	Code        *string                `json:"code"`
	Name        *string                `json:"name"`
	Description *string                `json:"description"`
	UOM         *string                `json:"uom"`
	GTIN        *string                `json:"gtin"`
	Active      *bool                  `json:"active"`
	Custom      map[string]interface{} `json:"custom"`
}

// ArticlesHandler serves /api/articles.
type ArticlesHandler struct {
	DB *sql.DB
	CF *customfields.Service
}

const articleCols = `a.id, a.code, a.name, a.description, a.uom, a.gtin, a.active, a.custom, a.created_by, a.created_at, a.updated_at`

func scanArticle(sc interface{ Scan(...interface{}) error }) (*Article, []byte, error) {
	var a Article
	var raw []byte
	err := sc.Scan(&a.ID, &a.Code, &a.Name, &a.Description, &a.UOM, &a.GTIN, &a.Active, &raw, &a.CreatedBy, &a.CreatedAt, &a.UpdatedAt)
	return &a, raw, err
}

// List GET /api/articles?q=&active=&limit=&cf.<key>=&sort=cf.<key>.
func (h *ArticlesHandler) List(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	role := cfRole(c)
	defs, err := h.CF.Definitions(ctx, org, customfields.Article, false)
	if err != nil {
		cfFail(c, err)
		return
	}
	q := strings.TrimSpace(c.Query("q"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	active := c.Query("active")
	cl, err := customfields.Build(defs, role, customfields.Article, "a", "$1", 5, cfQuery(c, q))
	if err != nil {
		cfFail(c, err)
		return
	}
	search := `$2 = '' OR a.code ILIKE '%' || $2 || '%' OR a.name ILIKE '%' || $2 || '%' OR a.description ILIKE '%' || $2 || '%' OR (a.gtin <> '' AND a.gtin LIKE '%' || $2)`
	if cl.Search != "" {
		search += " OR " + cl.Search
	}
	order := "a.code"
	if cl.Order != "" {
		order = cl.Order + ", a.code"
	}
	args := append([]interface{}{org, q, active, limit}, cl.Args...)
	rows, err := h.DB.QueryContext(ctx, `SELECT `+articleCols+` FROM articles a WHERE a.org_id = $1 AND (`+search+`)
		AND ($3 = '' OR a.active = ($3 = 'true' OR $3 = '1'))`+cl.Where+` ORDER BY `+order+` LIMIT $4`, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	defer func() { _ = rows.Close() }()
	out := []Article{}
	for rows.Next() {
		a, raw, err := scanArticle(rows)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		a.Custom = customfields.Visible(defs, role, customfields.Decode(raw))
		out = append(out, *a)
	}
	c.JSON(http.StatusOK, out)
}

func (h *ArticlesHandler) get(ctx context.Context, org int, id int64, role string) (*Article, error) {
	a, raw, err := scanArticle(h.DB.QueryRowContext(ctx, `SELECT `+articleCols+` FROM articles a WHERE a.id = $1 AND a.org_id = $2`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, customfields.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	a.Custom = h.CF.Redact(ctx, org, customfields.Article, role, raw)
	return a, nil
}

// Get GET /api/articles/:id.
func (h *ArticlesHandler) Get(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	a, err := h.get(c.Request.Context(), org, id, cfRole(c))
	if err != nil {
		cfFail(c, err)
		return
	}
	c.JSON(http.StatusOK, a)
}

func checkArticle(a *Article) error {
	a.Code, a.Name, a.Description, a.UOM = strings.TrimSpace(a.Code), strings.TrimSpace(a.Name), strings.TrimSpace(a.Description), strings.TrimSpace(a.UOM)
	switch {
	case a.Code == "" || len(a.Code) > 80:
		return &customfields.DefinitionError{Msg: "code: 1 to 80 characters"}
	case len(a.Name) > 200:
		return &customfields.DefinitionError{Msg: "name: at most 200 characters"}
	case len(a.Description) > 2000:
		return &customfields.DefinitionError{Msg: "description: at most 2000 characters"}
	case len(a.UOM) > 20:
		return &customfields.DefinitionError{Msg: "uom: at most 20 characters"}
	}
	if a.UOM == "" {
		a.UOM = "pz"
	}
	if a.GTIN = strings.TrimSpace(a.GTIN); a.GTIN != "" {
		g, err := gs1.NormalizeGTIN(a.GTIN)
		if err != nil {
			return &customfields.DefinitionError{Msg: err.Error()}
		}
		a.GTIN = g
	}
	return nil
}

// articleConflict names what an article clashes on.
func articleConflict(err error, a *Article) error {
	var pe *pq.Error
	if !errors.As(err, &pe) || pe.Code != "23505" {
		return err
	}
	if pe.Constraint == "idx_articles_gtin" {
		return &customfields.ConflictError{Msg: fmt.Sprintf("another article has GTIN %s", a.GTIN)}
	}
	return &customfields.ConflictError{Msg: fmt.Sprintf("an article with code %q exists already", a.Code)}
}

func (in *ArticleInput) apply(a *Article) {
	for _, f := range []struct {
		p *string
		d *string
	}{{in.Code, &a.Code}, {in.Name, &a.Name}, {in.Description, &a.Description}, {in.UOM, &a.UOM}, {in.GTIN, &a.GTIN}} {
		if f.p != nil {
			*f.d = *f.p
		}
	}
	if in.Active != nil {
		a.Active = *in.Active
	}
}

// CreateArticle makes an article with its custom values already checked.
func (h *ArticlesHandler) CreateArticle(ctx context.Context, org int, a *Article, custom map[string]interface{}, by string) (int64, error) {
	if err := checkArticle(a); err != nil {
		return 0, err
	}
	var id int64
	err := h.DB.QueryRowContext(ctx, `INSERT INTO articles (org_id, code, name, description, uom, gtin, active, custom, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`, org, a.Code, a.Name, a.Description, a.UOM, a.GTIN, a.Active,
		customfields.Encode(custom), by).Scan(&id)
	return id, articleConflict(err, a)
}

// Create POST /api/articles.
func (h *ArticlesHandler) Create(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var in ArticleInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	ctx := c.Request.Context()
	a := &Article{Active: true}
	in.apply(a)
	if err := checkArticle(a); err != nil {
		cfFail(c, err)
		return
	}
	custom, err := h.CF.Prepare(ctx, org, customfields.Article, cfActor(c), 0, "", in.Custom)
	if err != nil {
		cfFail(c, err)
		return
	}
	id, err := h.CreateArticle(ctx, org, a, custom, mesUser(c))
	if err != nil {
		cfFail(c, err)
		return
	}
	audit.Log(c, h.DB, audit.Entry{Action: "article.create", Success: true, Details: map[string]interface{}{"article_id": id, "code": a.Code}})
	out, err := h.get(ctx, org, id, cfRole(c))
	if err != nil {
		cfFail(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

// Update PUT /api/articles/:id — the fields given, custom values included.
func (h *ArticlesHandler) Update(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var in ArticleInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	ctx := c.Request.Context()
	tx, err := h.DB.BeginTx(ctx, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	defer func() { _ = tx.Rollback() }()
	a, raw, err := scanArticle(tx.QueryRowContext(ctx, `SELECT `+articleCols+` FROM articles a WHERE a.id = $1 AND a.org_id = $2 FOR UPDATE`, id, org))
	if errors.Is(err, sql.ErrNoRows) {
		cfFail(c, customfields.ErrNotFound)
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	in.apply(a)
	if err = checkArticle(a); err != nil {
		cfFail(c, err)
		return
	}
	custom, err := h.CF.Check(ctx, org, customfields.Article, customfields.Write{Actor: cfActor(c), Current: customfields.Decode(raw), Input: in.Custom})
	if err != nil {
		cfFail(c, err)
		return
	}
	_, err = tx.ExecContext(ctx, `UPDATE articles SET code = $3, name = $4, description = $5, uom = $6, gtin = $7, active = $8, custom = $9, updated_at = NOW()
		WHERE id = $1 AND org_id = $2`, id, org, a.Code, a.Name, a.Description, a.UOM, a.GTIN, a.Active, customfields.Encode(custom))
	if cerr := articleConflict(err, a); cerr != err {
		cfFail(c, cerr)
		return
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	audit.Log(c, h.DB, audit.Entry{Action: "article.update", Success: true, Details: map[string]interface{}{"article_id": id, "code": a.Code}})
	out, err := h.get(ctx, org, id, cfRole(c))
	if err != nil {
		cfFail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// Delete DELETE /api/articles/:id.
func (h *ArticlesHandler) Delete(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	res, err := h.DB.ExecContext(c.Request.Context(), `DELETE FROM articles WHERE id = $1 AND org_id = $2`, id, org)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		cfFail(c, customfields.ErrNotFound)
		return
	}
	audit.Log(c, h.DB, audit.Entry{Action: "article.delete", Success: true, Details: map[string]interface{}{"article_id": id}})
	c.Status(http.StatusNoContent)
}

// Creator is what a CSV import of articles makes a new one with: the
// columns name (nome), description (descrizione), uom (unità) and gtin
// (ean) of the row.
func (h *ArticlesHandler) Creator(org int, by string) customfields.Creator {
	return func(ctx context.Context, code string, cells map[string]string, custom map[string]interface{}) (int64, error) {
		a := &Article{Code: code, Active: true}
		for _, k := range []string{"name", "nome", "descrizione breve"} {
			if v := cells[k]; v != "" {
				a.Name = v
				break
			}
		}
		for _, k := range []string{"description", "descrizione"} {
			if v := cells[k]; v != "" {
				a.Description = v
				break
			}
		}
		for _, k := range []string{"uom", "unità", "unita", "um", "u.m."} {
			if v := cells[k]; v != "" {
				a.UOM = v
				break
			}
		}
		for _, k := range []string{"gtin", "ean", "barcode", "codice a barre"} {
			if v := cells[k]; v != "" {
				a.GTIN = v
				break
			}
		}
		return h.CreateArticle(ctx, org, a, custom, by)
	}
}
