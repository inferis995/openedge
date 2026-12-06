// driver-knx reads a KNX building bus through a KNX IP interface (tunnel)
// or router (multicast routing): lighting, blinds, heating valves, room
// thermostats, meters. A tag is a group address in a datapoint type
// ("1/1/1:9.001"); its value comes from the bus whenever a device sends it,
// and is asked for (GroupValueRead) when the driver connects. Commands are
// GroupValueWrite, off unless the gateway allows them.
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
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/knx"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
	"github.com/ralph/industrial-edge-middleware/internal/settings"
	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

const logPrefix = "[DRIVER-KNX]"

// Quality, as every driver publishes it: 0 good, 2 bad.
const (
	qualityGood = 0
	qualityBad  = 2
)

// GatewayConfig is the gateway as loaded from the database.
type GatewayConfig struct {
	Gateway models.Gateway
	Tags    []models.Tag
	KNX     knx.GatewayConfig
	OrgName string
	Site    string
	Area    string
	OrgID   int
	// Topics is where each tag is published, by tag id: its place in the
	// Unified Namespace (internal/uns), which depends on the machine the tag
	// belongs to and not only on this gateway.
	Topics map[int]string
}

type point struct {
	tag *models.Tag
	ref knx.PointRef
}

// Driver runs one KNX gateway.
type Driver struct {
	gatewayID int
	orgID     int
	database  *sql.DB
	mqtt      *mqtt.Client

	configMu sync.RWMutex
	config   *GatewayConfig
	byGA     map[knx.GroupAddress][]point

	clientMu     sync.Mutex
	client       *knx.Client
	clientKey    string
	clientCancel context.CancelFunc

	stopChan   chan struct{}
	reloadChan chan struct{}

	prevMu   sync.Mutex
	previous map[int]sample

	connMu    sync.Mutex
	connected bool

	waitMu  sync.Mutex
	waiters map[knx.GroupAddress][]chan knx.Telegram

	monitor *busMonitor
	writeMu sync.Mutex

	sparkplugMu     sync.RWMutex
	sparkplugClient *sparkplug.SparkplugClient
	dualPublisher   *sparkplug.DualPublisher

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

	mqttClient := mqtt.NewClient(mqtt.Config{
		Host:          getEnv("MQTT_HOST", "localhost"),
		Port:          getEnvInt("MQTT_PORT", 1883),
		ClientID:      fmt.Sprintf("driver-knx-%d", gatewayID),
		Username:      getEnv("MQTT_USERNAME", ""),
		Password:      getEnv("MQTT_PASSWORD", ""),
		CleanSession:  true,
		AutoReconnect: true,
		KeepAlive:     30 * time.Second,
		LWTTopic:      topics.Health(orgID, gatewayID),
		LWTPayload:    "offline",
		LWTRetained:   true,
		SpoolPath:     fmt.Sprintf("%s/driver-knx-%d.jsonl", getEnv("SPOOL_DIR", "/var/lib/openedge/spool"), gatewayID),
		SpoolMaxBytes: int64(getEnvInt("SPOOL_MAX_BYTES", 64<<20)),
	})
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
		previous:        map[int]sample{},
		waiters:         map[knx.GroupAddress][]chan knx.Telegram{},
		settingsManager: settings.NewManager(database),
	}
	d.monitor = newBusMonitor(d)
	if err = d.settingsManager.Load(); err != nil {
		log.Printf("%s settings: %v", logPrefix, err)
	}
	if err = d.loadConfig(); err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	if getEnv("SPARKPLUG_ENABLED", "true") == "true" {
		d.initSparkplug()
	}
	if err = mqttClient.Subscribe(fmt.Sprintf("sys/command/reload/%d", gatewayID), d.handleReload); err != nil {
		return fmt.Errorf("subscribe reload: %w", err)
	}
	if err = mqttClient.Subscribe(fmt.Sprintf("cmd/write/%d", gatewayID), d.handleWriteCommand); err != nil {
		return fmt.Errorf("subscribe commands: %w", err)
	}
	d.alarmManager = alarms.NewManager(database, mqttClient, gatewayID)
	d.alarmManager.OnAlarmEvent = d.publishAlarmEvent
	go d.alarmManager.StartTicker(context.Background())
	go d.monitor.run(d.stopChan)
	go d.loop()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Println(logPrefix, "shutting down")
	d.publishDDEATH()
	close(d.stopChan)
	d.clientMu.Lock()
	if d.clientCancel != nil {
		d.clientCancel()
	}
	d.clientMu.Unlock()
	time.Sleep(200 * time.Millisecond) // the tunnel's disconnect goes out
	return nil
}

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
	kc, err := knx.ParseGatewayConfig(gw.ConnectionConfig)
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
	unsTopics, unsErr := uns.GatewayTopics(context.Background(), d.database, d.gatewayID)
	if unsErr != nil {
		// Keep the previous configuration rather than publish nowhere.
		return fmt.Errorf("placing the tags in the namespace: %w", unsErr)
	}
	cfg := &GatewayConfig{Topics: unsTopics, Gateway: gw, Tags: tags, KNX: kc, OrgID: orgID,
		OrgName: naming.Slug(orgName), Site: naming.Slug(siteName), Area: naming.Slug(areaName)}
	byGA := map[knx.GroupAddress][]point{}
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		ref, perr := knx.ParsePointRef(t.Code)
		if perr != nil {
			log.Printf("%s tag %q: %v", logPrefix, t.Alias, perr)
			continue
		}
		byGA[ref.Status] = append(byGA[ref.Status], point{tag: t, ref: ref})
	}
	d.configMu.Lock()
	d.config, d.byGA = cfg, byGA
	d.configMu.Unlock()
	d.ensureClient(cfg)
	log.Printf("%s gateway %q: %d tags, %s %s", logPrefix, gw.Name, len(tags), kc.Mode, kc.Gateway)
	return nil
}

