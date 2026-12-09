package auth

import "context"

// Hooks of an organization's account policy (the esignature module of the
// Compliance pack, docs/modules/COMPLIANCE.md). core-api sets them at start-up; left
// nil, only the built-in rules apply.
var (
	// PasswordPolicy checks a password an organization's user is about to
	// set against the organization's policy (length, character classes).
	PasswordPolicy func(ctx context.Context, orgID int, password string) error
	// PasswordExpired reports that a user's password is older than the
	// organization's maximum age: the next session may only change it.
	PasswordExpired func(ctx context.Context, userID int) bool
)

// ValidatePasswordFor is ValidatePassword plus, for a user of an
// organization, the organization's own policy.
func ValidatePasswordFor(ctx context.Context, orgID *int, password string) error {
	if err := ValidatePassword(password); err != nil {
		return err
	}
	if orgID != nil && *orgID > 0 && PasswordPolicy != nil {
		return PasswordPolicy(ctx, *orgID, password)
	}
	return nil
}
