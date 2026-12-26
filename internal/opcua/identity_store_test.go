package opcua

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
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
	if err := checkTrusted(db, 1, "CCCC"); err != nil {
		t.Fatalf("a look before the first connection: %v", err)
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
	if err := checkTrusted(db, 1, "BBBB"); !errors.Is(err, ErrServerCertificate) {
		t.Errorf("a look at a server that is not the trusted one: %v", err)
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

// With ENCRYPTION_KEY the client key is stored encrypted, read back, and a
// key stored in PEM before the key was set is encrypted on its next read.
func TestClientKeyEncryptedAtRest(t *testing.T) {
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
		`INSERT INTO gateways DEFAULT VALUES`, `INSERT INTO gateways DEFAULT VALUES`,
		`CREATE TABLE opcua_client_identities (
			gateway_id INTEGER PRIMARY KEY REFERENCES gateways(id) ON DELETE CASCADE,
			application_uri TEXT NOT NULL, cert_pem TEXT NOT NULL, key_pem TEXT NOT NULL,
			thumbprint TEXT NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
	} {
		if _, qerr := db.ExecContext(ctx, q); qerr != nil {
			t.Fatalf("%s: %v", q, qerr)
		}
	}
	stored := func(gw int) string {
		var k string
		_ = db.QueryRowContext(ctx, `SELECT key_pem FROM opcua_client_identities WHERE gateway_id = $1`, gw).Scan(&k)
		return k
	}

	// Gateway 2's key is made before a key is configured: PEM.
	t.Setenv("ENCRYPTION_KEY", "")
	plainID, _, err := LoadOrCreateIdentity(ctx, db, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored(2), "-----BEGIN") {
		t.Fatal("without a key the client key should be PEM")
	}

	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	first, _, err := LoadOrCreateIdentity(ctx, db, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored(1), "enc:") || strings.Contains(stored(1), "PRIVATE KEY") {
		t.Fatalf("the key was stored in clear: %.30s", stored(1))
	}
	again, _, err := LoadOrCreateIdentity(ctx, db, 1, nil)
	if err != nil || again.Thumbprint() != first.Thumbprint() || again.Key.N.Cmp(first.Key.N) != 0 {
		t.Fatalf("reading the encrypted key back: %v", err)
	}
	// Gateway 2, read now that a key is set, is encrypted in place.
	back, _, err := LoadOrCreateIdentity(ctx, db, 2, nil)
	if err != nil || back.Key.N.Cmp(plainID.Key.N) != 0 {
		t.Fatalf("reading the PEM key: %v", err)
	}
	if !strings.HasPrefix(stored(2), "enc:") {
		t.Error("a PEM key was not encrypted once a key was set")
	}

	// The wrong key cannot read it, and says why.
	t.Setenv("ENCRYPTION_KEY", "ffffffffffffffffffffffffffffffff")
	if _, _, err := LoadIdentity(ctx, db, 1); err == nil || !strings.Contains(err.Error(), "ENCRYPTION_KEY") {
		t.Errorf("wrong key: %v", err)
	}
}
