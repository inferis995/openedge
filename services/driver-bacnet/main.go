// driver-bacnet reads a BACnet/IP building network: the HVAC, power, lighting
// and fire panels a building management system (Siemens Desigo, for one)
// supervises. One gateway is one network; its tags name a property of an
// object in a device ("1001/AI:3"). Reading only: a write to a BACnet gateway
// is refused by core-api, so nothing here can command a plant.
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
	"sync"
	"syscall"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/configwatch"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
	"github.com/ralph/industrial-edge-middleware/internal/settings"
	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

const logPrefix = "[DRIVER-BACNET]"

// GatewayConfig is the gateway as loaded from the database.
type GatewayConfig struct {
	Gateway models.Gateway
	Tags    []models.Tag
	BACnet  bacnetConfig
	OrgName string
	Site    string
	Area    string
	OrgID   int
	// Topics is where each tag is published, by tag id: its place in the
	// Unified Namespace (internal/uns), which depends on the machine the tag
	// belongs to and not only on this gateway.
	Topics map[int]string
}

// Driver runs one BACnet gateway.
type Driver struct {
	gatewayID int
	orgID     int
	database  *sql.DB
	mqtt      *mqtt.Client

	configMu sync.RWMutex
	config   *GatewayConfig

	net    *network   // the BACnet side: client, devices, points
	alarms *alarmSync // the devices' own alarms
	trends *trendSync // the devices' trend logs, read back after an outage
	// writeMu runs one command at a time.
	writeMu sync.Mutex

	stopChan   chan struct{}
	reloadChan chan struct{}
	discoverCh chan discoverRequest

	prevMu   sync.Mutex
	previous map[int]sample

	connMu    sync.Mutex
	connected bool

	// pub publishes every value: its namespace topic and, with Sparkplug B
	// on (the default), this gateway's edge node.
	pub *sparkplug.Publisher

	settingsManager *settings.Manager
	alarmManager    *alarms.Manager
}

type sample struct {
	value   interface{}
	quality int
}

func main() {
	log.Println(logPrefix, "starting")
	if err := run(); err != nil {
		log.Fatalf("%s %v", logPrefix, err)
	}
}

