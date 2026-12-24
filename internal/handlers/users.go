package handlers

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"
	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"golang.org/x/crypto/bcrypt"
)

type UsersHandler struct {
	db *sql.DB
}

func NewUsersHandler(db *sql.DB) *UsersHandler {
	return &UsersHandler{db: db}
}

// CreateUserRequest represents the request body for creating a user
type CreateUserRequest struct {
	Username string          `json:"username" binding:"required"`
	Password string          `json:"password" binding:"required"`
	Role     models.UserRole `json:"role" binding:"required,oneof=admin user assessor"`
	FullName string          `json:"full_name"`
	OrgID    *int            `json:"org_id"`
	I3xWrite bool            `json:"i3x_write"`
	SiteIDs  []int           `json:"site_ids"`
	AreaIDs  []int           `json:"area_ids"`
}

// UpdateUserRequest represents the request body for updating a user
type UpdateUserRequest struct {
	Password string          `json:"password"`
	Role     models.UserRole `json:"role" binding:"omitempty,oneof=admin user assessor"`
	FullName string          `json:"full_name"`
	OrgID    *int            `json:"org_id"`
	I3xWrite *bool           `json:"i3x_write"` // pointer so omitted ≠ false
	SiteIDs  *[]int          `json:"site_ids"`
	AreaIDs  *[]int          `json:"area_ids"`
}

type userWithScope struct {
	ID        int             `json:"id"`
	Username  string          `json:"username"`
	Role      models.UserRole `json:"role"`
	FullName  string          `json:"full_name"`
	OrgID     *int            `json:"org_id"`
	OrgName   *string         `json:"org_name,omitempty"`
	I3xWrite  bool            `json:"i3x_write"`
	SiteIDs   []int           `json:"site_ids"`
	AreaIDs   []int           `json:"area_ids"`
	CreatedAt string          `json:"created_at"`
	// The account's state, for the users page: two-step verification on,
	// locked after failed logins (until when), last login.
	MFAEnabled  bool       `json:"mfa_enabled"`
	LockedUntil *time.Time `json:"locked_until,omitempty"`
	LastLoginAt *time.Time `json:"last_login_at,omitempty"`
}

// resolveTargetOrg decides which org a user-management call may act on.
//
// RequireRole(admin) is satisfied by org-scoped admins too, so without this the
// /api/users routes let an admin of one tenant enumerate every user on the
// platform, mint a new global admin (role=admin + org_id NULL), or reset the
// built-in global admin's password — a full platform takeover.
//
// Returns (nil, true) for a global admin (unrestricted), (&orgID, true) for an
// org-scoped admin, and (nil, false) after writing an error response.
func resolveTargetOrg(c *gin.Context) (*int, bool) {
	if middleware.IsGlobalAdmin(c) {
		return nil, true
	}
	orgID, ok := middleware.OrgIDFromJWT(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "user is not assigned to an organization"})
		return nil, false
	}
	return &orgID, true
}

// List returns all users with their site/area scope.
func (h *UsersHandler) List(c *gin.Context) {
	scope, ok := resolveTargetOrg(c)
	if !ok {
		return
	}

	query := `
		SELECT u.id, u.username, u.role, u.full_name, u.org_id, u.created_at, u.i3x_write,
		       o.name as org_name, COALESCE(u.totp_enabled, false),
		       CASE WHEN u.locked_until > NOW() THEN u.locked_until END, u.last_login_at,
		       COALESCE(array_agg(DISTINCT us.site_id) FILTER (WHERE us.site_id IS NOT NULL), '{}') AS site_ids,
		       COALESCE(array_agg(DISTINCT ua.area_id) FILTER (WHERE ua.area_id IS NOT NULL), '{}') AS area_ids
		FROM users u
		LEFT JOIN organizations o ON u.org_id = o.id
		LEFT JOIN user_sites us ON u.id = us.user_id
		LEFT JOIN user_areas ua ON u.id = ua.user_id
		WHERE ($1::int IS NULL OR u.org_id = $1)
		GROUP BY u.id, o.name
		ORDER BY u.id
	`
	rows, err := h.db.QueryContext(c.Request.Context(), query, scope)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch users"})
		return
	}
	defer rows.Close()

	var users []userWithScope
	for rows.Next() {
		var u userWithScope
		var siteIDs pq.Int64Array
		var areaIDs pq.Int64Array
		if err := rows.Scan(
			&u.ID, &u.Username, &u.Role, &u.FullName, &u.OrgID, &u.CreatedAt, &u.I3xWrite,
			&u.OrgName, &u.MFAEnabled, &u.LockedUntil, &u.LastLoginAt, &siteIDs, &areaIDs,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan user"})
			return
		}
		u.SiteIDs = int64SliceToInt(siteIDs)
		u.AreaIDs = int64SliceToInt(areaIDs)
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch users"})
		return
	}

	if users == nil {
		users = []userWithScope{}
	}

	c.JSON(http.StatusOK, users)
}

