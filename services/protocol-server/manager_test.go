package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/opcua"
	"github.com/ralph/industrial-edge-middleware/internal/protocolserver"
	"github.com/ralph/industrial-edge-middleware/internal/redistest"
)

// The whole service against a real database (OPENEDGE_TEST_DSN) and a
// redis-server of its own. The configuration an
// administrator saved starts a BACnet device and an OPC UA endpoint for the
// organization; their values are Redis's; their writes reach core-api's
// endpoint (a stand-in here) as write requests.

func freePort(t *testing.T, network string) int {
	t.Helper()
	var lc net.ListenConfig
	if network == "udp" {
		c, err := lc.ListenPacket(context.Background(), "udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		return c.LocalAddr().(*net.UDPAddr).Port
	}
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// testDB is the real schema with an organization and its setpoint.
func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db := dbtest.Open(t)
	for _, q := range []string{
		`TRUNCATE organizations RESTART IDENTITY CASCADE`,
		`INSERT INTO organizations (name) VALUES ('Acme')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'HQ')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Plant room')`,
		`INSERT INTO gateways (area_id, name, driver_type, connection_config) VALUES (1, 'AHU1', 'MODBUS_TCP', '{}')`,
		`INSERT INTO tags (gateway_id, code, alias, data_type, eu_unit) VALUES (1, '40001', 'Supply setpoint', 'REAL', '°C')`,
		`INSERT INTO eng_points (tag_id, org_id, writable) VALUES (1, 1, true)`,
	} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

func testRedis(t *testing.T) (*redistest.Server, *goredis.Client) {
	t.Helper()
	srv := redistest.Start(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: fmt.Sprintf("127.0.0.1:%d", srv.Port), MaxRetries: -1})
	t.Cleanup(func() { _ = rdb.Close() })
	return srv, rdb
}

// What the clients read is what the platform knows now: whole numbers with
// all their digits, nothing where there is no value, and nothing good while
// Redis cannot be asked.
func TestTheValuesServed(t *testing.T) {
	srv, rdb := testRedis(t)
	ctx := t.Context()
	put := func(raw string) {
		t.Helper()
		if err := rdb.MSet(ctx, "realtime:1", raw, "realtime:2", `{"v":true,"ts":5,"q":0}`).Err(); err != nil {
			t.Fatal(err)
		}
	}
	analog, binary := bacnet.ObjectID{Type: bacnet.ObjectAnalogValue, Instance: 1}, bacnet.ObjectID{Type: bacnet.ObjectBinaryValue, Instance: 1}
	o := &orgServers{points: []protocolserver.Point{{TagID: 1}, {TagID: 2}}, values: map[int]models.TagPayload{}, polled: time.Now()}
	o.byObject = map[bacnet.ObjectID]*protocolserver.Point{analog: &o.points[0], binary: &o.points[1]}
	m := &manager{rdb: rdb}
	ua, ba := &opcuaBackend{o: o}, &bacnetBackend{o: o}

	put(`{"v":9007199254740993,"ts":4,"q":0}`)
	if err := m.pollOrg(ctx, o); err != nil {
		t.Fatal(err)
	}
	if v := ua.Value(1); v.V != int64(9007199254740993) || v.Quality != 0 || !v.OK || v.At.UnixMilli() != 4 {
		t.Errorf("OPC UA: %+v", v)
	}
	put(`{"v":18446744073709551615,"ts":4,"q":0}`) // the same time, another value
	if err := m.pollOrg(ctx, o); err != nil {
		t.Fatal(err)
	}
	if v := ua.Value(1); v.V != uint64(18446744073709551615) {
		t.Errorf("OPC UA: %+v", v)
	}
	if v, good, ok := ba.PresentValue(analog); v != 18446744073709551615 || !good || !ok {
		t.Errorf("BACnet: %v %v %v", v, good, ok)
	}
	if v, good, ok := ba.PresentValue(binary); v != 1 || !good || !ok {
		t.Errorf("BACnet, a boolean: %v %v %v", v, good, ok)
	}

	// A restart of Redis is not a fault of the plant; Redis away is.
	srv.Stop()
	if err := m.pollOrg(ctx, o); err == nil {
		t.Fatal("read from a Redis that is off")
	}
	if v := ua.Value(1); v.Quality != 0 {
		t.Errorf("bad at once: %+v", v)
	}
	o.polled = time.Now().Add(-lostAfter - time.Second)
	_ = m.pollOrg(ctx, o)
	if v := ua.Value(1); v.Quality != models.QualityBad || !v.OK || v.At.UnixMilli() != 4 {
		t.Errorf("still good after %s without Redis: %+v", lostAfter, v)
	}
	if _, good, ok := ba.PresentValue(analog); good || !ok {
		t.Error("BACnet: still good without Redis")
	}

	// Back, with one value of the two.
	srv.Run(t)
	put(`{"v":7,"ts":4,"q":0}`)
	rdb.Del(ctx, "realtime:2")
	if err := m.pollOrg(ctx, o); err != nil {
		t.Fatal(err)
	}
	if v := ua.Value(1); v.V != 7.0 || v.Quality != 0 {
		t.Errorf("after Redis is back: %+v", v)
	}
	if v := ua.Value(2); v.OK {
		t.Errorf("a value the platform does not have: %+v", v)
	}
}

// Only core-api knows what became of a write, and says so.
func TestAWriteNobodyConfirmed(t *testing.T) {
	status := http.StatusGatewayTimeout
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":"the pump does not answer"}`))
	}))
	defer srv.Close()
	c := &writeClient{url: srv.URL, token: coreToken, http: srv.Client()}
	req := &protocolserver.WriteRequest{OrgID: 1, TagID: 1, Value: 1.0}
	if err := c.write(t.Context(), req); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "the pump does not answer") {
		t.Errorf("not confirmed: %v", err)
	}
	status = http.StatusConflict
	if err := c.write(t.Context(), req); err == nil || errors.Is(err, context.DeadlineExceeded) || err.Error() != "the pump does not answer" {
		t.Errorf("refused: %v", err)
	}
}

