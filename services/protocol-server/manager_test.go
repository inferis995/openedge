package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"
	goredis "github.com/redis/go-redis/v9"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	edb "github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/opcua"
	"github.com/ralph/industrial-edge-middleware/internal/protocolserver"
)

// The whole service against a real database and Redis: OPENEDGE_TEST_DSN
// (Postgres) and OPENEDGE_TEST_REDIS (host:port). The configuration an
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

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" || os.Getenv("OPENEDGE_TEST_REDIS") == "" {
		t.Skip("OPENEDGE_TEST_DSN and OPENEDGE_TEST_REDIS not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("psvc_test_%d", time.Now().UnixNano())
	if _, err = admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT, connection_config JSONB)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT NOT NULL REFERENCES gateways(id) ON DELETE CASCADE,
			code VARCHAR(500) NOT NULL, alias VARCHAR(100) NOT NULL, data_type VARCHAR(20) NOT NULL,
			historize BOOLEAN DEFAULT FALSE, historize_deadband FLOAT DEFAULT 0, historize_mode TEXT DEFAULT 'change', historize_min_interval_ms INT DEFAULT 0,
			historize_max_interval_s INT, trend_line TEXT DEFAULT 'auto', scaling_enabled BOOLEAN NOT NULL DEFAULT false,
			scaling_eu_min DOUBLE PRECISION NOT NULL DEFAULT 0, scaling_eu_max DOUBLE PRECISION NOT NULL DEFAULT 100,
			eu_unit TEXT NOT NULL DEFAULT '', eu_decimals INT NOT NULL DEFAULT 1, value_labels JSONB)`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT NOT NULL, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
			area_id INT, line TEXT NOT NULL DEFAULT '', equipment_type TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE asset_tags (asset_id INT NOT NULL, tag_id INT NOT NULL, PRIMARY KEY (asset_id, tag_id))`,
		`CREATE TABLE uns_topic_pins (tag_id INT PRIMARY KEY, topic TEXT NOT NULL)`,
		`INSERT INTO organizations (name) VALUES ('Acme')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'HQ')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Plant room')`,
		`INSERT INTO gateways (area_id, name, driver_type, connection_config) VALUES (1, 'AHU1', 'MODBUS_TCP', '{}')`,
		`INSERT INTO tags (gateway_id, code, alias, data_type, eu_unit) VALUES (1, '40001', 'Supply setpoint', 'REAL', '°C')`,
	} {
		if _, err = db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	edb.MigrateEngineering(ctx, db)
	edb.MigrateProtocolServers(ctx, db)
	if _, err = db.ExecContext(ctx, `INSERT INTO eng_points (tag_id, org_id, writable) VALUES (1, 1, true)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestServiceEndToEnd(t *testing.T) {
	db := testDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := configure(t, db)

	rdb := goredis.NewClient(&goredis.Options{Addr: os.Getenv("OPENEDGE_TEST_REDIS")})
	defer rdb.Close()
	if err := rdb.Set(ctx, "realtime:1", fmt.Sprintf(`{"v":21.5,"ts":%d,"q":0}`, time.Now().UnixMilli()), time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	defer rdb.Del(context.Background(), "realtime:1", protocolserver.StatusKey(1))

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
	if cerr := opcua.NewClient(cfg).Connect(); cerr == nil {
		t.Fatal("an untrusted client connected")
	}
	if derr := protocolserver.DecideClientCert(context.Background(), db, 1, id.Thumbprint(), "trusted", "admin"); derr != nil {
		t.Fatal(derr)
	}
	ua := opcua.NewClient(cfg)
	if cerr := ua.Connect(); cerr != nil {
		t.Fatal(cerr)
	}
	defer ua.Disconnect()
	v, q, _, err := ua.ReadValueAt(m.orgs[1].opcua.NodeID(1))
	if err != nil || v != 21.5 || q != 0 {
		t.Errorf("OPC UA read %v q=%d %v", v, q, err)
	}
	if werr := ua.WriteValue(m.orgs[1].opcua.NodeID(1), 23.0, "REAL"); werr == nil {
		t.Error("an OPC UA write went through with OPC UA writes off")
	}
}
