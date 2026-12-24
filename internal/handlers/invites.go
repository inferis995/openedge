package handlers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/notifications"
	redisclient "github.com/ralph/industrial-edge-middleware/internal/redis"
	"golang.org/x/crypto/bcrypt"
)

// InvitesHandler manages user invite creation and acceptance.
type InvitesHandler struct {
	db    *sql.DB
	redis *redisclient.Client
}

// NewInvitesHandler creates a new InvitesHandler.
func NewInvitesHandler(db *sql.DB, redis *redisclient.Client) *InvitesHandler {
	return &InvitesHandler{db: db, redis: redis}
}

// CreateInviteRequest is the body for POST /api/organizations/:id/invites.
type CreateInviteRequest struct {
	Email string          `json:"email" binding:"required,email"`
	Role  models.UserRole `json:"role" binding:"omitempty,oneof=admin user"`
}

// InviteResponse is returned after creating an invite.
type InviteResponse struct {
	ID        int    `json:"id"`
	OrgID     int    `json:"org_id"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	Token     string `json:"token"`
	ExpiresAt string `json:"expires_at"`
}

// Create handles POST /api/organizations/:id/invites.
// Only org admins may invite new members to their own organization.
func (h *InvitesHandler) Create(c *gin.Context) {
	orgID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid organization id"})
		return
	}

	claims, ok := claimsFromContext(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	callerRole, _ := claims["role"].(string)
	callerID := int(claims["user_id"].(float64))

	if callerRole != string(models.RoleAdmin) {
		c.JSON(http.StatusForbidden, gin.H{"error": "admin role required"})
		return
	}

	// Org-scoped admins can only invite into their own org.
	if rawOrgID, hasOrg := claims["org_id"]; hasOrg {
		callerOrgID := int(rawOrgID.(float64))
		if callerOrgID != orgID {
			c.JSON(http.StatusForbidden, gin.H{"error": "cannot invite to a different organization"})
			return
		}
	}

	var req CreateInviteRequest
	if err = c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.Role == "" {
		req.Role = models.RoleUser
	}

	token, err := generateInviteToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate token"})
		return
	}

	var id int
	var expiresAt time.Time
	insertQ := `
		INSERT INTO user_invites (org_id, email, role, token, created_by)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, expires_at`
	err = h.db.QueryRowContext(c.Request.Context(), insertQ, orgID, req.Email, req.Role, inviteDigest(token), callerID).
		Scan(&id, &expiresAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create invite"})
		return
	}

	// Send invite email in background — failure is non-fatal; the caller
	// still gets the token so they can share the link manually.
	bg.Go("invite email", func() {
		host := os.Getenv("PUBLIC_HOST")
		if host == "" {
			host = "localhost:3000"
		}
		inviteURL := fmt.Sprintf("https://%s/accept-invite?token=%s", host, token)
		notifications.SendInviteEmail(h.db, req.Email, inviteURL)
	})

	c.JSON(http.StatusCreated, InviteResponse{
		ID:        id,
		OrgID:     orgID,
		Email:     req.Email,
		Role:      string(req.Role),
		Token:     token,
		ExpiresAt: expiresAt.UTC().Format(time.RFC3339),
	})
}

// inviteDigest is what user_invites.token holds of an invitation's link: the
// link opens an account, and a copy of the database must not.
func inviteDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// AcceptInviteRequest is the body for POST /api/auth/accept-invite.
type AcceptInviteRequest struct {
	Token    string `json:"token" binding:"required"`
	Username string `json:"username" binding:"required,min=3"`
	Password string `json:"password" binding:"required"`
	FullName string `json:"full_name"`
}

// AcceptInvite handles POST /api/auth/accept-invite (public — no auth required).
// Validates the token, creates the user, and marks the invite used.
func (h *InvitesHandler) AcceptInvite(c *gin.Context) {
	var req AcceptInviteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// A public endpoint that creates a real account inside a customer's tenant.
	// The binding used to say min=6.
	if err := auth.ValidatePassword(req.Password); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx := c.Request.Context()

	// Hash before opening the transaction: bcrypt at the default cost is
	// deliberately slow, and holding a row lock across it would serialize every
	// concurrent acceptance behind the slowest one.
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to hash password"})
		return
	}

	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to start transaction"})
		return
	}
	defer tx.Rollback() //nolint:errcheck

	// Read the invite INSIDE the transaction, and lock it.
	//
	// This lookup used to run on h.db, before the transaction existed. Two
	// requests carrying the same token both saw accepted_at IS NULL, both
	// inserted a user — different usernames, so no unique constraint objected —
	// and both marked the invite used. One invitation, two accounts inside the
	// customer's tenant, and the second one appears in no invite record anybody
	// can audit. The window is small and entirely reachable: an invite link
	// opened twice, a double-submitted form, a retry.
	//
	// FOR UPDATE makes the second request wait for the first to commit, and the
	// accepted_at IS NULL it then re-reads is the committed one.
	var inv struct {
		id    int
		orgID int
		role  string
		email string
	}
	lookupQ := `
		SELECT id, org_id, role, email
		FROM user_invites
		WHERE token = $1 AND accepted_at IS NULL AND expires_at > NOW()
		FOR UPDATE`
	err = tx.QueryRowContext(ctx, lookupQ, inviteDigest(req.Token)).Scan(&inv.id, &inv.orgID, &inv.role, &inv.email)
	if err == sql.ErrNoRows {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invite token is invalid or has expired"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to validate token"})
		return
	}

	var userID int
	createQ := `
		INSERT INTO users (username, password_hash, role, full_name, org_id, email)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id`
	if err = tx.QueryRowContext(ctx, createQ,
		req.Username, string(hash), inv.role, req.FullName, inv.orgID, inv.email,
	).Scan(&userID); err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "username already taken"})
		return
	}

	markQ := `UPDATE user_invites SET accepted_at = NOW(), accepted_by = $1 WHERE id = $2`
	if _, execErr := tx.ExecContext(ctx, markQ, userID, inv.id); execErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to mark invite as used"})
		return
	}

	if commitErr := tx.Commit(); commitErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "transaction commit failed"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"message":  "account created",
		"user_id":  userID,
		"username": req.Username,
		"org_id":   inv.orgID,
		"role":     inv.role,
	})
}

// EdgeStatus handles GET /api/organizations/:id/edge-status.
// Returns whether the edge manager for the org has sent a heartbeat recently.
func (h *InvitesHandler) EdgeStatus(c *gin.Context) {
	orgID := c.Param("id")
	if orgID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing organization id"})
		return
	}

	if h.redis == nil {
		c.JSON(http.StatusOK, gin.H{"online": false, "reason": "redis unavailable"})
		return
	}

	key := "edge:ping:" + orgID
	val, err := h.redis.Get(key)
	if err != nil {
		// Key missing or expired — edge is offline.
		c.JSON(http.StatusOK, gin.H{"online": false, "last_ping": nil})
		return
	}

	c.JSON(http.StatusOK, gin.H{"online": true, "last_ping": val})
}

// HandleEdgePing records the heartbeat timestamp for an org's edge manager in Redis.
// Called from the MQTT subscription handler in main.go when a ping arrives on
// sys/edge/{org_id}/ping.
func HandleEdgePing(ctx context.Context, orgID string, rc *redisclient.Client) {
	if rc == nil {
		return
	}
	key := "edge:ping:" + orgID
	// TTL 90 s — edge publishes every 30 s, so 3× gives comfortable margin.
	_ = rc.Set(key, time.Now().UTC().Format(time.RFC3339), 90*time.Second)
}

// generateInviteToken returns a cryptographically random 32-byte hex string.
func generateInviteToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// claimsFromContext extracts JWT MapClaims stored by middleware.RequireAuth.
func claimsFromContext(c *gin.Context) (jwt.MapClaims, bool) {
	raw, exists := c.Get(middleware.UserKey)
	if !exists {
		return nil, false
	}
	claims, ok := raw.(jwt.MapClaims)
	return claims, ok
}
