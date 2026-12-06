package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	_ "github.com/lib/pq"
	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	opcuaclient "github.com/ralph/industrial-edge-middleware/internal/opcua"
	"github.com/ralph/industrial-edge-middleware/internal/settings"
	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"

	"github.com/ralph/industrial-edge-middleware/internal/naming"

	"github.com/ralph/industrial-edge-middleware/internal/commands"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
)

// TagPayload is the standard payload published to MQTT
// GatewayConfig holds configuration
type GatewayConfig struct {
	Gateway  models.Gateway
	Tags     []models.Tag
	OrgName  string
	OrgID    int
	SiteName string
	AreaName string
	AuthMode string
	Username string
	Password string
	CertFile string
	KeyFile  string
	// Topics is where each tag is published, by tag id: its place in the
	// Unified Namespace (internal/uns), which depends on the machine the tag
	// belongs to and not only on this gateway.
	Topics map[int]string
}

const (
	maxRetries   = 30
	initialDelay = 2 * time.Second
	maxDelay     = 30 * time.Second
)

// retryWithBackoff attempts to execute a function with exponential backoff retry logic
func retryWithBackoff(operationName string, operation func() error) error {
	var lastErr error
	delay := initialDelay

	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			log.Printf("[RETRY] %s - attempt %d/%d failed, retrying in %v...",
				operationName, attempt, maxRetries, delay)
			time.Sleep(delay)
			delay = time.Duration(float64(delay) * 1.5)
			if delay > maxDelay {
				delay = maxDelay
			}
		}

		err := operation()
		if err == nil {
			if attempt > 0 {
				log.Printf("[RETRY] %s - succeeded on attempt %d", operationName, attempt+1)
			}
			return nil
		}
		lastErr = err
	}

	return fmt.Errorf("failed after %d attempts: %w", maxRetries+1, lastErr)
}

// Driver manages the OPC UA driver lifecycle
type Driver struct {
	gatewayID int
	// orgID is the plant this gateway belongs to. Carried so the health
	// topic can be scoped by organization instead of being readable and
	// writable by every tenant.
	orgID          int
	database       *sql.DB
	mqttClient     *mqtt.Client
	opcuaClient    *opcuaclient.Client
	config         *GatewayConfig
	configMu       sync.RWMutex
	stopChan       chan struct{}
	reloadChan     chan struct{}     // Signal for safe config reload
	writeChan      chan WriteCommand // Queue for write commands (single worker)
	wg             sync.WaitGroup
	previousValues map[int]interface{}
	previousMu     sync.RWMutex

	// Connection state tracking for DBIRTH/DDEATH
	isConnected  bool
	wasConnected bool
	connectionMu sync.RWMutex

	// Sparkplug B support
	sparkplugClient *sparkplug.SparkplugClient
	dualPublisher   *sparkplug.DualPublisher
	sparkplugMu     sync.RWMutex

	// Settings manager for publish mode and RBE
	settingsManager *settings.Manager

	// Previous qualities for RBE
	previousQualities map[int]int
	prevQualitiesMu   sync.RWMutex

	// Alarm Manager
	alarmManager *alarms.Manager
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.Println("[OPC-UA Driver] Starting...")

	// Get gateway ID from environment
	gatewayIDStr := os.Getenv("GATEWAY_ID")
	if gatewayIDStr == "" {
		log.Fatal("GATEWAY_ID environment variable is required")
	}
	var err error
	var gatewayID int
	gatewayID, err = strconv.Atoi(gatewayIDStr)
	if err != nil {
		log.Fatalf("Invalid GATEWAY_ID: %v", err)
	}

	// Supplied by driver-manager. Absent when a driver is started by hand, and
	// then the health topic falls back to the shape that carries no
	// organization — which the platform still understands.
	orgID := getEnvInt("ORG_ID", 0)

	// Connect to database using internal db package
	dbCfg := db.Config{
		Host:     getEnv("DB_HOST", "postgres"),
		Port:     getEnvInt("DB_PORT", 5432),
		User:     getEnv("DB_USER", "industrial_user"),
		Password: getEnv("DB_PASSWORD", "industrial_pass"),
		Database: getEnv("DB_NAME", "industrial_edge"),
	}

	var database *sql.DB
	err = retryWithBackoff("Database connection", func() error {
		var err error
		database, err = db.Connect(db.ForDriver(&dbCfg))
		return err
	})
	if err != nil {
		log.Fatalf("Failed to connect to database after retries: %v", err)
	}
	defer database.Close()
	log.Println("[OPC-UA Driver] Connected to database")

	// Connect to MQTT broker using internal mqtt package
	mqttCfg := mqtt.Config{
		Host:     getEnv("MQTT_HOST", "mosquitto"),
		Port:     getEnvInt("MQTT_PORT", 1883),
		ClientID: fmt.Sprintf("driver-opcua-%d", gatewayID),
		// The OpenEdge broker runs with allow_anonymous false. Without these the
		// driver is refused at CONNECT and retries forever: the gateway looks
		// configured, the container looks up, and not one field value ever
		// reaches the platform.
		Username:      getEnv("MQTT_USERNAME", ""),
		Password:      getEnv("MQTT_PASSWORD", ""),
		CleanSession:  true,
		AutoReconnect: true,
		KeepAlive:     30 * time.Second,
		LWTTopic:      topics.Health(orgID, gatewayID),
		LWTPayload:    "offline",
		LWTRetained:   true,

		// Store-and-forward. Se il broker non risponde i campioni vanno su
		// disco e ripartono alla riconnessione, invece di lasciare un buco
		// nello storico. Il percorso sta su un volume: deve sopravvivere al
		// riavvio del container, che è metà del motivo per cui esiste.
		SpoolPath:     fmt.Sprintf("%s/driver-opcua-%d.jsonl", getEnv("SPOOL_DIR", "/var/lib/openedge/spool"), gatewayID),
		SpoolMaxBytes: int64(getEnvInt("SPOOL_MAX_BYTES", 64<<20)),
	}

	mqttClient := mqtt.NewClient(mqttCfg)
	err = retryWithBackoff("MQTT broker connection", func() error {
		return mqttClient.Connect()
	})
	if err != nil {
		log.Fatalf("Failed to connect to MQTT broker after retries: %v", err)
	}
	defer mqttClient.Disconnect(1000)
	log.Println("[OPC-UA Driver] Connected to MQTT broker")

	// NOTE: Health status will be published by setConnectionState() when PLC connection is established
	// This ensures the status reflects actual PLC connectivity, not just driver startup

	// Initialize settings manager
	settingsManager := settings.NewManager(database)

	// Create driver instance
	driver := &Driver{
		gatewayID:         gatewayID,
		database:          database,
		mqttClient:        mqttClient,
		stopChan:          make(chan struct{}),
		reloadChan:        make(chan struct{}, 1),      // Buffered to avoid blocking
		writeChan:         make(chan WriteCommand, 64), // Bounded write queue
		previousValues:    make(map[int]interface{}),
		previousQualities: make(map[int]int),
		settingsManager:   settingsManager,
		isConnected:       false,
		wasConnected:      false,
	}

	// Initialize Sparkplug B client (optional - for dual publishing)
	if getEnv("SPARKPLUG_ENABLED", "false") == "true" {
		log.Println("[OPC-UA Driver] Sparkplug B dual publishing enabled")
	}

	// Initialize settings manager
	if err := driver.settingsManager.Load(); err != nil {
		log.Printf("Warning: Failed to load settings: %v", err)
	}

	// Load initial configuration
	if err := driver.loadConfig(); err != nil {
		log.Fatalf("Failed to load initial config: %v", err)
	}

	// Subscribe to reload commands
	reloadTopic := fmt.Sprintf("sys/command/reload/%d", gatewayID)
	mqttClient.Subscribe(reloadTopic, driver.handleReloadCommand)
	mqttClient.Subscribe("sys/command/reload/+", driver.handleReloadCommand)
	log.Printf("[OPC-UA Driver] Subscribed to reload topic: %s", reloadTopic)

	// Subscribe to settings-reload commands for hot-reload of publish mode
	mqttClient.Subscribe("sys/command/settings-reload", driver.handleSettingsReloadCommand)
	log.Printf("[OPC-UA Driver] Subscribed to settings-reload topic")

	// Subscribe to write commands
	writeTopic := fmt.Sprintf("sys/command/write/%d", gatewayID)
	mqttClient.Subscribe(writeTopic, driver.handleWriteCommand)
	log.Printf("[OPC-UA Driver] Subscribed to write topic: %s", writeTopic)

	// Subscribe to direct write commands (from core-api)
	directWriteTopic := fmt.Sprintf("cmd/write/%d", gatewayID)
	mqttClient.Subscribe(directWriteTopic, driver.handleWriteCommand)
	log.Printf("[OPC-UA Driver] Subscribed to direct write topic: %s", directWriteTopic)

	// Subscribe to health events for auto-reload when gateway comes online
	healthTopic := topics.HealthFilter
	mqttClient.Subscribe(healthTopic, driver.handleHealthMessage)
	log.Printf("[OPC-UA Driver] Subscribed to health topic: %s (auto-reload enabled)", healthTopic)

	// Initialize Alarm Manager
	driver.alarmManager = alarms.NewManager(database, mqttClient, gatewayID)

	driver.alarmManager.OnAlarmEvent = func(eventID int, tagID int, alias string, def models.AlarmDefinition, val float64, status string) {
		log.Printf("[OPC-UA ALARM-EVENT] eventID=%d, tagID=%d, alias=%s, status=%s, severity=%s",
			eventID, tagID, alias, status, def.Severity)
		// Publish on sys/alarms: this is the ONLY route to core-api's
		// handleAlarmEvent and therefore to the notification dispatcher.
		//
		// The previous publishDual(tagID, alias+"_Alarm", status == "ACTIVE", ...)
		// was dropped on purpose: publishDual emits a value payload keyed by
		// tag_id, so core-api's handleDataUpdate overwrote realtime:{tagID} and
		// tag_shadow:{tagID} with true/false — the measured value was replaced
		// by the alarm boolean on the HMI until the next poll. The alarm state
		// now travels on its own topic, where it cannot be mistaken for it.
		driver.publishAlarmEvent(eventID, tagID, alias, def, val, status)
	}

	go driver.alarmManager.StartTicker(context.Background())

	// Start write worker (processes queued write commands sequentially)
	driver.wg.Add(1)
	go driver.writeWorker()

	// Start polling loop
	driver.wg.Add(1)
	go driver.pollLoop()

	// Start health reporting
	driver.wg.Add(1)
	go driver.healthLoop()

	// Start periodic config refresh (auto-detect new tags every 5 minutes)
	driver.wg.Add(1)
	go driver.configRefreshLoop()

	// Wait for shutdown signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	<-sigChan

	log.Println("[OPC-UA Driver] Shutting down...")

	// Publish DDEATH before shutting down, then NDEATH for the node itself
	// (the device dies first, then the node that hosted it).
	driver.publishDDEATH()
	driver.publishSparkplugNodeDeath()

	close(driver.stopChan)
	driver.wg.Wait()

	driver.configMu.RLock()
	opcClient := driver.opcuaClient
	driver.configMu.RUnlock()
	if opcClient != nil {
		opcClient.Disconnect()
	}
	log.Println("[OPC-UA Driver] Shutdown complete")
}

