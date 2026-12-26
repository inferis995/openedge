package handlers

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ralph/industrial-edge-middleware/internal/apikeys"
	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// requireOwnOrg checks that the caller may act on the organization named in
// the URL. Global admins may target any org; everyone else must match their
// own org_id claim. Handler-level belt and braces for the RequireOrgParam
// route middleware — without it an org admin could mint, list or revoke
// another tenant's edge API keys.
func requireOwnOrg(c *gin.Context, orgID int) bool {
	if middleware.IsGlobalAdmin(c) {
		return true
	}
	callerOrgID, ok := middleware.OrgIDFromJWT(c)
	if !ok || callerOrgID != orgID {
		c.JSON(http.StatusForbidden, gin.H{"error": "Forbidden: organization access denied"})
		return false
	}
	return true
}

// APIKeysHandler manages the keys the organization's machines call OpenEdge
// with.
type APIKeysHandler struct {
	db *sql.DB
}

func NewAPIKeysHandler(db *sql.DB) *APIKeysHandler {
	return &APIKeysHandler{db: db}
}

// APIKeyRequest is a key to make.
type APIKeyRequest struct {
	Name string `json:"name" example:"Calendario sale riunioni"`
	// What it opens: edge, occupancy, special-systems.
	Scopes []string `json:"scopes" example:"occupancy"`
	// When it stops working; without it, never.
	ExpiresAt *time.Time `json:"expires_at"`
}

// APIKeyCreated is a new key, with its text.
type APIKeyCreated struct {
	apikeys.Key
	// The key itself: it is shown here and never again.
	Text string `json:"key"`
}

func (h *APIKeysHandler) org(c *gin.Context) (int, bool) {
	orgID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid org id"})
		return 0, false
	}
	return orgID, requireOwnOrg(c, orgID)
}

// Create makes an API key.
// @Description  The key opens only what its scopes name: edge (an edge box: its configuration, health, updates), occupancy (a calendar's bookings), special-systems (the events of a fire, intrusion or access system). Its text is in the answer and cannot be read again.
// @Tags         API keys
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id   path int true "Organization ID"
// @Param        body body APIKeyRequest true "The key"
// @Success      201 {object} APIKeyCreated
// @Failure      400 {object} map[string]string
// @Router       /organizations/{id}/api-keys [post]
// @Summary      Make an API key for one of the organization's machines.
func (h *APIKeysHandler) Create(c *gin.Context) {
	orgID, ok := h.org(c)
	if !ok {
		return
	}
	var req APIKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	username, _ := middleware.GetUsername(c)
	k := apikeys.Key{OrgID: orgID, Name: req.Name, Scopes: req.Scopes, ExpiresAt: req.ExpiresAt, CreatedBy: username}
	text, err := apikeys.Create(c.Request.Context(), h.db, &k)
	var bad *apikeys.InvalidError
	if errors.As(err, &bad) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		log.Printf("[API-KEYS] making a key for organization %d: %v", orgID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create API key"})
		return
	}
	auditAPIKey(c, h.db, "api-keys.create", &k)
	c.JSON(http.StatusCreated, APIKeyCreated{Key: k, Text: text})
}

// auditAPIKey records what was done to a key, without the key.
func auditAPIKey(c *gin.Context, db *sql.DB, action string, k *apikeys.Key) {
	details := map[string]interface{}{"org_id": k.OrgID, "name": k.Name, "key_prefix": k.Prefix, "scopes": k.Scopes}
	if k.ExpiresAt != nil {
		details["expires_at"] = k.ExpiresAt.UTC().Format(time.RFC3339)
	}
	audit.Log(c, db, audit.Entry{Action: action, Success: true, Details: details})
}

// List returns the organization's keys.
// @Description  Without their text, which nobody can read again. The expired ones are included until they are revoked.
// @Tags         API keys
// @Produce      json
// @Security     BearerAuth
// @Param        id path int true "Organization ID"
// @Success      200 {array} apikeys.Key
// @Router       /organizations/{id}/api-keys [get]
// @Summary      The organization's API keys.
func (h *APIKeysHandler) List(c *gin.Context) {
	orgID, ok := h.org(c)
	if !ok {
		return
	}
	keys, err := apikeys.List(c.Request.Context(), h.db, orgID)
	if err != nil {
		log.Printf("[API-KEYS] listing those of organization %d: %v", orgID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list keys"})
		return
	}
	c.JSON(http.StatusOK, keys)
}

// Revoke ends a key.
// @Description  It stops working at once, for good.
// @Tags         API keys
// @Security     BearerAuth
// @Param        id     path int true "Organization ID"
// @Param        key_id path int true "Key ID"
// @Success      204
// @Failure      404 {object} map[string]string
// @Router       /organizations/{id}/api-keys/{key_id} [delete]
// @Summary      Revoke an API key.
func (h *APIKeysHandler) Revoke(c *gin.Context) {
	orgID, ok := h.org(c)
	if !ok {
		return
	}
	keyID, err := strconv.Atoi(c.Param("key_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid key id"})
		return
	}
	k, err := apikeys.Revoke(c.Request.Context(), h.db, orgID, keyID)
	if errors.Is(err, apikeys.ErrUnknown) {
		c.JSON(http.StatusNotFound, gin.H{"error": "key not found or already revoked"})
		return
	}
	if err != nil {
		log.Printf("[API-KEYS] revoking %d: %v", keyID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to revoke key"})
		return
	}
	auditAPIKey(c, h.db, "api-keys.revoke", k)
	c.Status(http.StatusNoContent)
}
