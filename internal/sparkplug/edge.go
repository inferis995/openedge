package sparkplug

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/gatewayhealth"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// Conn is the MQTT connection an edge node publishes on (internal/mqtt's
// Client satisfies it).
type Conn interface {
	PublishWithQoS(topic string, payload interface{}, qos byte, retained bool) error
	SubscribeRetained(topic string, handler mqtt.RetainedHandler) error
	Disconnect(quiesceMs int)
}

// Will is the NDEATH a connection leaves behind if it drops.
type Will struct {
	Topic   string
	Payload []byte
}

// Dialer opens a connection carrying a will; lost is called if it drops.
type Dialer func(will Will, lost func(error)) (Conn, error)

// MQTTDialer opens the edge node's own connection with the driver's login.
//
// Its own, not the driver's: MQTT gives a connection one will, the driver's
// is its sys/health "offline" (what the platform's gateway state rests on),
// and the edge node's must be its NDEATH. And every connection of an edge
// node needs a new will (a new bdSeq), which paho cannot change on a client
// it reconnects by itself: the edge node reconnects with a new client.
func MQTTDialer(base *mqtt.Config) Dialer {
	return func(will Will, lost func(error)) (Conn, error) {
		cfg := *base
		cfg.ClientID = base.ClientID + "-spb"
		cfg.LWTTopic, cfg.LWTPayload, cfg.LWTQoS, cfg.LWTRetained = will.Topic, string(will.Payload), 1, false
		cfg.Manual, cfg.OnLost = true, lost
		cfg.CleanSession = true
		cfg.SpoolPath = ""
		c := mqtt.NewClient(cfg)
		if err := c.Connect(); err != nil {
			return nil, err
		}
		return c, nil
	}
}

// Info metrics: what a host shows about the node and its devices, beside the
// measures. Their aliases are above any tag id (tags are SERIAL, int32).
const (
	aliasBase    uint64 = 1 << 40
	aliasBdSeq          = aliasBase
	aliasRebirth        = aliasBase + 1
	aliasInfo           = aliasBase + 16 // and up

	// MetricRebirth is the node control a host writes true to get the
	// births again.
	MetricRebirth = "Node Control/Rebirth"
)

// EdgeOptions configure an edge node.
type EdgeOptions struct {
	OrgID       int
	GatewayID   int
	GatewayName string
	Protocol    string
	Dial        Dialer
	// Retry is the wait between connection attempts (5 s if zero).
	Retry time.Duration
}

// EdgeNode is one gateway's driver as a Sparkplug B edge node: its births
// (every measure with its alias, type and unit), its data by exception, its
// deaths, and the rebirth a host asks for. Every driver uses it through
// Publisher; the protocol logic lives only here.
//
// Writes (DCMD) are not carried out here: core-api takes them on the same
// path as the namespace's _set — the checks, the audit — and hands them to
// the driver as every other write.
type EdgeNode struct {
	opt         EdgeOptions
	group, node string

	mu      sync.Mutex
	conn    Conn
	born    bool   // the NBIRTH of the current connection is out
	bdSeq   uint64 // the current connection's (its will's, its NBIRTH's)
	nextBd  uint64
	seq     uint64
	online  bool // the gateway reaches its devices: DBIRTH'd, no DDEATH since
	devices []*device
	byTag   map[int]*point
	digest  string
	closed  bool

	wake chan struct{}
	// health holds the latest status the gateway's health said, not yet
	// applied: one slot, the newer replacing the older, applied in order by
	// followHealth.
	health chan bool
	done   chan struct{}
	wg     sync.WaitGroup
}

type device struct {
	def    DeviceDef
	points []*point
}

type point struct {
	def     MetricDef
	dev     *device
	value   interface{}
	quality int
	ts      int64
	have    bool
}

// NewEdgeNode builds a gateway's edge node; Start connects it.
func NewEdgeNode(opt EdgeOptions) *EdgeNode {
	if opt.Retry <= 0 {
		opt.Retry = 5 * time.Second
	}
	return &EdgeNode{
		opt:    opt,
		group:  GroupID(opt.OrgID),
		node:   EdgeNodeID(opt.GatewayName, opt.GatewayID),
		online: true,
		byTag:  map[int]*point{},
		wake:   make(chan struct{}, 1),
		health: make(chan bool, 1),
		done:   make(chan struct{}),
	}
}

// Group is the node's group id.
func (e *EdgeNode) Group() string { return e.group }

// ID is the node's edge node id.
func (e *EdgeNode) ID() string { return e.node }

// Start declares the gateway's measures and connects; the births go out as
// soon as the broker is reached, and again on every reconnection.
func (e *EdgeNode) Start(tags []uns.Tag) {
	e.mu.Lock()
	e.define(tags)
	e.mu.Unlock()
	e.wg.Add(2)
	go e.run()
	go e.followHealth()
}

