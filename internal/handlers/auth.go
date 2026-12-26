package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"image/png"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/pquerna/otp"
	totpLib "github.com/pquerna/otp/totp"
	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"golang.org/x/crypto/bcrypt"
)

type AuthHandler struct {
	service *auth.Service
	db      *sql.DB
}

func NewAuthHandler(service *auth.Service, db *sql.DB) *AuthHandler {
	return &AuthHandler{service: service, db: db}
}

// Me handles GET /api/auth/me — returns the logged-in user's profile.
func (h *AuthHandler) Me(c *gin.Context) {
	raw, _ := c.Get(middleware.UserKey)
	claims, ok := raw.(jwt.MapClaims)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	userID := int(claims["user_id"].(float64))

	var profile struct {
		ID       int             `json:"id"`
		Username string          `json:"username"`
		FullName *string         `json:"full_name"`
		Email    *string         `json:"email"`
		Role     string          `json:"role"`
		OrgID    *int            `json:"org_id"`
		Perms    map[string]bool `json:"permissions"`
	}
	err := h.db.QueryRowContext(c.Request.Context(),
		`SELECT id, username, full_name, email, role, org_id FROM users WHERE id = $1`, userID,
	).Scan(&profile.ID, &profile.Username, &profile.FullName, &profile.Email, &profile.Role, &profile.OrgID)
	if err == sql.ErrNoRows {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch profile"})
		return
	}
	// Granular flags drive UI affordances (export button, write controls).
	// Admins hold them all; regular users read their row, missing row denies.
	profile.Perms = map[string]bool{}
	if profile.Role == "admin" {
		for _, p := range []string{"can_write_tags", "can_ack_alarms", "can_export_data", "can_export_config", "can_manage_recipes", "can_manage_shifts", "can_view_audit", "can_download_installer", "can_manage_reports"} {
			profile.Perms[p] = true
		}
	} else {
		var w, a, e, ec, r, s, v, d, mr bool
		if err := h.db.QueryRowContext(c.Request.Context(),
			`SELECT COALESCE(can_write_tags,false), COALESCE(can_ack_alarms,false), COALESCE(can_export_data,false), COALESCE(can_export_config,false), COALESCE(can_manage_recipes,false), COALESCE(can_manage_shifts,false), COALESCE(can_view_audit,false), COALESCE(can_download_installer,false), COALESCE(can_manage_reports,false) FROM role_permissions WHERE user_id = $1`, userID,
		).Scan(&w, &a, &e, &ec, &r, &s, &v, &d, &mr); err == nil {
			profile.Perms = map[string]bool{"can_write_tags": w, "can_ack_alarms": a, "can_export_data": e, "can_export_config": ec, "can_manage_recipes": r, "can_manage_shifts": s, "can_view_audit": v, "can_download_installer": d, "can_manage_reports": mr}
		}
	}
	c.JSON(http.StatusOK, profile)
}

// ChangePassword handles PUT /api/auth/me/password.
// Requires old password for verification.
func (h *AuthHandler) ChangePassword(c *gin.Context) {
	raw, _ := c.Get(middleware.UserKey)
	claims, ok := raw.(jwt.MapClaims)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	userID := int(claims["user_id"].(float64))

	var req struct {
		OldPassword string `json:"old_password" binding:"required"`
		NewPassword string `json:"new_password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := auth.ValidatePassword(req.NewPassword); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var currentHash string
	if err := h.db.QueryRowContext(c.Request.Context(),
		`SELECT password_hash FROM users WHERE id = $1`, userID,
	).Scan(&currentHash); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(currentHash), []byte(req.OldPassword)); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "current password is incorrect"})
		return
	}

	newHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to hash password"})
		return
	}

	if _, err = h.db.ExecContext(c.Request.Context(),
		`UPDATE users SET password_hash = $1, must_change_password = false,
			token_version = COALESCE(token_version, 0) + 1 WHERE id = $2`, string(newHash), userID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update password"})
		return
	}
	// Applications the user authorized would otherwise keep refreshing their
	// way past the change.
	_, _ = h.db.ExecContext(c.Request.Context(), `DELETE FROM oauth_refresh_tokens WHERE user_id = $1`, userID)

	// The change retires every session of this user (token_version), this
	// one included; hand it a new token so the user carries on here. A
	// session opened with the default password also loses its confinement.
	token, err := h.service.TokenForUser(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "Password updated. Sign in again with the new password."})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Password updated successfully.", "token": token})
}

func (h *AuthHandler) Login(c *gin.Context) {
	var req models.LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	// Get IP address and user agent for audit logging
	ipAddress := c.ClientIP()
	userAgent := c.GetHeader("User-Agent")

	resp, err := h.service.LoginWithMeta(c.Request.Context(), req, ipAddress, userAgent)
	if errors.Is(err, auth.ErrSSORequired) {
		// The password was right, but the organization signs in with its
		// identity provider: say so, so the login page offers it.
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "sso_required"})
		return
	}
	if err != nil {
		slog.Warn("login failed", "username", req.Username, "ip", ipAddress)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid credentials"})
		return
	}

	slog.Info("login success", "username", req.Username, "ip", ipAddress)
	c.JSON(http.StatusOK, resp)
}

// ForgotPassword handles POST /api/auth/forgot-password (public).
// Always returns 200 to prevent email enumeration.
func (h *AuthHandler) ForgotPassword(c *gin.Context) {
	var req struct {
		Email string `json:"email" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "email is required"})
		return
	}
	// Non-blocking — user lookup + token insert + email send all happen in background.
	// It outlives the request, whose context ends with the answer.
	ctx := context.WithoutCancel(c.Request.Context())
	bg.Go("password reset", func() { h.service.RequestPasswordReset(ctx, req.Email) })
	c.JSON(http.StatusOK, gin.H{"message": "If the email is registered you will receive a reset link shortly."})
}