func (d *Driver) handleReloadCommand(topic string, payload []byte) {
	log.Printf("[OPC-UA Driver] Received reload signal via %s", topic)
	// Reload alarm definitions immediately
	if d.alarmManager != nil {
		d.alarmManager.LoadDefinitions()
	}
	// Signal the poll loop to reload config safely (non-blocking)
	select {
	case d.reloadChan <- struct{}{}:
		log.Printf("[OPC-UA Driver] Reload signal sent to poll loop")
	default:
		log.Printf("[OPC-UA Driver] Reload already pending, skipping")
	}
}

func (d *Driver) handleSettingsReloadCommand(topic string, payload []byte) {
	log.Printf("[OPC-UA Driver] Received settings-reload signal")
	if d.settingsManager != nil {
		if err := d.settingsManager.Load(); err != nil {
			log.Printf("[OPC-UA Driver] Failed to reload settings: %v", err)
		} else {
			cfg := d.settingsManager.Get()
			log.Printf("[OPC-UA Driver] Settings reloaded: publish_mode=%s", cfg.PublishMode)
		}
	}
}

// handleHealthMessage handles gateway health events for auto-reload
// Topic format: sys/health/{gateway_id}
// Payload: "online" or "offline"
//
// IMPORTANT: This handler should NOT process health messages for the driver's own gateway
// to avoid a self-triggered reload loop. The driver publishes its own health status
// and should not react to it. Auto-reload is only triggered by explicit commands
// via sys/command/reload/{gateway_id} topic.
func (d *Driver) handleHealthMessage(topic string, payload []byte) {
	// Parse topic: sys/health/{gateway_id}
	parts := strings.Split(topic, "/")
	if len(parts) < 3 {
		return
	}

	// Extract gateway ID from topic
	gatewayIDStr := parts[2]
	healthGatewayID, err := strconv.Atoi(gatewayIDStr)
	if err != nil {
		return
	}

	// CRITICAL: Skip processing health messages for this driver's own gateway
	// to avoid self-triggered reload loop. The driver publishes its own health
	// status and should not react to it.
	// Auto-reload is handled by sys/command/reload/{gateway_id} topic instead.
	if healthGatewayID == d.gatewayID {
		// Log for debugging but don't process
		log.Printf("[OPC-UA Driver] Skipping own health message for gateway %d (status: %s)", d.gatewayID, string(payload))
		return
	}

	// Process health events for OTHER gateways (if needed in the future)
	// Currently, we only monitor other gateways for informational purposes
	status := strings.ToLower(strings.TrimSpace(string(payload)))
	log.Printf("[OPC-UA Driver] Gateway %d health status: %s (not triggering auto-reload)", healthGatewayID, status)
}

