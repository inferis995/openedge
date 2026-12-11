package handlers

import (
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"

	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/auth/sso"
	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/netguard"
)

// SSOHandler is enterprise single sign-on over OpenID Connect: the
// browser's sign-in flow (public) and an organization's configuration of
// its identity provider (organization admin). docs/modules/SSO.md.
type SSOHandler struct {
	auth   *auth.Service
	store  *sso.Store
	client *sso.Client
	audit  *AuditHandler
	// PublicBase is the server's public origin (https://host), the base of
	// the redirect URI registered at the identity provider.
	PublicBase func(c *gin.Context) string
	// ValidateIssuer checks an issuer URL against the outbound policy when a
	// configuration is saved (netguard.ValidateURL when nil).
	ValidateIssuer func(raw string) error
}

// NewSSOHandler is the handler under the server's outbound policy.
func NewSSOHandler(db *sql.DB, authService *auth.Service) *SSOHandler {
	return &SSOHandler{
		auth:       authService,
		store:      &sso.Store{DB: db},
		client:     sso.NewClient(),
		audit:      NewAuditHandler(db),
		PublicBase: ssoPublicBase,
	}
}

// NewSSOHandlerWith is the handler with its own identity provider client
// (tests: a fake provider on a loopback address).
func NewSSOHandlerWith(db *sql.DB, authService *auth.Service, client *sso.Client, publicBase string) *SSOHandler {
	h := NewSSOHandler(db, authService)
	h.client = client
	h.PublicBase = func(*gin.Context) string { return publicBase }
	h.ValidateIssuer = func(string) error { return nil }
	return h
}

// ssoPublicBase is the origin the browser reaches OpenEdge at:
// OPENEDGE_PUBLIC_URL, else https://PUBLIC_HOST, else what the request (and
// the reverse proxy's headers) say. A forged Host only produces a redirect
// URI the identity provider has not registered, which it refuses.
func ssoPublicBase(c *gin.Context) string {
	if u := strings.TrimRight(os.Getenv("OPENEDGE_PUBLIC_URL"), "/"); u != "" {
		return u
	}
	if h := os.Getenv("PUBLIC_HOST"); h != "" {
		return "https://" + h
	}
	scheme := "http"
	if isTLSRequest(c) {
		scheme = "https"
	}
	host := c.Request.Host
	if fwd := c.GetHeader("X-Forwarded-Host"); fwd != "" {
		host = strings.TrimSpace(strings.Split(fwd, ",")[0])
	}
	return scheme + "://" + host
}

// allowHTTPIssuer permits an http:// issuer, for a local test provider
// (the keycloak compose profile). Never in production.
func allowHTTPIssuer() bool {
	return strings.EqualFold(os.Getenv("OPENEDGE_SSO_ALLOW_HTTP_ISSUER"), "true")
}

// The flow cookie binds a sign-in to the browser that started it: the
// state (CSRF), the nonce the ID token must carry, and the PKCE verifier.
// HttpOnly + SameSite=Lax: the provider sends the browser back with a
// top-level GET, which Lax allows; scripts and other sites cannot read or
// set it. Ten minutes, and burnt at the callback, so a flow completes once.
const (
	ssoFlowCookie   = "oe_sso_flow"
	ssoCookiePath   = "/api/auth/sso"
	ssoCookieMaxAge = 600
)

// isTLSRequest reports whether the browser reached us over HTTPS, directly
// or through the reverse proxy. A Secure cookie on a plain-HTTP on-prem
// install would be dropped by the browser and break the sign-in.
func isTLSRequest(c *gin.Context) bool {
	if c.Request.TLS != nil {
		return true
	}
	return strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")
}

func setSSOFlowCookie(c *gin.Context, value string, maxAge int) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(ssoFlowCookie, value, maxAge, ssoCookiePath, "", isTLSRequest(c), true)
}

// ssoFail sends the browser back to the login page with a code it
// translates. A navigation, not a JSON answer: the user is in the browser.
func ssoFail(c *gin.Context, code string) {
	c.Redirect(http.StatusFound, "/login#sso_error="+url.QueryEscape(code))
}

