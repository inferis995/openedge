package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ralph/industrial-edge-middleware/internal/backup"
	"github.com/ralph/industrial-edge-middleware/internal/commands"
	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/netguard"
	"github.com/ralph/industrial-edge-middleware/internal/settings"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
	"strconv"
)

// upsertSetting inserts or updates a setting in global_settings table
func (h *SystemHandler) upsertSetting(key, value string) error {
	// Auto-encrypt passwords before saving
	if strings.Contains(key, "password") {
		encrypted, err := crypto.Encrypt(value)
		if err != nil {
			log.Printf("[WARN] Failed to encrypt password setting '%s': %v - storing as plaintext", key, err)
		} else {
			value = encrypted
		}
	}

	_, err := h.db.Exec(`
		INSERT INTO global_settings (key, value, updated_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (key) DO UPDATE SET value = $2, updated_at = NOW()
	`, key, value)
	return err
}

// SystemHandler handles system-level HTTP requests
type SystemHandler struct {
	db          *sql.DB
	mqttClient  MQTTClient // Use same interface as GatewaysHandler
	redisClient RedisClient
	settingsMgr *settings.Manager
}

// NewSystemHandler creates a new system handler
func NewSystemHandler(db *sql.DB, mqttClient MQTTClient, settingsMgr *settings.Manager) *SystemHandler {
	return &SystemHandler{
		db:          db,
		mqttClient:  mqttClient,
		settingsMgr: settingsMgr,
	}
}

// SetRedisClient attaches Redis after construction (main.go owns the client).
// RepublishRetained degrades to history-only values when Redis is absent.
func (h *SystemHandler) SetRedisClient(rc RedisClient) {
	h.redisClient = rc
}

