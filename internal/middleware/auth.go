package middleware

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

const UserKey = "user"

// RequireAuth is a Gin middleware that validates JWT tokens
func RequireAuth(c *gin.Context) {
	authHeader := c.GetHeader("Authorization")
	if authHeader == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized: missing token"})
		return
	}

	tokenString := strings.TrimPrefix(authHeader, "Bearer ")
	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return auth.SecretKey, nil
	})

	if err != nil || !token.Valid {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized: invalid token"})
		return
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized: invalid claims"})
		return
	}

	// Reject the MFA step-up challenge token. It is signed with the same key
	// but is issued BEFORE the second factor is verified (auth.generateMFAToken)
	// and carries no role/org claims — accepting it here would let a caller who
	// only knows the password reach every RequireAuth route, including the MFA
	// setup/disable endpoints, collapsing MFA to a password-only check.
	if step, _ := claims["mfa_step"].(bool); step {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized: MFA verification required"})
		return
	}
	// Nor the enrollment token (auth.generateMFASetupToken): it proves the
	// password only, for the two enrollment endpoints, which do not sit behind
	// this middleware.
	if setup, _ := claims["mfa_setup"].(bool); setup {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized: MFA enrollment required"})
		return
	}

	// A token minted before the user's token_version was bumped — a password
	// change or reset, a new role or organization — or for a user deleted
	// since, is refused. Signed tokens cannot be recalled; the version is how
	// they are retired before their 24 hours are up.
	if !tokenVersionCurrent(c.Request.Context(), claims) {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized: session revoked, sign in again"})
		return
	}

	// An organization's account policy (Compliance pack) may end a session
	// that sat idle or has lasted too long: the user signs in again.
	if SessionCheck != nil {
		if code, ok := SessionCheck(c, claims); !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized: session expired, sign in again", "code": code})
			return
		}
	}

	// A token minted by the OAuth flow carries the scope the user consented to.
	// A password login carries none, and stays unrestricted — so existing
	// sessions behave exactly as before and only delegated access is narrowed.
	if !scopeAllowsRequest(claims, c.Request.Method, c.FullPath()) {
		c.Header("WWW-Authenticate",
			`Bearer error="insufficient_scope", scope="`+scopeWrite+`"`)
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"error": "Forbidden: this token was granted read-only access",
		})
		return
	}

	// An account still on the built-in default password may only change it.
	// Its password is public — it is in the README — so a session opened with
	// it is not trusted with anything else, whoever opened it.
	if pc, _ := claims[auth.PasswordChangeClaim].(bool); pc && !allowedBeforePasswordChange(c.Request) {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"error": "Forbidden: this account still uses the default password; change it first",
			"code":  PasswordChangeRequired,
		})
		return
	}

	// Add user info to context
	c.Set(UserKey, claims)
	if PlantGuard != nil {
		PlantGuard(c) // goes on with the request, inside the account's limits
		return
	}
	c.Next()
}

// PlantGuard, when set (core-api: plantscope.Guard), carries the request on
// once the account is known: it keeps an account limited to some sites or
// areas inside them, on every authenticated route. It calls c.Next.
var PlantGuard gin.HandlerFunc

// PasswordChangeRequired is the error code of a request refused because the
// account must change its default password first; the UI keys on it.
const PasswordChangeRequired = "password_change_required"

// allowedBeforePasswordChange lists what a default-password session can do:
// read who it is, change the password, sign out.
func allowedBeforePasswordChange(r *http.Request) bool {
	switch r.Method + " " + strings.TrimSuffix(r.URL.Path, "/") {
	case "GET /api/auth/me", "PUT /api/auth/me/password", "POST /api/auth/logout":
		return true
	}
	return false
}

// TokenVersionLookup returns a user's current token_version, or ErrUserGone
// when the user no longer exists. core-api sets it at startup; left nil (the
// package's own tests, a service without a database) nothing is checked.
var TokenVersionLookup func(ctx context.Context, userID int) (int, error)

