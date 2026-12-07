package esign

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// ClientHeader names the client making a request. The MCP server sends
// "mcp" on every call: such a request can never sign.
const ClientHeader = "X-OpenEdge-Client"

const inputKey = "esign.input"

// maxPeek is the largest body Capture looks into.
const maxPeek = 1 << 20

// Capture takes the "signature" object out of a JSON request body, for
// Gate to find, and puts the body back for the handler. Mounted once on the
// router: any action can then require a signature without its handler
// knowing the field.
func Capture() gin.HandlerFunc {
	return func(c *gin.Context) {
		r := c.Request
		if r.Body == nil || (r.Method != http.MethodPost && r.Method != http.MethodPut && r.Method != http.MethodPatch) ||
			!strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || r.ContentLength > maxPeek {
			c.Next()
			return
		}
		orig := r.Body
		raw, err := io.ReadAll(io.LimitReader(orig, maxPeek+1))
		// The handler reads the whole body again: what was read, then
		// whatever a body without a length still had.
		r.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(raw), orig), orig}
		if err != nil || len(raw) > maxPeek || !bytes.Contains(raw, []byte(`"signature"`)) {
			c.Next()
			return
		}
		var probe struct {
			Signature *Input `json:"signature"`
		}
		if json.Unmarshal(raw, &probe) == nil && probe.Signature != nil {
			c.Set(inputKey, probe.Signature)
		}
		c.Next()
	}
}

// Interactive reports whether a request comes from a person's own session:
// not the MCP server, not an API key, not a token delegated through OAuth.
func Interactive(c *gin.Context) bool {
	if strings.EqualFold(strings.TrimSpace(c.GetHeader(ClientHeader)), "mcp") || c.GetHeader("X-API-Key") != "" {
		return false
	}
	if _, ok := c.Get(middleware.APIKeyContextKey); ok {
		return false
	}
	v, ok := c.Get(middleware.UserKey)
	if !ok {
		return false
	}
	claims, ok := v.(jwt.MapClaims)
	if !ok {
		return false
	}
	if _, delegated := claims["scope"]; delegated {
		return false
	}
	return true
}

func signerOf(c *gin.Context) Signer {
	s := Signer{IP: c.ClientIP(), UserAgent: c.Request.UserAgent(), Interactive: Interactive(c)}
	if v, ok := c.Get(middleware.UserKey); ok {
		if claims, ok := v.(jwt.MapClaims); ok {
			if f, ok := claims["user_id"].(float64); ok {
				s.UserID = int(f)
			}
			s.Username, _ = claims["username"].(string)
		}
	}
	return s
}

// SignatureKey is where Gate leaves the signature it made.
const SignatureKey = "esign.signature"

// Gate is called by a handler before an action that may need a signature.
// When the organization requires one for it, Gate signs with what the
// request carries, or answers the request itself (428 when nothing was
// given, 400/403 when the signature was refused) and returns false. It
// returns true, and the signature (nil when none was needed), when the
// action may go on.
func (s *Service) Gate(c *gin.Context, org int, t *Target) (*Signature, bool) {
	if s == nil {
		return nil, true
	}
	st, needed := s.Needed(c.Request.Context(), org, t.Action, t.TagID)
	if !needed {
		return nil, true
	}
	return s.signWith(c, org, t, &st)
}

// SignExplicit signs a record a person asked to sign (an approval, an
// access review): a signature is needed whatever the settings say.
func (s *Service) SignExplicit(c *gin.Context, org int, t *Target) (*Signature, bool) {
	st, err := s.SettingFor(c.Request.Context(), org, t.Action)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return nil, false
	}
	return s.signWith(c, org, t, &st)
}