// Reload publishes a configuration reload command to all drivers via MQTT
func (h *SystemHandler) Reload(c *gin.Context) {
	if h.mqttClient == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MQTT client not available"})
		return
	}

	payload := map[string]interface{}{
		"command":   "reload",
		"timestamp": time.Now().Unix(),
	}

	payloadBytes, _ := json.Marshal(payload)

	// Publish to system command topic
	if err := h.mqttClient.Publish("sys/command/reload", string(payloadBytes)); err != nil {
		log.Printf("[SYSTEM] Failed to publish reload command: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to publish reload command"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Reload command published"})
}

// ConfigExport represents the exported configuration
type ConfigExport struct {
	Organizations []models.Organization `json:"organizations"`
	Sites         []models.Site         `json:"sites"`
	Areas         []models.Area         `json:"areas"`
	Gateways      []models.Gateway      `json:"gateways"`
	Tags          []models.Tag          `json:"tags"`
}

// ExportConfig dumps the configuration to JSON: the caller's organization, or
// every organization for a global admin. Passwords and other secrets of the
// gateways are masked, as everywhere in the API: a full copy of the
// installation is a backup, not this file.
func (h *SystemHandler) ExportConfig(c *gin.Context) {
	org, ok := resolveTargetOrg(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var config ConfigExport
	fail := func(what string, err error) {
		log.Printf("[SYSTEM] config export: %s: %v", what, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch " + what})
	}

	// each runs a query and hands every row to scan; a row that cannot be read
	// fails the export: a file that silently misses a part is worse than none.
	each := func(query string, scan func(*sql.Rows) error) error {
		rows, err := h.db.QueryContext(ctx, query, org)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}

	if err := each(`SELECT id, name, created_at FROM organizations
		WHERE ($1::int IS NULL OR id = $1) ORDER BY id`, func(r *sql.Rows) error {
		var o models.Organization
		err := r.Scan(&o.ID, &o.Name, &o.CreatedAt)
		config.Organizations = append(config.Organizations, o)
		return err
	}); err != nil {
		fail("organizations", err)
		return
	}
	if err := each(`SELECT id, org_id, name, created_at FROM sites
		WHERE ($1::int IS NULL OR org_id = $1) ORDER BY id`, func(r *sql.Rows) error {
		var s models.Site
		err := r.Scan(&s.ID, &s.OrgID, &s.Name, &s.CreatedAt)
		config.Sites = append(config.Sites, s)
		return err
	}); err != nil {
		fail("sites", err)
		return
	}
	if err := each(`SELECT a.id, a.site_id, a.name, a.created_at FROM areas a JOIN sites s ON s.id = a.site_id
		WHERE ($1::int IS NULL OR s.org_id = $1) ORDER BY a.id`, func(r *sql.Rows) error {
		var a models.Area
		err := r.Scan(&a.ID, &a.SiteID, &a.Name, &a.CreatedAt)
		config.Areas = append(config.Areas, a)
		return err
	}); err != nil {
		fail("areas", err)
		return
	}
	if err := each(`SELECT g.id, g.area_id, g.name, g.driver_type, g.connection_config, g.scan_rate_ms, g.enabled, g.created_at
		FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE ($1::int IS NULL OR s.org_id = $1) ORDER BY g.id`, func(r *sql.Rows) error {
		var g models.Gateway
		err := r.Scan(&g.ID, &g.AreaID, &g.Name, &g.DriverType, &g.ConnectionConfig, &g.ScanRateMs, &g.Enabled, &g.CreatedAt)
		g.ConnectionConfig = g.ConnectionConfig.Masked()
		config.Gateways = append(config.Gateways, g)
		return err
	}); err != nil {
		fail("gateways", err)
		return
	}
	if err := each(`SELECT `+tagColumns+`
		FROM tags t JOIN gateways g ON g.id = t.gateway_id JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
		WHERE ($1::int IS NULL OR s.org_id = $1) ORDER BY t.id`, func(r *sql.Rows) error {
		var t models.Tag
		err := scanTag(r, &t)
		config.Tags = append(config.Tags, t)
		return err
	}); err != nil {
		fail("tags", err)
		return
	}

	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=edge-config-%s.json", time.Now().Format("2006-01-02")))
	c.JSON(http.StatusOK, config)
}

// ImportConfig restores configuration from JSON (simplified - just returns message)
func (h *SystemHandler) ImportConfig(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No file uploaded"})
		return
	}

	f, err := file.Open()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to open file"})
		return
	}
	defer f.Close()

	var config ConfigExport
	if err := json.NewDecoder(f).Decode(&config); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid JSON format"})
		return
	}

	// For safety, we just validate the file format without actually importing
	// A full import would require careful handling of foreign keys
	c.JSON(http.StatusOK, gin.H{
		"message": "Configuration file parsed successfully",
		"counts": gin.H{
			"organizations": len(config.Organizations),
			"sites":         len(config.Sites),
			"areas":         len(config.Areas),
			"gateways":      len(config.Gateways),
			"tags":          len(config.Tags),
		},
	})
}

// GetSettings returns all global settings
func (h *SystemHandler) GetSettings(c *gin.Context) {
	settings := make(map[string]interface{})

	rows, err := h.db.Query("SELECT key, value FROM global_settings")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch settings"})
		return
	}
	defer rows.Close()

	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err == nil {
			// Never return secrets over the wire. Mask anything that looks
			// like a credential (password / token / api_key / secret /
			// private). Empty values on the client mean "leave the stored
			// value unchanged" in UpdateSettings.
			if isSecretKey(key) {
				value = ""
			}
			settings[key] = value
		}
	}
	// A form with some of its fields empty would be saved that way.
	if err = rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch settings"})
		return
	}

	// The outbound policy in force, also when only the environment set it
	// (OPENEDGE_OUTBOUND_BLOCK_PRIVATE): what the settings page shows.
	if _, ok := settings[netguard.SettingKey]; !ok {
		settings[netguard.SettingKey] = strconv.FormatBool(netguard.BlockPrivate())
	}
	c.JSON(http.StatusOK, settings)
}

// isSecretKey identifies settings whose values must never leave the server
// in cleartext via GET /settings. The masking is keyword-based on the
// setting NAME (we don't introspect values) so the rule is auditable in
// one place. The UI sends back an empty string when the operator hasn't
// edited the field, and the UPDATE skips empty secret values so the
// stored credential is preserved.
func isSecretKey(key string) bool {
	// A switch about private networks is not a private value.
	if strings.HasSuffix(key, "_block_private") {
		return false
	}
	for _, marker := range []string{"password", "token", "secret", "private", "api_key"} {
		if strings.Contains(key, marker) {
			return true
		}
	}
	return false
}

