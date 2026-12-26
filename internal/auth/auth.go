package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"github.com/ralph/industrial-edge-middleware/internal/audit/record"
	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"golang.org/x/crypto/bcrypt"
)

const (
	// maxFailedLogins / lockoutDuration implement the documented policy:
	// 5 failures → 30-minute lock. Both the password stage and the MFA stage
	// spend from this same budget.
	maxFailedLogins = 5
	lockoutDuration = 30 * time.Minute

	// TOTP parameters. totpSkew is deliberately kept at 1 step (±30 s, i.e. a 90 s
	// acceptance window) — RFC 6238 §5.2 names one step as the largest skew that
	// should be tolerated. Combined with replay tracking (users.last_totp_counter)
	// each generated code is usable exactly once.
	totpPeriod = 30
	totpSkew   = 1
)

var totpOpts = totp.ValidateOpts{
	Period:    totpPeriod,
	Skew:      0, // we walk the window ourselves so we learn WHICH step matched
	Digits:    otp.DigitsSix,
	Algorithm: otp.AlgorithmSHA1,
}

// validateTOTPWithCounter validates code against secret and, on success, returns the
// time-step counter that matched. The caller needs the counter to reject replays:
// totp.Validate alone accepts the same code for the entire skew window.
func validateTOTPWithCounter(secret, code string) (bool, int64) {
	if secret == "" || code == "" {
		return false, 0
	}
	current := time.Now().Unix() / totpPeriod
	for delta := int64(-totpSkew); delta <= totpSkew; delta++ {
		counter := current + delta
		ok, err := totp.ValidateCustom(code, secret, time.Unix(counter*totpPeriod, 0).UTC(), totpOpts)
		if err == nil && ok {
			return true, counter
		}
	}
	return false, 0
}

// openTOTP is the TOTP secret behind users.totp_secret. One that cannot be read
// (another ENCRYPTION_KEY than the one it was stored with) matches no code: the
// recovery codes still work, and an administrator can reset the account's MFA.
func openTOTP(userID int, stored string) string {
	secret, err := crypto.Open(stored)
	if err != nil {
		slog.Error("the MFA secret of an account cannot be read: its codes are refused", "user_id", userID, "err", err)
		return ""
	}
	return secret
}

func validateTOTP(secret, code string) bool {
	ok, _ := validateTOTPWithCounter(secret, code)
	return ok
}

