package auth

import (
	"context"
	"database/sql"
	"errors"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"golang.org/x/crypto/bcrypt"
)

// Errors of a re-authentication (an electronic signature, docs/modules/COMPLIANCE.md).
var (
	ErrReauthPassword    = errors.New("re-authentication failed: wrong password")
	ErrReauthMFARequired = errors.New("re-authentication needs the MFA code of this account")
	ErrReauthMFA         = errors.New("re-authentication failed: wrong or reused MFA code")
	ErrReauthLocked      = errors.New("the account is locked")
	ErrReauthNoUser      = errors.New("the signer's account no longer exists")
)

// Reauthenticated is who proved, again, to be who they are.
type Reauthenticated struct {
	UserID   int
	Username string
	FullName string
	OrgID    *int
	MFA      bool // the second factor was checked too
}

// Reauthenticate checks, inside a session, that the person at the keyboard
// is the account's owner: the password and, when the account has MFA, a
// TOTP code (a recovery code is not accepted for a signature). Failures
// spend the same lockout budget as a login, so a signature dialog cannot
// be used to guess a password; a TOTP code is burned once accepted.
func (s *Service) Reauthenticate(ctx context.Context, userID int, password, totpCode, ipAddress, userAgent, purpose string) (*Reauthenticated, error) {
	var user models.User
	var hash string
	var failed int
	var lockedUntil sql.NullTime
	var totpEnabled bool
	var totpSecret sql.NullString
	var lastCounter sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT id, username, password_hash, COALESCE(full_name, ''), org_id,
		COALESCE(failed_login_count, 0), locked_until, COALESCE(totp_enabled, false), totp_secret, last_totp_counter
		FROM users WHERE id = $1`, userID).
		Scan(&user.ID, &user.Username, &hash, &user.FullName, &user.OrgID, &failed, &lockedUntil, &totpEnabled, &totpSecret, &lastCounter)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrReauthNoUser
	}
	if err != nil {
		return nil, err
	}
	if lockErr := s.checkLockout(ctx, user, lockedUntil, ipAddress, userAgent, "esign.reauth"); lockErr != nil {
		return nil, ErrReauthLocked
	}
	fail := func(reason string, e error) (*Reauthenticated, error) {
		n := s.registerFailedLogin(ctx, user, failed, ipAddress)
		s.logAudit(&user.ID, user.Username, "esign.reauth", ipAddress, userAgent, map[string]interface{}{
			"reason": reason, "purpose": purpose, "failed_login_count": n, "org_id": user.OrgID,
		}, false)
		return nil, e
	}
	if password == "" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return fail("invalid_password", ErrReauthPassword)
	}
	out := &Reauthenticated{UserID: user.ID, Username: user.Username, FullName: user.FullName, OrgID: user.OrgID}
	if totpEnabled && totpSecret.Valid && totpSecret.String != "" {
		if totpCode == "" {
			// Not a failure: the dialog asks for the code.
			return nil, ErrReauthMFARequired
		}
		ok, counter := validateTOTPWithCounter(openTOTP(user.ID, totpSecret.String), totpCode)
		if !ok || (lastCounter.Valid && counter <= lastCounter.Int64) {
			return fail("invalid_mfa_code", ErrReauthMFA)
		}
		_, _ = s.db.ExecContext(ctx, `UPDATE users SET last_totp_counter = $1 WHERE id = $2`, counter, user.ID)
		out.MFA = true
	}
	s.clearLockoutState(ctx, user.ID)
	return out, nil
}
