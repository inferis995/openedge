package esign_test

import (
	"bytes"
	"context"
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

	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/chain"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// router is an action that may need a signature, as a handler would ask:
// POST /act/:user signs as that user an action on recipe 1 (authored by
// alice); POST /approve/:user approves it explicitly.
func router(s *esign.Service) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(esign.Capture())
	as := func(c *gin.Context) {
		uid := map[string]float64{"alice": 1, "bob": 2, "eve": 3}[c.Param("user")]
		claims := jwt.MapClaims{"user_id": uid, "username": c.Param("user"), "role": "user", "org_id": float64(1)}
		if c.GetHeader("X-Delegated") != "" {
			claims["scope"] = "openedge:write"
		}
		c.Set(middleware.UserKey, claims)
		c.Set(middleware.ContextKeyOrganizationID, 1)
	}
	target := func() *esign.Target {
		return &esign.Target{Action: esign.ActionRecipeLoad, RecordType: "recipe", RecordID: "1",
			Content: map[string]interface{}{"recipe": 1, "values": []string{"5"}}, AuthorID: 1}
	}
	r.POST("/act/:user", as, func(c *gin.Context) {
		var body map[string]interface{}
		_ = c.ShouldBindJSON(&body) // the handler still reads its own body
		sig, ok := s.Gate(c, 1, target())
		if !ok {
			return
		}
		c.JSON(http.StatusOK, gin.H{"signature": sig, "body_value": body["value"]})
	})
	r.POST("/approve/:user", as, func(c *gin.Context) {
		t := target()
		t.Action = esign.ActionRecordApprove
		sig, ok := s.SignExplicit(c, 1, t)
		if !ok {
			return
		}
		c.JSON(http.StatusCreated, sig)
	})
	return r
}

func call(t *testing.T, r *gin.Engine, path string, body map[string]interface{}, hdr ...string) (int, map[string]interface{}) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var out map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func sig(pw, code, meaning string) map[string]interface{} {
	return map[string]interface{}{"value": 42, "signature": map[string]interface{}{"password": pw, "totp": code, "meaning": meaning, "reason": "lotto 7"}}
}

func setup(t *testing.T) (*sql.DB, *esign.Service, *gin.Engine) {
	db := compliancetest.Open(t, compliancetest.Options{})
	s := &esign.Service{DB: db, Auth: auth.NewService(db)}
	st := esign.Setting{Action: esign.ActionRecipeLoad, Required: true, TwoPerson: true}
	if err := s.SaveSetting(context.Background(), 1, &st, "test"); err != nil {
		t.Fatal(err)
	}
	return db, s, router(s)
}

func TestSignatureFlowThroughTheGate(t *testing.T) { //nolint:gocyclo // one scenario, checked step by step
	db, s, r := setup(t)
	ctx := context.Background()

	code, out := call(t, r, "/act/bob", map[string]interface{}{"value": 42})
	if code != http.StatusPreconditionRequired || out["code"] != esign.CodeRequired || out["mfa"] != false {
		t.Fatalf("no signature: %d %v", code, out)
	}
	code, out = call(t, r, "/act/bob", sig("wrong", "", "performed"))
	if code != http.StatusForbidden || out["code"] != esign.CodeReauth {
		t.Fatalf("wrong password: %d %v", code, out)
	}
	var failed int
	_ = db.QueryRowContext(ctx, `SELECT failed_login_count FROM users WHERE id = 2`).Scan(&failed)
	if failed != 1 {
		t.Fatalf("the failure counts towards the lockout: %d", failed)
	}
	code, out = call(t, r, "/act/bob", sig(compliancetest.Password, "", "approved-ish"))
	if code != http.StatusBadRequest || out["code"] != esign.CodeMeaning {
		t.Fatalf("wrong meaning: %d %v", code, out)
	}
	code, out = call(t, r, "/act/alice", sig(compliancetest.Password, "", "performed"))
	if code != http.StatusForbidden || out["code"] != esign.CodeTwoPerson {
		t.Fatalf("the author: %d %v", code, out)
	}
	code, out = call(t, r, "/act/bob", sig(compliancetest.Password, "", "performed"), esign.ClientHeader, "mcp")
	if code != http.StatusForbidden || out["code"] != esign.CodeNotInteractive {
		t.Fatalf("the MCP server: %d %v", code, out)
	}
	code, out = call(t, r, "/act/bob", sig(compliancetest.Password, "", "performed"), "X-Delegated", "1")
	if code != http.StatusForbidden || out["code"] != esign.CodeNotInteractive {
		t.Fatalf("a delegated token: %d %v", code, out)
	}

	code, out = call(t, r, "/act/bob", sig(compliancetest.Password, "", "performed"))
	if code != http.StatusOK || out["body_value"] != float64(42) {
		t.Fatalf("signed: %d %v", code, out)
	}
	g := out["signature"].(map[string]interface{})
	if g["printed_name"] != "Bob Bianchi" || g["meaning"] != "performed" || g["time_zone"] != "Europe/Rome" ||
		!strings.Contains(g["local_time"].(string), "+01:00") && !strings.Contains(g["local_time"].(string), "+02:00") {
		t.Fatalf("signature manifest: %v", g)
	}
	_ = db.QueryRowContext(ctx, `SELECT failed_login_count FROM users WHERE id = 2`).Scan(&failed)
	if failed != 0 {
		t.Fatal("a signature clears the failures")
	}
	list, err := s.List(ctx, 1, esign.ListFilter{RecordType: "recipe", RecordID: "1"})
	if err != nil || len(list) != 1 || list[0].Reason != "lotto 7" || list[0].RecordHash != esign.RecordHash(map[string]interface{}{"recipe": 1, "values": []string{"5"}}) {
		t.Fatalf("stored: %+v %v", list, err)
	}
	if other, _ := s.List(ctx, 2, esign.ListFilter{}); len(other) != 0 {
		t.Fatal("another organization sees our signatures")
	}
	// The signature is in the audit trail, chained.
	recs, _ := chain.List(ctx, db, 1, &chain.Filter{Action: "esign.sign"})
	if len(recs) != 1 || !strings.Contains(string(recs[0].Details), `"meaning": "performed"`) {
		t.Fatalf("audit: %+v", recs)
	}
	if res, err := chain.VerifyOrg(ctx, db, 1, "test"); err != nil || !res.OK {
		t.Fatalf("chain: %+v %v", res, err)
	}
	// Explicit approval: two-person rule by default for record.approve.
	code, out = call(t, r, "/approve/alice", sig(compliancetest.Password, "", "approved"))
	if code != http.StatusForbidden || out["code"] != esign.CodeTwoPerson {
		t.Fatalf("self-approval: %d %v", code, out)
	}
	if code, out = call(t, r, "/approve/bob", sig(compliancetest.Password, "", "approved")); code != http.StatusCreated {
		t.Fatalf("approval by another: %d %v", code, out)
	}

	// The module switched off: nothing is required any more.
	compliancetest.Exec(t, db, `INSERT INTO organization_modules VALUES (1, 'esignature', false)`)
	if code, out = call(t, r, "/act/bob", map[string]interface{}{"value": 1}); code != http.StatusOK || out["signature"] != nil {
		t.Fatalf("module off: %d %v", code, out)
	}
}