// GenerateRecoveryCodes creates 8 one-time recovery codes, stores hashes in DB,
// and returns the plaintext codes to show to the user once.
func (s *Service) GenerateRecoveryCodes(ctx context.Context, userID int) ([]string, error) {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM mfa_recovery_codes WHERE user_id=$1`, userID); err != nil {
		return nil, err
	}
	codes := make([]string, 8)
	for i := range codes {
		b := make([]byte, 6)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		plain := fmt.Sprintf("%X-%X-%X", b[0:2], b[2:4], b[4:6])
		// DefaultCost, not MinCost: a recovery code carries only ~48 bits of entropy,
		// so cost 4 made an offline crack of a leaked mfa_recovery_codes table cheap.
		// Existing stored codes keep working — bcrypt encodes its cost in the hash,
		// so CompareHashAndPassword still verifies them at their original cost.
		hash, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
		if err != nil {
			return nil, err
		}
		if _, err := s.db.ExecContext(ctx,
			`INSERT INTO mfa_recovery_codes (user_id, code_hash) VALUES ($1, $2)`, userID, string(hash)); err != nil {
			return nil, err
		}
		codes[i] = plain
	}
	return codes, nil
}

// SecretKey is loaded from JWT_SECRET env var at startup; the process exits if it is not set.
var SecretKey []byte

func init() {
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		log.Fatal("[AUTH] JWT_SECRET environment variable is required. " +
			"Generate one with: openssl rand -hex 32")
	}
	if len(secret) < 32 {
		log.Fatal("[AUTH] JWT_SECRET is too short — minimum 32 characters required. " +
			"Generate a secure one with: openssl rand -hex 32")
	}
	SecretKey = []byte(secret)
}

type Service struct {
	db *sql.DB
}

func NewService(db *sql.DB) *Service {
	return &Service{db: db}
}

// LoginRequestWithMeta extends LoginRequest with metadata for audit logging
type LoginRequestWithMeta struct {
	models.LoginRequest
	IPAddress string
	UserAgent string
}

// Login verifies credentials and returns a JWT token and user info
func (s *Service) Login(ctx context.Context, req models.LoginRequest) (*models.LoginResponse, error) {
	return s.LoginWithMeta(ctx, req, "", "")
}

// registerFailedLogin increments failed_login_count and, at maxFailedLogins, locks
// the account for lockoutDuration. It is shared by the password stage and the MFA
// stage so that MFA guesses are counted against the same budget — previously the
// counters were reset the instant the password matched, which meant an attacker
// holding a valid password could brute force the 6-digit TOTP code forever.
// Returns the new failure count.
func (s *Service) registerFailedLogin(ctx context.Context, user models.User, currentCount int, ipAddress string) int {
	newCount := currentCount + 1
	if newCount >= maxFailedLogins {
		lockUntil := time.Now().Add(lockoutDuration)
		_, _ = s.db.ExecContext(ctx,
			`UPDATE users SET failed_login_count=$1, locked_until=$2 WHERE id=$3`,
			newCount, lockUntil, user.ID)
		// Log security event
		go func() {
			_, _ = s.db.ExecContext(context.Background(), `INSERT INTO security_events (org_id, event_type, severity, actor, resource, detail)
				VALUES ($1, 'account_locked', 'high', $2, $3, '{}')`,
				user.OrgID, user.Username, ipAddress)
		}()
	} else {
		_, _ = s.db.ExecContext(ctx,
			`UPDATE users SET failed_login_count=$1 WHERE id=$2`,
			newCount, user.ID)
	}
	return newCount
}

// clearLockoutState resets the lockout counters. Called only once a login is
// COMPLETE — i.e. after the MFA stage when MFA is enabled, never merely because
// the password was right.
func (s *Service) clearLockoutState(ctx context.Context, userID int) {
	_, _ = s.db.ExecContext(ctx,
		`UPDATE users SET failed_login_count=0, locked_until=NULL WHERE id=$1`, userID)
}

// checkLockout reports the lockout error for a user, or nil if not locked.
func (s *Service) checkLockout(ctx context.Context, user models.User, lockedUntil sql.NullTime, ipAddress, userAgent, action string) error {
	if !lockedUntil.Valid || !lockedUntil.Time.After(time.Now()) {
		return nil
	}
	s.logAudit(&user.ID, user.Username, action, ipAddress, userAgent, map[string]interface{}{
		"reason":       "account_locked",
		"locked_until": lockedUntil.Time.Format(time.RFC3339),
	}, false)
	// Log security event
	go func() {
		_, _ = s.db.ExecContext(context.Background(), `INSERT INTO security_events (org_id, event_type, severity, actor, resource, detail)
			VALUES ($1, 'account_locked_attempt', 'high', $2, $3, '{}')`,
			user.OrgID, user.Username, ipAddress)
	}()
	return errors.New("account bloccato fino a " + lockedUntil.Time.Format("15:04:05 02/01/2006"))
}

// LoginWithMeta verifies credentials and returns a JWT token and user info with audit logging
func (s *Service) LoginWithMeta(ctx context.Context, req models.LoginRequest, ipAddress, userAgent string) (*models.LoginResponse, error) {
	var user models.User
	var passwordHash string
	var failedLoginCount int
	var lockedUntil sql.NullTime
	var totpEnabled bool
	var totpSecret sql.NullString

	query := `SELECT id, username, password_hash, role, full_name, org_id, i3x_write, created_at,
	          failed_login_count, locked_until, totp_enabled, totp_secret FROM users WHERE username = $1`
	err := s.db.QueryRowContext(ctx, query, req.Username).Scan(
		&user.ID, &user.Username, &passwordHash, &user.Role, &user.FullName, &user.OrgID, &user.I3xWrite, &user.CreatedAt,
		&failedLoginCount, &lockedUntil, &totpEnabled, &totpSecret,
	)

	if err == sql.ErrNoRows {
		// Log failed login attempt (user not found)
		s.logAudit(nil, req.Username, "login", ipAddress, userAgent, map[string]interface{}{
			"reason": "user_not_found",
		}, false)
		return nil, errors.New("invalid credentials")
	}
	if err != nil {
		return nil, err
	}

	// Check account lockout
	if lockErr := s.checkLockout(ctx, user, lockedUntil, ipAddress, userAgent, "login"); lockErr != nil {
		return nil, lockErr
	}

	// An organization that signs in only through its identity provider
	// (oidc_providers.sso_required) refuses passwords. Decided after the
	// password check, so the answer does not tell who exists; a wrong
	// password is not counted towards the lockout either, or anyone could
	// lock an SSO user out of their provider sign-in by guessing.
	ssoRequired := false
	if user.OrgID != nil {
		var reqErr error
		if ssoRequired, reqErr = s.orgRequiresSSO(ctx, *user.OrgID); reqErr != nil {
			// Fail closed, as for the MFA policy below.
			return nil, fmt.Errorf("failed to verify org SSO policy: %w", reqErr)
		}
	}

	// Verify password
	if err := bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(req.Password)); err != nil {
		if ssoRequired {
			s.logAudit(&user.ID, user.Username, "login", ipAddress, userAgent, map[string]interface{}{
				"reason": "invalid_password_sso_required",
			}, false)
			return nil, errors.New("invalid credentials")
		}
		newCount := s.registerFailedLogin(ctx, user, failedLoginCount, ipAddress)
		// Log failed login attempt (wrong password)
		s.logAudit(&user.ID, user.Username, "login", ipAddress, userAgent, map[string]interface{}{
			"reason":             "invalid_password",
			"failed_login_count": newCount,
		}, false)
		return nil, errors.New("invalid credentials")
	}
	if ssoRequired {
		s.logAudit(&user.ID, user.Username, "login", ipAddress, userAgent, map[string]interface{}{
			"reason": "sso_required",
		}, false)
		return nil, ErrSSORequired
	}

	// NOTE: the lockout counters are deliberately NOT reset here. The password is
	// only the first factor; clearing the budget now would make the 5-failure lock
	// unreachable for the MFA stage. They are cleared once the login is COMPLETE —
	// below for the no-MFA path, and in CompleteMFALogin otherwise.

	// Block login if org requires MFA and user hasn't set it up
	if !totpEnabled {
		var orgMFARequired bool
		if user.OrgID != nil {
			if err := s.db.QueryRowContext(ctx,
				`SELECT mfa_required FROM organizations WHERE id=$1`, *user.OrgID,
			).Scan(&orgMFARequired); err != nil && err != sql.ErrNoRows {
				// DB error: fail closed — deny login rather than silently bypass MFA policy
				return nil, fmt.Errorf("failed to verify org MFA policy: %w", err)
			}
		}
		if orgMFARequired {
			// Not a dead end: the password is proven, so hand over a token
			// that can only enroll MFA. Without it a user of such an
			// organization could never sign in to set it up.
			setupToken, tokErr := generateMFASetupToken(user.ID, user.Username)
			if tokErr != nil {
				return nil, tokErr
			}
			return &models.LoginResponse{MFASetupRequired: true, MFASetupToken: setupToken}, nil
		}
	}

	// If MFA is enabled, return a short-lived challenge token instead of the full JWT
	if totpEnabled && totpSecret.Valid && totpSecret.String != "" {
		mfaToken, err := s.generateMFAToken(user.ID)
		if err != nil {
			return nil, err
		}
		return &models.LoginResponse{MFARequired: true, MFAToken: mfaToken}, nil
	}

	// No MFA — login is complete, so the lockout budget may be cleared now.
	s.clearLockoutState(ctx, user.ID)
	_, _ = s.db.ExecContext(ctx,
		`UPDATE users SET last_login_at=NOW(), last_login_ip=$1 WHERE id=$2`, ipAddress, user.ID)
	s.fillPermissions(ctx, &user)

	token, err := s.generateToken(ctx, &user)
	if err != nil {
		return nil, err
	}

	s.logAudit(&user.ID, user.Username, "login", ipAddress, userAgent, map[string]interface{}{
		"role": user.Role,
	}, true)

	return &models.LoginResponse{Token: token, User: user}, nil
}

// fillPermissions attaches the granular UI flags to a user loaded at login.
// Admins hold them all; a missing role_permissions row denies everything.
func (s *Service) fillPermissions(ctx context.Context, user *models.User) {
	user.Permissions = map[string]bool{}
	keys := []string{"can_write_tags", "can_ack_alarms", "can_export_data", "can_export_config", "can_manage_recipes", "can_manage_shifts", "can_view_audit", "can_download_installer", "can_manage_reports"}
	if user.Role == models.RoleAdmin {
		for _, k := range keys {
			user.Permissions[k] = true
		}
		return
	}
	var w, a, e, ec, r, sh, v, d, mr bool
	if err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(can_write_tags,false), COALESCE(can_ack_alarms,false), COALESCE(can_export_data,false), COALESCE(can_export_config,false), COALESCE(can_manage_recipes,false), COALESCE(can_manage_shifts,false), COALESCE(can_view_audit,false), COALESCE(can_download_installer,false), COALESCE(can_manage_reports,false) FROM role_permissions WHERE user_id = $1`, user.ID,
	).Scan(&w, &a, &e, &ec, &r, &sh, &v, &d, &mr); err == nil {
		vals := []bool{w, a, e, ec, r, sh, v, d, mr}
		for i, k := range keys {
			user.Permissions[k] = vals[i]
		}
	}
}

