// Package sso is enterprise single sign-on over standard OpenID Connect:
// one identity provider per organization (Keycloak, Microsoft Entra ID,
// Google Workspace, Okta, Authentik, Auth0 or any compliant provider),
// configured, not coded.
//
// The flow is the Authorization Code flow with PKCE, state and nonce; the
// ID token is verified (signature against the provider's JWKS, cached and
// refreshed on key rotation; issuer, audience, expiry, nonce) with
// github.com/coreos/go-oidc. Every outbound request (discovery, JWKS, token,
// userinfo) goes through the server's outbound policy (internal/netguard).
//
// After the provider has vouched for the user, the user is found (by the
// provider's subject, then by e-mail within the organization) or created,
// their role is re-synchronized from the provider's groups when a mapping is
// configured, and the session token is the same one a password login issues
// (auth.Service.CompleteSSOLogin). docs/modules/SSO.md.
package sso

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// RoleMapping gives the members of an identity provider's group a role.
type RoleMapping struct {
	Group string `json:"group"`
	Role  string `json:"role"`
}

// Config is an organization's identity provider.
type Config struct {
	OrgID   int  `json:"org_id"`
	Enabled bool `json:"enabled"`
	// Slug lets a user start the sign-in by naming the organization
	// (/api/auth/sso/oidc/login?org=<slug>) when the e-mail domain does not
	// identify it. Optional, unique across organizations.
	Slug      string `json:"slug"`
	IssuerURL string `json:"issuer_url"`
	ClientID  string `json:"client_id"`
	// ClientSecret is the decrypted secret: never serialized.
	ClientSecret string   `json:"-"`
	Scopes       []string `json:"scopes"`
	// AllowedDomains restricts the e-mail domains that may sign in; empty
	// allows any address the provider vouches for. They also route a
	// sign-in started with an e-mail address to this organization.
	AllowedDomains []string `json:"allowed_domains"`
	EmailClaim     string   `json:"email_claim"`
	NameClaim      string   `json:"name_claim"`
	UsernameClaim  string   `json:"username_claim"`
	// GroupsClaim is the path of the groups in the claims: "groups", or
	// "realm_access.roles" for Keycloak's realm roles. Empty: no groups.
	GroupsClaim  string        `json:"groups_claim"`
	RoleMappings []RoleMapping `json:"role_mappings"`
	// DefaultRole is the role of a user in none of the mapped groups; empty
	// refuses them (only members of a mapped group may sign in).
	DefaultRole          string `json:"default_role"`
	AutoProvision        bool   `json:"auto_provision"`
	SSORequired          bool   `json:"sso_required"`
	RequireVerifiedEmail bool   `json:"require_verified_email"`
	// CallbackName is the last-but-one segment of the redirect URI:
	// "oidc", or "google"/"azure" for a configuration carried over from the
	// provider-specific sign-in, so the URI registered at the provider holds.
	CallbackName    string `json:"callback_name"`
	HasClientSecret bool   `json:"has_client_secret"`
	UpdatedAt       string `json:"updated_at,omitempty"`
	UpdatedBy       string `json:"updated_by,omitempty"`
}

// Defaults are the values of a new configuration.
func Defaults(orgID int) Config {
	return Config{
		OrgID:                orgID,
		Enabled:              true,
		Scopes:               []string{"openid", "email", "profile"},
		AllowedDomains:       []string{},
		EmailClaim:           "email",
		NameClaim:            "name",
		UsernameClaim:        "preferred_username",
		RoleMappings:         []RoleMapping{},
		DefaultRole:          string(models.RoleUser),
		AutoProvision:        true,
		RequireVerifiedEmail: true,
		CallbackName:         "oidc",
	}
}

// Roles a mapping may grant, from the most to the least privileged. An
// organization's identity provider can make organization administrators,
// never a global administrator: the user is always in the organization.
var roleRank = map[string]int{
	string(models.RoleAdmin):    3,
	string(models.RoleAssessor): 2,
	string(models.RoleUser):     1,
}

// ValidRole says whether a mapping may grant role.
func ValidRole(role string) bool { return roleRank[role] > 0 }

// SharedIssuers are issuers whose accounts are not the organization's own:
// anyone in the world has one. A configuration on them must restrict the
// e-mail domains, or any account of the provider could join.
var SharedIssuers = map[string]bool{
	"https://accounts.google.com":                          true,
	"https://login.microsoftonline.com/common/v2.0":        true,
	"https://login.microsoftonline.com/organizations/v2.0": true,
	"https://login.microsoftonline.com/consumers/v2.0":     true,
}

var (
	slugRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)
	domainRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	claimRE  = regexp.MustCompile(`^[A-Za-z0-9_:/.\-]{1,200}$`)
	callRE   = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
)

