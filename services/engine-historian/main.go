package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"database/sql"

	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/forward"
	"github.com/ralph/industrial-edge-middleware/internal/gatewayhealth"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

const (
	mqttTopicData      = topics.UNSFilter
	mqttTopicSparkplug = "spBv1.0/#" // Sparkplug B topic
	// A multi-level wildcard, not a single-level one. The health topic now
	// carries the organization — sys/health/{org}/{gateway} — and "+" matches
	// exactly one level: this service would have gone silently blind to every
	// gateway the moment the drivers were updated.
	mqttTopicHealth = topics.HealthFilter
	mqttTopicAlarms = "sys/alarms/#" // Alarm events
)

// valueCache is the part of Redis that the decision to keep a sample depends
// on: the previous value of a tag and when it was last written.
//
// An interface, so the one function that decides whether a reading survives can
// be exercised without a Redis. That function produces an ABSENCE when it is
// wrong — a gap in the historian, which reads as a quiet process — and an
// absence is what nobody goes looking for.
type valueCache interface {
	Get(key string) (string, error)
}

type HistorianService struct {
	mqttClient  *mqtt.Client
	cloudClient *mqtt.Client // Secondary client for MQTT Sync (Forwarding)
	redisClient *redis.Client

	// cache is redisClient in production. Tests substitute it; nothing else
	// does.
	cache    valueCache
	db       *sql.DB
	wg       sync.WaitGroup
	shutdown chan struct{}

	// tags finds a message's tag in memory; history writes tag_history in
	// batches.
	tags *tagDirectory
	// uns finds the tag of a value published on the Unified Namespace, and
	// checks the value arrived on that tag's own topic.
	uns     *uns.Directory
	history *historyWriter
	// shards handles values in parallel, one tag always on the same worker.
	shards *shardPool
	// forwards sends each organization's values to its own external brokers.
	forwards *forward.Manager
	// calc evaluates the calculated tags and the rules (calc.go).
	calc *calcService

	// deviceTagMap tracks which tag IDs have been seen from each Sparkplug
	// device.  Key = "groupID/edgeNodeID/deviceID", Value = set of tag IDs.
	// Used to mark tags offline on DDEATH/NDEATH without a DB query.
	deviceTagMap   map[string]map[int]bool
	deviceTagMapMu sync.RWMutex

	// cloudMu guards cloudClient. Reconfiguration now runs off the MQTT
	// dispatch goroutine (see handleSystemSettingsReload), so the pointer is
	// written concurrently with the forwarding path reading it.
	cloudMu sync.RWMutex

	// The platform's publish mode, read at most every publishModeTTL: it
	// says whether the drivers' Sparkplug metrics are the values to store.
	modeMu sync.Mutex
	mode   models.PublishMode
	modeAt time.Time
}

// publishModeTTL is how long the publish mode read from the settings holds.
const publishModeTTL = 30 * time.Second