func (d *Driver) cfg() *GatewayConfig {
	d.configMu.RLock()
	defer d.configMu.RUnlock()
	return d.config
}

func (d *Driver) points(ga knx.GroupAddress) []point {
	d.configMu.RLock()
	defer d.configMu.RUnlock()
	return d.byGA[ga]
}

// ensureClient starts the bus connection, or starts it again when the
// connection settings changed (a change of tags only reads them).
func (d *Driver) ensureClient(cfg *GatewayConfig) {
	cc := cfg.KNX.ClientConfig()
	key := fmt.Sprintf("%v|%+v", cfg.Gateway.Enabled, cc)
	d.clientMu.Lock()
	defer d.clientMu.Unlock()
	if key == d.clientKey && d.client != nil {
		if d.client.Connected() && cfg.KNX.ReadOnStart {
			go d.readAll()
		}
		return
	}
	if d.clientCancel != nil {
		d.clientCancel()
		d.client, d.clientCancel = nil, nil
	}
	d.clientKey = key
	if !cfg.Gateway.Enabled {
		return
	}
	c := knx.NewClient(&cc)
	c.OnTelegram = d.onTelegram
	c.OnState = d.onState
	ctx, cancel := context.WithCancel(context.Background())
	d.client, d.clientCancel = c, cancel
	go c.Run(ctx)
}

func (d *Driver) currentClient() *knx.Client {
	d.clientMu.Lock()
	defer d.clientMu.Unlock()
	return d.client
}

func (d *Driver) onState(up bool, err error) {
	if up {
		log.Printf("%s on the bus", logPrefix)
	} else {
		log.Printf("%s off the bus: %v", logPrefix, err)
	}
	d.setConnected(up)
	if !up {
		cfg := d.cfg()
		if cfg == nil {
			return
		}
		for i := range cfg.Tags {
			d.report(&cfg.Tags[i], nil, qualityBad, time.Now())
		}
		return
	}
	if cfg := d.cfg(); cfg != nil && cfg.KNX.ReadOnStart {
		go d.readAll()
	}
}

// onTelegram takes every group telegram seen on the bus.
func (d *Driver) onTelegram(t knx.Telegram) {
	if cfg := d.cfg(); cfg != nil && cfg.KNX.Monitor {
		d.monitor.seen(&t)
	}
	if t.APCI == knx.APCIRead {
		return
	}
	now := time.Now()
	for _, p := range d.points(t.Dst) {
		v, err := p.ref.DPT.Decode(t.Payload)
		if err != nil {
			log.Printf("%s %s (%s): %v", logPrefix, p.tag.Alias, p.ref, err)
			continue
		}
		d.report(p.tag, v, qualityGood, now)
	}
	d.waitMu.Lock()
	ws := d.waiters[t.Dst]
	delete(d.waiters, t.Dst)
	d.waitMu.Unlock()
	for _, w := range ws {
		select {
		case w <- t:
		default:
		}
	}
}

// waitFor returns a channel that gets the next value telegram to ga.
func (d *Driver) waitFor(ga knx.GroupAddress) chan knx.Telegram {
	ch := make(chan knx.Telegram, 1)
	d.waitMu.Lock()
	d.waiters[ga] = append(d.waiters[ga], ch)
	d.waitMu.Unlock()
	return ch
}

// readAll asks the value of every tag's group address, once each.
func (d *Driver) readAll() {
	c := d.currentClient()
	if c == nil {
		return
	}
	d.configMu.RLock()
	gas := make([]knx.GroupAddress, 0, len(d.byGA))
	for ga := range d.byGA {
		gas = append(gas, ga)
	}
	d.configMu.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	for _, ga := range gas {
		if err := c.Send(ctx, knx.Telegram{Dst: ga, APCI: knx.APCIRead}); err != nil {
			log.Printf("%s read %s: %v", logPrefix, ga, err)
			if err == knx.ErrNotConnected {
				return
			}
		}
	}
}

