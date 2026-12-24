package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"database/sql"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/forward"
	"github.com/ralph/industrial-edge-middleware/internal/gatewayhealth"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
	"github.com/ralph/industrial-edge-middleware/internal/spool"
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

	// intake.go: what stops first, and what does not hold up the values.
	intake     intake
	events     chan func()
	eventsDone chan struct{}
	cloudQueue chan cloudMessage
	// unrecorded is the status each gateway (by topic) was last heard in while
	// the database could not be asked. Of the events' goroutine.
	unrecorded map[string]string

	// base decides on the live values, replayed on the messages that waited
	// on disk for a database (baseline.go).
	base, replayed baselines

	topicLog, eventLog, cloudLog, textLog throttled

	// clockLog is when each gateway was last said to have a wrong clock.
	clockMu  sync.Mutex
	clockLog map[int]time.Time

	// aliases names the metrics of the Sparkplug nodes of others.
	aliases aliases
	// send publishes a message at QoS 0, not retained.
	send func(topic string, payload []byte) error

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

	// The settings every message is handled by, kept fresh by watchDatabase:
	// the platform's publish mode, which says whether the drivers' Sparkplug
	// metrics are the values to store ("" until it has been read), and the
	// prefix of the cloud sync's topics.
	settingsMu  sync.RWMutex
	mode        models.PublishMode
	cloudPrefix string

	redisDownAt atomic.Int64 // epoch ms of the last call Redis did not answer
}

// readSettings reads them again. What cannot be read keeps its last value.
func (s *HistorianService) readSettings(ctx context.Context) {
	read := func(key string) (string, bool) {
		var v string
		qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		err := s.db.QueryRowContext(qctx, `SELECT COALESCE(value, '') FROM global_settings WHERE key = $1`, key).Scan(&v)
		return v, err == nil || errors.Is(err, sql.ErrNoRows)
	}
	mode, modeOK := read("publish_mode")
	prefix, prefixOK := read("cloud_mqtt_topic")
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if modeOK {
		if s.mode = models.PublishMode(mode); !s.mode.IsValid() {
			s.mode = models.PublishModeDual
		}
	}
	if prefixOK {
		s.cloudPrefix = prefix
	}
}

// knownPublishMode is the platform's publish mode, "" when it has never been
// read: a guess would not do, for with Sparkplug only the values are in the
// messages the other modes leave out.
func (s *HistorianService) knownPublishMode() models.PublishMode {
	s.settingsMu.RLock()
	defer s.settingsMu.RUnlock()
	return s.mode
}

