package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagaddr"
	"github.com/ralph/industrial-edge-middleware/internal/tagsheet"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

// maxSheetBytes bounds an uploaded tag sheet. Twenty thousand rows of fifteen
// columns is well under this; a larger file is a wrong file.
const maxSheetBytes = 10 << 20

// gatewayInScope checks the caller may act on the gateway and returns its
// driver type. It writes the error response itself.
//
// The organization comes from the JWT by way of OrganizationContext. A global
// admin has none of their own and may act on any gateway. The tag export used
// to read X-Organization-ID by hand instead, and so refused a global admin
// who did not send one with a 400 — the same mistake the text import had.
func (h *TagsHandler) gatewayInScope(c *gin.Context, gatewayID int) (string, bool) {
	var gatewayOrgID int
	var driverType string
	err := h.db.QueryRowContext(c.Request.Context(), `
		SELECT s.org_id, g.driver_type FROM gateways g
		JOIN areas a ON g.area_id = a.id
		JOIN sites s ON a.site_id = s.id
		WHERE g.id = $1`, gatewayID).Scan(&gatewayOrgID, &driverType)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
		return "", false
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read the gateway"})
		return "", false
	}
	orgID, hasOrg := middleware.GetOrganizationID(c)
	switch {
	case !hasOrg && !middleware.IsGlobalAdmin(c):
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context required"})
		return "", false
	case hasOrg && orgID != gatewayOrgID:
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return "", false
	}
	return driverType, true
}

func sheetLang(c *gin.Context) string {
	if l := strings.ToLower(c.Query("lang")); l == "it" || l == "en" {
		return l
	}
	if strings.HasPrefix(strings.ToLower(c.GetHeader("Accept-Language")), "it") {
		return "it"
	}
	return "en"
}

func sendSheet(c *gin.Context, format, base, lang string, tags []models.Tag) {
	var data []byte
	var err error
	var contentType string
	switch format {
	case "xlsx":
		data, err = tagsheet.WriteXLSX(lang, tags)
		contentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case "csv":
		data, err = tagsheet.WriteCSV(lang, tags)
		contentType = "text/csv; charset=utf-8"
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "format must be csv or xlsx"})
		return
	}
	if err != nil {
		log.Printf("[API] writing tag sheet: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not write the file"})
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.%s"`, base, format))
	c.Data(http.StatusOK, contentType, data)
}

// fileSafe keeps a name usable in a download file name.
func fileSafe(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return b.String()
}