// resolveConfig finds the organization a sign-in is for: org_id, the
// organization's code (org), or the e-mail address's domain (email).
func (h *SSOHandler) resolveConfig(c *gin.Context) (*sso.Config, string, error) {
	ctx := c.Request.Context()
	if v := c.Query("org_id"); v != "" {
		id, err := strconv.Atoi(v)
		if err != nil || id <= 0 {
			return nil, "", sso.ErrNotFound
		}
		cfg, err := h.store.Enabled(ctx, id)
		return cfg, "", err
	}
	email := strings.TrimSpace(c.Query("email"))
	if v := strings.TrimSpace(c.Query("org")); v != "" || (email != "" && !strings.Contains(email, "@")) {
		// The organization's code, or failing that a bare domain.
		if v == "" {
			v = email
		}
		cfg, err := h.store.BySlug(ctx, v)
		if errors.Is(err, sso.ErrNotFound) && strings.Contains(v, ".") {
			cfg, err = h.store.ByEmailDomain(ctx, v)
		}
		return cfg, "", err
	}
	if email == "" {
		return nil, "", sso.ErrNotFound
	}
	cfg, err := h.store.ByEmailDomain(ctx, sso.EmailDomain(email))
	return cfg, email, err
}

// Login handles GET /api/auth/sso/:provider/login?email=|org=|org_id=
// (public): it sends the browser to the organization's identity provider.
// The :provider segment is not trusted for anything ("oidc"; "google" and
// "azure" are the links of the provider-specific sign-in, still valid).
func (h *SSOHandler) Login(c *gin.Context) {
	cfg, hint, err := h.resolveConfig(c)
	if err != nil {
		if errors.Is(err, sso.ErrAmbiguous) {
			ssoFail(c, "ambiguous_domain")
			return
		}
		if !errors.Is(err, sso.ErrNotFound) {
			slog.Error("sso login: configuration", "err", err)
		}
		ssoFail(c, "not_configured")
		return
	}
	nonceRaw, err := randomToken()
	if err != nil {
		ssoFail(c, "sso_failed")
		return
	}
	nonce, err := randomToken()
	if err != nil {
		ssoFail(c, "sso_failed")
		return
	}
	// The organization rides in the state, and the whole state must equal
	// the cookie's at the callback: an attacker cannot swap either.
	state := fmt.Sprintf("%d:%s", cfg.OrgID, nonceRaw)
	verifier := oauth2.GenerateVerifier()
	target, err := h.client.AuthCodeURL(c.Request.Context(), cfg, cfg.RedirectURL(h.PublicBase(c)), state, nonce, verifier, hint)
	if err != nil {
		slog.Warn("sso login: identity provider unreachable", "org_id", cfg.OrgID, "issuer", cfg.IssuerURL, "err", err)
		ssoFail(c, "provider_unreachable")
		return
	}
	setSSOFlowCookie(c, state+"|"+nonce+"|"+verifier, ssoCookieMaxAge)
	c.Redirect(http.StatusFound, target)
}