// run starts the driver and blocks until it is told to stop.
func run() error {
	gatewayID, err := strconv.Atoi(getEnv("GATEWAY_ID", ""))
	if err != nil {
		return fmt.Errorf("GATEWAY_ID is required")
	}
	orgID := getEnvInt("ORG_ID", 0)

	dbCfg := db.Config{
		Host:     getEnv("DB_HOST", "postgres"),
		Port:     getEnvInt("DB_PORT", 5432),
		User:     getEnv("DB_USER", "postgres"),
		Password: getEnv("DB_PASSWORD", "postgres"),
		Database: getEnv("DB_NAME", "industrial_edge"),
	}
	var database *sql.DB
	for attempt := 1; ; attempt++ {
		database, err = db.Connect(db.ForDriver(&dbCfg))
		if err == nil {
			break
		}
		if attempt == 30 {
			return fmt.Errorf("database: %w", err)
		}
		time.Sleep(2 * time.Second)
	}
	defer func() { _ = database.Close() }()

	mqttCfg := mqtt.Config{
		Host:          getEnv("MQTT_HOST", "localhost"),
		Port:          getEnvInt("MQTT_PORT", 1883),
		ClientID:      fmt.Sprintf("driver-bacnet-%d", gatewayID),
		Username:      getEnv("MQTT_USERNAME", ""),
		Password:      getEnv("MQTT_PASSWORD", ""),
		CleanSession:  true,
		AutoReconnect: true,
		KeepAlive:     30 * time.Second,
		LWTTopic:      topics.Health(orgID, gatewayID),
		LWTPayload:    "offline",
		LWTRetained:   true,
		// Store-and-forward, as every driver: a broker outage is a gap on
		// disk, not in the history.
		SpoolPath:     fmt.Sprintf("%s/driver-bacnet-%d.jsonl", getEnv("SPOOL_DIR", "/var/lib/openedge/spool"), gatewayID),
		SpoolMaxBytes: int64(getEnvInt("SPOOL_MAX_BYTES", 64<<20)),
	}
	mqttClient := mqtt.NewClient(mqttCfg)
	if err = mqttClient.Connect(); err != nil {
		return fmt.Errorf("MQTT: %w", err)
	}
	defer mqttClient.Disconnect(1000)

	d := &Driver{
		gatewayID:       gatewayID,
		orgID:           orgID,
		database:        database,
		mqtt:            mqttClient,
		stopChan:        make(chan struct{}),
		reloadChan:      make(chan struct{}, 1),
		discoverCh:      make(chan discoverRequest, 1),
		previous:        map[int]sample{},
		settingsManager: settings.NewManager(database),
	}
	d.pub = sparkplug.NewPublisher(mqttClient, &sparkplug.Setup{MQTT: mqttCfg, Mode: d.publishMode})
	d.net = newNetwork(d)
	d.alarms = newAlarmSync(d)
	d.trends = newTrendSync(d)
	if err = d.settingsManager.Load(); err != nil {
		log.Printf("%s settings: %v", logPrefix, err)
	}
	watch := configwatch.New(database, gatewayID)
	if err = d.loadConfig(); err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	if err = mqttClient.Subscribe(fmt.Sprintf("sys/command/reload/%d", gatewayID), watch.Start(d.handleReload, d.settingsManager.Load)); err != nil {
		return fmt.Errorf("subscribe reload: %w", err)
	}
	if err = mqttClient.Subscribe(discoverTopic(gatewayID), d.handleDiscover); err != nil {
		return fmt.Errorf("subscribe discovery: %w", err)
	}
	// Commands core-api has let through (cmd/write/{gateway} only: the
	// legacy and Sparkplug command topics are not taken by this driver).
	// The identify step of the OT asset inventory (docs/modules/OT_ASSETS.md).
	ident := &otident.Handler{DB: database, GatewayID: gatewayID, Protocol: "bacnet", Read: d.identify, LogPrefix: logPrefix}
	if err = mqttClient.Subscribe(otident.Topic(gatewayID), ident.OnMessage); err != nil {
		return fmt.Errorf("subscribe identify: %w", err)
	}
	if err = mqttClient.Subscribe(fmt.Sprintf("cmd/write/%d", gatewayID), d.handleWriteCommand); err != nil {
		return fmt.Errorf("subscribe commands: %w", err)
	}
	if err = mqttClient.Subscribe(fmt.Sprintf("sys/bacnet/ack/%d", gatewayID), d.alarms.onAckRequest); err != nil {
		return fmt.Errorf("subscribe acknowledgements: %w", err)
	}
	if err = mqttClient.Subscribe(scheduleTopic(gatewayID), d.handleScheduleRequest); err != nil {
		return fmt.Errorf("subscribe schedules: %w", err)
	}
	go d.alarms.run(d.stopChan)

	d.alarmManager = alarms.NewManager(database, mqttClient, gatewayID)
	d.alarmManager.OnAlarmEvent = d.publishAlarmEvent
	go d.alarmManager.StartTicker(context.Background())

	go d.loop()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Println(logPrefix, "shutting down")
	// Announce the edge node's death to Sparkplug hosts before we go.
	d.pub.Close()
	close(d.stopChan)
	d.net.close()
	return nil
}

// discoverTopic is where core-api asks this gateway to scan its network.
func discoverTopic(gatewayID int) string { return fmt.Sprintf("sys/bacnet/discover/%d", gatewayID) }