// ResetPassword handles POST /api/auth/reset-password (public).
func (h *AuthHandler) ResetPassword(c *gin.Context) {
	var req struct {
		Token    string `json:"token"    binding:"required"`
		Password string `json:"password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := auth.ValidatePassword(req.Password); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.service.ResetPassword(c.Request.Context(), req.Token, req.Password); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Password updated successfully."})
}

func (h *AuthHandler) Logout(c *gin.Context) {
	// From the session's claims. This read c.Get("user_id"), which nothing
	// sets: every logout answered 401 and none was recorded.
	uid, ok := middleware.GetUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Not authenticated"})
		return
	}
	username, _ := middleware.GetUsername(c)

	// Get IP address and user agent for audit logging
	ipAddress := c.ClientIP()
	userAgent := c.GetHeader("User-Agent")

	h.service.Logout(uid, username, ipAddress, userAgent)

	c.JSON(http.StatusOK, gin.H{"message": "Logged out successfully"})
}

// MFAVerify handles POST /api/auth/mfa/verify (public).
// Accepts the 5-min mfa_token from Login + a 6-digit TOTP code.
func (h *AuthHandler) MFAVerify(c *gin.Context) {
	var req struct {
		MFAToken string `json:"mfa_token" binding:"required"`
		Code     string `json:"code"      binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	resp, err := h.service.CompleteMFALogin(c.Request.Context(), req.MFAToken, req.Code, c.ClientIP(), c.GetHeader("User-Agent"))
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, resp)
}

// MFASetup handles POST /api/auth/mfa/setup (authenticated).
// Generates a new TOTP secret, stores it (disabled until confirmed), returns QR URL.
func (h *AuthHandler) MFASetup(c *gin.Context) {
	raw, _ := c.Get(middleware.UserKey)
	claims := raw.(jwt.MapClaims)
	userID := int(claims["user_id"].(float64))
	username := claims["username"].(string)
	h.beginTOTPEnrollment(c, userID, username)
}

// beginTOTPEnrollment stores a new TOTP secret, still disabled until a code
// confirms it, and answers with the key and its QR code.
//
// Refused while MFA is on: replacing the secret switched MFA off, so anyone
// holding a session — without the password — could remove the second factor.
// Turning it off takes the password (MFADisable).
func (h *AuthHandler) beginTOTPEnrollment(c *gin.Context, userID int, username string) {
	var enabled bool
	if err := h.db.QueryRowContext(c.Request.Context(),
		`SELECT totp_enabled FROM users WHERE id=$1`, userID).Scan(&enabled); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}
	if enabled {
		c.JSON(http.StatusConflict, gin.H{"error": "MFA is already enabled: disable it first"})
		return
	}

	key, err := totpLib.Generate(totpLib.GenerateOpts{
		Issuer:      "OpenEdge",
		AccountName: username,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate TOTP secret"})
		return
	}

	sealed, err := crypto.Seal(key.Secret())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save TOTP secret"})
		return
	}
	// Store secret (still disabled — user must confirm with a valid code first)
	if _, err := h.db.ExecContext(c.Request.Context(),
		`UPDATE users SET totp_secret=$1, totp_enabled=false WHERE id=$2`, sealed, userID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save TOTP secret"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"secret":   key.Secret(),
		"qr_url":   key.URL(),
		"qr_png":   totpQRDataURL(key),
		"issuer":   "OpenEdge",
		"username": username,
	})
}

