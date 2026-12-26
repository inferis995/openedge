package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/decoder"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/netguard"
	opcuaclient "github.com/ralph/industrial-edge-middleware/internal/opcua"
	"github.com/ralph/industrial-edge-middleware/internal/tagaddr"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

// MQTTClient interface for publishing reload commands
type MQTTClient interface {
	Publish(topic string, payload interface{}) error
	PublishWithQoS(topic string, payload interface{}, qos byte, retained bool) error
}

// GatewaysHandler handles gateway-related HTTP requests
type GatewaysHandler struct {
	db          *sql.DB
	mqttClient  MQTTClient
	redisClient RedisClient
	// dynsec, when set, refreshes the organization's MQTT roles as soon as a
	// gateway is created or moved: the roles name each gateway, and a driver
	// using its organization's login (DRIVER_MQTT_CREDENTIALS=organization)
	// would otherwise miss its write commands until the reconciler's next pass.
	dynsec *mqtt.DynsecClient
}

// SetDynsec lets the handler refresh the organization's MQTT roles.
func (h *GatewaysHandler) SetDynsec(d *mqtt.DynsecClient) { h.dynsec = d }

// refreshRolesForArea refreshes the MQTT roles of the organization an area
// belongs to.
func (h *GatewaysHandler) refreshRolesForArea(ctx context.Context, areaID int) {
	if h.dynsec == nil {
		return
	}
	var org int
	if err := h.db.QueryRowContext(ctx, `SELECT s.org_id FROM areas a JOIN sites s ON s.id = a.site_id WHERE a.id = $1`,
		areaID).Scan(&org); err != nil {
		return
	}
	refreshOrgMQTTRoles(ctx, h.db, h.dynsec, org)
}

// NewGatewaysHandler creates a new gateways handler
func NewGatewaysHandler(db *sql.DB, mqttClient MQTTClient, redisClient RedisClient) *GatewaysHandler {
	return &GatewaysHandler{
		db:          db,
		mqttClient:  mqttClient,
		redisClient: redisClient,
	}
}

// CreateGatewayRequest represents the request body for creating a gateway
type CreateGatewayRequest struct {
	AreaID           int                     `json:"area_id" binding:"required"`
	Name             string                  `json:"name" binding:"required"`
	DriverType       string                  `json:"driver_type" binding:"required"`
	ConnectionConfig models.ConnectionConfig `json:"connection_config"` // Optional for MQTT
	ScanRateMs       int                     `json:"scan_rate_ms"`
	ZeroBased        *bool                   `json:"zero_based"` // Optional, default should be true
	// Enabled false creates it switched off: it is not read until it is
	// switched on.
	Enabled *bool `json:"enabled"`
	placement
	// EdgeAgentID gives the new gateway to one of the organization's boxes; 0
	// or absent leaves it to the server. It was accepted only on update, so a
	// gateway created with a box chosen in the form went to the server.
	EdgeAgentID *int `json:"edge_agent_id"`
}

// UpdateGatewayRequest represents the request body for updating a gateway
type UpdateGatewayRequest struct {
	// AreaID moves the gateway, with its tags and their history, to another
	// area of the organization.
	AreaID           *int                     `json:"area_id"`
	Name             *string                  `json:"name"`
	DriverType       *string                  `json:"driver_type"`
	ConnectionConfig *models.ConnectionConfig `json:"connection_config"`
	ScanRateMs       *int                     `json:"scan_rate_ms"`
	Enabled          *bool                    `json:"enabled"`
	ZeroBased        *bool                    `json:"zero_based"`

	placement

	// EdgeAgentID assigns this gateway to one of the organization's boxes.
	// Zero unassigns it: a nil pointer already means "leave it alone", so
	// there has to be a value that means "nobody", or a gateway could be
	// assigned and never released.
	EdgeAgentID *int `json:"edge_agent_id"`
}

// placement is where a gateway is on the map. A field that is not sent leaves
// the position as it is, null takes the gateway off the map; the two go
// together, because one without the other would put it in the sea.
type placement struct {
	Latitude  coordinate `json:"latitude" swaggertype:"number"`
	Longitude coordinate `json:"longitude" swaggertype:"number"`
}

type coordinate struct {
	sent bool
	v    *float64
}

// UnmarshalJSON tells a null from a field that is not there.
func (c *coordinate) UnmarshalJSON(b []byte) error {
	c.sent = true
	return json.Unmarshal(b, &c.v)
}

// check says whether a position was sent, and what is wrong with it.
func (p *placement) check() (sent bool, err error) {
	if p.Latitude.sent != p.Longitude.sent || (p.Latitude.v == nil) != (p.Longitude.v == nil) {
		return false, errors.New("latitude and longitude go together")
	}
	if p.Latitude.v != nil && (math.Abs(*p.Latitude.v) > 90 || math.Abs(*p.Longitude.v) > 180) {
		return false, errors.New("latitude goes from -90 to 90 and longitude from -180 to 180")
	}
	return p.Latitude.sent, nil
}

