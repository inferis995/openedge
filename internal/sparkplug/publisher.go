package sparkplug

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"math"
	"os"
	"strings"
	"sync"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// Enabled says whether the drivers speak Sparkplug B: on unless
// SPARKPLUG_ENABLED says false (or 0, off, no). The platform's publish mode
// (System → MQTT) still decides, value by value, what goes out — see
// Publisher.
func Enabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SPARKPLUG_ENABLED"))) {
	case "false", "0", "off", "no":
		return false
	}
	return true
}

// Publisher is what every driver publishes its values with: the Unified
// Namespace topic of the tag (retained) and, when Sparkplug is on, the tag's
// metric on the gateway's edge node (by exception). One implementation for
// every protocol: a driver reads, this publishes.
type Publisher struct {
	mu     sync.RWMutex
	mqtt   uns.Publisher
	orgID  int
	topics map[int]string
	edge   *EdgeNode
	mode   func() models.PublishMode
	dial   Dialer
}

// Setup is what a driver gives its publisher.
type Setup struct {
	// MQTT is the driver's own connection config (its login, its client
	// id): the edge node opens a second connection with it.
	MQTT mqtt.Config
	// Mode is the platform's publish mode (dual if nil).
	Mode func() models.PublishMode
	// Dial replaces MQTTDialer(MQTT) (tests).
	Dial Dialer
}

// Gateway is the gateway a driver runs, as its edge node is named.
type Gateway struct {
	OrgID    int
	ID       int
	Name     string
	Protocol string
}

// NewPublisher builds a driver's publisher on its MQTT client. The edge node
// starts with the first Load.
func NewPublisher(client uns.Publisher, setup *Setup) *Publisher {
	p := &Publisher{mqtt: client, topics: map[int]string{}, mode: setup.Mode, dial: setup.Dial}
	if p.dial == nil {
		base := setup.MQTT
		p.dial = MQTTDialer(&base)
	}
	return p
}

// Load reads the gateway and its tags, placed, from the database: their
// topics, and what the births say about each. Call it at start and at every
// reload; it returns the topics by tag id.
func (p *Publisher) Load(ctx context.Context, db *sql.DB, gatewayID int) (map[int]string, error) {
	if p == nil {
		return uns.GatewayTopics(ctx, db, gatewayID)
	}
	gw := Gateway{ID: gatewayID}
	if err := db.QueryRowContext(ctx, `
		SELECT s.org_id, g.name, g.driver_type FROM gateways g
		JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE g.id = $1`,
		gatewayID).Scan(&gw.OrgID, &gw.Name, &gw.Protocol); err != nil {
		return nil, fmt.Errorf("sparkplug: gateway %d: %w", gatewayID, err)
	}
	tags, err := uns.GatewayTags(ctx, db, gatewayID)
	if err != nil {
		return nil, err
	}
	p.Define(gw, tags)
	return uns.Topics(tags), nil
}

// Define installs the gateway's tags (a driver that has them already, or a
// test). The first call starts the edge node, the next ones re-birth it if
// something changed; a renamed gateway is a new edge node (the old one dies).
func (p *Publisher) Define(gw Gateway, tags []uns.Tag) {
	p.mu.Lock()
	p.topics = uns.Topics(tags)
	p.orgID = gw.OrgID
	var old, start *EdgeNode
	switch {
	case !Enabled() || gw.OrgID <= 0 || gw.ID <= 0:
	case p.edge != nil && p.edge.ID() == EdgeNodeID(gw.Name, gw.ID):
	default:
		old = p.edge
		p.edge = NewEdgeNode(EdgeOptions{OrgID: gw.OrgID, GatewayID: gw.ID, GatewayName: gw.Name,
			Protocol: gw.Protocol, Dial: p.dial})
		start = p.edge
	}
	edge := p.edge
	p.mu.Unlock()
	if old != nil {
		old.Close()
	}
	switch {
	case start != nil:
		start.Start(tags)
	case edge != nil:
		edge.Reload(tags)
	}
}