// WriteCommand represents a write command with full tag info
// WriteCommand is the shared command body; see internal/models. An alias, so
// the fields every handler below uses are the ones the publishers stamp.
type WriteCommand = models.WriteCommand

func (d *Driver) handleWriteCommand(topic string, payload []byte) {
	log.Printf("[OPC-UA Driver] Received write command: %s", string(payload))

	var cmd WriteCommand
	if err := json.Unmarshal(payload, &cmd); err != nil {
		log.Printf("[OPC-UA Driver] Failed to unmarshal write command: %v", err)
		return
	}

	// A command is executable only while it is fresh. The bridge of an edge
	// box queues commands across a dropped link, and one executed hours late
	// is a decision nobody took; see internal/commands.
	maxAge := commands.MaxAgeFromDB(context.Background(), d.database)
	if ok, age := commands.Fresh(cmd.IssuedAt, time.Now(), maxAge); !ok {
		msg := commands.RefusalMessage(age, maxAge)
		log.Printf("REFUSED write for tag %d (%s): %s", cmd.TagID, cmd.Code, msg)
		d.publishWriteResult(cmd.TagID, false, msg, nil)
		return
	}

	// Enqueue for the single write worker; drop if the queue is full
	select {
	case d.writeChan <- cmd:
	default:
		log.Printf("[OPC-UA Driver] Write queue full, dropping write command for tag %d", cmd.TagID)
		d.publishWriteResult(cmd.TagID, false, "write queue full", nil)
	}
}

// writeWorker processes queued write commands one at a time
func (d *Driver) writeWorker() {
	defer d.wg.Done()

	for {
		select {
		case <-d.stopChan:
			return
		case cmd := <-d.writeChan:
			d.executeWrite(cmd)
		}
	}
}

func (d *Driver) executeWrite(cmd WriteCommand) {
	d.configMu.RLock()
	cfg := d.config
	client := d.opcuaClient
	d.configMu.RUnlock()

	if cfg == nil {
		log.Printf("[OPC-UA Driver] Write failed: no config loaded")
		d.publishWriteResult(cmd.TagID, false, "driver configuration not loaded yet", nil)
		return
	}

	// Find the tag
	var targetTag *models.Tag
	for i := range cfg.Tags {
		if cfg.Tags[i].ID == cmd.TagID {
			targetTag = &cfg.Tags[i]
			break
		}
	}

	if targetTag == nil {
		// A tag created since the last config load (every few minutes):
		// core-api filled the node id and type from the database, as the
		// S7 and Modbus drivers rely on.
		if cmd.Code == "" {
			log.Printf("[OPC-UA Driver] Write failed: tag %d not found", cmd.TagID)
			d.publishWriteResult(cmd.TagID, false, "tag not found on this gateway", nil)
			return
		}
		targetTag = &models.Tag{ID: cmd.TagID, Code: cmd.Code, DataType: cmd.DataType}
	}

	if client == nil || !client.IsConnected() {
		log.Printf("[OPC-UA Driver] Cannot write: OPC UA client not connected")
		d.publishWriteResult(cmd.TagID, false, "OPC UA server not connected", nil)
		return
	}

	if err := client.WriteValue(targetTag.Code, cmd.Value, targetTag.DataType); err != nil {
		log.Printf("[OPC-UA Driver] Write error for tag %d (%s): %v", targetTag.ID, targetTag.Code, err)
		d.publishWriteResult(cmd.TagID, false, err.Error(), nil)
		return
	}

	log.Printf("[OPC-UA Driver] Write success: tag %d (%s) = %v", targetTag.ID, targetTag.Code, cmd.Value)
	// What the server holds now, not what was commanded.
	read, _, readErr := client.ReadValue(targetTag.Code)
	ok, msg, readBack := commands.ReadBackResult(cmd.Value, read, readErr, targetTag.DataType)
	d.publishWriteResult(cmd.TagID, ok, msg, readBack)
}

