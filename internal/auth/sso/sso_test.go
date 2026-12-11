package sso_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/ralph/industrial-edge-middleware/internal/auth/sso"
	"github.com/ralph/industrial-edge-middleware/internal/auth/sso/ssotest"
)

const redirect = "https://openedge.example/api/auth/sso/oidc/callback"

func setup(t *testing.T) (*ssotest.Provider, *sso.Client, *sso.Config) {
	t.Helper()
	p := ssotest.New(t)
	cfg := sso.Defaults(7)
	cfg.IssuerURL = p.Issuer
	cfg.ClientID = p.ClientID
	cfg.ClientSecret = p.ClientSecret
	cfg.GroupsClaim = "realm_access.roles"
	cfg.RoleMappings = []sso.RoleMapping{{Group: "oe-admins", Role: "admin"}, {Group: "oe-auditors", Role: "assessor"}}
	if err := cfg.Normalize(false); err != nil {
		t.Fatal(err)
	}
	p.Claims = map[string]any{
		"email": "Mario.Rossi@Acme.it", "email_verified": true, "name": "Mario Rossi",
		"preferred_username": "mrossi", "realm_access": map[string]any{"roles": []any{"offline_access", "oe-admins"}},
	}
	return p, &sso.Client{HTTP: p.HTTPClient()}, &cfg
}

// login runs a whole sign-in against the fake provider.
func login(t *testing.T, p *ssotest.Provider, c *sso.Client, cfg *sso.Config) (*sso.Identity, error) {
	t.Helper()
	ctx := context.Background()
	verifier := "verifier-0123456789-0123456789-0123456789-0123"
	u, err := c.AuthCodeURL(ctx, cfg, redirect, "7:state", "nonce-1", verifier, "")
	if err != nil {
		t.Fatal(err)
	}
	code, state := p.Authorize(t, u)
	if state != "7:state" {
		t.Fatalf("state %q", state)
	}
	return c.Exchange(ctx, cfg, redirect, code, verifier, "nonce-1")
}

