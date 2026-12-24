package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/auth/sso"
	"github.com/ralph/industrial-edge-middleware/internal/auth/sso/ssotest"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

var ssoTests atomic.Int32

// ssoTestDB is a database in a schema of its own (other tests of the
// package drop and recreate organizations and users in public), with the
// tables a sign-in touches and the real SSO migration.
func ssoTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	// Each test its own: a sign-in is recorded in the background, and the one
	// of the test before may still be on its way to the tables dropped here.
	schema := fmt.Sprintf("sso_test_%d", ssoTests.Add(1))
	if _, err = admin.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE; CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	// lib/pq sends unknown parameters as run-time settings: every
	// connection of the pool works in the schema.
	if strings.Contains(dsn, "://") {
		sep := "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
		dsn += sep + "search_path=" + schema
	} else {
		dsn += " search_path=" + schema
	}
	d, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT UNIQUE NOT NULL, mfa_required BOOLEAN NOT NULL DEFAULT false)`,
		`CREATE TABLE users (id SERIAL PRIMARY KEY, username TEXT UNIQUE NOT NULL, password_hash TEXT NOT NULL,
			role TEXT NOT NULL CHECK (role IN ('admin', 'user', 'assessor')), full_name TEXT,
			org_id INT REFERENCES organizations(id), email TEXT, i3x_write BOOLEAN NOT NULL DEFAULT false,
			created_at TIMESTAMPTZ DEFAULT NOW(), failed_login_count INT NOT NULL DEFAULT 0, locked_until TIMESTAMPTZ,
			totp_secret TEXT, totp_enabled BOOLEAN NOT NULL DEFAULT false, last_login_at TIMESTAMPTZ, last_login_ip INET,
			token_version INT NOT NULL DEFAULT 0, must_change_password BOOLEAN NOT NULL DEFAULT false)`,
		`CREATE UNIQUE INDEX idx_users_org_email ON users (org_id, email) WHERE org_id IS NOT NULL AND email IS NOT NULL`,
		`CREATE TABLE audit_logs (id SERIAL PRIMARY KEY, user_id INT, username TEXT, action TEXT, ip_address INET,
			user_agent TEXT, details JSONB, success BOOLEAN, created_at TIMESTAMPTZ DEFAULT NOW())`,
		`CREATE TABLE security_events (id SERIAL PRIMARY KEY, org_id INT, event_type TEXT, severity TEXT, actor TEXT,
			resource TEXT, detail JSONB)`,
		`CREATE TABLE sso_providers (id SERIAL PRIMARY KEY, org_id INT NOT NULL REFERENCES organizations(id),
			provider TEXT NOT NULL, client_id TEXT NOT NULL, client_secret TEXT NOT NULL, tenant_id TEXT,
			domain_hint TEXT, enabled BOOLEAN NOT NULL DEFAULT true, UNIQUE (org_id, provider))`,
		`INSERT INTO organizations (name) VALUES ('Acme'), ('Altro'), ('Legacy')`,
	} {
		if _, err := d.ExecContext(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return d
}

type ssoFixture struct {
	db      *sql.DB
	idp     *ssotest.Provider
	h       *SSOHandler
	router  *gin.Engine
	cfg     sso.Config
	authSvc *auth.Service
}

func newSSOFixture(t *testing.T) *ssoFixture {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	d := ssoTestDB(t)
	db.MigrateSSO(context.Background(), d)
	idp := ssotest.New(t)
	authSvc := auth.NewService(d)
	h := NewSSOHandlerWith(d, authSvc, &sso.Client{HTTP: idp.HTTPClient()}, "https://openedge.example")

	cfg := sso.Defaults(1)
	cfg.IssuerURL, cfg.ClientID = idp.Issuer, idp.ClientID
	cfg.AllowedDomains = []string{"acme.it"}
	cfg.GroupsClaim = "groups"
	cfg.RoleMappings = []sso.RoleMapping{{Group: "oe-admins", Role: "admin"}}
	cfg.Slug = "acme"
	if err := cfg.Normalize(false); err != nil {
		t.Fatal(err)
	}
	secret := idp.ClientSecret
	if err := h.store.Save(context.Background(), &cfg, &secret, "test"); err != nil {
		t.Fatal(err)
	}
	idp.Claims = map[string]any{"email": "mario@acme.it", "email_verified": true, "name": "Mario Rossi",
		"preferred_username": "mario", "groups": []any{"oe-admins"}}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/auth/sso/:provider/login", h.Login)
	r.GET("/api/auth/sso/:provider/callback", h.Callback)
	return &ssoFixture{db: d, idp: idp, h: h, router: r, cfg: cfg, authSvc: authSvc}
}

// signIn runs the browser's side: the login redirect, the provider, the
// callback with the flow cookie. It returns where the callback sends the
// browser.
func (f *ssoFixture) signIn(t *testing.T, query string) string {
	t.Helper()
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/auth/sso/oidc/login?"+query, nil))
	if w.Code != http.StatusFound {
		t.Fatalf("login: %d %s", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	if strings.HasPrefix(loc, "/login#") {
		return loc
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == ssoFlowCookie {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.Path != "/api/auth/sso" {
		t.Fatalf("flow cookie %+v", cookie)
	}
	code, state := f.idp.Authorize(t, loc)
	if !strings.Contains(loc, url.QueryEscape("https://openedge.example/api/auth/sso/oidc/callback")) {
		t.Fatalf("redirect_uri not in %s", loc)
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/auth/sso/oidc/callback?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(state), nil)
	req.AddCookie(cookie)
	w = httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("callback: %d %s", w.Code, w.Body.String())
	}
	return w.Header().Get("Location")
}

func sessionClaims(t *testing.T, loc string) jwt.MapClaims {
	t.Helper()
	tok, ok := strings.CutPrefix(loc, "/#sso_token=")
	if !ok {
		t.Fatalf("no session: %s", loc)
	}
	claims := jwt.MapClaims{}
	if _, err := jwt.ParseWithClaims(tok, claims, func(*jwt.Token) (interface{}, error) { return auth.SecretKey, nil }); err != nil {
		t.Fatal(err)
	}
	return claims
}

func TestSSOSignInProvisionsAndResyncsTheRoleAgainstPostgres(t *testing.T) {
	f := newSSOFixture(t)
	ctx := context.Background()

	claims := sessionClaims(t, f.signIn(t, "email=mario@acme.it"))
	if claims["role"] != "admin" || claims["org_id"] != float64(1) || claims["username"] != "mario" {
		t.Fatalf("claims %v", claims)
	}
	if _, confined := claims[auth.PasswordChangeClaim]; confined {
		t.Fatal("an SSO session confined to a password change")
	}
	var users, links int
	_ = f.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE org_id = 1 AND email = 'mario@acme.it' AND role = 'admin'`).Scan(&users)
	_ = f.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sso_identities WHERE org_id = 1 AND subject = 'user-1'`).Scan(&links)
	if users != 1 || links != 1 {
		t.Fatalf("users %d links %d", users, links)
	}

	// Out of the admins' group at the provider: the next sign-in (by the
	// organization's code this time) makes them a user and retires the
	// sessions minted as admin.
	f.idp.Claims["groups"] = []any{"staff"}
	claims = sessionClaims(t, f.signIn(t, "org=acme"))
	var tv int
	_ = f.db.QueryRowContext(ctx, `SELECT token_version FROM users WHERE username = 'mario'`).Scan(&tv)
	if claims["role"] != "user" || tv != 1 || claims["token_version"] != float64(1) {
		t.Fatalf("after leaving the group: claims %v token_version %d", claims, tv)
	}

	// A changed e-mail at the provider is the same account (the subject).
	f.idp.Claims["email"] = "mario.rossi@acme.it"
	if c := sessionClaims(t, f.signIn(t, "org_id=1")); c["user_id"] != claims["user_id"] {
		t.Fatalf("a second account: %v vs %v", c["user_id"], claims["user_id"])
	}

	// The audit trail holds the sign-ins.
	var logins int
	waitFor(t, func() bool {
		_ = f.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs WHERE action = 'login' AND success AND details->>'method' = 'sso'`).Scan(&logins)
		return logins == 3
	})
}