// UpdateSettingsRequest represents the request body for updating settings
type UpdateSettingsRequest struct {
	PublishMode           *string  `json:"publish_mode"`
	RetainLastValues      *bool    `json:"retain_last_values"`
	RBEHeartbeatSeconds   *int     `json:"rbe_heartbeat_seconds"`
	RBEDeadbandPercent    *float64 `json:"rbe_deadband_percent"`
	StaleThresholdSeconds *int     `json:"stale_threshold_seconds"`
	// Seconds a write command to a PLC stays executable; see internal/commands.
	WriteCommandMaxAgeSeconds *int `json:"write_command_max_age_seconds"`
	// On a server organizations share, their forwards may not reach private
	// networks (the LAN behind the server is nobody's).
	MQTTForwardBlockPrivate *bool   `json:"mqtt_forward_block_private"`
	MQTTBrokerMode          *string `json:"mqtt_broker_mode"`
	MQTTExternalHost        *string `json:"mqtt_external_host"`
	MQTTExternalPort        *int    `json:"mqtt_external_port"`
	MQTTUsername            *string `json:"mqtt_username"`
	MQTTPassword            *string `json:"mqtt_password"`
	MQTTClientID            *string `json:"mqtt_client_id"`
	// How many days of process history are kept (0 = for ever), the only
	// setting for it. A shorter window deletes data for good, so it is refused
	// with 409 until ConfirmRetentionReduction says somebody meant it.
	HistorianRetentionDays    *int `json:"historian_retention_days"`
	ConfirmRetentionReduction bool `json:"confirm_retention_reduction"`
	// Seconds after which a value that does not change is stored all the same,
	// for the tags that have no longest interval of their own. 0: never.
	HistorianMaxIntervalS *int `json:"historian_max_interval_s"`
	// Ignored. The System page used to send it with every save, and it cut the
	// history to that many days; a page still open in a browser keeps sending
	// it (internal/db/retention.go).
	DBRetentionDays   *int    `json:"db_retention_days"`
	CloudSyncEnabled  *bool   `json:"cloud_sync_enabled"`
	CloudMqttHost     *string `json:"cloud_mqtt_host"`
	CloudMqttPort     *int    `json:"cloud_mqtt_port"`
	CloudMqttUsername *string `json:"cloud_mqtt_username"`
	CloudMqttPassword *string `json:"cloud_mqtt_password"`
	CloudMqttTopic    *string `json:"cloud_mqtt_topic"`
	// Organizations that accept writes from the cloud broker; see
	// CloudWriteOrgsSetting. Nil leaves the list as it is, [] empties it.
	CloudWriteOrgIDs *[]int `json:"cloud_write_org_ids"`
	// Organizations that accept writes published on sys/write/{org_id}/...
	// on the local broker; see MQTTWriteOrgsSetting.
	MQTTWriteOrgIDs *[]int `json:"mqtt_write_org_ids"`
	// The outbound connectors (ERP, SAP, bookings, webhooks, notifications)
	// may not reach private networks either (internal/netguard).
	OutboundBlockPrivate *bool `json:"outbound_block_private"`
	// Notification channel config — flat key→value map of notif_* keys.
	// Validated to only allow that prefix server-side. Lets the UI add
	// new channels without bumping the API schema every time.
	Notifications map[string]string `json:"notifications,omitempty"`
	// Backup schedule + retention + encryption — same flat-passthrough
	// pattern as Notifications. Keys must start with backup_.
	Backup map[string]string `json:"backup,omitempty"`
	// KPI targets per la dashboard — stesso pattern. Keys must start
	// with kpi_target_. Lasciare vuoto un target = nessuna soglia.
	KPITargets map[string]string `json:"kpi_targets,omitempty"`
	// OEE config (window minutes, target %, produzione tag IDs). Stesso
	// flat-passthrough — keys must start with oee_. Settando i tag id si
	// passa dalla modalità fallback a quella "tag-driven" (vedi oee.go).
	OEE map[string]string `json:"oee,omitempty"`
	// Integrations (InfluxDB, etc.) — flat-passthrough for influx_* keys.
	Integrations map[string]string `json:"integrations,omitempty"`
}

