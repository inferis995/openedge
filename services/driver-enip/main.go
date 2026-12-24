// driver-enip reads a controller over EtherNet/IP (CIP): a Rockwell
// ControlLogix or CompactLogix by tag name ("Motor_Speed",
// "Program:Main.Recipe.Steps[3].Temperature", "Status.5"), any CIP device
// by attribute ("@1/1/7"). Every scan reads all tags in Multiple Service
// Packets on one connection (Forward Open, connected explicit messaging);
// writes (Write Tag, Read-Modify-Write for a bit, Set_Attribute_Single) are
// off unless the gateway allows them. The controller's tag list, with the
// members of its structures, is uploaded on request for import.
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
	"github.com/ralph/industrial-edge-middleware/internal/enip"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
	"github.com/ralph/industrial-edge-middleware/internal/settings"
	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

const logPrefix = "[DRIVER-ENIP]"

// Quality, as every driver publishes it: 0 good, 2 bad.
const (
	qualityGood = 0
	qualityBad  = 2
)

// minScan is the shortest scan: a controller answers a packet in a few
// milliseconds, the scan is the PLC's to share with its HMI.
const minScan = 100 * time.Millisecond

// GatewayConfig is the gateway as loaded from the database.
type GatewayConfig struct {
	Gateway models.Gateway
	Tags    []models.Tag
	ENIP    enip.GatewayConfig
	OrgName string
	Site    string
	Area    string
	OrgID   int
	// Topics is where each tag is published, by tag id: its place in the
	// Unified Namespace (internal/uns).
	Topics map[int]string
}

type point struct {
	tag *models.Tag
	ref enip.PointRef
}

// Driver runs one EtherNet/IP gateway.
type Driver struct {
	gatewayID int
	orgID     int
	database  *sql.DB
	mqtt      *mqtt.Client

	configMu sync.RWMutex
	config   *GatewayConfig
	points   []point

	plcMu     sync.Mutex // one conversation with the controller at a time
	client    *enip.Client
	clientKey string

	stopChan   chan struct{}
	reloadChan chan struct{}
	discoverCh chan discoverRequest

	prevMu   sync.Mutex
	previous map[int]sample

	connMu    sync.Mutex
	connected bool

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
		ClientID:      fmt.Sprintf("driver-enip-%d", gatewayID),
		Username:      getEnv("MQTT_USERNAME", ""),
		Password:      getEnv("MQTT_PASSWORD", ""),
		CleanSession:  true,
		AutoReconnect: true,
		KeepAlive:     30 * time.Second,
		LWTTopic:      topics.Health(orgID, gatewayID),
		LWTPayload:    "offline",
		LWTRetained:   true,
		SpoolPath:     fmt.Sprintf("%s/driver-enip-%d.jsonl", getEnv("SPOOL_DIR", "/var/lib/openedge/spool"), gatewayID),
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
	if err = mqttClient.Subscribe(fmt.Sprintf("cmd/write/%d", gatewayID), d.handleWriteCommand); err != nil {
		return fmt.Errorf("subscribe commands: %w", err)
	}
	// The identify step of the OT asset inventory (docs/modules/OT_ASSETS.md).
	ident := &otident.Handler{DB: database, GatewayID: gatewayID, Protocol: "enip", Read: d.identify, LogPrefix: logPrefix}
	if err = mqttClient.Subscribe(otident.Topic(gatewayID), ident.OnMessage); err != nil {
		return fmt.Errorf("subscribe identify: %w", err)
	}
	d.alarmManager = alarms.NewManager(database, mqttClient, gatewayID)
	d.alarmManager.OnAlarmEvent = d.publishAlarmEvent
	go d.alarmManager.StartTicker(context.Background())
	go d.loop()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Println(logPrefix, "shutting down")
	d.pub.Close()
	close(d.stopChan)
	d.plcMu.Lock()
	if d.client != nil {
		d.client.Close()
	}
	d.plcMu.Unlock()
	return nil
}