// Callback handles GET /api/auth/sso/:provider/callback (public): the
// identity provider sends the browser back here with the authorization
// code. It verifies the flow, redeems the code, verifies the ID token,
// applies the organization's policy, finds or creates the user, and hands
// the browser the same session token a password login does, in the URL
// fragment (never sent to a server, so not in any log).
func (h *SSOHandler) Callback(c *gin.Context) {
	ctx := c.Request.Context()
	ip, ua := c.ClientIP(), c.Request.UserAgent()
	flow, _ := c.Cookie(ssoFlowCookie)
	// Burnt whatever happens next: a flow can only ever be completed once.
	setSSOFlowCookie(c, "", -1)

	parts := strings.Split(flow, "|")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		ssoFail(c, "expired")
		return
	}
	cookieState, nonce, verifier := parts[0], parts[1], parts[2]
	state := c.Query("state")
	if state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(cookieState)) != 1 {
		// Login CSRF: a code from someone else's flow, lured to this browser.
		h.auth.AuditSSOFailure(nil, "", ip, ua, map[string]interface{}{"reason": "invalid_state"})
		ssoFail(c, "invalid_state")
		return
	}
	orgID, err := strconv.Atoi(strings.SplitN(cookieState, ":", 2)[0])
	if err != nil || orgID <= 0 {
		ssoFail(c, "invalid_state")
		return
	}
	if e := c.Query("error"); e != "" {
		// The provider refused (the user cancelled, or is not assigned to
		// the application). Its description is not shown: it is not ours.
		h.auth.AuditSSOFailure(nil, "", ip, ua, map[string]interface{}{
			"reason": "provider_error", "org_id": orgID, "error": truncateString(e, 100)})
		ssoFail(c, "provider_error")
		return
	}
	code := c.Query("code")
	if code == "" {
		ssoFail(c, "invalid_request")
		return
	}
	cfg, err := h.store.Enabled(ctx, orgID)
	if err != nil {
		ssoFail(c, "not_configured")
		return
	}
	if c.Param("provider") != cfg.CallbackName {
		// The redirect URI must be the one the code was issued for.
		ssoFail(c, "invalid_request")
		return
	}

	id, err := h.client.Exchange(ctx, cfg, cfg.RedirectURL(h.PublicBase(c)), code, verifier, nonce)
	if err != nil {
		slog.Warn("sso callback: token not accepted", "org_id", orgID, "err", err)
		h.auth.AuditSSOFailure(nil, "", ip, ua, map[string]interface{}{
			"reason": "invalid_token", "org_id": orgID, "issuer": cfg.IssuerURL, "error": truncateString(err.Error(), 200)})
		ssoFail(c, "invalid_token")
		return
	}
	details := map[string]interface{}{"org_id": orgID, "issuer": id.Issuer, "subject": id.Subject, "email": id.Email}

	decision, err := sso.Evaluate(cfg, id)
	if err != nil {
		details["reason"] = sso.ErrorCode(err)
		details["groups"] = id.Groups
		h.auth.AuditSSOFailure(nil, id.Email, ip, ua, details)
		ssoFail(c, sso.ErrorCode(err))
		return
	}
	res, err := h.store.ResolveUser(ctx, cfg, id, decision)
	if err != nil {
		details["reason"] = sso.ErrorCode(err)
		if sso.ErrorCode(err) == "sso_failed" {
			slog.Error("sso callback: user", "org_id", orgID, "err", err)
		}
		h.auth.AuditSSOFailure(nil, id.Email, ip, ua, details)
		ssoFail(c, sso.ErrorCode(err))
		return
	}
	if res.Created {
		details["provisioned"] = true
	}
	if res.RoleChanged {
		details["role_from"] = res.PrevRole
		details["role_to"] = res.Role
		details["groups"] = decision.MatchedGroups
	}
	resp, err := h.auth.CompleteSSOLogin(ctx, res.UserID, cfg.OrgID, ip, ua, details)
	if err != nil {
		// A locked account (the audit is written by the lockout check).
		ssoFail(c, "account_locked")
		return
	}
	c.Redirect(http.StatusFound, "/#sso_token="+resp.Token)
}

// LogoutURL handles GET /api/auth/sso-logout (signed in): the identity
// provider's RP-initiated logout for the user's organization, or an empty
// url when it has none. The web UI ends its own session first, then goes
// there.
func (h *SSOHandler) LogoutURL(c *gin.Context) {
	orgID, ok := middleware.OrgIDFromJWT(c)
	if !ok || orgID <= 0 {
		c.JSON(http.StatusOK, gin.H{"url": ""})
		return
	}
	cfg, err := h.store.Enabled(c.Request.Context(), orgID)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"url": ""})
		return
	}
	u, err := h.client.LogoutURL(c.Request.Context(), cfg, strings.TrimRight(h.PublicBase(c), "/")+"/login")
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"url": ""})
		return
	}
	c.JSON(http.StatusOK, gin.H{"url": u})
}

// ── Configuration (organization admin) ───────────────────────────────────

func (h *SSOHandler) orgParam(c *gin.Context) (int, bool) {
	orgID, err := strconv.Atoi(c.Param("id"))
	if err != nil || orgID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid org id"})
		return 0, false
	}
	// An organization's identity provider decides who signs in to it:
	// another tenant's admin must neither read nor write it.
	if !requireOwnOrg(c, orgID) {
		return 0, false
	}
	return orgID, true
}

// GetConfig handles GET /api/organizations/:id/sso. The client secret is
// never returned: only whether one is stored.
func (h *SSOHandler) GetConfig(c *gin.Context) {
	orgID, ok := h.orgParam(c)
	if !ok {
		return
	}
	cfg, err := h.store.Get(c.Request.Context(), orgID)
	configured := true
	if errors.Is(err, sso.ErrNotFound) {
		d := sso.Defaults(orgID)
		d.Enabled = false
		cfg, err, configured = &d, nil, false
	}
	if err != nil {
		slog.Error("sso config", "org_id", orgID, "err", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the SSO configuration"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"configured":                configured,
		"config":                    cfg,
		"redirect_uri":              cfg.RedirectURL(h.PublicBase(c)),
		"encryption_key_configured": crypto.KeyConfigured(),
	})
}