// generateMFAToken creates a 5-minute JWT used only as a step-up challenge token.
func (s *Service) generateMFAToken(userID int) (string, error) {
	claims := jwt.MapClaims{
		"user_id":  userID,
		"mfa_step": true,
		"exp":      time.Now().Add(5 * time.Minute).Unix(),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(SecretKey)
}

// CompleteMFALogin verifies a TOTP code from a mfa_step token and returns the full JWT.
func (s *Service) CompleteMFALogin(ctx context.Context, mfaToken, code, ipAddress, userAgent string) (*models.LoginResponse, error) {
	token, err := jwt.Parse(mfaToken, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return SecretKey, nil
	})
	if err != nil || !token.Valid {
		return nil, errors.New("invalid or expired MFA token")
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok || claims["mfa_step"] != true {
		return nil, errors.New("not an MFA step token")
	}
	userIDFloat, ok := claims["user_id"].(float64)
	if !ok || userIDFloat == 0 {
		return nil, errors.New("invalid MFA token: missing user_id")
	}
	userID := int(userIDFloat)

	var user models.User
	var totpSecret string
	var failedLoginCount int
	var lockedUntil sql.NullTime
	var lastTOTPCounter sql.NullInt64
	err = s.db.QueryRowContext(ctx,
		`SELECT id, username, role, full_name, org_id, i3x_write, created_at, totp_secret,
		        failed_login_count, locked_until, last_totp_counter
		 FROM users WHERE id = $1 AND totp_enabled = true`, userID,
	).Scan(&user.ID, &user.Username, &user.Role, &user.FullName, &user.OrgID, &user.I3xWrite, &user.CreatedAt, &totpSecret,
		&failedLoginCount, &lockedUntil, &lastTOTPCounter)
	if err != nil {
		return nil, errors.New("user not found or MFA not enabled")
	}

	// The MFA stage enforces the same lockout as the password stage: an attacker who
	// already knows the password must not get unlimited attempts at the 6-digit code.
	if lockErr := s.checkLockout(ctx, user, lockedUntil, ipAddress, userAgent, "mfa_verify"); lockErr != nil {
		return nil, lockErr
	}

	totpOK, matchedCounter := validateTOTPWithCounter(openTOTP(user.ID, totpSecret), code)
	// Replay guard: a TOTP code stays arithmetically valid for the whole skew window,
	// so without this a code observed once (shoulder-surfed, phished, logged by a
	// proxy) could be submitted again. Counters must strictly increase.
	if totpOK && lastTOTPCounter.Valid && matchedCounter <= lastTOTPCounter.Int64 {
		newCount := s.registerFailedLogin(ctx, user, failedLoginCount, ipAddress)
		s.logAudit(&user.ID, user.Username, "mfa_verify", ipAddress, userAgent, map[string]interface{}{
			"reason":             "replayed_code",
			"failed_login_count": newCount,
		}, false)
		return nil, errors.New("codice MFA non valido")
	}

	usedRecoveryCode := false
	if !totpOK {
		// Try recovery codes
		rows, qErr := s.db.QueryContext(ctx,
			`SELECT id, code_hash FROM mfa_recovery_codes WHERE user_id=$1 AND used_at IS NULL`, userID)
		usedID := 0
		if qErr == nil {
			defer rows.Close()
			for rows.Next() {
				var rcID int
				var rcHash string
				if err := rows.Scan(&rcID, &rcHash); err != nil {
					continue
				}
				if bcrypt.CompareHashAndPassword([]byte(rcHash), []byte(code)) == nil {
					usedID = rcID
					break
				}
			}
			qErr = rows.Err()
		}
		if qErr != nil && usedID == 0 {
			// The code may be good: not a failed attempt.
			return nil, fmt.Errorf("reading the recovery codes: %w", qErr)
		}
		if usedID == 0 {
			newCount := s.registerFailedLogin(ctx, user, failedLoginCount, ipAddress)
			s.logAudit(&user.ID, user.Username, "mfa_verify", ipAddress, userAgent, map[string]interface{}{
				"reason":             "invalid_code",
				"failed_login_count": newCount,
			}, false)
			return nil, errors.New("codice MFA non valido")
		}
		usedRecoveryCode = true
		_, _ = s.db.ExecContext(ctx, `UPDATE mfa_recovery_codes SET used_at=NOW() WHERE id=$1`, usedID)
		s.logAudit(&user.ID, user.Username, "mfa_verify_recovery", ipAddress, userAgent, map[string]interface{}{
			"recovery_code_id": usedID,
		}, true)
	}

	// Login is complete — now, and only now, clear the lockout budget.
	s.clearLockoutState(ctx, user.ID)
	if !usedRecoveryCode {
		// Burn the accepted time step so the same code cannot be presented again.
		_, _ = s.db.ExecContext(ctx,
			`UPDATE users SET last_totp_counter=$1 WHERE id=$2`, matchedCounter, user.ID)
	}
	_, _ = s.db.ExecContext(ctx,
		`UPDATE users SET last_login_at=NOW(), last_login_ip=$1 WHERE id=$2`, ipAddress, user.ID)
	s.fillPermissions(ctx, &user)

	fullToken, err := s.generateToken(ctx, &user)
	if err != nil {
		return nil, err
	}

	s.logAudit(&user.ID, user.Username, "login", ipAddress, userAgent, map[string]interface{}{
		"role": user.Role, "mfa": true,
	}, true)

	return &models.LoginResponse{Token: fullToken, User: user}, nil
}

// tokenVersion reads users.token_version — the JWT invalidation epoch, bumped on
// password reset. Falls back to 0 (never blocks a login) if the column cannot be read.
func (s *Service) tokenVersion(ctx context.Context, userID int) int {
	if s.db == nil {
		return 0
	}
	var v int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(token_version, 0) FROM users WHERE id=$1`, userID).Scan(&v); err != nil {
		log.Printf("[AUTH] Failed to read token_version for user %d: %v", userID, err)
		return 0
	}
	return v
}

// mustChangePassword reads users.must_change_password. An error reads as
// false: like tokenVersion, it must never block a login.
func (s *Service) mustChangePassword(ctx context.Context, userID int) bool {
	if s.db == nil {
		return false
	}
	var v bool
	if err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(must_change_password, false) FROM users WHERE id=$1`, userID).Scan(&v); err != nil {
		return false
	}
	return v || (PasswordExpired != nil && PasswordExpired(ctx, userID))
}