func TestServiceEndToEnd(t *testing.T) {
	db := testDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := configure(t, db)

	_, rdb := testRedis(t)
	if err := rdb.Set(ctx, "realtime:1", fmt.Sprintf(`{"v":21.5,"ts":%d,"q":0}`, time.Now().UnixMilli()), time.Minute).Err(); err != nil {
		t.Fatal(err)
	}

	core := &fakeCore{}
	srv := httptest.NewServer(core)
	defer srv.Close()

	m := newManager(db, rdb, cluster.FromEnv(db), &writeClient{url: srv.URL, token: coreToken, http: srv.Client()})
	m.bindHost = "127.0.0.1"
	m.reload(ctx)
	defer m.stopAll()

	e2eBACnet(t, &s, core)
	e2eOPCUA(t, db, m, &s)

	m.publishStatus(ctx)
	raw, err := rdb.Get(ctx, protocolserver.StatusKey(1)).Result()
	var st protocolserver.Status
	if err != nil || json.Unmarshal([]byte(raw), &st) != nil || !st.BACnet.Running || !st.OPCUA.Running || st.Role != cluster.Single {
		t.Errorf("status %s %v", raw, err)
	}

	// Turning the organization's servers off stops them.
	s.BACnetEnabled, s.OPCUAEnabled = false, false
	if err = protocolserver.SaveSettings(ctx, db, &s, "admin"); err != nil {
		t.Fatal(err)
	}
	m.reload(ctx)
	if len(m.orgs) != 0 {
		t.Errorf("%d organizations still served", len(m.orgs))
	}
}

const coreToken = "token-0123456789abcdef0123456789abcdef"

// fakeCore is core-api's write endpoint, standing in.
type fakeCore struct {
	mu     sync.Mutex
	writes []protocolserver.WriteRequest
}