// GatewayWithHealth represents a gateway with health status
type GatewayWithHealth struct {
	ID               int                     `json:"id"`
	AreaID           int                     `json:"area_id"`
	Name             string                  `json:"name"`
	DriverType       string                  `json:"driver_type"`
	ConnectionConfig models.ConnectionConfig `json:"connection_config"`
	ScanRateMs       int                     `json:"scan_rate_ms"`
	Enabled          bool                    `json:"enabled"`
	ZeroBased        bool                    `json:"zero_based"`
	CreatedAt        time.Time               `json:"created_at"`
	ConnectionStatus string                  `json:"connection_status,omitempty"` // online, error, offline or unknown
	LastSeen         *int64                  `json:"last_seen,omitempty"`         // Unix timestamp in milliseconds
	// What the driver says of itself while it runs (fielddriver.Status); all
	// of it is at GET /api/gateways/{id}/diagnostics.
	State      string                 `json:"state,omitempty"`
	StateError string                 `json:"state_error,omitempty"`
	StateSince *time.Time             `json:"state_since,omitempty"`
	Device     string                 `json:"device,omitempty"` // primary or backup, on a redundant pair
	TagCounts  *fielddriver.TagCounts `json:"tag_counts,omitempty"`
	// EdgeAgentID is the box that polls this gateway; absent means the server.
	// It was read from the database and then dropped here, so the UI showed
	// every gateway as the server's and an edit could not show the assignment.
	EdgeAgentID *int `json:"edge_agent_id,omitempty"`
	// Map placement, decimal degrees. Omitted when the gateway has none.
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
}

// Create handles POST /api/gateways
// @Summary Create a new gateway
// @Description Create a new gateway for the specified area
// @Tags gateways
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param request body CreateGatewayRequest true "Gateway creation request"
// @Success 201 {object} models.Gateway
// @Failure 400 {object} map[string]string "Invalid request"
// @Failure 403 {object} map[string]string "Forbidden"
// @Failure 404 {object} map[string]string "Area not found"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/gateways [post]
func (h *GatewaysHandler) Create(c *gin.Context) {
	var req CreateGatewayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Get organization ID from context
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}

	if err := models.CheckDriverType(req.DriverType); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// For MQTT, ensure connection_config is at least an empty object
	if req.ConnectionConfig == nil {
		req.ConnectionConfig = models.ConnectionConfig{}
	}
	// A configuration copied from another gateway carries masks, not secrets.
	connection, missing := req.ConnectionConfig.Unmask(nil)
	if len(missing) > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": maskedSecretsError(missing)})
		return
	}
	req.ConnectionConfig = connection
	if err := checkConnection(c.Request.Context(), req.DriverType, req.ConnectionConfig); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Verify the area_id belongs to the authorized organization (multi-tenant isolation)
	var areaOrgID int
	err := h.db.QueryRow(
		"SELECT s.org_id FROM areas a JOIN sites s ON a.site_id = s.id WHERE a.id = $1",
		req.AreaID,
	).Scan(&areaOrgID)
	if err != nil {
		if err == sql.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "Area not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify area ownership"})
		return
	}

	if areaOrgID != orgID {
		c.JSON(http.StatusForbidden, gin.H{
			"error":  "Cannot create gateway for area in different organization",
			"detail": fmt.Sprintf("Area belongs to organization %d, but authorized for organization %d", areaOrgID, orgID),
		})
		return
	}

	// Set default scan_rate_ms if not provided.
	// Floor at 100ms: drivers feed this straight into time.NewTicker, which
	// panics on non-positive intervals — a persisted 0 causes a crash loop.
	scanRateMs := req.ScanRateMs
	if scanRateMs == 0 {
		scanRateMs = 1000
	}
	if scanRateMs < 100 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "scan_rate_ms must be >= 100"})
		return
	}

	// Set default zero_based to false (Standard Modbus is 1-based addressing)
	zeroBased := false
	if req.ZeroBased != nil {
		zeroBased = *req.ZeroBased
	}

	if _, err = req.check(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var agentArg interface{}
	if req.EdgeAgentID != nil && *req.EdgeAgentID != 0 {
		if status, msg := h.checkAgentBelongs(c, *req.EdgeAgentID, orgID); status != 0 {
			c.JSON(status, gin.H{"error": msg})
			return
		}
		agentArg = *req.EdgeAgentID
	}

	var gateway models.Gateway
	var agent sql.NullInt64
	id, err := newGatewayID(c.Request.Context(), h.db)
	if err == nil {
		req.ConnectionConfig, err = req.ConnectionConfig.Seal(crypto.GatewayKey(id), nil)
	}
	if err != nil {
		log.Printf("[GATEWAY] a new gateway: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create gateway"})
		return
	}
	err = h.db.QueryRow(
		`INSERT INTO gateways (area_id, name, driver_type, connection_config, scan_rate_ms, enabled, zero_based, edge_agent_id, latitude, longitude, id)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		 RETURNING id, area_id, name, driver_type, connection_config, scan_rate_ms, enabled, zero_based, created_at, edge_agent_id, latitude, longitude`,
		req.AreaID,
		req.Name,
		req.DriverType,
		req.ConnectionConfig,
		scanRateMs,
		req.Enabled == nil || *req.Enabled,
		zeroBased,
		agentArg,
		req.Latitude.v,
		req.Longitude.v,
		id,
	).Scan(&gateway.ID, &gateway.AreaID, &gateway.Name, &gateway.DriverType, &gateway.ConnectionConfig, &gateway.ScanRateMs, &gateway.Enabled, &gateway.ZeroBased, &gateway.CreatedAt, &agent, &gateway.Latitude, &gateway.Longitude)
	gateway.EdgeAgentID = nullableInt(agent)

	if err != nil {
		log.Printf("Failed to insert new gateway: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create gateway", "details": err.Error()})
		return
	}
	h.refreshRolesForArea(c.Request.Context(), gateway.AreaID)

	gateway.ConnectionConfig = gateway.ConnectionConfig.Masked()
	c.JSON(http.StatusCreated, gateway)
}

