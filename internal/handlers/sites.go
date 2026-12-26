package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
)

// Site represents a site in the system
type Site struct {
	ID        int    `json:"id" example:"1"`
	OrgID     int    `json:"org_id" example:"1"`
	Name      string `json:"name" example:"Factory 1"`
	CreatedAt string `json:"created_at" example:"2024-01-24T10:00:00Z"`
}

// SitesHandler handles site-related HTTP requests
type SitesHandler struct {
	db         *sql.DB
	mqttClient *mqtt.Client
	// Needed because a site is half of a Sparkplug group id: the broker ACLs
	// cannot be scoped to an organization until its sites are known, so every
	// change here narrows them. See refreshOrgMQTTRoles.
	dynsecClient *mqtt.DynsecClient
}

// NewSitesHandler creates a new sites handler
func NewSitesHandler(db *sql.DB, mqttClient *mqtt.Client, dynsecClient *mqtt.DynsecClient) *SitesHandler {
	return &SitesHandler{
		db:           db,
		mqttClient:   mqttClient,
		dynsecClient: dynsecClient,
	}
}

// CreateSiteRequest represents the request body for creating a site
type CreateSiteRequest struct {
	OrgID int    `json:"org_id" binding:"required"`
	Name  string `json:"name" binding:"required"`
	// Timezone: an IANA name, empty for the organization's.
	Timezone string `json:"timezone"`
}

// Create handles POST /api/sites
// @Summary Create a new site
// @Description Create a new site for the specified organization
// @Tags sites
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param request body CreateSiteRequest true "Site creation request"
// @Success 201 {object} Site
// @Failure 400 {object} map[string]string "Invalid request"
// @Failure 403 {object} map[string]string "Forbidden"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/sites [post]
func (h *SitesHandler) Create(c *gin.Context) {
	var req CreateSiteRequest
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

	// Verify the requested org_id matches the context org_id (multi-tenant isolation)
	if req.OrgID != orgID {
		c.JSON(http.StatusForbidden, gin.H{
			"error":  "Cannot create site for different organization",
			"detail": fmt.Sprintf("Request org_id (%d) does not match authorized organization (%d)", req.OrgID, orgID),
		})
		return
	}

	if err := h.checkSiteTopicName(c, orgID, 0, req.Name); err != nil {
		respondTopicNameError(c, err)
		return
	}
	tz, tzErr := orgzone.Normalize(req.Timezone)
	if tzErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": tzErr.Error()})
		return
	}

	var site models.Site
	err := h.db.QueryRow(
		"INSERT INTO sites (org_id, name, timezone) VALUES ($1, $2, NULLIF($3,'')) RETURNING id, org_id, name, created_at, COALESCE(timezone,'')",
		req.OrgID,
		req.Name,
		tz,
	).Scan(&site.ID, &site.OrgID, &site.Name, &site.CreatedAt, &site.Timezone)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create site"})
		return
	}

	// A new site widens what this organization publishes on, and the broker
	// grant has to follow it or the Sparkplug traffic for this site is refused.
	refreshOrgMQTTRoles(c.Request.Context(), h.db, h.dynsecClient, orgID)

	c.JSON(http.StatusCreated, site)
}

// List handles GET /api/sites
// Filters by organization from context (multi-tenant isolation)
// @Summary List sites
// @Description Get a list of sites for the authorized organization
// @Tags sites
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Success 200 {array} Site
// @Failure 403 {object} map[string]string "Forbidden"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/sites [get]
func (h *SitesHandler) List(c *gin.Context) {
	// Get organization ID from context (set by middleware)
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}

	rows, err := h.db.QueryContext(c.Request.Context(),
		"SELECT id, org_id, name, created_at, COALESCE(timezone,'') FROM sites WHERE org_id = $1 AND "+plantscope.From(c).Sites("id")+" ORDER BY id", // #nosec G202 -- the account's own ids, integers read from the database
		orgID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query sites"})
		return
	}
	defer rows.Close()

	// Empty (non-nil) slice: a nil slice serializes as JSON `null`, which
	// crashes frontend pages that map over the response (SitesPage).
	sites := []models.Site{}
	for rows.Next() {
		var site models.Site
		if err := rows.Scan(&site.ID, &site.OrgID, &site.Name, &site.CreatedAt, &site.Timezone); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan site"})
			return
		}
		sites = append(sites, site)
	}

	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Error iterating sites"})
		return
	}

	c.JSON(http.StatusOK, sites)
}

