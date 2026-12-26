package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/ralph/industrial-edge-middleware/internal/audit/record"
	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// Giving back a command is signed like the setpoint it undoes: without a
// signature nothing reaches the driver, and the MCP server cannot give one.
func TestAReleaseIsSignedLikeAWrite(t *testing.T) {
	conn := plantDB(t)
	hash, err := bcrypt.GenerateFromPassword([]byte(compliancetest.Password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = conn.ExecContext(t.Context(), `UPDATE gateways SET driver_type = 'BACNET_IP', connection_config = '{"writes_enabled":true}' WHERE id = 101`); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.ExecContext(t.Context(), `INSERT INTO users (id, username, password_hash, role, org_id) VALUES (1001, 'alice', $1, 'admin', 101)`, string(hash)); err != nil {
		t.Fatal(err)
	}
	addTag(t, conn, 1, 101, "Setpoint", "1001/AV:1", "REAL", ``)
	addTag(t, conn, 2, 101, "Other", "1001/AV:2", "REAL", ``)
	dev := &device{answer: holds}
	was := Signatures
	Signatures = &esign.Service{DB: conn, Auth: auth.NewService(conn)}
	t.Cleanup(func() { Signatures = was })

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(esign.Capture())
	router.POST("/api/tags/:id/release", middleware.RequireAuth, middleware.OrganizationContext(), NewTagsHandler(conn, nil, nil, NewWriter(conn, dev)).Release)
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"user_id": 1001, "username": "alice", "role": "admin", "org_id": 101,
		"exp": time.Now().Add(time.Hour).Unix()}).SignedString(auth.SecretKey)
	if err != nil {
		t.Fatal(err)
	}
	release := func(tag, client string, body gin.H, code int, part string, commands int) {
		t.Helper()
		raw, _ := json.Marshal(body)
		r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/tags/"+tag+"/release", strings.NewReader(string(raw)))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(esign.ClientHeader, client)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != code || !strings.Contains(w.Body.String(), part) || len(dev.commands()) != commands {
			t.Errorf("tag %s: %d %s, %d commands sent; want %d with %q and %d", tag, w.Code, w.Body, len(dev.commands()), code, part, commands)
		}
	}

	release("1", "", gin.H{}, http.StatusOK, `"confirmed":true`, 1)

	st, err := Signatures.SettingFor(context.Background(), 101, esign.ActionTagWrite)
	if err != nil {
		t.Fatal(err)
	}
	st.Required, st.TagIDs = true, []int{1}
	if err := Signatures.SaveSetting(context.Background(), 101, &st, "test"); err != nil {
		t.Fatal(err)
	}
	signed := gin.H{"signature": gin.H{"password": compliancetest.Password, "meaning": esign.MeaningPerformed}}
	release("2", "", gin.H{}, http.StatusOK, `"confirmed":true`, 2)
	release("1", "", gin.H{}, http.StatusPreconditionRequired, esign.CodeRequired, 2)
	release("1", "mcp", signed, http.StatusForbidden, esign.CodeNotInteractive, 2)
	release("1", "", signed, http.StatusOK, `"confirmed":true`, 3)

	record.Flush(10 * time.Second) // the audit row is written in the background
	var kept int
	if err := conn.QueryRowContext(context.Background(), `SELECT count(*) FROM audit_logs
		WHERE action = 'tag.release' AND success AND (details->>'signature_id')::bigint > 0`).Scan(&kept); err != nil || kept != 1 {
		t.Errorf("releases audited with their signature: %d %v, want 1", kept, err)
	}
}
