package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/livevalue"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/opcua"
	"github.com/ralph/industrial-edge-middleware/internal/opcuaserver"
	"github.com/ralph/industrial-edge-middleware/internal/protocolserver"
	"github.com/ralph/industrial-edge-middleware/internal/version"
)

const (
	reloadEvery = 15 * time.Second
	pollEvery   = time.Second
	statusEvery = 5 * time.Second
)

// orgServers are one organization's servers and the values they serve.
type orgServers struct {
	orgID    int
	settings protocolserver.Settings
	points   []protocolserver.Point
	hash     string
	writes   *writeClient

	mu       sync.RWMutex
	values   map[int]models.TagPayload
	polled   time.Time // when the values were last read
	byObject map[bacnet.ObjectID]*protocolserver.Point

	bacnet     *bacnet.Server
	bacnetErr  string
	opcua      *opcuaserver.Server
	opcuaErr   string
	thumbprint string
}

type manager struct {
	db       *sql.DB
	rdb      *goredis.Client
	node     *cluster.Node
	writes   *writeClient
	bindHost string
	hostname string

	mu   sync.Mutex
	orgs map[int]*orgServers
	role string
}

func newManager(database *sql.DB, rdb *goredis.Client, node *cluster.Node, w *writeClient) *manager {
	return &manager{db: database, rdb: rdb, node: node, writes: w, orgs: map[int]*orgServers{}}
}

func (m *manager) run(ctx context.Context) {
	m.reload(ctx)
	reload := time.NewTicker(reloadEvery)
	poll := time.NewTicker(pollEvery)
	status := time.NewTicker(statusEvery)
	defer reload.Stop()
	defer poll.Stop()
	defer status.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-reload.C:
			m.reload(ctx)
		case <-poll.C:
			m.poll(ctx)
		case <-status.C:
			m.publishStatus(ctx)
		}
	}
}

// reload reads the configuration and (re)starts the servers whose
// configuration changed; on a standby it stops them all.
func (m *manager) reload(ctx context.Context) {
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	role, err := m.node.Observe(rctx)
	if err != nil {
		log.Printf("[PROTOCOL-SERVER] cluster role: %v", err)
	}
	m.mu.Lock()
	m.role = role
	m.mu.Unlock()
	if role == cluster.Standby {
		m.stopAll()
		return
	}
	enabled, err := protocolserver.EnabledSettings(rctx, m.db)
	if err != nil {
		log.Printf("[PROTOCOL-SERVER] reading the settings: %v", err)
		return
	}
	want := map[int]bool{}
	for i := range enabled {
		s := enabled[i]
		want[s.OrgID] = true
		points, perr := protocolserver.LoadPoints(rctx, m.db, s.OrgID)
		if perr != nil {
			log.Printf("[PROTOCOL-SERVER] org %d: reading the points: %v", s.OrgID, perr)
			continue
		}
		h := configHash(&s, points)
		m.mu.Lock()
		cur := m.orgs[s.OrgID]
		m.mu.Unlock()
		if cur != nil && cur.hash == h {
			// A server that failed to start (a port in use) is tried again.
			if (s.BACnetEnabled && cur.bacnet == nil) || (s.OPCUAEnabled && cur.opcua == nil) {
				m.start(ctx, cur)
			}
			continue
		}
		if cur != nil {
			cur.stop()
		}
		o := &orgServers{orgID: s.OrgID, settings: s, points: points, hash: h, writes: m.writes, values: map[int]models.TagPayload{}, polled: time.Now()}
		if cur != nil {
			cur.mu.RLock()
			o.polled = cur.polled
			for k, v := range cur.values {
				o.values[k] = v
			}
			cur.mu.RUnlock()
		}
		m.mu.Lock()
		m.orgs[s.OrgID] = o
		m.mu.Unlock()
		m.start(ctx, o)
	}
	m.mu.Lock()
	for id, o := range m.orgs {
		if !want[id] {
			o.stop()
			delete(m.orgs, id)
			_ = m.rdb.Del(ctx, protocolserver.StatusKey(id)).Err()
		}
	}
	m.mu.Unlock()
}

func configHash(s *protocolserver.Settings, points []protocolserver.Point) string {
	c := *s
	c.UpdatedAt, c.UpdatedBy = time.Time{}, ""
	b, _ := json.Marshal(struct {
		S protocolserver.Settings
		P []protocolserver.Point
	}{c, points})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (m *manager) stopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, o := range m.orgs {
		o.stop()
		delete(m.orgs, id)
	}
}