// List handles GET /api/gateways?area_id={id}
// Filters by organization from context (multi-tenant isolation)
// @Summary List gateways
// @Description Get a list of gateways for the specified area
// @Tags gateways
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param area_id query int true "Area ID"
// @Success 200 {array} GatewayWithHealth
// @Failure 400 {object} map[string]string "Invalid request"
// @Failure 403 {object} map[string]string "Forbidden"
// @Failure 404 {object} map[string]string "Area not found"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/gateways [get]
func (h *GatewaysHandler) List(c *gin.Context) {
	// Get organization ID from context (set by middleware)
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}

	areaIDStr := c.Query("area_id")

	var rows *sql.Rows
	var err error

	if areaIDStr != "" {
		// Case 1: Filter by Specific Area
		//
		// convErr, not err: ':=' here would declare a NEW err scoped to this
		// block, so the `rows, err = h.db.Query(...)` below would assign the
		// shadowed one while the `if err != nil` after the if/else kept reading
		// the outer (still nil) variable — a failed query would sail through
		// the check and `defer rows.Close()` would panic on a nil *sql.Rows.
		areaID, convErr := strconv.Atoi(areaIDStr)
		if convErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid area_id parameter"})
			return
		}

		// Verify the area_id belongs to the authorized organization
		var areaOrgID int
		err = h.db.QueryRow(
			"SELECT s.org_id FROM areas a JOIN sites s ON a.site_id = s.id WHERE a.id = $1",
			areaID,
		).Scan(&areaOrgID)
		if err != nil {
			if err == sql.ErrNoRows {
				c.JSON(http.StatusNotFound, gin.H{"error": "Area not found"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify area ownership"})
			return
		}

		if areaOrgID != orgID {
			c.JSON(http.StatusForbidden, gin.H{
				"error":  "Cannot query gateways for area in different organization",
				"detail": fmt.Sprintf("Area belongs to organization %d, but authorized for organization %d", areaOrgID, orgID),
			})
			return
		}

		rows, err = h.db.Query(
			"SELECT id, area_id, name, driver_type, connection_config, scan_rate_ms, enabled, zero_based, created_at, edge_agent_id, latitude, longitude FROM gateways WHERE area_id = $1 ORDER BY id",
			areaID,
		)
	} else {
		// Case 2: List All Gateways for Organization
		rows, err = h.db.Query(
			`SELECT g.id, g.area_id, g.name, g.driver_type, g.connection_config, g.scan_rate_ms, g.enabled, g.zero_based, g.created_at, g.edge_agent_id, g.latitude, g.longitude
			 FROM gateways g
			 JOIN areas a ON g.area_id = a.id
			 JOIN sites s ON a.site_id = s.id
			 WHERE s.org_id = $1
			 ORDER BY g.id`,
			orgID,
		)
	}

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query gateways"})
		return
	}
	defer rows.Close()

	gateways := []models.Gateway{}
	ids := []int{}
	for rows.Next() {
		var gateway models.Gateway
		var agent sql.NullInt64
		if err := rows.Scan(&gateway.ID, &gateway.AreaID, &gateway.Name, &gateway.DriverType, &gateway.ConnectionConfig, &gateway.ScanRateMs, &gateway.Enabled, &gateway.ZeroBased, &gateway.CreatedAt, &agent, &gateway.Latitude, &gateway.Longitude); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan gateway"})
			return
		}
		// Which box polls it. It was never returned, so the web UI showed every
		// gateway as unassigned and an edit could not show what it was.
		gateway.EdgeAgentID = nullableInt(agent)
		gateways = append(gateways, gateway)
		ids = append(ids, gateway.ID)
	}

	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Error iterating gateways"})
		return
	}

	reports := gatewayReports(h.redisClient, ids...)
	out := make([]GatewayWithHealth, len(gateways))
	for i := range gateways {
		out[i] = reports[gateways[i].ID].withHealth(&gateways[i])
	}
	c.JSON(http.StatusOK, out)
}