// TagImportTemplate handles GET /api/tags/import/template?gateway_id=&format=xlsx|csv&lang=it|en
//
// An empty sheet with the right headers and four example rows whose addresses
// are in the format of this gateway's driver.
func (h *TagsHandler) TagImportTemplate(c *gin.Context) {
	gatewayID, err := strconv.Atoi(c.Query("gateway_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "gateway_id required"})
		return
	}
	driverType, ok := h.gatewayInScope(c, gatewayID)
	if !ok {
		return
	}
	lang := sheetLang(c)
	format := c.DefaultQuery("format", "xlsx")
	base := "tag-template"
	if lang == "it" {
		base = "modello-tag"
	}
	sendSheet(c, format, base+"-"+fileSafe(strings.ToLower(driverType)), lang, tagsheet.Examples(lang, driverType))
}

// gatewayTags reads the tags of a gateway in the order of its list.
func (h *TagsHandler) gatewayTags(ctx context.Context, gatewayID int) ([]models.Tag, error) {
	return tagstore.List(ctx, h.db, `WHERE t.gateway_id = $1 ORDER BY t.sort_order, t.id`, gatewayID)
}

// exportTagSheet writes a gateway's tags as CSV or Excel.
func (h *TagsHandler) exportTagSheet(c *gin.Context, gatewayID int, format string) {
	tags, err := h.gatewayTags(c.Request.Context(), gatewayID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read the tags"})
		return
	}
	var name string
	_ = h.db.QueryRowContext(c.Request.Context(), `SELECT name FROM gateways WHERE id = $1`, gatewayID).Scan(&name)
	sendSheet(c, format, "tag-"+fileSafe(name), sheetLang(c), tags)
}

// SheetRowResult is one row of an import preview.
type SheetRowResult struct {
	Line     int                `json:"line"`
	Alias    string             `json:"alias"`
	Address  string             `json:"address"`
	DataType string             `json:"data_type"`
	Action   string             `json:"action"` // create | update | unchanged | invalid
	Changes  []string           `json:"changes,omitempty"`
	Problems []tagsheet.Problem `json:"problems,omitempty"`

	old, tag *models.Tag // the tag as it is (nil: a new one) and as the row leaves it
}

// SheetImportResult is what an import of a sheet found, and did.
type SheetImportResult struct {
	Rows      []SheetRowResult   `json:"rows"`
	Problems  []tagsheet.Problem `json:"problems,omitempty"` // about the sheet, not a row
	Columns   []string           `json:"columns"`
	Created   int                `json:"created"`
	Updated   int                `json:"updated"`
	Unchanged int                `json:"unchanged"`
	Invalid   int                `json:"invalid"`
	Applied   bool               `json:"applied"`
}

// ImportTagSheet handles POST /api/tags/import/file (multipart: gateway_id,
// file, apply).
//
// Without apply it only answers what WOULD happen, row by row: created,
// updated (and which fields), unchanged, or wrong and why. The web UI shows
// that before anything is written. With apply=true it writes, under the same
// all-or-nothing rule as the text import: a single invalid row and nothing is
// written; otherwise one transaction, and the driver is told to reload only
// after it commits.
func (h *TagsHandler) ImportTagSheet(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxSheetBytes+(1<<20))

	gatewayID, err := strconv.Atoi(c.PostForm("gateway_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "gateway_id required"})
		return
	}
	if _, ok := h.gatewayInScope(c, gatewayID); !ok {
		return
	}
	fh, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file required"})
		return
	}
	if fh.Size > maxSheetBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "file too large (max 10 MB)"})
		return
	}
	f, err := fh.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "cannot read the file"})
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSheetBytes+1))
	_ = f.Close()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "cannot read the file"})
		return
	}
	apply := c.PostForm("apply") == "true"

	sheet := tagsheet.Parse(data)
	ctx := c.Request.Context()
	gw, err := tagaddr.Of(ctx, h.db, gatewayID)
	if err != nil {
		tagError(c, err)
		return
	}
	existing, err := h.gatewayTags(ctx, gatewayID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read the existing tags"})
		return
	}

	res := planSheet(gw, gatewayID, sheet, existing)
	if !apply || res.Invalid > 0 || sheet.Blocking() || res.Created+res.Updated == 0 {
		c.JSON(http.StatusOK, res)
		return
	}

	if line, err := h.applySheet(c, &res); err != nil {
		var bad tagstore.InvalidError
		if !errors.As(err, &bad) {
			slog.Error("tag sheet import", "gateway", gatewayID, "line", line, "error", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Import failed: nothing was imported"})
			return
		}
		msg := bad.Error()
		if line > 0 {
			msg = fmt.Sprintf("Line %d: %s", line, msg)
		}
		c.JSON(http.StatusConflict, gin.H{"error": msg, "detail": "nothing was imported; the whole file is applied or none of it is"})
		return
	}
	res.Applied = true

	h.reloadGateways(gatewayID)
	c.JSON(http.StatusOK, res)
}

// applySheet writes what a plan found, all of it or nothing, and says on which
// line it stopped.
func (h *TagsHandler) applySheet(c *gin.Context, res *SheetImportResult) (line int, err error) {
	ctx := c.Request.Context()
	tx, err := h.signedTx(c)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	b := tagstore.NewBatch(tx)
	for i := range res.Rows {
		r := &res.Rows[i]
		switch r.Action {
		case "create":
			err = b.Insert(ctx, r.tag)
		case "update":
			// Compared with the tag as the preview was made on it: a column
			// someone else changed meanwhile, and the sheet does not, stays.
			err = b.Update(ctx, r.old, r.tag)
		}
		if err != nil {
			return r.Line, err
		}
	}
	if err = b.Done(ctx); err != nil {
		return 0, err
	}
	return 0, tx.Commit()
}

