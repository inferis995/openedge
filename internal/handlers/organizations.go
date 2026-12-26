package handlers

import (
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
)

// Organization represents an organization in the system
type Organization struct {
	ID        int    `json:"id" example:"1"`
	Name      string `json:"name" example:"Acme Corp"`
	CreatedAt string `json:"created_at" example:"2024-01-24T10:00:00Z"`
}

// OrganizationsHandler handles organization-related HTTP requests
type OrganizationsHandler struct {
	db           *sql.DB
	mqttClient   *mqtt.Client
	dynsecClient *mqtt.DynsecClient // nil if MQTT auth is not configured
}

// NewOrganizationsHandler creates a new organizations handler
func NewOrganizationsHandler(db *sql.DB, mqttClient *mqtt.Client, dynsecClient *mqtt.DynsecClient) *OrganizationsHandler {
	return &OrganizationsHandler{
		db:           db,
		mqttClient:   mqttClient,
		dynsecClient: dynsecClient,
	}
}

// CreateOrganizationRequest represents the request body for creating an organization
type CreateOrganizationRequest struct {
	Name string `json:"name" binding:"required"`
}

// Create handles POST /api/organizations
// @Summary Create a new organization
// @Description Create a new organization with the specified name
// @Tags organizations
// @Accept json
// @Produce json
// @Param request body CreateOrganizationRequest true "Organization creation request"
// @Success 201 {object} Organization
// @Failure 400 {object} map[string]string "Invalid request"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/organizations [post]
func (h *OrganizationsHandler) Create(c *gin.Context) {
	var req CreateOrganizationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tx, err := h.db.BeginTx(c.Request.Context(), nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to begin transaction"})
		return
	}
	defer tx.Rollback() //nolint:errcheck

	var org models.Organization
	if err = tx.QueryRowContext(c.Request.Context(),
		"INSERT INTO organizations (name) VALUES ($1) RETURNING id, name, created_at",
		req.Name,
	).Scan(&org.ID, &org.Name, &org.CreatedAt); err != nil {
		if seqDuplicate(err) {
			c.JSON(http.StatusConflict, gin.H{"error": "there is already an organization with this name"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create organization"})
		return
	}

	// Provision per-org MQTT credentials if Dynamic Security is available
	if h.dynsecClient != nil {
		mqttUser := fmt.Sprintf("org-%d", org.ID)
		mqttPass, genErr := mqtt.GeneratePassword()
		if genErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate MQTT credentials"})
			return
		}

		// A SECOND identity, for the web UI, bound to a read-only role.
		//
		// The one above is an edge credential: its role may publish tag data,
		// because a gateway has to. The browser must never be able to, so it
		// gets its own client and its own role.
		uiUser := mqtt.OrgViewerUsername(org.ID)
		uiPass, genErr := mqtt.GeneratePassword()
		if genErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate MQTT credentials"})
			return
		}

		// The credentials are stored whether or not the broker takes them now:
		// an organization created while the broker is down gets its logins from
		// the MQTTRoleReconciler as soon as it is back.
		scope := mqtt.TenantScope{OrgID: org.ID}
		if dynsecErr := h.dynsecClient.CreateOrgUser(scope, mqttUser, mqttPass); dynsecErr != nil {
			log.Printf("[ORG] MQTT login of organization %d not on the broker yet: %v", org.ID, dynsecErr)
		} else if viewerErr := h.dynsecClient.EnsureOrgViewer(scope, uiUser, uiPass); viewerErr != nil {
			log.Printf("[ORG] MQTT login of organization %d's web UI not on the broker yet: %v", org.ID, viewerErr)
		}

		sealed, sealErr := sealAll(mqttPass, uiPass)
		if sealErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to store the organization's MQTT credentials"})
			return
		}
		// Store credentials so edge manager can pull them via the config API
		if _, err := tx.ExecContext(c.Request.Context(),
			`INSERT INTO org_mqtt_credentials (org_id, username, password, ui_username, ui_password)
			 VALUES ($1, $2, $3, $4, $5)
			 ON CONFLICT (org_id) DO UPDATE SET username = $2, password = $3, ui_username = $4, ui_password = $5`,
			org.ID, mqttUser, sealed[0], uiUser, sealed[1],
		); err != nil {
			log.Printf("[ORG] failed to store the MQTT credentials of organization %d: %v", org.ID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to store the organization's MQTT credentials"})
			return
		}
	}

	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to commit transaction"})
		return
	}

	c.JSON(http.StatusCreated, org)
}