// publishMode is the platform's publish mode (dual when it cannot be read).
func (s *HistorianService) publishMode() models.PublishMode {
	s.modeMu.Lock()
	defer s.modeMu.Unlock()
	if !s.modeAt.IsZero() && time.Since(s.modeAt) < publishModeTTL {
		return s.mode
	}
	s.mode, s.modeAt = models.PublishModeDual, time.Now()
	if s.db == nil {
		return s.mode
	}
	var v string
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM global_settings WHERE key = 'publish_mode'`).Scan(&v); err == nil {
		if m := models.PublishMode(v); m.IsValid() {
			s.mode = m
		}
	}
	return s.mode
}

// getCloudClient returns the current cloud forwarder, or nil when disabled.
func (s *HistorianService) getCloudClient() *mqtt.Client {
	s.cloudMu.RLock()
	defer s.cloudMu.RUnlock()
	return s.cloudClient
}

// setCloudClient replaces the cloud forwarder under lock.
func (s *HistorianService) setCloudClient(c *mqtt.Client) {
	s.cloudMu.Lock()
	defer s.cloudMu.Unlock()
	s.cloudClient = c
}

// DataPoint represents a single data point received from MQTT
type DataPoint struct {
	Measurement string
	Tags        map[string]string
	Fields      map[string]interface{}
	Timestamp   int64
	Org         string
	Site        string
	Area        string
	Gateway     string
	Alias       string
}

// MQTTPayload represents the JSON payload from MQTT
type MQTTPayload struct {
	V  interface{} `json:"v"`  // Value (bool, float64, int)
	Ts int64       `json:"ts"` // Timestamp in milliseconds
	Q  int         `json:"q"`  // Quality (0 = GOOD, 1 = UNCERTAIN, 2 = BAD)
}

// TagInfo holds tag configuration loaded from PostgreSQL
type TagInfo struct {
	ID                int
	OrganizationID    int
	Historize         bool
	HistorizeDeadband float64
	// Where the tag is, for the organization's forwards (internal/forward).
	SiteID, AreaID, GatewayID int
	Path                      string // site/area/gateway/alias, slugged
	Alias, Unit               string
}

// GatewayInfo holds gateway hierarchy info
type GatewayInfo struct {
	ID       int
	Name     string
	AreaID   int
	AreaName string
	SiteID   int
	SiteName string
	OrgID    int
	OrgName  string
}

// PreviousValue represents the previous value stored in Redis for deadband comparison
type PreviousValue struct {
	Value   interface{} `json:"v"`
	Quality int         `json:"q"`
}

// RealtimeValue represents the current value stored in Redis for real-time queries
type RealtimeValue struct {
	V  interface{} `json:"v"`  // Value
	Ts int64       `json:"ts"` // Timestamp in milliseconds
	Q  int         `json:"q"`  // Quality (0 = GOOD, 1 = UNCERTAIN, 2 = BAD)
}

const (
	realtimeCacheTTL = 5184000 // 60 days in seconds
	// Retry configuration for connection attempts
	maxRetries   = 30               // Maximum number of retry attempts
	initialDelay = 2 * time.Second  // Initial delay before first retry
	maxDelay     = 30 * time.Second // Maximum delay between retries
)

// retryWithBackoff attempts to execute a function with exponential backoff retry logic.
// It will retry up to maxRetries times with increasing delays between attempts.
func retryWithBackoff(operationName string, operation func() error) error {
	var lastErr error
	delay := initialDelay

	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			log.Printf("[RETRY] %s - attempt %d/%d failed, retrying in %v...",
				operationName, attempt, maxRetries, delay)
			time.Sleep(delay)
			// Exponential backoff with jitter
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

func main() {
	// Load configuration from environment variables
	mqttHost := getEnv("MQTT_HOST", "localhost")
	mqttPort, _ := strconv.Atoi(getEnv("MQTT_PORT", "1883"))
	mqttClientID := getEnv("MQTT_CLIENT_ID", "engine-historian")
	// The broker runs with allow_anonymous false. These were passed to the
	// container and simply never read here, so the historian was refused at
	// CONNECT — "not authorised", retrying forever — on every authenticated
	// deployment: no tag history written, no alarm forwarded to the cloud.
	mqttUsername := getEnv("MQTT_USERNAME", "")
	mqttPassword := getEnv("MQTT_PASSWORD", "")

	redisHost := getEnv("REDIS_HOST", "localhost")
	redisPort, _ := strconv.Atoi(getEnv("REDIS_PORT", "6379"))
	redisPassword := getEnv("REDIS_PASSWORD", "")
	redisDB, _ := strconv.Atoi(getEnv("REDIS_DB", "0"))

	// PostgreSQL configuration
	dbHost := getEnv("DB_HOST", "localhost")
	dbPort, _ := strconv.Atoi(getEnv("DB_PORT", "5432"))
	dbUser := getEnv("DB_USER", "postgres")
	dbPassword := getEnv("DB_PASSWORD", "postgres")
	dbName := getEnv("DB_NAME", "industrial_edge")

	var err error

	// Connect to PostgreSQL with retry logic
	dbConnStr := fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s sslmode=disable",
		dbHost, dbPort, dbUser, dbPassword, dbName)

	var database *sql.DB
	err = retryWithBackoff("Database connection", func() error {
		var err error
		database, err = sql.Open("postgres", dbConnStr)
		if err != nil {
			return fmt.Errorf("failed to open database: %w", err)
		}
		if err := database.Ping(); err != nil {
			return fmt.Errorf("failed to ping database: %w", err)
		}
		return nil
	})
	if err != nil {
		log.Fatalf("Failed to connect to database after retries: %v", err)
	}
	defer database.Close()
	log.Println("Connected to PostgreSQL")

	// Create MQTT client.
	//
	// CleanSession is deliberately false: this is the component that persists
	// process history, and drivers publish at QoS 1. With a clean session the
	// broker keeps no subscription state for us, so everything published while
	// the historian is restarting (deploy, OTA, crash) is delivered to nobody
	// and vanishes from tag_history with no gap marker — a silent hole in the
	// compliance record on every restart. A persistent session lets the broker
	// queue those messages and redeliver them on reconnect.
	mqttCfg := mqtt.Config{
		Host:         mqttHost,
		Port:         mqttPort,
		ClientID:     mqttClientID,
		Username:     mqttUsername,
		Password:     mqttPassword,
		CleanSession: false,
	}
	mqttClient := mqtt.NewClient(mqttCfg)

	// Connect to MQTT broker with retry logic
	log.Printf("Connecting to MQTT broker at %s:%d...", mqttHost, mqttPort)
	err = retryWithBackoff("MQTT broker connection", func() error {
		return mqttClient.Connect()
	})
	if err != nil {
		log.Fatalf("Failed to connect to MQTT broker after retries: %v", err)
	}
	log.Println("Connected to MQTT broker")

	// Create Redis client
	redisClient := redis.NewClient(redis.Config{
		Host:     redisHost,
		Port:     redisPort,
		Password: redisPassword,
		DB:       redisDB,
	})

	// Connect to Redis with retry logic
	log.Printf("Connecting to Redis at %s:%d...", redisHost, redisPort)
	err = retryWithBackoff("Redis connection", func() error {
		return redisClient.Connect()
	})
	if err != nil {
		log.Fatalf("Failed to connect to Redis after retries: %v", err)
	}
	log.Println("Connected to Redis")

	// Create historian service
	service := &HistorianService{
		mqttClient:   mqttClient,
		redisClient:  redisClient,
		db:           database,
		shutdown:     make(chan struct{}),
		deviceTagMap: make(map[string]map[int]bool),
		tags:         newTagDirectory(database),
		uns:          uns.NewDirectory(database),
		history:      newHistoryWriter(database),
		shards:       newShardPool(8, 10000),
		forwards:     forward.NewManager(database),
	}
	service.history.start()

	// Calculated tags and rules: before the namespace subscription, so the
	// first values reach them.
	calcCtx, stopCalc := context.WithCancel(context.Background())
	defer stopCalc()
	service.calc = service.startCalc(calcCtx, mqttClient, &mqttCfg)

	// Initialize Cloud Sync Broker
	service.setupCloudClient()

	// Each organization's forwards to brokers of its own (MES, energy
	// platforms): reloaded when core-api says they changed.
	forwardReload := make(chan struct{}, 1)
	forwardCtx, stopForwards := context.WithCancel(context.Background())
	defer stopForwards()
	go service.forwards.Run(forwardCtx, forwardReload)
	if serr := mqttClient.Subscribe(forward.ReloadTopic, func(string, []byte) {
		select {
		case forwardReload <- struct{}{}:
		default:
		}
	}); serr != nil {
		log.Printf("[FORWARD] subscribe %s: %v", forward.ReloadTopic, serr)
	}

	// Subscribe to data topics
	log.Printf("Subscribing to MQTT topic: %s", mqttTopicData)
	err = retryWithBackoff("Subscribe to data topic", func() error {
		return mqttClient.Subscribe(mqttTopicData, service.dispatchDataMessage)
	})
	if err != nil {
		log.Printf("Warning: Failed to subscribe to data topic after retries: %v", err)
	} else {
		log.Println("Successfully subscribed to data topics")
	}

	// Subscribe to Sparkplug B topics (dual format support)
	log.Printf("Subscribing to MQTT topic: %s", mqttTopicSparkplug)
	if err := mqttClient.Subscribe(mqttTopicSparkplug, service.handleSparkplugMessage); err != nil {
		log.Printf("Warning: Failed to subscribe to Sparkplug topic: %v", err)
	} else {
		log.Println("Successfully subscribed to Sparkplug B topics")
	}

	// Subscribe to health topics (gateway connection events)
	log.Printf("Subscribing to MQTT topic: %s", mqttTopicHealth)
	err = retryWithBackoff("Subscribe to health topic", func() error {
		return mqttClient.Subscribe(mqttTopicHealth, service.handleHealthMessage)
	})
	if err != nil {
		log.Printf("Warning: Failed to subscribe to health topic after retries: %v", err)
	} else {
		log.Println("Successfully subscribed to health topics")
	}

	// Subscribe to alarm topics (forward to cloud)
	log.Printf("Subscribing to MQTT topic: %s", mqttTopicAlarms)
	if err := mqttClient.Subscribe(mqttTopicAlarms, service.handleAlarmMessage); err != nil {
		log.Printf("Warning: Failed to subscribe to alarm topic: %v", err)
	} else {
		log.Println("Successfully subscribed to alarm topics")
	}

	// Subscribe to settings reload topics (for dynamic cloud sync updates)
	log.Println("Subscribing to MQTT topic: sys/command/settings-reload")
	if err := mqttClient.Subscribe("sys/command/settings-reload", service.handleSystemSettingsReload); err != nil {
		log.Printf("Warning: Failed to subscribe to settings reload topic: %v", err)
	} else {
		log.Println("Successfully subscribed to settings reload topic")
	}

	// Wait for shutdown signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	log.Println("Historian service running. Press Ctrl+C to shutdown...")

	<-sigChan
	log.Println("Shutdown signal received, stopping historian service...")

	// Graceful shutdown
	close(service.shutdown)
	mqttClient.Disconnect(1000)
	// What is queued goes in before the database is left, within a limit: a
	// stop must not hang on a database or Redis that no longer answers.
	drained := make(chan struct{})
	go func() {
		service.shards.close()
		service.calc.stop()
		service.history.close()
		close(drained)
	}()
	select {
	case <-drained:
	case <-time.After(30 * time.Second):
		log.Println("[HISTORIAN] stopping with values still queued (the database or Redis is not answering)")
	}
	redisClient.Disconnect()
	service.wg.Wait()

	log.Println("Historian service stopped")
}

func (s *HistorianService) handleHealthMessage(topic string, payload []byte) {
	select {
	case <-s.shutdown:
		return
	default:
	}

	// Both topic shapes: sys/health/{gateway} and sys/health/{org}/{gateway}.
	// This read parts[2] as the gateway, which in the newer shape is the
	// organization — every event was filed against the wrong gateway, and
	// "offline" marked the wrong gateway's tags BAD.
	orgID, gatewayID, ok := topics.ParseHealth(topic)
	if !ok {
		log.Printf("Invalid health topic format: %s", topic)
		return
	}
	// A bare word from a driver or a JSON object from driver-manager. The whole
	// JSON object used to be stored as the status and overflowed the column,
	// so driver failures never reached the event log. An empty payload clears
	// a deleted gateway's retained status and is not an event.
	status, ok := gatewayhealth.ParsePayload(payload)
	if !ok {
		if len(payload) > 0 {
			log.Printf("[HISTORIAN] Ignoring health payload on %s: %.120s", topic, payload)
		}
		return
	}

	log.Printf("[HISTORIAN] Received health event for Gateway %d: %s", gatewayID, status)

	// Get gateway name for historical record (survives gateway deletion)
	var gatewayName string
	var gatewayOrg int
	err := s.db.QueryRowContext(context.Background(),
		`SELECT g.name, COALESCE(s.org_id, 0) FROM gateways g
		 LEFT JOIN areas a ON a.id = g.area_id
		 LEFT JOIN sites s ON s.id = a.site_id
		 WHERE g.id = $1`, gatewayID).Scan(&gatewayName, &gatewayOrg)
	if err != nil {
		// Gone, or unreadable: the event row references the gateway and could
		// not be written either way.
		log.Printf("[HISTORIAN] Ignoring health for gateway %d: %v", gatewayID, err)
		return
	}
	// The organization in the topic must be the gateway's own; otherwise one
	// tenant could write events, and mark tags BAD, for another's gateway.
	if orgID > 0 && gatewayOrg != orgID {
		log.Printf("[HISTORIAN] Ignoring health for gateway %d on %s: it belongs to org %d",
			gatewayID, topic, gatewayOrg)
		return
	}

	// Determine message based on status
	var message string
	switch status {
	case gatewayhealth.StatusOnline:
		message = "Gateway connected"
	case gatewayhealth.StatusError:
		message = "Gateway error"
	default:
		message = "Gateway disconnected"
	}

	// Store system event in PostgreSQL
	// Table schema: (id, time, gateway_id, status, message) — no gateway_name column
	fullMessage := fmt.Sprintf("%s (%s)", message, gatewayName)
	_, err = s.db.Exec(`
		INSERT INTO system_events (gateway_id, status, message)
		VALUES ($1, $2, $3)
	`, gatewayID, status, fullMessage)

	if err != nil {
		log.Printf("[HISTORIAN] ERROR inserting system event to PostgreSQL: %v", err)
	} else {
		log.Printf("[HISTORIAN] Saved system event: Gateway %d (%s) %s", gatewayID, gatewayName, status)
	}

	// ── OFFLINE handling ──────────────────────────────────────────────────
	// When a gateway goes offline, mark ALL its tags as BAD quality in Redis.
	// This works for all driver types: Modbus, OPC-UA, S7, Redis, MQTT.
	// When the gateway comes back online, normal data messages will
	// restore GOOD quality automatically.
	// A driver in error is not reading either: its last values are as stale as
	// an offline one's.
	if status == gatewayhealth.StatusOffline || status == gatewayhealth.StatusError {
		tagIDs, tagErr := s.getGatewayTagIDs(gatewayID)
		if tagErr != nil {
			log.Printf("[HISTORIAN] Failed to get tags for offline gateway %d: %v", gatewayID, tagErr)
		} else {
			log.Printf("[HISTORIAN] Marking %d tags offline for gateway %d", len(tagIDs), gatewayID)
			for _, tagID := range tagIDs {
				s.markTagOffline(tagID)
			}
		}
	}
}

// handleAlarmMessage forwards alarm events to the cloud with proper prefix
// Topic format: sys/alarms/{org_id}/{site}/{area}/{gateway}/{tag}
// Forwarded to: {cloud_mqtt_topic}alarms/{org}/{site}/{area}/{gateway}/{tag}
func (s *HistorianService) handleAlarmMessage(topic string, payload []byte) {
	select {
	case <-s.shutdown:
		return
	default:
	}

	// Parse topic: sys/alarms/{org_id}/{site}/{area}/{gateway}/{tag}
	parts := strings.Split(topic, "/")
	if len(parts) < 7 || parts[0] != "sys" || parts[1] != "alarms" {
		log.Printf("[CLOUD SYNC] Invalid alarm topic format: %s", topic)
		return
	}

	if err := s.alarmOfOrg(parts[2], payload); err != nil {
		log.Printf("[CLOUD SYNC] Alarm on %s not forwarded: %v", topic, err)
		return
	}
	site := parts[3]
	area := parts[4]
	gateway := parts[5]
	tag := parts[6]

	log.Printf("[CLOUD SYNC] Received alarm: %s -> Forwarding to cloud", topic)

	// Get cloud topic prefix from settings (can be empty for no prefix)
	var baseTopic string
	err := s.db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_topic'").Scan(&baseTopic)
	if err != nil && err != sql.ErrNoRows {
		log.Printf("[CLOUD SYNC] Error reading cloud topic prefix: %v", err)
		// Continue with empty baseTopic on error
		baseTopic = ""
	}

	// Ensure base topic ends with slash
	if baseTopic != "" && !strings.HasSuffix(baseTopic, "/") {
		baseTopic += "/"
	}

	// Forward alarm to cloud with proper format
	// Format: {baseTopic}alarms/{site}/{area}/{gateway}/{tag}
	cloudTopic := fmt.Sprintf("%salarms/%s/%s/%s/%s", baseTopic, site, area, gateway, tag)

	if cloud := s.getCloudClient(); cloud != nil {
		if err := cloud.Publish(cloudTopic, string(payload)); err != nil {
			log.Printf("[CLOUD SYNC] Failed to forward alarm to cloud: %v", err)
		} else {
			log.Printf("[CLOUD SYNC] Forwarded alarm to cloud: %s", cloudTopic)
		}
	}
}

// alarmOfOrg is nil when the alarm's tag belongs to the organization in the
// topic, the part of the message the broker checks: the forwarded topic names
// the site and the gateway, and the cloud believes them.
func (s *HistorianService) alarmOfOrg(topicOrg string, payload []byte) error {
	var ev struct {
		TagID int `json:"tag_id"`
	}
	if err := json.Unmarshal(payload, &ev); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var owner int
	if err := s.db.QueryRowContext(ctx, `
		SELECT s.org_id FROM tags t
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE t.id = $1`, ev.TagID).Scan(&owner); err != nil {
		return fmt.Errorf("tag %d: %w", ev.TagID, err)
	}
	if strconv.Itoa(owner) != topicOrg {
		return fmt.Errorf("tag %d is not of organization %s", ev.TagID, topicOrg)
	}
	return nil
}

// dispatchDataMessage hands a value from the Unified Namespace to its tag's
// worker. The key is the one a Sparkplug metric of the same tag gets, so in
// dual publish mode both copies of a value meet on one worker and the second
// is seen as unchanged.
//
// Only values are history: metadata, events and write requests share the
// tree and are not looked at here, nor is the empty retained message that
// clears a topic.
func (s *HistorianService) dispatchDataMessage(topic string, payload []byte) {
	a, ok := topics.ParseUNS(topic)
	if !ok || a.Kind != topics.KindValue || len(payload) == 0 {
		return
	}
	var p unsPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		log.Printf("[HISTORIAN] Failed to parse the payload on %s: %v", topic, err)
		return
	}
	// The topic must be the tag's own: the payload names the tag, the broker
	// only confines a login to its organization's tree.
	t, ok := s.uns.Check(p.TagID, topic)
	if !ok {
		log.Printf("[HISTORIAN] %s: tag %d does not live on this topic — ignored", topic, p.TagID)
		return
	}
	key := naming.Slug(t.OrgName) + "-" + naming.Slug(t.SiteName) + "/" + naming.Slug(t.AreaName) + "-" +
		naming.Slug(t.GatewayName) + "/" + naming.Slug(t.Alias)
	info := tagInfoOf(t)
	s.calc.observe(t.ID, p.V, p.Ts, p.Q)
	s.shards.run(key, func() { s.handleDataMessage(topic, payload, info, p.MQTTPayload) })
}

// unsPayload is the part of a value's payload the historian reads.
type unsPayload struct {
	TagID int `json:"tag_id"`
	MQTTPayload
}

// tagInfoOf is what the historian keeps of a placed tag.
func tagInfoOf(t *uns.Tag) *TagInfo {
	return &TagInfo{ID: t.ID, OrganizationID: t.OrgID, Historize: t.Historize, HistorizeDeadband: t.Deadband,
		SiteID: t.SiteID, AreaID: t.AreaID, GatewayID: t.GatewayID, Path: t.Path(), Alias: t.Alias, Unit: t.Unit}
}

func (s *HistorianService) handleDataMessage(topic string, payload []byte, tagInfo *TagInfo, mqttPayload MQTTPayload) {
	select {
	case <-s.shutdown:
		return
	default:
	}

	// The organization's forwards (a MES, an energy platform) get it, if
	// they take this tag.
	s.forward(tagInfo, mqttPayload.V, mqttPayload.Ts, mqttPayload.Q)

	// The live value of a namespace value is core-api's: it stores it and
	// sends it to the screens (having checked the tag is the topic's). Done
	// here too, every value was written to Redis twice and reached every
	// open screen twice. Sparkplug metrics, which core-api does not decode,
	// still get theirs here (handleMetric).

	// Cloud Sync for Legacy Mode
	// We forward the exact JSON payload if the cloud client is connected,
	// REGARDLESS of Historize or Deadband settings (just like Sparkplug).
	if cloud := s.getCloudClient(); cloud != nil && cloud.IsConnected() {
		var baseTopic string
		s.db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_topic'").Scan(&baseTopic)

		// Ensure base topic ends with a slash if it's not empty
		if baseTopic != "" && !strings.HasSuffix(baseTopic, "/") {
			baseTopic += "/"
		}

		// The namespace topic as it is, under the cloud prefix.
		_ = cloud.Publish(baseTopic+topic, string(payload))
	}

	// Skip if historize is disabled
	if !tagInfo.Historize {
		return
	}

	// Check deadband filter
	if !s.shouldStoreValueAt(tagInfo, mqttPayload.V, mqttPayload.Q, sampleTimestamp(time.Now, mqttPayload.Ts)) {
		// Value within deadband, skip storing
		return
	}

	floatValue, ok := historianFloat(mqttPayload.V)
	if !ok {
		log.Printf("[HISTORIAN] tag %d: non-numeric value %v (%T) — not historised",
			tagInfo.ID, mqttPayload.V, mqttPayload.V)
		return
	}

	ts := sampleTimestamp(time.Now, mqttPayload.Ts)

	// Persist FIRST: the deadband baseline may only advance for a sample that
	// actually reached the database, otherwise a transient DB outage silently
	// suppresses the values that follow it.
	v, q := mqttPayload.V, mqttPayload.Q
	s.saveToPostgreSQL(tagInfo.ID, floatValue, ts, q, "mqtt", func() { s.storePreviousValueAt(tagInfo.ID, v, q, ts) })
}

// handleSystemSettingsReload triggered when the web-ui publishes to sys/command/settings-reload
// Used to reconnect/disconnect the cloud sync broker dynamically.
func (s *HistorianService) handleSystemSettingsReload(topic string, payload []byte) {
	log.Println("[HISTORIAN] Received settings reload command. Re-evaluating Cloud Sync connection...")
	// Run off the MQTT dispatch goroutine. setupCloudClient retries a broker
	// connection with backoff for up to ~15 minutes; paho dispatches messages in
	// order on a single goroutine, so doing this inline froze ALL ingestion
	// (uns/#, spBv1.0/#, sys/health/+) for that whole period — long enough for
	// the broker to drop the client on a missed keepalive and lose every value
	// published meanwhile.
	go s.setupCloudClient()
	s.modeMu.Lock()
	s.modeAt = time.Time{}
	s.modeMu.Unlock()
}

// setupCloudClient reads global settings and configures the external MQTT forwarder
func (s *HistorianService) setupCloudClient() {
	var syncEnabledStr, host, portStr, username, password string

	s.db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_sync_enabled'").Scan(&syncEnabledStr)
	syncEnabled := (syncEnabledStr == "true")

	// If disabled or empty, ensure disconnected
	if !syncEnabled {
		if cloud := s.getCloudClient(); cloud != nil && cloud.IsConnected() {
			log.Println("[CLOUD SYNC] Disconnecting from Cloud Broker (Feature Disabled)")
			cloud.Disconnect(250)
		}
		s.setCloudClient(nil)
		return
	}

	// Read connection params
	s.db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_host'").Scan(&host)
	s.db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_port'").Scan(&portStr)
	s.db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_username'").Scan(&username)
	s.db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_password'").Scan(&password)
	// core-api stores it encrypted (upsertSetting): sent as stored, the
	// broker refused every login.
	if plain, err := crypto.Decrypt(password); err == nil {
		password = plain
	}

	port, err := strconv.Atoi(portStr)
	if err != nil || port == 0 {
		port = 1883
	}

	if host == "" {
		log.Println("[CLOUD SYNC] Enabled, but no host configured. Skipping.")
		return
	}

	// If already connected to the SAME host, do nothing. For simplicity, we just rebuild it.
	if cloud := s.getCloudClient(); cloud != nil && cloud.IsConnected() {
		cloud.Disconnect(250)
	}

	log.Printf("[CLOUD SYNC] Initializing connection to %s:%d...", host, port)

	cloudClientID := fmt.Sprintf("edge-sync-%d", time.Now().Unix())
	// Build into a local first and publish it only once connected, so the
	// forwarding path never observes a half-initialised client.
	cloud := mqtt.NewClient(mqtt.Config{
		Host:     host,
		Port:     port,
		Scheme:   mqtt.SchemeForPort(port),
		Username: username,
		Password: password,
		ClientID: cloudClientID,
	})

	// Try to connect with retry logic (use a shorter timeout for cloud connection)
	err = retryWithBackoff("[CLOUD SYNC] Cloud MQTT connection", func() error {
		return cloud.Connect()
	})
	if err != nil {
		log.Printf("[CLOUD SYNC] WARNING - Failed to connect to External Cloud Broker after retries: %v", err)
		log.Printf("[CLOUD SYNC] Will retry connection in background...")
		s.setCloudClient(nil)
		// Start background retry goroutine
		s.wg.Add(1)
		go s.maintainCloudConnection(host, port, username, password)
		return
	}
	s.setCloudClient(cloud)

	log.Println("[CLOUD SYNC] Successfully connected to External Cloud Broker")

	// Subscribe to incoming commands from the cloud broker (Cloud -> Edge)
	// We listen on the base topic + cmd/# and forward it directly to the local broker
	var baseTopic string
	s.db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_topic'").Scan(&baseTopic)
	if baseTopic != "" && !strings.HasSuffix(baseTopic, "/") {
		baseTopic += "/"
	}

	cmdTopic := fmt.Sprintf("%scmd/#", baseTopic)
	log.Printf("[CLOUD SYNC] Subscribing to Cloud Command Topic: %s", cmdTopic)

	_ = cloud.Subscribe(cmdTopic, func(topic string, payload []byte) {
		// {baseTopic}cmd/... -> cmd/..., only for an organization that
		// accepts writes from the cloud (cloud_commands.go).
		s.forwardCloudCommand(baseTopic, topic, payload)
	})
}

// maintainCloudConnection continuously attempts to reconnect to the cloud MQTT broker
// Runs in a separate goroutine when initial connection fails
func (s *HistorianService) maintainCloudConnection(host string, port int, username, password string) {
	defer s.wg.Done()

	ticker := time.NewTicker(30 * time.Second) // Retry every 30 seconds
	defer ticker.Stop()

	for {
		select {
		case <-s.shutdown:
			log.Println("[CLOUD SYNC] Background reconnection task stopped")
			return
		case <-ticker.C:
			// Check if cloud sync is still enabled
			var syncEnabledStr string
			err := s.db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_sync_enabled'").Scan(&syncEnabledStr)
			if err != nil || syncEnabledStr != "true" {
				// Cloud sync disabled, stop trying
				return
			}

			// Already connected?
			if existing := s.getCloudClient(); existing != nil && existing.IsConnected() {
				return
			}

			log.Printf("[CLOUD SYNC] Attempting reconnection to %s:%d...", host, port)

			cloudClientID := fmt.Sprintf("edge-sync-%d", time.Now().Unix())
			cloud := mqtt.NewClient(mqtt.Config{
				Host:     host,
				Port:     port,
				Scheme:   mqtt.SchemeForPort(port),
				Username: username,
				Password: password,
				ClientID: cloudClientID,
			})

			if err := cloud.Connect(); err != nil {
				log.Printf("[CLOUD SYNC] Reconnection failed: %v", err)
				s.setCloudClient(nil)
				continue
			}
			s.setCloudClient(cloud)

			log.Println("[CLOUD SYNC] Successfully reconnected to Cloud Broker")

			// Re-subscribe to command topic
			var baseTopic string
			s.db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_topic'").Scan(&baseTopic)
			if baseTopic != "" && !strings.HasSuffix(baseTopic, "/") {
				baseTopic += "/"
			}

			cmdTopic := fmt.Sprintf("%scmd/#", baseTopic)
			_ = cloud.Subscribe(cmdTopic, func(topic string, payload []byte) {
				s.forwardCloudCommand(baseTopic, topic, payload)
			})

			return // Connected successfully, exit reconnection loop
		}
	}
}

// handleSparkplugMessage handles incoming Sparkplug B messages
// Topic format: spBv1.0/{group_id}/{message_type}/{edge_node_id}/{device_id}
func (s *HistorianService) handleSparkplugMessage(topic string, payload []byte) {
	select {
	case <-s.shutdown:
		return
	default:
	}

	// Parse Sparkplug B topic
	topicInfo, err := sparkplug.ParseTopic(topic)
	if err != nil {
		// Not a valid Sparkplug topic, ignore
		return
	}

	// ── Handle DEATH messages ─────────────────────────────────────────────
	// When a device/node goes offline, mark all its known tags as BAD quality
	// in Redis so the trend shows N/A instead of stale data.
	if topicInfo.MessageType == sparkplug.MessageTypeDDEATH {
		deviceKey := fmt.Sprintf("%s/%s/%s", topicInfo.GroupID, topicInfo.EdgeNodeID, topicInfo.DeviceID)
		log.Printf("[HISTORIAN] Sparkplug DDEATH received for %s — marking tags offline", deviceKey)
		s.markDeviceTagsOffline(deviceKey)
		return
	}
	if topicInfo.MessageType == sparkplug.MessageTypeNDEATH {
		// NDEATH is a NODE-level topic (spBv1.0/{group}/NDEATH/{node}), so
		// DeviceID is empty. Building the usual "group/node/device" key
		// produced "group/node/" — which matches nothing in deviceTagMap, so
		// an entire edge node dying marked NOTHING offline: the dashboard kept
		// showing its last values and the trend drew a straight line across
		// the outage, indistinguishable from a stable process.
		log.Printf("[HISTORIAN] Sparkplug NDEATH received for %s/%s — marking every device of the node offline",
			topicInfo.GroupID, topicInfo.EdgeNodeID)
		s.markNodeTagsOffline(topicInfo.GroupID, topicInfo.EdgeNodeID)
		return
	}

	// Only process DDATA (data) messages from here on
	if topicInfo.MessageType != sparkplug.MessageTypeDDATA {
		return
	}

	// An OpenEdge driver's edge node (group org-{id}, node {gateway}_{id}):
	// its metrics are aliased by tag id, and the same values come on the
	// namespace unless the platform publishes Sparkplug only — then these
	// are the ones to store, otherwise they would be stored twice.
	orgID, isOrg := sparkplug.ParseGroupID(topicInfo.GroupID)
	gatewayID, isGateway := sparkplug.ParseEdgeNodeID(topicInfo.EdgeNodeID)
	openedge := isOrg && isGateway
	ingest := !openedge || s.publishMode() == models.PublishModeSparkplugOnly

	// Decode Protobuf payload (Sparkplug B official format)
	sparkplugPayload, err := sparkplug.DecodePayloadProtobuf(payload)
	if err != nil {
		log.Printf("[HISTORIAN] Failed to decode Sparkplug Protobuf payload: %v", err)
		return
	}

	// Device key for tracking which tags belong to this device
	deviceKey := fmt.Sprintf("%s/%s/%s", topicInfo.GroupID, topicInfo.EdgeNodeID, topicInfo.DeviceID)

	// Process each metric - look up tags by alias directly
	for i := range sparkplugPayload.Metrics {
		if !ingest {
			break
		}
		metric := sparkplugPayload.Metrics[i]
		group, node, payloadTs := topicInfo.GroupID, topicInfo.EdgeNodeID, sparkplugPayload.Timestamp
		if openedge {
			if metric.Alias == 0 || metric.Alias > uint64(math.MaxInt32) {
				continue
			}
			tagID := int(metric.Alias)
			s.shards.run(fmt.Sprintf("tag/%d", tagID), func() {
				s.handleMetric(func() (*TagInfo, error) { return s.tags.byGateway(orgID, gatewayID, tagID) },
					deviceKey, &metric, payloadTs)
			})
			continue
		}
		if metric.Name == "" {
			continue
		}
		key := topicInfo.GroupID + "/" + topicInfo.EdgeNodeID + "/" + naming.Slug(metric.Name)
		s.shards.run(key, func() {
			s.handleMetric(func() (*TagInfo, error) { return s.getTagInfoByAlias(metric.Name, group, node) },
				deviceKey, &metric, payloadTs)
		})
	}

	// Cloud Sync: Forward the entire RAW Sparkplug B payload ONCE per message (not per metric)
	// This must be OUTSIDE the metrics loop to avoid duplicate publishes
	if cloud := s.getCloudClient(); cloud != nil && cloud.IsConnected() {
		var baseTopic string
		s.db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_topic'").Scan(&baseTopic)

		// Ensure base topic ends with a slash if it's not empty
		if baseTopic != "" && !strings.HasSuffix(baseTopic, "/") {
			baseTopic += "/"
		}

		// Always append the standard Sparkplug B structure to whatever custom prefix the user provided
		// Topic example: <UserPrefix/>spBv1.0/DDATA/Area1/Inverter1
		cloudTopic := fmt.Sprintf("%sspBv1.0/%s/%s/%s/%s", baseTopic, topicInfo.MessageType, topicInfo.GroupID, topicInfo.EdgeNodeID, topicInfo.DeviceID)
		_ = cloud.Publish(cloudTopic, string(payload))
	}
}

// handleMetric stores one Sparkplug metric (on its tag's worker).
func (s *HistorianService) handleMetric(resolve func() (*TagInfo, error), deviceKey string, metric *sparkplug.Metric, payloadTs int64) {

	// Convert quality from Sparkplug to legacy format
	legacyQuality := sparkplug.ConvertSparkplugToLegacyQuality(metric.Quality)

	// The metric's tag, in the publishing edge node's scope.
	tagInfo, err := resolve()
	if err != nil {
		// Tag not found - skip silently (reduces log noise)
		return
	}

	// Track this tag under its device for DEATH handling
	s.trackDeviceTag(deviceKey, tagInfo.ID)
	s.calc.observe(tagInfo.ID, metric.Value, sampleTimestamp(time.Now, metric.Timestamp, payloadTs), legacyQuality)
	s.forward(tagInfo, metric.Value, sampleTimestamp(time.Now, metric.Timestamp, payloadTs), sparkplug.ConvertSparkplugToLegacyQuality(metric.Quality))

	// Prefer the metric's own timestamp, then the payload's, then now.
	timestamp := sampleTimestamp(time.Now, metric.Timestamp, payloadTs)

	// Store in Redis for real-time queries
	mqttPayload := MQTTPayload{
		V:  metric.Value,
		Ts: timestamp,
		Q:  legacyQuality,
	}
	if s.storeRealtimeValue(tagInfo.ID, mqttPayload) {
		s.broadcastRealtimeUpdate(tagInfo.OrganizationID, tagInfo.ID, mqttPayload)
	}

	// Skip only if historization is disabled. Bad/uncertain quality is NOT
	// skipped here: it must flow through to saveToPostgreSQL so a NULL
	// 'offline' gap is recorded — same behavior as the namespace path.
	// (Previously this also skipped on quality != 0, so in dual/sparkplug
	// mode comms failures left no gap in the history chart.)
	if !tagInfo.Historize {
		return
	}

	// Calculate deadband AFTER Cloud Sync so the Cloud receives highly granular data and can decide locally.
	if !s.shouldStoreValueAt(tagInfo, metric.Value, legacyQuality, timestamp) {
		return
	}

	floatValue, ok := historianFloat(metric.Value)
	if !ok {
		log.Printf("[HISTORIAN] tag %d: non-numeric Sparkplug metric %v (%T) — not historised",
			tagInfo.ID, metric.Value, metric.Value)
		return
	}

	// Persist FIRST, then advance the deadband baseline — only for a sample
	// that actually reached the database (see the legacy path).
	id, v, q, ts := tagInfo.ID, metric.Value, legacyQuality, timestamp
	s.saveToPostgreSQL(id, floatValue, ts, q, "sparkplug_b", func() { s.storePreviousValueAt(id, v, q, ts) })
}

// saveToPostgreSQL queues a data point for tag_history (written in
// batches by historyWriter). If quality is BAD (>0) the row is an explicit
// NULL, a gap in the chart. saved runs once the row is committed, never for
// a row that failed: advancing the deadband baseline for a sample that was
// never persisted suppressed the following samples as "unchanged" and made
// the hole in tag_history outlast the outage.
func (s *HistorianService) saveToPostgreSQL(tagID int, value float64, timestampMs int64, quality int, source string, saved func()) {
	row := historyRow{at: time.UnixMilli(timestampMs), tagID: tagID, source: source}
	if quality > 0 {
		row.source = "offline"
	} else {
		row.value = sql.NullFloat64{Float64: value, Valid: true}
	}
	row.done = func(err error) {
		if err == nil && saved != nil {
			saved()
		}
	}
	s.history.add(row)
}

// getGatewayInfo retrieves gateway hierarchy info from PostgreSQL, with Redis caching
func (s *HistorianService) getGatewayInfo(gatewayID int) (*GatewayInfo, error) {
	// Cache key
	cacheKey := fmt.Sprintf("gateway_info:%d", gatewayID)
	cached, err := s.redisClient.Get(cacheKey)
	if err == nil && cached != "" {
		var gwInfo GatewayInfo
		if err := json.Unmarshal([]byte(cached), &gwInfo); err == nil {
			return &gwInfo, nil
		}
	}

	// Query DB
	query := `
		SELECT g.id, g.name, a.id, a.name, s.id, s.name, o.id, o.name
		FROM gateways g
		JOIN areas a ON g.area_id = a.id
		JOIN sites s ON a.site_id = s.id
		JOIN organizations o ON s.org_id = o.id
		WHERE g.id = $1
	`

	var gwInfo GatewayInfo
	err = s.db.QueryRow(query, gatewayID).Scan(
		&gwInfo.ID, &gwInfo.Name,
		&gwInfo.AreaID, &gwInfo.AreaName,
		&gwInfo.SiteID, &gwInfo.SiteName,
		&gwInfo.OrgID, &gwInfo.OrgName,
	)
	if err != nil {
		return nil, err
	}

	// Cache
	gwInfoJSON, _ := json.Marshal(gwInfo)
	s.redisClient.Set(cacheKey, string(gwInfoJSON), 60*time.Second)

	return &gwInfo, nil
}

// getTagInfoByAlias resolves a Sparkplug metric name to a tag, scoped to the
// edge node that published it.
//
// tags.alias has no unique constraint, so a bare `WHERE LOWER(alias) = ...`
// matched across the whole platform: if two tenants both had a tag named
// "Temperature", every DDATA metric resolved to whichever row Postgres happened
// to return first. One tenant's readings were then written into tag_history
// under the other tenant's tag_id and broadcast on their realtime channel —
// permanent, silent cross-tenant corruption of the process record.
//
// groupID ({org}-{site}) and edgeNodeID ({area}-{gateway}) come from the topic,
// so the lookup is pinned to the exact gateway. The SQL expressions mirror
// sparkplug.slugify (trim, lowercase, ' ' and '_' -> '-') — keep them in sync.
func (s *HistorianService) getTagInfoByAlias(alias, groupID, edgeNodeID string) (*TagInfo, error) {
	return s.tags.byNode(alias, groupID, edgeNodeID)
}

// shouldStoreValue checks if the value should be stored based on quality and deadband filtering.
// Quality codes: 0 = GOOD, 1 = UNCERTAIN, 2 = BAD
// Logic: always store on BAD quality, quality change, or value change exceeding deadband.
// cacheOrRedis returns the substituted cache when there is one, and the real
// client otherwise. Written this way rather than assigning cache at
// construction because the service is built in several places and one of them
// would have been missed — which would be a nil interface and a panic on the
// first sample.
func (s *HistorianService) cacheOrRedis() valueCache {
	if s.cache != nil {
		return s.cache
	}
	return s.redisClient
}

func (s *HistorianService) shouldStoreValue(tagInfo *TagInfo, newValue interface{}, newQuality int) bool {
	return s.shouldStoreValueAt(tagInfo, newValue, newQuality, time.Now().UnixMilli())
}

// shouldStoreValueAt decides on a sample taken at sampleMs (epoch ms).
//
// The periodic floor below was measured on the server clock: "has it been 30
// seconds since the last write". A device that sends its readings in a batch —
// a meter delivering four hours of quarter-hourly values in one message — had
// every reading after the first arrive within the same second, and every one
// that had not moved past the deadband was thrown away, though they are
// fifteen minutes apart. The floor is now measured between the samples' own
// times; for a live tag the two clocks are the same.
func (s *HistorianService) shouldStoreValueAt(tagInfo *TagInfo, newValue interface{}, newQuality int, sampleMs int64) bool {
	// Always store BAD/UNCERTAIN quality to create visible gaps in charts
	if newQuality > 0 {
		return true
	}
	// A sample older than the last one written fills a gap behind it (a
	// late batch, a replayed spool): it is history nobody has, so it is kept
	// whatever the deadband says about the newer value it is compared with —
	// unless that very sample is already there. A device that resends its
	// batch, or a QoS 1 redelivery, would otherwise write every past reading
	// twice.
	if last, ok := s.lastStoreMs(tagInfo.ID); ok && sampleMs < last {
		return !s.hasSampleAt(tagInfo.ID, sampleMs)
	}

	// Retrieve previous value from Redis for comparison
	prevValueKey := fmt.Sprintf("prev_value:%d", tagInfo.ID)
	cached, err := s.cacheOrRedis().Get(prevValueKey)
	if err != nil || cached == "" {
		// No previous value recorded yet — always store the first occurrence
		return true
	}

	var prevValue PreviousValue
	if err := json.Unmarshal([]byte(cached), &prevValue); err != nil {
		return true
	}

	// Always store when quality transitions (e.g., BAD → GOOD recovery)
	if prevValue.Quality != newQuality {
		return true
	}

	// If deadband is not configured (≤ 0), store only on actual value change (on-change storage)
	if tagInfo.HistorizeDeadband <= 0 {
		changed := s.hasValueChanged(prevValue.Value, newValue)
		if changed {
			return true
		}
		// PRODUCTION FIX: Force periodic storage even if value hasn't changed
		// Check if last store was more than 30 seconds ago
		lastStoreKey := fmt.Sprintf("last_store:%d", tagInfo.ID)
		lastStoreStr, _ := s.cacheOrRedis().Get(lastStoreKey)
		if lastStoreStr == "" {
			// No timestamp recorded, store now
			return true
		}
		lastStoreMs, _ := strconv.ParseInt(lastStoreStr, 10, 64)
		if sampleMs-lastStoreMs > 30000 { // 30 seconds between samples
			return true
		}
		return false
	}

	// Apply configured numeric deadband
	exceeded := s.exceedsDeadband(prevValue.Value, newValue, tagInfo.HistorizeDeadband)
	if exceeded {
		return true
	}
	// PRODUCTION FIX: For tags with deadband, also enforce periodic storage (30 seconds)
	lastStoreKey := fmt.Sprintf("last_store:%d", tagInfo.ID)
	lastStoreStr, _ := s.cacheOrRedis().Get(lastStoreKey)
	if lastStoreStr == "" {
		return true
	}
	lastStoreMs, _ := strconv.ParseInt(lastStoreStr, 10, 64)
	if sampleMs-lastStoreMs > 30000 { // 30 seconds between samples
		return true
	}
	return false
}

// hasSampleAt reports whether tag_history already holds a row for the tag at
// exactly sampleMs. Asked only for samples older than the last one written,
// so live traffic never pays for it.
func (s *HistorianService) hasSampleAt(tagID int, sampleMs int64) bool {
	if s.db == nil {
		return false
	}
	var exists bool
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM tag_history WHERE tag_id = $1 AND time = $2)`,
		tagID, time.UnixMilli(sampleMs)).Scan(&exists)
	return err == nil && exists
}

