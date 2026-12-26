package protocolserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

	edb "github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/opcua"
)

// testDB makes, in a schema of its own on OPENEDGE_TEST_DSN, the core tables
// the protocol servers read, two organizations with a tag each, and runs the
// migration.
func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("ps_test_%d", time.Now().UnixNano())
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
			eu_unit TEXT NOT NULL DEFAULT '', eu_decimals INT NOT NULL DEFAULT 2, value_labels JSONB)`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT NOT NULL, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
			area_id INT, line TEXT NOT NULL DEFAULT '', equipment_type TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE asset_tags (asset_id INT NOT NULL, tag_id INT NOT NULL, PRIMARY KEY (asset_id, tag_id))`,
		`CREATE TABLE uns_topic_pins (tag_id INT PRIMARY KEY, topic TEXT NOT NULL)`,
		`INSERT INTO organizations (name) VALUES ('Acme'), ('Rival')`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'HQ'), (2, 'Other')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Piano 1'), (2, 'Elsewhere')`,
		`INSERT INTO gateways (area_id, name, driver_type, connection_config) VALUES (1, 'PLC', 'MODBUS_TCP', '{}'), (2, 'PLC', 'MODBUS_TCP', '{}')`,
		`INSERT INTO tags (gateway_id, code, alias, data_type, eu_unit) VALUES
			(1, '40001', 'Setpoint', 'REAL', '°C'), (1, '1', 'Enable', 'BOOL', ''), (2, '40001', 'Rival secret', 'REAL', '')`,
	} {
		if _, err = db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	edb.MigrateEngineering(ctx, db)
	edb.MigrateProtocolServers(ctx, db)
	return db
}

func TestStoreAndTenancy(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	settingsOfTwoOrganizations(t, db)
	var err error

	// Engineering says the setpoint is commanded.
	if _, err = db.ExecContext(ctx, `INSERT INTO eng_points (tag_id, org_id, writable) VALUES (1, 1, true)`); err != nil {
		t.Fatal(err)
	}
	// Points generated from org 1's tags only.
	cands, err := LoadCandidates(ctx, db, 1)
	if err != nil || len(cands) != 2 {
		t.Fatalf("candidates %d %v", len(cands), err)
	}
	pts := Generate(cands, nil, func(int) bool { return true })
	if err = SavePoints(ctx, db, 1, pts); err != nil {
		t.Fatal(err)
	}
	// A point naming another organization's tag is refused, all or none.
	bad := pts[0]
	bad.TagID, bad.BACnetInstance, bad.BACnetName, bad.OPCUAPath = 3, 99, "x", "x"
	if err = SavePoints(ctx, db, 1, []Point{bad}); !errors.Is(err, ErrNotFound) {
		t.Errorf("another organization's tag: %v", err)
	}
	got, err := LoadPoints(ctx, db, 1)
	if err != nil || len(got) != 2 {
		t.Fatalf("points %+v %v", got, err)
	}
	if other, _ := LoadPoints(ctx, db, 2); len(other) != 0 {
		t.Errorf("organization 2 sees %d points", len(other))
	}
	// Duplicate names in one batch: refused.
	dup := append([]Point(nil), got...)
	dup[1].BACnetName = dup[0].BACnetName
	if err = SavePoints(ctx, db, 1, dup); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate names: %v", err)
	}
	checkWrites(t, db, got)
	if n, _ := DeletePoints(ctx, db, 1, []int{got[0].TagID}); n != 1 {
		t.Errorf("deleted %d", n)
	}
}

// settingsOfTwoOrganizations turns servers on for two organizations: the
// second cannot take the first's port or device instance.
func settingsOfTwoOrganizations(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	// Defaults: off, writes off.
	s, err := LoadSettings(ctx, db, 1)
	if err != nil || s.BACnetEnabled || s.OPCUAEnabled {
		t.Fatalf("defaults %+v %v", s, err)
	}
	s.BACnetEnabled, s.BACnetWrites, s.OPCUAEnabled = true, true, true
	if err = SaveSettings(ctx, db, &s, "admin"); err != nil {
		t.Fatal(err)
	}
	r := DefaultSettings(2)
	r.BACnetEnabled, r.BACnetDeviceInstance = true, s.BACnetDeviceInstance
	if err = SaveSettings(ctx, db, &r, "admin"); !errors.Is(err, ErrConflict) {
		t.Errorf("same port and instance: %v", err)
	}
	r.BACnetPort, r.BACnetDeviceInstance, r.OPCUAPort = 47809, 260099, 4841
	r.OPCUAEnabled = true
	if err = SaveSettings(ctx, db, &r, "admin"); err != nil {
		t.Fatal(err)
	}
	if on, _ := EnabledSettings(ctx, db); len(on) != 2 {
		t.Errorf("%d enabled", len(on))
	}
}

