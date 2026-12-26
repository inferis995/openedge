package middleware

import (
	"database/sql"
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/apikeys"
)

const APIKeyContextKey = "api_key_org_id"

// APIKeyAgentContextKey holds the edge agent this key belongs to, or 0 for a
// key minted before boxes had identities. Those keys behave as the
// organization's only box, which is what they were.
const APIKeyAgentContextKey = "api_key_edge_agent_id"

// RequireAPIKey authenticates a machine by its X-API-Key header, for one thing:
// scope is one of apikeys.Scopes. It puts the key's organization in the context
// under APIKeyContextKey.
func RequireAPIKey(db *sql.DB, scope string) gin.HandlerFunc {
	return func(c *gin.Context) {
		text := c.GetHeader("X-API-Key")
		if text == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing X-API-Key header"})
			return
		}
		k, err := apikeys.Check(c.Request.Context(), db, text, scope)
		var expired *apikeys.ExpiredError
		var wrong *apikeys.ScopeError
		switch {
		case err == nil:
		case errors.Is(err, apikeys.ErrUnknown), errors.As(err, &expired):
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
			return
		case errors.As(err, &wrong):
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": err.Error()})
			return
		default:
			log.Printf("[API-KEYS] %v", err)
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
			return
		}
		c.Set(APIKeyContextKey, k.OrgID)
		c.Set(APIKeyAgentContextKey, k.AgentID)
		c.Next()
	}
}