// SessionCheck, when set (core-api, the Compliance pack's account policy),
// decides whether a valid token's session may go on; code says why not
// ("session_idle", "session_reauth").
var SessionCheck func(c *gin.Context, claims jwt.MapClaims) (code string, ok bool)

// ErrUserGone is what TokenVersionLookup returns for a deleted user.
var ErrUserGone = errors.New("user no longer exists")

// tokenVersionCurrent reports whether the token's token_version is the
// user's current one. A token without the claim is version 0. A failure to
// read the version lets the request through and logs it: refusing would sign
// every user out on a database hiccup, and the database being down stops the
// request soon after anyway.
func tokenVersionCurrent(ctx context.Context, claims jwt.MapClaims) bool {
	if TokenVersionLookup == nil {
		return true
	}
	uid, ok := claims["user_id"].(float64)
	if !ok {
		return false
	}
	tv, _ := claims["token_version"].(float64)
	current, err := TokenVersionLookup(ctx, int(uid))
	if errors.Is(err, ErrUserGone) {
		return false
	}
	if err != nil {
		log.Printf("[AUTH] token_version check skipped for user %d: %v", int(uid), err)
		return true
	}
	return current == int(tv)
}

// SessionFollower answers, for the session that made this request, whether it
// still stands: for a connection that outlives the request (the WebSocket).
func SessionFollower(c *gin.Context) func(context.Context) bool {
	claims, _ := c.Get(UserKey)
	m, ok := claims.(jwt.MapClaims)
	return func(ctx context.Context) bool { return ok && tokenVersionCurrent(ctx, m) }
}

// The write scope. Declared here rather than imported from handlers because
// this package is what enforces it, and the enforcement must not depend on the
// package being enforced.
const scopeWrite = "openedge:write"

// readingPosts are the POST routes that change nothing: questions with more in
// them than an address holds, and previews of what another route would do.
// They are route patterns, whole: a route is added here only when its handler
// writes nothing.
var readingPosts = map[string]bool{
	"/api/history/query":                          true,
	"/api/history/analysis":                       true,
	"/api/history/export":                         true,
	"/api/calculated-tags/test":                   true,
	"/api/rules/test":                             true,
	"/api/reports/archive/:id/link":               true,
	"/api/tenant-billing/preview":                 true,
	"/api/compliance/integrity/proofs/:id/verify": true,
	"/api/engineering/preview":                    true,
	"/api/engineering/ede/preview":                true,
	"/api/engineering/bacnet/preview":             true,
	"/api/engineering/haystack/preview":           true,
	"/api/engineering/rename/preview":             true,
	"/api/engineering/delete/preview":             true,
	"/api/i3x/v1/properties/values":               true,
	"/api/gateways/:id/test":                      true,
	"/api/gateways/:id/browse":                    true,
}

// ReadsOnly reports whether a request changes nothing, by its method and the
// pattern of its route (c.FullPath(), not the address).
func ReadsOnly(method, route string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	case http.MethodPost:
		return readingPosts[route]
	}
	return false
}

// scopeAllowsRequest reports whether a scoped token may perform this request.
// Only the write scope is checked: a token that reached this point has already
// proven who it belongs to, and what that person may read is decided by the
// org scoping and permission checks further down.
func scopeAllowsRequest(claims jwt.MapClaims, method, route string) bool {
	scope, ok := claims["scope"].(string)
	if !ok {
		return true // not a delegated token
	}
	return ReadsOnly(method, route) || slices.Contains(strings.Fields(scope), scopeWrite)
}

// HasI3xWrite returns true if the caller is allowed to write via the i3X API.
// Any admin (global or org-scoped) always has write access within their visible scope.
// Regular users need the i3x_write JWT claim set to true.
func HasI3xWrite(c *gin.Context) bool {
	claims, exists := c.Get(UserKey)
	if !exists {
		return false
	}
	mapClaims, ok := claims.(jwt.MapClaims)
	if !ok {
		return false
	}
	if role, _ := mapClaims["role"].(string); role == "admin" {
		return true
	}
	v, _ := mapClaims["i3x_write"].(bool)
	return v
}

