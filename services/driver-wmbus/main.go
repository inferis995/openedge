// driver-wmbus receives wireless M-Bus meters (EN 13757-4, OMS: heat,
// water, gas, electricity, heat cost allocators) through a USB receiver
// stick on the box: IMST iM871A's HCI framing, in mode T1, C1 or S1. It
// listens: every telegram heard is decoded (AES-128 with the meter's key
// when encrypted: security mode 5, CBC, or the extended link layer's CTR;
// the keys are kept encrypted with ENCRYPTION_KEY), its meter recorded in
// wmbus_meters (identity, signal, records) for import, and the tags of its
// records published. A tag is a record of a meter: "12345678/0". A meter
// silent longer than stale_s has its tags marked bad. Meters are read only.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
	"github.com/ralph/industrial-edge-middleware/internal/settings"
	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/wmbus"
)

const logPrefix = "[DRIVER-WMBUS]"

// Quality, as every driver publishes it: 0 good, 2 bad.
const (
	qualityGood = 0
	qualityBad  = 2
)

// GatewayConfig is the gateway as loaded from the database.
type GatewayConfig struct {
	Gateway models.Gateway
	Tags    []models.Tag
	WMBus   wmbus.GatewayConfig
	// Keys are the meters' AES keys, by meter id.
	Keys    map[string][]byte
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
	ref wmbus.PointRef
}

// Driver runs one wireless M-Bus gateway.
type Driver struct {
	gatewayID int
	orgID     int
	database  *sql.DB
	mqtt      *mqtt.Client

	configMu sync.RWMutex
	config   *GatewayConfig
	byMeter  map[string][]point

	recvMu     sync.Mutex
	recvKey    string
	recvCancel context.CancelFunc

	frames     chan wmbus.Frame
	stopChan   chan struct{}
	reloadChan chan struct{}

	catalog *catalog

	prevMu   sync.Mutex
	previous map[int]sample

	connMu    sync.Mutex
	connected bool

	lastHeardMu sync.Mutex
	lastHeard   map[string]time.Time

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
		ClientID:      fmt.Sprintf("driver-wmbus-%d", gatewayID),
		Username:      getEnv("MQTT_USERNAME", ""),
		Password:      getEnv("MQTT_PASSWORD", ""),
		CleanSession:  true,
		AutoReconnect: true,
		KeepAlive:     30 * time.Second,
		LWTTopic:      topics.Health(orgID, gatewayID),
		LWTPayload:    "offline",
		LWTRetained:   true,
		SpoolPath:     fmt.Sprintf("%s/driver-wmbus-%d.jsonl", getEnv("SPOOL_DIR", "/var/lib/openedge/spool"), gatewayID),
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
		frames:          make(chan wmbus.Frame, 256),
		previous:        map[int]sample{},
		lastHeard:       map[string]time.Time{},
		settingsManager: settings.NewManager(database),
	}
	d.catalog = newCatalog(d)
	d.pub = sparkplug.NewPublisher(mqttClient, &sparkplug.Setup{MQTT: mqttCfg, Mode: d.publishMode})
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
	d.recvMu.Lock()
	if d.recvCancel != nil {
		d.recvCancel()
	}
	d.recvMu.Unlock()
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
	wc, err := wmbus.ParseGatewayConfig(gw.ConnectionConfig)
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
		if err = models.ScanDriverTag(rows, &t); err != nil {
			return fmt.Errorf("tag: %w", err)
		}
		tags = append(tags, t)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	unsTopics, unsErr := d.pub.Load(context.Background(), d.database, d.gatewayID)
	if unsErr != nil {
		// Keep the previous configuration rather than publish nowhere.
		return fmt.Errorf("placing the tags in the namespace: %w", unsErr)
	}
	keys, err := d.loadKeys()
	if err != nil {
		return err
	}
	cfg := &GatewayConfig{Topics: unsTopics, Gateway: gw, Tags: tags, WMBus: wc, Keys: keys, OrgID: orgID,
		OrgName: naming.Slug(orgName), Site: naming.Slug(siteName), Area: naming.Slug(areaName)}
	byMeter := map[string][]point{}
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		ref, perr := wmbus.ParsePointRef(t.Code)
		if perr != nil {
			log.Printf("%s tag %q: %v", logPrefix, t.Alias, perr)
			continue
		}
		byMeter[ref.Meter] = append(byMeter[ref.Meter], point{tag: t, ref: ref})
	}
	d.configMu.Lock()
	d.config, d.byMeter = cfg, byMeter
	d.configMu.Unlock()
	d.ensureReceiver(cfg)
	log.Printf("%s gateway %q: %d tags on %d meters, %d keys, %s on %s, mode %s", logPrefix, gw.Name, len(tags),
		len(byMeter), len(keys), wc.Stick, wc.Address(), wc.Mode)
	return nil
}

