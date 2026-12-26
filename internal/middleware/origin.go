package middleware

import (
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/pagecursor"
)

// SameOrigin tells whether the page a request comes from was served by the
// address the request is for: the browser then asks nobody's permission, and
// neither does OpenEdge. Whatever address the operators open it with (the IP
// of the server, its name on the plant's network, a VPN's) works without
// being written in ALLOWED_ORIGINS.
//
// A proxy in front of the server may leave the port out of Host: the port is
// compared only when Host has one. No session travels in a cookie, so a page
// of another port of the same server gains nothing by it.
func SameOrigin(origin, host string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	name, port := host, ""
	if h, p, err := net.SplitHostPort(host); err == nil {
		name, port = h, p
	}
	if !strings.EqualFold(u.Hostname(), strings.Trim(name, "[]")) {
		return false
	}
	if port == "" {
		return true
	}
	from := u.Port()
	if from == "" {
		from = "80"
		if u.Scheme == "https" {
			from = "443"
		}
	}
	return from == port
}

// OriginAllowed is the rule for the pages that may call the API: the ones the
// server serves itself, and the ones of ALLOWED_ORIGINS.
func OriginAllowed(allowed []string) func(r *http.Request) bool {
	list := make(map[string]struct{}, len(allowed))
	for _, o := range allowed {
		list[strings.TrimSuffix(strings.TrimSpace(o), "/")] = struct{}{}
	}
	_, all := list["*"]
	return func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true // not a browser, or a page of ours
		}
		if _, ok := list[origin]; ok || all {
			return true
		}
		return SameOrigin(origin, r.Host)
	}
}

// CORS answers the browsers that call the API from a page.
func CORS(allowed []string) gin.HandlerFunc {
	ok := OriginAllowed(allowed)
	return cors.New(cors.Config{
		AllowOriginWithContextFunc: func(c *gin.Context, _ string) bool { return ok(c.Request) },
		AllowMethods:               []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders:               []string{"Origin", "Content-Type", "Authorization", "X-Organization-ID"},
		// What a page of another address may read: the name of a file, how many
		// rows it or an answer has, and when to try again.
		ExposeHeaders:    []string{"Content-Length", "Content-Disposition", "Retry-After", "X-Rows", "X-Truncated", pagecursor.Header, pagecursor.TotalHeader},
		AllowCredentials: true,
		MaxAge:           12 * time.Hour,
	})
}
