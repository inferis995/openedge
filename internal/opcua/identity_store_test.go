package opcua

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/lib/pq"
)

// Against a real Postgres (OPENEDGE_TEST_DSN, wiped): a gateway keeps one
// client certificate across restarts, so its server trusts it once.
func TestIdentityIsKeptPerGateway(t *testing.T) {
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, q := range []string{
		`DROP TABLE IF EXISTS opcua_client_identities, gateways CASCADE`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY)`,
		`INSERT INTO gateways DEFAULT VALUES`,
		`INSERT INTO gateways DEFAULT VALUES`,
		`CREATE TABLE opcua_client_identities (
			gateway_id INTEGER PRIMARY KEY REFERENCES gateways(id) ON DELETE CASCADE,
			application_uri TEXT NOT NULL, cert_pem TEXT NOT NULL, key_pem TEXT NOT NULL,
			thumbprint TEXT NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
	} {
		if _, qerr := db.ExecContext(ctx, q); qerr != nil {
			t.Fatalf("%s: %v", q, qerr)
		}
	}
	first, uri, err := LoadOrCreateIdentity(ctx, db, 1, []string{"plc.local"})
	if err != nil {
		t.Fatal(err)
	}
	again, uri2, err := LoadOrCreateIdentity(ctx, db, 1, []string{"plc.local"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Thumbprint() != again.Thumbprint() || uri != uri2 {
		t.Errorf("a second start made a new certificate: %s vs %s", first.Thumbprint(), again.Thumbprint())
	}
	other, _, err := LoadOrCreateIdentity(ctx, db, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if other.Thumbprint() == first.Thumbprint() {
		t.Error("two gateways share a certificate")
	}
}

// Trust on first use against Postgres: the first certificate is kept, a
// different one refused, and a reset lets the next one in.
func TestTrustOnFirstUseAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("OPENEDGE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPENEDGE_TEST_DSN not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, q := range []string{
		`DROP TABLE IF EXISTS opcua_server_trust, gateways CASCADE`,
		`CREATE TABLE gateways (id SERIAL PRIMARY KEY)`,
		`INSERT INTO gateways DEFAULT VALUES`,
		`CREATE TABLE opcua_server_trust (gateway_id INTEGER PRIMARY KEY REFERENCES gateways(id) ON DELETE CASCADE,
			thumbprint TEXT NOT NULL, trusted_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
	} {
		if _, qerr := db.ExecContext(ctx, q); qerr != nil {
			t.Fatalf("%s: %v", q, qerr)
		}
	}
	trust := TrustOnFirstUse(db, 1)
	if err := trust("AAAA"); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := trust("AAAA"); err != nil {
		t.Fatalf("same again: %v", err)
	}
	if err := trust("BBBB"); err == nil {
		t.Fatal("a changed certificate was trusted")
	}
	if thumb, _, _ := TrustedServer(ctx, db, 1); thumb != "AAAA" {
		t.Errorf("trusted %q", thumb)
	}
	if err := ResetServerTrust(ctx, db, 1); err != nil {
		t.Fatal(err)
	}
	if err := trust("BBBB"); err != nil {
		t.Fatalf("after reset: %v", err)
	}
}