// TokenForUser mints a fresh session token for userID, as a login would: the
// caller has already proven who it is (a password change, for one).
func (s *Service) TokenForUser(ctx context.Context, userID int) (string, error) {
	var user models.User
	if err := s.db.QueryRowContext(ctx,
		`SELECT id, username, role, full_name, org_id, i3x_write, created_at FROM users WHERE id = $1`, userID,
	).Scan(&user.ID, &user.Username, &user.Role, &user.FullName, &user.OrgID, &user.I3xWrite, &user.CreatedAt); err != nil {
		return "", err
	}
	return s.generateToken(ctx, &user)
}

// generateToken signs a session token for user, and sets user.MustChangePassword
// from the database so the login response tells the UI too.
func (s *Service) generateToken(ctx context.Context, user *models.User) (string, error) {
	return s.signToken(ctx, user, true)
}

// signToken signs the session token. withPasswordChange: the session of an
// account whose password must change is confined to changing it — not a
// single sign-on session, which has no password to change.
func (s *Service) signToken(ctx context.Context, user *models.User, withPasswordChange bool) (string, error) {
	if withPasswordChange {
		user.MustChangePassword = s.mustChangePassword(ctx, user.ID)
	}
	claims := jwt.MapClaims{
		"user_id":   user.ID,
		"username":  user.Username,
		"role":      user.Role,
		"i3x_write": user.I3xWrite,
		"exp":       time.Now().Add(24 * time.Hour).Unix(),
		// When the session began: an organization's account policy may ask to
		// sign in again after a while (docs/modules/COMPLIANCE.md).
		"iat": time.Now().Unix(),
		// JWT invalidation epoch, checked on every request by
		// middleware.RequireAuth: a password change or reset, or a change of
		// role, organization or i3x_write, bumps users.token_version and
		// retires every token minted before it.
		"token_version": s.tokenVersion(ctx, user.ID),
	}

	// Include org_id if it's not nil (NULL for global admin)
	if user.OrgID != nil {
		claims["org_id"] = *user.OrgID
	}
	if user.MustChangePassword {
		claims[PasswordChangeClaim] = true
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(SecretKey)
}

// PasswordChangeClaim marks the token of an account still on the default
// password. middleware.RequireAuth confines it to changing the password.
const PasswordChangeClaim = "pwd_change"

// logAudit writes an audit log entry to the database
func (s *Service) logAudit(userID *int, username, action, ipAddress, userAgent string, details map[string]interface{}, success bool) {
	var detailsJSON []byte
	if details != nil {
		detailsJSON, _ = json.Marshal(details)
	}
	r := record.Record{Username: username, Action: action, IP: ipAddress, UserAgent: userAgent, Details: detailsJSON, Success: success}
	if userID != nil {
		r.UserID = *userID
	}
	record.Write(s.db, r)
}

// Logout logs the logout event
func (s *Service) Logout(userID int, username, ipAddress, userAgent string) {
	s.logAudit(&userID, username, "logout", ipAddress, userAgent, nil, true)
}
