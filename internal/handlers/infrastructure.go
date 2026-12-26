package handlers

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/opcua"
	"github.com/ralph/industrial-edge-middleware/internal/otassets"
)

// parseGatewayConnConfig fills in the device's address and port from the
// connection_config of the gateway, and whether the link is encrypted.
func parseGatewayConnConfig(connConfig []byte, entry *GatewayInfraEntry) {
	var cfg map[string]interface{}
	if len(connConfig) > 0 {
		_ = json.Unmarshal(connConfig, &cfg)
	}
	entry.Host, entry.Port = otassets.GatewayEndpoint(entry.DriverType, cfg)
	link := models.DeviceConnection(cfg, false)
	entry.TLSEnabled, _ = link["tls"].(bool)
	if mode, _ := link["security_mode"].(string); mode == opcua.ModeSignAndEncrypt {
		entry.TLSEnabled = true
	}
}

// computeInfraSummary aggregates online/offline/TLS/auth counts from a gateway list.
func computeInfraSummary(gateways []GatewayInfraEntry) InfrastructureSummary {
	s := InfrastructureSummary{Total: len(gateways)}
	for i := range gateways {
		g := &gateways[i]
		if g.Online {
			s.Online++
		} else {
			s.Offline++
		}
		// Calculated tags have no link to encrypt.
		if !g.TLSEnabled && g.DriverType != "CALCULATED" {
			s.TLSMissing++
		}
		if g.MQTTAuth {
			s.MQTTAuthOK++
		}
	}
	return s
}

type InfrastructureHandler struct{ db *sql.DB }

func NewInfrastructureHandler(db *sql.DB) *InfrastructureHandler {
	return &InfrastructureHandler{db: db}
}

type GatewayInfraEntry struct {
	ID           int        `json:"id"`
	Name         string     `json:"name"`
	DriverType   string     `json:"driver_type"`
	OrgID        int        `json:"org_id"`
	OrgName      string     `json:"org_name"`
	Host         string     `json:"host"`
	Port         int        `json:"port"`
	Enabled      bool       `json:"enabled"`
	Online       bool       `json:"online"`
	LastSeenAt   *time.Time `json:"last_seen_at"`
	LastSeenIP   *string    `json:"last_seen_ip"`
	AgentVersion *string    `json:"agent_version"`
	TagCount     int        `json:"tag_count"`
	TLSEnabled   bool       `json:"tls_enabled"`
	MQTTAuth     bool       `json:"mqtt_auth"`
}

type InfrastructureSummary struct {
	Total      int `json:"total"`
	Online     int `json:"online"`
	Offline    int `json:"offline"`
	TLSMissing int `json:"tls_missing"`
	MQTTAuthOK int `json:"mqtt_auth_ok"`
}

type InfrastructureResponse struct {
	Gateways []GatewayInfraEntry   `json:"gateways"`
	Summary  InfrastructureSummary `json:"summary"`
}

func (h *InfrastructureHandler) List(c *gin.Context) {
	// The caller's organization from the JWT (resolveTargetOrg). This read
	// c.Get("org_id"), which nothing sets: an organization's administrator
	// got no scope, and the query below returned every organization's
	// gateways, connection settings and their passwords included.
	orgIDPtr, ok := resolveTargetOrg(c)
	if !ok {
		return
	}

	query := `
		SELECT g.id, g.name, g.driver_type, g.connection_config, g.enabled,
		       g.health_status, g.health_reported_at, g.last_seen_at, g.last_seen_ip::text, g.agent_version,
		       COUNT(t.id) as tag_count,
		       o.id as org_id, o.name as org_name
	FROM gateways g
	JOIN areas a ON a.id = g.area_id
	JOIN sites s ON s.id = a.site_id
	JOIN organizations o ON o.id = s.org_id
	LEFT JOIN tags t ON t.gateway_id = g.id
	WHERE ($1::int IS NULL OR o.id = $1)
	GROUP BY g.id, o.id, o.name, g.health_status, g.health_reported_at, g.last_seen_at, g.last_seen_ip, g.agent_version
	ORDER BY o.name, g.name`

	var queryArg interface{}
	if orgIDPtr != nil {
		queryArg = *orgIDPtr
	}

	rows, err := h.db.QueryContext(c.Request.Context(), query, queryArg)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer func() { _ = rows.Close() }()

	var gateways []GatewayInfraEntry
	for rows.Next() {
		var entry GatewayInfraEntry
		var connConfig []byte
		var healthStatus sql.NullString
		var healthReportedAt sql.NullTime
		var lastSeenAt sql.NullTime
		var lastSeenIP sql.NullString
		var agentVersion sql.NullString

		if err := rows.Scan(
			&entry.ID, &entry.Name, &entry.DriverType, &connConfig, &entry.Enabled,
			&healthStatus, &healthReportedAt, &lastSeenAt, &lastSeenIP, &agentVersion,
			&entry.TagCount, &entry.OrgID, &entry.OrgName,
		); err != nil {
			continue
		}

		// Either signal proves life (OR, not one or the other):
		// - health_status: written by core-api on every internal-driver
		//   heartbeat (with the 24h data-freshness gate) — same source as
		//   the inventory. Internal MQTT drivers never touch last_seen_at.
		// - last_seen_at within 5m: written by edge-agent HTTP heartbeats
		//   for the gateways the box polls. Boxes never write health_status.
		if healthStatus.Valid && healthStatus.String == "online" {
			entry.Online = true
		}
		if lastSeenAt.Valid && time.Since(lastSeenAt.Time) < 5*time.Minute {
			entry.Online = true
		}
		// Show the freshest contact, whichever channel reported it.
		if healthReportedAt.Valid {
			entry.LastSeenAt = &healthReportedAt.Time
		}
		if lastSeenAt.Valid && (entry.LastSeenAt == nil || lastSeenAt.Time.After(*entry.LastSeenAt)) {
			entry.LastSeenAt = &lastSeenAt.Time
		}
		if lastSeenIP.Valid {
			entry.LastSeenIP = &lastSeenIP.String
		}
		if agentVersion.Valid {
			entry.AgentVersion = &agentVersion.String
		}

		parseGatewayConnConfig(connConfig, &entry)
		entry.MQTTAuth = true // always true since dynsec

		gateways = append(gateways, entry)
	}

	if gateways == nil {
		gateways = []GatewayInfraEntry{}
	}

	summary := computeInfraSummary(gateways)

	c.JSON(http.StatusOK, InfrastructureResponse{
		Gateways: gateways,
		Summary:  summary,
	})
}
