// driver-iec104 is the controlling station of one IEC 60870-5-104
// controlled station (an RTU, a substation gateway): it keeps a started
// connection to one of the station's two addresses, interrogates it at
// connection and every gi_interval_s (counters every ci_interval_s), and
// publishes every object it sends — spontaneous events with their own
// CP56Time2a time, which the namespace, the history and the
// store-and-forward spool keep. Commands (C_SC, C_DC, C_SE) go through
// select-before-operate with activation confirmation and termination, only
// when the gateway allows writes. The points the station reports are kept
// for import.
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
	"github.com/ralph/industrial-edge-middleware/internal/iec104"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
	"github.com/ralph/industrial-edge-middleware/internal/settings"
	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
	"github.com/ralph/industrial-edge-middleware/internal/telecontrol"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

const logPrefix = "[DRIVER-IEC104]"

// maxSeen bounds the points remembered for discovery.
const maxSeen = 20000

// GatewayConfig is the gateway as loaded from the database.
type GatewayConfig struct {
	Gateway models.Gateway
	Tags    []models.Tag
	IEC     iec104.GatewayConfig
	Site    string
	Area    string
	OrgID   int
}

type point struct {
	tag *models.Tag
	ref iec104.PointRef
}

// Driver runs one IEC 104 gateway.
type Driver struct {
	gatewayID int
	orgID     int
	database  *sql.DB
	mqtt      *mqtt.Client

	configMu sync.RWMutex
	config   *GatewayConfig
	points   map[uint64][]point

	clientMu  sync.Mutex
	client    *iec104.Client
	clientKey string
	cancel    context.CancelFunc

	stopChan   chan struct{}
	reloadChan chan struct{}
	discoverCh chan struct{}

	prevMu   sync.Mutex
	previous map[int]sample

	linkMu sync.Mutex
	link   telecontrol.Link
	seen   map[string]telecontrol.Point

	pub             *sparkplug.Publisher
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
		ClientID:      fmt.Sprintf("driver-iec104-%d", gatewayID),
		Username:      getEnv("MQTT_USERNAME", ""),
		Password:      getEnv("MQTT_PASSWORD", ""),
		CleanSession:  true,
		AutoReconnect: true,
		KeepAlive:     30 * time.Second,
		LWTTopic:      topics.Health(orgID, gatewayID),
		LWTPayload:    "offline",
		LWTRetained:   true,
		SpoolPath:     fmt.Sprintf("%s/driver-iec104-%d.jsonl", getEnv("SPOOL_DIR", "/var/lib/openedge/spool"), gatewayID),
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
		discoverCh:      make(chan struct{}, 1),
		previous:        map[int]sample{},
		seen:            map[string]telecontrol.Point{},
		link:            telecontrol.Link{GatewayID: gatewayID, Protocol: "IEC_104"},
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
	for topic, h := range map[string]mqtt.MessageHandler{
		fmt.Sprintf("sys/command/reload/%d", gatewayID): watch.Start(d.handleReload, d.settingsManager.Load),
		fmt.Sprintf("sys/iec104/discover/%d", gatewayID): d.handleDiscover,
		fmt.Sprintf("cmd/write/%d", gatewayID):          d.handleWriteCommand,
	} {
		if err = mqttClient.Subscribe(topic, h); err != nil {
			return fmt.Errorf("subscribe %s: %w", topic, err)
		}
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
	d.clientMu.Lock()
	if d.cancel != nil {
		d.cancel()
	}
	d.clientMu.Unlock()
	return nil
}

func (d *Driver) loadConfig() error {
	var gw models.Gateway
	var raw []byte
	var orgID int
	var siteName, areaName string
	err := d.database.QueryRowContext(context.Background(), `
		SELECT g.id, g.area_id, g.name, g.driver_type, g.connection_config, g.scan_rate_ms, g.enabled,
		       o.id, s.name, a.name
		FROM gateways g
		JOIN areas a ON g.area_id = a.id
		JOIN sites s ON a.site_id = s.id
		JOIN organizations o ON s.org_id = o.id
		WHERE g.id = $1`, d.gatewayID).Scan(
		&gw.ID, &gw.AreaID, &gw.Name, &gw.DriverType, &raw, &gw.ScanRateMs, &gw.Enabled,
		&orgID, &siteName, &areaName)
	if err != nil {
		return fmt.Errorf("gateway %d: %w", d.gatewayID, err)
	}
	if err = json.Unmarshal(raw, &gw.ConnectionConfig); err != nil {
		return fmt.Errorf("connection_config: %w", err)
	}
	ic, err := iec104.ParseGatewayConfig(gw.ConnectionConfig)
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
	if _, err = d.pub.Load(context.Background(), d.database, d.gatewayID); err != nil {
		return fmt.Errorf("placing the tags in the namespace: %w", err)
	}
	cfg := &GatewayConfig{Gateway: gw, Tags: tags, IEC: ic, OrgID: orgID,
		Site: naming.Slug(siteName), Area: naming.Slug(areaName)}
	points := map[uint64][]point{}
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		ref, perr := iec104.ParsePointRef(t.Code)
		if perr != nil {
			log.Printf("%s tag %q: %v", logPrefix, t.Alias, perr)
			continue
		}
		if ref.IsCommand() {
			continue // a command-only point receives nothing
		}
		points[ref.Key()] = append(points[ref.Key()], point{tag: t, ref: ref})
	}
	d.configMu.Lock()
	d.config, d.points = cfg, points
	d.configMu.Unlock()

	key := fmt.Sprintf("%v|%+v", gw.Enabled, ic)
	d.clientMu.Lock()
	defer d.clientMu.Unlock()
	if key == d.clientKey {
		return nil
	}
	if d.cancel != nil {
		d.cancel()
		d.client, d.cancel = nil, nil
	}
	d.clientKey = key
	if !gw.Enabled {
		return nil
	}
	c := iec104.NewClient(&ic)
	c.OnUpdate = d.onUpdate
	c.OnState = d.onState
	c.Logf = func(f string, a ...interface{}) { log.Printf(logPrefix+" "+f, a...) }
	ctx, cancel := context.WithCancel(context.Background())
	d.client, d.cancel = c, cancel
	go c.Run(ctx)
	go d.interrogations(ctx, c, &ic)
	log.Printf("%s gateway %q: %d points, station %v, CA %d", logPrefix, gw.Name, len(tags), ic.Addresses(), ic.CommonAddress)
	return nil
}

