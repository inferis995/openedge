package mes

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// OAuth2Config is how a connector gets an access token from an
// authorization server (docs/modules/MES.md "OAuth2"): the client
// credentials grant (Microsoft Entra ID, Oracle IDCS, SAP BTP, NetSuite
// machine-to-machine) or the password grant of a service account (Infor ION
// API, the saak/sask of an .ionapi file). The client secret is the
// connector's secret; the password grant's password is its second secret.
type OAuth2Config struct {
	TokenURL string `json:"token_url,omitempty"`
	ClientID string `json:"client_id,omitempty"`
	Scope    string `json:"scope,omitempty"`
	// Grant: client_credentials (default) or password.
	Grant string `json:"grant,omitempty"`
	// Username is the password grant's user (ION: saak).
	Username string `json:"username,omitempty"`
	// ClientAuth is how the client authenticates: basic (default,
	// RFC 6749 2.3.1), body (client_id and client_secret in the form), or
	// private_key_jwt (RFC 7523: a JWT signed with the secret, a PEM private
	// key; NetSuite's machine-to-machine flow).
	ClientAuth string `json:"client_auth,omitempty"`
	// KeyID (kid) and Algorithm (PS256 by default, RS256, ES256) of the
	// private_key_jwt assertion; JWTScopeClaim puts the scope in the
	// assertion as a list (NetSuite) instead of in the form.
	KeyID         string `json:"key_id,omitempty"`
	Algorithm     string `json:"algorithm,omitempty"`
	JWTScopeClaim bool   `json:"jwt_scope_claim,omitempty"`
	// Audience, when the server wants one in the form (Auth0 style).
	Audience string `json:"audience,omitempty"`
}

//nolint:gocyclo // one check per setting
func (o *OAuth2Config) check(what string) error {
	if o.TokenURL == "" || o.ClientID == "" {
		return invalid("%s: oauth2 needs token_url and client_id (the secret is the client secret)", what)
	}
	if err := checkURL(o.TokenURL, what+".token_url"); err != nil {
		return err
	}
	if o.Grant == "" {
		o.Grant = "client_credentials"
	}
	if o.Grant != "client_credentials" && o.Grant != "password" {
		return invalid("%s.grant: client_credentials or password", what)
	}
	if o.Grant == "password" && o.Username == "" {
		return invalid("%s: the password grant needs username (the second secret is the password)", what)
	}
	if o.ClientAuth == "" {
		o.ClientAuth = "basic"
	}
	switch o.ClientAuth {
	case "basic", "body":
	case "private_key_jwt":
		if o.Algorithm == "" {
			o.Algorithm = "PS256"
		}
		if o.Algorithm != "PS256" && o.Algorithm != "RS256" && o.Algorithm != "ES256" {
			return invalid("%s.algorithm: PS256, RS256 or ES256", what)
		}
	default:
		return invalid("%s.client_auth: basic, body or private_key_jwt", what)
	}
	if len(o.ClientID) > 300 || len(o.Scope) > 1000 || len(o.Username) > 300 || len(o.KeyID) > 200 || len(o.Audience) > 500 {
		return invalid("%s: client_id, scope, username, key_id or audience too long", what)
	}
	return nil
}

// cachedToken is an access token and when it stops being used.
type cachedToken struct {
	token string
	until time.Time
}

// tokens caches access tokens by server, client, scope and secrets: a token
// is fetched once and used until a minute before it expires (or 401).
var tokens = struct {
	sync.Mutex
	m map[string]cachedToken
}{m: map[string]cachedToken{}}

func (o *OAuth2Config) cacheKey(secret, password string) string {
	h := sha256.Sum256([]byte(strings.Join([]string{o.TokenURL, o.ClientID, o.Scope, o.Grant, o.Username, o.ClientAuth,
		o.KeyID, o.Audience, secret, password}, "\x00")))
	return hex.EncodeToString(h[:])
}

// forgetToken drops a cached token the resource server refused (401).
func (o *OAuth2Config) forgetToken(secret, password string) {
	tokens.Lock()
	delete(tokens.m, o.cacheKey(secret, password))
	tokens.Unlock()
}