// Get handles GET /api/gateways/{id}
// @Summary Get a gateway
// @Description Get a single gateway by ID
// @Tags gateways
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Gateway ID"
// @Success 200 {object} GatewayWithHealth
// @Failure 400 {object} map[string]string "Invalid id"
// @Failure 403 {object} map[string]string "Forbidden"
// @Failure 404 {object} map[string]string "Gateway not found"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/gateways/{id} [get]
func (h *GatewaysHandler) Get(c *gin.Context) {
	// Get organization ID from context
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}

	id, ok := numericParam(c, "id")
	if !ok {
		return
	}

	var gateway models.Gateway
	var agent sql.NullInt64
	err := h.db.QueryRow(
		"SELECT id, area_id, name, driver_type, connection_config, scan_rate_ms, enabled, zero_based, created_at, edge_agent_id, latitude, longitude FROM gateways WHERE id = $1",
		id,
	).Scan(&gateway.ID, &gateway.AreaID, &gateway.Name, &gateway.DriverType, &gateway.ConnectionConfig, &gateway.ScanRateMs, &gateway.Enabled, &gateway.ZeroBased, &gateway.CreatedAt, &agent, &gateway.Latitude, &gateway.Longitude)
	gateway.EdgeAgentID = nullableInt(agent)

	if err != nil {
		if err == sql.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get gateway"})
		return
	}

	// Verify ownership
	var gatewayOrgID int
	err = h.db.QueryRow(
		"SELECT s.org_id FROM areas a JOIN sites s ON a.site_id = s.id WHERE a.id = $1",
		gateway.AreaID,
	).Scan(&gatewayOrgID)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify gateway ownership"})
		return
	}

	if gatewayOrgID != orgID {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied to gateway from another organization"})
		return
	}

	c.JSON(http.StatusOK, h.enrichGatewayWithHealth(&gateway))
}

// Delete handles DELETE /api/gateways/{id}
// @Summary Delete a gateway
// @Description Delete a gateway by ID (cascades to tags)
// @Tags gateways
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Gateway ID"
// @Success 204 "Gateway deleted"
// @Failure 400 {object} map[string]string "Invalid id"
// @Failure 403 {object} map[string]string "Forbidden"
// @Failure 404 {object} map[string]string "Gateway not found"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/gateways/{id} [delete]
func (h *GatewaysHandler) Delete(c *gin.Context) {
	// Get organization ID from context
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}

	id, ok := numericParam(c, "id")
	if !ok {
		return
	}

	// Check if gateway exists and check ownership
	var gatewayOrgID int
	err := h.db.QueryRow(`
		SELECT s.org_id 
		FROM gateways g
		JOIN areas a ON g.area_id = a.id
		JOIN sites s ON a.site_id = s.id 
		WHERE g.id = $1`, id).Scan(&gatewayOrgID)

	if err != nil {
		if err == sql.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check gateway"})
		return
	}

	if gatewayOrgID != orgID {
		c.JSON(http.StatusForbidden, gin.H{"error": "Cannot delete gateway from another organization"})
		return
	}

	// Nothing to clear on the broker by hand: the namespace sync clears the
	// tags' retained topics after the delete (internal/uns), and the
	// gateway's Sparkplug edge node announces its own death (NDEATH) when
	// driver-manager stops its driver; its births are never retained.

	// Manual Cascade Delete Transaction
	tx, err := h.db.Begin()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to start transaction"})
		return
	}
	defer tx.Rollback()

	// 1. Delete Tags
	_, err = tx.Exec("DELETE FROM tags WHERE gateway_id = $1", id)
	if err != nil {
		if !heldBack(c, err) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete related tags"})
		}
		return
	}

	// 3. Delete Gateway
	_, err = tx.Exec("DELETE FROM gateways WHERE id = $1", id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete gateway"})
		return
	}

	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to commit transaction"})
		return
	}

	// Publish reload command and clear health status
	if h.mqttClient != nil {
		// What the gateway last said of itself is retained: an empty message
		// takes it off the broker.
		if n, err := strconv.Atoi(id); err == nil {
			_ = h.mqttClient.PublishWithQoS(topics.Health(orgID, n), "", 1, true)
			_ = h.mqttClient.PublishWithQoS(topics.GatewayStatus(orgID, n), "", 1, true)
		}

		// Send final reload command (optional, mostly for driver manager if it's still listening)
		h.mqttClient.Publish(fmt.Sprintf("sys/command/reload/%s", id), "deleted")
	}

	c.Status(http.StatusNoContent)
}