// Create adds a new user with optional site/area scope.
func (h *UsersHandler) Create(c *gin.Context) {
	var req CreateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := auth.ValidatePassword(req.Password); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	scope, ok := resolveTargetOrg(c)
	if !ok {
		return
	}
	// An org-scoped admin creates users only inside their own org; org_id is
	// forced rather than trusted from the body (mass-assignment guard).
	if scope != nil {
		if req.OrgID != nil && *req.OrgID != *scope {
			c.JSON(http.StatusForbidden, gin.H{"error": "cannot create a user outside your organization"})
			return
		}
		req.OrgID = scope
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to hash password"})
		return
	}

	tx, err := h.db.BeginTx(c.Request.Context(), nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to start transaction"})
		return
	}
	defer tx.Rollback() //nolint:errcheck

	var userID int
	var createdAt string
	err = tx.QueryRowContext(c.Request.Context(),
		`INSERT INTO users (username, password_hash, role, full_name, org_id, i3x_write)
		 VALUES ($1, $2, $3, $4, $5, $6) RETURNING id, created_at`,
		req.Username, string(hashedPassword), req.Role, req.FullName, req.OrgID, req.I3xWrite,
	).Scan(&userID, &createdAt)
	if err != nil {
		if err.Error() == `pq: duplicate key value violates unique constraint "users_username_key"` {
			c.JSON(http.StatusConflict, gin.H{"error": "Username already exists"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create user"})
		return
	}

	if err := insertUserSites(c, tx, userID, req.SiteIDs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to assign sites"})
		return
	}
	if err := insertUserAreas(c, tx, userID, req.AreaIDs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to assign areas"})
		return
	}

	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to commit transaction"})
		return
	}

	c.JSON(http.StatusCreated, userWithScope{
		ID:        userID,
		Username:  req.Username,
		Role:      req.Role,
		FullName:  req.FullName,
		OrgID:     req.OrgID,
		I3xWrite:  req.I3xWrite,
		SiteIDs:   nullableIntSlice(req.SiteIDs),
		AreaIDs:   nullableIntSlice(req.AreaIDs),
		CreatedAt: createdAt,
	})
}

// Update modifies an existing user
func (h *UsersHandler) Update(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid user ID"})
		return
	}

	var req UpdateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// Create checked the length and Update did not: an administrator could set
	// any account, the global admin's included, to an eight-letter password.
	if req.Password != "" {
		if pwErr := auth.ValidatePassword(req.Password); pwErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": pwErr.Error()})
			return
		}
	}

	var existingUser models.User
	checkQuery := `SELECT id, username, role, full_name, org_id, i3x_write, created_at FROM users WHERE id = $1`
	err = h.db.QueryRowContext(c.Request.Context(), checkQuery, id).Scan(
		&existingUser.ID, &existingUser.Username, &existingUser.Role, &existingUser.FullName,
		&existingUser.OrgID, &existingUser.I3xWrite, &existingUser.CreatedAt,
	)
	if err == sql.ErrNoRows {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch user"})
		return
	}

	scope, ok := resolveTargetOrg(c)
	if !ok {
		return
	}
	if scope != nil {
		// The target must already belong to the caller's org (a NULL org_id is
		// the global admin — never modifiable by an org-scoped admin) …
		if existingUser.OrgID == nil || *existingUser.OrgID != *scope {
			c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
			return
		}
		// … and must stay there. An explicit org_id pointing elsewhere is
		// rejected; otherwise it is forced, so the account can never be moved
		// to NULL (which would promote it to global admin).
		if req.OrgID != nil && *req.OrgID != *scope {
			c.JSON(http.StatusForbidden, gin.H{"error": "cannot move a user outside your organization"})
			return
		}
		req.OrgID = scope
	}

	tx, err := h.db.BeginTx(c.Request.Context(), nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to start transaction"})
		return
	}
	defer tx.Rollback() //nolint:errcheck

	if req.Password != "" {
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to hash password"})
			return
		}
		_, err = tx.ExecContext(c.Request.Context(), `UPDATE users SET password_hash = $1, must_change_password = false,
			token_version = COALESCE(token_version, 0) + 1 WHERE id = $2`, string(hashedPassword), id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update password"})
			return
		}
		if _, err = tx.ExecContext(c.Request.Context(), `DELETE FROM oauth_refresh_tokens WHERE user_id = $1`, id); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to revoke the user's application tokens"})
			return
		}
	}

	var existingI3xWrite bool
	_ = h.db.QueryRowContext(c.Request.Context(), `SELECT i3x_write FROM users WHERE id = $1`, id).Scan(&existingI3xWrite)
	newI3xWrite := existingI3xWrite
	if req.I3xWrite != nil {
		newI3xWrite = *req.I3xWrite
	}

	// The session token carries role, org_id and i3x_write: a change to any of
	// them retires the user's open sessions (token_version, checked by
	// middleware.RequireAuth), or a demoted admin stayed admin for a day.
	_, err = tx.ExecContext(c.Request.Context(),
		`UPDATE users SET
			token_version = COALESCE(token_version, 0) + CASE WHEN
				role IS DISTINCT FROM COALESCE(NULLIF($1, ''), role)
				OR org_id IS DISTINCT FROM $3::int
				OR i3x_write IS DISTINCT FROM $4 THEN 1 ELSE 0 END,
			role = COALESCE(NULLIF($1, ''), role), full_name = $2, org_id = $3, i3x_write = $4
		WHERE id = $5`,
		req.Role, req.FullName, req.OrgID, newI3xWrite, id,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update user"})
		return
	}

	if req.SiteIDs != nil {
		if _, execErr := tx.ExecContext(c.Request.Context(), `DELETE FROM user_sites WHERE user_id = $1`, id); execErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to clear site scope"})
			return
		}
		if assignErr := insertUserSitesTx(c, tx, id, *req.SiteIDs); assignErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to assign sites"})
			return
		}
	}

	if req.AreaIDs != nil {
		if _, execErr := tx.ExecContext(c.Request.Context(), `DELETE FROM user_areas WHERE user_id = $1`, id); execErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to clear area scope"})
			return
		}
		if assignErr := insertUserAreasTx(c, tx, id, *req.AreaIDs); assignErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to assign areas"})
			return
		}
	}

	if commitErr := tx.Commit(); commitErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to commit transaction"})
		return
	}

	// Fetch updated user with all scope info
	var orgName *string
	var siteIDs pq.Int64Array
	var areaIDs pq.Int64Array
	fullQuery := `
		SELECT u.id, u.username, u.role, u.full_name, u.org_id, u.i3x_write, u.created_at, o.name,
		       COALESCE(array_agg(DISTINCT us.site_id) FILTER (WHERE us.site_id IS NOT NULL), '{}'),
		       COALESCE(array_agg(DISTINCT ua.area_id) FILTER (WHERE ua.area_id IS NOT NULL), '{}')
		FROM users u
		LEFT JOIN organizations o ON u.org_id = o.id
		LEFT JOIN user_sites us ON u.id = us.user_id
		LEFT JOIN user_areas ua ON u.id = ua.user_id
		WHERE u.id = $1
		GROUP BY u.id, o.name
	`
	var resp userWithScope
	err = h.db.QueryRowContext(c.Request.Context(), fullQuery, id).Scan(
		&resp.ID, &resp.Username, &resp.Role, &resp.FullName, &resp.OrgID, &resp.I3xWrite,
		&resp.CreatedAt, &orgName, &siteIDs, &areaIDs,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch updated user"})
		return
	}
	resp.OrgName = orgName
	resp.SiteIDs = int64SliceToInt(siteIDs)
	resp.AreaIDs = int64SliceToInt(areaIDs)

	c.JSON(http.StatusOK, resp)
}