// Edge is the gateway's edge node, nil when Sparkplug is off.
func (p *Publisher) Edge() *EdgeNode {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.edge
}

// SpoolPending is the edge node's store-and-forward backlog, 0 when
// Sparkplug is off. A driver adds it to its own connection's: with Sparkplug
// on, the values travel on the edge node's connection.
func (p *Publisher) SpoolPending() int64 {
	return p.Edge().SpoolPending()
}

// Topic is a tag's namespace topic, "" when the tag is not this gateway's.
func (p *Publisher) Topic(tagID int) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.topics[tagID]
}

// SetTopics replaces the topics (a box's pinned topics, a driver that
// computes them otherwise). The edge node keeps its definitions.
func (p *Publisher) SetTopics(t map[int]string) {
	p.mu.Lock()
	p.topics = t
	p.mu.Unlock()
}

// Publish publishes one value of one tag, as the publish mode says: on the
// namespace (always, unless the mode is sparkplug_only with Sparkplug on),
// and as Sparkplug (unless the mode is legacy_only). euScaled says the value
// is in engineering units already. A number that is not finite goes out as no
// value, of bad quality.
func (p *Publisher) Publish(tagID int, value interface{}, quality int, ts int64, euScaled bool) error {
	return p.PublishSource(tagID, value, quality, ts, euScaled, 0)
}

// PublishSource is Publish with the device's own time stamp of the value,
// in microseconds (0: the device gave none). It travels on the namespace as
// the payload's optional sts field (models.TagPayload.SourceUs).
func (p *Publisher) PublishSource(tagID int, value interface{}, quality int, ts int64, euScaled bool, sourceUs int64) error {
	if p == nil {
		return fmt.Errorf("no publisher")
	}
	if !finite(value) {
		value, quality = nil, legacyBad
	}
	mode := models.PublishModeDual
	if p.mode != nil {
		if m := p.mode(); m.IsValid() {
			mode = m
		}
	}
	p.mu.RLock()
	edge, topic, org := p.edge, p.topics[tagID], p.orgID
	p.mu.RUnlock()
	if edge != nil && mode != models.PublishModeLegacyOnly {
		edge.Publish(tagID, value, quality, ts)
	}
	if edge != nil && mode == models.PublishModeSparkplugOnly {
		return nil
	}
	if topic == "" {
		return fmt.Errorf("tag %d has no namespace topic yet", tagID)
	}
	return uns.PublishValue(p.mqtt, topic, models.TagPayload{
		TagID: tagID, OrgID: org, Value: value, Timestamp: ts, Quality: quality, EUScaled: euScaled, SourceUs: sourceUs,
	})
}

// legacyBad is a bad value in the payload's scale (0 good, 1 uncertain, 2 bad).
const legacyBad = 2

// finite says that a value is a reading: a float register of a transmitter in
// fault holds a NaN or an infinity, which JSON cannot write.
func finite(value interface{}) bool {
	f, ok := value.(float64)
	if f32, single := value.(float32); single {
		f, ok = float64(f32), true
	}
	return !ok || !math.IsNaN(f) && !math.IsInf(f, 0)
}

// SetOnline tells the edge node whether the gateway reaches its devices
// (DDEATH/DBIRTH). The edge node follows the driver's sys/health by itself;
// this is for a driver that knows sooner.
func (p *Publisher) SetOnline(online bool) {
	if e := p.Edge(); e != nil {
		e.SetOnline(online)
	}
}

// Close announces the edge node's death (NDEATH) and closes its connection.
func (p *Publisher) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	e := p.edge
	p.edge = nil
	p.mu.Unlock()
	if e != nil {
		e.Close()
		log.Printf("[SPARKPLUG] %s/%s: NDEATH published, stopped", e.Group(), e.ID())
	}
}
