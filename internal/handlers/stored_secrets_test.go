package handlers

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/bcrypt"

	"github.com/ralph/industrial-edge-middleware/internal/audit/record"
	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

const (
	testKey      = "0123456789abcdef0123456789abcdef"
	anotherKey   = "fedcba9876543210fedcba9876543210"
	testPassword = "Una-password-lunga-1"
)

// secretsFixture is an organization with mario (id 1), her administrator anna
// (id 2) and the administrator of another organization (id 3), and the
// routes, called as the user of X-Test-User.
func secretsFixture(t *testing.T) (*sql.DB, *auth.Service, func(user, method, path, body string) (int, map[string]any)) {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", testKey)
	conn := ssoTestDB(t)
	db.MigrateSSO(t.Context(), conn)
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`ALTER TABLE users ADD COLUMN last_totp_counter BIGINT`,
		`CREATE TABLE mfa_recovery_codes (id SERIAL PRIMARY KEY, user_id INT, code_hash TEXT, used_at TIMESTAMPTZ, created_at TIMESTAMPTZ DEFAULT NOW())`,
		`CREATE TABLE webhooks (id SERIAL PRIMARY KEY, org_id INT, url TEXT, secret TEXT, events TEXT[], enabled BOOL DEFAULT true,
			created_at TIMESTAMPTZ DEFAULT NOW(), last_triggered_at TIMESTAMPTZ, last_status_code INT, last_error TEXT)`,
		`CREATE TABLE user_invites (id SERIAL PRIMARY KEY, org_id INT, email TEXT, role TEXT, token TEXT, created_by INT,
			created_at TIMESTAMPTZ DEFAULT NOW(), expires_at TIMESTAMPTZ DEFAULT NOW() + INTERVAL '7 days', accepted_at TIMESTAMPTZ, accepted_by INT)`,
		`INSERT INTO users (username, password_hash, role, full_name, org_id) VALUES
			('mario', '` + string(hash) + `', 'user', 'Mario', 1), ('anna', 'x', 'admin', 'Anna', 1), ('altro', 'x', 'admin', 'Altro', 2)`,
	} {
		if _, err = conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	svc := auth.NewService(conn)
	authH, users := &AuthHandler{db: conn, service: svc}, NewUsersHandler(conn)
	hooks, invites := NewWebhooksHandler(conn), NewInvitesHandler(conn, nil)
	who := map[string]jwt.MapClaims{
		"mario": {"user_id": 1.0, "username": "mario", "role": "user", "org_id": 1.0},
		"anna":  {"user_id": 2.0, "username": "anna", "role": "admin", "org_id": 1.0},
		"altro": {"user_id": 3.0, "username": "altro", "role": "admin", "org_id": 2.0},
	}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if claims, ok := who[c.GetHeader("X-Test-User")]; ok {
			c.Set(middleware.UserKey, claims)
		}
	})
	r.POST("/mfa/setup", authH.MFASetup)
	r.POST("/mfa/enable", authH.MFAEnable)
	r.DELETE("/users/:id/mfa", users.ResetMFA)
	r.POST("/organizations/:id/webhooks", hooks.Create)
	r.POST("/organizations/:id/invites", invites.Create)
	r.POST("/accept-invite", invites.AcceptInvite)
	return conn, svc, func(user, method, path, body string) (int, map[string]any) {
		req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		req.Header.Set("X-Test-User", user)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
}

func oneValue(t *testing.T, conn *sql.DB, q string) string {
	t.Helper()
	var v sql.NullString
	if err := conn.QueryRowContext(t.Context(), q).Scan(&v); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return v.String
}