// planSheet decides, row by row, what an import would do.
//
//nolint:gocyclo // what can be wrong with a row, in turn
func planSheet(gw tagaddr.Gateway, gatewayID int, sheet *tagsheet.Sheet, tags []models.Tag) SheetImportResult {
	res := SheetImportResult{Rows: []SheetRowResult{}}
	for _, p := range sheet.Problems {
		if p.Line == 0 {
			res.Problems = append(res.Problems, p)
		}
	}
	for _, f := range tagsheet.Columns() {
		if sheet.Present[f] {
			res.Columns = append(res.Columns, string(f))
		}
	}
	// Tags and rows per address, to match a row whose JSON path is new or
	// not given.
	existing := map[string]*models.Tag{}
	tagsAt := map[string][]*models.Tag{}
	for i := range tags {
		t := &tags[i]
		existing[tagsheet.TagKey(t)] = t
		tagsAt[t.Code] = append(tagsAt[t.Code], t)
	}
	rowsAt := map[string]int{}
	for i := range sheet.Rows {
		rowsAt[sheet.Rows[i].Tag.Code]++
	}
	for i := range sheet.Rows {
		row := &sheet.Rows[i]
		r := SheetRowResult{Line: row.Line, Alias: row.Tag.Alias, Address: row.Tag.Code, DataType: row.Tag.DataType,
			Problems: sheet.RowProblems(row.Line)}
		problem := func(f tagsheet.Field, code, value string) {
			r.Problems = append(r.Problems, tagsheet.Problem{Line: row.Line, Field: f, Code: code, Value: value})
		}
		r.old = existing[tagsheet.TagKey(&row.Tag)]
		if r.old == nil {
			switch at := tagsAt[row.Tag.Code]; {
			case len(at) == 1 && rowsAt[row.Tag.Code] == 1:
				// The one tag on this address, its path changed or not in the
				// sheet: an update, not a second tag.
				r.old = at[0]
			case len(at) > 1 && (row.Tag.JsonPath == nil || strings.TrimSpace(*row.Tag.JsonPath) == ""):
				// Several tags read this address; without a path the row
				// could be any of them.
				problem(tagsheet.FJSONPath, tagsheet.CodeAmbiguousAddress, "")
			}
		}
		if len(r.Problems) == 0 {
			var err error
			var t models.Tag
			if r.old == nil {
				t, err = tagsheet.New(gw, gatewayID, row)
			} else {
				t, r.Changes, err = tagsheet.Changed(gw, r.old, row)
			}
			r.tag = &t
			if err != nil {
				r.Problems = append(r.Problems, tagsheet.Refusal(row.Line, err))
			}
		}
		res.Rows = append(res.Rows, r)
	}
	before := make([]*models.Tag, len(tags))
	for i := range tags {
		before[i] = &tags[i]
	}
	after := make([]*models.Tag, len(res.Rows))
	for i := range res.Rows {
		after[i] = res.Rows[i].tag
	}
	for i, other := range tagsheet.SameName(before, after) {
		r := &res.Rows[i]
		r.Problems = append(r.Problems, tagsheet.Problem{Line: r.Line, Field: tagsheet.FAlias, Code: tagsheet.CodeDuplicateName, Value: other})
	}
	for i := range res.Rows {
		r := &res.Rows[i]
		switch {
		case len(r.Problems) > 0:
			r.Action = "invalid"
			res.Invalid++
		case r.old == nil:
			r.Action = "create"
			res.Created++
		case len(r.Changes) == 0:
			r.Action = "unchanged"
			res.Unchanged++
		default:
			r.Action = "update"
			res.Updated++
		}
	}
	return res
}