// List handles GET /api/organizations
// @Summary List all organizations
// @Description Get a list of all organizations
// @Tags organizations
// @Accept json
// @Produce json
// @Success 200 {array} Organization
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/organizations [get]
func (h *OrganizationsHandler) List(c *gin.Context) {
	var rows *sql.Rows
	var err error

	if middleware.IsGlobalAdmin(c) {
		rows, err = h.db.QueryContext(c.Request.Context(), "SELECT id, name, created_at, COALESCE(theme_color,''), COALESCE(mfa_required, false), COALESCE(timezone,'') FROM organizations ORDER BY id")
	} else {
		orgID, _ := middleware.GetOrganizationID(c)
		rows, err = h.db.QueryContext(c.Request.Context(), "SELECT id, name, created_at, COALESCE(theme_color,''), COALESCE(mfa_required, false), COALESCE(timezone,'') FROM organizations WHERE id = $1", orgID)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query organizations"})
		return
	}
	defer rows.Close()

	// Not nil: an empty list is [] in JSON, not null.
	orgs := []models.Organization{}
	for rows.Next() {
		var org models.Organization
		if err := rows.Scan(&org.ID, &org.Name, &org.CreatedAt, &org.ThemeColor, &org.MFARequired, &org.Timezone); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan organization"})
			return
		}
		orgs = append(orgs, org)
	}

	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Error iterating organizations"})
		return
	}

	c.JSON(http.StatusOK, orgs)
}

// Get handles GET /api/organizations/{id}
// @Summary Get an organization
// @Description Get a single organization by ID
// @Tags organizations
// @Accept json
// @Produce json
// @Param id path int true "Organization ID"
// @Success 200 {object} Organization
// @Failure 404 {object} map[string]string "Organization not found"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/organizations/{id} [get]
func (h *OrganizationsHandler) Get(c *gin.Context) {
	id := c.Param("id")

	// Non-admin users can only access their own organization
	if !middleware.IsGlobalAdmin(c) {
		orgID, _ := middleware.GetOrganizationID(c)
		requestedID, err := strconv.Atoi(id)
		if err != nil || requestedID != orgID {
			c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
			return
		}
	}

	var org models.Organization
	err := h.db.QueryRow(
		"SELECT id, name, created_at, COALESCE(theme_color,''), COALESCE(mfa_required, false), COALESCE(timezone,'') FROM organizations WHERE id = $1",
		id,
	).Scan(&org.ID, &org.Name, &org.CreatedAt, &org.ThemeColor, &org.MFARequired, &org.Timezone)

	if err != nil {
		if err == sql.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "Organization not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get organization"})
		return
	}

	c.JSON(http.StatusOK, org)
}

// UpdateOrganizationRequest represents the request body for updating an organization
type UpdateOrganizationRequest struct {
	Name       string  `json:"name" binding:"required"`
	ThemeColor *string `json:"theme_color"`
	// Timezone: an IANA name; "" clears it, absent leaves it as it is.
	Timezone *string `json:"timezone"`
}

// validHexColor accepts #rgb and #rrggbb.
func validHexColor(s string) bool {
	if len(s) != 4 && len(s) != 7 {
		return false
	}
	if s[0] != '#' {
		return false
	}
	for _, r := range s[1:] {
		if !isHexDigit(r) {
			return false
		}
	}
	return true
}

func isHexDigit(r rune) bool {
	switch {
	case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		return true
	default:
		return false
	}
}