func (o *orgServers) stop() {
	if o.bacnet != nil {
		_ = o.bacnet.Close()
		o.bacnet = nil
	}
	if o.opcua != nil {
		_ = o.opcua.Close()
		o.opcua = nil
	}
}

func (m *manager) start(ctx context.Context, o *orgServers) {
	m.poll(ctx) // values before the first client asks
	if o.settings.BACnetEnabled && o.bacnet == nil {
		m.startBACnet(o)
	}
	if o.settings.OPCUAEnabled && o.opcua == nil {
		m.startOPCUA(ctx, o)
	}
}

func (m *manager) startBACnet(o *orgServers) {
	s := &o.settings
	objs := make([]bacnet.ServerObject, 0, len(o.points))
	byObj := map[bacnet.ObjectID]*protocolserver.Point{}
	for i := range o.points {
		p := &o.points[i]
		t, ok := protocolserver.ObjectType(p.BACnetType)
		if !p.BACnetEnabled || !ok {
			continue
		}
		id := bacnet.ObjectID{Type: t, Instance: uint32(p.BACnetInstance)}
		objs = append(objs, bacnet.ServerObject{ID: id, Name: p.BACnetName, Description: p.Description,
			Units: bacnet.UnitFromSymbol(p.Units), Writable: p.Writable, COVIncrement: float32(p.COVIncrement), States: p.States()})
		byObj[id] = p
	}
	o.mu.Lock()
	o.byObject = byObj
	o.mu.Unlock()
	srv, err := bacnet.NewServer(&bacnet.ServerConfig{
		LocalAddr:      net.JoinHostPort(m.bindHost, strconv.Itoa(s.BACnetPort)),
		DeviceInstance: uint32(s.BACnetDeviceInstance),
		DeviceName:     s.BACnetDeviceName,
		Location:       s.BACnetLocation,
		Description:    fmt.Sprintf("OpenEdge, organization %d", o.orgID),
		Firmware:       version.Version,
		Objects:        objs,
		Backend:        &bacnetBackend{o: o},
		AllowWrites:    s.BACnetWrites,
	})
	if err != nil {
		o.bacnetErr = err.Error()
		log.Printf("[PROTOCOL-SERVER] org %d: BACnet device: %v", o.orgID, err)
		return
	}
	o.bacnet, o.bacnetErr = srv, ""
	log.Printf("[PROTOCOL-SERVER] org %d: BACnet device %d on %s, %d objects, writes %v",
		o.orgID, s.BACnetDeviceInstance, srv.LocalAddr(), len(objs), s.BACnetWrites)
}

func (m *manager) hostnames(s *protocolserver.Settings) []string {
	if len(s.OPCUAHostnames) > 0 {
		return s.OPCUAHostnames
	}
	hosts := []string{}
	if m.hostname != "" {
		hosts = append(hosts, m.hostname)
	}
	return append(hosts, "localhost")
}

func (m *manager) startOPCUA(ctx context.Context, o *orgServers) {
	s := &o.settings
	hosts := m.hostnames(s)
	ictx, cancel := context.WithTimeout(ctx, 15*time.Second)
	id, err := opcua.LoadOrCreateServerIdentity(ictx, m.db, o.orgID, hosts)
	cancel()
	if err != nil {
		o.opcuaErr = "server certificate: " + err.Error()
		log.Printf("[PROTOCOL-SERVER] org %d: %s", o.orgID, o.opcuaErr)
		return
	}
	var pts []opcuaserver.Point
	for i := range o.points {
		p := &o.points[i]
		if !p.OPCUAEnabled {
			continue
		}
		pts = append(pts, opcuaserver.Point{Key: p.TagID, Path: strings.Split(p.OPCUAPath, "/"), Description: p.Description,
			DataType: p.DataType, Unit: p.Units, Writable: p.Writable})
	}
	org := o.orgID
	srv, err := opcuaserver.Start(ctx, &opcuaserver.Config{
		Name: fmt.Sprintf("org-%d", org), ListenHost: m.bindHost, Port: s.OPCUAPort, Hostnames: hosts,
		NamespaceURI: fmt.Sprintf("urn:openedge:org-%d", org), ApplicationURI: opcua.ServerApplicationURI(org),
		Identity: id, AllowNone: s.OPCUAAllowNone, AllowAnonymous: s.OPCUAAllowAnonymous, AllowWrites: s.OPCUAWrites,
		Points: pts, Backend: &opcuaBackend{o: o},
		Auth: authFunc(func(c context.Context, user, pw string) (bool, error) {
			return protocolserver.CheckUser(c, m.db, org, user, pw)
		}),
		Trust: trustFunc(func(der []byte) error { return m.checkClient(org, der) }),
	})
	if err != nil {
		o.opcuaErr = err.Error()
		log.Printf("[PROTOCOL-SERVER] org %d: OPC UA endpoint: %v", org, err)
		return
	}
	o.opcua, o.opcuaErr, o.thumbprint = srv, "", id.Thumbprint()
	log.Printf("[PROTOCOL-SERVER] org %d: OPC UA on port %d (%s), %d variables, writes %v, None %v",
		org, s.OPCUAPort, strings.Join(srv.Endpoints(), " "), len(pts), s.OPCUAWrites, s.OPCUAAllowNone)
}