// MFAEnrollStart handles POST /api/auth/mfa/enroll/start (public, with the
// setup token a login returns when the organization requires MFA).
func (h *AuthHandler) MFAEnrollStart(c *gin.Context) {
	var req struct {
		SetupToken string `json:"mfa_setup_token" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "mfa_setup_token is required"})
		return
	}
	userID, username, err := auth.ParseMFASetupToken(req.SetupToken)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	h.beginTOTPEnrollment(c, userID, username)
}

// MFAEnrollFinish handles POST /api/auth/mfa/enroll/finish: the first code
// turns MFA on and completes the login, with the recovery codes.
func (h *AuthHandler) MFAEnrollFinish(c *gin.Context) {
	var req struct {
		SetupToken string `json:"mfa_setup_token" binding:"required"`
		Code       string `json:"code" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "mfa_setup_token and code are required"})
		return
	}
	resp, err := h.service.CompleteMFAEnrollment(c.Request.Context(), req.SetupToken, req.Code, c.ClientIP(), c.GetHeader("User-Agent"))
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, resp)
}

// totpQRDataURL draws the enrollment QR code here, as a PNG data URL.
//
// The web UI used to build it by sending the otpauth:// URL — the TOTP secret
// itself — to api.qrserver.com in an <img> src: every enrollment handed the
// second factor of an account to a third party, and on a plant network with no
// internet the code never appeared at all. Empty on failure; the UI then shows
// only the key to type in.
func totpQRDataURL(key *otp.Key) string {
	img, err := key.Image(240, 240)
	if err != nil {
		return ""
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// MFAEnable handles POST /api/auth/mfa/enable (authenticated).
// Verifies the first TOTP code and activates MFA for the user.
func (h *AuthHandler) MFAEnable(c *gin.Context) {
	raw, _ := c.Get(middleware.UserKey)
	claims := raw.(jwt.MapClaims)
	userID := int(claims["user_id"].(float64))

	var req struct {
		Code string `json:"code" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var secret string
	if err := h.db.QueryRowContext(c.Request.Context(),
		`SELECT totp_secret FROM users WHERE id=$1 AND totp_secret IS NOT NULL`, userID,
	).Scan(&secret); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "run /mfa/setup first"})
		return
	}

	secret, err := crypto.Open(secret)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "the stored MFA secret cannot be read (ENCRYPTION_KEY changed): run /mfa/setup again"})
		return
	}
	if !totpLib.Validate(req.Code, secret) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid code — try again"})
		return
	}

	if _, err := h.db.ExecContext(c.Request.Context(),
		`UPDATE users SET totp_enabled=true WHERE id=$1`, userID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to enable MFA"})
		return
	}
	codes, _ := h.service.GenerateRecoveryCodes(c.Request.Context(), userID)
	c.JSON(http.StatusOK, gin.H{"message": "MFA attivato con successo", "recovery_codes": codes})
}

// MFADisable handles DELETE /api/auth/mfa/disable (authenticated).
// Requires current password confirmation before disabling MFA.
func (h *AuthHandler) MFADisable(c *gin.Context) {
	raw, _ := c.Get(middleware.UserKey)
	claims := raw.(jwt.MapClaims)
	userID := int(claims["user_id"].(float64))

	var req struct {
		Password string `json:"password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var hash string
	if err := h.db.QueryRowContext(c.Request.Context(),
		`SELECT password_hash FROM users WHERE id=$1`, userID,
	).Scan(&hash); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "user not found"})
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "password errata"})
		return
	}

	if _, err := h.db.ExecContext(c.Request.Context(),
		`UPDATE users SET totp_enabled=false, totp_secret=NULL WHERE id=$1`, userID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to disable MFA"})
		return
	}
	// The old recovery codes went on working as a second factor nobody had.
	_, _ = h.db.ExecContext(c.Request.Context(), `DELETE FROM mfa_recovery_codes WHERE user_id=$1`, userID)
	c.JSON(http.StatusOK, gin.H{"message": "MFA disattivato"})
}

// MFAStatus handles GET /api/auth/mfa/status (authenticated).
func (h *AuthHandler) MFAStatus(c *gin.Context) {
	raw, _ := c.Get(middleware.UserKey)
	claims := raw.(jwt.MapClaims)
	userID := int(claims["user_id"].(float64))

	var enabled bool
	_ = h.db.QueryRowContext(c.Request.Context(),
		`SELECT totp_enabled FROM users WHERE id=$1`, userID,
	).Scan(&enabled)
	c.JSON(http.StatusOK, gin.H{"mfa_enabled": enabled})
}

// MFARegenerateCodes handles POST /api/auth/mfa/recovery-codes (authenticated).
func (h *AuthHandler) MFARegenerateCodes(c *gin.Context) {
	raw, _ := c.Get(middleware.UserKey)
	claims := raw.(jwt.MapClaims)
	userID := int(claims["user_id"].(float64))

	var enabled bool
	if err := h.db.QueryRowContext(c.Request.Context(),
		`SELECT totp_enabled FROM users WHERE id=$1`, userID,
	).Scan(&enabled); err != nil || !enabled {
		c.JSON(http.StatusBadRequest, gin.H{"error": "MFA non attivo"})
		return
	}
	codes, err := h.service.GenerateRecoveryCodes(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate recovery codes"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"recovery_codes": codes})
}