func TestLoginVerifiesTheIDTokenAndReadsTheIdentity(t *testing.T) {
	p, c, cfg := setup(t)
	id, err := login(t, p, c, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if id.Issuer != p.Issuer || id.Subject != "user-1" || id.Email != "mario.rossi@acme.it" ||
		id.Name != "Mario Rossi" || id.Username != "mrossi" || id.EmailVerified == nil || !*id.EmailVerified {
		t.Fatalf("identity %+v", id)
	}
	if strings.Join(id.Groups, ",") != "offline_access,oe-admins" {
		t.Fatalf("groups %v", id.Groups)
	}
	d, err := sso.Evaluate(cfg, id)
	if err != nil || d.Role != "admin" || !d.SyncRole {
		t.Fatalf("decision %+v, %v", d, err)
	}
}

func TestTokensThatMustNotVerify(t *testing.T) {
	rogue, _ := rsa.GenerateKey(rand.Reader, 2048)
	cases := map[string]func(p *ssotest.Provider){
		"another nonce":    func(p *ssotest.Provider) { p.Mutate = func(c map[string]any) { c["nonce"] = "replayed" } },
		"no nonce":         func(p *ssotest.Provider) { p.Mutate = func(c map[string]any) { delete(c, "nonce") } },
		"another audience": func(p *ssotest.Provider) { p.Mutate = func(c map[string]any) { c["aud"] = "another-client" } },
		"another issuer":   func(p *ssotest.Provider) { p.Mutate = func(c map[string]any) { c["iss"] = "https://evil.example" } },
		"expired": func(p *ssotest.Provider) {
			p.Mutate = func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() }
		},
		"unknown key": func(p *ssotest.Provider) { p.SignWith = rogue },
		"azp of another app": func(p *ssotest.Provider) {
			p.Mutate = func(c map[string]any) { c["aud"] = []any{"openedge", "other"}; c["azp"] = "other" }
		},
	}
	for name, tamper := range cases {
		t.Run(name, func(t *testing.T) {
			p, c, cfg := setup(t)
			tamper(p)
			if id, err := login(t, p, c, cfg); err == nil {
				t.Fatalf("accepted: %+v", id)
			}
		})
	}
	t.Run("expired is a TokenExpiredError", func(t *testing.T) {
		p, c, cfg := setup(t)
		p.Mutate = func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() }
		_, err := login(t, p, c, cfg)
		var te *oidc.TokenExpiredError
		if !errors.As(err, &te) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("another nonce is ErrNonce", func(t *testing.T) {
		p, c, cfg := setup(t)
		p.Mutate = func(c map[string]any) { c["nonce"] = "replayed" }
		if _, err := login(t, p, c, cfg); !errors.Is(err, sso.ErrNonce) {
			t.Fatalf("err %v", err)
		}
	})
}

func TestKeyRotationAndDiscoveryCache(t *testing.T) {
	p, c, cfg := setup(t)
	if _, err := login(t, p, c, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := login(t, p, c, cfg); err != nil {
		t.Fatal(err)
	}
	if p.JWKSFetches != 1 {
		t.Fatalf("keys fetched %d times, want once (cached)", p.JWKSFetches)
	}
	// The provider rolls its key: a token under the new kid makes the
	// client fetch the keys again, with no restart.
	p.RotateKey()
	if _, err := login(t, p, c, cfg); err != nil {
		t.Fatalf("after rotation: %v", err)
	}
	if p.JWKSFetches != 2 {
		t.Fatalf("keys fetched %d times, want 2", p.JWKSFetches)
	}
}

func TestClaimsMissingFromTheIDTokenComeFromUserinfo(t *testing.T) {
	p, c, cfg := setup(t)
	cfg.GroupsClaim = "groups"
	cfg.RoleMappings = []sso.RoleMapping{{Group: "Operators", Role: "user"}}
	delete(p.Claims, "email")
	p.UserInfo = map[string]any{"email": "op@acme.it", "groups": []any{"operators"}}
	id, err := login(t, p, c, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if id.Email != "op@acme.it" || len(id.Groups) != 1 {
		t.Fatalf("identity %+v", id)
	}
}

func TestDiscoverAndLogoutURL(t *testing.T) {
	p, c, cfg := setup(t)
	d, err := c.Discover(context.Background(), p.Issuer)
	if err != nil || !d.CodeChallengeS256 || d.JWKSURL != p.Issuer+"/jwks" {
		t.Fatalf("%+v %v", d, err)
	}
	u, err := c.LogoutURL(context.Background(), cfg, "https://openedge.example/login")
	if err != nil || !strings.HasPrefix(u, p.Issuer+"/logout?") || !strings.Contains(u, "client_id=openedge") ||
		!strings.Contains(u, "post_logout_redirect_uri=https%3A%2F%2Fopenedge.example%2Flogin") {
		t.Fatalf("%q %v", u, err)
	}
	if _, err := c.Discover(context.Background(), "https://127.0.0.1:1"); err == nil {
		t.Fatal("discovery of nothing succeeded")
	}
}

func TestIssuerMustMatchDiscovery(t *testing.T) {
	p, c, cfg := setup(t)
	cfg.IssuerURL = p.Issuer + "/" // trailing slash: not the issuer the document names
	if _, err := c.AuthCodeURL(context.Background(), cfg, redirect, "s", "n", "v", ""); err == nil {
		t.Fatal("an issuer that differs from the document's was accepted")
	}
}

func TestGroupToRoleMapping(t *testing.T) {
	cfg := sso.Defaults(1)
	cfg.GroupsClaim = "groups"
	cfg.RoleMappings = []sso.RoleMapping{
		{Group: "oe-users", Role: "user"}, {Group: "oe-admins", Role: "admin"}, {Group: "oe-auditors", Role: "assessor"},
	}
	verified := true
	id := func(groups ...string) *sso.Identity {
		return &sso.Identity{Email: "a@acme.it", EmailVerified: &verified, Groups: groups}
	}
	for _, tc := range []struct {
		groups []string
		def    string
		want   string
		err    error
	}{
		{[]string{"oe-users", "oe-auditors"}, "user", "assessor", nil},
		{[]string{"/oe-admins", "oe-users"}, "user", "admin", nil}, // Keycloak's full group path
		{[]string{"OE-USERS"}, "user", "user", nil},
		{[]string{"marketing"}, "user", "user", nil},
		{[]string{"marketing"}, "", "", sso.ErrNoGroup},
		{nil, "", "", sso.ErrNoGroup},
	} {
		cfg.DefaultRole = tc.def
		d, err := sso.Evaluate(&cfg, id(tc.groups...))
		if !errors.Is(err, tc.err) || (err == nil && (d.Role != tc.want || !d.SyncRole)) {
			t.Errorf("groups %v default %q: %+v %v, want %q %v", tc.groups, tc.def, d, err, tc.want, tc.err)
		}
	}
	// Without mappings the role is the default and is not re-synchronized.
	cfg.RoleMappings, cfg.DefaultRole = nil, "user"
	if d, err := sso.Evaluate(&cfg, id("oe-admins")); err != nil || d.Role != "user" || d.SyncRole {
		t.Errorf("no mapping: %+v %v", d, err)
	}
}

func TestDomainRestrictionAndVerifiedEmail(t *testing.T) {
	cfg := sso.Defaults(1)
	cfg.AllowedDomains = []string{"acme.it", "acme.com"}
	yes, no := true, false
	for _, tc := range []struct {
		email    string
		verified *bool
		requireV bool
		want     error
	}{
		{"a@acme.it", &yes, true, nil},
		{"a@sub.acme.it", &yes, true, sso.ErrDomain},
		{"a@evil.com", &yes, true, sso.ErrDomain},
		{"a@acme.it.evil.com", &yes, true, sso.ErrDomain},
		{"a@acme.com", &no, false, sso.ErrEmailUnverified}, // false is always refused
		{"a@acme.com", nil, true, sso.ErrEmailUnverified},
		{"a@acme.com", nil, false, nil}, // Entra: no claim, trusted by configuration
		{"", &yes, true, sso.ErrNoEmail},
	} {
		cfg.RequireVerifiedEmail = tc.requireV
		_, err := sso.Evaluate(&cfg, &sso.Identity{Email: tc.email, EmailVerified: tc.verified})
		if !errors.Is(err, tc.want) {
			t.Errorf("%s verified=%v require=%v: %v, want %v", tc.email, tc.verified, tc.requireV, err, tc.want)
		}
	}
}

func TestNormalize(t *testing.T) {
	base := func() sso.Config {
		c := sso.Defaults(1)
		c.IssuerURL = "https://idp.acme.it/realms/plant/"
		c.ClientID = "openedge"
		return c
	}
	c := base()
	c.AllowedDomains = []string{" @ACME.it ", "acme.it"}
	c.Scopes = []string{"email profile groups"}
	c.Slug = " ACME "
	if err := c.Normalize(false); err != nil {
		t.Fatal(err)
	}
	if c.IssuerURL != "https://idp.acme.it/realms/plant/" || strings.Join(c.AllowedDomains, ",") != "acme.it" ||
		strings.Join(c.Scopes, " ") != "openid email profile groups" || c.Slug != "acme" {
		t.Fatalf("%+v", c)
	}
	bad := map[string]func(c *sso.Config){
		"http issuer": func(c *sso.Config) { c.IssuerURL = "http://idp.acme.it" },
		"no client":   func(c *sso.Config) { c.ClientID = "" },
		"unknown role": func(c *sso.Config) {
			c.GroupsClaim = "groups"
			c.RoleMappings = []sso.RoleMapping{{Group: "g", Role: "root"}}
		},
		"mapping no claim":      func(c *sso.Config) { c.RoleMappings = []sso.RoleMapping{{Group: "g", Role: "admin"}} },
		"deny without groups":   func(c *sso.Config) { c.DefaultRole = "" },
		"google without domain": func(c *sso.Config) { c.IssuerURL = "https://accounts.google.com" },
		"bad domain":            func(c *sso.Config) { c.AllowedDomains = []string{"not a domain"} },
		"bad slug":              func(c *sso.Config) { c.Slug = "a/b" },
	}
	for name, mutate := range bad {
		cfg := base()
		mutate(&cfg)
		if err := cfg.Normalize(false); !errors.Is(err, sso.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	c = base()
	c.IssuerURL = "http://keycloak:8080/realms/openedge"
	if err := c.Normalize(true); err != nil {
		t.Errorf("http issuer allowed for a local provider: %v", err)
	}
}

func TestClaimPaths(t *testing.T) {
	claims := map[string]any{
		"realm_access":               map[string]any{"roles": []any{"a", "b"}},
		"https://acme.example/roles": []any{"x"},
		"groups":                     "single",
	}
	for path, want := range map[string]int{"realm_access.roles": 2, "https://acme.example/roles": 1, "groups": 1, "nope.x": 0} {
		cfg := sso.Defaults(1)
		cfg.GroupsClaim = path
		if got := len(sso.ExtractIdentity(claims, &cfg).Groups); got != want {
			t.Errorf("%s: %d groups, want %d", path, got, want)
		}
	}
}

func TestUsername(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"", "alice@example.com"}:            "alice",
		{"", "Alice.Smith@example.com"}:      "alice_smith",
		{"", "user+tag!foo#bar@example.com"}: "user_tag_foo_bar",
		{"my-user_name", "x@y.z"}:            "my-user_name",
		{"Mario@ACME.it", "x@y.z"}:           "mario",
		{"", "ç@example.com"}:                "sso_user",
	} {
		if got := sso.Username(&sso.Identity{Username: in[0], Email: in[1]}); got != want {
			t.Errorf("%v: %q, want %q", in, got, want)
		}
	}
}
