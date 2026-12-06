package middleware

import (
	"database/sql"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// ModuleDisabledCode is the "code" of the 403 a switched-off module answers,
// so clients (web UI, CLI, MCP) can tell it from a missing permission.
const ModuleDisabledCode = "module_disabled"

// RequireModule blocks a vertical module's API when the caller's
// organization switched it off. Global admins (no organization) always
// pass: the setting describes what an organization's own users may use, not
// what the platform operator may do. No row in organization_modules means
// enabled.
//
// Only vertical modules can be gated: mounting it with a core or unknown key
// is a programming error and panics at start-up, where it is seen at once,
// rather than gating nothing or everything in production.
func RequireModule(db *sql.DB, moduleKey string) gin.HandlerFunc {
	m, ok := modules.Get(moduleKey)
	if !ok || m.Core {
		panic("RequireModule: " + moduleKey + " is not a vertical module of the catalog")
	}
	return func(c *gin.Context) {
		if IsGlobalAdmin(c) {
			c.Next()
			return
		}
		orgID, _ := c.Get(ContextKeyOrganizationID)
		oid, ok := orgID.(int)
		if !ok || oid <= 0 {
			// No organization in context: nothing to gate against.
			c.Next()
			return
		}
		if !modules.Enabled(c.Request.Context(), db, oid, moduleKey) {
			c.JSON(http.StatusForbidden, gin.H{
				"error":  "module '" + moduleKey + "' (" + m.Name.En + ") is disabled for this organization",
				"code":   ModuleDisabledCode,
				"module": moduleKey,
			})
			c.Abort()
			return
		}
		c.Next()
	}
}
