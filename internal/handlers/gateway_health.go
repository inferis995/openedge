package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
)

// What a gateway says of itself is on two topics, kept in Redis by core-api:
// whether it is there (sys/health, whose last word the broker says for it when
// its driver dies) and its driver's diagnostics (topics.GatewayStatus).
func gatewayHealthKey(id int) string { return fmt.Sprintf("gateway_health:%d", id) }
func gatewayStatusKey(id int) string { return fmt.Sprintf("gateway_status:%d", id) }

// gatewayStatusKept is how long the diagnostics of a driver that has gone
// silent are kept: long enough to read what it said before.
const gatewayStatusKept = 7 * 24 * time.Hour

// GatewayHealthStatus is a gateway's health as Redis has it.
type GatewayHealthStatus struct {
	Status   string `json:"status"`    // online, error or offline
	LastSeen int64  `json:"last_seen"` // Unix timestamp in milliseconds
}

// gatewaySilentAfter is how long a driver that runs may say nothing: it
// reports every ten seconds.
const gatewaySilentAfter = time.Minute

// keptStatus is a gateway's diagnostics as Redis has them.
type keptStatus struct {
	// Received is when they arrived, by the server's clock: the one of an edge
	// box may be hours off.
	Received time.Time          `json:"received"`
	Status   fielddriver.Status `json:"status"`
}

// KeepGatewayStatus stores the diagnostics a gateway's driver published. The
// caller has checked that the gateway is of the topic's organization.
func KeepGatewayStatus(rdb *redis.Client, gatewayID int, payload []byte) error {
	if rdb == nil {
		return nil
	}
	if len(payload) == 0 {
		return rdb.Delete(gatewayStatusKey(gatewayID))
	}
	now := keptStatus{Received: time.Now().UTC()}
	if err := json.Unmarshal(payload, &now.Status); err != nil {
		return fmt.Errorf("the diagnostics of gateway %d: %w", gatewayID, err)
	}
	// The broker gives the last ones again at every reconnection: they are no
	// newer for that.
	var before keptStatus
	if s, err := rdb.Get(gatewayStatusKey(gatewayID)); err == nil && json.Unmarshal([]byte(s), &before) == nil &&
		before.Status.At.Equal(now.Status.At) && !before.Received.IsZero() {
		now.Received = before.Received
	}
	b, err := json.Marshal(now)
	if err != nil {
		return err
	}
	return rdb.Set(gatewayStatusKey(gatewayID), string(b), gatewayStatusKept)
}

// gatewayReport is what is known of how a gateway is doing.
type gatewayReport struct {
	health   string // online, error, offline, or unknown without Redis
	seen     *int64
	driver   *fielddriver.Status
	received *time.Time // when driver was said
}

// gatewayReports reads how gateways are doing, in one trip.
func gatewayReports(rdb RedisClient, ids ...int) map[int]gatewayReport {
	out := make(map[int]gatewayReport, len(ids))
	if len(ids) == 0 {
		return out
	}
	keys := make([]string, 0, 2*len(ids))
	for _, id := range ids {
		keys = append(keys, gatewayHealthKey(id), gatewayStatusKey(id))
	}
	kept := map[string]string{}
	none := "offline"
	if rdb != nil {
		var err error
		if kept, err = rdb.GetMany(keys); errors.Is(err, redis.ErrUnavailable) {
			none = "unknown" // nothing can be said of the gateways
		}
	}
	for _, id := range ids {
		// No word at all reads as offline: a driver that never reported is
		// not running.
		r := gatewayReport{health: none}
		var h GatewayHealthStatus
		if s, ok := kept[gatewayHealthKey(id)]; ok && json.Unmarshal([]byte(s), &h) == nil {
			r.health, r.seen = h.Status, &h.LastSeen
		}
		var st keptStatus
		if s, ok := kept[gatewayStatusKey(id)]; ok && json.Unmarshal([]byte(s), &st) == nil {
			r.driver, r.received = &st.Status, &st.Received
		}
		out[id] = r
	}
	return out
}