func (d *Driver) cfg() *GatewayConfig {
	d.configMu.RLock()
	defer d.configMu.RUnlock()
	return d.config
}

func (d *Driver) currentClient() *iec104.Client {
	d.clientMu.Lock()
	defer d.clientMu.Unlock()
	return d.client
}

// interrogations runs the general interrogation at every (re)connection,
// when the station reinitializes and every gi_interval_s, and the counter
// interrogation every ci_interval_s.
func (d *Driver) interrogations(ctx context.Context, c *iec104.Client, ic *iec104.GatewayConfig) {
	var giTick, ciTick <-chan time.Time
	if ic.GIInterval > 0 {
		t := time.NewTicker(ic.GIInterval)
		defer t.Stop()
		giTick = t.C
	}
	if ic.CIInterval > 0 {
		t := time.NewTicker(ic.CIInterval)
		defer t.Stop()
		ciTick = t.C
	}
	gi := func(withCounters bool) {
		if ic.ClockSync {
			if err := c.ClockSync(ctx, time.Now()); err != nil {
				log.Printf("%s clock synchronization: %v", logPrefix, err)
			}
		}
		if err := c.Interrogate(ctx); err != nil {
			log.Printf("%s general interrogation: %v", logPrefix, err)
			return
		}
		if withCounters && ic.CIInterval > 0 {
			if err := c.CounterInterrogate(ctx); err != nil {
				log.Printf("%s counter interrogation: %v", logPrefix, err)
			}
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.GIRequested():
			gi(true)
		case <-giTick:
			gi(false)
		case <-ciTick:
			if err := c.CounterInterrogate(ctx); err != nil {
				log.Printf("%s counter interrogation: %v", logPrefix, err)
			}
		}
	}
}

