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
	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/memlimit"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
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

	// base has each tag's last row, which decides on its next (baseline.go,
	// storepolicy.go).
	base baselines
	// links is each gateway's link as last heard of (link.go), devices each
	// Sparkplug device's (devices.go).
	links   links
	devices devices
	// keepers are the goroutines that store rows by themselves.
	keepers sync.WaitGroup
	// standby: this is the server of a pair that is not storing.
	standby atomic.Bool
	// changed has the organizations whose tags changed (tagchanges.go).
	changed orgSet

	topicLog, eventLog, cloudLog, valueLog throttled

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

	// cloudMu guards cloudClient. Reconfiguration now runs off the MQTT
	// dispatch goroutine (see handleSystemSettingsReload), so the pointer is
	// written concurrently with the forwarding path reading it.
	cloudMu sync.RWMutex

	// The settings every message is handled by, kept fresh by watchDatabase:
	// the platform's publish mode, which says whether the drivers' Sparkplug
	// metrics are the values to store ("" until it has been read), the
	// prefix of the cloud sync's topics, the longest interval between two
	// rows of a tag that has none of its own, and how long rows are kept.
	settingsMu  sync.RWMutex
	mode        models.PublishMode
	cloudPrefix string
	longest     time.Duration
	kept        time.Duration  // 0: for ever
	sources     map[int]source // by gateway
	band        float64        // what is a change for the drivers, percent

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
	longest, longestOK := read("historian_max_interval_s")
	days, daysOK := read("historian_retention_days")
	band, bandOK := read("rbe_deadband_percent")
	sources, sourcesOK := s.readSources(ctx)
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
	if longestOK {
		s.longest = models.DefaultHistorizeMaxIntervalS * time.Second
		if n, err := strconv.Atoi(longest); err == nil && n >= 0 && n <= models.MaxHistorizeMaxIntervalS {
			s.longest = time.Duration(n) * time.Second
		}
	}
	if daysOK {
		n, _ := strconv.Atoi(days)
		s.kept = time.Duration(max(n, 0)) * 24 * time.Hour
	}
	if bandOK {
		s.band = defaultBand
		if f, err := strconv.ParseFloat(band, 64); err == nil && f >= 0 {
			s.band = f
		}
	}
	if sourcesOK {
		s.sources = sources
	}
}

// defaultBand is what the drivers take for a change when the platform says
// nothing (internal/settings).
const defaultBand = 0.5

// source is how a gateway's values are read.
type source struct {
	scanMs int64
	// polled: a device that is asked, again and again, by a driver that sends
	// on only what changed. When nothing comes the value is the same; from a
	// device that sends when it likes (MQTT, LoRaWAN, a meter's radio) it is
	// not known.
	polled bool
}

func (s *HistorianService) readSources(ctx context.Context) (map[int]source, bool) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `SELECT id, COALESCE(driver_type, ''), COALESCE(scan_rate_ms, 1000) FROM gateways`)
	if err != nil {
		return nil, false
	}
	defer func() { _ = rows.Close() }()
	out := map[int]source{}
	for rows.Next() {
		var id int
		var driver string
		var g source
		if err := rows.Scan(&id, &driver, &g.scanMs); err != nil {
			return nil, false
		}
		switch strings.ToUpper(driver) {
		case "S7", "MODBUS_TCP", "OPC_UA", "BACNET_IP", "KNX_IP", "MBUS", "SNMP", "ETHERNET_IP", "IEC_104", "DNP3":
			g.polled = true
		}
		out[id] = g
	}
	return out, rows.Err() == nil
}

// sourced completes a tag with how the source of a value reads it.
func (s *HistorianService) sourced(t *TagInfo, from string) {
	s.settingsMu.RLock()
	defer s.settingsMu.RUnlock()
	g := s.sources[t.GatewayID]
	// Sparkplug sends only changes, by its specification.
	t.ByException, t.ScanMs, t.SourceBand = g.polled || from == "sparkplug_b", g.scanMs, s.band
}

