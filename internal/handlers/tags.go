package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
	"github.com/redis/go-redis/v9"
)

// RedisClient defines the interface for Redis operations
type RedisClient interface {
	Get(key string) (string, error)
	GetMany(keys []string) (map[string]string, error)
	Subscribe(channel string) *redis.PubSub
}

// TagsHandler handles tag-related HTTP requests
type TagsHandler struct {
	db          *sql.DB
	mqttClient  MQTTClient
	redisClient RedisClient
	writer      *Writer
}

// NewTagsHandler creates a new tags handler
func NewTagsHandler(db *sql.DB, mqttClient MQTTClient, redisClient RedisClient, writer *Writer) *TagsHandler {
	return &TagsHandler{
		db:          db,
		mqttClient:  mqttClient,
		redisClient: redisClient,
		writer:      writer,
	}
}

// WriteTagRequest represents the request body for writing a tag value
type WriteTagRequest struct {
	Value json.RawMessage `json:"value" binding:"required" swaggertype:"number"`
}

// Write handles POST /api/tags/{id}/write
// @Summary Write tag value
// @Description Write a value, in engineering units, to the tag's device and wait for the device's confirmation (at most 10 s)
// @Tags tags
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Tag ID"
// @Param request body WriteTagRequest true "Write request"
// @Success 200 {object} WriteResponse "Written: the device confirmed"
// @Success 202 {object} WriteResponse "Sent, not confirmed in time"
// @Failure 400 {object} map[string]string "The value does not fit the tag"
// @Failure 403 {object} map[string]string "Not allowed to write this tag"
// @Failure 404 {object} map[string]string "Tag not found"
// @Failure 409 {object} map[string]string "Refused: read-only, an interlock, the driver or the device"
// @Failure 503 {object} map[string]string "The broker or the configuration is not available"
// @Router /api/tags/{id}/write [post]
func (h *TagsHandler) Write(c *gin.Context) {
	var req WriteTagRequest
	tag, orgID, ok := h.tagParam(c)
	if !ok {
		return
	}
	err := c.ShouldBindJSON(&req)
	value, verr := models.DecodeValue(req.Value)
	if err = errors.Join(err, verr); err != nil || value == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "a value to write is required: {\"value\": 21.5}"})
		return
	}
	h.order(c, &WriteOrder{Tag: tag, OrgID: orgID, Value: value}, "tag.write",
		map[string]interface{}{"tag_id": tag.ID, "code": tag.Code, "value": value})
}

// Release handles POST /api/tags/{id}/release: on a BACnet point, gives back
// the command this platform holds at its priority, so the point returns to a
// lower priority or its relinquish default. The same permission, checks and
// audit as a write.
func (h *TagsHandler) Release(c *gin.Context) {
	tag, orgID, ok := h.tagParam(c)
	if !ok {
		return
	}
	h.order(c, &WriteOrder{Tag: tag, OrgID: orgID, Release: true}, "tag.release",
		map[string]interface{}{"tag_id": tag.ID, "code": tag.Code, "release": true})
}

// WriteResponse is the answer to a write.
type WriteResponse struct {
	// Confirmed: the device holds the value.
	Confirmed bool   `json:"confirmed"`
	Message   string `json:"message"`
	// ReadBack is what the device holds after the write, in engineering
	// units, when the driver could read it.
	ReadBack interface{} `json:"read_back,omitempty"`
	TookMs   int64       `json:"took_ms,omitempty"`
	Code     string      `json:"code,omitempty"`
}

// order carries out a write a person asked for: checks it, has it signed
// where the tag wants a signature, waits for the device and records what
// became of it. signed is the content the signature covers.
func (h *TagsHandler) order(c *gin.Context, o *WriteOrder, action string, signed map[string]interface{}) {
	o.Source, o.Admin = writeSource(c, "api"), middleware.IsAdmin(c)
	details := map[string]interface{}{"tag_id": o.Tag.ID, "code": o.Tag.Code, "gateway_id": o.Tag.GatewayID}
	if !o.Release {
		details["value"], details["data_type"] = o.Value, o.Tag.DataType
	}
	// The outcome is recorded even when the caller does not wait for it.
	ctx := context.WithoutCancel(c.Request.Context())
	out := WriteOutcome{Err: h.writer.Check(ctx, o)}
	if out.Err == nil {
		sig, ok := signatureGate(c, o.OrgID, &esign.Target{Action: esign.ActionTagWrite, RecordType: "tag_write",
			RecordID: strconv.Itoa(o.Tag.ID), Content: signed, TagID: o.Tag.ID})
		if !ok {
			return
		}
		if sig != nil {
			details["signature_id"] = sig.ID
		}
		o.Signed = true
		out, _ = h.writer.Write(ctx, o)
	}
	out.Record(details)
	audit.Log(c, h.db, audit.Entry{Action: action, Success: out.Err == nil, Details: details})
	c.JSON(writeAnswer(&out))
}

// TagWithHierarchy is a tag and where it is in the plant.
type TagWithHierarchy struct {
	models.Tag
	GatewayName string `json:"gateway_name,omitempty"`
	DriverType  string `json:"driver_type,omitempty"`
	AreaID      int    `json:"area_id,omitempty"`
	AreaName    string `json:"area_name,omitempty"`
	SiteID      int    `json:"site_id,omitempty"`
	SiteName    string `json:"site_name,omitempty"`
	OrgID       int    `json:"org_id,omitempty"`
	OrgName     string `json:"org_name,omitempty"`
}