func TestSSOSignInRefusalsAgainstPostgres(t *testing.T) {
	f := newSSOFixture(t)
	ctx := context.Background()

	// An address outside the allowed domains.
	f.idp.Claims["email"] = "mario@gmail.com"
	if loc := f.signIn(t, "org=acme"); loc != "/login#sso_error=domain_not_allowed" {
		t.Fatalf("other domain: %s", loc)
	}
	// An unverified address.
	f.idp.Claims["email"], f.idp.Claims["email_verified"] = "mario@acme.it", false
	if loc := f.signIn(t, "org=acme"); loc != "/login#sso_error=email_unverified" {
		t.Fatalf("unverified: %s", loc)
	}
	f.idp.Claims["email_verified"] = true
	// An unknown domain or code is not configured.
	if loc := f.signIn(t, "email=x@unknown.example"); loc != "/login#sso_error=not_configured" {
		t.Fatalf("unknown: %s", loc)
	}
	// A tampered token.
	f.idp.Mutate = func(c map[string]any) { c["aud"] = "someone-else" }
	if loc := f.signIn(t, "org=acme"); loc != "/login#sso_error=invalid_token" {
		t.Fatalf("audience: %s", loc)
	}
	f.idp.Mutate = nil

	// Without auto-provisioning, only existing users.
	f.cfg.AutoProvision = false
	if err := f.h.store.Save(ctx, &f.cfg, nil, "test"); err != nil {
		t.Fatal(err)
	}
	if loc := f.signIn(t, "org=acme"); loc != "/login#sso_error=not_provisioned" {
		t.Fatalf("not provisioned: %s", loc)
	}
	// An existing user (matched by e-mail) who is locked out stays out.
	if _, err := f.db.ExecContext(ctx, `INSERT INTO users (username, password_hash, role, org_id, email, locked_until)
		VALUES ('mrossi', 'x', 'user', 1, 'Mario@acme.it', NOW() + interval '30 minutes')`); err != nil {
		t.Fatal(err)
	}
	if loc := f.signIn(t, "org=acme"); loc != "/login#sso_error=account_locked" {
		t.Fatalf("locked: %s", loc)
	}
	_, _ = f.db.ExecContext(ctx, `UPDATE users SET locked_until = NULL WHERE username = 'mrossi'`)
	if c := sessionClaims(t, f.signIn(t, "org=acme")); c["username"] != "mrossi" || c["role"] != "admin" {
		t.Fatalf("existing user: %v", c)
	}

	// A flow the browser did not start (no cookie, or another state).
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/auth/sso/oidc/callback?code=x&state=1:abc", nil))
	if w.Header().Get("Location") != "/login#sso_error=expired" {
		t.Fatalf("no cookie: %s", w.Header().Get("Location"))
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/auth/sso/oidc/callback?code=x&state=1:abc", nil)
	req.AddCookie(&http.Cookie{Name: ssoFlowCookie, Value: "1:other|n|v"})
	w = httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	if w.Header().Get("Location") != "/login#sso_error=invalid_state" {
		t.Fatalf("other state: %s", w.Header().Get("Location"))
	}
}

func TestSSORequiredRefusesPasswordsExceptGlobalAdminsAgainstPostgres(t *testing.T) {
	f := newSSOFixture(t)
	ctx := context.Background()
	hash, _ := bcrypt.GenerateFromPassword([]byte("Password-123!"), bcrypt.MinCost)
	for _, q := range []string{
		`INSERT INTO users (username, password_hash, role, org_id, full_name) VALUES ('op', $1, 'user', 1, 'Op')`,
		`INSERT INTO users (username, password_hash, role, org_id, full_name) VALUES ('other', $1, 'user', 2, 'Other')`,
		`INSERT INTO users (username, password_hash, role, org_id, full_name) VALUES ('root', $1, 'admin', NULL, 'Root')`,
	} {
		if _, err := f.db.ExecContext(ctx, q, string(hash)); err != nil {
			t.Fatal(err)
		}
	}
	login := func(user, pw string) (*models.LoginResponse, error) {
		return f.authSvc.LoginWithMeta(ctx, models.LoginRequest{Username: user, Password: pw}, "127.0.0.1", "test")
	}
	if _, err := login("op", "Password-123!"); err != nil {
		t.Fatalf("before sso_required: %v", err)
	}

	f.cfg.SSORequired = true
	if err := f.h.store.Save(ctx, &f.cfg, nil, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := login("op", "Password-123!"); !errors.Is(err, auth.ErrSSORequired) {
		t.Fatalf("right password, sso required: %v", err)
	}
	// A wrong password says nothing more, and does not count towards the
	// lockout (which would also lock the user out of the provider).
	for i := 0; i < 6; i++ {
		if _, err := login("op", "wrong"); err == nil || errors.Is(err, auth.ErrSSORequired) {
			t.Fatalf("wrong password: %v", err)
		}
	}
	var failed int
	_ = f.db.QueryRowContext(ctx, `SELECT failed_login_count FROM users WHERE username = 'op'`).Scan(&failed)
	if failed != 0 {
		t.Fatalf("failed_login_count %d", failed)
	}
	// Another organization, and the global administrator (the way back in
	// when the provider is down), still sign in with a password.
	if r, err := login("other", "Password-123!"); err != nil || r.Token == "" {
		t.Fatalf("other organization: %v", err)
	}
	if r, err := login("root", "Password-123!"); err != nil || r.Token == "" {
		t.Fatalf("global admin: %v", err)
	}
	// Disabling the provider gives the organization its passwords back.
	f.cfg.Enabled = false
	if err := f.h.store.Save(ctx, &f.cfg, nil, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := login("op", "Password-123!"); err != nil {
		t.Fatalf("provider disabled: %v", err)
	}
}

func TestSSOConfigAPIAgainstPostgres(t *testing.T) {
	f := newSSOFixture(t)
	ctx := context.Background()
	call := func(method, path, body string, claims jwt.MapClaims) *httptest.ResponseRecorder {
		rd := strings.NewReader(body)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequestWithContext(context.Background(), method, path, rd)
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "id", Value: "1"}}
		c.Set(middleware.UserKey, claims)
		switch method {
		case http.MethodGet:
			f.h.GetConfig(c)
		case http.MethodPut:
			f.h.PutConfig(c)
		case http.MethodDelete:
			f.h.DeleteConfig(c)
		}
		return w
	}
	admin := orgAdmin() // org 1
	w := call(http.MethodGet, "/api/organizations/1/sso", "", admin)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), f.idp.ClientSecret) ||
		!strings.Contains(w.Body.String(), `"has_client_secret":true`) {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	var stored string
	_ = f.db.QueryRowContext(ctx, `SELECT client_secret_enc FROM oidc_providers WHERE org_id = 1`).Scan(&stored)
	if stored == "" || stored == f.idp.ClientSecret {
		t.Fatalf("secret stored as %q", stored)
	}
	// Another organization's admin.
	other := jwt.MapClaims{"user_id": float64(9), "username": "x", "role": "admin", "org_id": float64(2)}
	if w := call(http.MethodGet, "/api/organizations/1/sso", "", other); w.Code != http.StatusForbidden {
		t.Fatalf("cross-tenant read: %d", w.Code)
	}
	// An update without the secret keeps it; a domain another org uses is refused.
	body := `{"enabled":true,"issuer_url":"` + f.idp.Issuer + `","client_id":"openedge","allowed_domains":["acme.it"],
		"default_role":"user","auto_provision":true,"require_verified_email":true}`
	if w := call(http.MethodPut, "/api/organizations/1/sso", body, admin); w.Code != http.StatusOK {
		t.Fatalf("put: %d %s", w.Code, w.Body.String())
	}
	var again string
	_ = f.db.QueryRowContext(ctx, `SELECT client_secret_enc FROM oidc_providers WHERE org_id = 1`).Scan(&again)
	if again != stored {
		t.Fatal("an update without a secret changed it")
	}
	c2 := sso.Defaults(2)
	c2.IssuerURL, c2.ClientID, c2.AllowedDomains = f.idp.Issuer, "x", []string{"acme.it"}
	if err := f.h.store.Save(ctx, &c2, nil, "t"); !errors.Is(err, sso.ErrInvalid) {
		t.Fatalf("shared domain: %v", err)
	}
	// A domain whose addresses are another organization's users: only a
	// platform administrator may give it.
	if _, err := f.db.ExecContext(ctx, `INSERT INTO users (username, password_hash, role, org_id, email)
		VALUES ('altro', 'x', 'user', 2, 'luca@altro.it')`); err != nil {
		t.Fatal(err)
	}
	taken := strings.Replace(body, `["acme.it"]`, `["acme.it","altro.it"]`, 1)
	if w := call(http.MethodPut, "/api/organizations/1/sso", taken, admin); w.Code != http.StatusBadRequest {
		t.Fatalf("another organization's domain: %d %s", w.Code, w.Body.String())
	}
	root := jwt.MapClaims{"user_id": float64(1), "username": "root", "role": "admin"}
	if w := call(http.MethodPut, "/api/organizations/1/sso", taken, root); w.Code != http.StatusOK {
		t.Fatalf("platform admin: %d %s", w.Code, w.Body.String())
	}
	if w := call(http.MethodPut, "/api/organizations/1/sso", `{"issuer_url":"http://idp","client_id":"x"}`, admin); w.Code != http.StatusBadRequest {
		t.Fatalf("http issuer: %d", w.Code)
	}
	if w := call(http.MethodDelete, "/api/organizations/1/sso", "", admin); w.Code != http.StatusOK {
		t.Fatalf("delete: %d", w.Code)
	}
	if loc := f.signIn(t, "org=acme"); loc != "/login#sso_error=not_configured" {
		t.Fatalf("after delete: %s", loc)
	}
}