// loadConfig loads gateway and tag configuration from the database
func (d *Driver) loadConfig() error {
	d.configMu.Lock()
	defer d.configMu.Unlock()

	// Load gateway
	query := `
		SELECT g.id, g.area_id, g.name, g.driver_type, g.connection_config, g.scan_rate_ms, g.enabled,
		       o.id, o.name as org_name, s.name as site_name, a.name as area_name
		FROM gateways g
		JOIN areas a ON g.area_id = a.id
		JOIN sites s ON a.site_id = s.id
		JOIN organizations o ON s.org_id = o.id
		WHERE g.id = $1
	`

	var gateway models.Gateway
	var connConfigBytes []byte
	var orgID int
	var orgName, siteName, areaName string

	err := d.database.QueryRow(query, d.gatewayID).Scan(
		&gateway.ID, &gateway.AreaID, &gateway.Name, &gateway.DriverType,
		&connConfigBytes, &gateway.ScanRateMs, &gateway.Enabled,
		&orgID, &orgName, &siteName, &areaName,
	)
	if err != nil {
		return fmt.Errorf("failed to load gateway %d: %w", d.gatewayID, err)
	}

	// Parse connection config
	if err := json.Unmarshal(connConfigBytes, &gateway.ConnectionConfig); err != nil {
		return fmt.Errorf("failed to parse connection config: %w", err)
	}

	// Load tags
	tagsQuery := `
		SELECT ` + models.DriverTagColumns + ` FROM tags WHERE gateway_id = $1 ORDER BY id
	`
	rows, err := d.database.Query(tagsQuery, d.gatewayID)
	if err != nil {
		return fmt.Errorf("failed to load tags: %w", err)
	}
	defer rows.Close()

	var tags []models.Tag
	for rows.Next() {
		var t models.Tag
		if err := models.ScanDriverTag(rows, &t); err != nil {
			return fmt.Errorf("failed to scan tag: %w", err)
		}
		tags = append(tags, t)
	}

	// Parse connection config to get endpoint and auth
	endpoint, _ := gateway.ConnectionConfig["endpoint"].(string)
	if endpoint == "" {
		return fmt.Errorf("missing 'endpoint' in connection_config for OPC_UA gateway %d", d.gatewayID)
	}

	authMode, _ := gateway.ConnectionConfig["auth_mode"].(string)
	username, _ := gateway.ConnectionConfig["username"].(string)
	password, _ := gateway.ConnectionConfig["password"].(string)
	certFile, _ := gateway.ConnectionConfig["cert_file"].(string)
	keyFile, _ := gateway.ConnectionConfig["key_file"].(string)

	if authMode == "" {
		authMode = "Anonymous"
	}

	// Create/update OPC UA client only when the connection settings actually
	// changed (mirrors driver-modbus). Tag list changes alone must NOT force
	// a disconnect/reconnect cycle.
	conn := opcuaclient.ConfigFromConnection(gateway.ConnectionConfig)
	if d.opcuaClient == nil || connectionConfigChanged(d.config, endpoint, authMode, username, password, certFile, keyFile) ||
		securityChanged(d.config, conn) {
		wasConnected := d.opcuaClient != nil && d.opcuaClient.IsConnected()

		if d.opcuaClient != nil {
			log.Printf("[OPC-UA Driver] Connection config changed, disconnecting old client...")
			d.opcuaClient.Disconnect()
		}

		// A signed or encrypted channel, or certificate login, needs the
		// gateway's client certificate: made once and kept in the database,
		// so the server trusts the same one across restarts.
		if conn.NeedsIdentity() && conn.CertFile == "" {
			id, uri, idErr := opcuaclient.LoadOrCreateIdentity(context.Background(), d.database, d.gatewayID,
				[]string{opcuaclient.EndpointHost(endpoint), "localhost"})
			if idErr != nil {
				return fmt.Errorf("OPC UA client certificate: %w", idErr)
			}
			conn.Identity, conn.ApplicationURI = id, uri
			log.Printf("[OPC-UA Driver] Client certificate %s (%s): the server must trust it", id.Thumbprint(), uri)
		}
		// The server's certificate: the pinned one, or the first one seen.
		conn.TrustServer = opcuaclient.TrustOnFirstUse(d.database, d.gatewayID)
		d.opcuaClient = opcuaclient.NewClient(conn)

		// Reset connection state — poll loop will reconnect and re-send DBIRTH
		d.wasConnected = wasConnected
		d.isConnected = false
	}

	unsTopics, unsErr := uns.GatewayTopics(context.Background(), d.database, d.gatewayID)
	if unsErr != nil {
		// Keep the previous configuration rather than publish nowhere.
		return fmt.Errorf("placing the tags in the namespace: %w", unsErr)
	}

	d.config = &GatewayConfig{
		Topics:   unsTopics,
		Gateway:  gateway,
		Tags:     tags,
		OrgName:  orgName,
		OrgID:    orgID,
		SiteName: siteName,
		AreaName: areaName,
		AuthMode: authMode,
		Username: username,
		Password: password,
		CertFile: certFile,
		KeyFile:  keyFile,
	}

	// Initialize or update Sparkplug B client
	if getEnv("SPARKPLUG_ENABLED", "false") == "true" {
		d.initSparkplugClientLocked(slugify(orgName), slugify(siteName), slugify(areaName), slugify(gateway.Name), orgID)
	}

	// Subscribe to legacy format write commands: cmd/{org}/{site}/{area}/{gateway}/+
	legacyWriteTopic := fmt.Sprintf("cmd/%s/%s/%s/%s/+",
		slugify(orgName), slugify(siteName), slugify(areaName), slugify(gateway.Name))
	d.mqttClient.Subscribe(legacyWriteTopic, d.handleLegacyWriteCommand)
	log.Printf("[OPC-UA Driver] Subscribed to legacy write topic: %s", legacyWriteTopic)

	// Subscribe to Sparkplug B DCMD (Device Command) if enabled
	if getEnv("SPARKPLUG_ENABLED", "false") == "true" {
		groupID := sparkplug.BuildGroupID(slugify(orgName), slugify(siteName))
		edgeNodeID := sparkplug.BuildEdgeNodeID(slugify(areaName), slugify(gateway.Name))
		dcmdTopic := fmt.Sprintf("spBv1.0/%s/DCMD/%s/+", groupID, edgeNodeID)
		d.mqttClient.Subscribe(dcmdTopic, d.handleSparkplugDCMD)
		log.Printf("[OPC-UA Driver] Subscribed to Sparkplug B DCMD topic: %s", dcmdTopic)
	}

	log.Printf("[OPC-UA Driver] Config loaded: gateway=%s, endpoint=%s, auth=%s, tags=%d",
		gateway.Name, endpoint, authMode, len(tags))

	return nil
}

// connectionConfigChanged compares the current connection settings against the
// newly loaded ones to detect changes (mirrors driver-modbus). Returns false on
// first load (no previous config) — client creation is handled separately.
// securityChanged: the security mode or policy changed.
func securityChanged(old *GatewayConfig, conn opcuaclient.Config) bool {
	if old == nil {
		return false
	}
	was := opcuaclient.ConfigFromConnection(old.Gateway.ConnectionConfig)
	return was.SecurityMode != conn.SecurityMode || was.SecurityPolicy != conn.SecurityPolicy
}

func connectionConfigChanged(old *GatewayConfig, endpoint, authMode, username, password, certFile, keyFile string) bool {
	if old == nil {
		return false
	}
	oldEndpoint, _ := old.Gateway.ConnectionConfig["endpoint"].(string)
	return oldEndpoint != endpoint ||
		old.AuthMode != authMode ||
		old.Username != username ||
		old.Password != password ||
		old.CertFile != certFile ||
		old.KeyFile != keyFile
}

// initSparkplugClientLocked initializes Sparkplug client while holding configMu lock
func (d *Driver) initSparkplugClientLocked(orgName, siteName, areaName, gatewayName string, orgID int) {
	d.sparkplugMu.Lock()
	defer d.sparkplugMu.Unlock()

	// Build Sparkplug B identifiers
	groupID := sparkplug.BuildGroupID(orgName, siteName)
	edgeNodeID := sparkplug.BuildEdgeNodeID(areaName, gatewayName)

	config := sparkplug.Config{
		MQTTHost:     getEnv("MQTT_HOST", "mosquitto"),
		MQTTPort:     getEnvInt("MQTT_PORT", 1883),
		MQTTClientID: fmt.Sprintf("sparkplug-opcua-%d", d.gatewayID),
		GroupID:      groupID,
		EdgeNodeID:   edgeNodeID,
		EnableLegacy: true,
	}

	// Create sparkplug client with the internal mqtt wrapper.
	// SetConnected(true) publishes the NBIRTH announcing this edge node.
	// It must happen before any DBIRTH/DDATA, or a Sparkplug host discards
	// everything this gateway sends and loops asking for a rebirth.
	d.sparkplugClient = sparkplug.NewClient(config, d.mqttClient)
	d.sparkplugClient.SetConnected(true)

	d.dualPublisher = sparkplug.NewDualPublisher(
		d.sparkplugClient,
		orgName,
		siteName,
		areaName,
		gatewayName,
		orgID,
	)

	log.Printf("[OPC-UA Driver] Sparkplug B client initialized: group=%s, node=%s", groupID, edgeNodeID)
}

