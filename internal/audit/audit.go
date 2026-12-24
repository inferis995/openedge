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
	"database/sql"
	"encoding/json"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/audit/record"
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
// from the gin.Context. Non-blocking: a failure does not reach the caller (a
// failing audit insert must not undo a successful tag write), package record
// takes care of it.
func Log(c *gin.Context, db *sql.DB, e Entry) {
	if db == nil {
		return
	}
	c.Set(loggedKey, true)
	uid, uname := actor(c)
	// The organization the action was taken in: the request's (a global
	// admin acting inside an organization names it in the header). Without
	// one the database works it out (the details' org_id, the user's).
	record.Write(db, record.Record{UserID: uid, Username: uname, Action: e.Action, IP: c.ClientIP(), UserAgent: c.Request.UserAgent(),
		Details: marshal(e.Details), Success: e.Success, Org: actionOrg(c)})
}

func marshal(details map[string]interface{}) []byte {
	if len(details) == 0 {
		return nil
	}
	raw, err := json.Marshal(details)
	if err != nil {
		raw, _ = json.Marshal(map[string]string{"error": "details not recorded: " + err.Error()})
	}
	return raw
}

// LogSystem inserts an audit_logs row for an action no user took through the
// API: a write from MQTT, say. source becomes the username ("mqtt:org-3"),
// so the row says where it came from. Non-blocking, like Log.
func LogSystem(db *sql.DB, source string, e Entry) {
	if db == nil {
		return
	}
	record.Write(db, record.Record{Username: source, Action: e.Action, UserAgent: "openedge/" + source,
		Details: marshal(e.Details), Success: e.Success})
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