func (m *manager) checkClient(org int, der []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return opcua.CheckClientCertificate(ctx, m.db, org, der)
}

type authFunc func(ctx context.Context, user, password string) (bool, error)

func (f authFunc) Authenticate(ctx context.Context, user, password string) (bool, error) {
	return f(ctx, user, password)
}

type trustFunc func(der []byte) error

func (f trustFunc) CheckClient(der []byte) error { return f(der) }

// poll reads the live values of every exposed tag and tells the OPC UA
// subscribers what changed (the BACnet device compares on its own).
func (m *manager) poll(ctx context.Context) {
	m.mu.Lock()
	orgs := make([]*orgServers, 0, len(m.orgs))
	for _, o := range m.orgs {
		orgs = append(orgs, o)
	}
	m.mu.Unlock()
	for _, o := range orgs {
		if err := m.pollOrg(ctx, o); err != nil {
			log.Printf("[PROTOCOL-SERVER] org %d: reading values: %v", o.orgID, err)
		}
	}
}

const (
	mgetBatch = 500
	// lostAfter is how long the values stay as they are while Redis does not
	// answer: a restart of it is not a fault of the plant.
	lostAfter = 10 * time.Second
)

// pollOrg reads the organization's values. While they cannot be read the
// ones it has are nobody's word for what the plant is doing, and are bad.
func (m *manager) pollOrg(ctx context.Context, o *orgServers) error {
	changed, err := m.readValues(ctx, o)
	o.mu.Lock()
	switch {
	case err == nil:
		o.polled = time.Now()
	case time.Since(o.polled) > lostAfter:
		for id, v := range o.values { //nolint:gocritic // a payload is what the map holds
			if v.Quality != models.QualityBad {
				v.Quality, v.Reason = models.QualityBad, models.ReasonComm
				o.values[id] = v
				changed = append(changed, id)
			}
		}
	}
	o.mu.Unlock()
	if o.opcua != nil && len(changed) > 0 {
		o.opcua.Changed(changed)
	}
	return err
}

// readValues takes the tags' values from Redis and says which changed. A tag
// that has none there has none here.
func (m *manager) readValues(ctx context.Context, o *orgServers) ([]int, error) {
	ids := make([]int, 0, len(o.points))
	for i := range o.points {
		ids = append(ids, o.points[i].TagID)
	}
	var changed []int
	for start := 0; start < len(ids); start += mgetBatch {
		batch := ids[start:min(start+mgetBatch, len(ids))]
		keys := make([]string, len(batch))
		for i, id := range batch {
			keys[i] = livevalue.Key(id)
		}
		rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		vals, err := m.rdb.MGet(rctx, keys...).Result()
		cancel()
		if err != nil {
			return changed, err
		}
		o.mu.Lock()
		for i, raw := range vals {
			prev, had := o.values[batch[i]]
			var v models.TagPayload
			if str, ok := raw.(string); !ok || json.Unmarshal([]byte(str), &v) != nil {
				if had {
					delete(o.values, batch[i])
					changed = append(changed, batch[i])
				}
				continue
			}
			if !had || prev.Timestamp != v.Timestamp || prev.Quality != v.Quality || fmt.Sprint(prev.Value) != fmt.Sprint(v.Value) {
				o.values[batch[i]] = v
				changed = append(changed, batch[i])
			}
		}
		o.mu.Unlock()
	}
	return changed, nil
}

func (o *orgServers) value(tagID int) (models.TagPayload, bool) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	v, ok := o.values[tagID]
	return v, ok
}

// ---------------------------------------------------------------------------
// Backends
// ---------------------------------------------------------------------------

type bacnetBackend struct{ o *orgServers }

