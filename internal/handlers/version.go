package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/ralph/industrial-edge-middleware/internal/version"
)

// SystemVersion handles GET /api/system/version: the release this server
// runs (docs/development/RELEASES.md). Behind authentication on purpose — the exact
// version tells an attacker which advisories apply, and nothing that needs it
// is anonymous: the web UI, the CLI and the upgrade test all log in first.
func SystemVersion(c *gin.Context) {
	c.JSON(http.StatusOK, version.Get())
}
