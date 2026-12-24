package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// MaxBody refuses to read more than n bytes of a request: for the endpoints
// anybody can call. The others have the limit of what they receive, or the
// proxy's.
func MaxBody(n int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, n)
		}
		c.Next()
	}
}