func totpNow(t *testing.T, secret string, steps int) string {
	t.Helper()
	code, err := totp.GenerateCode(secret, time.Now().Add(time.Duration(steps)*30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// Two-step verification from its setup to the phone that is lost, with its
// secret never in the clear in the database.
func TestTheSecondFactorFromSetupToReset(t *testing.T) {
	conn, svc, call := secretsFixture(t)
	_, out := call("mario", http.MethodPost, "/mfa/setup", "")
	secret, _ := out["secret"].(string)
	if stored := oneValue(t, conn, `SELECT totp_secret FROM users WHERE id = 1`); secret == "" || !crypto.Sealed(stored) {
		t.Fatalf("setup gave %q and stored %q", secret, stored)
	}
	code, out := call("mario", http.MethodPost, "/mfa/enable", `{"code":"`+totpNow(t, secret, 0)+`"}`)
	recovery, _ := out["recovery_codes"].([]any)
	if code != http.StatusOK || len(recovery) == 0 {
		t.Fatalf("enable: %d %v", code, out)
	}

	login := func() *models.LoginResponse {
		t.Helper()
		resp, err := svc.LoginWithMeta(t.Context(), models.LoginRequest{Username: "mario", Password: testPassword}, "192.0.2.1", "test")
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	second := func(with string) error {
		_, err := svc.CompleteMFALogin(t.Context(), login().MFAToken, with, "192.0.2.1", "test")
		return err
	}
	if err := second(totpNow(t, secret, 0)); err != nil {
		t.Errorf("the phone's code: %v", err)
	}
	// The key is another: the phone's code cannot be checked, a recovery code can.
	t.Setenv("ENCRYPTION_KEY", anotherKey)
	if err := second(totpNow(t, secret, 1)); err == nil {
		t.Error("a code was accepted with a secret that cannot be read")
	}
	if err := second(recovery[0].(string)); err != nil {
		t.Errorf("a recovery code: %v", err)
	}

	// The phone and the codes are lost.
	for who, want := range map[string]int{"mario": http.StatusForbidden, "altro": http.StatusNotFound} {
		if got, _ := call(who, http.MethodDelete, "/users/1/mfa", ""); got != want {
			t.Errorf("%s resets it: %d, want %d", who, got, want)
		}
	}
	if !login().MFARequired {
		t.Fatal("reset by who has no right to")
	}
	if got, body := call("anna", http.MethodDelete, "/users/1/mfa", ""); got != http.StatusOK {
		t.Fatalf("anna resets it: %d %v", got, body)
	}
	if resp := login(); resp.MFARequired || resp.Token == "" {
		t.Errorf("after the reset the password is enough: %+v", resp)
	}
	if left := oneValue(t, conn, `SELECT count(*) || ',' || (SELECT token_version FROM users WHERE id = 1) FROM mfa_recovery_codes`); left != "0,1" {
		t.Errorf("recovery codes left and token version: %s", left)
	}
	record.Flush(10 * time.Second) // the audit row is written in the background
	if n := oneValue(t, conn, `SELECT count(*) FROM audit_logs WHERE action = 'users.mfa_reset' AND username = 'anna' AND details->>'username' = 'mario'`); n != "1" {
		t.Errorf("%s entries in the audit log", n)
	}
}

func TestAWebhooksSecretAndAnInvitationsLink(t *testing.T) {
	conn, _, call := secretsFixture(t)
	code, out := call("anna", http.MethodPost, "/organizations/1/webhooks", `{"url":"https://192.0.2.10/hook","events":["alarm"]}`)
	stored := oneValue(t, conn, `SELECT secret FROM webhooks`)
	if plain, err := crypto.Open(stored); code != http.StatusCreated || err != nil || !crypto.Sealed(stored) || plain != out["secret"] {
		t.Errorf("webhook: %d, stored %q, opens as %q (%v)", code, stored, plain, err)
	}
	// Signed with anything else the receiver would refuse it: not sent, and said.
	t.Setenv("ENCRYPTION_KEY", anotherKey)
	deliverWithRetry(conn, 1, "https://192.0.2.10/hook", stored, []byte("{}"))
	if e := oneValue(t, conn, `SELECT last_error FROM webhooks`); !strings.Contains(e, "ENCRYPTION_KEY") {
		t.Errorf("last error: %q", e)
	}

	code, out = call("anna", http.MethodPost, "/organizations/1/invites", `{"email":"nuovo@example.com","role":"user"}`)
	token, _ := out["token"].(string)
	stored = oneValue(t, conn, `SELECT token FROM user_invites`)
	if code != http.StatusCreated || token == "" || strings.Contains(stored, token) || !strings.HasPrefix(stored, "sha256:") {
		t.Fatalf("invitation: %d, link %q, stored %q", code, token, stored)
	}
	// What a copy of the database holds opens nothing.
	accept := func(with string) int {
		got, _ := call("", http.MethodPost, "/accept-invite", `{"token":"`+with+`","username":"nuovo","password":"`+testPassword+`"}`)
		return got
	}
	if got := accept(stored); got != http.StatusBadRequest {
		t.Errorf("the stored digest: %d", got)
	}
	if got := accept(token); got != http.StatusOK && got != http.StatusCreated {
		t.Errorf("the link: %d", got)
	}
	if got := accept(token); got != http.StatusBadRequest {
		t.Errorf("the link, twice: %d", got)
	}
}
