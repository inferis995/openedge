// Package compliancetest makes, in a schema of its own on
// OPENEDGE_TEST_DSN, the platform tables the Compliance pack joins to and
// runs its migration, for the packages' database tests.
package compliancetest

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
	"golang.org/x/crypto/bcrypt"
)

// Options shape the fixture.
type Options struct {
	// Before runs on the plain tables, before the migration: rows written
	// "by an older version".
	Before []string
}

// Base are the platform's tables, as far as the pack reads them.
// Organization 1 ("Acme") has tags 1–3 on gateway 1, organization 2
// ("Rival") tag 4; users 1 (alice, admin) and 2 (bob) are Acme's, 3 (eve)
// Rival's.
var Base = []string{
	`CREATE TABLE organizations (id SERIAL PRIMARY KEY, name TEXT, mfa_required BOOLEAN DEFAULT false, logo BYTEA)`,
	`CREATE TABLE organization_modules (org_id INT, module_key TEXT, enabled BOOLEAN)`,
	`CREATE TABLE users (id SERIAL PRIMARY KEY, username TEXT UNIQUE, password_hash TEXT, full_name TEXT, role TEXT DEFAULT 'user',
		org_id INT, failed_login_count INT DEFAULT 0, locked_until TIMESTAMP, totp_enabled BOOLEAN DEFAULT false, totp_secret TEXT,
		last_totp_counter BIGINT, created_at TIMESTAMPTZ DEFAULT now(), last_login_at TIMESTAMPTZ, email TEXT)`,
	`CREATE TABLE role_permissions (user_id INT PRIMARY KEY, can_write_tags BOOLEAN DEFAULT false, can_view_audit BOOLEAN DEFAULT false)`,
	`CREATE TABLE security_events (id SERIAL, org_id INT, event_type TEXT, severity TEXT, actor TEXT, resource TEXT, detail JSONB)`,
	`CREATE TABLE sites (id SERIAL PRIMARY KEY, org_id INT, name TEXT)`,
	`CREATE TABLE areas (id SERIAL PRIMARY KEY, site_id INT, name TEXT)`,
	`CREATE TABLE gateways (id SERIAL PRIMARY KEY, area_id INT, name TEXT)`,
	`CREATE TABLE tags (id SERIAL PRIMARY KEY, gateway_id INT, code TEXT, alias TEXT, historize BOOLEAN DEFAULT true)`,
	`CREATE TABLE tag_history (id BIGSERIAL, time TIMESTAMPTZ NOT NULL, tag_id INT, value FLOAT8, source TEXT DEFAULT 'mqtt')`,
	`CREATE TABLE recipes (id SERIAL PRIMARY KEY, org_id INT, name TEXT, description TEXT, created_by INT)`,
	`CREATE TABLE recipe_values (id SERIAL PRIMARY KEY, recipe_id INT, tag_id INT, value TEXT)`,
	`CREATE TABLE report_settings (org_id INT PRIMARY KEY, timezone TEXT, site_timezones JSONB, retention_days INT, link_threshold_kb INT, link_ttl_hours INT)`,
	`INSERT INTO report_settings VALUES (1, 'Europe/Rome', '{}', 365, 5120, 168)`,
	`CREATE TABLE report_archive (id BIGSERIAL PRIMARY KEY, org_id INT, title TEXT, period_from TIMESTAMPTZ, period_to TIMESTAMPTZ,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
	`CREATE TABLE report_files (archive_id BIGINT REFERENCES report_archive(id) ON DELETE CASCADE, format TEXT, content BYTEA)`,
	`CREATE TABLE audit_logs (id SERIAL PRIMARY KEY, user_id INTEGER REFERENCES users(id) ON DELETE SET NULL, username VARCHAR(255),
		action VARCHAR(50) NOT NULL, ip_address VARCHAR(45), user_agent TEXT, details JSONB, success BOOLEAN DEFAULT true,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP)`,
	`INSERT INTO organizations (name) VALUES ('Acme'), ('Rival')`,
	`INSERT INTO sites (org_id, name) VALUES (1, 'Plant'), (2, 'Plant')`,
	`INSERT INTO areas (site_id, name) VALUES (1, 'Line'), (2, 'Line')`,
	`INSERT INTO gateways (area_id, name) VALUES (1, 'PLC'), (2, 'PLC')`,
	`INSERT INTO tags (gateway_id, code, alias) VALUES (1, '40001', 'cella1'), (1, '40002', 'cottura'), (1, '40003', 'abbattitore'), (2, '40001', 'rival')`,
	`INSERT INTO users (username, password_hash, full_name, role, org_id) VALUES
		('alice', '-', 'Alice Rossi', 'admin', 1), ('bob', '-', 'Bob Bianchi', 'user', 1), ('eve', '-', 'Eve Verdi', 'admin', 2)`,
}

// Password is every fixture user's password.
const Password = "Correct-Horse-1"

// Open makes the fixture, or skips the test without OPENEDGE_TEST_DSN.
func Open(t *testing.T, o Options) *sql.DB {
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
	schema := fmt.Sprintf("cmp_test_%d", time.Now().UnixNano())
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
	for _, q := range Base {
		if _, err = conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(Password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `UPDATE users SET password_hash = $1`, string(hash)); err != nil {
		t.Fatal(err)
	}
	for _, q := range o.Before {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// Twice: the migration must be idempotent.
	db.MigrateCompliance(ctx, conn)
	db.MigrateCompliance(ctx, conn)
	return conn
}

// Exec runs statements, failing the test on an error.
func Exec(t *testing.T, conn *sql.DB, qs ...string) {
	t.Helper()
	for _, q := range qs {
		if _, err := conn.ExecContext(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}