// lastStoreMs is the sample time of the tag's last written value.
func (s *HistorianService) lastStoreMs(tagID int) (int64, bool) {
	v, err := s.cacheOrRedis().Get(fmt.Sprintf("last_store:%d", tagID))
	if err != nil || v == "" {
		return 0, false
	}
	ms, err := strconv.ParseInt(v, 10, 64)
	return ms, err == nil
}

// hasValueChanged returns true if the new value differs from the previous value.
func (s *HistorianService) hasValueChanged(prev, new interface{}) bool {
	// Same coercion as exceedsDeadband: compare numerics as float64 so a
	// Sparkplug int32 is not treated as "different kind" from the float64 that
	// came back out of Redis.
	if prevNum, ok := numericValue(prev); ok {
		if newNum, ok := numericValue(new); ok {
			return newNum != prevNum
		}
		if nb, ok := new.(bool); ok {
			boolAsFloat := 0.0
			if nb {
				boolAsFloat = 1.0
			}
			return boolAsFloat != prevNum
		}
		return true
	}

	if prevBool, ok := prev.(bool); ok {
		if nb, ok := new.(bool); ok {
			return nb != prevBool
		}
		if nn, ok := numericValue(new); ok {
			return (nn >= 0.5) != prevBool
		}
		return true
	}

	return fmt.Sprintf("%v", prev) != fmt.Sprintf("%v", new)
}

