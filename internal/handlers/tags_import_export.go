package handlers

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagaddr"
	"github.com/ralph/industrial-edge-middleware/internal/tagsheet"
	"github.com/ralph/industrial-edge-middleware/internal/tagstore"
)

// TagImportRequest represents the import request
type TagImportRequest struct {
	GatewayID int    `json:"gateway_id" binding:"required"`
	Content   string `json:"content" binding:"required"`
	// Historize switches on the history of every tag of the text. Without it
	// a new tag has none, and an existing one keeps what it has.
	Historize bool `json:"historize"`

	// HistorizeDeadband is optional and defaults to the column default, 0.
	//
	// It used to be hardcoded to 0.1 here, which is not what anybody chose: a
	// tag created through the UI gets 0, an identical tag arriving through an
	// import got change filtering nobody asked for. On a temperature that lives
	// inside a narrow band, 0.1 silently drops the readings an operator imported
	// the tag to see. A pointer so that "not sent" and "sent as zero" stay
	// distinguishable.
	HistorizeDeadband *float64 `json:"historize_deadband"`
}

// TagImportResult represents the import result
type TagImportResult struct {
	Created int      `json:"created"`
	Updated int      `json:"updated"`
	Errors  []string `json:"errors,omitempty"`
}

// ParsedTag represents a parsed tag from import text
type ParsedTag struct {
	Alias    string
	DataType string
	Address  string
}

var declaration = regexp.MustCompile(`^(\S+)\s*:\s*(\w+)\s+AT\s+(.+)$`)

// parseTagLine parses a single line in PLC format: "Alias : DataType AT Address;"
func parseTagLine(line string) (*ParsedTag, error) {
	// Remove comments (everything after //)
	if idx := strings.Index(line, "//"); idx != -1 {
		line = line[:idx]
	}

	// Clean up the line
	line = strings.TrimSpace(line)
	if line == "" {
		return nil, nil // Empty line, skip
	}

	// Remove trailing semicolon
	line = strings.TrimSuffix(line, ";")
	line = strings.TrimSpace(line)

	// Pattern: Alias : DataType AT Address
	// Example: HMI_CFG_HBeg_1 : DINT AT 42095
	// Example: MyBool : BOOL AT 40001.0
	// Example: SiemensVal : INT AT %MW100
	matches := declaration.FindStringSubmatch(line)

	if matches == nil {
		return nil, fmt.Errorf("invalid format: %s", line)
	}

	alias := matches[1]
	dataType := strings.ToUpper(matches[2])
	address := matches[3]

	dt, ok := models.ParseDataType(dataType)
	if !ok {
		return nil, fmt.Errorf("unsupported data type %q (supported: %s)", dataType, strings.Join(models.DataTypeNames(), ", "))
	}
	return &ParsedTag{Alias: alias, DataType: dt.Name, Address: strings.TrimSpace(address)}, nil
}

