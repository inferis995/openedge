package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// ErrSSORequired: the user's organization signs in only through its
// identity provider (oidc_providers.sso_required). Global administrators
// (org_id NULL) are never subject to it: they are the way back in when the
// provider is down or misconfigured.
var ErrSSORequired = errors.New("this organization signs in with single sign-on")

// orgRequiresSSO reports whether an organization has an enabled identity
// provider with password sign-in turned off.
func (s *Service) orgRequiresSSO(ctx context.Context, orgID int) (bool, error) {
	var required bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM oidc_providers
		WHERE org_id = $1 AND enabled AND sso_required)`, orgID).Scan(&required)
	return required, err
}

// CompleteSSOLogin finishes a sign-in an organization's identity provider
// vouched for and the sso package resolved to userID: the same checks and
// the same session token as a password login. The account lockout holds
// (a locked account stays locked whichever way it signs in); the session is
// not confined to a password change, since the user has no password here.
// MFA is the identity provider's.
func (s *Service) CompleteSSOLogin(ctx context.Context, userID, orgID int, ipAddress, userAgent string, details map[string]interface{}) (*models.LoginResponse, error) {
	var user models.User
	var lockedUntil sql.NullTime
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, role, COALESCE(full_name, ''), org_id, i3x_write, created_at, locked_until
		 FROM users WHERE id = $1 AND org_id = $2`, userID, orgID,
	).Scan(&user.ID, &user.Username, &user.Role, &user.FullName, &user.OrgID, &user.I3xWrite, &user.CreatedAt, &lockedUntil)
	if err != nil {
		return nil, fmt.Errorf("sso user: %w", err)
	}
	if lockErr := s.checkLockout(ctx, user, lockedUntil, ipAddress, userAgent, "sso_login"); lockErr != nil {
		return nil, lockErr
	}
	_, _ = s.db.ExecContext(ctx,
		`UPDATE users SET last_login_at=NOW(), last_login_ip=$1 WHERE id=$2`, nullIP(ipAddress), user.ID)
	s.fillPermissions(ctx, &user)
	token, err := s.signToken(ctx, &user, false)
	if err != nil {
		return nil, err
	}
	if details == nil {
		details = map[string]interface{}{}
	}
	details["method"] = "sso"
	details["role"] = user.Role
	s.logAudit(&user.ID, user.Username, "login", ipAddress, userAgent, details, true)
	return &models.LoginResponse{Token: token, User: user}, nil
}

// AuditSSOFailure records a refused single sign-on (an unverified e-mail,
// a domain or group not allowed, a token that does not verify...).
func (s *Service) AuditSSOFailure(userID *int, username, ipAddress, userAgent string, details map[string]interface{}) {
	s.logAudit(userID, username, "sso_login", ipAddress, userAgent, details, false)
}

func nullIP(ip string) interface{} {
	if ip == "" {
		return nil
	}
	return ip
}
