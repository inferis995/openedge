package middleware

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSameOrigin(t *testing.T) {
	for _, tc := range []struct {
		origin, host string
		want         bool
	}{
		{"http://192.168.1.50:3000", "192.168.1.50:3000", true},
		{"http://192.168.1.50:3000", "192.168.1.50", true}, // a proxy that leaves the port out
		{"https://scada.plant.local", "scada.plant.local", true},
		{"https://scada.plant.local", "SCADA.plant.local:443", true},
		{"http://scada.plant.local", "scada.plant.local:80", true},
		{"http://[fd00::5]:3000", "[fd00::5]:3000", true},
		{"http://[fd00::5]:3000", "[fd00::5]", true},

		{"http://192.168.1.50:9999", "192.168.1.50:3000", false},
		{"http://scada.plant.local", "scada.plant.local:3000", false},
		{"https://evil.example", "scada.plant.local", false},
		{"https://scada.plant.local.evil.example", "scada.plant.local", false},
		{"https://evil.example/scada.plant.local", "scada.plant.local", false},
		{"https://scada.plant.local@evil.example", "scada.plant.local", false},
		{"null", "scada.plant.local", false},
		{"file://", "", false},
		{"http://", "", false},
		{"chrome-extension://scada.plant.local", "scada.plant.local", false},
	} {
		if got := SameOrigin(tc.origin, tc.host); got != tc.want {
			t.Errorf("SameOrigin(%q, %q) = %v, want %v", tc.origin, tc.host, got, tc.want)
		}
	}
}

// The first thing a customer does after installing: opening the server from
// another computer. With the default settings the sign-in answered 403.
func TestThePagesOfThisServerMayCallIt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(CORS([]string{"http://localhost:3000", " https://portal.example.com/ "}))
	r.POST("/api/auth/login", func(c *gin.Context) { c.Status(http.StatusOK) })

	call := func(method, origin, host string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, "/api/auth/login", nil)
		req.Host = host
		if origin != "" {
			req.Header.Set("Origin", origin)
			req.Header.Set("Access-Control-Request-Method", "POST")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	for _, tc := range []struct {
		name, origin, host string
		want               int
	}{
		{"opened with the server's address", "http://192.168.1.50:3000", "192.168.1.50:3000", 200},
		{"behind a proxy that leaves the port out", "http://192.168.1.50:3000", "192.168.1.50", 200},
		{"behind HTTPS", "https://scada.plant.local", "scada.plant.local", 200},
		{"a page in the list", "https://portal.example.com", "scada.plant.local", 200},
		{"not a browser", "", "192.168.1.50:3000", 200},
		{"somebody else's page", "https://evil.example", "192.168.1.50:3000", 403},
	} {
		if got := call(http.MethodPost, tc.origin, tc.host); got.Code != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got.Code, tc.want)
		}
	}
	w := call(http.MethodOptions, "https://portal.example.com", "scada.plant.local")
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != "https://portal.example.com" {
		t.Errorf("preflight of a page in the list: %d %v", w.Code, w.Header())
	}
	// The page that exports the history takes from these the file's name, its
	// rows, and when to ask again.
	exposed := call(http.MethodPost, "https://portal.example.com", "scada.plant.local").Header().Get("Access-Control-Expose-Headers")
	for _, name := range []string{"Content-Disposition", "X-Rows", "X-Truncated", "Retry-After", "X-Next-Cursor"} {
		if !slices.Contains(strings.Split(exposed, ","), name) {
			t.Errorf("a page of another address cannot read %s: %s", name, exposed)
		}
	}
	if w := call(http.MethodOptions, "https://evil.example", "scada.plant.local"); w.Code != http.StatusForbidden || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("preflight of somebody else's page: %d %v", w.Code, w.Header())
	}
}