// ErrInvalid is wrapped by every validation error.
var ErrInvalid = errors.New("invalid SSO configuration")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Normalize trims and lower-cases what must be, fills the defaults of empty
// fields and checks the result. allowHTTP permits an http:// issuer (a local
// test provider); production issuers are https.
func (c *Config) Normalize(allowHTTP bool) error {
	c.Slug = strings.ToLower(strings.TrimSpace(c.Slug))
	// Kept as typed, trailing slash included: the ID token's iss must equal
	// it exactly, and providers differ (Auth0 and Authentik end in "/",
	// Keycloak and Entra do not). The discovery check says which is right.
	c.IssuerURL = strings.TrimSpace(c.IssuerURL)
	c.ClientID = strings.TrimSpace(c.ClientID)
	c.EmailClaim = orDefault(c.EmailClaim, "email")
	c.NameClaim = orDefault(c.NameClaim, "name")
	c.UsernameClaim = orDefault(c.UsernameClaim, "preferred_username")
	c.GroupsClaim = strings.TrimSpace(c.GroupsClaim)
	c.DefaultRole = strings.TrimSpace(c.DefaultRole)
	c.CallbackName = orDefault(c.CallbackName, "oidc")

	c.Scopes = normScopes(c.Scopes)
	var err error
	if c.AllowedDomains, err = normDomains(c.AllowedDomains); err != nil {
		return err
	}
	if c.RoleMappings, err = normMappings(c.RoleMappings); err != nil {
		return err
	}
	if err = checkIssuer(c.IssuerURL, allowHTTP); err != nil {
		return err
	}
	return c.check()
}

// check validates a normalized configuration.
func (c *Config) check() error {
	if c.ClientID == "" || len(c.ClientID) > 512 {
		return invalid("client id is required")
	}
	if c.Slug != "" && !slugRE.MatchString(c.Slug) {
		return invalid("organization code must be 2-63 lower-case letters, digits or dashes")
	}
	for _, cl := range []string{c.EmailClaim, c.NameClaim, c.UsernameClaim} {
		if !claimRE.MatchString(cl) {
			return invalid("claim name %q is not valid", cl)
		}
	}
	if c.GroupsClaim != "" && !claimRE.MatchString(c.GroupsClaim) {
		return invalid("groups claim %q is not valid", c.GroupsClaim)
	}
	if len(c.RoleMappings) > 0 && c.GroupsClaim == "" {
		return invalid("a group to role mapping needs the groups claim")
	}
	if c.DefaultRole != "" && !ValidRole(c.DefaultRole) {
		return invalid("default role %q is not a role (admin, assessor, user, or empty to refuse)", c.DefaultRole)
	}
	if c.DefaultRole == "" && len(c.RoleMappings) == 0 {
		return invalid("with no default role, at least one group must map to a role")
	}
	if !callRE.MatchString(c.CallbackName) {
		return invalid("callback name %q is not valid", c.CallbackName)
	}
	if SharedIssuers[c.IssuerURL] && len(c.AllowedDomains) == 0 {
		return invalid("issuer %s is shared by every account of the provider: set the allowed e-mail domains", c.IssuerURL)
	}
	return nil
}

// normScopes puts openid first and drops duplicates.
func normScopes(in []string) []string {
	scopes := []string{"openid"}
	for _, s := range in {
		for _, f := range strings.Fields(s) {
			if f != "openid" && !contains(scopes, f) {
				scopes = append(scopes, f)
			}
		}
	}
	return scopes
}

// normDomains lower-cases the allowed e-mail domains and drops duplicates.
func normDomains(in []string) ([]string, error) {
	domains := []string{}
	for _, d := range in {
		d = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), "@")
		if d == "" || contains(domains, d) {
			continue
		}
		if !domainRE.MatchString(d) {
			return nil, invalid("allowed domain %q is not a domain name", d)
		}
		domains = append(domains, d)
	}
	return domains, nil
}

// normMappings trims the group to role mappings and checks the roles.
func normMappings(in []RoleMapping) ([]RoleMapping, error) {
	maps := []RoleMapping{}
	for _, m := range in {
		m.Group = strings.TrimSpace(m.Group)
		m.Role = strings.TrimSpace(m.Role)
		if m.Group == "" {
			continue
		}
		if !ValidRole(m.Role) {
			return nil, invalid("group %q maps to unknown role %q (admin, assessor, user)", m.Group, m.Role)
		}
		maps = append(maps, m)
	}
	return maps, nil
}

// checkIssuer accepts an absolute https URL (http when allowHTTP).
func checkIssuer(issuer string, allowHTTP bool) error {
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return invalid("issuer URL must be an absolute https URL")
	}
	if u.Scheme != "https" && (!allowHTTP || u.Scheme != "http") {
		return invalid("issuer URL must use https")
	}
	return nil
}

// RedirectURL is the redirect URI to register at the provider.
func (c *Config) RedirectURL(publicBase string) string {
	return strings.TrimRight(publicBase, "/") + "/api/auth/sso/" + c.CallbackName + "/callback"
}

func orDefault(v, def string) string {
	if v = strings.TrimSpace(v); v == "" {
		return def
	}
	return v
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
