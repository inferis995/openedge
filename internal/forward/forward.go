// Package forward sends an organization's tag values to brokers that are
// not ours: a MES, an energy platform, a customer's own system. Each forward
// belongs to one organization and carries only its values (optionally only
// some sites, areas or gateways), in plain JSON on topics of plain names:
// the receiver learns nothing of the field protocols behind them. Nothing is
// read from those brokers.
//
// engine-historian runs the Manager; core-api's handlers keep the forwards
// in org_mqtt_forwards and tell it to reload.
package forward

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
)

// ReloadTopic is where core-api says the forwards changed.
const ReloadTopic = "sys/forward/reload"

// NormalizePrefix checks a topic prefix ("aeroporto/bms") and ends it with a
// slash; "" stays "".
func NormalizePrefix(p string) (string, error) {
	p = strings.Trim(strings.TrimSpace(p), "/")
	if p == "" {
		return "", nil
	}
	if len(p) > 200 || strings.ContainsAny(p, "+#\x00") || strings.HasPrefix(p, "$") {
		return "", fmt.Errorf("topic_prefix: up to 200 characters, no + # or leading $")
	}
	return p + "/", nil
}

// AllowedIP refuses the addresses a forward must never reach: this server
// (loopback), link-local (cloud metadata services), unspecified and
// multicast; private networks too when blockPrivate (a shared server, where
// the LAN behind it is not the organization's).
func AllowedIP(ip net.IP, blockPrivate bool) error {
	switch {
	case ip.IsLoopback():
		return errors.New("a loopback address is not allowed")
	case ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(), ip.IsInterfaceLocalMulticast():
		return errors.New("a link-local address is not allowed")
	case ip.IsUnspecified(), ip.IsMulticast():
		return errors.New("not a host address")
	case blockPrivate && ip.IsPrivate():
		return errors.New("private addresses are not allowed on this server")
	}
	return nil
}

// Target is where a forward connects.
type Target struct {
	Host     string
	Port     int
	TLS      bool
	Username string
	Password string
	ClientID string
}

func (t *Target) options(clientID string) *paho.ClientOptions {
	scheme := "tcp"
	if t.TLS {
		scheme = "ssl"
	}
	o := paho.NewClientOptions().AddBroker(fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(t.Host, strconv.Itoa(t.Port)))).
		SetClientID(clientID).SetUsername(t.Username).SetPassword(t.Password).
		SetCleanSession(true).SetConnectTimeout(10 * time.Second).SetKeepAlive(30 * time.Second)
	if t.TLS {
		o.SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12, ServerName: t.Host})
	}
	return o
}

// TestConnect connects once and disconnects.
func TestConnect(t *Target, timeout time.Duration) error {
	id := t.ClientID
	if id == "" {
		id = fmt.Sprintf("openedge-test-%d", time.Now().UnixNano()%1e9)
	}
	c := paho.NewClient(t.options(id).SetConnectTimeout(timeout))
	tok := c.Connect()
	if !tok.WaitTimeout(timeout) {
		return errors.New("the broker did not answer in time")
	}
	if err := tok.Error(); err != nil {
		return err
	}
	c.Disconnect(100)
	return nil
}

// Value is one tag value, with what a forward needs to decide and to name it.
type Value struct {
	OrgID, SiteID, AreaID, GatewayID, TagID int
	// Path is the value's place in the Unified Namespace below its
	// organization — site/area/line/machine/measure (topics.Relative) — and
	// the topic under the prefix: a forward carries the namespace tree.
	Path  string
	Alias string
	Unit  string
	V     interface{}
	Ts    int64
	Q     int
}

// payload is what the receiver gets.
type payload struct {
	Tag   string      `json:"tag"`
	TagID int         `json:"tag_id"`
	V     interface{} `json:"v"`
	Ts    int64       `json:"ts"`
	Q     int         `json:"q"`
	Unit  string      `json:"unit,omitempty"`
}

type def struct {
	id, org   int
	name      string
	target    Target
	prefix    string
	qos       byte
	sites     map[int]bool
	areas     map[int]bool
	gateways  map[int]bool
	updatedAt time.Time
}

