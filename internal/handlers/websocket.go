package handlers

import (
	"context"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/livevalue"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/telemetry"
)

// RealtimeHandler handles WebSocket connections for real-time updates
type RealtimeHandler struct {
	redisClient RedisClient
	allowed     func(*http.Request) bool
	timings     wsTimings

	mu    sync.Mutex
	feeds map[int]*wsFeed // of the organizations somebody watches
}

// NewRealtimeHandler creates a new real-time handler.
// allowedOrigins is the same list used for HTTP CORS (from ALLOWED_ORIGINS env var).
func NewRealtimeHandler(redisClient RedisClient, allowedOrigins []string) *RealtimeHandler {
	return &RealtimeHandler{redisClient: redisClient, allowed: middleware.OriginAllowed(allowedOrigins), timings: wsDefaults, feeds: map[int]*wsFeed{}}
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

// HandleRealtime handles GET /api/ws/realtime: what happens in an
// organization, as {"kind":"values","values":[…]} (models.TagPayload) and
// {"kind":"alarm",…}.
//
// A client gets every value of the organization until it says which tags it
// shows, {"tags":[1,2,3]}: then it gets their current values, and from there
// on only theirs. It may say so again whenever what it shows changes.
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

	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	limits, err := limitsOf(ctx, c)
	if err != nil {
		log.Printf("[WS] reading what the account may see: %v", err)
		_ = conn.Close()
		return
	}
	bg.Go("websocket session", func() { limits.follow(ctx, cancel, h.timings.check) })
	client := &wsConn{conn: conn, out: newWSOutbox(), timings: h.timings, limits: limits}
	f := h.watch(orgID, client)
	defer h.leave(f, client)
	client.run(ctx, f.ask)
}

// watch adds a screen to its organization's feed, which begins with the first
// one.
func (h *RealtimeHandler) watch(orgID int, client *wsConn) *wsFeed {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.feeds[orgID]
	if f == nil {
		// The subscription survives a Redis that restarts.
		pubsub := h.redisClient.Subscribe(livevalue.Channel(orgID))
		ctx, cancel := context.WithCancel(context.Background())
		f = newWSFeed(orgID, h.redisClient, func() { cancel(); _ = pubsub.Close() })
		h.feeds[orgID] = f
		bg.Go("websocket feed", func() {
			// Subscribed first, and only then may a screen read the current
			// values: what changes in between would never reach it.
			_, _ = pubsub.ReceiveTimeout(ctx, 5*time.Second)
			f.run(ctx, pubsub.Channel())
		})
	}
	f.join(client)
	return f
}

func (h *RealtimeHandler) leave(f *wsFeed, client *wsConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if f.leave(client) == 0 {
		delete(h.feeds, f.org)
		f.stop()
	}
}
