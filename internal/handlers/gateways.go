package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/netguard"
	opcuaclient "github.com/ralph/industrial-edge-middleware/internal/opcua"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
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
	Enabled          *bool                   `json:"enabled"`    // Optional, default true: false stores it switched off
	// EdgeAgentID gives the new gateway to one of the organization's boxes; 0
	// or absent leaves it to the server. It was accepted only on update, so a
	// gateway created with a box chosen in the form went to the server.
	EdgeAgentID *int `json:"edge_agent_id"`
}

// UpdateGatewayRequest represents the request body for updating a gateway
type UpdateGatewayRequest struct {
	Name             *string                  `json:"name"`
	DriverType       *string                  `json:"driver_type"`
	ConnectionConfig *models.ConnectionConfig `json:"connection_config"`
	ScanRateMs       *int                     `json:"scan_rate_ms"`
	Enabled          *bool                    `json:"enabled"`
	ZeroBased        *bool                    `json:"zero_based"`

	// Map placement. Nil leaves the coordinates alone; both must arrive
	// together — one without the other would put the gateway in the sea.
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`

	// EdgeAgentID assigns this gateway to one of the organization's boxes.
	// Zero unassigns it: a nil pointer already means "leave it alone", so
	// there has to be a value that means "nobody", or a gateway could be
	// assigned and never released.
	EdgeAgentID *int `json:"edge_agent_id"`
}

// GatewayHealthStatus represents the health status from Redis
type GatewayHealthStatus struct {
	Status   string `json:"status"`    // "online" or "offline"
	LastSeen int64  `json:"last_seen"` // Unix timestamp in milliseconds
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
	ConnectionStatus string                  `json:"connection_status,omitempty"` // "online" or "offline"
	LastSeen         *int64                  `json:"last_seen,omitempty"`         // Unix timestamp in milliseconds
	// EdgeAgentID is the box that polls this gateway; absent means the server.
	// It was read from the database and then dropped here, so the UI showed
	// every gateway as the server's and an edit could not show the assignment.
	EdgeAgentID *int `json:"edge_agent_id,omitempty"`
	// Map placement, decimal degrees. Omitted when the gateway has none.
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
}

// getGatewayHealth retrieves the health status for a gateway from Redis
func (h *GatewaysHandler) getGatewayHealth(gatewayID int) (string, *int64) {
	if h.redisClient == nil {
		log.Printf("[GATEWAY_HEALTH] Redis client is nil for gateway %d", gatewayID)
		return "offline", nil
	}

	key := fmt.Sprintf("gateway_health:%d", gatewayID)
	healthJSON, err := h.redisClient.Get(key)
	if errors.Is(err, redis.ErrUnavailable) {
		return "unknown", nil // nothing can be said of the gateway
	}
	if err != nil {
		// No health status found - assume offline
		log.Printf("[GATEWAY_HEALTH] No Redis key found for gateway %d (key: %s), error: %v", gatewayID, key, err)
		return "offline", nil
	}

	log.Printf("[GATEWAY_HEALTH] Found Redis data for gateway %d: %s", gatewayID, healthJSON)

	var health GatewayHealthStatus
	if err := json.Unmarshal([]byte(healthJSON), &health); err != nil {
		log.Printf("[GATEWAY_HEALTH] Failed to parse JSON for gateway %d: %v", gatewayID, err)
		return "offline", nil
	}

	log.Printf("[GATEWAY_HEALTH] Gateway %d status: %s", gatewayID, health.Status)
	return health.Status, &health.LastSeen
}

// enrichGatewayWithHealth adds health status to a gateway
func (h *GatewaysHandler) enrichGatewayWithHealth(gateway models.Gateway) GatewayWithHealth {
	status, lastSeen := h.getGatewayHealth(gateway.ID)

	return GatewayWithHealth{
		ID:               gateway.ID,
		AreaID:           gateway.AreaID,
		Name:             gateway.Name,
		DriverType:       gateway.DriverType,
		ConnectionConfig: gateway.ConnectionConfig.Masked(),
		ScanRateMs:       gateway.ScanRateMs,
		Enabled:          gateway.Enabled,
		ZeroBased:        gateway.ZeroBased,
		CreatedAt:        gateway.CreatedAt,
		ConnectionStatus: status,
		LastSeen:         lastSeen,
		EdgeAgentID:      gateway.EdgeAgentID,
		Latitude:         gateway.Latitude,
		Longitude:        gateway.Longitude,
	}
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

	// Validate driver_type
	validDriverTypes := map[string]bool{"S7": true, "MODBUS_TCP": true, "MQTT": true, "OPC_UA": true, "LORAWAN": true, "BACNET_IP": true, "KNX_IP": true, "MBUS": true, "SNMP": true, "ETHERNET_IP": true, "WMBUS": true, "IEC_104": true, "DNP3": true}
	if !validDriverTypes[req.DriverType] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "driver_type must be 'S7', 'MODBUS_TCP', 'MQTT', 'OPC_UA', 'LORAWAN', 'BACNET_IP', 'KNX_IP', 'MBUS', 'SNMP', 'ETHERNET_IP', 'WMBUS', 'IEC_104' or 'DNP3'"})
		return
	}

	// For non-MQTT/non-OPC_UA/non-LORAWAN drivers, connection_config with IP is required.
	// A BACnet gateway is a network, found by broadcast: it needs no address.
	noIPDrivers := map[string]bool{"MQTT": true, "OPC_UA": true, "LORAWAN": true, "BACNET_IP": true, "KNX_IP": true, "MBUS": true, "SNMP": true, "ETHERNET_IP": true, "WMBUS": true, "IEC_104": true, "DNP3": true}
	if !noIPDrivers[req.DriverType] && len(req.ConnectionConfig) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "connection_config is required for this driver type"})
		return
	}

	// For MQTT, ensure connection_config is at least an empty object
	if req.ConnectionConfig == nil {
		req.ConnectionConfig = models.ConnectionConfig{}
	}
	// A configuration copied from another gateway carries masks, not secrets.
	config, missing := req.ConnectionConfig.Unmask(nil)
	if len(missing) > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": maskedSecretsError(missing)})
		return
	}
	req.ConnectionConfig = config
	if err := validateDecoderConfig(req.ConnectionConfig); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := validateDriverConfig(req.DriverType, req.ConnectionConfig); err != nil {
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
	err = h.db.QueryRow(
		`INSERT INTO gateways (area_id, name, driver_type, connection_config, scan_rate_ms, enabled, zero_based, edge_agent_id)
		 VALUES ($1, $2, $3, $4, $5, $8, $6, $7)
		 RETURNING id, area_id, name, driver_type, connection_config, scan_rate_ms, enabled, zero_based, created_at, edge_agent_id, latitude, longitude`,
		req.AreaID,
		req.Name,
		req.DriverType,
		req.ConnectionConfig,
		scanRateMs,
		zeroBased,
		agentArg,
		req.Enabled == nil || *req.Enabled,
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

	// Empty (non-nil) slice: with zero rows a nil slice would serialize as
	// JSON `null`, and the frontend maps over this response directly
	// (e.g. UDTInstancesPage gateways.map) — "Cannot read properties of
	// null (reading 'map')" on a fresh install.
	gatewaysWithHealth := []GatewayWithHealth{}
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
		// Enrich with health status from Redis
		gatewaysWithHealth = append(gatewaysWithHealth, h.enrichGatewayWithHealth(gateway))
	}

	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Error iterating gateways"})
		return
	}

	c.JSON(http.StatusOK, gatewaysWithHealth)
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

	c.JSON(http.StatusOK, h.enrichGatewayWithHealth(gateway))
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
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete related tags"})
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
		// Clear retained health status message by sending empty payload with retained=true
		// This prevents "ghost" gateways from appearing in logs after deletion
		h.mqttClient.PublishWithQoS(fmt.Sprintf("sys/health/%s", id), "", 1, true)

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
	var gatewayOrgID int
	err = h.db.QueryRow(
		`SELECT s.org_id
		 FROM gateways g
		 JOIN areas a ON g.area_id = a.id
		 JOIN sites s ON a.site_id = s.id
		 WHERE g.id = $1`,
		id,
	).Scan(&gatewayOrgID)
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
	if req.ConnectionConfig != nil {
		// The secrets the caller did not change come back masked: they keep
		// their stored value.
		var stored models.ConnectionConfig
		if sErr := h.db.QueryRowContext(c.Request.Context(),
			`SELECT connection_config FROM gateways WHERE id = $1`, id).Scan(&stored); sErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read the gateway"})
			return
		}
		config, missing := req.ConnectionConfig.Unmask(stored)
		if len(missing) > 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": maskedSecretsError(missing)})
			return
		}
		req.ConnectionConfig = &config
		if vErr := validateDecoderConfig(*req.ConnectionConfig); vErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": vErr.Error()})
			return
		}
		driverType := ""
		if req.DriverType != nil {
			driverType = *req.DriverType
		} else {
			_ = h.db.QueryRowContext(c.Request.Context(), `SELECT driver_type FROM gateways WHERE id = $1`, id).Scan(&driverType)
		}
		if vErr := validateDriverConfig(driverType, *req.ConnectionConfig); vErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": vErr.Error()})
			return
		}
	}

	// Validate driver_type if provided
	validDriverTypesUpdate := map[string]bool{"S7": true, "MODBUS_TCP": true, "MQTT": true, "OPC_UA": true, "LORAWAN": true, "BACNET_IP": true, "KNX_IP": true, "MBUS": true, "SNMP": true, "ETHERNET_IP": true, "WMBUS": true, "IEC_104": true, "DNP3": true}
	// A gateway of calculated tags (internal/calc) keeps its type, and no
	// gateway becomes one: the API of the calculated tags makes them.
	if req.DriverType != nil {
		var current string
		_ = h.db.QueryRowContext(c.Request.Context(), `SELECT driver_type FROM gateways WHERE id = $1`, id).Scan(&current)
		if current == calc.DriverType || *req.DriverType == calc.DriverType {
			if *req.DriverType != current {
				c.JSON(http.StatusBadRequest, gin.H{"error": "a gateway of calculated tags keeps its type, and no gateway becomes one"})
				return
			}
			req.DriverType = nil
		}
	}
	if req.DriverType != nil && !validDriverTypesUpdate[*req.DriverType] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "driver_type must be 'S7', 'MODBUS_TCP', 'MQTT', 'OPC_UA', 'LORAWAN', 'BACNET_IP', 'KNX_IP', 'MBUS', 'SNMP', 'ETHERNET_IP', 'WMBUS', 'IEC_104' or 'DNP3'"})
		return
	}

	// Build dynamic update query
	updates := []string{}
	args := []interface{}{}
	argPos := 1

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
		configJSON, err := json.Marshal(*req.ConnectionConfig)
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
	// Map placement. One without the other would put the gateway in the sea,
	// so both must arrive together; a nil pointer leaves what is stored alone.
	if req.Latitude != nil && req.Longitude != nil {
		updates = append(updates, "latitude = $"+strconv.Itoa(argPos))
		args = append(args, *req.Latitude)
		argPos++
		updates = append(updates, "longitude = $"+strconv.Itoa(argPos))
		args = append(args, *req.Longitude)
		argPos++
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
	gatewayWithHealth := h.enrichGatewayWithHealth(gateway)

	c.JSON(http.StatusOK, gatewayWithHealth)
}

// TestConnection handles POST /api/gateways/{id}/test
// Checks basic TCP connectivity to the gateway
// @Summary Test gateway connection
// @Description Test TCP connection to the gateway
// @Tags gateways
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Gateway ID"
// @Success 200 {object} map[string]interface{}
// @Failure 404 {object} map[string]string "Gateway not found"
// @Router /api/gateways/{id}/test [post]
func (h *GatewaysHandler) TestConnection(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid gateway ID"})
		return
	}
	if !h.gatewayVisible(c, id) {
		return
	}

	// Fetch gateway config
	var ipAddress string
	var driverType string
	var connectionConfig []byte // JSONB

	err = h.db.QueryRow(
		"SELECT connection_config, driver_type FROM gateways WHERE id = $1",
		id,
	).Scan(&connectionConfig, &driverType)

	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
		return
	}

	// Parse config to get IP/Port
	// This uses a generic map because schema depends on driver
	var config map[string]interface{}
	if err := json.Unmarshal(connectionConfig, &config); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Invalid connection config"})
		return
	}

	// Basic TCP dial check
	target := ""

	// Handle OPC_UA separately — uses endpoint URL, not ip_address
	if driverType == "OPC_UA" {
		endpoint, _ := config["endpoint"].(string)
		if endpoint == "" {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "No OPC UA endpoint configured"})
			return
		}
		// Parse host:port from opc.tcp://host:port/path
		clean := strings.TrimPrefix(endpoint, "opc.tcp://")
		parts := strings.SplitN(clean, "/", 2)
		hostPort := parts[0]
		if !strings.Contains(hostPort, ":") {
			hostPort += ":4840" // default OPC UA port
		}
		if err := deviceReachable(c.Request.Context(), hostPort); err != nil {
			log.Printf("[GATEWAY] OPC UA connection test failed for %s: %v", hostPort, err)
			c.JSON(http.StatusOK, gin.H{"success": false, "message": unreachableMessage("OPC UA connection failed to "+hostPort, err)})
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "message": fmt.Sprintf("Successfully connected to OPC UA server at %s", hostPort)})
		return
	}

	if driverType == "MQTT" {
		// MQTT driver doesn't need TCP test to PLC IP - the PLC connects to our broker
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "MQTT driver: PLC publishes to the system broker. No direct connection to test."})
		return
	}

	if driverType == "LORAWAN" {
		// LoRaWAN devices connect to the Network Server (TTN/ChirpStack), not to us directly.
		// The driver subscribes to the LNS MQTT broker; no point-to-point test is possible here.
		host, _ := config["server_host"].(string)
		app, _ := config["application_id"].(string)
		c.JSON(http.StatusOK, gin.H{"success": true, "message": fmt.Sprintf("LoRaWAN driver configured for LNS %s (app: %s). Uplinks arrive via MQTT integration — no direct TCP test available.", host, app)})
		return
	}

	// A Modbus gateway on a serial line has no address to dial, and saying "No
	// IP address configured" about one is not a failed test — it is this
	// endpoint describing its own assumption as the operator's mistake.
	//
	// Nor can the serial port be probed from here: it is wired to the machine
	// running the DRIVER container, and this handler runs in core-api. A check
	// that opened /dev/ttyUSB0 in this process would report on the wrong
	// computer. So say what is true, the way the MQTT and LoRaWAN branches
	// above already do, and leave the verdict to the gateway's health.
	if driverType == "MODBUS_TCP" {
		transport, _ := config["transport"].(string)
		if transport == "" {
			transport, _ = config["mode"].(string)
		}
		if strings.EqualFold(strings.TrimSpace(transport), "rtu") {
			device, _ := config["device"].(string)
			if device == "" {
				device, _ = config["serial_port"].(string)
			}
			if strings.TrimSpace(device) == "" {
				c.JSON(http.StatusBadRequest, gin.H{
					"success": false,
					"message": "Modbus RTU: no serial device configured (e.g. /dev/ttyUSB0 or COM3)",
				})
				return
			}
			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"message": fmt.Sprintf("Modbus RTU on %s. A serial port is opened by the driver "+
					"container on the machine it is wired to, so it cannot be reached from here — "+
					"start the gateway and read its health status.", device),
			})
			return
		}
	}

	if val, ok := config["ip_address"].(string); ok {
		ipAddress = val
	} else {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "No IP address configured"})
		return
	}

	port := 0
	if driverType == "S7" {
		port = 102
	} else if driverType == "MODBUS_TCP" {
		if val, ok := config["port"].(float64); ok { // JSON numbers are float64
			port = int(val)
		} else {
			port = 502
		}
	}

	if port == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid port"})
		return
	}

	target = fmt.Sprintf("%s:%d", ipAddress, port)

	// Try to connect (timeout 2s)
	if err := deviceReachable(c.Request.Context(), target); err != nil {
		log.Printf("[GATEWAY] Connection test failed for %s: %v", target, err)
		c.JSON(http.StatusOK, gin.H{"success": false, "message": unreachableMessage("Connection failed to "+target, err)})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": fmt.Sprintf("Successfully connected to %s", target)})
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
	var connectionConfig []byte

	err = h.db.QueryRow(
		"SELECT driver_type, connection_config FROM gateways WHERE id = $1",
		id,
	).Scan(&driverType, &connectionConfig)

	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Gateway not found"})
		return
	}

	if driverType != "OPC_UA" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Browse is only supported for OPC_UA gateways"})
		return
	}

	// Parse connection config
	var config map[string]interface{}
	if err := json.Unmarshal(connectionConfig, &config); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Invalid connection config"})
		return
	}

	endpoint, _ := config["endpoint"].(string)
	if endpoint == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No OPC UA endpoint configured"})
		return
	}

	browseHost := strings.SplitN(strings.TrimPrefix(endpoint, "opc.tcp://"), "/", 2)[0]
	if _, _, splitErr := net.SplitHostPort(browseHost); splitErr != nil {
		browseHost += ":4840"
	}
	if dialErr := deviceReachable(c.Request.Context(), browseHost); dialErr != nil {
		log.Printf("[GATEWAY] OPC UA browse: %s not reachable: %v", browseHost, dialErr)
		c.JSON(http.StatusOK, gin.H{
			"error": unreachableMessage("Failed to connect to OPC UA server at "+browseHost, dialErr), "nodes": []interface{}{}})
		return
	}

	// A temporary client connected as the driver is: the same security, user
	// and client certificate. Browse used to connect anonymously without
	// security, so a secured server could be read by the driver and not here.
	conn := opcuaclient.ConfigFromConnection(config)
	if conn.NeedsIdentity() && conn.CertFile == "" {
		identity, uri, idErr := opcuaclient.LoadOrCreateIdentity(c.Request.Context(), h.db, id,
			[]string{opcuaclient.EndpointHost(endpoint), "localhost"})
		if idErr != nil {
			log.Printf("[GATEWAY] OPC UA client certificate for gateway %d: %v", id, idErr)
			c.JSON(http.StatusOK, gin.H{"error": "OPC UA client certificate unavailable", "nodes": []interface{}{}})
			return
		}
		conn.Identity, conn.ApplicationURI = identity, uri
	}
	conn.TrustServer = opcuaclient.TrustOnFirstUse(h.db, id)
	conn.Dialer = netguard.Default.Dialer(5 * time.Second)
	client := opcuaclient.NewClient(conn)

	if err := client.Connect(); err != nil {
		log.Printf("[GATEWAY] OPC UA connect failed for %s: %v", endpoint, err)
		c.JSON(http.StatusOK, gin.H{"error": "Failed to connect to OPC UA server: " + err.Error(), "nodes": []interface{}{}})
		return
	}
	defer client.Disconnect()

	nodes, err := client.Browse(req.NodeID)
	if err != nil {
		log.Printf("[GATEWAY] OPC UA browse failed for node %s: %v", req.NodeID, err)
		c.JSON(http.StatusOK, gin.H{"error": "OPC UA browse failed", "nodes": []interface{}{}})
		return
	}

	c.JSON(http.StatusOK, gin.H{"nodes": nodes})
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
