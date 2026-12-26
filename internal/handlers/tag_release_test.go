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

	"github.com/ralph/industrial-edge-middleware/internal/audit/record"
	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// sentCommands keeps what a handler publishes.
type sentCommands []string

func (s *sentCommands) Publish(topic string, payload interface{}) error {
	*s = append(*s, topic)
	return nil
}

func (s *sentCommands) PublishWithQoS(topic string, payload interface{}, _ byte, _ bool) error {
	return s.Publish(topic, payload)
}

// Giving back a command is signed like the setpoint it undoes: without a
// signature nothing reaches the driver, and the MCP server cannot give one.
func TestAReleaseIsSignedLikeAWrite(t *testing.T) {
	conn := compliancetest.Open(t, compliancetest.Options{Before: []string{
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS token_version INT DEFAULT 0`,
		`ALTER TABLE gateways ADD COLUMN driver_type TEXT, ADD COLUMN connection_config JSONB`,
		`ALTER TABLE tags ADD COLUMN data_type TEXT DEFAULT 'REAL'`,
		`UPDATE gateways SET driver_type = 'BACNET_IP', connection_config = '{"writes_enabled":true}'`,
		`UPDATE tags SET code = '1001/AV:' || id`,
	}})
	was := Signatures
	Signatures = &esign.Service{DB: conn, Auth: auth.NewService(conn)}
	t.Cleanup(func() { Signatures = was })

	var sent sentCommands
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(esign.Capture())
	router.POST("/api/tags/:id/release", middleware.RequireAuth, middleware.OrganizationContext(), NewTagsHandler(conn, &sent, nil).Release)
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"user_id": 1, "username": "alice", "role": "admin", "org_id": 1,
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
		if w.Code != code || !strings.Contains(w.Body.String(), part) || len(sent) != commands {
			t.Errorf("tag %s: %d %s, %d commands sent; want %d with %q and %d", tag, w.Code, w.Body, len(sent), code, part, commands)
		}
	}

	release("1", "", gin.H{}, http.StatusOK, "Release sent", 1)

	st, err := Signatures.SettingFor(context.Background(), 1, esign.ActionTagWrite)
	if err != nil {
		t.Fatal(err)
	}
	st.Required, st.TagIDs = true, []int{1}
	if err := Signatures.SaveSetting(context.Background(), 1, &st, "test"); err != nil {
		t.Fatal(err)
	}
	signed := gin.H{"signature": gin.H{"password": compliancetest.Password, "meaning": esign.MeaningPerformed}}
	release("2", "", gin.H{}, http.StatusOK, "Release sent", 2)
	release("1", "", gin.H{}, http.StatusPreconditionRequired, esign.CodeRequired, 2)
	release("1", "mcp", signed, http.StatusForbidden, esign.CodeNotInteractive, 2)
	release("1", "", signed, http.StatusOK, "Release sent", 3)

	record.Flush(10 * time.Second) // the audit row is written in the background
	var kept int
	if err := conn.QueryRowContext(context.Background(), `SELECT count(*) FROM audit_logs
		WHERE action = 'tag.release' AND success AND (details->>'signature_id')::bigint > 0`).Scan(&kept); err != nil || kept != 1 {
		t.Errorf("releases audited with their signature: %d %v, want 1", kept, err)
	}
}
