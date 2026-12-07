package esign

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// Capture finds the signature and leaves the body whole for the handler,
// whatever its size, with or without a length.
func TestCaptureKeepsTheBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Capture())
	var got *Input
	var n int
	r.POST("/x", func(c *gin.Context) {
		b, _ := io.ReadAll(c.Request.Body)
		n = len(b)
		got = nil
		if v, ok := c.Get(inputKey); ok {
			got, _ = v.(*Input)
		}
	})
	send := func(body string, length bool) {
		t.Helper()
		var rd io.Reader = strings.NewReader(body)
		if !length {
			rd = io.MultiReader(rd) // no length known: chunked
		}
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/x", rd)
		if !length {
			req.ContentLength = -1
		}
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(httptest.NewRecorder(), req)
	}
	send(`{"value":1,"signature":{"password":"p","meaning":"approved"}}`, true)
	if got == nil || got.Password != "p" || got.Meaning != "approved" || n != len(`{"value":1,"signature":{"password":"p","meaning":"approved"}}`) {
		t.Fatalf("captured %+v, body %d", got, n)
	}
	big := `{"value":"` + strings.Repeat("x", 3<<20) + `","signature":{}}`
	send(big, false)
	if n != len(big) {
		t.Fatalf("a large body without a length: %d of %d bytes", n, len(big))
	}
	send(`{"value":2}`, true)
	if got != nil || n != 11 {
		t.Fatalf("no signature: %+v %d", got, n)
	}
}

// A person's session is interactive; the MCP server, an API key and a
// delegated token are not.
func TestInteractive(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mk := func(claims jwt.MapClaims, hdr ...string) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", bytes.NewReader(nil))
		for i := 0; i+1 < len(hdr); i += 2 {
			c.Request.Header.Set(hdr[i], hdr[i+1])
		}
		if claims != nil {
			c.Set(middleware.UserKey, claims)
		}
		return c
	}
	person := jwt.MapClaims{"user_id": float64(2)}
	if !Interactive(mk(person)) {
		t.Error("a session")
	}
	for name, c := range map[string]*gin.Context{
		"mcp":       mk(person, ClientHeader, "mcp"),
		"MCP":       mk(person, ClientHeader, " MCP "),
		"api key":   mk(person, "X-API-Key", "oe_x_y"),
		"delegated": mk(jwt.MapClaims{"user_id": float64(2), "scope": "openedge:write"}),
		"nobody":    mk(nil),
	} {
		if Interactive(c) {
			t.Errorf("%s counted as interactive", name)
		}
	}
}
