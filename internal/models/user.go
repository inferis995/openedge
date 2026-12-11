package models

import "time"

type UserRole string

const (
	RoleAdmin UserRole = "admin"
	RoleUser  UserRole = "user"
	// RoleAssessor runs OT security assessments (docs/modules/ASSESSMENT.md) in its own
	// organization and in those it is assigned to; elsewhere it is a user.
	RoleAssessor UserRole = "assessor"
)

type User struct {
	ID           int       `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"` // Never expose hash in JSON
	Role         UserRole  `json:"role"`
	FullName     string    `json:"full_name"`
	OrgID        *int      `json:"org_id"` // NULL for global admin
	I3xWrite     bool      `json:"i3x_write"`
	SiteIDs      []int     `json:"site_ids"` // empty = access all org sites
	AreaIDs      []int     `json:"area_ids"` // empty = access all accessible areas
	CreatedAt    time.Time `json:"created_at"`
	// Granular flags for UI affordances (export button, write controls).
	// Admins hold them all; empty for users without a row denies.
	Permissions map[string]bool `json:"permissions,omitempty"`
	// Still on the built-in default password: the session may do nothing but
	// change it (middleware.RequireAuth).
	MustChangePassword bool `json:"must_change_password,omitempty"`
}

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type LoginResponse struct {
	Token            string `json:"token,omitempty"`
	User             User   `json:"user,omitempty"`
	MFARequired      bool   `json:"mfa_required,omitempty"`
	MFAToken         string `json:"mfa_token,omitempty"`
	MFASetupRequired bool   `json:"mfa_setup_required,omitempty"`
	// MFASetupToken lets a user whose organization requires MFA, and who has
	// none yet, enroll it before the login completes (10 minutes, enrollment only).
	MFASetupToken string `json:"mfa_setup_token,omitempty"`
	// RecoveryCodes are returned once, when an enrollment completes the login.
	RecoveryCodes []string `json:"recovery_codes,omitempty"`
}