// Reload declares the measures again after the gateway's configuration
// changed. When they changed, the node is born again (NBIRTH, then every
// device's DBIRTH): a host learns the new set, aliases and units.
func (e *EdgeNode) Reload(tags []uns.Tag) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.define(tags) || e.closed {
		return
	}
	if e.conn != nil {
		e.birthLocked()
	}
}

// define installs the measures; false when nothing changed. Last values are
// kept for the tags that stay.
func (e *EdgeNode) define(tags []uns.Tag) bool {
	defs := Devices(tags)
	h := sha256.New()
	for i := range defs {
		d := &defs[i]
		_, _ = fmt.Fprintf(h, "%s|%s|%s|%s|%s\n", d.ID, d.Node.String(), d.Name, d.Type, d.Description)
		for _, m := range d.Metrics {
			_, _ = fmt.Fprintf(h, " %d|%s|%d|%s|%s|%v|%v\n", m.TagID, m.Name, m.DataType, m.Unit, m.Label, fptr(m.EngLow), fptr(m.EngHigh))
		}
	}
	digest := hex.EncodeToString(h.Sum(nil))
	if digest == e.digest {
		return false
	}
	e.digest = digest
	old := e.byTag
	e.devices = make([]*device, 0, len(defs))
	e.byTag = make(map[int]*point, len(tags))
	for i := range defs {
		d := &device{def: defs[i]}
		for _, m := range defs[i].Metrics {
			p := &point{def: m, dev: d}
			if o, ok := old[m.TagID]; ok {
				p.value, p.quality, p.ts, p.have = o.value, o.quality, o.ts, o.have
			}
			d.points = append(d.points, p)
			e.byTag[m.TagID] = p
		}
		e.devices = append(e.devices, d)
	}
	return true
}

func fptr(f *float64) string {
	if f == nil {
		return "-"
	}
	return strconv.FormatFloat(*f, 'g', -1, 64)
}

// Publish reports a measure by exception: a DDATA when its value or quality
// changed since the last one sent, nothing otherwise.
func (e *EdgeNode) Publish(tagID int, value interface{}, quality int, ts int64) (sent bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p, ok := e.byTag[tagID]
	if !ok {
		return false
	}
	if p.have && p.quality == quality && reflect.DeepEqual(p.value, value) {
		return true
	}
	p.value, p.quality, p.ts, p.have = value, quality, ts, true
	if e.conn == nil || !e.born {
		return false // the next birth carries it, if it is still the last
	}
	if !e.online {
		return true
	}
	m := Metric{Alias: uint64(tagID), DataType: p.def.DataType, Timestamp: ts,
		Quality: ConvertLegacyQualityToSparkplug(quality), Value: value, IsNull: value == nil}
	return e.sendLocked(MessageTypeDDATA, p.dev.def.ID, []Metric{m})
}

// PublishPast sends a value the device recorded before the current one
// (is_historical): a host stores it and does not show it.
func (e *EdgeNode) PublishPast(tagID int, value interface{}, quality int, ts int64) (sent bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p, ok := e.byTag[tagID]
	if !ok || e.conn == nil || !e.born || !e.online {
		return false
	}
	return e.sendLocked(MessageTypeDDATA, p.dev.def.ID, []Metric{{Alias: uint64(tagID), DataType: p.def.DataType, Timestamp: ts,
		Quality: ConvertLegacyQualityToSparkplug(quality), Value: value, IsNull: value == nil, IsHistorical: true}})
}

// SetOnline says whether the gateway reaches its devices: going offline
// publishes every device's DDEATH, coming back their DBIRTH with the values
// they have.
func (e *EdgeNode) SetOnline(online bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.online == online {
		return
	}
	e.online = online
	if e.conn == nil || !e.born {
		return
	}
	for _, d := range e.devices {
		if online {
			e.deviceBirthLocked(d)
		} else {
			e.sendLocked(MessageTypeDDEATH, d.def.ID, nil)
		}
	}
}

// Rebirth publishes the births again (a host's "Node Control/Rebirth").
func (e *EdgeNode) Rebirth() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.conn != nil && !e.closed {
		e.birthLocked()
	}
}

// Close announces the node's death (NDEATH, the bdSeq of its session) and
// disconnects: a graceful stop says so at once, without waiting for the
// broker to notice and send the will.
func (e *EdgeNode) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	close(e.done)
	conn := e.conn
	e.conn = nil
	if conn != nil {
		if b, err := ndeath(e.bdSeq); err == nil {
			if err := conn.PublishWithQoS(Topic(e.group, MessageTypeNDEATH, e.node, ""), b, 1, false); err != nil {
				log.Printf("[SPARKPLUG] %s/%s: NDEATH: %v", e.group, e.node, err)
			}
		}
	}
	e.mu.Unlock()
	if conn != nil {
		conn.Disconnect(250)
	}
	e.wg.Wait()
}