func (b *bacnetBackend) point(id bacnet.ObjectID) *protocolserver.Point {
	b.o.mu.RLock()
	defer b.o.mu.RUnlock()
	return b.o.byObject[id]
}

func (b *bacnetBackend) PresentValue(id bacnet.ObjectID) (float64, bool, bool) {
	p := b.point(id)
	if p == nil {
		return 0, false, false
	}
	v, ok := b.o.value(p.TagID)
	if !ok {
		return 0, false, false
	}
	f, isNum := models.Number(v.Value)
	if !isNum {
		return 0, false, true
	}
	return f, v.Quality < models.QualityBad, true
}

func (b *bacnetBackend) Command(ctx context.Context, id bacnet.ObjectID, v float64, from string) error {
	p := b.point(id)
	if p == nil {
		return errors.New("unknown object")
	}
	var value interface{} = v
	if strings.EqualFold(p.DataType, "BOOL") {
		value = v != 0
	}
	return b.o.writes.write(ctx, &protocolserver.WriteRequest{OrgID: b.o.orgID, TagID: p.TagID, Value: value,
		Protocol: protocolserver.ProtocolBACnet, Client: from})
}

type opcuaBackend struct{ o *orgServers }

func (b *opcuaBackend) Value(key int) opcuaserver.Value {
	v, ok := b.o.value(key)
	if !ok {
		return opcuaserver.Value{}
	}
	var at time.Time
	if v.Timestamp > 0 {
		at = time.UnixMilli(v.Timestamp)
	}
	return opcuaserver.Value{V: v.Value, Quality: v.Quality, At: at, OK: true}
}

func (b *opcuaBackend) Write(ctx context.Context, key int, v interface{}, user string) error {
	return b.o.writes.write(ctx, &protocolserver.WriteRequest{OrgID: b.o.orgID, TagID: key, Value: v,
		Protocol: protocolserver.ProtocolOPCUA, Client: "opcua:" + user})
}

// ---------------------------------------------------------------------------
// Writes and status
// ---------------------------------------------------------------------------

// writeClient hands writes to core-api, which carries them out on the
// platform's write path.
type writeClient struct {
	url   string
	token string
	http  *http.Client
}

func (w *writeClient) write(ctx context.Context, req *protocolserver.WriteRequest) error {
	if w.token == "" {
		return errors.New("writes are not configured (PROTOCOL_SERVER_TOKEN)")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url+"/api/protocol-servers/internal/write", bytes.NewReader(body))
	if err != nil {
		return err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Authorization", "Bearer "+w.token)
	resp, err := w.http.Do(hr)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(msg, &e) != nil || e.Error == "" {
			e.Error = "core-api answered " + resp.Status
		}
		if resp.StatusCode == http.StatusGatewayTimeout {
			return fmt.Errorf("%s (%w)", e.Error, context.DeadlineExceeded)
		}
		return errors.New(e.Error)
	}
	return nil
}

func (m *manager) publishStatus(ctx context.Context) {
	m.mu.Lock()
	role := m.role
	orgs := make([]*orgServers, 0, len(m.orgs))
	for _, o := range m.orgs {
		orgs = append(orgs, o)
	}
	m.mu.Unlock()
	for _, o := range orgs {
		st := protocolserver.Status{OrgID: o.orgID, Node: m.node.Name, Role: role, Points: len(o.points), UpdatedAt: time.Now()}
		st.BACnet.Error, st.OPCUA.Error = o.bacnetErr, o.opcuaErr
		if b := o.bacnet; b != nil {
			stats := b.Stats()
			st.BACnet = protocolserver.BACnetStatus{Running: true, Address: b.LocalAddr().String(),
				Device: o.settings.BACnetDeviceInstance, Objects: len(o.byObject), Stats: &stats}
		}
		if u := o.opcua; u != nil {
			stats := u.Stats()
			vars := 0
			for i := range o.points {
				if o.points[i].OPCUAEnabled {
					vars++
				}
			}
			st.OPCUA = protocolserver.OPCUAStatus{Running: true, Endpoints: u.Endpoints(), Thumbprint: o.thumbprint,
				Variables: vars, Stats: &stats}
		}
		b, err := json.Marshal(st)
		if err != nil {
			continue
		}
		if err := m.rdb.Set(ctx, protocolserver.StatusKey(o.orgID), b, protocolserver.StatusTTL).Err(); err != nil {
			log.Printf("[PROTOCOL-SERVER] publishing the status: %v", err)
		}
	}
}