func (f *fakeCore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+coreToken {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	body, _ := io.ReadAll(r.Body)
	var req protocolserver.WriteRequest
	_ = json.Unmarshal(body, &req)
	f.mu.Lock()
	f.writes = append(f.writes, req)
	f.mu.Unlock()
	_, _ = w.Write([]byte(`{"written":true}`))
}

// configure is what the administrator saved: both servers on, BACnet
// writes on, the tag exposed, a read-only OPC UA user.
func configure(t *testing.T, db *sql.DB) protocolserver.Settings {
	t.Helper()
	ctx := context.Background()
	s := protocolserver.DefaultSettings(1)
	s.BACnetEnabled, s.BACnetWrites, s.BACnetPort = true, true, freePort(t, "udp")
	s.OPCUAEnabled, s.OPCUAPort, s.OPCUAHostnames = true, freePort(t, "tcp"), []string{"127.0.0.1"}
	if err := protocolserver.SaveSettings(ctx, db, &s, "admin"); err != nil {
		t.Fatal(err)
	}
	cands, err := protocolserver.LoadCandidates(ctx, db, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err = protocolserver.SavePoints(ctx, db, 1, protocolserver.Generate(cands, nil, func(int) bool { return true })); err != nil {
		t.Fatal(err)
	}
	if err = protocolserver.SaveUser(ctx, db, 1, "bms", "a-long-bms-password", false); err != nil {
		t.Fatal(err)
	}
	return s
}

// e2eBACnet discovers the device, reads the platform's value and commands it.
func e2eBACnet(t *testing.T, s *protocolserver.Settings, core *fakeCore) {
	t.Helper()
	ctx := context.Background()
	c, err := bacnet.NewClient(&bacnet.Config{LocalAddr: "127.0.0.1:0", Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	dev := bacnet.Address{IP: &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: s.BACnetPort}}
	found, err := c.WhoIs(ctx, -1, -1, []bacnet.Address{dev}, time.Second)
	if err != nil || len(found) != 1 || found[0].Instance != uint32(s.BACnetDeviceInstance) {
		t.Fatalf("who-is %+v %v", found, err)
	}
	av := bacnet.ObjectID{Type: bacnet.ObjectAnalogValue, Instance: 1}
	if v, rerr := c.ReadProperty(ctx, dev, av, bacnet.PropPresentValue, nil); rerr != nil || v != float32(21.5) {
		t.Errorf("present value %v %v", v, rerr)
	}
	if u, rerr := c.ReadProperty(ctx, dev, av, bacnet.PropUnits, nil); rerr != nil || u != bacnet.Enumerated(62) {
		t.Errorf("units %v %v", u, rerr)
	}
	if werr := c.WriteProperty(ctx, dev, av, bacnet.PropPresentValue, nil, float32(22), 8); werr != nil {
		t.Fatal(werr)
	}
	core.mu.Lock()
	defer core.mu.Unlock()
	if len(core.writes) != 1 || core.writes[0].OrgID != 1 || core.writes[0].TagID != 1 || core.writes[0].Value != 22.0 || core.writes[0].Protocol != "bacnet" {
		t.Errorf("writes %+v", core.writes)
	}
}

// e2eOPCUA: the client's certificate is refused until trusted; then the
// user reads the value.
func e2eOPCUA(t *testing.T, db *sql.DB, m *manager, s *protocolserver.Settings) {
	t.Helper()
	id, err := opcua.GenerateIdentity(opcua.ApplicationURI("bms"), []string{"localhost"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := opcua.Config{Endpoint: fmt.Sprintf("opc.tcp://127.0.0.1:%d", s.OPCUAPort), SecurityMode: opcua.ModeSignAndEncrypt,
		SecurityPolicy: "Basic256Sha256", AuthMode: "Username", Username: "bms", Password: "a-long-bms-password",
		Identity: id, ApplicationURI: opcua.ApplicationURI("bms"), Timeout: 10 * time.Second}
	if _, cerr := opcua.Connect(t.Context(), &cfg); cerr == nil {
		t.Fatal("an untrusted client connected")
	}
	if derr := protocolserver.DecideClientCert(context.Background(), db, 1, id.Thumbprint(), "trusted", "admin"); derr != nil {
		t.Fatal(derr)
	}
	ua, err := opcua.Connect(t.Context(), &cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer ua.Close()
	address, err := opcua.ParseAddress(m.orgs[1].opcua.NodeID(1))
	if err != nil {
		t.Fatal(err)
	}
	points, err := ua.Resolve(t.Context(), []opcua.Address{address})
	if err != nil {
		t.Fatal(err)
	}
	if v, err := ua.Read(t.Context(), points, 0); err != nil || v[0].Value != 21.5 || v[0].Quality != 0 {
		t.Errorf("OPC UA read %+v %v", v, err)
	}
	if _, err := ua.Write(t.Context(), points[0], 23.0); err == nil {
		t.Error("an OPC UA write went through with OPC UA writes off")
	}
}