// applyPrefixedSettings is the shared upsert loop for flat-passthrough
// setting groups (notifications, backup, …). It enforces a key prefix,
// preserves secrets when the incoming value is empty, and surfaces any
// DB error as a 500 to the caller. Returns a sentinel error so the
// caller knows the response has already been written and stops.
func (h *SystemHandler) applyPrefixedSettings(c *gin.Context, prefix string, in map[string]string) error {
	for key, val := range in {
		if !strings.HasPrefix(key, prefix) {
			c.JSON(http.StatusBadRequest, gin.H{"error": prefix + "* keys required (got: " + key + ")"})
			return fmt.Errorf("rejected")
		}
		if isSecretKey(key) && val == "" {
			continue
		}
		if err := h.upsertSetting(key, val); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update " + key})
			return err
		}
	}
	return nil
}

// UpdateSettings updates global settings (admin only)
func (h *SystemHandler) UpdateSettings(c *gin.Context) {
	var req UpdateSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	// First of all, so that a refused value leaves nothing half saved.
	backupSettings, err := backup.Normalize(req.Backup)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !h.updateHistorian(c, &req) {
		return
	}

	// Validate publish_mode if provided
	if req.PublishMode != nil {
		mode := models.PublishMode(*req.PublishMode)
		if !mode.IsValid() {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Invalid publish_mode. Must be one of: dual, sparkplug_only, legacy_only",
			})
			return
		}
	}

	// A validity below the minimum would refuse fresh commands; above an hour
	// it stops protecting anything. Refused here, with the reason, rather than
	// silently clamped by the drivers.
	if v := req.WriteCommandMaxAgeSeconds; v != nil {
		minS := int(commands.MinMaxAge / time.Second)
		if *v < minS || *v > 3600 {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": fmt.Sprintf("write_command_max_age_seconds must be between %d and 3600", minS),
			})
			return
		}
		if err := h.upsertSetting("write_command_max_age_seconds", strconv.Itoa(*v)); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update write_command_max_age_seconds"})
			return
		}
	}

	if req.MQTTForwardBlockPrivate != nil {
		if err := h.upsertSetting("mqtt_forward_block_private", strconv.FormatBool(*req.MQTTForwardBlockPrivate)); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update mqtt_forward_block_private"})
			return
		}
	}
	if req.OutboundBlockPrivate != nil {
		if err := h.upsertSetting(netguard.SettingKey, strconv.FormatBool(*req.OutboundBlockPrivate)); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update " + netguard.SettingKey})
			return
		}
		// At once on this server; the others read it within a minute.
		netguard.SetBlockPrivate(*req.OutboundBlockPrivate)
	}

	// Update settings in database using UPSERT (insert or update)
	if req.PublishMode != nil {
		if err := h.upsertSetting("publish_mode", *req.PublishMode); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update publish_mode"})
			return
		}
	}

	if req.RetainLastValues != nil {
		if err := h.upsertSetting("retain_last_values", strconv.FormatBool(*req.RetainLastValues)); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update retain_last_values"})
			return
		}
	}

	if req.RBEHeartbeatSeconds != nil {
		if err := h.upsertSetting("rbe_heartbeat_seconds", fmt.Sprintf("%d", *req.RBEHeartbeatSeconds)); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update rbe_heartbeat_seconds"})
			return
		}
	}

	if req.RBEDeadbandPercent != nil {
		if err := h.upsertSetting("rbe_deadband_percent", fmt.Sprintf("%v", *req.RBEDeadbandPercent)); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update rbe_deadband_percent"})
			return
		}
	}

	if req.StaleThresholdSeconds != nil {
		// Validate: must be positive and reasonable (1 second to 1 hour)
		if *req.StaleThresholdSeconds < 1 || *req.StaleThresholdSeconds > 3600 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "stale_threshold_seconds must be between 1 and 3600"})
			return
		}
		if err := h.upsertSetting("stale_threshold_seconds", fmt.Sprintf("%d", *req.StaleThresholdSeconds)); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update stale_threshold_seconds"})
			return
		}
	}

	// Handle MQTT broker mode setting
	if req.MQTTBrokerMode != nil {
		mode := models.MQTTBrokerMode(*req.MQTTBrokerMode)
		if !mode.IsValid() {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid mqtt_broker_mode. Must be 'internal' or 'external'"})
			return
		}
		if err := h.upsertSetting("mqtt_broker_mode", *req.MQTTBrokerMode); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update mqtt_broker_mode"})
			return
		}
	}

	// Handle MQTT external host setting
	if req.MQTTExternalHost != nil {
		if err := h.upsertSetting("mqtt_external_host", *req.MQTTExternalHost); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update mqtt_external_host"})
			return
		}
	}

	// Handle MQTT external port setting
	if req.MQTTExternalPort != nil {
		// Validate port range
		if *req.MQTTExternalPort < 1 || *req.MQTTExternalPort > 65535 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "mqtt_external_port must be between 1 and 65535"})
			return
		}
		if err := h.upsertSetting("mqtt_external_port", fmt.Sprintf("%d", *req.MQTTExternalPort)); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update mqtt_external_port"})
			return
		}
	}

	// Handle MQTT username setting
	if req.MQTTUsername != nil {
		if err := h.upsertSetting("mqtt_username", *req.MQTTUsername); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update mqtt_username"})
			return
		}
	}

	// Handle MQTT password setting
	// Empty password = "leave unchanged" (the UI never sees the current secret,
	// so a blank field must not overwrite the stored value).
	if req.MQTTPassword != nil && *req.MQTTPassword != "" {
		if err := h.upsertSetting("mqtt_password", *req.MQTTPassword); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update mqtt_password"})
			return
		}
	}

	// Handle MQTT client ID setting
	if req.MQTTClientID != nil {
		// Validate client ID length (MQTT spec allows 1-23 chars, but we allow more for flexibility)
		if len(*req.MQTTClientID) > 127 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "mqtt_client_id must be 127 characters or less"})
			return
		}
		if err := h.upsertSetting("mqtt_client_id", *req.MQTTClientID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update mqtt_client_id"})
			return
		}
	}

	// Handle Cloud Sync Enabled
	if req.CloudSyncEnabled != nil {
		val := "false"
		if *req.CloudSyncEnabled {
			val = "true"
		}
		if err := h.upsertSetting("cloud_sync_enabled", val); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update cloud_sync_enabled"})
			return
		}
	}

	// Handle Cloud MQTT Host
	if req.CloudMqttHost != nil {
		if err := h.upsertSetting("cloud_mqtt_host", *req.CloudMqttHost); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update cloud_mqtt_host"})
			return
		}
	}

	// Handle Cloud MQTT Port
	if req.CloudMqttPort != nil {
		if *req.CloudMqttPort < 1 || *req.CloudMqttPort > 65535 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "cloud_mqtt_port must be between 1 and 65535"})
			return
		}
		if err := h.upsertSetting("cloud_mqtt_port", fmt.Sprintf("%d", *req.CloudMqttPort)); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update cloud_mqtt_port"})
			return
		}
	}

	// Handle Cloud MQTT Username
	if req.CloudMqttUsername != nil {
		if err := h.upsertSetting("cloud_mqtt_username", *req.CloudMqttUsername); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update cloud_mqtt_username"})
			return
		}
	}

	// Handle Cloud MQTT Password
	// Empty cloud password = "leave unchanged" (same logic as MQTTPassword).
	if req.CloudMqttPassword != nil && *req.CloudMqttPassword != "" {
		if err := h.upsertSetting("cloud_mqtt_password", *req.CloudMqttPassword); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update cloud_mqtt_password"})
			return
		}
	}

	// Handle Cloud MQTT Topic
	if req.CloudMqttTopic != nil {
		if err := h.upsertSetting("cloud_mqtt_topic", *req.CloudMqttTopic); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update cloud_mqtt_topic"})
			return
		}
	}

	if req.CloudWriteOrgIDs != nil {
		if err := h.upsertSetting(CloudWriteOrgsSetting, FormatOrgIDList(*req.CloudWriteOrgIDs)); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update " + CloudWriteOrgsSetting})
			return
		}
	}
	if req.MQTTWriteOrgIDs != nil {
		if err := h.upsertSetting(MQTTWriteOrgsSetting, FormatOrgIDList(*req.MQTTWriteOrgIDs)); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update " + MQTTWriteOrgsSetting})
			return
		}
	}

	// Notification + backup settings are flat passthroughs: a map of
	// key→value where the key must start with the expected prefix. This
	// keeps the API surface stable when new sub-settings are added.
	// Secret keys (token, password, ...) preserve the stored value when
	// the incoming string is empty, matching GetSettings which blanks
	// them on read.
	if err := h.applyPrefixedSettings(c, "notif_", req.Notifications); err != nil {
		return
	}
	if err := backup.SaveSettings(c.Request.Context(), h.db, backupSettings); err != nil {
		log.Printf("[SETTINGS] saving the backup settings: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update the backup settings"})
		return
	}
	if err := h.applyPrefixedSettings(c, "kpi_target_", req.KPITargets); err != nil {
		return
	}
	if err := h.applyPrefixedSettings(c, "oee_", req.OEE); err != nil {
		return
	}
	if err := h.applyPrefixedSettings(c, "influx_", req.Integrations); err != nil {
		return
	}

	// Publish settings-reload command to MQTT
	if h.mqttClient != nil {
		payload := map[string]interface{}{
			"command":   "settings-reload",
			"timestamp": time.Now().Unix(),
		}
		payloadBytes, _ := json.Marshal(payload)
		h.mqttClient.Publish("sys/command/settings-reload", string(payloadBytes))
	}

	c.JSON(http.StatusOK, gin.H{"message": "Settings updated successfully"})
}