// ListWithHierarchy handles GET /api/tags/with-hierarchy
// Returns all tags with full hierarchy information for the tag browser
func (h *TagsHandler) ListWithHierarchy(c *gin.Context) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}
	tags, err := h.getTagsWithHierarchy(c.Request.Context(), orgID, plantscope.From(c))
	if err != nil {
		log.Printf("[API] tags with hierarchy: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query tags with hierarchy"})
		return
	}
	c.JSON(http.StatusOK, tags)
}

// GatewayHierarchy represents a gateway in the hierarchy
type GatewayHierarchy struct {
	ID         int                `json:"id"`
	Name       string             `json:"name"`
	DriverType string             `json:"driver_type"`
	Tags       []TagWithHierarchy `json:"tags"`
}

// AreaHierarchy represents an area in the hierarchy
type AreaHierarchy struct {
	ID       int                `json:"id"`
	Name     string             `json:"name"`
	Gateways []GatewayHierarchy `json:"gateways"`
}

// SiteHierarchy represents a site in the hierarchy
type SiteHierarchy struct {
	ID    int             `json:"id"`
	Name  string          `json:"name"`
	Areas []AreaHierarchy `json:"areas"`
}

// OrganizationHierarchy represents an organization in the hierarchy
type OrganizationHierarchy struct {
	ID    int             `json:"id"`
	Name  string          `json:"name"`
	Sites []SiteHierarchy `json:"sites"`
}

// TagHierarchyResponse represents the response for the hierarchy endpoint
type TagHierarchyResponse struct {
	Organizations []OrganizationHierarchy `json:"organizations"`
}

// GetHierarchy handles GET /api/tags/hierarchy
// Returns the full tag hierarchy structure for the tag browser
func (h *TagsHandler) GetHierarchy(c *gin.Context) {
	// Get organization ID from context
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}

	// Get all tags with hierarchy for this organization
	tags, err := h.getTagsWithHierarchy(c.Request.Context(), orgID, plantscope.From(c))
	if err != nil {
		log.Printf("[API] Error getting tags with hierarchy: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get tag hierarchy"})
		return
	}

	// Build hierarchy structure
	hierarchy := buildTagHierarchy(tags)

	c.JSON(http.StatusOK, TagHierarchyResponse{Organizations: hierarchy})
}

func (h *TagsHandler) getTagsWithHierarchy(ctx context.Context, orgID int, plant *plantscope.Scope) ([]TagWithHierarchy, error) {
	//nolint:gosec // the names of our own columns
	rows, err := h.db.QueryContext(ctx, `
		SELECT `+models.TagColumns("t")+`,
			g.name, g.driver_type, a.id, a.name, s.id, s.name, o.id, o.name
		FROM tags t
		JOIN gateways g ON t.gateway_id = g.id
		JOIN areas a ON g.area_id = a.id
		JOIN sites s ON a.site_id = s.id
		JOIN organizations o ON s.org_id = o.id
		WHERE o.id = $1 AND `+plant.Areas("a.id")+`
		ORDER BY o.name, s.name, a.name, g.name, t.alias`, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	tags := []TagWithHierarchy{}
	for rows.Next() {
		var t TagWithHierarchy
		if err := models.ScanTag(rows, &t.Tag, &t.GatewayName, &t.DriverType, &t.AreaID, &t.AreaName,
			&t.SiteID, &t.SiteName, &t.OrgID, &t.OrgName); err != nil {
			return nil, err
		}
		tags = append(tags, t)
	}
	return tags, rows.Err()
}

// buildTagHierarchy nests the tags under organization, site, area and gateway.
// It keeps the order of the rows, so the tree is the same at every call.
func buildTagHierarchy(tags []TagWithHierarchy) []OrganizationHierarchy {
	result := []OrganizationHierarchy{}
	for _, tag := range tags {
		org := childOf(&result, func(o *OrganizationHierarchy) bool { return o.ID == tag.OrgID },
			OrganizationHierarchy{ID: tag.OrgID, Name: tag.OrgName, Sites: []SiteHierarchy{}})
		site := childOf(&org.Sites, func(s *SiteHierarchy) bool { return s.ID == tag.SiteID },
			SiteHierarchy{ID: tag.SiteID, Name: tag.SiteName, Areas: []AreaHierarchy{}})
		area := childOf(&site.Areas, func(a *AreaHierarchy) bool { return a.ID == tag.AreaID },
			AreaHierarchy{ID: tag.AreaID, Name: tag.AreaName, Gateways: []GatewayHierarchy{}})
		gateway := childOf(&area.Gateways, func(g *GatewayHierarchy) bool { return g.ID == tag.GatewayID },
			GatewayHierarchy{ID: tag.GatewayID, Name: tag.GatewayName, DriverType: tag.DriverType, Tags: []TagWithHierarchy{}})
		gateway.Tags = append(gateway.Tags, tag)
	}
	return result
}

// childOf returns the entry of list that matches, adding fresh at the end when
// there is none. The rows come sorted, so the match is nearly always the last.
func childOf[T any](list *[]T, match func(*T) bool, fresh T) *T {
	for i := len(*list) - 1; i >= 0; i-- {
		if match(&(*list)[i]) {
			return &(*list)[i]
		}
	}
	*list = append(*list, fresh)
	return &(*list)[len(*list)-1]
}
