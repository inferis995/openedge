package audit

import (
	"database/sql"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// loggedKey marks a request whose handler wrote its own audit record.
const loggedKey = "audit.logged"

// Skip marks a request that is not worth a record: a page asking for progress,
// a piece of an upload.
func Skip(c *gin.Context) { c.Set(loggedKey, true) }

// Changes is a middleware, mounted once on the router, that leaves an audit
// record for every change made through the API by a signed-in user (every
// successful POST, PUT, PATCH and DELETE: users and permissions, tags,
// alarms, recipes, modules, settings…) and for every export (a GET of a
// route that exports or downloads data), unless the handler recorded the
// action itself with Log. The record names the route and its parameters,
// never the body: a body can carry a password.
//
// Requests without a user (sign-in, the edge boxes' API keys, public
// links) are left to their own handlers.
func Changes(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if db == nil {
			return
		}
		if _, done := c.Get(loggedKey); done {
			return
		}
		status := c.Writer.Status()
		if status >= http.StatusBadRequest {
			return
		}
		route := c.FullPath()
		action, ok := ChangeAction(c.Request.Method, route)
		if !ok {
			return
		}
		if uid, _ := actor(c); uid == 0 {
			return
		}
		details := map[string]interface{}{"method": c.Request.Method, "route": route, "status": status}
		if len(c.Params) > 0 {
			params := map[string]string{}
			for _, p := range c.Params {
				params[p.Key] = p.Value
			}
			details["params"] = params
		}
		if q := c.Request.URL.RawQuery; q != "" && len(q) <= 500 {
			details["query"] = q
		}
		Log(c, db, Entry{Action: action, Success: true, Details: details})
	}
}

// exportWords mark a GET route that hands data out.
var exportWords = []string{"export", "download", ".csv", ".xlsx", ".pdf", "/files/", "backup", "validation-pack"}

// ChangeAction names the audit action of a request: "tags.update" for a
// PUT /api/tags/:id, "history.export" for a GET /api/history/export. ok is
// false for what is not recorded (other GETs, routes outside /api).
func ChangeAction(method, route string) (string, bool) {
	if !strings.HasPrefix(route, "/api/") {
		return "", false
	}
	var parts []string
	for _, seg := range strings.Split(strings.TrimPrefix(route, "/api/"), "/") {
		if seg == "" || strings.HasPrefix(seg, ":") || strings.HasPrefix(seg, "*") {
			continue
		}
		parts = append(parts, seg)
	}
	if len(parts) == 0 {
		return "", false
	}
	verb := ""
	switch method {
	case http.MethodPost:
		verb = "create"
	case http.MethodPut, http.MethodPatch:
		verb = "update"
	case http.MethodDelete:
		verb = "delete"
	case http.MethodGet:
		lower := strings.ToLower(route)
		for _, w := range exportWords {
			if strings.Contains(lower, w) {
				verb = "export"
				break
			}
		}
		if verb == "" {
			return "", false
		}
	default:
		return "", false
	}
	resource := strings.Join(parts, ".")
	// The column holds 50 characters.
	if max := 50 - len(verb) - 1; len(resource) > max {
		resource = resource[:max]
	}
	return resource + "." + verb, true
}