// RequireRole returns a Gin middleware that checks user role
func RequireRole(role models.UserRole) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, exists := c.Get(UserKey)
		if !exists {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}

		mapClaims, ok := claims.(jwt.MapClaims)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized: invalid claims"})
			return
		}

		// Safe assertion: a validly-signed token may legitimately carry no
		// role claim, and a panic here would be a repeatable 500 reachable
		// by an unprivileged caller.
		roleStr, ok := mapClaims["role"].(string)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized: missing role claim"})
			return
		}
		userRole := models.UserRole(roleStr)
		if userRole != role && userRole != models.RoleAdmin { // Admin always has access
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Forbidden: insufficient permissions"})
			return
		}

		c.Next()
	}
}

// MetricsAuth optionally protects the Prometheus endpoint with a bearer token.
//
// The metrics port is published on the host in the shipped compose files, so
// leaving /metrics fully open exposes runtime internals and per-route traffic
// volumes to anyone who can reach it. When METRICS_TOKEN is set the scraper
// must present it; when unset the endpoint stays open so existing Prometheus
// deployments keep working after an upgrade.
func MetricsAuth() gin.HandlerFunc {
	token := os.Getenv("METRICS_TOKEN")
	return func(c *gin.Context) {
		if token == "" {
			c.Next()
			return
		}
		presented := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(presented), []byte(token)) != 1 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}
		c.Next()
	}
}

// WebSocketAuth lets a browser authenticate a WebSocket upgrade, which cannot
// carry an Authorization header. The client passes the JWT as the second
// Sec-WebSocket-Protocol value (new WebSocket(url, ["bearer", token])) and this
// middleware promotes it to the header RequireAuth reads. The subprotocol is
// used instead of a query parameter so the token never lands in access logs,
// browser history, or Referer headers.
//
// Chain it BEFORE RequireAuth, which still performs all validation.
func WebSocketAuth(c *gin.Context) {
	if c.GetHeader("Authorization") == "" {
		for _, part := range strings.Split(c.GetHeader("Sec-WebSocket-Protocol"), ",") {
			part = strings.TrimSpace(part)
			if part == "" || strings.EqualFold(part, "bearer") {
				continue
			}
			c.Request.Header.Set("Authorization", "Bearer "+part)
			break
		}
	}
	c.Next()
}

// RequireGlobalAdmin allows only platform-wide administrators (role=admin AND
// no org_id). RequireRole(RoleAdmin) is NOT equivalent: it also passes for
// org-scoped admins, so routes that expose or mutate data across every tenant
// (full DB backup/restore, platform audit trail) must use this instead.
func RequireGlobalAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !IsGlobalAdmin(c) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Forbidden: global administrator required"})
			return
		}
		c.Next()
	}
}

// OrgIDFromJWT reads the caller's org_id straight from the JWT claims, without
// depending on OrganizationContext having run. Returns ok=false for a global
// admin (no org_id claim) or when the claim is absent/malformed.
func OrgIDFromJWT(c *gin.Context) (int, bool) {
	claims, exists := c.Get(UserKey)
	if !exists {
		return 0, false
	}
	mapClaims, ok := claims.(jwt.MapClaims)
	if !ok {
		return 0, false
	}
	raw, present := mapClaims["org_id"]
	if !present || raw == nil {
		return 0, false
	}
	f, ok := raw.(float64)
	if !ok {
		return 0, false
	}
	return int(f), true
}

// RequireOrgParam guards routes shaped like /organizations/:param/... where the
// handler derives the target organization from the URL. Without it, any
// org-scoped admin passes RequireRole(admin) and then operates on an arbitrary
// tenant — minting their API keys, downloading their edge installer, pushing
// container images to their plant. A global admin is allowed through for any
// org; every other caller must match their own org_id.
func RequireOrgParam(param string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if IsGlobalAdmin(c) {
			c.Next()
			return
		}

		targetOrgID, err := strconv.Atoi(c.Param(param))
		if err != nil || targetOrgID <= 0 {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "invalid organization id"})
			return
		}

		callerOrgID, ok := OrgIDFromJWT(c)
		if !ok || callerOrgID != targetOrgID {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Forbidden: organization access denied"})
			return
		}

		c.Next()
	}
}