func (d *Driver) publishWriteResult(tagID int, success bool, message string, readBack interface{}) {
	type writeResult struct {
		TagID     int         `json:"tag_id"`
		Success   bool        `json:"success"`
		Message   string      `json:"message"`
		ReadBack  interface{} `json:"read_back,omitempty"`
		Timestamp int64       `json:"ts"`
	}
	result := writeResult{TagID: tagID, Success: success, Message: message, ReadBack: readBack, Timestamp: time.Now().UnixMilli()}
	payload, _ := json.Marshal(result)
	resultTopic := fmt.Sprintf("cmd/write/result/%d", d.gatewayID)
	d.mqttClient.PublishWithQoS(resultTopic, string(payload), 1, false)
	if success {
		log.Printf("[OPC-UA Driver] Write result: tag=%d ✓ %s", tagID, message)
	} else {
		log.Printf("[OPC-UA Driver] Write result: tag=%d ✗ %s", tagID, message)
	}
}

// getPublishMode returns the current publish mode from settings
func (d *Driver) getPublishMode() models.PublishMode {
	if d.settingsManager != nil {
		return d.settingsManager.Get().PublishMode
	}
	return models.PublishModeDual // default
}

// publishTagValue publishes a tag value to MQTT with respect to publish mode
func (d *Driver) publishTagValue(tag models.Tag, value interface{}, quality int) {
	timestamp := time.Now().UnixMilli()
	alias := tag.Alias
	if alias == "" {
		alias = fmt.Sprintf("tag_%d", tag.ID)
	}

	d.configMu.RLock()
	cfg := d.config
	d.configMu.RUnlock()

	if cfg == nil {
		return
	}

	// Same conversion as publishDual, for the same reason: this is the other
	// place a value leaves the driver. The tag row is in hand here, so the
	// conversion is read straight off it.
	sc := scaling.FromTag(&tag)
	value = scaling.Apply(value, sc)

	publishMode := d.getPublishMode()

	d.sparkplugMu.RLock()
	sparkplugClient := d.sparkplugClient
	d.sparkplugMu.RUnlock()

	switch publishMode {
	case models.PublishModeLegacyOnly:
		// Only legacy format
		d.publishLegacy(tag.ID, cfg.OrgID, alias, value, timestamp, quality, sc.Enabled, cfg)

	case models.PublishModeSparkplugOnly:
		// Only Sparkplug B format (Protobuf)
		if sparkplugClient != nil && sparkplugClient.IsConnected() {
			tagData := sparkplug.TagData{
				TagID:     tag.ID,
				DeviceID:  alias,
				Value:     value,
				DataType:  tag.DataType,
				Timestamp: timestamp,
				Quality:   quality,
				OrgID:     cfg.OrgID,
				EUScaled:  sc.Enabled,
			}
			// DDATA goes to the GATEWAY device — the same device announced by
			// PublishDBIRTH(slugify(cfg.Gateway.Name), …) in
			// handleConnectionStateChange. The alias is the metric name.
			if err := sparkplugClient.PublishSingleTag(slugify(cfg.Gateway.Name), tagData); err != nil {
				log.Printf("[OPC-UA Driver] Sparkplug publish error for %s: %v", alias, err)
			}
		} else {
			log.Printf("[OPC-UA Driver] Sparkplug client not available, skipping publish for %s", alias)
		}

	default: // PublishModeDual
		// Both formats - publish legacy first, then Sparkplug B
		d.publishLegacy(tag.ID, cfg.OrgID, alias, value, timestamp, quality, sc.Enabled, cfg)

		// Publish Sparkplug B format (addressed to the gateway device — see above)
		if sparkplugClient != nil && sparkplugClient.IsConnected() {
			tagData := sparkplug.TagData{
				TagID:     tag.ID,
				DeviceID:  alias,
				Value:     value,
				DataType:  tag.DataType,
				Timestamp: timestamp,
				Quality:   quality,
				OrgID:     cfg.OrgID,
				EUScaled:  sc.Enabled,
			}
			if err := sparkplugClient.PublishSingleTag(slugify(cfg.Gateway.Name), tagData); err != nil {
				log.Printf("[OPC-UA Driver] Sparkplug publish error for %s: %v", alias, err)
			}
		}
	}
}

// publishLegacy publishes a tag value on its Unified Namespace topic only.
func (d *Driver) publishLegacy(tagID int, orgID int, alias string, value interface{}, timestamp int64, quality int, euScaled bool, cfg *GatewayConfig) {
	if err := uns.PublishValue(d.mqttClient, cfg.Topics[tagID], models.TagPayload{
		TagID:     tagID,
		OrgID:     orgID,
		Value:     value,
		Timestamp: timestamp,
		Quality:   quality,
		EUScaled:  euScaled,
	}); err != nil {
		log.Printf("[OPC-UA Driver] Publish error for %s: %v", alias, err)
	}
}

// AlarmEventPayload is the sys/alarms message consumed by core-api
// (handleAlarmEvent) and forwarded to the cloud by engine-historian.
// EventID is the alarm_events row internal/alarms already wrote through the
// driver's own DB connection: core-api uses it to skip its INSERT/UPDATE so
// one alarm never produces two rows.
type AlarmEventPayload struct {
	EventID        int     `json:"event_id"`
	TagID          int     `json:"tag_id"`
	DefinitionID   int     `json:"definition_id"`
	Status         string  `json:"status"`
	AlarmType      string  `json:"alarm_type"`
	Severity       string  `json:"severity"`
	Message        string  `json:"message"`
	ValueAtTrigger float64 `json:"value_at_trigger"`
	Threshold      float64 `json:"threshold"`
	TagAlias       string  `json:"tag_alias"`
	Timestamp      int64   `json:"timestamp"`
}

// publishAlarmEvent publishes an alarm state change on
// sys/alarms/{org_id}/{site}/{area}/{gateway}/{tag_alias}, using the same
// slugified path components as the cmd/ topics.
// Always legacy JSON, never Sparkplug: core-api only subscribes to sys/alarms.
func (d *Driver) publishAlarmEvent(eventID int, tagID int, alias string, def models.AlarmDefinition, val float64, status string) {
	d.configMu.RLock()
	cfg := d.config
	d.configMu.RUnlock()

	if cfg == nil {
		return
	}

	var threshold float64
	if def.Threshold != nil {
		threshold = *def.Threshold
	}

	topic := fmt.Sprintf("sys/alarms/%d/%s/%s/%s/%s",
		cfg.OrgID, slugify(cfg.SiteName), slugify(cfg.AreaName),
		slugify(cfg.Gateway.Name), slugify(alias))
	payload, err := json.Marshal(AlarmEventPayload{
		EventID:        eventID,
		TagID:          tagID,
		DefinitionID:   def.ID,
		Status:         status,
		AlarmType:      def.AlarmType,
		Severity:       def.Severity,
		Message:        def.Message,
		ValueAtTrigger: val,
		Threshold:      threshold,
		TagAlias:       alias,
		Timestamp:      time.Now().UnixMilli(),
	})
	if err != nil {
		log.Printf("[OPC-UA Driver] Failed to encode alarm event for %s: %v", alias, err)
		return
	}
	// QoS 1: an alarm that nobody is paged for is the whole point of this
	// topic, so it must survive a broker hiccup. Not retained: it's an event.
	if err := d.mqttClient.PublishWithQoS(topic, string(payload), 1, false); err != nil {
		log.Printf("[OPC-UA Driver] Failed to publish alarm event for %s on %s: %v", alias, topic, err)
	}
}