// With MFA the code is part of the signature; a code is used once.
func TestSignatureNeedsTheMFACode(t *testing.T) {
	db, _, r := setup(t)
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "test", AccountName: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	compliancetest.Exec(t, db, `UPDATE users SET totp_enabled = true, totp_secret = '`+key.Secret()+`' WHERE id = 2`)
	code, out := call(t, r, "/act/bob", map[string]interface{}{})
	if code != http.StatusPreconditionRequired || out["mfa"] != true {
		t.Fatalf("428 says MFA: %d %v", code, out)
	}
	code, out = call(t, r, "/act/bob", sig(compliancetest.Password, "", "performed"))
	if code != http.StatusForbidden || out["code"] != esign.CodeMFARequired {
		t.Fatalf("no code: %d %v", code, out)
	}
	code, out = call(t, r, "/act/bob", sig(compliancetest.Password, "000000", "performed"))
	if code != http.StatusForbidden || out["code"] != esign.CodeReauth {
		t.Fatalf("wrong code: %d %v", code, out)
	}
	now, _ := totp.GenerateCode(key.Secret(), time.Now())
	if code, out = call(t, r, "/act/bob", sig(compliancetest.Password, now, "performed")); code != http.StatusOK {
		t.Fatalf("with the code: %d %v", code, out)
	}
	if out["signature"].(map[string]interface{})["mfa"] != true {
		t.Fatal("the signature records that MFA was checked")
	}
	if code, out = call(t, r, "/act/bob", sig(compliancetest.Password, now, "performed")); code != http.StatusForbidden {
		t.Fatalf("the same code twice: %d %v", code, out)
	}
	// A shared account cannot sign.
	compliancetest.Exec(t, db, `UPDATE users SET shared_account = true, totp_enabled = false WHERE id = 2`)
	if code, out = call(t, r, "/act/bob", sig(compliancetest.Password, "", "performed")); code != http.StatusForbidden || out["code"] != esign.CodeSharedAccount {
		t.Fatalf("shared account: %d %v", code, out)
	}
}

// Access reviews: a snapshot of the organization's users, due ones found.
func TestAccessReview(t *testing.T) {
	db := compliancetest.Open(t, compliancetest.Options{})
	ctx := context.Background()
	due, err := esign.ReviewsDue(ctx, db, nil)
	if err != nil || len(due) != 2 {
		t.Fatalf("due: %v %v", due, err)
	}
	r, err := esign.CreateReview(ctx, db, 1, 14)
	if err != nil || len(r.Snapshot) != 2 || r.Snapshot[0].Username != "alice" {
		t.Fatalf("review: %+v %v", r, err)
	}
	if due, _ = esign.ReviewsDue(ctx, db, map[int]bool{2: true}); len(due) != 0 {
		t.Fatalf("an open review is not due again: %v", due)
	}
	if err := esign.CompleteReview(ctx, db, 2, r.ID, 1, "eve", ""); err == nil {
		t.Fatal("another organization completed our review")
	}
	if err := esign.CompleteReview(ctx, db, 1, r.ID, 1, "alice", "ok"); err != nil {
		t.Fatal(err)
	}
	if err := esign.CompleteReview(ctx, db, 1, r.ID, 1, "alice", "ok"); err == nil {
		t.Fatal("completed twice")
	}
}