type link struct {
	def    def
	client paho.Client

	sent     atomic.Int64
	reported int64        // of sent, already added to the table
	lastSent atomic.Int64 // unix ms
	errMu    sync.Mutex
	lastErr  string

	dedupMu sync.Mutex
	last    map[int]string // tag -> ts|value last sent: the second copy of a dual-published value stays home
}

func (l *link) setErr(s string) {
	l.errMu.Lock()
	l.lastErr = s
	l.errMu.Unlock()
}

func (l *link) matches(v *Value) bool {
	d := &l.def
	return (len(d.sites) == 0 || d.sites[v.SiteID]) && (len(d.areas) == 0 || d.areas[v.AreaID]) &&
		(len(d.gateways) == 0 || d.gateways[v.GatewayID])
}

func (l *link) fresh(v *Value) bool {
	key := strconv.FormatInt(v.Ts, 10) + "|" + fmt.Sprint(v.V) + "|" + strconv.Itoa(v.Q)
	l.dedupMu.Lock()
	defer l.dedupMu.Unlock()
	if l.last[v.TagID] == key {
		return false
	}
	l.last[v.TagID] = key
	return true
}

// Manager keeps one connection per enabled forward and sends each value to
// its organization's forwards.
type Manager struct {
	db    *sql.DB
	mu    sync.RWMutex
	byOrg map[int][]*link
	links map[int]*link
}

// NewManager builds a manager; Run starts it.
func NewManager(db *sql.DB) *Manager {
	return &Manager{db: db, byOrg: map[int][]*link{}, links: map[int]*link{}}
}

// Send hands a value to the forwards of its organization that take it.
// It does not wait for the brokers.
func (m *Manager) Send(v *Value) {
	m.mu.RLock()
	links := m.byOrg[v.OrgID]
	m.mu.RUnlock()
	for _, l := range links {
		if !l.matches(v) || !l.client.IsConnectionOpen() || !l.fresh(v) {
			continue
		}
		b, _ := json.Marshal(payload{Tag: v.Alias, TagID: v.TagID, V: v.V, Ts: v.Ts, Q: v.Q, Unit: v.Unit})
		l.client.Publish(l.def.prefix+v.Path, l.def.qos, false, b)
		l.sent.Add(1)
		l.lastSent.Store(time.Now().UnixMilli())
	}
}

// Run loads the forwards, reloads them every 30 seconds (and on Reload),
// writes their status every 10, until ctx ends.
func (m *Manager) Run(ctx context.Context, reload <-chan struct{}) {
	m.load(ctx)
	loadT := time.NewTicker(30 * time.Second)
	statusT := time.NewTicker(10 * time.Second)
	defer loadT.Stop()
	defer statusT.Stop()
	for {
		select {
		case <-ctx.Done():
			m.closeAll()
			return
		case <-reload:
			m.load(ctx)
			m.writeStatus(ctx)
		case <-loadT.C:
			m.load(ctx)
		case <-statusT.C:
			m.writeStatus(ctx)
		}
	}
}

func toSet(a pq.Int64Array) map[int]bool {
	s := map[int]bool{}
	for _, v := range a {
		s[int(v)] = true
	}
	return s
}