// Get handles GET /api/sites/{id}
// @Summary Get a site
// @Description Get a single site by ID
// @Tags sites
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Site ID"
// @Success 200 {object} Site
// @Failure 400 {object} map[string]string "Invalid id"
// @Failure 403 {object} map[string]string "Forbidden"
// @Failure 404 {object} map[string]string "Site not found"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/sites/{id} [get]
func (h *SitesHandler) Get(c *gin.Context) {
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

	var site models.Site
	err := h.db.QueryRow(
		"SELECT id, org_id, name, created_at, COALESCE(timezone,'') FROM sites WHERE id = $1",
		id,
	).Scan(&site.ID, &site.OrgID, &site.Name, &site.CreatedAt, &site.Timezone)

	if err != nil {
		if err == sql.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "Site not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get site"})
		return
	}

	// Multi-tenant check
	if site.OrgID != orgID {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied to site from another organization"})
		return
	}

	if !plantscope.From(c).Site(site.ID) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Site not found"})
		return
	}

	c.JSON(http.StatusOK, site)
}

// Delete handles DELETE /api/sites/{id}
// @Summary Delete a site
// @Description Delete a site by ID (cascades to areas, gateways, tags)
// @Tags sites
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Site ID"
// @Success 204 "Site deleted"
// @Failure 400 {object} map[string]string "Invalid id"
// @Failure 403 {object} map[string]string "Forbidden"
// @Failure 404 {object} map[string]string "Site not found"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/sites/{id} [delete]
func (h *SitesHandler) Delete(c *gin.Context) {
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

	// Check if site exists and belongs to org
	var siteOrgID int
	err := h.db.QueryRow("SELECT org_id FROM sites WHERE id = $1", id).Scan(&siteOrgID)
	if err != nil {
		if err == sql.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "Site not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check site"})
		return
	}

	if siteOrgID != orgID {
		c.JSON(http.StatusForbidden, gin.H{"error": "Cannot delete site from another organization"})
		return
	}

	// Manual Cascade Delete Transaction
	tx, err := h.db.Begin()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to start transaction"})
		return
	}
	defer tx.Rollback()

	if siteID, _ := strconv.Atoi(id); keepsAccountsLimited(c, siteID, tx, plantscope.FreedWithoutSite) {
		return
	}

	// 1. Delete Alarms (via tags -> gateways -> areas)
	_, err = tx.Exec(`
		DELETE FROM alarms WHERE tag_id IN (
			SELECT t.id FROM tags t
			JOIN gateways g ON t.gateway_id = g.id
			JOIN areas a ON g.area_id = a.id
			WHERE a.site_id = $1
		)`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete related alarms"})
		return
	}

	// 2. Delete Tags
	_, err = tx.Exec(`
		DELETE FROM tags WHERE gateway_id IN (
			SELECT g.id FROM gateways g
			JOIN areas a ON g.area_id = a.id
			WHERE a.site_id = $1
		)`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete related tags"})
		return
	}

	// 3. Delete Gateways
	_, err = tx.Exec(`
		DELETE FROM gateways WHERE area_id IN (
			SELECT id FROM areas WHERE site_id = $1
		)`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete related gateways"})
		return
	}

	// 4. Delete Areas
	_, err = tx.Exec("DELETE FROM areas WHERE site_id = $1", id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete related areas"})
		return
	}

	// 5. Delete Site
	_, err = tx.Exec("DELETE FROM sites WHERE id = $1", id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete site"})
		return
	}

	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to commit transaction"})
		return
	}

	// One site fewer: rebuild so the grant stops naming a group that no longer
	// exists.
	refreshOrgMQTTRoles(c.Request.Context(), h.db, h.dynsecClient, orgID)

	c.Status(http.StatusNoContent)
}