// setConnectionState updates connection state and handles DBIRTH/DDEATH
func (d *Driver) setConnectionState(connected bool) {
	d.connectionMu.Lock()
	wasConnected := d.isConnected
	d.wasConnected = wasConnected
	d.isConnected = connected
	d.connectionMu.Unlock()

	d.handleConnectionStateChange(connected, wasConnected)
}

// handleConnectionStateChange sends DBIRTH/DDEATH based on connection state changes
func (d *Driver) handleConnectionStateChange(connected, wasConnected bool) {
	publishMode := d.getPublishMode()

	// Only send death/birth if using Sparkplug (sparkplug_only or dual)
	if publishMode == models.PublishModeLegacyOnly {
		return
	}

	d.sparkplugMu.RLock()
	spClient := d.sparkplugClient
	cfg := d.config
	d.sparkplugMu.RUnlock()

	if spClient == nil || !spClient.IsConnected() || cfg == nil {
		return
	}

	if connected && !wasConnected {
		// Coming online - send DBIRTH with all current tag values
		log.Printf("[OPC-UA Driver] Sending DBIRTH (device coming online)")
		var tagsData []sparkplug.TagData
		for _, t := range cfg.Tags {
			d.previousMu.RLock()
			val := d.previousValues[t.ID]
			d.previousMu.RUnlock()
			tagsData = append(tagsData, sparkplug.TagData{
				TagID:     t.ID,
				DeviceID:  t.Alias,
				Value:     val,
				DataType:  t.DataType,
				Timestamp: time.Now().UnixMilli(),
				Quality:   192, // GOOD
				OrgID:     cfg.OrgID,
			})
		}
		if err := spClient.PublishDBIRTH(slugify(cfg.Gateway.Name), tagsData); err != nil {
			log.Printf("[OPC-UA Driver] Failed to publish DBIRTH: %v", err)
		}
	} else if !connected && wasConnected {
		// Going offline - send DDEATH
		log.Printf("[OPC-UA Driver] Sending DDEATH (device going offline)")
		if err := spClient.PublishDDEATH(slugify(cfg.Gateway.Name)); err != nil {
			log.Printf("[OPC-UA Driver] Failed to publish DDEATH: %v", err)
		}
	}
}

// publishDDEATH sends DDEATH on shutdown
func (d *Driver) publishDDEATH() {
	publishMode := d.getPublishMode()

	// Only send death if using Sparkplug
	if publishMode == models.PublishModeLegacyOnly {
		return
	}

	d.sparkplugMu.RLock()
	spClient := d.sparkplugClient
	cfg := d.config
	d.sparkplugMu.RUnlock()

	if spClient == nil || !spClient.IsConnected() || cfg == nil {
		return
	}

	log.Printf("[OPC-UA Driver] Sending DDEATH (shutdown)")
	if err := spClient.PublishDDEATH(slugify(cfg.Gateway.Name)); err != nil {
		log.Printf("[OPC-UA Driver] Failed to publish DDEATH: %v", err)
	}
}

// publishSparkplugNodeDeath publishes NDEATH on a graceful shutdown.
//
// It cannot ride on the MQTT Last Will: MQTT allows exactly one Will per
// connection and this driver's single mqtt.Client already wills
// sys/health/{gateway_id}="offline", which core-api and the OpenEdge UI depend
// on for gateway status. So the death is announced explicitly here; without it
// a host keeps this node's metrics marked live forever after a clean stop.
func (d *Driver) publishSparkplugNodeDeath() {
	d.sparkplugMu.RLock()
	spClient := d.sparkplugClient
	d.sparkplugMu.RUnlock()

	if spClient == nil {
		return
	}
	spClient.Disconnect() // sends NDEATH
}