func (d *Driver) loadConfig() error {
	var gw models.Gateway
	var raw []byte
	var orgID int
	var orgName, siteName, areaName string
	err := d.database.QueryRowContext(context.Background(), `
		SELECT g.id, g.area_id, g.name, g.driver_type, g.connection_config, g.scan_rate_ms, g.enabled,
		       o.id, o.name, s.name, a.name
		FROM gateways g
		JOIN areas a ON g.area_id = a.id
		JOIN sites s ON a.site_id = s.id
		JOIN organizations o ON s.org_id = o.id
		WHERE g.id = $1`, d.gatewayID).Scan(
		&gw.ID, &gw.AreaID, &gw.Name, &gw.DriverType, &raw, &gw.ScanRateMs, &gw.Enabled,
		&orgID, &orgName, &siteName, &areaName)
	if err != nil {
		return fmt.Errorf("gateway %d: %w", d.gatewayID, err)
	}
	if err = json.Unmarshal(raw, &gw.ConnectionConfig); err != nil {
		return fmt.Errorf("connection_config: %w", err)
	}
	bc, err := parseConfig(gw.ConnectionConfig)
	if err != nil {
		return fmt.Errorf("connection_config: %w", err)
	}
	rows, err := d.database.QueryContext(context.Background(),
		`SELECT `+models.DriverTagColumns+` FROM tags WHERE gateway_id = $1 ORDER BY id`, d.gatewayID)
	if err != nil {
		return fmt.Errorf("tags: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var tags []models.Tag
	for rows.Next() {
		var t models.Tag
		if err := models.ScanDriverTag(rows, &t); err != nil {
			return fmt.Errorf("tag: %w", err)
		}
		tags = append(tags, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	unsTopics, unsErr := d.pub.Load(context.Background(), d.database, d.gatewayID)
	if unsErr != nil {
		// Keep the previous configuration rather than publish nowhere.
		return fmt.Errorf("placing the tags in the namespace: %w", unsErr)
	}
	cfg := &GatewayConfig{Topics: unsTopics, Gateway: gw, Tags: tags, BACnet: bc, OrgID: orgID,
		OrgName: naming.Slug(orgName), Site: naming.Slug(siteName), Area: naming.Slug(areaName)}
	d.configMu.Lock()
	d.config = cfg
	d.configMu.Unlock()
	if err := d.net.configure(cfg); err != nil {
		log.Printf("%s %v", logPrefix, err)
		d.setConnected(false)
	}
	log.Printf("%s gateway %q: %d tags, local %s, COV %v", logPrefix, gw.Name, len(tags), bc.LocalAddr, bc.COV)
	return nil
}

func (d *Driver) cfg() *GatewayConfig {
	d.configMu.RLock()
	defer d.configMu.RUnlock()
	return d.config
}

func (d *Driver) loop() {
	ticker := time.NewTicker(scanRate(d.cfg().Gateway.ScanRateMs))
	defer ticker.Stop()
	health := time.NewTicker(30 * time.Second)
	defer health.Stop()
	d.poll()
	for {
		select {
		case <-d.stopChan:
			return
		case <-d.reloadChan:
			if err := d.loadConfig(); err != nil {
				log.Printf("%s reload: %v", logPrefix, err)
				continue
			}
			ticker.Reset(scanRate(d.cfg().Gateway.ScanRateMs))
			// New tags have a value now, not a scan period from now.
			d.poll()
		case req := <-d.discoverCh:
			d.discover(req)
		case <-health.C:
			status := "online"
			if !d.isConnected() {
				status = "error"
			}
			_ = d.mqtt.PublishWithQoS(topics.Health(d.orgID, d.gatewayID), status, 1, true)
		case <-ticker.C:
			d.poll()
		}
	}
}

func (d *Driver) poll() {
	cfg := d.cfg()
	if cfg == nil || !cfg.Gateway.Enabled {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	d.net.poll(ctx)
}

func (d *Driver) handleReload(_ string, _ []byte) {
	if d.alarmManager != nil {
		d.alarmManager.LoadDefinitions()
	}
	select {
	case d.reloadChan <- struct{}{}:
	default:
	}
}

func (d *Driver) handleDiscover(_ string, payload []byte) {
	var req discoverRequest
	_ = json.Unmarshal(payload, &req)
	select {
	case d.discoverCh <- req:
	default:
		log.Printf("%s a discovery is already queued", logPrefix)
	}
}

// ---------------------------------------------------------------------------
// Connection state and Sparkplug
// ---------------------------------------------------------------------------

func (d *Driver) isConnected() bool {
	d.connMu.Lock()
	defer d.connMu.Unlock()
	return d.connected
}

// setConnected records whether any device answers; Sparkplug hears of the
// change as DBIRTH / DDEATH.
func (d *Driver) setConnected(up bool) {
	d.connMu.Lock()
	was := d.connected
	d.connected = up
	d.connMu.Unlock()
	if up == was {
		return
	}
	// The edge node's devices die (DDEATH) and are born again (DBIRTH).
	d.pub.SetOnline(up)
}

// ---------------------------------------------------------------------------
// Publishing
// ---------------------------------------------------------------------------

// report publishes a tag's value when it changed (or its quality did), and
// runs the tag's alarms on it. A bad reading with no value republishes the
// last one with bad quality, so nothing downstream trusts it.
func (d *Driver) report(tag *models.Tag, value interface{}, quality int, ts time.Time) {
	d.prevMu.Lock()
	prev, seen := d.previous[tag.ID]
	if value == nil {
		value = prev.value
	}
	publish := !seen || prev.quality != quality
	if !publish {
		if d.settingsManager != nil {
			publish = d.settingsManager.ShouldPublish(tag.ID, value, prev.value, quality, prev.quality)
		} else {
			publish = prev.value != value
		}
	}
	if publish {
		d.previous[tag.ID] = sample{value: value, quality: quality}
	}
	d.prevMu.Unlock()

	if d.alarmManager != nil && value != nil {
		opcQuality := 192
		if quality == qualityBad {
			opcQuality = 0
		}
		d.alarmManager.EvaluateTag(tag.ID, tag.Alias, scaling.Apply(value, scaling.FromTag(tag)), opcQuality)
	}
	if publish {
		d.publish(tag, value, quality, ts.UnixMilli())
	}
}

func (d *Driver) publish(tag *models.Tag, value interface{}, quality int, ts int64) {
	sc := scaling.FromTag(tag)
	if err := d.pub.Publish(tag.ID, scaling.Apply(value, sc), quality, ts, sc.Enabled); err != nil {
		log.Printf("%s publish %s: %v", logPrefix, tag.Alias, err)
	}
}

// publishMode is the platform's publish mode (System → MQTT).
func (d *Driver) publishMode() models.PublishMode {
	if d.settingsManager == nil {
		return models.PublishModeDual
	}
	return d.settingsManager.Get().PublishMode
}

// AlarmEventPayload is the sys/alarms message core-api turns into
// notifications; the same shape every driver sends.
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

//nolint:gocritic // hugeParam: the signature is alarms.Manager's OnAlarmEvent
func (d *Driver) publishAlarmEvent(eventID, tagID int, alias string, def models.AlarmDefinition, val float64, status string) {
	cfg := d.cfg()
	if cfg == nil {
		return
	}
	var threshold float64
	if def.Threshold != nil {
		threshold = *def.Threshold
	}
	topic := fmt.Sprintf("sys/alarms/%d/%s/%s/%s/%s", cfg.OrgID, cfg.Site, cfg.Area, naming.Slug(cfg.Gateway.Name), naming.Slug(alias))
	payload, err := json.Marshal(AlarmEventPayload{EventID: eventID, TagID: tagID, DefinitionID: def.ID,
		Status: status, AlarmType: def.AlarmType, Severity: def.Severity, Message: def.Message,
		ValueAtTrigger: val, Threshold: threshold, TagAlias: alias, Timestamp: time.Now().UnixMilli()})
	if err != nil {
		return
	}
	if err := d.mqtt.PublishWithQoS(topic, string(payload), 1, false); err != nil {
		log.Printf("%s alarm %s: %v", logPrefix, alias, err)
	}
}

// ---------------------------------------------------------------------------

func scanRate(ms int) time.Duration {
	if ms < 100 {
		return time.Second
	}
	return time.Duration(ms) * time.Millisecond
}

func getEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func getEnvInt(key string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return v
	}
	return def
}