// checkWrites: only to a point exposed writable, on a protocol whose writes
// are on, of the organization named.
func checkWrites(t *testing.T, db *sql.DB, got []Point) {
	t.Helper()
	ctx := context.Background()
	var writable Point
	for i := range got {
		if got[i].Writable {
			writable = got[i]
		}
	}
	if writable.TagID == 0 {
		t.Fatal("no writable point generated")
	}
	if tg, werr := CheckWrite(ctx, db, &WriteRequest{OrgID: 1, TagID: writable.TagID, Protocol: ProtocolBACnet}); werr != nil || tg.GatewayID != 1 {
		t.Errorf("allowed write: %+v %v", tg, werr)
	}
	for _, req := range []WriteRequest{
		{OrgID: 1, TagID: writable.TagID, Protocol: ProtocolOPCUA},  // OPC UA writes are off
		{OrgID: 2, TagID: writable.TagID, Protocol: ProtocolBACnet}, // not organization 2's
		{OrgID: 1, TagID: 3, Protocol: ProtocolBACnet},              // organization 2's tag
		{OrgID: 1, TagID: writable.TagID, Protocol: "modbus"},
	} {
		if _, werr := CheckWrite(ctx, db, &req); !errors.Is(werr, ErrWriteRefused) {
			t.Errorf("%+v: %v", req, werr)
		}
	}
}

func TestUsersAndCertificates(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if err := SaveUser(ctx, db, 1, "bms", "short", true); err == nil {
		t.Error("a short password accepted")
	}
	if err := SaveUser(ctx, db, 1, "bms", "long-enough-secret", true); err != nil {
		t.Fatal(err)
	}
	if w, err := CheckUser(ctx, db, 1, "bms", "long-enough-secret"); err != nil || !w {
		t.Errorf("check %v %v", w, err)
	}
	if _, err := CheckUser(ctx, db, 2, "bms", "long-enough-secret"); err == nil {
		t.Error("a user of organization 1 logged in to organization 2")
	}
	if _, err := CheckUser(ctx, db, 1, "bms", "wrong-password!!"); err == nil {
		t.Error("a wrong password accepted")
	}
	if err := SaveUser(ctx, db, 1, "bms", "", false); err != nil {
		t.Fatal(err)
	}
	if w, _ := CheckUser(ctx, db, 1, "bms", "long-enough-secret"); w {
		t.Error("write permission kept")
	}

	// A client certificate: refused and pending, then trusted for org 1
	// only.
	id, err := opcua.GenerateIdentity("urn:test:bms", []string{"localhost"})
	if err != nil {
		t.Fatal(err)
	}
	if err = opcua.CheckClientCertificate(ctx, db, 1, id.CertDER); !errors.Is(err, opcua.ErrClientUntrusted) {
		t.Errorf("unknown certificate: %v", err)
	}
	certs, _ := ListClientCerts(ctx, db, 1)
	if len(certs) != 1 || certs[0].Status != "pending" {
		t.Fatalf("certs %+v", certs)
	}
	if err = DecideClientCert(ctx, db, 1, certs[0].Thumbprint, "trusted", "admin"); err != nil {
		t.Fatal(err)
	}
	if err = opcua.CheckClientCertificate(ctx, db, 1, id.CertDER); err != nil {
		t.Errorf("trusted certificate: %v", err)
	}
	if err = opcua.CheckClientCertificate(ctx, db, 2, id.CertDER); err == nil {
		t.Error("trusted by organization 1, accepted by organization 2")
	}
	// The server identity is made once and kept.
	a, err := opcua.LoadOrCreateServerIdentity(ctx, db, 1, []string{"localhost"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := opcua.LoadOrCreateServerIdentity(ctx, db, 1, []string{"localhost"})
	if err != nil || a.Thumbprint() != b.Thumbprint() {
		t.Errorf("identity not kept: %v", err)
	}
}