// updateHistorian applies what the request says of the whole process history.
// false means the response has been written.
func (h *SystemHandler) updateHistorian(c *gin.Context, req *UpdateSettingsRequest) bool {
	longest := req.HistorianMaxIntervalS
	if longest != nil && (*longest < 0 || *longest > models.MaxHistorizeMaxIntervalS) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("historian_max_interval_s must be between 0 and %d", models.MaxHistorizeMaxIntervalS),
		})
		return false
	}
	if !h.updateRetention(c, req) {
		return false
	}
	if longest == nil {
		return true
	}
	if err := h.upsertSetting("historian_max_interval_s", strconv.Itoa(*longest)); err != nil {
		log.Printf("[SETTINGS] historian_max_interval_s: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update historian_max_interval_s"})
		return false
	}
	return true
}

// updateRetention applies historian_retention_days when the request carries
// it. false means the response has been written.
func (h *SystemHandler) updateRetention(c *gin.Context, req *UpdateSettingsRequest) bool {
	if req.DBRetentionDays != nil {
		log.Printf("[SETTINGS] db_retention_days (%d) ignored: the history window is historian_retention_days", *req.DBRetentionDays)
	}
	if req.HistorianRetentionDays == nil {
		return true
	}
	days := *req.HistorianRetentionDays
	if days < 0 || days > db.MaxHistorianRetentionDays {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("historian_retention_days must be between 0 and %d", db.MaxHistorianRetentionDays),
		})
		return false
	}
	current, err := db.HistorianRetentionDays(c.Request.Context(), h.db)
	if err != nil {
		log.Printf("[SETTINGS] retention: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read historian_retention_days"})
		return false
	}
	if db.ShorterRetention(current, days) && !req.ConfirmRetentionReduction {
		c.JSON(http.StatusConflict, gin.H{
			"error": fmt.Sprintf("Keeping %d days instead of %d deletes the older history for good: "+
				"repeat with confirm_retention_reduction", days, current),
			"code":         "retention_reduction_unconfirmed",
			"current_days": current,
			"new_days":     days,
		})
		return false
	}
	if err := db.SetHistorianRetention(c.Request.Context(), h.db, days); err != nil {
		log.Printf("[SETTINGS] retention: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update historian_retention_days"})
		return false
	}
	return true
}