// storing is the installation's longest interval between two rows and how
// long rows are kept (0: for ever).
func (s *HistorianService) storing() (longest, kept time.Duration) {
	s.settingsMu.RLock()
	defer s.settingsMu.RUnlock()
	return s.longest, s.kept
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
	DataType          string
	Historize         bool
	HistorizeDeadband float64
	Mode              string // models.HistorizeOnChange, …; empty: on change
	MinIntervalMs     int
	MaxIntervalS      int  // below 0: the installation's
	Linear            bool // its trend goes straight from a reading to the next
	// ByException: its source sends a value when it changes, by more than
	// SourceBand percent, out of one it reads every ScanMs.
	ByException bool
	ScanMs      int64
	SourceBand  float64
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
	memlimit.FromContainer()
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

	service := newService(mqttClient, redisClient, database, openSpool())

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
	service.start(ctx)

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

// newService is the service on a broker, a Redis and a database, none of which
// has to be there, and on a disk (nil for none).
func newService(c *mqtt.Client, r *redis.Client, database *sql.DB, disk *spool.Spool) *HistorianService {
	s := &HistorianService{
		mqttClient:  c,
		redisClient: r,
		db:          database,
		shutdown:    make(chan struct{}),
		events:      make(chan func(), 10000),
		eventsDone:  make(chan struct{}),
		cloudQueue:  make(chan cloudMessage, 10000),
		tags:        newTagDirectory(database),
		uns:         uns.NewDirectory(database),
		history:     newHistoryWriter(database),
		shards:      newShardPool(8, 25000),
		forwards:    forward.NewManager(database),
		longest:     models.DefaultHistorizeMaxIntervalS * time.Second,
		band:        defaultBand,
	}
	s.uns.Changed = s.changed.add
	s.send = func(topic string, payload []byte) error { return c.PublishQuiet(topic, payload, 0, false) }
	s.history.resolve, s.history.disk = s.rowsOf, disk
	return s
}

// start begins the work, from what the process before left.
func (s *HistorianService) start(ctx context.Context) {
	s.followRole(ctx)
	s.takeOverBaselines()

	s.history.start()
	s.wg.Add(1)
	go s.runEvents()
	go s.runCloud()
	s.keepers.Go(s.runTagChanges)
	s.keepers.Go(s.keepBaselines)
	s.keepers.Go(s.keepLost)
	// What was switched on or off while no process was there to see it.
	s.changed.add(0)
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
	if !ok || d.Retained && s.standby.Load() {
		// On a standby server the broker's copies are of when it was active.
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
// be of the tag's organization: the payload names the tag, the broker confines
// a login to its organization's tree. (The live value asks for the tag's own
// topic of now; the history also takes what was sent before a rename.)
func (s *HistorianService) findTag(topic string, tagID int) (*uns.Tag, error) {
	t, err := s.uns.Owner(tagID, topic)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errUnavailable, err)
	}
	if t == nil {
		s.topicLog.printf("[HISTORIAN] %s: this organization has no tag %d — ignored", topic, tagID)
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
	info := &TagInfo{ID: t.ID, OrganizationID: t.OrgID, Historize: t.Historize,
		SiteID: t.SiteID, AreaID: t.AreaID, GatewayID: t.GatewayID, Path: t.Path(), Alias: t.Alias, Unit: t.Unit}
	info.stored(t.Historizing, t.DataType, t.TrendLine, t.Labeled)
	return info
}

// stored sets how the tag's readings are stored.
func (t *TagInfo) stored(h models.Historizing, dataType, trendLine string, labeled bool) {
	t.DataType, t.Mode, t.MinIntervalMs, t.MaxIntervalS = dataType, h.Mode, h.MinIntervalMs, h.MaxIntervalS
	t.Linear = !labeled && history.LineOf(trendLine, dataType, nil) == history.Linear
	// States have no distance from one another: from 1 to 2 is a change
	// whatever the deadband.
	if dataType != "BOOL" && dataType != "STRING" && !labeled {
		t.HistorizeDeadband = h.Deadband
	}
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
	if !s.date(tagInfo, &m, &p.MQTTPayload) {
		return
	}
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

	s.keep(tagInfo, p.MQTTPayload, "mqtt", &m, tk)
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
	if !s.date(tagInfo, &m, &p.MQTTPayload) {
		return nil, nil
	}
	return s.offer(tagInfo, p.MQTTPayload, "mqtt", &m), nil
}

// date gives a value the instant it was taken; false for one that says
// nothing.
//
// The broker sends its copy of a topic again at every connection. When that
// has no time of its own that can be used it would be a reading of this
// moment, every time: a gateway that has been off for a month was read again
// at each restart. If it is the last value known it was read then; if it was
// lost with its gateway it still is; and otherwise it is news, which came
// while nobody was here.
func (s *HistorianService) date(t *TagInfo, m *message, p *MQTTPayload) bool {
	timed := p.Ts != 0
	at, own := s.sampleTime(t, m.At, p.Ts)
	p.Ts = at
	if !m.Retained || own && timed {
		return true
	}
	cache := s.cacheOrRedis()
	v, _ := usable(p.V, p.Q, t.DataType)
	at, own, gone := s.base.known(t, cache, v)
	if !own && !gone && v != nil {
		if live, lost, ok := s.liveReading(t); live.value == v {
			at, own, gone = live.at, ok, lost
		}
	}
	if own {
		p.Ts = at
	}
	return !gone
}

// keep queues for the history the rows a value makes, if any. The message it
// came with is acknowledged once they are safe.
func (s *HistorianService) keep(tagInfo *TagInfo, p MQTTPayload, source string, m *message, tk *ticket) {
	s.addHeld(s.offer(tagInfo, p, source, m), tk)
}

// offer is the rows a value of a tag makes in the history (storepolicy.go).
func (s *HistorianService) offer(t *TagInfo, p MQTTPayload, source string, m *message) []historyRow {
	if !m.Retained {
		s.base.hear(t.ID, m.At, p.Ts)
	}
	if !t.Historize {
		return nil
	}
	s.sourced(t, source)
	r := reading{at: p.Ts, source: source}
	r.value, r.quality = usable(p.V, p.Q, t.DataType)
	if r.quality == bad && p.Q < bad && p.V != nil {
		s.valueLog.printf("[HISTORIAN] tag %d (%s): %.80v is not a value it can have: stored as a bad reading", t.ID, t.DataType, p.V)
	}
	longest, _ := s.storing()
	return s.base.offer(t, s.cacheOrRedis(), r, time.UnixMilli(m.At), longest)
}

// sampleTime is the instant a reading was taken: the first of its times that
// can be true, or else when it arrived (own is false).
func (s *HistorianService) sampleTime(t *TagInfo, arrived int64, times ...int64) (at int64, own bool) {
	_, kept := s.storing()
	at, own = uns.ReadingTime(time.UnixMilli(arrived), kept, times...)
	if own {
		return at, true
	}
	s.history.health.redated.Add(1)
	s.clockMu.Lock()
	defer s.clockMu.Unlock()
	if now := time.Now(); now.Sub(s.clockLog[t.GatewayID]) >= time.Hour {
		if s.clockLog == nil {
			s.clockLog = map[int]time.Time{}
		}
		s.clockLog[t.GatewayID] = now
		log.Printf("[HISTORIAN] gateway %d: tag %d (%s) says a reading was taken at %d, which cannot be: it is stored at the time it arrived. The clock of the device, or its time zone here, is wrong",
			t.GatewayID, t.ID, t.Alias, times[0])
	}
	return at, false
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
		s.handleDeath(topicInfo, m, t)
		return
	case sparkplug.MessageTypeDDATA, sparkplug.MessageTypeDBIRTH, sparkplug.MessageTypeNBIRTH, sparkplug.MessageTypeNDATA:
		// A birth has the value of every metric: after a death it is where
		// the ones that change rarely begin again.
	default:
		return
	}

	// Decode Protobuf payload (Sparkplug B official format)
	sparkplugPayload, err := sparkplug.DecodePayloadProtobuf(d.Payload)
	if err != nil {
		log.Printf("[HISTORIAN] Failed to decode Sparkplug Protobuf payload: %v", err)
		return
	}

	if topicInfo.MessageType == sparkplug.MessageTypeNBIRTH {
		s.devices.born(nodeKey(topicInfo), sparkplugPayload.Metrics)
	}
	m.Names = s.nameMetrics(topicInfo, deviceKey(topicInfo), sparkplugPayload.Metrics)

	// Process each metric - look up tags by alias directly
	for i := range sparkplugPayload.Metrics {
		metric := &sparkplugPayload.Metrics[i]
		key, resolve := s.metricTag(topicInfo, metric)
		if resolve == nil {
			continue
		}
		t.hold()
		s.shards.run(key, func() {
			s.handleMetric(resolve, topicInfo, key, metric, sparkplugPayload.Timestamp, m, t)
			t.release()
		})
	}

	// Cloud Sync: Forward the entire RAW Sparkplug B payload ONCE per message (not per metric)
	// This must be OUTSIDE the metrics loop to avoid duplicate publishes
	// Always the standard Sparkplug B structure after whatever custom prefix the user provided
	// Topic example: <UserPrefix/>spBv1.0/DDATA/Area1/Inverter1
	if topicInfo.MessageType != sparkplug.MessageTypeDDATA {
		return
	}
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
	return metricKey(topicInfo, metric.Name),
		func() (*TagInfo, error) {
			return s.getTagInfoByAlias(metric.Name, topicInfo.GroupID, topicInfo.EdgeNodeID)
		}
}

// handleMetric stores one Sparkplug metric (on its tag's worker).
func (s *HistorianService) handleMetric(resolve func() (*TagInfo, error), topicInfo *sparkplug.TopicInfo, key string,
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
	s.devices.saw(deviceKey(topicInfo), key, tagInfo, m.At)
	mqttPayload, ok := s.metricSample(tagInfo, topicInfo, metric, payloadTs, m.At)
	if !ok {
		return
	}
	s.calc.observe(tagInfo.ID, mqttPayload.V, mqttPayload.Ts, mqttPayload.Q)
	s.forward(tagInfo, mqttPayload.V, mqttPayload.Ts, mqttPayload.Q)

	// Store in Redis for real-time queries
	if s.storeRealtimeValue(tagInfo.ID, mqttPayload) {
		s.broadcastRealtimeUpdate(tagInfo.OrganizationID, tagInfo.ID, mqttPayload)
	}

	// After the forwards, which get every value: what is not worth a row here
	// may be there.
	s.keep(tagInfo, mqttPayload, "sparkplug_b", &m, tk)
}

// sparkplugRows is the rows of a Sparkplug message that waited on disk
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
	// Which tags they are first, all of them: the database may be lost again
	// half way, and what has been decided on is not decided twice.
	tags := make([]*TagInfo, len(payload.Metrics))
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
		if err == nil {
			tags[i] = tagInfo
		}
	}
	var rows []historyRow
	for i, tagInfo := range tags {
		if tagInfo == nil {
			continue
		}
		if p, ok := s.metricSample(tagInfo, topicInfo, &payload.Metrics[i], payload.Timestamp, m.At); ok {
			rows = append(rows, s.offer(tagInfo, p, "sparkplug_b", &m)...)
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

// storeRealtimeValue stores the current value in Redis for real-time queries.
//
// It reports false, and leaves the stored value alone, when the sample is
// older than the one already there: a batch of past readings, or a late one,
// must not replace the current value with a reading from hours ago.
func (s *HistorianService) storeRealtimeValue(tagID int, payload MQTTPayload) bool {
	if s.redisAway() {
		return false
	}
	realtimeKey := liveKey(tagID)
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