// Update handles PUT /api/gateways/{id}
// Filters by organization from context (multi-tenant isolation)
// @Summary Update a gateway
// @Description Update a gateway by ID
// @Tags gateways
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Gateway ID"
// @Param request body UpdateGatewayRequest true "Gateway update request"
// @Success 200 {object} GatewayWithHealth
// @Failure 400 {object} map[string]string "Invalid request"
// @Failure 403 {object} map[string]string "Forbidden"
// @Failure 404 {object} map[string]string "Gateway not found"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/gateways/{id} [put]
func (h *GatewaysHandler) Update(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid gateway ID"})
		return
	}

	// Get organization ID from context
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}

	// Verify gateway ownership first
	var (
		gatewayOrgID int
		area         int
		current      string // the driver
		stored       models.ConnectionConfig
	)
	err = h.db.QueryRowContext(c.Request.Context(),
		`SELECT s.org_id, g.area_id, g.driver_type, g.connection_config
		 FROM gateways g
		 JOIN areas a ON g.area_id = a.id
		 JOIN sites s ON a.site_id = s.id
		 WHERE g.id = $1`,
		id,
	).Scan(&gatewayOrgID, &area, &current, &stored)
	if err != nil {
		if err == sql.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify gateway ownership"})
		return
	}

	if gatewayOrgID != orgID {
		c.JSON(http.StatusForbidden, gin.H{
			"error":  "Cannot update gateway from different organization",
			"detail": fmt.Sprintf("Gateway belongs to organization %d, but authorized for organization %d", gatewayOrgID, orgID),
		})
		return
	}

	var req UpdateGatewayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// A gateway of calculated tags (internal/calc) keeps its type, and no
	// gateway becomes one: the API of the calculated tags makes them.
	driver := current
	if req.DriverType != nil {
		if current == calc.DriverType || *req.DriverType == calc.DriverType {
			if *req.DriverType != current {
				c.JSON(http.StatusBadRequest, gin.H{"error": "a gateway of calculated tags keeps its type, and no gateway becomes one"})
				return
			}
			req.DriverType = nil
		}
	}
	if req.DriverType != nil {
		if err = models.CheckDriverType(*req.DriverType); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		driver = *req.DriverType
	}
	key := crypto.GatewayKey(id)
	connection, _ := stored.Open(key) // one that is lost stays, and the driver says so
	if req.ConnectionConfig != nil {
		// The secrets the caller did not change come back masked: they keep
		// their stored value.
		var missing []string
		if connection, missing = req.ConnectionConfig.Unmask(connection); len(missing) > 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": maskedSecretsError(missing)})
			return
		}
	}
	if req.ConnectionConfig != nil || driver != current {
		if err = checkConnection(c.Request.Context(), driver, connection); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}

	// Build dynamic update query
	updates := []string{}
	args := []interface{}{}
	argPos := 1

	if req.AreaID != nil && *req.AreaID != area {
		if err = sameOrganization(c.Request.Context(), h.db, area, *req.AreaID); errors.Is(err, errOtherArea) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		} else if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify area ownership"})
			return
		}
		updates = append(updates, "area_id = $"+strconv.Itoa(argPos))
		args = append(args, *req.AreaID)
		argPos++
	}
	if req.Name != nil {
		updates = append(updates, "name = $"+strconv.Itoa(argPos))
		args = append(args, *req.Name)
		argPos++
	}
	if req.DriverType != nil {
		updates = append(updates, "driver_type = $"+strconv.Itoa(argPos))
		args = append(args, *req.DriverType)
		argPos++
	}
	if req.ConnectionConfig != nil {
		updates = append(updates, "connection_config = $"+strconv.Itoa(argPos))
		// Convert to JSON to ensure proper serialization for PostgreSQL JSONB
		var configJSON []byte
		if connection, err = connection.Seal(key, stored); err == nil {
			configJSON, err = json.Marshal(connection)
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to serialize connection config"})
			return
		}
		args = append(args, configJSON)
		argPos++
	}
	if req.ScanRateMs != nil {
		// Same floor as Create: a persisted non-positive value makes every
		// driver's time.NewTicker panic in a crash loop.
		if *req.ScanRateMs < 100 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "scan_rate_ms must be >= 100"})
			return
		}
		updates = append(updates, "scan_rate_ms = $"+strconv.Itoa(argPos))
		args = append(args, *req.ScanRateMs)
		argPos++
	}
	if req.Enabled != nil {
		updates = append(updates, "enabled = $"+strconv.Itoa(argPos))
		args = append(args, *req.Enabled)
		argPos++
	}
	if req.ZeroBased != nil {
		updates = append(updates, "zero_based = $"+strconv.Itoa(argPos))
		args = append(args, *req.ZeroBased)
		argPos++
	}
	placed, err := req.check()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if placed {
		updates = append(updates, "latitude = $"+strconv.Itoa(argPos), "longitude = $"+strconv.Itoa(argPos+1))
		args = append(args, req.Latitude.v, req.Longitude.v)
		argPos += 2
	}

	if req.EdgeAgentID != nil {
		// The box has to belong to the same organization as the gateway.
		// Without this check an admin of one tenant could hand their gateway
		// to another tenant's box, which would then be handed its address,
		// its tags and its credentials on the next configuration pull.
		if *req.EdgeAgentID != 0 {
			if status, msg := h.checkAgentBelongs(c, *req.EdgeAgentID, orgID); status != 0 {
				c.JSON(status, gin.H{"error": msg})
				return
			}
		}

		updates = append(updates, "edge_agent_id = $"+strconv.Itoa(argPos))
		if *req.EdgeAgentID == 0 {
			args = append(args, nil)
		} else {
			args = append(args, *req.EdgeAgentID)
		}
		argPos++
	}

	if len(updates) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No fields to update"})
		return
	}

	// Add WHERE parameter
	args = append(args, id)
	query := "UPDATE gateways SET " + updates[0]
	for i := 1; i < len(updates); i++ {
		query += ", " + updates[i]
	}
	query += " WHERE id = $" + strconv.Itoa(argPos) + " RETURNING id, area_id, name, driver_type, connection_config, scan_rate_ms, enabled, zero_based, created_at, latitude, longitude"

	var gateway models.Gateway
	err = h.db.QueryRow(query, args...).Scan(
		&gateway.ID, &gateway.AreaID, &gateway.Name, &gateway.DriverType,
		&gateway.ConnectionConfig, &gateway.ScanRateMs, &gateway.Enabled, &gateway.ZeroBased, &gateway.CreatedAt,
		&gateway.Latitude, &gateway.Longitude,
	)

	if err != nil {
		if err == sql.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update gateway"})
		return
	}

	h.refreshRolesForArea(c.Request.Context(), gateway.AreaID)

	// Publish reload command to MQTT
	if h.mqttClient != nil {
		topic := fmt.Sprintf("sys/command/reload/%d", gateway.ID)
		if err := h.mqttClient.Publish(topic, "reload"); err != nil {
			log.Printf("[WARN] Failed to send reload command to gateway %d: %v", gateway.ID, err)
			// Don't fail the request - the driver will reload on next periodic refresh
		}

		// If explicitly disabled, forcefully publish offline status so historian records gap and event
		if req.Enabled != nil && !*req.Enabled {
			healthTopic := topics.Health(orgID, gateway.ID)
			h.mqttClient.PublishWithQoS(healthTopic, "offline", 1, true)
		}
	}

	// Enrich with health status from Redis
	gatewayWithHealth := h.enrichGatewayWithHealth(&gateway)

	c.JSON(http.StatusOK, gatewayWithHealth)
}