// pollLoop reads OPC UA node values at the configured scan rate
func (d *Driver) pollLoop() {
	defer d.wg.Done()

	log.Printf("[OPC-UA Driver] Starting poll loop for gateway %d", d.gatewayID)

	for {
		d.configMu.RLock()
		config := d.config
		client := d.opcuaClient
		d.configMu.RUnlock()

		if config == nil || client == nil || !config.Gateway.Enabled {
			select {
			case <-d.stopChan:
				return
			case <-d.reloadChan:
				log.Printf("[OPC-UA Driver] Reloading config safely...")
				if err := d.loadConfig(); err != nil {
					log.Printf("[OPC-UA Driver] Reload failed: %v", err)
				}
				continue
			case <-time.After(5 * time.Second):
				continue
			}
		}

		scanRate := time.Duration(config.Gateway.ScanRateMs) * time.Millisecond
		if scanRate < 100*time.Millisecond {
			scanRate = 100 * time.Millisecond
		}

		// Read all tags info needed for publishing
		d.configMu.RLock()
		tags := config.Tags
		d.configMu.RUnlock()

		// Ensure connected
		if !client.IsConnected() {
			log.Printf("[OPC-UA Driver] Not connected, attempting to connect to OPC UA server...")
			if err := client.ConnectWithRetry(3, 5*time.Second); err != nil {
				log.Printf("[OPC-UA Driver] Connection failed after 3 retries: %v", err)
				d.setConnectionState(false)

				// Publish BAD quality for all tags (only if changed)
				for _, tag := range tags {
					d.previousMu.RLock()
					val, exists := d.previousValues[tag.ID]
					d.previousMu.RUnlock()
					if !exists {
						val = 0
					}
					if d.shouldPublish(tag.ID, val, 2) {
						d.publishTagValue(tag, val, 2) // BAD quality
						d.updateState(tag.ID, val, 2)
					}
				}

				select {
				case <-d.stopChan:
					return
				case <-time.After(10 * time.Second):
					continue
				}
			}
			log.Printf("[OPC-UA Driver] Successfully connected to OPC UA server")
			d.setConnectionState(true)
		}

		for _, tag := range tags {
			value, quality, err := client.ReadValue(tag.Code)
			if err != nil {
				log.Printf("[OPC-UA Driver] Read error for tag %d (NodeID: %s): %v", tag.ID, tag.Code, err)
				// Publish bad quality if changed
				// Use internal standard: 1 = BAD (0 = GOOD)
				d.previousMu.RLock()
				val, exists := d.previousValues[tag.ID]
				d.previousMu.RUnlock()
				if !exists {
					val = 0
				}
				if d.shouldPublish(tag.ID, val, 2) { // 2 = BAD (0=GOOD,1=UNCERTAIN,2=BAD), consistent with other drivers
					d.publishTagValue(tag, val, 2)
					d.updateState(tag.ID, val, 2)
				}
				continue
			}

			// Log successful read with quality info
			// ReadValue returns 0=GOOD, 1=UNCERTAIN (bad reads return an error)
			qualityStr := "GOOD"
			if quality != 0 {
				qualityStr = "UNCERTAIN"
			}

			// Evaluate alarms via AlarmManager
			// Convert OPC-UA quality (0=GOOD, 1=UNCERTAIN) to industrial-edge standard (192=GOOD, 0=not good)
			// Note: Alarm manager expects 192 for GOOD (OPC UA standard)
			alarmQuality := 192
			if quality != 0 {
				alarmQuality = 0 // UNCERTAIN - will be skipped by alarm manager
			}

			// For MQTT publish, convert to internal standard (0=GOOD,1=UNCERTAIN,2=BAD)
			// This matches what the UI and historian expect
			publishQuality := 0
			if quality != 0 {
				publishQuality = 1 // UNCERTAIN
			}
			if d.alarmManager != nil {
				log.Printf("[OPC-UA ALARM-EVAL] tagID=%d (%s), value=%v (type=%T), alarmQuality=%d",
					tag.ID, tag.Alias, value, value, alarmQuality)
				// The threshold on an alarm definition is typed into a form that
				// shows engineering units, so the value it is compared against has
				// to be in those units too. Comparing a bar threshold against raw
				// counts does not fail: on a 0..27648 transmitter every threshold
				// below full scale is exceeded on the first reading.
				d.alarmManager.EvaluateTag(tag.ID, tag.Alias,
					scaling.Apply(value, scaling.FromTag(&tag)), alarmQuality)
			}

			// Check RBE - only publish if value/quality changed
			// Use publishQuality (0=GOOD, 2=BAD) for internal standard (UI/historian expect this)
			if d.shouldPublish(tag.ID, value, publishQuality) {
				log.Printf("[OPC-UA Driver] Tag %d (%s): value=%v, quality=%s (published as %d) - PUBLISHING",
					tag.ID, tag.Alias, value, qualityStr, publishQuality)
				d.publishTagValue(tag, value, publishQuality)
				d.updateState(tag.ID, value, publishQuality)
			}
		}

		select {
		case <-d.stopChan:
			return
		case <-d.reloadChan:
			log.Printf("[OPC-UA Driver] Reloading config safely...")
			if err := d.loadConfig(); err != nil {
				log.Printf("[OPC-UA Driver] Reload failed: %v", err)
			}
			continue // Skip the sleep and immediately start new cycle
		case <-time.After(scanRate):
		}
	}
}

// handleLegacyWriteCommand handles write commands in legacy MQTT format
// Topic format: cmd/{org}/{site}/{area}/{gateway}/{alias}
// Payload: {"value": <value>} or just <value>
func (d *Driver) handleLegacyWriteCommand(topic string, payload []byte) {
	log.Printf("[OPC-UA Driver] Received legacy write command: %s", topic)

	// Extract alias from topic
	parts := strings.Split(topic, "/")
	if len(parts) < 6 {
		log.Printf("[OPC-UA Driver] Invalid legacy write topic format: %s", topic)
		return
	}
	alias := parts[5]

	// Find tag by alias
	d.configMu.RLock()
	cfg := d.config
	d.configMu.RUnlock()

	if cfg == nil {
		log.Printf("[OPC-UA Driver] No config loaded, cannot process write")
		return
	}

	var targetTag *models.Tag
	for i := range cfg.Tags {
		if strings.EqualFold(cfg.Tags[i].Alias, alias) || strings.EqualFold(slugify(cfg.Tags[i].Alias), alias) {
			targetTag = &cfg.Tags[i]
			break
		}
	}

	if targetTag == nil {
		log.Printf("[OPC-UA Driver] Tag with alias '%s' not found", alias)
		return
	}

	// Parse value from payload
	var value interface{}
	var cmd WriteCommand

	// Try to parse as full command first
	if err := json.Unmarshal(payload, &cmd); err == nil && cmd.Value != nil {
		value = cmd.Value
	} else {
		// Try to parse as direct value
		if err := json.Unmarshal(payload, &value); err != nil {
			log.Printf("[OPC-UA Driver] Failed to parse value from payload: %v", err)
			return
		}
	}

	// Create WriteCommand and process it
	writeCmd := WriteCommand{
		TagID:    targetTag.ID,
		Code:     targetTag.Code,
		Value:    value,
		DataType: targetTag.DataType,
	}
	// The publisher's own time, so a command that sat in a queue expires
	// like any other; one with no time is refused (internal/commands).
	writeCmd.IssuedAt = commands.LegacyIssuedAt(payload)
	if writeCmd.IssuedAt == 0 {
		log.Printf("REFUSED legacy write for tag %d (%s): no timestamp", targetTag.ID, targetTag.Alias)
		d.publishWriteResult(targetTag.ID, false, commands.MissingTimestamp, nil)
		return
	}

	// Marshal and process through existing handler
	cmdBytes, _ := json.Marshal(writeCmd)
	d.handleWriteCommand("", cmdBytes)
}