// publishMode is the same, dual when it is not known.
func (s *HistorianService) publishMode() models.PublishMode {
	if m := s.knownPublishMode(); m != "" {
		return m
	}
	return models.PublishModeDual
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

	if n, err := strconv.Atoi(getEnv("HISTORIAN_MAX_FUTURE_SECONDS", "60")); err == nil && n >= 0 {
		maxAhead = time.Duration(n) * time.Second
	} else {
		log.Printf("[HISTORIAN] HISTORIAN_MAX_FUTURE_SECONDS is not a number of seconds: 60 used")
	}

	// PostgreSQL configuration
	dbHost := getEnv("DB_HOST", "localhost")
	dbPort, _ := strconv.Atoi(getEnv("DB_PORT", "5432"))
	dbUser := getEnv("DB_USER", "postgres")
	dbPassword := getEnv("DB_PASSWORD", "postgres")
	dbName := getEnv("DB_NAME", "industrial_edge")

	database, err := db.Open(fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=disable",
		dbHost, dbPort, dbUser, dbPassword, dbName))
	if err != nil {
		log.Fatalf("Invalid database configuration: %v", err)
	}
	defer database.Close()

	redisClient := redis.NewClient(redis.Config{
		Host:     redisHost,
		Port:     redisPort,
		Password: redisPassword,
		DB:       redisDB,
	})

	// CleanSession is deliberately false: this is the component that persists
	// process history, and drivers publish at QoS 1. With a clean session the
	// broker keeps no subscription state for us, so everything published while
	// the historian is restarting (deploy, OTA, crash) is delivered to nobody
	// and vanishes from tag_history with no gap marker — a silent hole in the
	// compliance record on every restart. A persistent session lets the broker
	// queue those messages and redeliver them on reconnect.
	//
	// ManualAck is the other half of it: a message is acknowledged when its
	// value is stored (historywriter.go), not when it has been read off the
	// network, so what this process holds in memory the broker still has.
	mqttCfg := mqtt.Config{
		Host:         mqttHost,
		Port:         mqttPort,
		ClientID:     mqttClientID,
		Username:     mqttUsername,
		Password:     mqttPassword,
		CleanSession: false,
		ManualAck:    true,
	}
	mqttClient := mqtt.NewClient(mqttCfg)

	ctx, stopAll := context.WithCancel(context.Background())
	defer stopAll()

	service := &HistorianService{
		mqttClient:   mqttClient,
		redisClient:  redisClient,
		db:           database,
		shutdown:     make(chan struct{}),
		events:       make(chan func(), 10000),
		eventsDone:   make(chan struct{}),
		unrecorded:   map[string]string{},
		cloudQueue:   make(chan cloudMessage, 10000),
		deviceTagMap: make(map[string]map[int]bool),
		tags:         newTagDirectory(database),
		uns:          uns.NewDirectory(database),
		history:      newHistoryWriter(database),
		shards:       newShardPool(8, 25000),
		forwards:     forward.NewManager(database),
	}
	service.send = func(topic string, payload []byte) error { return mqttClient.PublishQuiet(topic, payload, 0, false) }
	service.history.resolve = service.rowsOf
	service.history.disk = openSpool()

	h := service.history.health
	h.disk = service.history.disk
	h.connected = mqttClient.IsConnected
	h.queue = func() (int, int) {
		n, c := service.shards.queued()
		return n + len(service.history.in), c + cap(service.history.in)
	}
	h.serve(ctx, getEnv("HISTORIAN_METRICS_ADDR", ":9464"))

	// Neither PostgreSQL nor Redis has to be there for values to be kept.
	// They nearly always are, and with them the calculated tags see the
	// first values; so they are waited for, a moment.
	databaseUp := make(chan struct{})
	go service.watchDatabase(ctx, databaseUp)
	select {
	case <-databaseUp:
		log.Println("Connected to PostgreSQL")
	case <-time.After(3 * time.Second):
		log.Println("[HISTORIAN] PostgreSQL does not answer: values go to disk until it does")
	}
	if err := redisClient.Connect(); err != nil {
		log.Printf("[HISTORIAN] %v (retried in the background)", err)
	}
	service.takeOverBaselines()

	service.history.start()
	service.wg.Add(2)
	go service.runEvents()
	go service.runCloud()
	go func() {
		defer service.wg.Done()
		service.keepBaselines(service.shutdown)
	}()

	// Calculated tags and rules: before the namespace's values.
	service.calc = service.startCalc(ctx, mqttClient, &mqttCfg)

	// Each organization's forwards to brokers of its own (MES, energy
	// platforms): reloaded when core-api says they changed.
	forwardReload := make(chan struct{}, 1)
	go service.forwards.Run(ctx, forwardReload)
	mqttClient.Handle(forward.ReloadTopic, command(func(string, []byte) {
		select {
		case forwardReload <- struct{}{}:
		default:
		}
	}))

	// The external broker of the cloud sync, which may take minutes to answer
	// or never do. The history does not wait for it.
	go func() {
		<-databaseUp
		service.setupCloudClient()
	}()

	service.subscribe(mqttClient)
	log.Printf("Connecting to MQTT broker at %s:%d...", mqttHost, mqttPort)
	if err := mqttClient.Connect(); err != nil {
		log.Printf("[HISTORIAN] MQTT broker: %v (retried in the background)", err)
	}

	// Wait for shutdown signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	log.Println("Historian service running. Press Ctrl+C to shutdown...")

	<-sigChan
	log.Println("Shutdown signal received, stopping historian service...")
	service.stop()
	_ = redisClient.Disconnect()
	log.Println("Historian service stopped")
}

// openSpool opens the disk spool, nil when it cannot be.
func openSpool() *spool.Spool {
	dir := getEnv("HISTORIAN_SPOOL_DIR", "/var/lib/openedge/historian")
	maxBytes, err := strconv.ParseInt(getEnv("HISTORIAN_SPOOL_MAX_BYTES", "2147483648"), 10, 64)
	if err != nil || maxBytes <= 0 {
		log.Printf("[HISTORIAN] HISTORIAN_SPOOL_MAX_BYTES is not a number of bytes: 2 GB used")
		maxBytes = 2 << 30
	}
	days, err := strconv.Atoi(getEnv("HISTORIAN_SPOOL_MAX_DAYS", "7"))
	if err != nil || days <= 0 {
		log.Printf("[HISTORIAN] HISTORIAN_SPOOL_MAX_DAYS is not a number of days: 7 used")
		days = 7
	}
	d, err := spool.Open(dir, spool.Options{MaxBytes: maxBytes, MaxAge: time.Duration(days) * 24 * time.Hour, Sync: true})
	if err != nil {
		log.Printf("[HISTORIAN] no disk spool: %v. While PostgreSQL is down values wait in memory and in the broker's queue, and are lost past its limit. Mount a volume on %s", err, dir)
		return nil
	}
	if st := d.Stats(); st.Records > 0 {
		log.Printf("[HISTORIAN] %d values on disk from the previous run, to be written to PostgreSQL", st.Records)
	}
	return d
}

