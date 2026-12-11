package sso

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/ralph/industrial-edge-middleware/internal/netguard"
)

// DiscoveryTTL is how long a provider's discovery document is kept. The
// keys (JWKS) are cached apart by go-oidc and fetched again whenever a token
// is signed with a key not seen yet, so a key rotation needs no wait.
const DiscoveryTTL = time.Hour

// ErrNonce: the ID token was not issued for this sign-in (a replayed or
// injected token).
var ErrNonce = errors.New("oidc: nonce mismatch")

// Client talks to the organizations' identity providers.
type Client struct {
	// HTTP makes every request (discovery, JWKS, token, userinfo). nil: a
	// client under the server's outbound policy (netguard).
	HTTP *http.Client
	// Now is the clock of the ID token's checks (time.Now when nil).
	Now func() time.Time

	mu        sync.Mutex
	providers map[string]cachedProvider
}

type cachedProvider struct {
	p       *oidc.Provider
	fetched time.Time
}

// NewClient is a client under the server's outbound policy.
func NewClient() *Client { return &Client{} }

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return guardedHTTP
}

// guardedHTTP checks every connection against the outbound policy as it is
// at the moment of the dial (netguard.CurrentPolicy).
var guardedHTTP = netguard.NewClient(15 * time.Second)

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// ctx carries the HTTP client the oauth2 and oidc packages use.
func (c *Client) ctx(ctx context.Context) context.Context {
	return oidc.ClientContext(ctx, c.httpClient())
}

// Provider is the issuer's discovery, cached for DiscoveryTTL. The issuer
// in the document must be the configured one (go-oidc checks it).
func (c *Client) Provider(ctx context.Context, issuer string) (*oidc.Provider, error) {
	c.mu.Lock()
	cp, ok := c.providers[issuer]
	c.mu.Unlock()
	if ok && c.now().Sub(cp.fetched) < DiscoveryTTL {
		return cp.p, nil
	}
	// The provider keeps the client of this context for its key set; the
	// request's own cancellation must not follow it into the cache.
	dctx, cancel := context.WithTimeout(c.ctx(context.WithoutCancel(ctx)), 15*time.Second)
	defer cancel()
	p, err := oidc.NewProvider(dctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("oidc discovery of %s: %w", issuer, err)
	}
	c.mu.Lock()
	if c.providers == nil {
		c.providers = map[string]cachedProvider{}
	}
	c.providers[issuer] = cachedProvider{p: p, fetched: c.now()}
	c.mu.Unlock()
	return p, nil
}

// Forget drops an issuer's cached discovery (a configuration was changed).
func (c *Client) Forget(issuer string) {
	c.mu.Lock()
	delete(c.providers, issuer)
	c.mu.Unlock()
}

func (c *Client) oauth2Config(p *oidc.Provider, cfg *Config, redirectURL string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		RedirectURL:  redirectURL,
		Scopes:       cfg.Scopes,
		Endpoint:     p.Endpoint(),
	}
}

// AuthCodeURL is where the browser goes to sign in: the provider's
// authorization endpoint with state, nonce and the PKCE S256 challenge of
// verifier. loginHint, when set, pre-fills the provider's form.
func (c *Client) AuthCodeURL(ctx context.Context, cfg *Config, redirectURL, state, nonce, verifier, loginHint string) (string, error) {
	p, err := c.Provider(ctx, cfg.IssuerURL)
	if err != nil {
		return "", err
	}
	opts := []oauth2.AuthCodeOption{oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)}
	if loginHint != "" {
		opts = append(opts, oauth2.SetAuthURLParam("login_hint", loginHint))
	}
	return c.oauth2Config(p, cfg, redirectURL).AuthCodeURL(state, opts...), nil
}