// handleSparkplugDCMD handles Sparkplug B Device Commands
// Topic format: spBv1.0/{group}/DCMD/{node}/{device}
// Payload: Sparkplug B payload with metrics
func (d *Driver) handleSparkplugDCMD(topic string, payload []byte) {
	log.Printf("[OPC-UA Driver] Received Sparkplug B DCMD: %s", topic)

	// Parse Sparkplug B topic
	_, err := sparkplug.ParseTopic(topic)
	if err != nil {
		log.Printf("[OPC-UA Driver] Invalid Sparkplug DCMD topic: %v", err)
		return
	}

	// Try Protobuf first, then JSON
	var metrics []struct {
		Name      string
		Value     interface{}
		DataType  int
		Timestamp int64
	}

	var payloadTS int64 // the payload's own timestamp, for metrics without one

	// Check if Protobuf or JSON
	if len(payload) > 0 && payload[0] != 0x7B && payload[0] != 0x5B {
		// Protobuf - try to decode
		spPayload, err := sparkplug.DecodePayloadProtobuf(payload)
		if err != nil {
			log.Printf("[OPC-UA Driver] Failed to decode Sparkplug DCMD protobuf: %v", err)
			return
		}
		payloadTS = int64(spPayload.Timestamp)
		for _, m := range spPayload.Metrics {
			metrics = append(metrics, struct {
				Name      string
				Value     interface{}
				DataType  int
				Timestamp int64
			}{
				Name:      m.Name,
				Value:     m.Value,
				DataType:  int(m.DataType),
				Timestamp: m.Timestamp,
			})
		}
	} else {
		// JSON format
		var spPayload struct {
			Timestamp int64 `json:"timestamp"`
			Seq       int   `json:"seq"`
			Metrics   []struct {
				Name      string      `json:"name"`
				DataType  int         `json:"dataType"`
				Value     interface{} `json:"value"`
				Timestamp int64       `json:"timestamp"`
			} `json:"metrics"`
		}

		if err := json.Unmarshal(payload, &spPayload); err != nil {
			log.Printf("[OPC-UA Driver] Failed to parse Sparkplug DCMD payload: %v", err)
			return
		}
		payloadTS = spPayload.Timestamp
		for _, m := range spPayload.Metrics {
			metrics = append(metrics, struct {
				Name      string
				Value     interface{}
				DataType  int
				Timestamp int64
			}{
				Name:      m.Name,
				Value:     m.Value,
				DataType:  m.DataType,
				Timestamp: m.Timestamp,
			})
		}
	}

	// Find config
	d.configMu.RLock()
	cfg := d.config
	d.configMu.RUnlock()

	if cfg == nil {
		log.Printf("[OPC-UA Driver] No config loaded, cannot process DCMD")
		return
	}

	// Process each metric
	for _, metric := range metrics {
		// Find tag by alias (metric name)
		var targetTag *models.Tag
		for i := range cfg.Tags {
			alias := cfg.Tags[i].Alias
			// Match with underscores (Sparkplug format) or original alias
			if strings.EqualFold(alias, metric.Name) ||
				strings.EqualFold(strings.ReplaceAll(alias, "-", "_"), metric.Name) {
				targetTag = &cfg.Tags[i]
				break
			}
		}

		if targetTag == nil {
			log.Printf("[OPC-UA Driver] DCMD: Tag '%s' not found", metric.Name)
			continue
		}

		// Create WriteCommand and process
		writeCmd := WriteCommand{
			TagID:    targetTag.ID,
			Code:     targetTag.Code,
			Value:    metric.Value,
			DataType: targetTag.DataType,
		}
		// Sparkplug stamps every metric and payload: the command's time.
		ts := metric.Timestamp
		if ts == 0 {
			ts = payloadTS
		}
		writeCmd.IssuedAt = commands.Millis(ts)
		if writeCmd.IssuedAt == 0 {
			log.Printf("REFUSED DCMD write for tag %d (%s): no timestamp", targetTag.ID, targetTag.Alias)
			d.publishWriteResult(targetTag.ID, false, commands.MissingTimestamp, nil)
			continue
		}

		log.Printf("[OPC-UA Driver] DCMD: Writing to tag %d (%s) = %v", targetTag.ID, targetTag.Alias, metric.Value)

		cmdBytes, _ := json.Marshal(writeCmd)
		d.handleWriteCommand("", cmdBytes)
	}
}

// healthLoop publishes health status periodically
func (d *Driver) healthLoop() {
	defer d.wg.Done()

	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-d.stopChan:
			return
		case <-ticker.C:
			d.configMu.RLock()
			client := d.opcuaClient
			d.configMu.RUnlock()

			status := "offline"
			if client != nil && client.IsConnected() {
				status = "online"
			}

			topic := topics.Health(d.orgID, d.gatewayID)
			d.mqttClient.PublishWithQoS(topic, status, 1, true)
		}
	}
}

// configRefreshLoop periodically reloads configuration to detect new tags
// This allows automatic detection of newly added tags without manual reload
func (d *Driver) configRefreshLoop() {
	defer d.wg.Done()

	// Refresh every 5 minutes (same as Modbus driver)
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	log.Printf("[OPC-UA Driver] Config refresh loop started (5 minute interval)")

	for {
		select {
		case <-d.stopChan:
			return
		case <-ticker.C:
			log.Printf("[OPC-UA Driver] Periodic config refresh - checking for new tags...")
			// Use reloadChan to trigger safe reload in poll loop
			select {
			case d.reloadChan <- struct{}{}:
				log.Printf("[OPC-UA Driver] Config refresh signal sent to poll loop")
			default:
				log.Printf("[OPC-UA Driver] Config refresh already pending, skipping")
			}
		}
	}
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intVal, err := strconv.Atoi(value); err == nil {
			return intVal
		}
	}
	return defaultValue
}

// slugify reduces a name to the canonical topic form. The reduction itself
// lives in internal/naming so the drivers, the ACL builder and the
// historian's SQL cannot drift apart; see the package comment there.
func slugify(s string) string {
	return naming.Slug(s)
}

// shouldPublish checks if the value should be published based on RBE settings
func (d *Driver) shouldPublish(tagID int, value interface{}, quality int) bool {
	// Get previous values for RBE comparison
	d.previousMu.RLock()
	oldValue := d.previousValues[tagID]
	d.previousMu.RUnlock()

	d.prevQualitiesMu.RLock()
	oldQuality := d.previousQualities[tagID]
	d.prevQualitiesMu.RUnlock()

	// Use settings manager for RBE logic
	if d.settingsManager != nil {
		return d.settingsManager.ShouldPublish(tagID, value, oldValue, quality, oldQuality)
	}

	// Fallback: publish only on value or quality change
	if oldValue == nil {
		return true
	}
	return !valuesEqual(oldValue, value) || oldQuality != quality
}

// updateState updates the previous value and quality for RBE
func (d *Driver) updateState(tagID int, value interface{}, quality int) {
	d.previousMu.Lock()
	d.previousValues[tagID] = value
	d.previousMu.Unlock()

	d.prevQualitiesMu.Lock()
	d.previousQualities[tagID] = quality
	d.prevQualitiesMu.Unlock()
}

// valuesEqual compares two values for equality
func valuesEqual(a, b interface{}) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	switch av := a.(type) {
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	case int:
		bv, ok := b.(int)
		return ok && av == bv
	case int8:
		bv, ok := b.(int8)
		return ok && av == bv
	case int16:
		bv, ok := b.(int16)
		return ok && av == bv
	case int32:
		bv, ok := b.(int32)
		return ok && av == bv
	case int64:
		bv, ok := b.(int64)
		return ok && av == bv
	case uint:
		bv, ok := b.(uint)
		return ok && av == bv
	case uint8:
		bv, ok := b.(uint8)
		return ok && av == bv
	case uint16:
		bv, ok := b.(uint16)
		return ok && av == bv
	case uint32:
		bv, ok := b.(uint32)
		return ok && av == bv
	case uint64:
		bv, ok := b.(uint64)
		return ok && av == bv
	case float32:
		bv, ok := b.(float32)
		return ok && av == bv
	case float64:
		bv, ok := b.(float64)
		return ok && av == bv
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	default:
		return fmt.Sprintf("%v", a) == fmt.Sprintf("%v", b)
	}
}
