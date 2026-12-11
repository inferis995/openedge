package sso

import (
	"errors"
	"fmt"
	"strings"
)

// Identity is who the identity provider says signed in.
type Identity struct {
	Issuer   string
	Subject  string
	Email    string
	Name     string
	Username string
	// EmailVerified is nil when the provider did not say.
	EmailVerified *bool
	Groups        []string
}

// Refusals of a sign-in the provider vouched for. Each one is audited and
// shown to the user as a code (the login page translates it).
var (
	ErrNoEmail         = errors.New("email_missing")
	ErrEmailUnverified = errors.New("email_unverified")
	ErrDomain          = errors.New("domain_not_allowed")
	ErrNoGroup         = errors.New("no_matching_group")
	ErrNotProvisioned  = errors.New("not_provisioned")
)

// Claim looks up a claim by name, then by a dotted path ("realm_access.roles").
// The exact name comes first: namespaced claims such as
// "https://example.com/roles" (Auth0) contain dots of their own.
func Claim(claims map[string]any, path string) (any, bool) {
	if path == "" {
		return nil, false
	}
	if v, ok := claims[path]; ok {
		return v, true
	}
	var cur any = claims
	for _, part := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[part]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func claimString(claims map[string]any, path string) string {
	v, ok := Claim(claims, path)
	if !ok {
		return ""
	}
	switch s := v.(type) {
	case string:
		return strings.TrimSpace(s)
	case fmt.Stringer:
		return strings.TrimSpace(s.String())
	}
	return ""
}

// claimStrings reads a list of strings: a JSON array, or a single string.
func claimStrings(claims map[string]any, path string) []string {
	v, ok := Claim(claims, path)
	if !ok {
		return nil
	}
	var out []string
	switch t := v.(type) {
	case []any:
		for _, x := range t {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	case []string:
		for _, s := range t {
			if strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
	case string:
		if strings.TrimSpace(t) != "" {
			out = append(out, strings.TrimSpace(t))
		}
	}
	return out
}

// ExtractIdentity reads the identity out of the verified claims with the
// organization's claim mapping. Issuer and subject come from the verified
// token itself, not from here.
func ExtractIdentity(claims map[string]any, cfg *Config) *Identity {
	id := &Identity{
		Email:    strings.ToLower(claimString(claims, cfg.EmailClaim)),
		Name:     claimString(claims, cfg.NameClaim),
		Username: claimString(claims, cfg.UsernameClaim),
	}
	if id.Name == "" {
		id.Name = strings.TrimSpace(claimString(claims, "given_name") + " " + claimString(claims, "family_name"))
	}
	switch v := claims["email_verified"].(type) {
	case bool:
		id.EmailVerified = &v
	case string: // some providers send "true"/"false"
		b := strings.EqualFold(v, "true")
		id.EmailVerified = &b
	}
	if cfg.GroupsClaim != "" {
		id.Groups = claimStrings(claims, cfg.GroupsClaim)
	}
	return id
}

// EmailDomain is the part after the last @, lower case.
func EmailDomain(email string) string {
	if i := strings.LastIndex(email, "@"); i >= 0 {
		return strings.ToLower(email[i+1:])
	}
	return ""
}

// Decision is what the policy makes of a vouched-for identity.
type Decision struct {
	// Role for a new user, and for an existing one when SyncRole is set.
	Role string
	// SyncRole: a group mapping is configured, so the role follows the
	// provider's groups at every sign-in.
	SyncRole bool
	// MatchedGroups are the user's groups that a mapping names.
	MatchedGroups []string
}

// Evaluate applies the organization's policy to an identity: a verified
// e-mail address in an allowed domain, and the role its groups give.
func Evaluate(cfg *Config, id *Identity) (*Decision, error) {
	if id.Email == "" || !strings.Contains(id.Email, "@") {
		return nil, ErrNoEmail
	}
	// The e-mail address is the key that links a provider's account to an
	// existing OpenEdge user: one the provider has not verified could be
	// anyone's. A provider that says false is always refused.
	if id.EmailVerified != nil && !*id.EmailVerified {
		return nil, ErrEmailUnverified
	}
	if id.EmailVerified == nil && cfg.RequireVerifiedEmail {
		return nil, ErrEmailUnverified
	}
	if len(cfg.AllowedDomains) > 0 && !contains(cfg.AllowedDomains, EmailDomain(id.Email)) {
		return nil, ErrDomain
	}

	d := &Decision{Role: cfg.DefaultRole}
	if len(cfg.RoleMappings) == 0 {
		if d.Role == "" {
			return nil, ErrNoGroup
		}
		return d, nil
	}
	d.SyncRole = true
	best := ""
	for _, m := range cfg.RoleMappings {
		if !containsFold(id.Groups, m.Group) {
			continue
		}
		d.MatchedGroups = append(d.MatchedGroups, m.Group)
		if roleRank[m.Role] > roleRank[best] {
			best = m.Role
		}
	}
	if best != "" {
		d.Role = best
	}
	if d.Role == "" {
		return nil, ErrNoGroup
	}
	return d, nil
}

// containsFold matches group names case-insensitively; Keycloak's group
// claim carries a leading slash ("/oe-admins") unless the mapper's "full
// group path" is off, so either spelling matches.
func containsFold(list []string, v string) bool {
	v = strings.TrimPrefix(v, "/")
	for _, x := range list {
		if strings.EqualFold(strings.TrimPrefix(x, "/"), v) {
			return true
		}
	}
	return false
}

// Username derives a login name from the identity: the provider's username
// claim, else the local part of the e-mail address, reduced to
// [a-z0-9_-] (anything else becomes "_"). An address-shaped username keeps
// only its local part.
func Username(id *Identity) string {
	base := id.Username
	if base == "" {
		base = id.Email
	}
	if i := strings.Index(base, "@"); i >= 0 {
		base = base[:i]
	}
	base = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, strings.ToLower(base))
	if strings.Trim(base, "_") == "" {
		base = "sso_user"
	}
	if len(base) > 48 {
		base = base[:48]
	}
	return base
}