type ssoConfigRequest struct {
	sso.Config
	// ClientSecret is write-only: empty keeps the stored one.
	ClientSecret string `json:"client_secret"`
}

func (h *SSOHandler) bindConfig(c *gin.Context, orgID int) (*sso.Config, string, bool) {
	var req ssoConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return nil, "", false
	}
	cfg := req.Config
	cfg.OrgID = orgID
	if err := cfg.Normalize(allowHTTPIssuer()); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return nil, "", false
	}
	validate := h.ValidateIssuer
	if validate == nil {
		validate = func(raw string) error { return netguard.ValidateURL(c.Request.Context(), raw) }
	}
	if err := validate(cfg.IssuerURL); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "issuer URL not allowed by the outbound policy: " + err.Error()})
		return nil, "", false
	}
	return &cfg, req.ClientSecret, true
}

// PutConfig handles PUT /api/organizations/:id/sso.
func (h *SSOHandler) PutConfig(c *gin.Context) {
	orgID, ok := h.orgParam(c)
	if !ok {
		return
	}
	cfg, secret, ok := h.bindConfig(c, orgID)
	if !ok {
		return
	}
	username, _ := middleware.GetUsername(c)
	save := h.store.Save
	if middleware.IsGlobalAdmin(c) {
		save = h.store.SaveAsPlatformAdmin
	}
	if err := save(c.Request.Context(), cfg, &secret, username); err != nil {
		if errors.Is(err, sso.ErrInvalid) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		slog.Error("sso config save", "org_id", orgID, "err", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the SSO configuration"})
		return
	}
	h.client.Forget(cfg.IssuerURL)
	h.auditConfig(c, "sso_config_update", map[string]interface{}{
		"org_id": orgID, "issuer": cfg.IssuerURL, "client_id": cfg.ClientID, "enabled": cfg.Enabled,
		"sso_required": cfg.SSORequired, "auto_provision": cfg.AutoProvision, "secret_changed": secret != "",
		"allowed_domains": cfg.AllowedDomains, "role_mappings": cfg.RoleMappings, "default_role": cfg.DefaultRole,
	})
	h.GetConfig(c)
}

// DeleteConfig handles DELETE /api/organizations/:id/sso: the organization
// signs in with passwords again. Its users stay.
func (h *SSOHandler) DeleteConfig(c *gin.Context) {
	orgID, ok := h.orgParam(c)
	if !ok {
		return
	}
	if err := h.store.Delete(c.Request.Context(), orgID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete the SSO configuration"})
		return
	}
	h.auditConfig(c, "sso_config_delete", map[string]interface{}{"org_id": orgID})
	c.JSON(http.StatusOK, gin.H{"message": "SSO configuration deleted"})
}

// TestConfig handles POST /api/organizations/:id/sso/test: fetches the
// issuer's discovery document (through the outbound policy) and reports its
// endpoints, so an administrator sees a wrong issuer before a user does.
func (h *SSOHandler) TestConfig(c *gin.Context) {
	orgID, ok := h.orgParam(c)
	if !ok {
		return
	}
	cfg, _, ok := h.bindConfig(c, orgID)
	if !ok {
		return
	}
	d, err := h.client.Discover(c.Request.Context(), cfg.IssuerURL)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"ok": false, "error": truncateString(err.Error(), 300)})
		return
	}
	warnings := []string{}
	if !d.CodeChallengeS256 {
		warnings = append(warnings, "the provider does not advertise PKCE S256")
	}
	if d.EndSessionURL == "" {
		warnings = append(warnings, "the provider has no end_session_endpoint: signing out does not sign out of the provider")
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "discovery": d, "warnings": warnings})
}

func (h *SSOHandler) auditConfig(c *gin.Context, action string, details map[string]interface{}) {
	var uid *int
	if id, ok := middleware.GetUserID(c); ok {
		uid = &id
	}
	username, _ := middleware.GetUsername(c)
	_ = h.audit.LogAudit(uid, username, action, c.ClientIP(), c.Request.UserAgent(), details, true)
}

func truncateString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
