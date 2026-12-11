// Package ssotest is a fake OpenID Connect provider for tests: discovery,
// a JWKS with an RSA key (which it can rotate), an authorization endpoint
// that remembers the nonce and the PKCE challenge, a token endpoint that
// checks the verifier and issues a signed ID token, userinfo and logout.
package ssotest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type grant struct {
	nonce, challenge, redirect string
}

// Provider is the fake identity provider.
type Provider struct {
	Server       *httptest.Server
	Issuer       string
	ClientID     string
	ClientSecret string

	mu     sync.Mutex
	key    *rsa.PrivateKey
	kid    string
	codes  map[string]grant
	tokens map[string]map[string]any // access token → userinfo claims
	// Subject and Claims go into the next ID tokens (email, groups...).
	Subject string
	Claims  map[string]any
	// Mutate changes the ID token's claims last (a wrong audience, an
	// expired token, another nonce).
	Mutate func(claims map[string]any)
	// SignWith, when set, signs with this key under kid "rogue" instead
	// of the published one.
	SignWith *rsa.PrivateKey
	// UserInfo are claims served only by the userinfo endpoint.
	UserInfo map[string]any
	// JWKSFetches counts the key set downloads.
	JWKSFetches int
}

// New starts a provider on a TLS loopback server.
func New(t testing.TB) *Provider {
	t.Helper()
	p := &Provider{
		ClientID:     "openedge",
		ClientSecret: "s3cret",
		Subject:      "user-1",
		Claims:       map[string]any{},
		codes:        map[string]grant{},
		tokens:       map[string]map[string]any{},
	}
	p.RotateKey()
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("/jwks", p.jwks)
	mux.HandleFunc("/token", p.token)
	mux.HandleFunc("/userinfo", p.userinfo)
	p.Server = httptest.NewTLSServer(mux)
	p.Issuer = p.Server.URL
	t.Cleanup(p.Server.Close)
	return p
}

// HTTPClient trusts the provider's certificate.
func (p *Provider) HTTPClient() *http.Client { return p.Server.Client() }

// RotateKey replaces the signing key; the JWKS publishes only the new one.
func (p *Provider) RotateKey() {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	p.mu.Lock()
	p.key, p.kid = k, fmt.Sprintf("k-%x", b)
	p.mu.Unlock()
}

func (p *Provider) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"issuer":                                p.Issuer,
		"authorization_endpoint":                p.Issuer + "/authorize",
		"token_endpoint":                        p.Issuer + "/token",
		"userinfo_endpoint":                     p.Issuer + "/userinfo",
		"jwks_uri":                              p.Issuer + "/jwks",
		"end_session_endpoint":                  p.Issuer + "/logout",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported":      []string{"S256"},
	})
}

func (p *Provider) jwks(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	p.JWKSFetches++
	pub, kid := p.key.PublicKey, p.kid
	p.mu.Unlock()
	writeJSON(w, map[string]any{"keys": []map[string]any{{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": kid,
		"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
	}}})
}

// Authorize plays the user signing in at authURL (the provider's
// authorization endpoint as the relying party built it): it remembers the
// nonce and the PKCE challenge and returns the code and the state the
// browser would bring back.
func (p *Provider) Authorize(t testing.TB, authURL string) (code, state string) {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if !strings.HasPrefix(authURL, p.Issuer+"/authorize") {
		t.Fatalf("authorization URL %s is not this provider's", authURL)
	}
	if q.Get("client_id") != p.ClientID || q.Get("response_type") != "code" {
		t.Fatalf("authorization request: %s", authURL)
	}
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
		t.Fatalf("authorization request without PKCE S256: %s", authURL)
	}
	if q.Get("nonce") == "" || q.Get("state") == "" {
		t.Fatalf("authorization request without nonce or state: %s", authURL)
	}
	if !strings.Contains(" "+q.Get("scope")+" ", " openid ") {
		t.Fatalf("authorization request without the openid scope: %s", authURL)
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	code = fmt.Sprintf("code-%x", b)
	p.mu.Lock()
	p.codes[code] = grant{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri")}
	p.mu.Unlock()
	return code, q.Get("state")
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id != p.ClientID || secret != p.ClientSecret {
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(w, map[string]any{"error": "invalid_client"})
		return
	}
	p.mu.Lock()
	g, found := p.codes[r.PostForm.Get("code")]
	delete(p.codes, r.PostForm.Get("code"))
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !found || base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge || r.PostForm.Get("redirect_uri") != g.redirect {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"error": "invalid_grant"})
		return
	}
	now := time.Now()
	claims := map[string]any{
		"iss": p.Issuer, "sub": p.Subject, "aud": p.ClientID,
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "nonce": g.nonce,
	}
	p.mu.Lock()
	for k, v := range p.Claims {
		claims[k] = v
	}
	mutate, key, kid := p.Mutate, p.key, p.kid
	if p.SignWith != nil {
		key, kid = p.SignWith, "rogue"
	}
	p.mu.Unlock()
	if mutate != nil {
		mutate(claims)
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims(claims))
	tok.Header["kid"] = kid
	raw, err := tok.SignedString(key)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	access := fmt.Sprintf("at-%d", now.UnixNano())
	ui := map[string]any{"sub": p.Subject}
	p.mu.Lock()
	for k, v := range p.UserInfo {
		ui[k] = v
	}
	p.tokens[access] = ui
	p.mu.Unlock()
	writeJSON(w, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": 300, "id_token": raw})
}

func (p *Provider) userinfo(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	ui, ok := p.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	p.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	writeJSON(w, ui)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