// withHealth is a gateway as the API gives it: its secrets masked, with how it
// is doing.
func (r gatewayReport) withHealth(g *models.Gateway) GatewayWithHealth {
	out := GatewayWithHealth{
		ID:               g.ID,
		AreaID:           g.AreaID,
		Name:             g.Name,
		DriverType:       g.DriverType,
		ConnectionConfig: g.ConnectionConfig.Masked(),
		ScanRateMs:       g.ScanRateMs,
		Enabled:          g.Enabled,
		ZeroBased:        g.ZeroBased,
		CreatedAt:        g.CreatedAt,
		ConnectionStatus: r.health,
		LastSeen:         r.seen,
		EdgeAgentID:      g.EdgeAgentID,
		Latitude:         g.Latitude,
		Longitude:        g.Longitude,
	}
	// The driver's last diagnostics outlive it: of a gateway that is not there
	// they say how it was, not how it is.
	if r.driver != nil && r.health != "offline" && r.health != "unknown" {
		out.State, out.StateError, out.TagCounts = r.driver.State, r.driver.Error, &r.driver.Tags
		out.StateSince, out.Device = &r.driver.Since, r.driver.Device
	}
	return out
}

func (h *GatewaysHandler) enrichGatewayWithHealth(g *models.Gateway) GatewayWithHealth {
	return gatewayReports(h.redisClient, g.ID)[g.ID].withHealth(g)
}

// GatewayDiagnostics is how a gateway is doing, in full.
type GatewayDiagnostics struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	DriverType string `json:"driver_type"`
	Enabled    bool   `json:"enabled"`
	// ConnectionStatus is online, error (the driver runs, the device does not
	// answer), offline (no driver) or unknown.
	ConnectionStatus string `json:"connection_status"`
	LastSeen         *int64 `json:"last_seen,omitempty"`
	// Current is false when the driver is not running: Driver is then the last
	// it said.
	Current bool `json:"current"`
	// Silent is true when the driver runs and has said nothing for over a
	// minute.
	Silent bool `json:"silent"`
	// ReceivedAt is when Driver arrived, by the server's clock; the times in
	// it are of the driver's.
	ReceivedAt *time.Time          `json:"received_at,omitempty"`
	Driver     *fielddriver.Status `json:"driver"`
}

// Diagnostics handles GET /api/gateways/{id}/diagnostics
// @Summary Diagnostics of a gateway
// @Description What the driver of the gateway reports: whether the device answers and since when, how long the readings take at each scan rate, the tags by quality, the tags that are not good and why, the writes, and what waits for the broker.
// @Tags gateways
// @Produce json
// @Param X-Organization-ID header int true "Organization ID"
// @Param id path int true "Gateway ID"
// @Success 200 {object} GatewayDiagnostics
// @Failure 404 {object} map[string]string "Gateway not found"
// @Router /api/gateways/{id}/diagnostics [get]
func (h *GatewaysHandler) Diagnostics(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid gateway ID"})
		return
	}
	if !h.gatewayVisible(c, id) {
		return
	}
	d, err := h.diagnostics(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read the gateway"})
		return
	}
	c.JSON(http.StatusOK, d)
}

func (h *GatewaysHandler) diagnostics(ctx context.Context, id int) (GatewayDiagnostics, error) {
	d := GatewayDiagnostics{ID: id}
	if err := h.db.QueryRowContext(ctx, `SELECT name, driver_type, enabled FROM gateways WHERE id = $1`, id).
		Scan(&d.Name, &d.DriverType, &d.Enabled); err != nil {
		return d, err
	}
	r := gatewayReports(h.redisClient, id)[id]
	d.ConnectionStatus, d.LastSeen, d.Driver, d.ReceivedAt = r.health, r.seen, r.driver, r.received
	d.Current = r.driver != nil && (r.health == "online" || r.health == "error")
	d.Silent = d.Current && time.Since(*r.received) > gatewaySilentAfter
	return d, nil
}