// numericValue coerces any Go numeric a driver or Sparkplug decoder may produce
// into float64.
//
// Previous values round-trip through Redis as JSON, so they always come back as
// float64, while Sparkplug metrics decode to int32/int64/float32. The deadband
// and change checks below asserted on the concrete type, so every Sparkplug
// comparison hit "type mismatch -> store", silently disabling historize_deadband
// and report-by-exception on that path: a motionless 1 Hz tag with a deadband of
// 5.0 still wrote ~86k rows/day, and in dual publish mode each change produced
// two rows at the same timestamp, double-counting every aggregate.
func numericValue(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	}
	return 0, false
}

// exceedsDeadband checks if the new value exceeds the deadband from the previous value.
func (s *HistorianService) exceedsDeadband(prev, new interface{}, deadband float64) bool {
	// Numeric comparison is done in float64 regardless of the concrete types on
	// either side (see numericValue).
	if prevNum, ok := numericValue(prev); ok {
		if newNum, ok := numericValue(new); ok {
			return math.Abs(newNum-prevNum) >= deadband
		}
		return true // genuinely different kinds of value — store it
	}

	if prevBool, ok := prev.(bool); ok {
		newBool, ok := new.(bool)
		if !ok {
			return true
		}
		return newBool != prevBool
	}

	// Unknown type, store the value
	return true
}