// UpdateSiteRequest represents the request body for updating a site
type UpdateSiteRequest struct {
	Name *string `json:"name" binding:"required"`
	// Timezone: an IANA name; "" clears it (the organization's applies),
	// absent leaves it as it is.
	Timezone *string `json:"timezone"`
}

// Update handles PUT /api/sites/{id}
// Filters by organization from context (multi-tenant isolation)
// @Summary Update a site
// @Description Update a site by ID
// @Tags sites
// @Accept json
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Site ID"
// @Param request body UpdateSiteRequest true "Site update request"
// @Success 200 {object} Site
// @Failure 400 {object} map[string]string "Invalid request"
// @Failure 403 {object} map[string]string "Forbidden"
// @Failure 404 {object} map[string]string "Site not found"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/sites/{id} [put]
func (h *SitesHandler) Update(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid site ID"})
		return
	}

	// Get organization ID from context
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "Organization context not found"})
		return
	}

	// Check if site exists and belongs to org
	var siteOrgID int
	err = h.db.QueryRow("SELECT org_id FROM sites WHERE id = $1", id).Scan(&siteOrgID)
	if err != nil {
		if err == sql.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "Site not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check site"})
		return
	}

	if siteOrgID != orgID {
		c.JSON(http.StatusForbidden, gin.H{"error": "Cannot update site from another organization"})
		return
	}

	var req UpdateSiteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if req.Name != nil {
		if nerr := h.checkSiteTopicName(c, orgID, id, *req.Name); nerr != nil {
			respondTopicNameError(c, nerr)
			return
		}
	}
	tz := ""
	if req.Timezone != nil {
		var tzErr error
		if tz, tzErr = orgzone.Normalize(*req.Timezone); tzErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": tzErr.Error()})
			return
		}
	}

	var site models.Site
	err = h.db.QueryRow(
		`UPDATE sites SET name = $1, timezone = CASE WHEN $3 THEN NULLIF($4,'') ELSE timezone END
		 WHERE id = $2 RETURNING id, org_id, name, created_at, COALESCE(timezone,'')`,
		*req.Name,
		id,
		req.Timezone != nil,
		tz,
	).Scan(&site.ID, &site.OrgID, &site.Name, &site.CreatedAt, &site.Timezone)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update site"})
		return
	}

	// Trigger reload for all gateways in this site to update topic names
	if h.mqttClient != nil {
		gatewayIDs, err := h.getGatewayIDsForSite(site.ID)
		if err == nil {
			for _, gwID := range gatewayIDs {
				topic := fmt.Sprintf("sys/command/reload/%d", gwID)
				h.mqttClient.Publish(topic, "reload")
			}
		}
	}

	// A rename changes the site slug, and the slug is half the Sparkplug group
	// id — so the old grant now names a group nothing publishes on, and the new
	// one is not granted at all.
	refreshOrgMQTTRoles(c.Request.Context(), h.db, h.dynsecClient, orgID)

	c.JSON(http.StatusOK, site)
}

// Helper to get all gateway IDs for a site
func (h *SitesHandler) getGatewayIDsForSite(siteID int) ([]int, error) {
	query := `
		SELECT g.id 
		FROM gateways g
		JOIN areas a ON g.area_id = a.id
		WHERE a.site_id = $1
	`
	rows, err := h.db.Query(query, siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

// keepsAccountsLimited refuses to delete a site or an area that some accounts
// are limited to and to nothing else: with it their limit would go, and they
// would see everything. It answers the request and returns true when so.
func keepsAccountsLimited(c *gin.Context, id int, tx *sql.Tx, freed func(context.Context, plantscope.DB, int) ([]string, error)) bool {
	names, err := freed(c.Request.Context(), tx, id)
	if err != nil {
		log.Printf("[plantscope] accounts limited to %s: %v", c.Request.URL.Path, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check the accounts limited to it"})
		return true
	}
	if len(names) == 0 {
		return false
	}
	c.JSON(http.StatusConflict, gin.H{
		"error": "These accounts are limited to it and to nothing else, and without it they would see everything: " +
			strings.Join(names, ", ") + ". Change what they may see first (Users)",
		"code": "accounts_limited_to_it", "accounts": names,
	})
	return true
}