// Delete removes a user
func (h *UsersHandler) Delete(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid user ID"})
		return
	}

	// From the session's claims: c.Get("user_id") is never set, and the
	// check let an administrator delete their own account.
	if currentUserID, ok := middleware.GetUserID(c); ok && currentUserID == id {
		c.JSON(http.StatusForbidden, gin.H{"error": "Cannot delete your own account"})
		return
	}

	scope, ok := resolveTargetOrg(c)
	if !ok {
		return
	}

	// Scoped in SQL so an org admin cannot delete users of another tenant —
	// nor the global admin, whose org_id is NULL and matches no scope.
	result, err := h.db.ExecContext(c.Request.Context(),
		`DELETE FROM users WHERE id = $1 AND ($2::int IS NULL OR org_id = $2)`, id, scope)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete user"})
		return
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "User deleted successfully"})
}

// Unlock lifts the lock that failed logins put on an account
// (users.locked_until) and resets the count, so the user can log in again
// before the 30 minutes are up. Scoped like Delete: an organization's
// administrator unlocks only the organization's users.
func (h *UsersHandler) Unlock(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid user ID"})
		return
	}
	scope, ok := resolveTargetOrg(c)
	if !ok {
		return
	}
	result, err := h.db.ExecContext(c.Request.Context(),
		`UPDATE users SET locked_until = NULL, failed_login_count = 0
		 WHERE id = $1 AND ($2::int IS NULL OR org_id = $2)`, id, scope)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to unlock user"})
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "User unlocked"})
}