// storePreviousValue stores the previous value in Redis for deadband comparison
func (s *HistorianService) storePreviousValue(tagID int, value interface{}, quality int) {
	s.storePreviousValueAt(tagID, value, quality, time.Now().UnixMilli())
}

// storePreviousValueAt records the baseline for the next decision, stamped
// with the sample's own time. A backfilled sample older than the baseline
// does not move it back: the newest value stays the one compared against.
func (s *HistorianService) storePreviousValueAt(tagID int, value interface{}, quality int, sampleMs int64) {
	if last, ok := s.lastStoreMs(tagID); ok && sampleMs < last {
		return
	}
	prevValueKey := fmt.Sprintf("prev_value:%d", tagID)
	prevValue := PreviousValue{Value: value, Quality: quality}
	prevValueJSON, _ := json.Marshal(prevValue)
	// Store with no expiration (will be overwritten on next value)
	s.redisClient.Set(prevValueKey, string(prevValueJSON), 0)
	// Store last save timestamp for periodic storage (PRODUCTION FIX)
	lastStoreKey := fmt.Sprintf("last_store:%d", tagID)
	s.redisClient.Set(lastStoreKey, strconv.FormatInt(sampleMs, 10), 0)
}

// storeRealtimeValue stores the current value in Redis for real-time queries.
//
// It reports false, and leaves the stored value alone, when the sample is
// older than the one already there: a batch of past readings, or a late one,
// must not replace the current value with a reading from hours ago.
func (s *HistorianService) storeRealtimeValue(tagID int, payload MQTTPayload) bool {
	realtimeKey := fmt.Sprintf("realtime:%d", tagID)
	if payload.Ts > 0 {
		if cur, err := s.cacheOrRedis().Get(realtimeKey); err == nil && cur != "" {
			var prev RealtimeValue
			if json.Unmarshal([]byte(cur), &prev) == nil && prev.Ts > payload.Ts {
				return false
			}
		}
	}
	realtimeValue := RealtimeValue{
		V:  payload.V,
		Ts: payload.Ts,
		Q:  payload.Q,
	}
	realtimeJSON, _ := json.Marshal(realtimeValue)
	// Store with 60 day TTL
	s.redisClient.Set(realtimeKey, string(realtimeJSON), time.Duration(realtimeCacheTTL)*time.Second)
	return true
}