// TestConnection handles POST /api/gateways/{id}/test
// @Summary Test gateway connection
// @Description Reach the gateway's device from the server: a session on an OPC UA server, a TCP connection to the devices that take one. For the others (serial lines, UDP protocols, devices that publish on the platform's broker) the answer says to look at the gateway's diagnostics
// @Tags gateways
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Gateway ID"
// @Success 200 {object} reached
// @Failure 404 {object} map[string]string "Gateway not found"
// @Router /api/gateways/{id}/test [post]
func (h *GatewaysHandler) TestConnection(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid gateway ID"})
		return
	}
	if !h.gatewayVisible(c, id) {
		return
	}
	var driver string
	var connection models.ConnectionConfig
	if err = h.db.QueryRowContext(c.Request.Context(), `SELECT driver_type, connection_config FROM gateways WHERE id = $1`, id).
		Scan(&driver, &connection); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
		return
	}
	var found reached
	if connection, err = openConnection(id, connection); err == nil {
		found, err = h.reach(c.Request.Context(), id, driver, connection)
	}
	if err != nil {
		log.Printf("[GATEWAY] connection test of gateway %d: %v", id, err)
		found.Message = unreachableMessage(err.Error(), err)
		if netguard.IsBlocked(err) {
			found.Code = "blocked"
		}
	}
	found.Success = err == nil
	c.JSON(http.StatusOK, found)
}

// reached is what the test of a gateway's connection found: Code for a page
// to say it in the language of who reads, empty for a connection that is not
// configured well, and Message in English.
type reached struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Code    string `json:"code,omitempty"` // answers, opcua_session, simulated, only_driver, own_broker; no_answer, opcua_failed, blocked
	Address string `json:"address,omitempty"`
}

// checkConnection checks a connection before it is saved: as its driver reads
// it, and the script it has, if any, by loading it.
func checkConnection(ctx context.Context, driver string, connection models.ConnectionConfig) error {
	if err := tagaddr.CheckConnection(driver, connection); err != nil {
		return err
	}
	if script, _ := connection["decoder_script"].(string); strings.TrimSpace(script) != "" {
		return decoder.CheckApart(ctx, script)
	}
	return nil
}

