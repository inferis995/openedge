package handlers

import (
	"context"
	"fmt"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/telemetry"
)

// RealtimeHandler handles WebSocket connections for real-time updates
type RealtimeHandler struct {
	redisClient RedisClient
	allowed     func(*http.Request) bool
	timings     wsTimings
}

// NewRealtimeHandler creates a new real-time handler.
// allowedOrigins is the same list used for HTTP CORS (from ALLOWED_ORIGINS env var).
func NewRealtimeHandler(redisClient RedisClient, allowedOrigins []string) *RealtimeHandler {
	return &RealtimeHandler{redisClient: redisClient, allowed: middleware.OriginAllowed(allowedOrigins), timings: wsDefaults}
}

func (h *RealtimeHandler) newUpgrader() websocket.Upgrader {
	return websocket.Upgrader{
		ReadBufferSize:  1024,
		WriteBufferSize: 1024,
		// Browsers authenticate by sending ["bearer", <jwt>] as subprotocols
		// (see middleware.WebSocketAuth). Echoing "bearer" back is required
		// for the browser to accept the handshake.
		Subprotocols: []string{"bearer"},
		CheckOrigin:  h.allowed,
	}
}

// HandleRealtime handles GET /api/ws/realtime.
//
// The organization is taken from the caller's JWT (via OrganizationContext),
// never from a client-supplied parameter: this socket streams every live tag
// value of an organization, so trusting a query string would let any caller
// read any tenant's process data by incrementing a number.
func (h *RealtimeHandler) HandleRealtime(c *gin.Context) {
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		// Global admins have no implicit org: they must name one explicitly
		// (OrganizationContext validates it and sets the context key).
		c.JSON(http.StatusBadRequest, gin.H{"error": "organization context required (set X-Organization-ID or organization_id)"})
		return
	}

	u := h.newUpgrader()
	conn, err := u.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("[WS] Failed to upgrade connection: %v", err)
		return
	}

	log.Printf("[WS] New connection for organization %d", orgID)
	telemetry.WebSocketClients.Inc()
	defer telemetry.WebSocketClients.Dec()

	// Subscribe to organization-specific Redis channel. The subscription
	// survives a Redis that restarts, so the connection does not depend on it.
	pubsub := h.redisClient.Subscribe(fmt.Sprintf("realtime_updates:%d", orgID))
	defer func() { _ = pubsub.Close() }()

	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	feed, err := guardFeed(ctx, cancel, c, h.timings.check, pubsub.Channel())
	if err != nil {
		log.Printf("[WS] reading what the account may see: %v", err)
		_ = conn.Close()
		return
	}
	h.serve(ctx, conn, feed)
}

// serve passes what arrives on ch to the client until either is gone.
func (h *RealtimeHandler) serve(ctx context.Context, conn *websocket.Conn, ch <-chan *redis.Message) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	client := &wsConn{conn: conn, out: newWSOutbox(), timings: h.timings}
	bg.Go("websocket writer", func() { client.run(ctx, cancel) })

	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			if !client.send([]byte(msg.Payload)) {
				log.Printf("[WS] closing %s: more than %d events behind", conn.RemoteAddr(), wsMaxEvents)
				return
			}
		}
	}
}