func (d *Driver) loop() {
	status := time.NewTicker(10 * time.Second)
	defer status.Stop()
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
		case <-d.discoverCh:
			d.discover()
		case <-health.C:
			st := "online"
			if c := d.currentClient(); c == nil {
				st = "offline"
			} else if up, _ := c.Connected(); !up {
				st = "error"
			}
			_ = d.mqtt.PublishWithQoS(topics.Health(d.orgID, d.gatewayID), st, 1, true)
		case <-status.C:
			d.saveLink()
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

// onState follows the connection: the health topic, the edge node, and the
// tags turn bad while no connection is started (their last value kept).
func (d *Driver) onState(up bool, addr string, err error) {
	st := "online"
	if !up {
		st = "error"
	}
	_ = d.mqtt.PublishWithQoS(topics.Health(d.orgID, d.gatewayID), st, 1, true)
	d.pub.SetOnline(up)
	d.linkMu.Lock()
	d.link.Connected, d.link.Address = up, addr
	if err != nil {
		d.link.Info = err.Error()
	} else {
		d.link.Info = ""
	}
	d.linkMu.Unlock()
	if !up {
		log.Printf("%s connection to %s lost: %v", logPrefix, addr, err)
		cfg := d.cfg()
		now := time.Now()
		for i := range cfg.Tags {
			if ref, perr := iec104.ParsePointRef(cfg.Tags[i].Code); perr == nil && !ref.IsCommand() {
				d.report(&cfg.Tags[i], nil, iec104.QualityBad, now, false, false)
			}
		}
	}
	go d.saveLink()
}

// onUpdate takes one object: every tag at its address gets it, with the
// station's time when the type carries one.
func (d *Driver) onUpdate(u *iec104.Update) {
	ts := u.Received
	if u.Object.HasTime() {
		ts = u.Object.Time
	}
	event := u.COT == iec104.CotSpont || u.Object.HasTime()
	quality := iec104.QualityOf(u.Type, &u.Object)
	addr := fmt.Sprintf("%d/%d", u.CA, u.Object.IOA)
	d.linkMu.Lock()
	rx := u.Received
	d.link.LastRx = &rx
	if u.COT == iec104.CotSpont {
		d.link.Events++
		d.link.LastEvent = &rx
		if u.Object.HasTime() {
			src := u.Object.Time
			lag := rx.Sub(src).Milliseconds()
			d.link.LastSource, d.link.LagMs = &src, &lag
		}
	}
	key := addr + ":" + iec104.KindOf(u.Type)
	if _, ok := d.seen[key]; ok || len(d.seen) < maxSeen {
		p := telecontrol.Point{Address: addr, Kind: iec104.KindOf(u.Type), TypeName: u.Type.String(),
			DataType: iec104.DataTypeFor(u.Type), Value: u.Object.Value, Quality: quality,
			Flags: iec104.QualityFlags(u.Type, &u.Object), Cause: u.COT.String(), SeenAt: rx}
		if u.Object.HasTime() {
			src := u.Object.Time
			p.SourceTime = &src
		}
		d.seen[key] = p
	}
	d.linkMu.Unlock()

	d.configMu.RLock()
	pts := d.points[iec104.ObjectKey(u.CA, u.Object.IOA)]
	d.configMu.RUnlock()
	for _, p := range pts {
		if !p.ref.Accepts(u.Type) {
			continue
		}
		d.report(p.tag, iec104.TagValue(u.Type, &u.Object, p.tag.DataType), quality, ts, event, u.Object.HasTime())
	}
}

// report publishes a tag's value: an event always (it happened, at its
// time), a value read by interrogation when it changed (or its quality
// did). The tag's alarms run on it. sourced: ts is the station's own time
// stamp, which travels as the payload's sts (the sequence of events).
func (d *Driver) report(tag *models.Tag, value interface{}, quality int, ts time.Time, event, sourced bool) {
	d.prevMu.Lock()
	prev, seen := d.previous[tag.ID]
	if value == nil {
		value = prev.value
	}
	publish := event || !seen || prev.quality != quality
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
	if value == nil {
		return
	}
	if d.alarmManager != nil {
		opcQuality := 192
		switch quality {
		case iec104.QualityBad:
			opcQuality = 0
		case iec104.QualityUncertain:
			opcQuality = 64
		}
		d.alarmManager.EvaluateTag(tag.ID, tag.Alias, scaling.Apply(value, scaling.FromTag(tag)), opcQuality)
	}
	if publish {
		sc := scaling.FromTag(tag)
		var sourceUs int64
		if sourced {
			sourceUs = ts.UnixMicro()
		}
		if err := d.pub.PublishSource(tag.ID, scaling.Apply(value, sc), quality, ts.UnixMilli(), sc.Enabled, sourceUs); err != nil {
			log.Printf("%s publish %s: %v", logPrefix, tag.Alias, err)
		}
	}
}

// saveLink writes the link's state, with the spool's backlog.
func (d *Driver) saveLink() {
	d.linkMu.Lock()
	l := d.link
	d.linkMu.Unlock()
	// The values may travel on the Sparkplug edge node's own connection.
	l.SpoolBytes = d.mqtt.SpoolPending() + d.pub.SpoolPending()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := telecontrol.SaveLink(ctx, d.database, &l); err != nil {
		log.Printf("%s link status: %v", logPrefix, err)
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