func (d *Driver) loop() {
	health := time.NewTicker(30 * time.Second)
	defer health.Stop()
	for {
		select {
		case <-d.stopChan:
			return
		case <-d.reloadChan:
			if err := d.loadConfig(); err != nil {
				log.Printf("%s reload: %v", logPrefix, err)
				continue
			}
			if getEnv("SPARKPLUG_ENABLED", "true") == "true" {
				d.initSparkplug()
			}
		case <-health.C:
			status := "online"
			if !d.isConnected() {
				status = "error"
			}
			_ = d.mqtt.PublishWithQoS(topics.Health(d.orgID, d.gatewayID), status, 1, true)
		}
	}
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

// ---------------------------------------------------------------------------
// Connection state, Sparkplug, publishing (as every driver)
// ---------------------------------------------------------------------------

func (d *Driver) isConnected() bool {
	d.connMu.Lock()
	defer d.connMu.Unlock()
	return d.connected
}

func (d *Driver) setConnected(up bool) {
	d.connMu.Lock()
	was := d.connected
	d.connected = up
	d.connMu.Unlock()
	if up == was {
		return
	}
	status := "online"
	if !up {
		status = "error"
	}
	_ = d.mqtt.PublishWithQoS(topics.Health(d.orgID, d.gatewayID), status, 1, true)
	cfg := d.cfg()
	d.sparkplugMu.RLock()
	sp := d.sparkplugClient
	d.sparkplugMu.RUnlock()
	if sp == nil || !sp.IsConnected() || cfg == nil {
		return
	}
	if !up {
		_ = sp.PublishDDEATH(naming.Slug(cfg.Gateway.Name))
		return
	}
	var tags []sparkplug.TagData
	d.prevMu.Lock()
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		tags = append(tags, sparkplug.TagData{TagID: t.ID, DeviceID: t.Alias, Value: d.previous[t.ID].value,
			DataType: t.DataType, Timestamp: time.Now().UnixMilli(), Quality: 192, OrgID: cfg.OrgID})
	}
	d.prevMu.Unlock()
	if err := sp.PublishDBIRTH(naming.Slug(cfg.Gateway.Name), tags); err != nil {
		log.Printf("%s DBIRTH: %v", logPrefix, err)
	}
}

func (d *Driver) initSparkplug() {
	cfg := d.cfg()
	if cfg == nil {
		return
	}
	d.sparkplugMu.Lock()
	defer d.sparkplugMu.Unlock()
	group := sparkplug.BuildGroupID(cfg.OrgName, cfg.Site)
	node := sparkplug.BuildEdgeNodeID(cfg.Area, cfg.Gateway.Name)
	d.sparkplugClient = sparkplug.NewClient(sparkplug.Config{
		MQTTHost:     getEnv("MQTT_HOST", "localhost"),
		MQTTPort:     getEnvInt("MQTT_PORT", 1883),
		MQTTClientID: fmt.Sprintf("sparkplug-knx-%d", d.gatewayID),
		GroupID:      group,
		EdgeNodeID:   node,
		EnableLegacy: true,
	}, d.mqtt)
	d.sparkplugClient.SetConnected(true)
	d.dualPublisher = sparkplug.NewDualPublisher(d.sparkplugClient, cfg.OrgName, cfg.Site, cfg.Area, cfg.Gateway.Name, cfg.OrgID)
}

func (d *Driver) publishDDEATH() {
	cfg := d.cfg()
	d.sparkplugMu.RLock()
	sp := d.sparkplugClient
	d.sparkplugMu.RUnlock()
	if sp != nil && sp.IsConnected() && cfg != nil {
		_ = sp.PublishDDEATH(naming.Slug(cfg.Gateway.Name))
	}
}

// report publishes a tag's value when it changed (or its quality did), and
// runs the tag's alarms on it.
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
	cfg := d.cfg()
	if cfg == nil {
		return
	}
	sc := scaling.FromTag(tag)
	value = scaling.Apply(value, sc)
	mode := models.PublishModeDual
	if d.settingsManager != nil {
		mode = d.settingsManager.Get().PublishMode
	}
	d.sparkplugMu.RLock()
	dual, sp := d.dualPublisher, d.sparkplugClient
	d.sparkplugMu.RUnlock()
	switch {
	case mode == models.PublishModeSparkplugOnly:
		if sp != nil && sp.IsConnected() {
			if err := sp.PublishSingleTag(naming.Slug(cfg.Gateway.Name), sparkplug.TagData{
				TagID: tag.ID, DeviceID: tag.Alias, Value: value, DataType: tag.DataType,
				Timestamp: ts, Quality: quality, OrgID: cfg.OrgID, EUScaled: sc.Enabled,
			}); err != nil {
				log.Printf("%s Sparkplug %s: %v", logPrefix, tag.Alias, err)
			}
		}
	case mode == models.PublishModeLegacyOnly || dual == nil:
		if err := uns.PublishValue(d.mqtt, cfg.Topics[tag.ID], models.TagPayload{TagID: tag.ID, OrgID: cfg.OrgID, Value: value,
			Timestamp: ts, Quality: quality, EUScaled: sc.Enabled}); err != nil {
			log.Printf("%s publish %s: %v", logPrefix, tag.Alias, err)
		}
	default:
		if err := dual.Publish(tag.ID, tag.Alias, cfg.Topics[tag.ID], value, tag.DataType, quality, ts, sc.Enabled, d.mqtt); err != nil {
			log.Printf("%s publish %s: %v", logPrefix, tag.Alias, err)
		}
	}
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