// broadcastRealtimeUpdate publishes the update to Redis Pub/Sub
func (s *HistorianService) broadcastRealtimeUpdate(orgID int, tagID int, payload MQTTPayload) {
	channel := fmt.Sprintf("realtime_updates:%d", orgID)
	message := map[string]interface{}{
		"tag_id": tagID,
		"v":      payload.V,
		"ts":     payload.Ts,
		"q":      payload.Q,
	}
	messageJSON, _ := json.Marshal(message)
	if err := s.redisClient.Publish(channel, string(messageJSON)); err != nil {
		log.Printf("Failed to publish real-time update to Redis: %v", err)
	}
}

// ── DEATH / OFFLINE helpers ──────────────────────────────────────────────

// trackDeviceTag records that a tag ID was seen from a Sparkplug device.
// Called during DDATA processing to build the device→tags mapping.
func (s *HistorianService) trackDeviceTag(deviceKey string, tagID int) {
	s.deviceTagMapMu.Lock()
	defer s.deviceTagMapMu.Unlock()
	if s.deviceTagMap[deviceKey] == nil {
		s.deviceTagMap[deviceKey] = make(map[int]bool)
	}
	s.deviceTagMap[deviceKey][tagID] = true
}

// markDeviceTagsOffline marks all known tags of a Sparkplug device as BAD
// quality in Redis.  Called when DDEATH/NDEATH is received.
func (s *HistorianService) markDeviceTagsOffline(deviceKey string) {
	s.deviceTagMapMu.RLock()
	tagIDs := s.deviceTagMap[deviceKey]
	s.deviceTagMapMu.RUnlock()

	if len(tagIDs) == 0 {
		// No DB fallback exists here: tags become known only once a value has
		// been seen from the device (trackDeviceTag).
		log.Printf("[HISTORIAN] No tracked tags for device %s — nothing to mark offline", deviceKey)
		return
	}

	for tagID := range tagIDs {
		s.markTagOffline(tagID)
	}
	log.Printf("[HISTORIAN] Marked %d tags offline for Sparkplug device %s", len(tagIDs), deviceKey)
}

