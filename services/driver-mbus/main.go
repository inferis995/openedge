// driver-mbus reads the meters of a wired M-Bus segment (heat, water, gas,
// electricity) through a level converter: serial-over-TCP or a serial port.
// A tag is a record of a meter's answer: "5/0" (primary address 5, record
// 0) or "12345678/0" (by secondary address). Every scan the driver asks
// each meter with tags once (REQ_UD2, every telegram of its answer) and
// publishes the records; it also keeps the catalog (mbus_meters) current.
// Meters are read only: there is nothing to command.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/configwatch"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/mbus"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
	"github.com/ralph/industrial-edge-middleware/internal/settings"
	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

const logPrefix = "[DRIVER-MBUS]"

// Quality, as every driver publishes it: 0 good, 2 bad.
const (
	qualityGood = 0
	qualityBad  = 2
)

// minScan is the shortest scan: battery meters count their readouts, and a
// segment of fifty meters at 2400 baud takes tens of seconds to read.
const minScan = 10 * time.Second

// GatewayConfig is the gateway as loaded from the database.
type GatewayConfig struct {
	Gateway models.Gateway
	Tags    []models.Tag
	MBus    mbus.GatewayConfig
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
	ref mbus.PointRef
}

// Driver runs one M-Bus gateway.
type Driver struct {
	gatewayID int
	orgID     int
	database  *sql.DB
	mqtt      *mqtt.Client

	configMu sync.RWMutex
	config   *GatewayConfig
	byMeter  map[string][]point

	busMu     sync.Mutex // one conversation on the bus at a time
	client    *mbus.Client
	clientKey string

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
		ClientID:      fmt.Sprintf("driver-mbus-%d", gatewayID),
		Username:      getEnv("MQTT_USERNAME", ""),
		Password:      getEnv("MQTT_PASSWORD", ""),
		CleanSession:  true,
		AutoReconnect: true,
		KeepAlive:     30 * time.Second,
		LWTTopic:      topics.Health(orgID, gatewayID),
		LWTPayload:    "offline",
		LWTRetained:   true,
		SpoolPath:     fmt.Sprintf("%s/driver-mbus-%d.jsonl", getEnv("SPOOL_DIR", "/var/lib/openedge/spool"), gatewayID),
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
	d.busMu.Lock()
	if d.client != nil {
		d.client.Close()
	}
	d.busMu.Unlock()
	return nil
}

func discoverTopic(gatewayID int) string { return fmt.Sprintf("sys/mbus/discover/%d", gatewayID) }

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
	mc, err := mbus.ParseGatewayConfig(gw.ConnectionConfig)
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
	cfg := &GatewayConfig{Topics: unsTopics, Gateway: gw, Tags: tags, MBus: mc, OrgID: orgID,
		OrgName: naming.Slug(orgName), Site: naming.Slug(siteName), Area: naming.Slug(areaName)}
	byMeter := map[string][]point{}
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		ref, perr := mbus.ParsePointRef(t.Code)
		if perr != nil {
			log.Printf("%s tag %q: %v", logPrefix, t.Alias, perr)
			continue
		}
		byMeter[ref.Meter()] = append(byMeter[ref.Meter()], point{tag: t, ref: ref})
	}
	d.configMu.Lock()
	d.config, d.byMeter = cfg, byMeter
	d.configMu.Unlock()
	cc := mc.ClientConfig()
	key := fmt.Sprintf("%+v", cc)
	d.busMu.Lock()
	if key != d.clientKey {
		if d.client != nil {
			d.client.Close()
		}
		d.client, d.clientKey = mbus.NewClient(&cc), key
	}
	d.busMu.Unlock()
	log.Printf("%s gateway %q: %d tags on %d meters, %s %d baud", logPrefix, gw.Name, len(tags), len(byMeter), cc.Address, cc.Baud)
	return nil
}

func (d *Driver) cfg() *GatewayConfig {
	d.configMu.RLock()
	defer d.configMu.RUnlock()
	return d.config
}

func scanRate(ms int) time.Duration {
	r := time.Duration(ms) * time.Millisecond
	if r < minScan {
		return minScan
	}
	return r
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

func (d *Driver) handleReload(_ string, _ []byte) {
	if d.alarmManager != nil {
		d.alarmManager.LoadDefinitions()
	}
	select {
	case d.reloadChan <- struct{}{}:
	default:
	}
}

// poll reads every meter that has tags, once.
func (d *Driver) poll() {
	cfg := d.cfg()
	if cfg == nil || !cfg.Gateway.Enabled {
		return
	}
	d.configMu.RLock()
	meters := make([]string, 0, len(d.byMeter))
	for m := range d.byMeter {
		meters = append(meters, m)
	}
	d.configMu.RUnlock()
	sort.Strings(meters)
	if len(meters) == 0 {
		// Nothing to read yet (a gateway scanned, not imported): the bus is
		// not in error.
		d.setConnected(true)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	answered := 0
	for _, m := range meters {
		if d.readMeter(ctx, m) {
			answered++
		}
	}
	d.setConnected(answered > 0)
}

// readMeter reads one meter and reports its tags; it says whether the meter
// answered.
func (d *Driver) readMeter(ctx context.Context, meter string) bool {
	d.configMu.RLock()
	points := d.byMeter[meter]
	d.configMu.RUnlock()
	if len(points) == 0 {
		return false
	}
	t, err := d.read(ctx, points[0].ref)
	now := time.Now()
	if err != nil {
		log.Printf("%s meter %s: %v", logPrefix, meter, err)
		for _, p := range points {
			d.report(p.tag, nil, qualityBad, now)
		}
		d.saveMeter(ctx, meter, points[0].ref.Primary, nil, err)
		return false
	}
	for _, p := range points {
		if p.ref.Record >= len(t.Records) {
			log.Printf("%s %s: meter %s has %d records", logPrefix, p.tag.Alias, meter, len(t.Records))
			d.report(p.tag, nil, qualityBad, now)
			continue
		}
		d.report(p.tag, t.Records[p.ref.Record].Value, qualityGood, now)
	}
	d.saveMeter(ctx, meter, points[0].ref.Primary, t, nil)
	return true
}

func (d *Driver) read(ctx context.Context, ref mbus.PointRef) (*mbus.Telegram, error) {
	d.busMu.Lock()
	defer d.busMu.Unlock()
	if d.client == nil {
		return nil, fmt.Errorf("no bus")
	}
	if ref.Primary < 0 {
		return d.client.ReadSecondary(ctx, ref.Secondary)
	}
	return d.client.Read(ctx, byte(ref.Primary))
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