func (s *Service) signWith(c *gin.Context, org int, t *Target, st *Setting) (*Signature, bool) {
	ctx := c.Request.Context()
	v, given := c.Get(inputKey)
	in, _ := v.(*Input)
	if !given || in == nil {
		def, _ := Action(t.Action)
		var mfa bool
		who := signerOf(c)
		_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(totp_enabled, false) FROM users WHERE id = $1`, who.UserID).Scan(&mfa)
		c.AbortWithStatusJSON(http.StatusPreconditionRequired, gin.H{
			"error":       "this action requires an electronic signature: re-enter your password" + map[bool]string{true: " and MFA code", false: ""}[mfa],
			"code":        CodeRequired,
			"action":      t.Action,
			"action_name": map[string]string{"it": def.NameIt, "en": def.NameEn},
			"record_type": t.RecordType,
			"record_id":   t.RecordID,
			"record_hash": RecordHash(t.Content),
			"meanings":    st.Meanings,
			"two_person":  st.TwoPerson,
			"mfa":         mfa,
			"interactive": who.Interactive,
		})
		return nil, false
	}
	sig, refusal, err := s.Sign(ctx, org, signerOf(c), t, in)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "the signature could not be recorded"})
		return nil, false
	}
	if refusal != nil {
		c.AbortWithStatusJSON(refusal.Status, gin.H{"error": refusal.Message, "code": refusal.Code, "action": t.Action})
		return nil, false
	}
	c.Set(SignatureKey, sig)
	return sig, true
}

// WriteNeedsSignature reports whether a write to a tag needs a signature
// for its organization: a write that arrives where no person can sign
// (MQTT, a rule, the namespace, i3X) is then refused.
func (s *Service) WriteNeedsSignature(ctx context.Context, org, tagID int) bool {
	if s == nil {
		return false
	}
	_, needed := s.Needed(ctx, org, ActionTagWrite, tagID)
	return needed
}

// ---- account policy hooks --------------------------------------------------

// sessions is the idle tracking of the account policy.
var sessions Sessions

// SessionCheck is middleware.SessionCheck for the account policy: a
// session of an organization with the esignature module and a policy that
// asks for it ends when idle too long or older than the re-authentication
// interval.
func (s *Service) SessionCheck(c *gin.Context, claims jwt.MapClaims) (string, bool) {
	orgF, ok := claims["org_id"].(float64)
	if !ok || orgF <= 0 || !Interactive(c) {
		return "", true
	}
	org := int(orgF)
	ctx := c.Request.Context()
	p := CachedPolicy(ctx, s.DB, org)
	if p.SessionIdleMinutes == 0 && p.ReauthIntervalMinutes == 0 {
		return "", true
	}
	if !modules.Enabled(ctx, s.DB, org, modules.ESignature) {
		return "", true
	}
	now := time.Now()
	var iat time.Time
	if f, ok := claims["iat"].(float64); ok {
		iat = time.Unix(int64(f), 0)
	}
	tok := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
	sum := sha256.Sum256([]byte(tok))
	last := sessions.Touch(hex.EncodeToString(sum[:16]), now)
	if v := SessionVerdict(&p, iat, last, now); v != "" {
		return v, false
	}
	return "", true
}

// InstallPolicyHooks makes the auth package apply the organizations'
// account policies: password rules and maximum age.
func (s *Service) InstallPolicyHooks() {
	auth.PasswordPolicy = func(ctx context.Context, org int, pw string) error {
		if !modules.Enabled(ctx, s.DB, org, modules.ESignature) {
			return nil
		}
		p, err := GetPolicy(ctx, s.DB, org)
		if err != nil {
			// Unreadable policy: the default one, never none.
			p = DefaultPolicy()
		}
		return CheckPassword(&p, pw)
	}
	auth.PasswordExpired = func(ctx context.Context, userID int) bool {
		var org *int
		var changed *time.Time
		var created time.Time
		if s.DB.QueryRowContext(ctx, `SELECT org_id, password_changed_at, created_at FROM users WHERE id = $1`, userID).
			Scan(&org, &changed, &created) != nil || org == nil {
			return false
		}
		if !modules.Enabled(ctx, s.DB, *org, modules.ESignature) {
			return false
		}
		p, err := GetPolicy(ctx, s.DB, *org)
		if err != nil || p.PasswordMaxAgeDays == 0 {
			return false
		}
		since := created
		if changed != nil {
			since = *changed
		}
		return time.Since(since) > time.Duration(p.PasswordMaxAgeDays)*24*time.Hour
	}
	middleware.SessionCheck = s.SessionCheck
}
