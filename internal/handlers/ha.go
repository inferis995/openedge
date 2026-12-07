package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/cluster"
)

// HAHandler tells a load balancer, keepalived or an operator which server
// of an active/standby pair is the active one.
//
//	GET /health/ha        200 {"role":"active"} on the active server (or a single one), 503 on the standby
//	GET /api/system/ha    the pair's state: mode, role, replication and its lag
type HAHandler struct {
	node *cluster.Node
}

// NewHAHandler builds the handler.
func NewHAHandler(node *cluster.Node) *HAHandler { return &HAHandler{node: node} }

// Role answers whether this server is the one to send traffic to.
// GET /health/ha (unauthenticated: probed by keepalived and load balancers).
//
// Observed, never taken: in shared mode the role is the advisory lock
// driver-manager holds for this server, and core-api taking it would make
// that driver-manager a standby.
func (h *HAHandler) Role(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	role, err := h.node.Observe(ctx)
	body := gin.H{"role": role, "node": h.node.Name}
	if err != nil {
		body["error"] = "database unreachable"
	}
	if role == cluster.Standby {
		c.JSON(http.StatusServiceUnavailable, body)
		return
	}
	c.JSON(http.StatusOK, body)
}

// Status is the pair's state.
// GET /api/system/ha (global admin).
func (h *HAHandler) Status(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	c.JSON(http.StatusOK, h.node.Status(ctx))
}