// loadKeys reads the meters' keys, decrypted with ENCRYPTION_KEY. A key that
// does not decrypt is left out (its meter reads as having none).
func (d *Driver) loadKeys() (map[string][]byte, error) {
	rows, err := d.database.QueryContext(context.Background(),
		`SELECT meter_id, key_enc FROM wmbus_keys WHERE gateway_id = $1`, d.gatewayID)
	if err != nil {
		return nil, fmt.Errorf("keys: %w", err)
	}
	defer func() { _ = rows.Close() }()
	keys := map[string][]byte{}
	for rows.Next() {
		var id, enc string
		if rows.Scan(&id, &enc) != nil {
			continue
		}
		plain, derr := crypto.Decrypt(enc)
		if derr != nil {
			log.Printf("%s the key of meter %s does not decrypt (ENCRYPTION_KEY?): %v", logPrefix, id, derr)
			continue
		}
		k, kerr := wmbus.ParseKey(plain)
		if kerr != nil {
			log.Printf("%s the key of meter %s: %v", logPrefix, id, kerr)
			continue
		}
		keys[id] = k
	}
	return keys, rows.Err()
}

// ensureReceiver opens the stick, or opens it again when its settings
// changed (a change of tags or keys only reads them).
func (d *Driver) ensureReceiver(cfg *GatewayConfig) {
	key := fmt.Sprintf("%v|%+v", cfg.Gateway.Enabled, cfg.WMBus)
	d.recvMu.Lock()
	defer d.recvMu.Unlock()
	if key == d.recvKey {
		return
	}
	if d.recvCancel != nil {
		d.recvCancel()
		d.recvCancel = nil
	}
	d.recvKey = key
	if !cfg.Gateway.Enabled {
		d.setConnected(false)
		return
	}
	r, err := wmbus.NewReceiver(&cfg.WMBus)
	if err != nil {
		log.Printf("%s %v", logPrefix, err)
		return
	}
	r.OnFrame = func(f wmbus.Frame) {
		select {
		case d.frames <- f:
		default:
			log.Printf("%s telegram queue full: one dropped", logPrefix)
		}
	}
	r.OnState = d.onState
	ctx, cancel := context.WithCancel(context.Background())
	d.recvCancel = cancel
	go r.Run(ctx)
}

func (d *Driver) onState(up bool, err error) {
	if up {
		log.Printf("%s receiving", logPrefix)
	} else {
		log.Printf("%s the stick is not open: %v", logPrefix, err)
	}
	d.setConnected(up)
}

func (d *Driver) cfg() *GatewayConfig {
	d.configMu.RLock()
	defer d.configMu.RUnlock()
	return d.config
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
			}
		case f := <-d.frames:
			d.handleFrame(f)
		case <-health.C:
			status := "online"
			if !d.isConnected() {
				status = "error"
			}
			_ = d.mqtt.PublishWithQoS(topics.Health(d.orgID, d.gatewayID), status, 1, true)
			d.markStale()
			d.catalog.flush()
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

// handleFrame decodes a telegram, records its meter and publishes its tags.
func (d *Driver) handleFrame(f wmbus.Frame) {
	cfg := d.cfg()
	if cfg == nil || len(f.Data) < 11 {
		return
	}
	id := wmbus.MeterID(f.Data)
	tel, err := wmbus.Decode(f.Data, cfg.Keys[id])
	if tel == nil {
		return
	}
	if errors.Is(err, wmbus.ErrNoKey) && tel.ID != id && cfg.Keys[tel.ID] != nil {
		// A long header: the key is the meter's, not the converter's.
		tel, err = wmbus.Decode(f.Data, cfg.Keys[tel.ID])
	}
	d.catalog.seen(cfg, tel, f.RSSI, err)
	d.configMu.RLock()
	points := d.byMeter[tel.ID]
	d.configMu.RUnlock()
	if len(points) == 0 {
		return
	}
	now := time.Now()
	if err != nil {
		if d.firstFailure(points[0].tag.ID) {
			log.Printf("%s meter %s: %v", logPrefix, tel.ID, err)
		}
		for _, p := range points {
			d.report(p.tag, nil, qualityBad, now)
		}
		return
	}
	d.lastHeardMu.Lock()
	d.lastHeard[tel.ID] = now
	d.lastHeardMu.Unlock()
	for _, p := range points {
		if p.ref.Record >= len(tel.Records) {
			log.Printf("%s %s: meter %s sent %d records", logPrefix, p.tag.Alias, tel.ID, len(tel.Records))
			d.report(p.tag, nil, qualityBad, now)
			continue
		}
		d.report(p.tag, tel.Records[p.ref.Record].Value, qualityGood, now)
	}
}

// markStale marks bad the tags of meters silent longer than stale_s.
func (d *Driver) markStale() {
	cfg := d.cfg()
	if cfg == nil {
		return
	}
	now := time.Now()
	d.configMu.RLock()
	byMeter := d.byMeter
	d.configMu.RUnlock()
	for meter, points := range byMeter {
		d.lastHeardMu.Lock()
		last, ok := d.lastHeard[meter]
		if !ok {
			// Not heard since the start: the stale time counts from it.
			d.lastHeard[meter] = now
			last = now
		}
		d.lastHeardMu.Unlock()
		if now.Sub(last) < cfg.WMBus.Stale {
			continue
		}
		for _, p := range points {
			d.report(p.tag, nil, qualityBad, now)
		}
	}
}

// firstFailure says whether a tag was good before (an error is logged
// once, not every telegram).
func (d *Driver) firstFailure(tagID int) bool {
	d.prevMu.Lock()
	defer d.prevMu.Unlock()
	p, ok := d.previous[tagID]
	return !ok || p.quality != qualityBad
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
	// The edge node's devices die (DDEATH) and are born again (DBIRTH).
	d.pub.SetOnline(up)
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