func TestSSOLegacyProvidersMigrateAgainstPostgres(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	d := ssoTestDB(t)
	ctx := context.Background()
	if _, err := d.ExecContext(ctx, `INSERT INTO sso_providers (org_id, provider, client_id, client_secret, tenant_id, domain_hint)
		VALUES (1, 'google', 'g-id', 'g-secret', NULL, 'Acme.it'), (2, 'azure', 'a-id', 'a-secret', 'tenant-1', NULL),
		       (3, 'azure', 'c-id', 'c-secret', NULL, NULL)`); err != nil {
		t.Fatal(err)
	}
	db.MigrateSSO(ctx, d)
	db.MigrateSSO(ctx, d) // idempotent
	store := &sso.Store{DB: d}
	g, err := store.Get(ctx, 1)
	if err != nil || g.IssuerURL != "https://accounts.google.com" || g.CallbackName != "google" ||
		g.ClientSecret != "g-secret" || strings.Join(g.AllowedDomains, ",") != "acme.it" || !g.Enabled {
		t.Fatalf("google: %+v %v", g, err)
	}
	a, err := store.Get(ctx, 2)
	if err != nil || a.IssuerURL != "https://login.microsoftonline.com/tenant-1/v2.0" || a.RequireVerifiedEmail || !a.Enabled {
		t.Fatalf("azure: %+v %v", a, err)
	}
	if c, err := store.Get(ctx, 3); err != nil || c.Enabled {
		t.Fatalf("azure common must be carried over disabled: %+v %v", c, err)
	}
	var left int
	_ = d.QueryRowContext(ctx, `SELECT COUNT(*) FROM sso_providers`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d legacy rows left", left)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition not met")
}