// ImportTags handles POST /api/tags/import
//
// The import is ALL OR NOTHING, and that is a deliberate change from what it
// used to be.
//
// It used to walk the lines writing as it went, collecting failures into an
// error list, and then — whatever had happened — send the reload command to the
// gateway. A thousand-tag import that failed at line five hundred left four
// hundred and ninety-nine tags written, five hundred and one missing, and a
// driver restarted onto that half-configured gateway. It then polled addresses
// that no longer matched the tag list, which does not look like a failed import:
// it looks like a plant reading wrong.
//
// Now every line is parsed before anything is written. If a single line does not
// parse, nothing is written and the errors come back with Created and Updated at
// zero, so the operator fixes the file and imports again. What does get written
// goes in one transaction, and the reload only follows a commit.
func (h *TagsHandler) ImportTags(c *gin.Context) {
	var req TagImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if _, ok := h.gatewayInScope(c, req.GatewayID); !ok {
		return
	}

	// Everything is read before anything is written.
	sheet := &tagsheet.Sheet{}
	result := TagImportResult{}
	for i, line := range strings.Split(req.Content, "\n") {
		parsed, err := parseTagLine(line)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("Line %d: %s", i+1, err))
			continue
		}
		if parsed == nil {
			continue // blank line or comment
		}
		row := tagsheet.Row{Line: i + 1}
		row.Tag.Alias, row.Tag.Code, row.Tag.DataType = parsed.Alias, parsed.Address, parsed.DataType
		row.Give(tagsheet.FAlias, tagsheet.FAddress, tagsheet.FDataType)
		if req.Historize {
			row.Tag.Historize = true
			row.Give("historize")
		}
		sheet.Add(row)
	}
	ctx := c.Request.Context()
	gw, err := tagaddr.Of(ctx, h.db, req.GatewayID)
	if err != nil {
		tagError(c, err)
		return
	}
	existing, err := h.gatewayTags(ctx, req.GatewayID)
	if err != nil {
		slog.Error("tag import", "gateway", req.GatewayID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Import failed"})
		return
	}
	plan := planSheet(gw, req.GatewayID, sheet, existing)
	for i := range plan.Rows {
		r := &plan.Rows[i]
		for _, p := range r.Problems {
			result.Errors = append(result.Errors, fmt.Sprintf("Line %d: %s", r.Line, describe(&p)))
		}
		if r.Action == "create" && req.HistorizeDeadband != nil {
			r.tag.HistorizeDeadband = *req.HistorizeDeadband
		}
	}
	if len(result.Errors) > 0 {
		// Nothing written. Returning 200 with the error list is what the web UI
		// already renders, and the zero counts say plainly that the file has to
		// be fixed rather than half of it having landed.
		c.JSON(http.StatusOK, result)
		return
	}
	if line, err := h.applySheet(c, &plan); err != nil {
		var bad tagstore.InvalidError
		if !errors.As(err, &bad) {
			slog.Error("tag import", "gateway", req.GatewayID, "line", line, "error", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Import failed"})
			return
		}
		c.JSON(http.StatusConflict, gin.H{
			"error":  fmt.Sprintf("Line %d: %v", line, bad),
			"detail": "nothing was imported; the whole file is applied or none of it is",
		})
		return
	}
	result.Created, result.Updated = plan.Created, plan.Updated+plan.Unchanged
	if plan.Created+plan.Updated > 0 {
		h.reloadGateways(req.GatewayID)
	}
	c.JSON(http.StatusOK, result)
}

// describe is a problem of a row in words.
func describe(p *tagsheet.Problem) string {
	switch p.Code {
	case tagsheet.CodeInvalid:
		return p.Value
	case tagsheet.CodeDuplicateName:
		return fmt.Sprintf("the gateway has another tag with this name (address %s)", p.Value)
	case tagsheet.CodeDuplicate:
		return fmt.Sprintf("the address is already on line %s", p.Value)
	case tagsheet.CodeAmbiguousAddress:
		return "several tags of the gateway read this address"
	}
	return strings.TrimSpace(p.Code + " " + p.Value)
}

// ExportTags handles GET /api/tags/export?gateway_id=X
func (h *TagsHandler) ExportTags(c *gin.Context) {
	gatewayIDStr := c.Query("gateway_id")
	if gatewayIDStr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "gateway_id required"})
		return
	}
	gatewayID, err := strconv.Atoi(gatewayIDStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid gateway_id"})
		return
	}

	if _, ok := h.gatewayInScope(c, gatewayID); !ok {
		return
	}

	// CSV and Excel carry every column; the default stays the declaration
	// text the old import reads.
	if format := c.Query("format"); format == "csv" || format == "xlsx" {
		h.exportTagSheet(c, gatewayID, format)
		return
	}

	tags, err := h.gatewayTags(c.Request.Context(), gatewayID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read the tags"})
		return
	}
	lines := make([]string, len(tags))
	for i := range tags {
		t := &tags[i]
		lines[i] = fmt.Sprintf("      %-30s: %s AT %s;", t.Alias, t.DataType, t.Code)
	}
	c.JSON(http.StatusOK, gin.H{"content": strings.Join(lines, "\n")})
}