// reach tries a gateway's connection from this server, and says what it found.
// What only the driver can try, wired to the device or listening on the
// plant's network, is left to the driver's diagnostics.
func (h *GatewaysHandler) reach(ctx context.Context, id int, driver string, connection models.ConnectionConfig) (reached, error) {
	const look = ": start the gateway and read its diagnostics"
	if err := tagaddr.CheckConnection(driver, connection); err != nil {
		return reached{}, err
	}
	if on, _ := connection["simulation"].(bool); on {
		return reached{Code: "simulated", Message: "The gateway is simulated: there is no device to reach"}, nil
	}
	if driver == "OPC_UA" {
		// With a session, as the driver opens it: a port that answers says
		// nothing of the security, the user and the certificates.
		client, err := h.openOPCUA(ctx, id, connection)
		if err != nil {
			return reached{Code: "opcua_failed"}, fmt.Errorf("OPC UA connection failed: %w", err)
		}
		client.Close()
		return reached{Code: "opcua_session", Message: "Connected to the OPC UA server"}, nil
	}
	at, err := tagaddr.Locate(driver, models.DeviceConnection(connection, false))
	switch {
	case err != nil:
		return reached{}, err
	case at.Network != "tcp":
		return reached{Code: "only_driver", Message: "This server cannot try a serial line or a UDP protocol" + look}, nil
	case at.Address == "":
		return reached{Code: "own_broker", Message: "The devices publish on the platform's own broker: there is nothing to reach"}, nil
	}
	if err := deviceReachable(ctx, at.Address); err != nil {
		return reached{Code: "no_answer", Address: at.Address}, fmt.Errorf("no answer from %s: %w", at.Address, err)
	}
	return reached{Code: "answers", Address: at.Address,
		Message: at.Address + " answers. Whether the driver can read it is in the gateway's diagnostics"}, nil
}

// deviceReachable opens and closes a TCP connection to a device whose address an
// organization configured, under the same policy as every other outbound
// connection of that kind (internal/netguard).
func deviceReachable(ctx context.Context, hostPort string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := netguard.Default.DialContext(ctx, "tcp", hostPort)
	if err != nil {
		return err
	}
	return conn.Close()
}

// unreachableMessage tells an address this server refuses to call apart from
// a device that does not answer: the first is no fault of the device, and the
// box in the plant may well reach it.
func unreachableMessage(message string, err error) string {
	if netguard.IsBlocked(err) {
		return "This server does not connect to that address (outbound policy). " +
			"If the device is on the plant's network, start the gateway and read its health status instead."
	}
	return message
}

func maskedSecretsError(fields []string) string {
	sort.Strings(fields)
	return "enter the value of " + strings.Join(fields, ", ") + ": a masked secret cannot be copied"
}

