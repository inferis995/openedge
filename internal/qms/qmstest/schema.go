// Package qmstest makes, in a schema of its own on OPENEDGE_TEST_DSN, the
// plant tables the quality and labor modules join to, runs the MES, custom
// fields and quality/labor migrations (twice: they must be idempotent),
// for the packages' database tests.
//
// Organization 1 ("Acme") has areas 1 (Line) and 2 (Assembly), machines 1
// (Pressa 1, area 1) and 2 (Banco 2, area 2); users 1 alice (admin), 2 bob,
// 3 carla, 4 dario. Organization 2 ("Rival") has area 3, machine 3 and user
// 5 eve (admin).
package qmstest

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq" // the driver

	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// Base are the platform's tables, as far as the modules read them.
var Base = []string{
	`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT, timezone TEXT)`,
	`CREATE TABLE organization_modules (org_id INT, module_key TEXT, enabled BOOLEAN)`,
	`CREATE TABLE users (id SERIAL PRIMARY KEY, username TEXT UNIQUE, full_name TEXT, role TEXT DEFAULT 'user', org_id INT, email TEXT)`,
	`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT, timezone TEXT)`,
	`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
	`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT, driver_type TEXT)`,
	`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, alias TEXT, eu_unit TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE tag_history (time TIMESTAMPTZ NOT NULL, tag_id INT, value FLOAT8)`,
	`CREATE TABLE assets (id SERIAL PRIMARY KEY, org_id INT, name TEXT, equipment_type TEXT, area_id INT, line TEXT DEFAULT '')`,
	`CREATE TABLE asset_tags (asset_id INT, tag_id INT)`,
	`CREATE TABLE shifts (id SERIAL PRIMARY KEY, org_id INT, name TEXT, start_time TIME, end_time TIME, weekdays INT[], active BOOLEAN)`,
	`CREATE TABLE oee_profiles (id SERIAL PRIMARY KEY, org_id INT, enabled BOOLEAN, run_time_tag_id INT, produced_tag_id INT, good_tag_id INT,
		respect_maintenance BOOLEAN DEFAULT true)`,
	`CREATE TABLE maintenance_windows (id SERIAL PRIMARY KEY, org_id INT, title TEXT, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ)`,
	`CREATE TABLE oee_loss_categories (id SERIAL PRIMARY KEY, code TEXT UNIQUE, loss_pillar TEXT, display_label TEXT, color TEXT)`,
	`CREATE TABLE oee_loss_events (id BIGSERIAL PRIMARY KEY, profile_id INT, category_id INT, start_at TIMESTAMPTZ, end_at TIMESTAMPTZ,
		duration_min FLOAT8, source TEXT NOT NULL, source_ref BIGINT, notes TEXT, UNIQUE (profile_id, source, source_ref))`,
	`CREATE TABLE cmms_assets (id SERIAL PRIMARY KEY, org_id INT, machine_id INT)`,
	`CREATE TABLE cmms_work_orders (id BIGSERIAL PRIMARY KEY, org_id INT, number TEXT, title TEXT, status TEXT, asset_id INT)`,
	`CREATE TABLE esign_signatures (id BIGSERIAL PRIMARY KEY, org_id INT, printed_name TEXT, meaning TEXT, signed_at TIMESTAMPTZ DEFAULT NOW())`,
	`CREATE TABLE report_settings (org_id INT PRIMARY KEY, timezone TEXT, site_timezones JSONB)`,
	`INSERT INTO organizations (name, timezone) VALUES ('Acme', 'Europe/Rome'), ('Rival', 'Europe/Rome')`,
	`INSERT INTO sites (org_id, name) VALUES (1, 'Plant'), (2, 'Plant')`,
	`INSERT INTO areas (site_id, name) VALUES (1, 'Line'), (1, 'Assembly'), (2, 'Line')`,
	`INSERT INTO assets (org_id, name, area_id) VALUES (1, 'Pressa 1', 1), (1, 'Banco 2', 2), (2, 'Rival press', 3)`,
	`INSERT INTO users (username, full_name, role, org_id, email) VALUES ('alice', 'Alice Rossi', 'admin', 1, 'alice@example.com'),
		('bob', 'Bob Bianchi', 'user', 1, 'bob@example.com'), ('carla', 'Carla Neri', 'user', 1, NULL), ('dario', 'Dario Gialli', 'user', 1, NULL),
		('eve', 'Eve Verdi', 'admin', 2, NULL)`,
	`INSERT INTO cmms_assets (org_id, machine_id) VALUES (1, 1)`,
	`INSERT INTO cmms_work_orders (org_id, number, title, status, asset_id) VALUES (1, 'WO-2026-00001', 'Cambio stampo', 'in_progress', 1),
		(2, 'WO-2026-00001', 'Rival', 'open', NULL)`,
}

// Open makes the fixture, or skips the test without OPENEDGE_TEST_DSN.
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
	schema := fmt.Sprintf("ql_test_%d", time.Now().UnixNano())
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
	conn.SetMaxOpenConns(6)
	t.Cleanup(func() { _ = conn.Close() })
	for _, q := range Base {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.MigrateMES(ctx, conn)
	db.MigrateCustomFields(ctx, conn)
	db.MigrateGS1(ctx, conn)
	db.MigrateQualityLabor(ctx, conn)
	db.MigrateQualityLabor(ctx, conn)
	return conn
}