// GetMetrics returns publish metrics
func (h *SystemHandler) GetMetrics(c *gin.Context) {
	// Get metrics from settings manager if available
	if h.settingsMgr != nil {
		metrics := h.settingsMgr.GetMetrics()
		c.JSON(http.StatusOK, metrics)
		return
	}

	// Fallback: return placeholder metrics
	metrics := models.PublishMetrics{
		Published:    0,
		Skipped:      0,
		SavedPercent: 0,
	}
	c.JSON(http.StatusOK, metrics)
}

// RepublishRetained handles POST /api/system/mqtt/republish-retained: it
// publishes the last reading each tag has in the history as a retained message
// on the tag's Unified Namespace topic, with its own time and quality. Of a
// tag that has gone bad since, that is its last usable value, bad since then.
// The drivers' retained publishes keep the topics fresh from there on.
// Admin-only, explicit.
func (h *SystemHandler) RepublishRetained(c *gin.Context) {
	var req struct {
		OrgID int `json:"org_id"`
	}
	_ = c.ShouldBindJSON(&req)
	if h.mqttClient == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MQTT broker not connected"})
		return
	}
	ctx := c.Request.Context()
	orgs, err := h.republishable(ctx, req.OrgID)
	if err != nil {
		slog.Error("republishing: listing the tags", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list tags"})
		return
	}
	var r republished
	for org, tags := range orgs {
		topics, err := uns.OrgTopics(ctx, h.db, org)
		if err != nil {
			slog.Error("republishing: the topics of an organization", "org", org, "error", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "reading the tags failed part way: run it again"})
			return
		}
		for part := range slices.Chunk(tags, 1000) {
			if err := h.republish(ctx, org, part, topics, &r); err != nil {
				slog.Error("republishing: the last readings", "org", org, "error", err)
				c.JSON(http.StatusInternalServerError, gin.H{"error": "reading the tags failed part way: run it again"})
				return
			}
		}
	}
	slog.Info("last readings republished", "published", r.Published, "skipped", r.Skipped, "failed", r.Failed)
	c.JSON(http.StatusOK, r)
}