func discoverTopic(gatewayID int) string { return fmt.Sprintf("sys/enip/discover/%d", gatewayID) }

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
	ec, err := enip.ParseGatewayConfig(gw.ConnectionConfig)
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
		return fmt.Errorf("placing the tags in the namespace: %w", unsErr)
	}
	cfg := &GatewayConfig{Topics: unsTopics, Gateway: gw, Tags: tags, ENIP: ec, OrgID: orgID,
		OrgName: naming.Slug(orgName), Site: naming.Slug(siteName), Area: naming.Slug(areaName)}
	var points []point
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		ref, perr := enip.ParsePointRef(t.Code)
		if perr != nil {
			log.Printf("%s tag %q: %v", logPrefix, t.Alias, perr)
			continue
		}
		points = append(points, point{tag: t, ref: ref})
	}
	d.configMu.Lock()
	d.config, d.points = cfg, points
	d.configMu.Unlock()
	key := fmt.Sprintf("%v|%+v", gw.Enabled, ec)
	d.plcMu.Lock()
	if key != d.clientKey {
		if d.client != nil {
			d.client.Close()
		}
		d.client, d.clientKey = enip.NewClient(&ec), key
	}
	d.plcMu.Unlock()
	log.Printf("%s gateway %q: %d tags, %s path %q", logPrefix, gw.Name, len(points), ec.Address(), ec.Path)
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

// poll reads every tag, once.
func (d *Driver) poll() {
	cfg := d.cfg()
	if cfg == nil || !cfg.Gateway.Enabled {
		return
	}
	d.configMu.RLock()
	points := d.points
	d.configMu.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if len(points) == 0 {
		// Nothing to read: ask the device who it is, so the gateway's
		// state says whether it answers.
		d.plcMu.Lock()
		_, err := d.client.ReadIdentity(ctx)
		if err != nil {
			d.client.Close()
		}
		d.plcMu.Unlock()
		d.setConnected(err == nil)
		return
	}
	refs := make([]*enip.PointRef, len(points))
	dts := make([]string, len(points))
	for i := range points {
		refs[i], dts[i] = &points[i].ref, points[i].tag.DataType
	}
	d.plcMu.Lock()
	res, err := d.client.Read(ctx, refs, dts)
	if err != nil {
		d.client.Close()
	}
	d.plcMu.Unlock()
	now := time.Now()
	if err != nil {
		log.Printf("%s controller %s: %v", logPrefix, cfg.ENIP.Address(), err)
		for _, p := range points {
			d.report(p.tag, nil, qualityBad, now)
		}
		d.setConnected(false)
		return
	}
	for i, p := range points {
		r := res[i]
		if r.Err == nil {
			r.Value, r.Err = toTagType(r.Value, p.tag.DataType)
		}
		if r.Err != nil {
			if d.firstFailure(p.tag.ID) {
				log.Printf("%s %s (%s): %v", logPrefix, p.tag.Alias, p.tag.Code, r.Err)
			}
			d.report(p.tag, nil, qualityBad, now)
			continue
		}
		d.report(p.tag, r.Value, qualityGood, now)
	}
	d.setConnected(true)
}

// toTagType makes the value fit the tag: a number for BOOL tags reads as
// true when not 0, a BOOL for numeric tags as 1 or 0.
func toTagType(v interface{}, dataType string) (interface{}, error) {
	switch dataType {
	case "BOOL":
		switch x := v.(type) {
		case bool:
			return x, nil
		case float64:
			return x != 0, nil
		}
	case "STRING":
		if f, ok := v.(float64); ok {
			return strconv.FormatFloat(f, 'f', -1, 64), nil
		}
		return v, nil
	default:
		switch x := v.(type) {
		case float64:
			return x, nil
		case bool:
			if x {
				return float64(1), nil
			}
			return float64(0), nil
		}
	}
	return nil, fmt.Errorf("a %T is not a %s: change the tag's data type", v, dataType)
}

// firstFailure says whether a tag was good before (an error is logged
// once, not every scan).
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