// run keeps the node connected: dial with a will for a new bdSeq, subscribe
// to the node's commands and its gateway's health, be born. Again whenever
// the connection drops.
func (e *EdgeNode) run() {
	defer e.wg.Done()
	for {
		e.mu.Lock()
		need := e.conn == nil && !e.closed
		e.mu.Unlock()
		if need && !e.connect() {
			select {
			case <-e.done:
				return
			case <-time.After(e.opt.Retry):
			}
			continue
		}
		select {
		case <-e.done:
			return
		case <-e.wake:
		}
	}
}

func (e *EdgeNode) connect() bool {
	e.mu.Lock()
	bd := e.nextBd
	e.mu.Unlock()
	payload, err := ndeath(bd)
	if err != nil {
		return false
	}
	var self Conn // guarded by e.mu
	var dropped atomic.Bool
	lost := func(err error) {
		dropped.Store(true)
		e.mu.Lock()
		if e.conn != nil && e.conn == self {
			e.conn, e.born = nil, false
			log.Printf("[SPARKPLUG] %s/%s: connection lost (%v), reconnecting", e.group, e.node, err)
		}
		e.mu.Unlock()
		select {
		case e.wake <- struct{}{}:
		default:
		}
	}
	c, err := e.opt.Dial(Will{Topic: Topic(e.group, MessageTypeNDEATH, e.node, ""), Payload: payload}, lost)
	if err != nil {
		log.Printf("[SPARKPLUG] %s/%s: cannot connect: %v", e.group, e.node, err)
		return false
	}
	if err := c.SubscribeRetained(Topic(e.group, MessageTypeNCMD, e.node, ""), e.onCommand); err != nil {
		log.Printf("[SPARKPLUG] %s/%s: NCMD subscription: %v", e.group, e.node, err)
	}
	if e.opt.GatewayID > 0 {
		if err := c.SubscribeRetained(topics.Health(e.opt.OrgID, e.opt.GatewayID), e.onHealth); err != nil {
			log.Printf("[SPARKPLUG] %s/%s: health subscription: %v", e.group, e.node, err)
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		c.Disconnect(0)
		return true
	}
	// The bdSeq is spent whether or not this connection lasts: the broker
	// may already hold its will.
	e.nextBd = (bd + 1) % seqMax
	if dropped.Load() {
		return false // lost before it was installed: dial again
	}
	self = c
	e.conn, e.bdSeq = c, bd
	e.birthLocked()
	log.Printf("[SPARKPLUG] %s/%s: born (bdSeq %d, %d devices, %d metrics)", e.group, e.node, bd, len(e.devices), len(e.byTag))
	return true
}

var boolean, _ = models.ParseDataType("BOOL")

// onCommand handles an NCMD: "Node Control/Rebirth" = true asks for the
// births again. Off the MQTT client's goroutine: publishing from inside a
// callback can wait on the very goroutine that delivers.
func (e *EdgeNode) onCommand(_ string, payload []byte, retained bool) {
	if retained {
		return // a command is never replayed
	}
	p, err := DecodePayloadProtobuf(payload)
	if err != nil {
		return
	}
	for _, m := range p.Metrics {
		if on, _ := models.Coerce(m.Value, boolean); (m.Name == MetricRebirth || m.Alias == aliasRebirth) && on == true {
			go e.Rebirth()
			return
		}
	}
}

// onHealth follows the gateway's own health: the driver reaching its devices
// or not. A retained status is the previous run's and says nothing now.
func (e *EdgeNode) onHealth(_ string, payload []byte, retained bool) {
	if retained {
		return
	}
	status, ok := gatewayhealth.ParsePayload(payload)
	if !ok {
		return
	}
	// Not on the MQTT client's goroutine (SetOnline publishes), but not one
	// goroutine per message either: those run in any order, and an
	// "offline" applied after the "online" that followed it left the devices
	// dead while the gateway reached them. The latest status wins.
	online := status == gatewayhealth.StatusOnline
	for {
		select {
		case e.health <- online:
			return
		default:
		}
		select {
		case <-e.health: // an older status nobody applied yet
		default:
		}
	}
}

// followHealth applies the gateway's health, in the order it came.
func (e *EdgeNode) followHealth() {
	defer e.wg.Done()
	for {
		select {
		case <-e.done:
			return
		case online := <-e.health:
			e.SetOnline(online)
		}
	}
}

// birthLocked publishes NBIRTH (the sequence restarts at 0) and every live
// device's DBIRTH.
func (e *EdgeNode) birthLocked() {
	now := time.Now().UnixMilli()
	e.seq = 0
	metrics := []Metric{
		{Name: "bdSeq", Alias: aliasBdSeq, DataType: DataTypeUInt64, Timestamp: now, Quality: QualityGood, Value: e.bdSeq},
		{Name: MetricRebirth, Alias: aliasRebirth, DataType: DataTypeBoolean, Timestamp: now, Quality: QualityGood, Value: false},
		info(aliasInfo, "Node Info/Gateway", now, e.opt.GatewayName),
		info(aliasInfo+1, "Node Info/Gateway Id", now, strconv.Itoa(e.opt.GatewayID)),
		info(aliasInfo+2, "Node Info/Protocol", now, e.opt.Protocol),
		info(aliasInfo+3, "Node Info/Namespace", now, topics.OrgPrefix(e.opt.OrgID)),
	}
	if !e.sendLocked(MessageTypeNBIRTH, "", metrics) {
		e.born = false
		return
	}
	e.born = true
	if !e.online {
		return
	}
	for _, d := range e.devices {
		e.deviceBirthLocked(d)
	}
}

// deviceBirthLocked publishes one device's DBIRTH: every measure with its
// name, alias (the tag id), type, unit and range, and its current value.
func (e *EdgeNode) deviceBirthLocked(d *device) {
	now := time.Now().UnixMilli()
	metrics := []Metric{
		info(aliasInfo+4, "Device Info/Name", now, d.def.Name),
		info(aliasInfo+5, "Device Info/Type", now, d.def.Type),
		info(aliasInfo+6, "Device Info/Description", now, d.def.Description),
		info(aliasInfo+7, "Device Info/Namespace", now, d.def.Node.String()),
	}
	for _, p := range d.points {
		m := Metric{Name: p.def.Name, Alias: uint64(p.def.TagID), DataType: p.def.DataType,
			Timestamp: now, Quality: QualityGood, IsNull: true, Properties: properties(&p.def)}
		if p.have {
			m.Timestamp, m.Quality, m.Value, m.IsNull = p.ts, ConvertLegacyQualityToSparkplug(p.quality), p.value, p.value == nil
		}
		metrics = append(metrics, m)
	}
	e.sendLocked(MessageTypeDBIRTH, d.def.ID, metrics)
}

func info(alias uint64, name string, ts int64, v string) Metric {
	return Metric{Name: name, Alias: alias, DataType: DataTypeString, Timestamp: ts, Quality: QualityGood, Value: v}
}

// properties are what a measure's _meta says, in Sparkplug's conventional
// keys: engUnit, engLow, engHigh; plus the tag's own name and its topic in
// the namespace.
func properties(m *MetricDef) []Property {
	var out []Property
	if m.Unit != "" {
		out = append(out, Property{Key: "engUnit", Type: DataTypeString, Value: m.Unit})
	}
	if m.EngLow != nil && m.EngHigh != nil {
		out = append(out, Property{Key: "engLow", Type: DataTypeDouble, Value: *m.EngLow},
			Property{Key: "engHigh", Type: DataTypeDouble, Value: *m.EngHigh})
	}
	out = append(out, Property{Key: "tagId", Type: DataTypeInt64, Value: int64(m.TagID)},
		Property{Key: "description", Type: DataTypeString, Value: m.Label},
		Property{Key: "unsTopic", Type: DataTypeString, Value: m.Topic})
	return out
}

// sendLocked publishes one message of the node's sequence (NBIRTH is 0, the
// next ones count up, mod 256). Births are not retained (Sparkplug 3.0).
func (e *EdgeNode) sendLocked(messageType, deviceID string, metrics []Metric) bool {
	if e.conn == nil {
		return false
	}
	seq := e.seq
	e.seq = (e.seq + 1) % seqMax
	b, err := EncodePayload(&Payload{Timestamp: time.Now().UnixMilli(), Seq: seq, Metrics: metrics})
	if err != nil {
		log.Printf("[SPARKPLUG] %s/%s: encoding %s: %v", e.group, e.node, messageType, err)
		return false
	}
	if err := e.conn.PublishWithQoS(Topic(e.group, messageType, e.node, deviceID), b, 0, false); err != nil {
		log.Printf("[SPARKPLUG] %s/%s: %s %s: %v", e.group, e.node, messageType, deviceID, err)
		return false
	}
	return true
}

// seqMax is where the sequence and bdSeq roll over: one byte, 0..255.
const seqMax uint64 = 256

// ndeath is the NDEATH payload of a session: its bdSeq, no sequence number.
func ndeath(bdSeq uint64) ([]byte, error) {
	now := time.Now().UnixMilli()
	return EncodePayload(&Payload{Timestamp: now, NoSeq: true, Metrics: []Metric{
		{Name: "bdSeq", DataType: DataTypeUInt64, Timestamp: now, Quality: QualityGood, Value: bdSeq},
	}})
}
