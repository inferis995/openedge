// Package audit provides a single Insert helper used across handlers to
// record operator-significant actions (tag writes, recipe loads,
// destructive admin operations). The schema is owned by the migration
// in internal/db; this package never DDLs.
//
// Why a dedicated package: the auth service already owns the
// login/logout half, but it's wrapped in a Service struct with its own
// dependencies. Handlers for tag writes / recipes / etc. don't need
// any of that — they just need a one-line "log this action with these
// fields" call that doesn't block the HTTP path.
package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// Entry is the wire shape an audit caller fills in. ipAddress and
// userAgent are pulled from the gin.Context automatically by Log() to
// keep call sites short; the caller only carries the domain fields.
type Entry struct {
	Action  string                 // free-text verb, e.g. "tag.write", "recipe.load"
	Success bool
	Details map[string]interface{} // serialised to jsonb in audit_logs.details
}

// Log inserts an audit_logs row, taking the actor + request metadata
// from the gin.Context. Non-blocking — runs in a goroutine; failures
// are logged centrally but never propagate to the caller (a failing
// audit insert must not undo a successful tag write).
func Log(c *gin.Context, db *sql.DB, e Entry) {
	if db == nil {
		return
	}
	c.Set(loggedKey, true)
	uid, uname := actor(c)
	ip := c.ClientIP()
	if ip == "" {
		ip = "0.0.0.0"
	}
	ua := c.Request.UserAgent()
	var details []byte
	if len(e.Details) > 0 {
		details, _ = json.Marshal(e.Details)
	}
	// The organization the action was taken in: the request's (a global
	// admin acting inside an organization names it in the header). Without
	// one the database works it out (the details' org_id, the user's).
	var orgArg interface{}
	if org := actionOrg(c); org > 0 {
		orgArg = org
	}

	go func() {
		var userIDArg interface{}
		if uid > 0 {
			userIDArg = uid
		}
		_, err := db.Exec(`
			INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success, org_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			userIDArg, uname, e.Action, ip, ua, details, e.Success, orgArg,
		)
		if err != nil {
			log.Printf("[AUDIT] insert failed (action=%s user=%s): %v", e.Action, uname, err)
		}
	}()
}

// LogSystem inserts an audit_logs row for an action no user took through the
// API: a write from MQTT, say. source becomes the username ("mqtt:org-3"),
// so the row says where it came from. Non-blocking, like Log.
func LogSystem(db *sql.DB, source string, e Entry) {
	if db == nil {
		return
	}
	var details []byte
	if len(e.Details) > 0 {
		details, _ = json.Marshal(e.Details)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := db.ExecContext(ctx, `
			INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success)
			VALUES (NULL, $1, $2, '0.0.0.0', $3, $4, $5)`,
			source, e.Action, "openedge/"+source, details, e.Success,
		)
		if err != nil {
			log.Printf("[AUDIT] insert failed (action=%s source=%s): %v", e.Action, source, err)
		}
	}()
}

// actor extracts (user_id, username) from JWT claims stashed in the
// context. Returns zero values when no auth is present (e.g. a service
// account writing) — the audit row then records "system".
func actor(c *gin.Context) (int, string) {
	v, ok := c.Get(middleware.UserKey)
	if !ok {
		return 0, ""
	}
	claims, ok := v.(jwt.MapClaims)
	if !ok {
		return 0, ""
	}
	id := 0
	switch n := claims["user_id"].(type) {
	case float64:
		id = int(n)
	case int:
		id = n
	case int64:
		id = int(n)
	}
	name, _ := claims["username"].(string)
	return id, name
}

// actionOrg is the organization an action was taken in: the request's
// organization context; on a route without one, the user's own
// organization, or for a global administrator the organization the request
// names (X-Organization-ID), which a global administrator may act on.
// 0 when there is none.
func actionOrg(c *gin.Context) int {
	if org, ok := middleware.GetOrganizationID(c); ok && org > 0 {
		return org
	}
	v, ok := c.Get(middleware.UserKey)
	if !ok {
		return 0
	}
	claims, ok := v.(jwt.MapClaims)
	if !ok {
		return 0
	}
	if org, ok := claims["org_id"].(float64); ok && org > 0 {
		return int(org)
	}
	if role, _ := claims["role"].(string); role == "admin" {
		if org, err := strconv.Atoi(c.GetHeader("X-Organization-ID")); err == nil && org > 0 {
			return org
		}
	}
	return 0
}