// Exchange redeems the authorization code (with the PKCE verifier),
// verifies the ID token — signature against the provider's keys, issuer,
// audience (and the authorized party when there are several), expiry, and
// the nonce of this sign-in — and reads the identity out of it with the
// organization's claim mapping. Claims the ID token lacks (e-mail, name,
// groups) are completed from the userinfo endpoint, for the same subject.
func (c *Client) Exchange(ctx context.Context, cfg *Config, redirectURL, code, verifier, nonce string) (*Identity, error) {
	p, err := c.Provider(ctx, cfg.IssuerURL)
	if err != nil {
		return nil, err
	}
	hctx := c.ctx(ctx)
	tok, err := c.oauth2Config(p, cfg, redirectURL).Exchange(hctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("oidc token exchange: %w", err)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return nil, errors.New("oidc: the token response has no id_token (is the openid scope granted?)")
	}
	idt, err := p.Verifier(&oidc.Config{ClientID: cfg.ClientID, Now: c.now}).Verify(hctx, raw)
	if err != nil {
		return nil, err
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(nonce)) != 1 {
		return nil, ErrNonce
	}
	claims := map[string]any{}
	if err := idt.Claims(&claims); err != nil {
		return nil, fmt.Errorf("oidc claims: %w", err)
	}
	if len(idt.Audience) > 1 {
		if azp, _ := claims["azp"].(string); azp != cfg.ClientID {
			return nil, fmt.Errorf("oidc: authorized party %q is not this client", azp)
		}
	}
	if c.needsUserInfo(claims, cfg) && p.UserInfoEndpoint() != "" {
		if ui, uerr := p.UserInfo(hctx, oauth2.StaticTokenSource(tok)); uerr == nil && ui.Subject == idt.Subject {
			extra := map[string]any{}
			if ui.Claims(&extra) == nil {
				for k, v := range extra {
					if _, ok := claims[k]; !ok {
						claims[k] = v
					}
				}
			}
		}
	}
	id := ExtractIdentity(claims, cfg)
	id.Issuer = idt.Issuer
	id.Subject = idt.Subject
	return id, nil
}

func (c *Client) needsUserInfo(claims map[string]any, cfg *Config) bool {
	for _, path := range []string{cfg.EmailClaim, cfg.NameClaim, cfg.GroupsClaim} {
		if path == "" {
			continue
		}
		if _, ok := Claim(claims, path); !ok {
			return true
		}
	}
	return false
}

// Discovery is what the configuration test reports.
type Discovery struct {
	Issuer            string   `json:"issuer"`
	AuthorizationURL  string   `json:"authorization_endpoint"`
	TokenURL          string   `json:"token_endpoint"`
	UserInfoURL       string   `json:"userinfo_endpoint,omitempty"`
	JWKSURL           string   `json:"jwks_uri"`
	EndSessionURL     string   `json:"end_session_endpoint,omitempty"`
	ScopesSupported   []string `json:"scopes_supported,omitempty"`
	ClaimsSupported   []string `json:"claims_supported,omitempty"`
	CodeChallengeS256 bool     `json:"pkce_s256"`
	SigningAlgorithms []string `json:"id_token_signing_alg_values_supported,omitempty"`
}

// Discover fetches the issuer's discovery afresh (the cached one is
// replaced) and summarises it.
func (c *Client) Discover(ctx context.Context, issuer string) (*Discovery, error) {
	c.Forget(issuer)
	p, err := c.Provider(ctx, issuer)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Issuer     string   `json:"issuer"`
		Auth       string   `json:"authorization_endpoint"`
		Token      string   `json:"token_endpoint"`
		UserInfo   string   `json:"userinfo_endpoint"`
		JWKS       string   `json:"jwks_uri"`
		EndSession string   `json:"end_session_endpoint"`
		Scopes     []string `json:"scopes_supported"`
		Claims     []string `json:"claims_supported"`
		PKCE       []string `json:"code_challenge_methods_supported"`
		Algs       []string `json:"id_token_signing_alg_values_supported"`
	}
	if err := p.Claims(&raw); err != nil {
		return nil, err
	}
	d := &Discovery{
		Issuer: raw.Issuer, AuthorizationURL: raw.Auth, TokenURL: raw.Token, UserInfoURL: raw.UserInfo,
		JWKSURL: raw.JWKS, EndSessionURL: raw.EndSession, ScopesSupported: raw.Scopes,
		ClaimsSupported: raw.Claims, SigningAlgorithms: raw.Algs,
	}
	d.CodeChallengeS256 = contains(raw.PKCE, "S256")
	return d, nil
}

// LogoutURL is the provider's RP-initiated logout (end_session_endpoint)
// for this client, back to postLogout; "" when the provider has none.
func (c *Client) LogoutURL(ctx context.Context, cfg *Config, postLogout string) (string, error) {
	p, err := c.Provider(ctx, cfg.IssuerURL)
	if err != nil {
		return "", err
	}
	var raw struct {
		EndSession string `json:"end_session_endpoint"`
	}
	if err := p.Claims(&raw); err != nil || raw.EndSession == "" {
		return "", err
	}
	u, err := url.Parse(raw.EndSession)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("oidc: invalid end_session_endpoint")
	}
	q := u.Query()
	q.Set("client_id", cfg.ClientID)
	if postLogout != "" {
		q.Set("post_logout_redirect_uri", postLogout)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