// Update handles PUT /api/organizations/{id}
// @Summary Update an organization
// @Description Update an organization's name by ID
// @Tags organizations
// @Accept json
// @Produce json
// @Param id path int true "Organization ID"
// @Param request body UpdateOrganizationRequest true "Organization update request"
// @Success 200 {object} Organization
// @Failure 400 {object} map[string]string "Invalid request"
// @Failure 404 {object} map[string]string "Organization not found"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/organizations/{id} [put]
func (h *OrganizationsHandler) Update(c *gin.Context) {
	id := c.Param("id")

	// Non-admin users can only modify their own organization. Without this an
	// org-scoped admin passes RequireRole(admin) and can rename any tenant.
	if !middleware.IsGlobalAdmin(c) {
		orgID, _ := middleware.GetOrganizationID(c)
		requestedID, err := strconv.Atoi(id)
		if err != nil || requestedID != orgID {
			c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
			return
		}
	}

	var req UpdateOrganizationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	themeColor := ""
	if req.ThemeColor != nil {
		themeColor = strings.TrimSpace(*req.ThemeColor)
		if themeColor != "" && !validHexColor(themeColor) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "theme_color must be #rgb or #rrggbb"})
			return
		}
	}

	timezone := ""
	if req.Timezone != nil {
		tz, tzErr := orgzone.Normalize(*req.Timezone)
		if tzErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": tzErr.Error()})
			return
		}
		timezone = tz
	}

	var org models.Organization
	err := h.db.QueryRow(
		`UPDATE organizations SET name = $1,
		 theme_color = CASE WHEN $3 THEN NULLIF($4,'') ELSE theme_color END,
		 timezone = CASE WHEN $5 THEN NULLIF($6,'') ELSE timezone END
		 WHERE id = $2 RETURNING id, name, created_at, COALESCE(theme_color,''), COALESCE(mfa_required, false), COALESCE(timezone,'')`,
		req.Name, id, req.ThemeColor != nil, themeColor, req.Timezone != nil, timezone,
	).Scan(&org.ID, &org.Name, &org.CreatedAt, &org.ThemeColor, &org.MFARequired, &org.Timezone)

	if err != nil {
		if err == sql.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "Organization not found"})
			return
		}
		if seqDuplicate(err) {
			c.JSON(http.StatusConflict, gin.H{"error": "there is already an organization with this name"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update organization"})
		return
	}

	// Trigger reload for all gateways in this organization to update topic names
	if h.mqttClient != nil {
		gatewayIDs, err := h.getGatewayIDsForOrg(org.ID)
		if err == nil {
			for _, gwID := range gatewayIDs {
				topic := fmt.Sprintf("sys/command/reload/%d", gwID)
				h.mqttClient.Publish(topic, "reload")
			}
		}
	}

	c.JSON(http.StatusOK, org)
}

// Helper to get all gateway IDs for an organization
func (h *OrganizationsHandler) getGatewayIDsForOrg(orgID int) ([]int, error) {
	query := `
		SELECT g.id 
		FROM gateways g
		JOIN areas a ON g.area_id = a.id
		JOIN sites s ON a.site_id = s.id
		WHERE s.org_id = $1
	`
	rows, err := h.db.Query(query, orgID)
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

// organizationFirst is deleted before the rest of an organization ($1).
var organizationFirst = []string{
	`DELETE FROM quality_nc_defects d USING quality_nc n WHERE n.id = d.nc_id AND n.org_id = $1`,
	`DELETE FROM cmms_wo_parts p USING cmms_work_orders w WHERE w.id = p.wo_id AND w.org_id = $1`,
	`DELETE FROM labor_entries WHERE org_id = $1`,
	`DELETE FROM batches WHERE org_id = $1`,
	`DELETE FROM retention_policies WHERE org_id = $1`,
	`DELETE FROM tenant_statements WHERE org_id = $1`,
	`DELETE FROM users WHERE org_id = $1`,
}

// Delete handles DELETE /api/organizations/{id}
// @Summary Delete an organization
// @Description Delete an organization by ID (cascades to sites, areas, gateways, tags)
// @Tags organizations
// @Accept json
// @Produce json
// @Param id path int true "Organization ID"
// @Success 204 "Organization deleted"
// @Failure 404 {object} map[string]string "Organization not found"
// @Failure 500 {object} map[string]string "Server error"
// @Router /api/organizations/{id} [delete]
func (h *OrganizationsHandler) Delete(c *gin.Context) {
	id := c.Param("id")

	// Check if organization exists and get its ID as int
	idInt, err := strconv.Atoi(id)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid organization ID"})
		return
	}

	// Non-admin users can only delete their own organization. This handler runs
	// a manual cascade (tags, gateways, areas, sites) — without the check an
	// org-scoped admin could wipe another tenant entirely.
	if !middleware.IsGlobalAdmin(c) {
		orgID, _ := middleware.GetOrganizationID(c)
		if idInt != orgID {
			c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
			return
		}
	}

	var exists bool
	err = h.db.QueryRowContext(c.Request.Context(), "SELECT EXISTS(SELECT 1 FROM organizations WHERE id = $1)", id).Scan(&exists)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check organization"})
		return
	}

	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Organization not found"})
		return
	}

	// Remove MQTT user before deleting the org
	if h.dynsecClient != nil {
		mqttUser := fmt.Sprintf("org-%d", idInt)
		if dynsecErr := h.dynsecClient.DeleteOrgUser(idInt, mqttUser); dynsecErr != nil {
			fmt.Printf("[ORG] WARNING: failed to delete MQTT user for org %d: %v\n", idInt, dynsecErr)
			// Continue — org_mqtt_credentials will cascade-delete with the org,
			// and the MQTTRoleReconciler removes logins whose organization is gone.
		}
		// The browser's read-only login and every external system's went on
		// working after their organization was gone: only the edge login was
		// removed. The rows cascade; the broker does not.
		if vErr := h.dynsecClient.DeleteOrgViewer(idInt, mqtt.OrgViewerUsername(idInt)); vErr != nil {
			fmt.Printf("[ORG] WARNING: failed to delete the UI MQTT login for org %d: %v\n", idInt, vErr)
		}
		if rows, qErr := h.db.QueryContext(c.Request.Context(),
			`SELECT username FROM mqtt_external_clients WHERE org_id = $1`, idInt); qErr == nil {
			var names []string
			for rows.Next() {
				var u string
				if rows.Scan(&u) == nil {
					names = append(names, u)
				}
			}
			_ = rows.Close()
			for _, u := range names {
				if dErr := h.dynsecClient.DeleteExternalReader(u); dErr != nil {
					fmt.Printf("[ORG] WARNING: failed to delete MQTT login %s: %v\n", u, dErr)
				}
			}
		}
	}

	// Manual Cascade Delete Transaction
	tx, err := h.db.Begin()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to start transaction"})
		return
	}
	defer tx.Rollback()

	// 1. What points at something else of the organization without letting go
	// of it (no ON DELETE), and the accounts: they end with their organization.
	for _, q := range organizationFirst {
		if _, err = tx.ExecContext(c.Request.Context(), q, idInt); err != nil {
			log.Printf("[ORG] deleting organization %d: %v (%s)", idInt, err, q)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete the organization's records"})
			return
		}
	}

	// What refers to a row of the organization without going away with it: the
	// cascade of the last step stops on these, in the order it happens to take.
	for _, q := range []string{
		`UPDATE tenant_statements SET ref_id = NULL WHERE org_id = $1 AND ref_id IS NOT NULL`,
		`DELETE FROM tenant_statements WHERE org_id = $1`,
		`DELETE FROM batches WHERE org_id = $1`,
		`DELETE FROM labor_entries WHERE org_id = $1`,
		`DELETE FROM retention_policies WHERE org_id = $1`,
		`DELETE FROM org_update_approvals WHERE org_id = $1`,
		`DELETE FROM user_invites WHERE org_id = $1 OR created_by IN (SELECT id FROM users WHERE org_id = $1)`,
		`UPDATE user_invites SET accepted_by = NULL WHERE accepted_by IN (SELECT id FROM users WHERE org_id = $1)`,
		`DELETE FROM quality_nc_defects WHERE defect_id IN (SELECT id FROM quality_defect_codes WHERE org_id = $1)`,
		`DELETE FROM cmms_wo_parts WHERE part_id IN (SELECT id FROM cmms_parts WHERE org_id = $1)`,
		`UPDATE edge_releases SET published_by = NULL WHERE published_by IN (SELECT id FROM users WHERE org_id = $1)`,
	} {
		if _, err = tx.ExecContext(c.Request.Context(), q, id); err != nil {
			log.Printf("[ORG] deleting organization %s: %v", id, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete organization"})
			return
		}
	}

	// 2. Delete Tags
	_, err = tx.Exec(`
		DELETE FROM tags WHERE gateway_id IN (
			SELECT g.id FROM gateways g
			JOIN areas a ON g.area_id = a.id
			JOIN sites s ON a.site_id = s.id
			WHERE s.org_id = $1
		)`, id)
	if err != nil {
		if !heldBack(c, err) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete related tags"})
		}
		return
	}

	// 3. Delete Gateways
	_, err = tx.Exec(`
		DELETE FROM gateways WHERE area_id IN (
			SELECT a.id FROM areas a
			JOIN sites s ON a.site_id = s.id
			WHERE s.org_id = $1
		)`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete related gateways"})
		return
	}

	// 4. Delete Areas
	_, err = tx.Exec(`
		DELETE FROM areas WHERE site_id IN (
			SELECT id FROM sites WHERE org_id = $1
		)`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete related areas"})
		return
	}

	// 5. Delete Sites
	_, err = tx.Exec("DELETE FROM sites WHERE org_id = $1", id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete related sites"})
		return
	}

	// Its users go with it.
	if _, err = tx.ExecContext(c.Request.Context(), "DELETE FROM users WHERE org_id = $1", id); err != nil {
		log.Printf("[ORG] deleting the users of organization %s: %v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete organization"})
		return
	}

	// 6. Delete Organization
	_, err = tx.Exec("DELETE FROM organizations WHERE id = $1", id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete organization"})
		return
	}

	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to commit transaction"})
		return
	}

	c.Status(http.StatusNoContent)
}

// SetMFARequired handles PUT /api/organizations/:id/mfa-required.
func (h *OrganizationsHandler) SetMFARequired(c *gin.Context) {
	id := c.Param("id")

	// Non-admin users can only change their own organization's MFA policy —
	// otherwise an org-scoped admin could disable MFA enforcement for another
	// tenant and weaken its login security.
	if !middleware.IsGlobalAdmin(c) {
		orgID, _ := middleware.GetOrganizationID(c)
		requestedID, err := strconv.Atoi(id)
		if err != nil || requestedID != orgID {
			c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
			return
		}
	}

	var req struct {
		MFARequired bool `json:"mfa_required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if _, err := h.db.ExecContext(c.Request.Context(),
		`UPDATE organizations SET mfa_required=$1 WHERE id=$2`, req.MFARequired, id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "update failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"mfa_required": req.MFARequired})
}