// BrowseNodes handles POST /api/gateways/{id}/browse
// Connects to an OPC UA server and browses child nodes from a given parent
func (h *GatewaysHandler) BrowseNodes(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid gateway ID"})
		return
	}

	// Parse request body
	var req struct {
		NodeID string `json:"node_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		req.NodeID = "i=84" // Default: Root Objects folder
	}
	if req.NodeID == "" {
		req.NodeID = "i=84"
	}
	// Another organization's gateway: its server and its credentials are not
	// the caller's to use.
	if !h.gatewayVisible(c, id) {
		return
	}

	// Fetch gateway config
	var driverType string
	var config models.ConnectionConfig
	if err = h.db.QueryRowContext(c.Request.Context(), "SELECT driver_type, connection_config FROM gateways WHERE id = $1", id).
		Scan(&driverType, &config); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
		return
	}

	if driverType != "OPC_UA" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Browse is only supported for OPC_UA gateways"})
		return
	}
	if config, err = openConnection(id, config); err != nil {
		c.JSON(http.StatusOK, gin.H{"error": err.Error(), "nodes": []interface{}{}})
		return
	}

	client, err := h.openOPCUA(c.Request.Context(), id, config)
	if err != nil {
		log.Printf("[GATEWAY] OPC UA browse of gateway %d: %v", id, err)
		c.JSON(http.StatusOK, gin.H{
			"error": unreachableMessage("Failed to connect to the OPC UA server: "+err.Error(), err), "nodes": []interface{}{}})
		return
	}
	defer client.Close()

	nodes, err := client.Browse(c.Request.Context(), req.NodeID)
	if err != nil {
		log.Printf("[GATEWAY] OPC UA browse failed for node %s: %v", req.NodeID, err)
		c.JSON(http.StatusOK, gin.H{"error": "OPC UA browse failed: " + err.Error(), "nodes": []interface{}{}})
		return
	}

	c.JSON(http.StatusOK, gin.H{"nodes": nodes})
}

// openOPCUA opens a session with a gateway's server as its driver does: the
// same security, user and client certificate.
func (h *GatewaysHandler) openOPCUA(ctx context.Context, id int, config map[string]interface{}) (*opcuaclient.Client, error) {
	conn, err := opcuaclient.ParseConfig(config)
	if err != nil {
		return nil, err
	}
	conn.Dialer = netguard.Default.Dialer(conn.Timeout)
	return opcuaclient.Look(ctx, h.db, id, &conn)
}

func nullableInt(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}

// checkAgentBelongs verifies a box belongs to the organization a gateway is
// being given to it in. Without it an admin of one tenant could hand their
// gateway to another tenant's box, which would then be handed its address, its
// tags and its credentials on the next configuration pull. Returns a zero
// status when the box is fine.
func (h *GatewaysHandler) checkAgentBelongs(c *gin.Context, agentID, orgID int) (int, string) {
	var agentOrgID int
	err := h.db.QueryRowContext(c.Request.Context(),
		`SELECT org_id FROM edge_agents WHERE id = $1`, agentID).Scan(&agentOrgID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && agentOrgID != orgID) {
		return http.StatusBadRequest, "unknown edge agent for this organization"
	}
	if err != nil {
		return http.StatusInternalServerError, "failed to verify the edge agent"
	}
	return 0, ""
}

// gatewayVisible reports whether the caller may act on gateway id: a global
// admin with no organization selected on any, everyone else on their
// organization's only. It answers the request itself when not.
func (h *GatewaysHandler) gatewayVisible(c *gin.Context, id int) bool {
	orgFilter := middleware.GetOrgFilterForQuery(c)
	if orgFilter == nil {
		return true
	}
	var org int
	err := h.db.QueryRowContext(c.Request.Context(), `
		SELECT s.org_id FROM gateways g
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE g.id = $1`, id).Scan(&org)
	if err != nil || org != *orgFilter {
		c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
		return false
	}
	return true
}

// OPCUACertificate handles GET /api/gateways/{id}/opcua-certificate: the
// client certificate the gateway presents to its OPC UA server, made if it
// has none yet. The server's administrator imports it into the trust list
// (most servers reject an unknown client certificate on a signed or
// encrypted endpoint). ?format=der downloads it as a .der file, the format
// most servers import; otherwise JSON with the PEM and the thumbprint.
func (h *GatewaysHandler) OPCUACertificate(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid gateway ID"})
		return
	}
	if !h.gatewayVisible(c, id) {
		return
	}
	var driverType string
	var raw []byte
	if qerr := h.db.QueryRowContext(c.Request.Context(),
		`SELECT driver_type, connection_config FROM gateways WHERE id = $1`, id).Scan(&driverType, &raw); qerr != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
		return
	}
	if driverType != "OPC_UA" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Only OPC UA gateways have a client certificate"})
		return
	}
	var cc map[string]interface{}
	_ = json.Unmarshal(raw, &cc)
	endpoint, _ := cc["endpoint"].(string)
	identity, uri, err := opcuaclient.LoadOrCreateIdentity(c.Request.Context(), h.db, id,
		[]string{opcuaclient.EndpointHost(endpoint), "localhost"})
	if err != nil {
		log.Printf("[GATEWAY] OPC UA client certificate for gateway %d: %v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read the client certificate"})
		return
	}
	if c.Query("format") == "der" {
		c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="openedge-gateway-%d.der"`, id))
		c.Data(http.StatusOK, "application/pkix-cert", identity.CertDER)
		return
	}
	resp := gin.H{
		"application_uri": uri,
		"thumbprint":      identity.Thumbprint(),
		"certificate_pem": string(identity.CertPEM()),
	}
	// The server certificate the gateway trusts, pinned or first seen.
	if pinned, _ := cc["server_thumbprint"].(string); strings.TrimSpace(pinned) != "" {
		resp["server_thumbprint"] = strings.TrimSpace(pinned)
		resp["server_pinned"] = true
	} else if thumb, since, terr := opcuaclient.TrustedServer(c.Request.Context(), h.db, id); terr == nil && thumb != "" {
		resp["server_thumbprint"] = thumb
		resp["server_trusted_at"] = since
	}
	c.JSON(http.StatusOK, resp)
}

// ResetOPCUAServerTrust handles DELETE /api/gateways/{id}/opcua-server-trust:
// forget the server certificate the gateway trusted on first use, so the next
// connection trusts the one the server presents then — what a renewed server
// certificate needs. A certificate pinned in the gateway's settings is not
// affected.
func (h *GatewaysHandler) ResetOPCUAServerTrust(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid gateway ID"})
		return
	}
	if !h.gatewayVisible(c, id) {
		return
	}
	if err := opcuaclient.ResetServerTrust(c.Request.Context(), h.db, id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reset the server trust"})
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: "gateway.opcua_server_trust_reset", Success: true,
		Details: map[string]interface{}{"gateway_id": id}})
	if h.mqttClient != nil {
		_ = h.mqttClient.Publish(fmt.Sprintf("sys/command/reload/%d", id), "reload")
	}
	c.Status(http.StatusNoContent)
}