// Token answers an access token, cached or fetched.
func (o *OAuth2Config) Token(ctx context.Context, client *http.Client, secret, password string) (string, error) {
	key := o.cacheKey(secret, password)
	tokens.Lock()
	if t, ok := tokens.m[key]; ok && time.Now().Before(t.until) {
		tokens.Unlock()
		return t.token, nil
	}
	tokens.Unlock()
	tok, ttl, err := o.fetch(ctx, client, secret, password)
	if err != nil {
		return "", err
	}
	if ttl > 2*time.Minute {
		tokens.Lock()
		if len(tokens.m) > 1000 {
			tokens.m = map[string]cachedToken{}
		}
		tokens.m[key] = cachedToken{token: tok, until: time.Now().Add(ttl - time.Minute)}
		tokens.Unlock()
	}
	return tok, nil
}

func (o *OAuth2Config) fetch(ctx context.Context, client *http.Client, secret, password string) (string, time.Duration, error) {
	form := url.Values{"grant_type": {o.Grant}}
	if o.Scope != "" && !o.JWTScopeClaim {
		form.Set("scope", o.Scope)
	}
	if o.Audience != "" {
		form.Set("audience", o.Audience)
	}
	if o.Grant == "password" {
		form.Set("username", o.Username)
		form.Set("password", password)
	}
	basic := false
	switch o.ClientAuth {
	case "body":
		form.Set("client_id", o.ClientID)
		form.Set("client_secret", secret)
	case "private_key_jwt":
		assertion, err := o.assertion(secret)
		if err != nil {
			return "", 0, err
		}
		form.Set("client_assertion_type", "urn:ietf:params:oauth:client-assertion-type:jwt-bearer")
		form.Set("client_assertion", assertion)
	default:
		basic = true
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if basic {
		req.SetBasicAuth(url.QueryEscape(o.ClientID), url.QueryEscape(secret))
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("token: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		if len(e.Error) > 80 {
			e.Error = e.Error[:80]
		}
		return "", 0, fmt.Errorf("token: the authorization server answered %d %s", resp.StatusCode, e.Error)
	}
	var tok struct {
		AccessToken string      `json:"access_token"`
		ExpiresIn   json.Number `json:"expires_in"`
	}
	if json.Unmarshal(body, &tok) != nil || tok.AccessToken == "" {
		return "", 0, errors.New("token: no access_token in the answer")
	}
	ttl := time.Hour
	if n, err := tok.ExpiresIn.Int64(); err == nil && n > 0 {
		ttl = time.Duration(n) * time.Second
	}
	return tok.AccessToken, ttl, nil
}

// assertion is the private_key_jwt client assertion, signed with the PEM
// key that is the connector's secret.
func (o *OAuth2Config) assertion(pemKey string) (string, error) {
	now := time.Now()
	claims := jwt.MapClaims{"iss": o.ClientID, "sub": o.ClientID, "aud": o.TokenURL, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
		"jti": randomID()}
	if o.JWTScopeClaim && o.Scope != "" {
		claims["scope"] = strings.FieldsFunc(o.Scope, func(r rune) bool { return r == ',' || r == ' ' })
	}
	var method jwt.SigningMethod
	var key interface{}
	var err error
	switch o.Algorithm {
	case "ES256":
		method = jwt.SigningMethodES256
		key, err = jwt.ParseECPrivateKeyFromPEM([]byte(pemKey))
	case "RS256":
		method = jwt.SigningMethodRS256
		key, err = jwt.ParseRSAPrivateKeyFromPEM([]byte(pemKey))
	default:
		method = jwt.SigningMethodPS256
		key, err = jwt.ParseRSAPrivateKeyFromPEM([]byte(pemKey))
	}
	if err != nil {
		return "", fmt.Errorf("token: the secret is not a PEM private key for %s", o.Algorithm)
	}
	t := jwt.NewWithClaims(method, claims)
	if o.KeyID != "" {
		t.Header["kid"] = o.KeyID
	}
	return t.SignedString(key)
}

func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