// markNodeTagsOffline marks every device belonging to one edge node offline.
// Called on NDEATH, which announces the death of the whole node rather than a
// single device, so every "group/node/*" entry has to be swept.
func (s *HistorianService) markNodeTagsOffline(groupID, edgeNodeID string) {
	prefix := fmt.Sprintf("%s/%s/", groupID, edgeNodeID)

	s.deviceTagMapMu.RLock()
	var keys []string
	for k := range s.deviceTagMap {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	s.deviceTagMapMu.RUnlock()

	if len(keys) == 0 {
		log.Printf("[HISTORIAN] NDEATH for %s but no devices are tracked for it yet", prefix)
		return
	}
	for _, k := range keys {
		s.markDeviceTagsOffline(k)
	}
}

// markTagOffline does two things when a tag goes offline:
// 1. Updates Redis realtime value with BAD quality (frontend shows N/A)
// 2. Stores a NULL-value "offline marker" in tag_history (trend shows gap)
//
// Duplicate protection: if the tag is already marked offline in Redis
// (quality > 0), skip the DB marker to avoid flooding tag_history.
func (s *HistorianService) markTagOffline(tagID int) {
	realtimeKey := fmt.Sprintf("realtime:%d", tagID)
	cached, err := s.redisClient.Get(realtimeKey)

	alreadyOffline := false
	if err == nil && cached != "" {
		var rv RealtimeValue
		if err := json.Unmarshal([]byte(cached), &rv); err == nil {
			alreadyOffline = rv.Q > 0

			// ── 1. Update Redis realtime quality ────────────────────────
			rv.Q = 2 // BAD — 1 is UNCERTAIN, and the synoptic widgets only
			//          flag >= 2, so a dead device used to render as a normal
			//          value on the mimic the operator watches.
			// Keep the last reading time: stamping now() would make a
			// redelivered retained sample look older than the offline mark,
			// and storeRealtimeValue would then refuse to restore GOOD
			// quality when the gateway comes back.
			rvJSON, _ := json.Marshal(rv)
			s.redisClient.Set(realtimeKey, string(rvJSON), time.Duration(realtimeCacheTTL)*time.Second)
		}
	}

	// ── 2. Store ONE offline marker in PostgreSQL (skip if already offline)
	if !alreadyOffline {
		_, dbErr := s.db.Exec(`
			INSERT INTO tag_history (time, tag_id, value, source)
			VALUES (NOW(), $1, NULL, 'offline')
		`, tagID)
		if dbErr != nil {
			log.Printf("[HISTORIAN] Failed to save offline marker for tag %d: %v", tagID, dbErr)
		}
		log.Printf("[HISTORIAN] Tag %d marked offline: Redis quality=BAD + DB gap marker", tagID)
	}
}

// getGatewayTagIDs returns all tag IDs belonging to a gateway.
// Used by the health handler to mark all tags offline when a gateway disconnects.
func (s *HistorianService) getGatewayTagIDs(gatewayID int) ([]int, error) {
	query := `SELECT id FROM tags WHERE gateway_id = $1`
	rows, err := s.db.Query(query, gatewayID)
	if err != nil {
		return nil, fmt.Errorf("query error: %w", err)
	}
	defer rows.Close()

	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan error: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// forward hands a value to the forwards of the tag's organization.
func (s *HistorianService) forward(t *TagInfo, v interface{}, ts int64, q int) {
	if s.forwards == nil {
		return
	}
	// The forward names the value by its place in the namespace, whichever
	// way it arrived (a Sparkplug metric knows only its gateway).
	path := t.Path
	if u, ok := s.uns.Tag(t.OrganizationID, t.ID); ok {
		path = u.Path()
	}
	if path == "" {
		return
	}
	s.forwards.Send(&forward.Value{OrgID: t.OrganizationID, SiteID: t.SiteID, AreaID: t.AreaID, GatewayID: t.GatewayID,
		TagID: t.ID, Path: path, Alias: t.Alias, Unit: t.Unit, V: v, Ts: ts, Q: q})
}