// watchDatabase says whether PostgreSQL answers, and closes up the first time
// it does.
func (s *HistorianService) watchDatabase(ctx context.Context, up chan<- struct{}) {
	for pause := time.Second; ; {
		pctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		err := s.db.PingContext(pctx)
		cancel()
		s.history.health.ping(err == nil)
		if err == nil {
			s.readSettings(ctx)
			if up != nil {
				close(up)
				up = nil
			}
			pause = 15 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

func (s *HistorianService) handleHealthMessage(d mqtt.Delivery) {
	if _, _, ok := topics.ParseHealth(d.Topic); !ok {
		log.Printf("Invalid health topic format: %s", d.Topic)
		d.Ack()
		return
	}
	// A bare word from a driver or a JSON object from driver-manager. The whole
	// JSON object used to be stored as the status and overflowed the column,
	// so driver failures never reached the event log. An empty payload clears
	// a deleted gateway's retained status and is not an event.
	status, ok := gatewayhealth.ParsePayload(d.Payload)
	if !ok {
		if len(d.Payload) > 0 {
			log.Printf("[HISTORIAN] Ignoring health payload on %s: %.120s", d.Topic, d.Payload)
		}
		d.Ack()
		return
	}
	m, t := received(d), newTicket(d)
	if !s.later(func() {
		rows, err := s.gatewayEvent(m)
		switch {
		case err == nil:
			delete(s.unrecorded, m.Topic)
		case s.unrecorded[m.Topic] != status:
			// Kept until it can be recorded. What says the same again is not:
			// every gateway does so every few seconds, and all of it would have
			// to be asked about before the values behind it are written.
			s.unrecorded[m.Topic] = status
			s.park(m, t)
		}
		for i := range rows {
			s.history.add(&rows[i])
		}
		t.release()
	}) {
		t.release()
	}
}

// gatewayEvent records a change of a gateway's link: the event, and for one
// that stopped reading the rows that draw the gap in its tags' history. An
// error means the database could not be used and it is to be tried again.
func (s *HistorianService) gatewayEvent(m message) ([]historyRow, error) {
	// Both topic shapes: sys/health/{gateway} and sys/health/{org}/{gateway}.
	// This read parts[2] as the gateway, which in the newer shape is the
	// organization — every event was filed against the wrong gateway, and
	// "offline" marked the wrong gateway's tags BAD.
	orgID, gatewayID, ok := topics.ParseHealth(m.Topic)
	if !ok {
		return nil, nil
	}
	status, ok := gatewayhealth.ParsePayload(m.Payload)
	if !ok {
		return nil, nil
	}

	log.Printf("[HISTORIAN] Received health event for Gateway %d: %s", gatewayID, status)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Get gateway name for historical record (survives gateway deletion)
	var gatewayName string
	var gatewayOrg int
	err := s.db.QueryRowContext(ctx,
		`SELECT g.name, COALESCE(s.org_id, 0) FROM gateways g
		 LEFT JOIN areas a ON a.id = g.area_id
		 LEFT JOIN sites s ON s.id = a.site_id
		 WHERE g.id = $1`, gatewayID).Scan(&gatewayName, &gatewayOrg)
	if errors.Is(err, sql.ErrNoRows) {
		log.Printf("[HISTORIAN] Ignoring health for gateway %d: it does not exist", gatewayID)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// The organization in the topic must be the gateway's own; otherwise one
	// tenant could write events, and mark tags BAD, for another's gateway.
	if orgID > 0 && gatewayOrg != orgID {
		log.Printf("[HISTORIAN] Ignoring health for gateway %d on %s: it belongs to org %d",
			gatewayID, m.Topic, gatewayOrg)
		return nil, nil
	}

	// ── OFFLINE handling ──────────────────────────────────────────────────
	// When a gateway goes offline, mark ALL its tags as BAD quality in Redis.
	// This works for all driver types: Modbus, OPC-UA, S7, Redis, MQTT.
	// When the gateway comes back online, normal data messages will
	// restore GOOD quality automatically.
	// A driver in error is not reading either: its last values are as stale as
	// an offline one's.
	var tagIDs []int
	if status == gatewayhealth.StatusOffline || status == gatewayhealth.StatusError {
		if tagIDs, err = s.getGatewayTagIDs(ctx, gatewayID); err != nil {
			return nil, err
		}
	}

	// Determine message based on status
	var text string
	switch status {
	case gatewayhealth.StatusOnline:
		text = "Gateway connected"
	case gatewayhealth.StatusError:
		text = "Gateway error"
	default:
		text = "Gateway disconnected"
	}

	// Store system event in PostgreSQL, at the time it was heard of, when it is
	// one: drivers repeat their status every ten seconds. The table itself says
	// what the status was, so a restart of this service is not an event.
	// Table schema: (id, time, gateway_id, status, message) — no gateway_name column
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO system_events (time, gateway_id, status, message)
		SELECT $1, $2, $3::text, $4
		WHERE $3::text IS DISTINCT FROM (
			SELECT status::text FROM system_events WHERE gateway_id = $2 AND time <= $1 ORDER BY time DESC LIMIT 1)
	`, time.UnixMilli(m.At), gatewayID, status, fmt.Sprintf("%s (%s)", text, gatewayName))
	if err != nil && !refused(err) {
		return nil, err
	}
	if err != nil {
		log.Printf("[HISTORIAN] ERROR inserting system event to PostgreSQL: %v", err)
	}
	if len(tagIDs) > 0 {
		log.Printf("[HISTORIAN] Marking %d tags offline for gateway %d", len(tagIDs), gatewayID)
	}
	return s.offlineMarkers(tagIDs, m.At), nil
}

// handleAlarmMessage forwards alarm events to the cloud with proper prefix
// Topic format: sys/alarms/{org_id}/{site}/{area}/{gateway}/{tag}
// Forwarded to: {cloud_mqtt_topic}alarms/{org}/{site}/{area}/{gateway}/{tag}
func (s *HistorianService) handleAlarmMessage(topic string, payload []byte) {
	// Parse topic: sys/alarms/{org_id}/{site}/{area}/{gateway}/{tag}
	parts := strings.Split(topic, "/")
	if len(parts) < 7 || parts[0] != "sys" || parts[1] != "alarms" {
		log.Printf("[CLOUD SYNC] Invalid alarm topic format: %s", topic)
		return
	}

	if c := s.getCloudClient(); c == nil || !c.IsConnected() {
		return
	}
	// The check asks the database: not on the goroutine that reads the broker.
	s.later(func() {
		if err := s.alarmOfOrg(parts[2], payload); err != nil {
			log.Printf("[CLOUD SYNC] Alarm on %s not forwarded: %v", topic, err)
			return
		}
		site := parts[3]
		area := parts[4]
		gateway := parts[5]
		tag := parts[6]

		// Format: {baseTopic}alarms/{site}/{area}/{gateway}/{tag}
		s.toCloud(fmt.Sprintf("alarms/%s/%s/%s/%s", site, area, gateway, tag), payload)
	})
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
func (s *HistorianService) dispatchDataMessage(d mqtt.Delivery) {
	p, ok := decodeUNS(d.Topic, d.Payload)
	if !ok {
		d.Ack()
		return
	}
	m, t := received(d), newTicket(d)
	s.shards.run(tagKey(p.TagID), func() {
		s.handleDataMessage(m, p, t)
		t.release()
	})
}

// tagKey is a tag's place among the workers.
func tagKey(tagID int) string { return "tag/" + strconv.Itoa(tagID) }

// decodeUNS reads a value of the namespace; false for anything else.
func decodeUNS(topic string, payload []byte) (unsPayload, bool) {
	var p unsPayload
	a, ok := topics.ParseUNS(topic)
	if !ok || a.Kind != topics.KindValue || len(payload) == 0 {
		return p, false
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		log.Printf("[HISTORIAN] Failed to parse the payload on %s: %v", topic, err)
		return p, false
	}
	return p, true
}

// findTag is the tag a value is for, nil when it is for none. The topic must
// be the tag's own: the payload names the tag, the broker only confines a
// login to its organization's tree.
func (s *HistorianService) findTag(topic string, tagID int) (*uns.Tag, error) {
	t, err := s.uns.Find(tagID, topic)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errUnavailable, err)
	}
	if t == nil {
		s.topicLog.printf("[HISTORIAN] %s: tag %d does not live on this topic — ignored", topic, tagID)
	}
	return t, nil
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

func (s *HistorianService) handleDataMessage(m message, p unsPayload, tk *ticket) {
	t, err := s.findTag(m.Topic, p.TagID)
	if err != nil {
		s.park(m, tk)
		return
	}
	if t == nil {
		return
	}
	tagInfo := tagInfoOf(t)
	p.Ts = s.sampleTime(tagInfo, m.At, p.Ts)
	s.calc.observe(t.ID, p.V, p.Ts, p.Q)

	// The organization's forwards (a MES, an energy platform) get it, if
	// they take this tag.
	s.forward(tagInfo, p.V, p.Ts, p.Q)

	// The live value of a namespace value is core-api's: it stores it and
	// sends it to the screens (having checked the tag is the topic's). Done
	// here too, every value was written to Redis twice and reached every
	// open screen twice. Sparkplug metrics, which core-api does not decode,
	// still get theirs here (handleMetric).

	// Cloud Sync for Legacy Mode
	// We forward the exact JSON payload if the cloud client is connected,
	// REGARDLESS of Historize or Deadband settings (just like Sparkplug).
	// The namespace topic as it is, under the cloud prefix.
	s.toCloud(m.Topic, m.Payload)

	s.keep(tagInfo, p.V, p.Ts, p.Q, "mqtt", tk)
}

// unsRows is the row of a value that waited on disk (rowsOf).
func (s *HistorianService) unsRows(m message) ([]historyRow, error) {
	p, ok := decodeUNS(m.Topic, m.Payload)
	if !ok {
		return nil, nil
	}
	t, err := s.findTag(m.Topic, p.TagID)
	if err != nil || t == nil {
		return nil, err
	}
	tagInfo := tagInfoOf(t)
	if r, ok := s.row(&s.replayed, nil, tagInfo, p.V, s.sampleTime(tagInfo, m.At, p.Ts), p.Q, "mqtt"); ok {
		return []historyRow{r}, nil
	}
	return nil, nil
}

// keep queues a value for the history, if it is to be stored. The message it
// came with is acknowledged once it is safe.
func (s *HistorianService) keep(tagInfo *TagInfo, v interface{}, ts int64, q int, source string, tk *ticket) {
	r, ok := s.row(&s.base, s.cacheOrRedis(), tagInfo, v, ts, q, source)
	if !ok {
		return
	}
	stored := r.done
	tk.hold()
	r.done = func(err error) {
		stored(err)
		tk.release()
	}
	s.history.add(&r)
}

// sourceUncertain marks a value the device doubts (UNCERTAIN: a sensor out of
// its accuracy, a last usable value). The history has no quality column; the
// value is there, and this is what says it is not a good one.
const sourceUncertain = "uncertain"

// row decides whether a value goes into the history, against the tag's last
// one that did, and makes its row. If quality is BAD (2) the row is an
// explicit NULL, a gap in the chart, whatever came as the value.
func (s *HistorianService) row(b *baselines, cache valueCache, tagInfo *TagInfo, v interface{}, ts int64, q int, source string) (historyRow, bool) {
	// Skip if historize is disabled
	if !tagInfo.Historize {
		return historyRow{}, false
	}
	if noReading(v) {
		q = 2
	}
	r := historyRow{at: time.UnixMilli(ts), tagID: tagInfo.ID, source: source}
	if q >= 2 {
		r.source = "offline"
	} else {
		f, ok := historianFloat(v)
		if !ok {
			s.textLog.printf("[HISTORIAN] tag %d: non-numeric value %v (%T) — not historised", tagInfo.ID, v, v)
			return historyRow{}, false
		}
		r.value = sql.NullFloat64{Float64: f, Valid: true}
		if q == 1 {
			r.source = sourceUncertain
		}
	}
	last := b.get(tagInfo.ID, cache)
	if !s.decide(last, tagInfo, v, q, ts) {
		// Value within deadband, or one more of a gap that is there: skip
		return historyRow{}, false
	}
	if last.hasAt && ts == last.at {
		// Changed within the millisecond, or gone bad with the time of the
		// last good reading. The same time would be taken for the same sample.
		ts++
		r.at = time.UnixMilli(ts)
	}
	stored := b.accept(tagInfo.ID, v, q, ts)
	r.done = func(err error) {
		if err == nil {
			stored()
		}
	}
	return r, true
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
	go func() {
		s.readSettings(context.Background())
		s.setupCloudClient()
	}()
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
		Host:      host,
		Port:      port,
		Scheme:    mqtt.SchemeForPort(port),
		Username:  username,
		Password:  password,
		ClientID:  cloudClientID,
		Secondary: true, // not the platform's own broker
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
				Host:      host,
				Port:      port,
				Scheme:    mqtt.SchemeForPort(port),
				Username:  username,
				Password:  password,
				ClientID:  cloudClientID,
				Secondary: true, // not the platform's own broker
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
func (s *HistorianService) handleSparkplugMessage(d mqtt.Delivery) {
	t := newTicket(d)
	defer t.release()

	// Parse Sparkplug B topic
	topicInfo, err := sparkplug.ParseTopic(d.Topic)
	if err != nil {
		// Not a valid Sparkplug topic, ignore
		return
	}
	m := received(d)

	// ── Handle DEATH messages ─────────────────────────────────────────────
	// When a device/node goes offline, mark all its known tags as BAD quality
	// in Redis so the trend shows N/A instead of stale data.
	switch topicInfo.MessageType {
	case sparkplug.MessageTypeDDEATH, sparkplug.MessageTypeNDEATH:
		t.hold()
		if !s.later(func() {
			rows := s.offlineMarkers(s.deadTags(topicInfo), m.At)
			for i := range rows {
				s.history.add(&rows[i])
			}
			t.release()
		}) {
			t.release()
		}
		return
	case sparkplug.MessageTypeDDATA, sparkplug.MessageTypeDBIRTH:
	default:
		return
	}

	// Decode Protobuf payload (Sparkplug B official format)
	sparkplugPayload, err := sparkplug.DecodePayloadProtobuf(d.Payload)
	if err != nil {
		log.Printf("[HISTORIAN] Failed to decode Sparkplug Protobuf payload: %v", err)
		return
	}

	// Device key for tracking which tags belong to this device
	deviceKey := fmt.Sprintf("%s/%s/%s", topicInfo.GroupID, topicInfo.EdgeNodeID, topicInfo.DeviceID)

	m.Names = s.nameMetrics(topicInfo, deviceKey, sparkplugPayload.Metrics)

	// Process each metric - look up tags by alias directly
	for i := range sparkplugPayload.Metrics {
		metric := &sparkplugPayload.Metrics[i]
		key, resolve := s.metricTag(topicInfo, metric)
		if resolve == nil {
			continue
		}
		t.hold()
		s.shards.run(key, func() {
			s.handleMetric(resolve, topicInfo, deviceKey, metric, sparkplugPayload.Timestamp, m, t)
			t.release()
		})
	}

	// Cloud Sync: Forward the entire RAW Sparkplug B payload ONCE per message (not per metric)
	// This must be OUTSIDE the metrics loop to avoid duplicate publishes
	// Always the standard Sparkplug B structure after whatever custom prefix the user provided
	// Topic example: <UserPrefix/>spBv1.0/DDATA/Area1/Inverter1
	s.toCloud(fmt.Sprintf("spBv1.0/%s/%s/%s/%s", topicInfo.MessageType, topicInfo.GroupID, topicInfo.EdgeNodeID, topicInfo.DeviceID), d.Payload)
}

// metricTag is how to find a metric's tag, and its place among the workers;
// nil for a metric that names none. The error of the lookup is errUnavailable
// when the database could not be asked.
func (s *HistorianService) metricTag(topicInfo *sparkplug.TopicInfo, metric *sparkplug.Metric) (key string, resolve func() (*TagInfo, error)) {
	// An OpenEdge driver's edge node (group org-{id}, node {gateway}_{id}):
	// its metrics are aliased by tag id, and the same values come on the
	// namespace unless the platform publishes Sparkplug only — then these
	// are the ones to store, otherwise they would be stored twice.
	orgID, isOrg := sparkplug.ParseGroupID(topicInfo.GroupID)
	gatewayID, isGateway := sparkplug.ParseEdgeNodeID(topicInfo.EdgeNodeID)
	if isOrg && isGateway {
		mode := s.knownPublishMode()
		if metric.Alias == 0 || metric.Alias > uint64(math.MaxInt32) || mode != "" && mode != models.PublishModeSparkplugOnly {
			return "", nil
		}
		tagID := int(metric.Alias)
		return tagKey(tagID), func() (*TagInfo, error) {
			if mode == "" {
				return nil, errUnavailable
			}
			return s.tags.byGateway(orgID, gatewayID, tagID)
		}
	}
	if metric.Name == "" {
		return "", nil
	}
	return topicInfo.GroupID + "/" + topicInfo.EdgeNodeID + "/" + naming.Slug(metric.Name),
		func() (*TagInfo, error) {
			return s.getTagInfoByAlias(metric.Name, topicInfo.GroupID, topicInfo.EdgeNodeID)
		}
}

// handleMetric stores one Sparkplug metric (on its tag's worker).
func (s *HistorianService) handleMetric(resolve func() (*TagInfo, error), topicInfo *sparkplug.TopicInfo, deviceKey string,
	metric *sparkplug.Metric, payloadTs int64, m message, tk *ticket) {
	// The metric's tag, in the publishing edge node's scope.
	tagInfo, err := resolve()
	if errors.Is(err, errUnavailable) {
		s.park(m, tk)
		return
	}
	if err != nil || tagInfo == nil {
		// Tag not found - skip silently (reduces log noise)
		return
	}

	// Track this tag under its device for DEATH handling
	s.trackDeviceTag(deviceKey, tagInfo.ID)
	mqttPayload, ok := s.metricSample(&s.base, s.cacheOrRedis(), tagInfo, topicInfo, metric, payloadTs, m.At)
	if !ok {
		return
	}
	s.calc.observe(tagInfo.ID, mqttPayload.V, mqttPayload.Ts, mqttPayload.Q)
	s.forward(tagInfo, mqttPayload.V, mqttPayload.Ts, mqttPayload.Q)

	// Store in Redis for real-time queries
	if s.storeRealtimeValue(tagInfo.ID, mqttPayload) {
		s.broadcastRealtimeUpdate(tagInfo.OrganizationID, tagInfo.ID, mqttPayload)
	}

	// Bad quality is NOT skipped: it is a gap, as on the namespace path. The
	// deadband comes AFTER Cloud Sync so the Cloud receives highly granular
	// data and can decide locally.
	s.keep(tagInfo, mqttPayload.V, mqttPayload.Ts, mqttPayload.Q, "sparkplug_b", tk)
}

// sparkplugRows is the rows of a DDATA or a DBIRTH that waited on disk
// (rowsOf).
func (s *HistorianService) sparkplugRows(m message) ([]historyRow, error) {
	topicInfo, err := sparkplug.ParseTopic(m.Topic)
	if err != nil {
		return nil, nil //nolint:nilerr // not a value, now or later
	}
	payload, err := sparkplug.DecodePayloadProtobuf(m.Payload)
	if err != nil {
		return nil, nil //nolint:nilerr // the same
	}
	var rows []historyRow
	for i := range payload.Metrics {
		metric := &payload.Metrics[i]
		if metric.Name == "" {
			metric.Name = m.Names[metric.Alias]
		}
		_, resolve := s.metricTag(topicInfo, metric)
		if resolve == nil {
			continue
		}
		tagInfo, err := resolve()
		if errors.Is(err, errUnavailable) {
			return nil, err
		}
		if err != nil || tagInfo == nil {
			continue
		}
		p, ok := s.metricSample(&s.replayed, nil, tagInfo, topicInfo, metric, payload.Timestamp, m.At)
		if !ok {
			continue
		}
		if r, ok := s.row(&s.replayed, nil, tagInfo, p.V, p.Ts, p.Q, "sparkplug_b"); ok {
			rows = append(rows, r)
		}
	}
	return rows, nil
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
// Logic: always store on quality change, or value change exceeding deadband.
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
	return s.decide(s.base.get(tagInfo.ID, s.cacheOrRedis()), tagInfo, newValue, newQuality, sampleMs)
}

func (s *HistorianService) decide(last baseline, tagInfo *TagInfo, newValue interface{}, newQuality int, sampleMs int64) bool {
	late := last.hasAt && sampleMs < last.at
	if newQuality >= 2 {
		// One NULL row opens the gap in the chart, the next good value closes
		// it. A device that is off says so at every poll: a thousand tags
		// wrote a million and a half empty rows a day.
		switch {
		case last.quality >= 2 && sampleMs == last.at-1:
			return false // this very one: row moved it by a millisecond
		case late:
			return !last.lateBad || sampleMs < last.lateAt
		case last.suspect:
			return !last.hasAt || sampleMs > last.at
		}
		return !last.hasValue || last.quality < 2
	}
	// A sample older than the last one written fills a gap behind it (a
	// late batch, a replayed spool): it is history nobody has, so it is kept
	// whatever the deadband says about the newer value it is compared with.
	// If that very sample is already there (a device that resends its batch,
	// a QoS 1 redelivery) the INSERT leaves it out.
	if late {
		return true
	}
	// No previous value recorded yet — always store the first occurrence
	if !last.hasValue {
		return true
	}
	// Nor one that can be relied on: only the very sample it is about is
	// known to be there.
	if last.suspect && (!last.hasAt || sampleMs > last.at) {
		return true
	}

	// Always store when quality transitions (e.g., BAD → GOOD recovery)
	if last.quality != newQuality {
		return true
	}

	// If deadband is not configured (≤ 0), store only on actual value change (on-change storage)
	if tagInfo.HistorizeDeadband <= 0 {
		if s.hasValueChanged(last.value, newValue) {
			return true
		}
	} else if s.exceedsDeadband(last.value, newValue, tagInfo.HistorizeDeadband) {
		return true
	}
	// PRODUCTION FIX: Force periodic storage even if the value hasn't changed,
	// with a deadband or without: 30 seconds between samples.
	return !last.hasAt || sampleMs-last.at > 30000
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

// storeRealtimeValue stores the current value in Redis for real-time queries.
//
// It reports false, and leaves the stored value alone, when the sample is
// older than the one already there: a batch of past readings, or a late one,
// must not replace the current value with a reading from hours ago.
func (s *HistorianService) storeRealtimeValue(tagID int, payload MQTTPayload) bool {
	if s.redisAway() {
		return false
	}
	realtimeKey := fmt.Sprintf("realtime:%d", tagID)
	if payload.Ts > 0 {
		cur, err := s.cacheOrRedis().Get(realtimeKey)
		if s.noteRedis(err) {
			return false
		}
		if err == nil && cur != "" {
			var prev RealtimeValue
			if json.Unmarshal([]byte(cur), &prev) == nil && prev.Ts > payload.Ts && !fromTheFuture(prev.Ts, time.Now()) {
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

// redisAway says Redis did not answer in the last seconds. Each call to it
// then takes seconds to fail, and the history must not go at that pace.
func (s *HistorianService) redisAway() bool {
	return time.Since(time.UnixMilli(s.redisDownAt.Load())) < 5*time.Second
}

// noteRedis records what a call to Redis came to, and says whether it was no
// answer at all.
func (s *HistorianService) noteRedis(err error) bool {
	if err == nil || errors.Is(err, redis.ErrNotFound) {
		return false
	}
	s.redisDownAt.Store(time.Now().UnixMilli())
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

// deadTags is every tag seen from what a DDEATH (a device) or an NDEATH (an
// edge node and all its devices) announces the end of.
//
// NDEATH is a NODE-level topic (spBv1.0/{group}/NDEATH/{node}), so DeviceID is
// empty. Building the usual "group/node/device" key produced "group/node/" —
// which matches nothing in deviceTagMap, so an entire edge node dying marked
// NOTHING offline: the dashboard kept showing its last values and the trend
// drew a straight line across the outage, indistinguishable from a stable
// process.
func (s *HistorianService) deadTags(t *sparkplug.TopicInfo) []int {
	key := fmt.Sprintf("%s/%s/%s", t.GroupID, t.EdgeNodeID, t.DeviceID)
	node := t.MessageType == sparkplug.MessageTypeNDEATH
	if node {
		key = fmt.Sprintf("%s/%s/", t.GroupID, t.EdgeNodeID)
	}
	s.deviceTagMapMu.RLock()
	defer s.deviceTagMapMu.RUnlock()
	var ids []int
	for k, tags := range s.deviceTagMap {
		if k == key || node && strings.HasPrefix(k, key) {
			for id := range tags {
				ids = append(ids, id)
			}
		}
	}
	// No DB fallback exists here: tags become known only once a value has
	// been seen from the device (trackDeviceTag).
	log.Printf("[HISTORIAN] Sparkplug %s received for %s — marking %d tags offline", t.MessageType, key, len(ids))
	return ids
}

// offlineMarkers does two things for tags that went offline at a moment:
// 1. Updates Redis realtime value with BAD quality (frontend shows N/A)
// 2. Makes a NULL-value "offline marker" for tag_history (trend shows gap)
//
// Not twice for the same outage: a tag whose last row is a gap already (its
// driver said BAD before it died) gets no other. The calculated tags are told
// either way: some of the tags they read are not in the history.
func (s *HistorianService) offlineMarkers(tagIDs []int, at int64) []historyRow {
	rows := make([]historyRow, 0, len(tagIDs))
	heard := at
	for _, id := range tagIDs {
		s.markOffline(id, heard)
		last := s.base.get(id, s.cacheOrRedis())
		at := heard
		if last.hasAt && (last.at == at || last.at > time.Now().UnixMilli()) {
			at = last.at + 1 // the device's clock is ahead: after its last value all the same
		}
		s.calc.observe(id, nil, at, 2)
		if !s.decide(last, nil, nil, 2, at) {
			continue
		}
		r := historyRow{at: time.UnixMilli(at), tagID: id, source: "offline"}
		// The next good value is a recovery, and is stored whatever it is.
		stored := s.base.accept(id, nil, 2, at)
		r.done = func(err error) {
			if err == nil {
				stored()
			}
		}
		rows = append(rows, r)
	}
	return rows
}

// markOffline gives a tag's live value BAD quality. A value read since (the
// event waited for the database, and the gateway is back) is left alone.
func (s *HistorianService) markOffline(tagID int, at int64) {
	if s.redisAway() {
		return
	}
	realtimeKey := fmt.Sprintf("realtime:%d", tagID)
	cached, err := s.redisClient.Get(realtimeKey)
	if s.noteRedis(err) || err != nil || cached == "" {
		return
	}
	var rv RealtimeValue
	if err := json.Unmarshal([]byte(cached), &rv); err != nil {
		return
	}
	if rv.Q >= 2 || rv.Ts > at {
		return
	}
	rv.Q = 2 // BAD — 1 is UNCERTAIN, and the synoptic widgets only
	//          flag >= 2, so a dead device used to render as a normal
	//          value on the mimic the operator watches.
	// Keep the last reading time: stamping now() would make a
	// redelivered retained sample look older than the offline mark,
	// and storeRealtimeValue would then refuse to restore GOOD
	// quality when the gateway comes back.
	rvJSON, _ := json.Marshal(rv)
	s.noteRedis(s.redisClient.Set(realtimeKey, string(rvJSON), time.Duration(realtimeCacheTTL)*time.Second))
}

// getGatewayTagIDs returns all tag IDs belonging to a gateway.
// Used by the health handler to mark all tags offline when a gateway disconnects.
func (s *HistorianService) getGatewayTagIDs(ctx context.Context, gatewayID int) ([]int, error) {
	query := `SELECT id FROM tags WHERE gateway_id = $1`
	rows, err := s.db.QueryContext(ctx, query, gatewayID)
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