// load reads the enabled forwards and connects the new or changed ones.
func (m *Manager) load(ctx context.Context) {
	rows, err := m.db.QueryContext(ctx, `
		SELECT id, org_id, name, host, port, tls, username, password_enc, client_id, topic_prefix, qos,
		       site_ids, area_ids, gateway_ids, updated_at
		FROM org_mqtt_forwards WHERE enabled`)
	if err != nil {
		log.Printf("[FORWARD] reading the forwards: %v", err)
		return
	}
	defs := map[int]def{}
	for rows.Next() {
		var d def
		var enc string
		var qos int
		var sites, areas, gws pq.Int64Array
		if err := rows.Scan(&d.id, &d.org, &d.name, &d.target.Host, &d.target.Port, &d.target.TLS, &d.target.Username, &enc,
			&d.target.ClientID, &d.prefix, &qos, &sites, &areas, &gws, &d.updatedAt); err != nil {
			continue
		}
		d.target.Password, _ = crypto.Decrypt(enc)
		d.qos = byte(qos)
		d.sites, d.areas, d.gateways = toSet(sites), toSet(areas), toSet(gws)
		defs[d.id] = d
	}
	if err := rows.Err(); err != nil {
		log.Printf("[FORWARD] reading the forwards: %v", err)
		_ = rows.Close()
		return
	}
	_ = rows.Close()
	var blockPrivate string
	_ = m.db.QueryRowContext(ctx, `SELECT value FROM global_settings WHERE key = 'mqtt_forward_block_private'`).Scan(&blockPrivate)

	m.mu.Lock()
	defer m.mu.Unlock()
	for id, l := range m.links {
		if d, ok := defs[id]; !ok || !d.updatedAt.Equal(l.def.updatedAt) {
			l.client.Disconnect(250)
			delete(m.links, id)
		}
	}
	for id := range defs {
		if _, ok := m.links[id]; ok {
			continue
		}
		d := defs[id]
		l := &link{def: d, last: map[int]string{}}
		if err := checkResolved(ctx, d.target.Host, blockPrivate == "true"); err != nil {
			l.setErr(err.Error())
			l.client = paho.NewClient(paho.NewClientOptions()) // never connected: Send skips it
			m.links[id] = l
			continue
		}
		clientID := d.target.ClientID
		if clientID == "" {
			clientID = fmt.Sprintf("openedge-org%d-fwd%d", d.org, d.id)
		}
		opts := d.target.options(clientID).SetAutoReconnect(true).SetConnectRetry(true).
			SetConnectRetryInterval(10 * time.Second).SetMaxReconnectInterval(30 * time.Second).
			SetOnConnectHandler(func(paho.Client) { l.setErr("") }).
			SetConnectionLostHandler(func(_ paho.Client, err error) { l.setErr(err.Error()) })
		l.client = paho.NewClient(opts)
		go func() {
			tok := l.client.Connect()
			if tok.WaitTimeout(15*time.Second) && tok.Error() != nil {
				l.setErr(tok.Error().Error())
			}
		}()
		m.links[id] = l
		log.Printf("[FORWARD] organization %d: forwarding to %s:%d (%s)", d.org, d.target.Host, d.target.Port, d.name)
	}
	byOrg := map[int][]*link{}
	for _, l := range m.links {
		byOrg[l.def.org] = append(byOrg[l.def.org], l)
	}
	m.byOrg = byOrg
}

func checkResolved(ctx context.Context, host string, blockPrivate bool) error {
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(rctx, host)
	if err != nil {
		return fmt.Errorf("%s does not resolve: %v", host, err)
	}
	for _, ip := range ips {
		if err := AllowedIP(ip.IP, blockPrivate); err != nil {
			return fmt.Errorf("%s: %v", host, err)
		}
	}
	return nil
}

func (m *Manager) writeStatus(ctx context.Context) {
	m.mu.RLock()
	links := make([]*link, 0, len(m.links))
	for _, l := range m.links {
		links = append(links, l)
	}
	m.mu.RUnlock()
	for _, l := range links {
		l.errMu.Lock()
		errText := l.lastErr
		l.errMu.Unlock()
		var lastSent interface{}
		if ms := l.lastSent.Load(); ms > 0 {
			lastSent = time.UnixMilli(ms)
		}
		sent := l.sent.Load()
		if _, err := m.db.ExecContext(ctx, `
			UPDATE org_mqtt_forwards SET connected = $2, last_error = NULLIF($3, ''), sent = sent + $4,
				last_sent_at = COALESCE($5, last_sent_at), status_at = now()
			WHERE id = $1`, l.def.id, l.client.IsConnectionOpen(), errText, sent-l.reported, lastSent); err != nil {
			log.Printf("[FORWARD] status: %v", err)
			return
		}
		l.reported = sent
	}
}

func (m *Manager) closeAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, l := range m.links {
		l.client.Disconnect(250)
		delete(m.links, id)
	}
	m.byOrg = map[int][]*link{}
}