// ResetMFA turns two-step verification off for somebody who has lost the
// phone and the recovery codes. Scoped like Unlock. For one's own account there
// is the profile page, which asks for the password: a session left open must
// not be enough to take the second factor away.
// @Description  Turns two-step verification off for a user who lost the phone and the recovery codes, and ends their sessions. Where the organization requires it, the next login asks to set it up again. Not for your own account.
// @Tags         Users
// @Produce      json
// @Security     BearerAuth
// @Param        id path int true "User ID"
// @Success      200 {object} map[string]string
// @Failure      403 {object} map[string]string
// @Failure      404 {object} map[string]string
// @Router       /users/{id}/mfa [delete]
// @Summary      Reset a user's two-step verification.
func (h *UsersHandler) ResetMFA(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid user ID"})
		return
	}
	if own, ok := middleware.GetUserID(c); ok && own == id {
		c.JSON(http.StatusForbidden, gin.H{"error": "For your own account use the profile page, which asks for the password"})
		return
	}
	scope, ok := resolveTargetOrg(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var username string
	var org sql.NullInt64
	err = h.db.QueryRowContext(ctx, `
		WITH u AS (
			UPDATE users SET totp_enabled = false, totp_secret = NULL, last_totp_counter = NULL, token_version = token_version + 1
			WHERE id = $1 AND ($2::int IS NULL OR org_id = $2) RETURNING id, username, org_id),
		codes AS (DELETE FROM mfa_recovery_codes WHERE user_id IN (SELECT id FROM u))
		SELECT username, org_id FROM u`, id, scope).Scan(&username, &org)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reset the two-step verification"})
		return
	}
	details := map[string]interface{}{"user_id": id, "username": username}
	if org.Valid {
		details["org_id"] = org.Int64
	}
	audit.Log(c, h.db, audit.Entry{Action: "users.mfa_reset", Success: true, Details: details})
	c.JSON(http.StatusOK, gin.H{"message": "Two-step verification reset"})
}

// --- helpers ---

func insertUserSites(c *gin.Context, tx *sql.Tx, userID int, siteIDs []int) error {
	return insertUserSitesTx(c, tx, userID, siteIDs)
}

func insertUserSitesTx(c *gin.Context, tx *sql.Tx, userID int, siteIDs []int) error {
	for _, sid := range siteIDs {
		if _, err := tx.ExecContext(c.Request.Context(),
			`INSERT INTO user_sites (user_id, site_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
			userID, sid,
		); err != nil {
			return err
		}
	}
	return nil
}

func insertUserAreas(c *gin.Context, tx *sql.Tx, userID int, areaIDs []int) error {
	return insertUserAreasTx(c, tx, userID, areaIDs)
}

func insertUserAreasTx(c *gin.Context, tx *sql.Tx, userID int, areaIDs []int) error {
	for _, aid := range areaIDs {
		if _, err := tx.ExecContext(c.Request.Context(),
			`INSERT INTO user_areas (user_id, area_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
			userID, aid,
		); err != nil {
			return err
		}
	}
	return nil
}

func int64SliceToInt(s pq.Int64Array) []int {
	if len(s) == 0 {
		return []int{}
	}
	out := make([]int, len(s))
	for i, v := range s {
		out[i] = int(v)
	}
	return out
}

func nullableIntSlice(s []int) []int {
	if s == nil {
		return []int{}
	}
	return s
}