// republished is how it went.
type republished struct {
	Published int      `json:"published"`
	Skipped   int      `json:"skipped"` // no reading yet, or no topic
	Failed    int      `json:"failed"`
	Errors    []string `json:"errors"` // the first few
}

// republishable lists the tags by organization; org 0 is all of them.
func (h *SystemHandler) republishable(ctx context.Context, org int) (map[int][]int64, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT st.org_id, t.id
		FROM tags t
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites st ON st.id = a.site_id
		WHERE $1 = 0 OR st.org_id = $1
		ORDER BY t.id`, org)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int][]int64{}
	for rows.Next() {
		var id int
		var tag int64
		if err := rows.Scan(&id, &tag); err != nil {
			return nil, err
		}
		out[id] = append(out[id], tag)
	}
	return out, rows.Err()
}

func (h *SystemHandler) republish(ctx context.Context, org int, tags []int64, topics map[int]string, r *republished) error {
	last, err := lastReadings(ctx, h.db, tags)
	if err != nil {
		return err
	}
	for _, t := range tags {
		tag := int(t)
		reading, ok := last[tag]
		topic := topics[tag]
		if !ok || topic == "" || reading.Value == nil {
			r.Skipped++
			continue
		}
		payload, err := json.Marshal(models.TagPayload{
			TagID: tag, OrgID: org, Value: reading.Value, Timestamp: reading.At.UnixMilli(), Quality: reading.Quality,
			EUScaled: true, // the history is in engineering units
		})
		if err == nil {
			err = h.mqttClient.PublishWithQoS(topic, string(payload), 1, true)
		}
		if err != nil {
			r.Failed++
			if len(r.Errors) < 5 {
				r.Errors = append(r.Errors, fmt.Sprintf("tag %d: %v", tag, err))
			}
			continue
		}
		r.Published++
	}
	return nil
}
