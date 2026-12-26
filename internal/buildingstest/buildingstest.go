// Package buildingstest makes, for the database tests of internal/fdd,
// internal/airport and internal/cmms, a schema of their own on
// OPENEDGE_TEST_DSN with the plant tables they join to and the buildings
// migration run twice (it must be idempotent). Test code only.
//
// Organization 1 ("Aeroporto") has site 1, area 1, gateway 1 (BACnet) with
// tags 1–20 and machine 1; organization 2 ("Rival") has site 2, area 2,
// gateway 2 with tag 21 and machine 2.
package buildingstest

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	// The Postgres driver.
	_ "github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// Open returns a connection to a fresh schema, dropped at the end of the
// test; the test is skipped without OPENEDGE_TEST_DSN.
func Open(t *testing.T) *sql.DB {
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
	schema := fmt.Sprintf("bld_test_%d", time.Now().UnixNano())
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
	conn, err := sql.Open("postgres", dsn+sep+"search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = conn.Close() })
	for _, q := range []string{
		`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT)`,
		`CREATE TABLE organization_modules (org_id INT, module_key TEXT, enabled BOOLEAN)`,
		`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
		`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT)`,
		`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, code TEXT, alias TEXT, data_type TEXT NOT NULL DEFAULT 'REAL',
			eu_unit TEXT NOT NULL DEFAULT '', value_labels JSONB)`,
		`CREATE TABLE tag_history (time TIMESTAMPTZ NOT NULL, tag_id INT, value FLOAT8, quality SMALLINT NOT NULL DEFAULT 0, text_value TEXT, source TEXT)`,
		`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, name TEXT, equipment_type TEXT)`,
		`CREATE TABLE asset_tags (asset_id INT, tag_id INT)`,
		`CREATE TABLE automation_rules (id SERIAL PRIMARY KEY, org_id INT NOT NULL, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
			condition TEXT NOT NULL, clear_condition TEXT NOT NULL DEFAULT '', inputs INT[] NOT NULL DEFAULT '{}', bindings JSONB NOT NULL DEFAULT '{}',
			for_ms INT NOT NULL DEFAULT 0, clear_for_ms INT NOT NULL DEFAULT 0, throttle_ms INT NOT NULL DEFAULT 0,
			severity TEXT NOT NULL DEFAULT 'warning', actions JSONB NOT NULL DEFAULT '[]', enabled BOOLEAN NOT NULL DEFAULT TRUE,
			template TEXT NOT NULL DEFAULT '', created_by INT, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
		`CREATE TABLE rule_state (rule_id INT PRIMARY KEY, state TEXT NOT NULL DEFAULT 'inactive')`,
		`CREATE TABLE alarm_events (id SERIAL, tag_id INT NOT NULL, definition_id INT, status TEXT NOT NULL, alarm_type TEXT NOT NULL,
			severity TEXT NOT NULL, message TEXT, value_at_trigger FLOAT8, trigger_time TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			clear_time TIMESTAMPTZ, ack_time TIMESTAMPTZ)`,
		`INSERT INTO organizations (name) VALUES ('Aeroporto'), ('Rival')`,
		// The Energia pack is off for both: prices come from the settings.
		`INSERT INTO organization_modules VALUES (1, 'energy', false), (2, 'energy', false)`,
		`INSERT INTO sites (org_id, name) VALUES (1, 'Terminal'), (2, 'Rival')`,
		`INSERT INTO areas (site_id, name) VALUES (1, 'Moli'), (2, 'Rival')`,
		`INSERT INTO gateways (area_id, name, driver_type) VALUES (1, 'BMS', 'BACNET_IP'), (2, 'BMS', 'BACNET_IP')`,
		`INSERT INTO tags (gateway_id, code, alias) SELECT 1, 'p' || g, 'punto_' || g FROM generate_series(1, 20) g`,
		`INSERT INTO tags (gateway_id, code, alias) VALUES (2, 'r1', 'rival')`,
		`INSERT INTO assets (org_id, name) VALUES (1, 'UTA 1'), (2, 'Rival')`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.MigrateBuildings(ctx, conn)
	db.MigrateBuildings(ctx, conn)
	// The CMMS records carry custom fields (docs/modules/CUSTOM_FIELDS.md).
	db.MigrateCustomFields(ctx, conn)
	return conn
}

// History writes samples of a tag (time, value).
func History(t *testing.T, conn *sql.DB, tag int, samples map[time.Time]float64) {
	t.Helper()
	for at, v := range samples {
		if _, err := conn.ExecContext(context.Background(), `INSERT INTO tag_history (time, tag_id, value) VALUES ($1, $2, $3)`, at, tag, v); err != nil {
			t.Fatal(err)
		}
	}
}
