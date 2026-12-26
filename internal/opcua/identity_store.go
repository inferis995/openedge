package opcua

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
)

// The client certificate a gateway presents to its OPC UA server is kept in
// the database (opcua_client_identities, see internal/db), one per gateway:
// a driver runs in a container with no volume, and a certificate regenerated
// on every start is one the server's administrator must trust again each
// time. Its private key is stored like the gateway's other secrets, encrypted
// with the gateway's key (crypto.DriverKey).

// LoadOrCreateIdentity returns the gateway's client certificate, making and
// storing one the first time. hosts go into the certificate's alternative
// names.
func LoadOrCreateIdentity(ctx context.Context, db *sql.DB, gatewayID int, hosts []string) (*Identity, string, error) {
	id, uri, err := LoadIdentity(ctx, db, gatewayID)
	if err == nil {
		return id, uri, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, "", err
	}
	uri = ApplicationURI("gateway-" + strconv.Itoa(gatewayID))
	id, err = GenerateIdentity(uri, hosts)
	if err != nil {
		return nil, "", err
	}
	sealed, err := crypto.SealWith(crypto.DriverKey(gatewayID), string(id.KeyPEM()))
	if err != nil {
		return nil, "", fmt.Errorf("the client certificate's key: %w", err)
	}
	// ON CONFLICT: the driver and the API may create it at the same moment;
	// whoever stored first wins and both read that one back.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO opcua_client_identities (gateway_id, application_uri, cert_pem, key_pem, thumbprint)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (gateway_id) DO NOTHING`,
		gatewayID, uri, string(id.CertPEM()), sealed, id.Thumbprint()); err != nil {
		return nil, "", fmt.Errorf("storing the client certificate: %w", err)
	}
	return LoadIdentity(ctx, db, gatewayID)
}

// LoadIdentity reads a gateway's stored client certificate; sql.ErrNoRows
// when it has none yet.
func LoadIdentity(ctx context.Context, db *sql.DB, gatewayID int) (*Identity, string, error) {
	var uri, certPEM, keyPEM string
	err := db.QueryRowContext(ctx, `
		SELECT application_uri, cert_pem, key_pem FROM opcua_client_identities WHERE gateway_id = $1`,
		gatewayID).Scan(&uri, &certPEM, &keyPEM)
	if err != nil {
		return nil, "", err
	}
	key := crypto.DriverKey(gatewayID)
	plain, err := crypto.OpenWith(key, keyPEM)
	if err != nil {
		return nil, "", fmt.Errorf("the key of the OPC UA client certificate cannot be read (%w): delete the row of the gateway "+
			"in opcua_client_identities for a new certificate, which the server has to trust", err)
	}
	id, err := ParseIdentityPEM([]byte(certPEM), []byte(plain))
	if err != nil {
		return nil, "", err
	}
	// Stored while there was no ENCRYPTION_KEY.
	if key != "" && !crypto.Sealed(keyPEM) {
		sealed, serr := crypto.SealWith(key, plain)
		if serr == nil {
			_, serr = db.ExecContext(ctx, `UPDATE opcua_client_identities SET key_pem = $2 WHERE gateway_id = $1 AND key_pem = $3`, gatewayID, sealed, keyPEM)
		}
		if serr != nil {
			log.Printf("[OPC-UA] gateway %d: could not encrypt the stored client key: %v", gatewayID, serr)
		}
	}
	return id, uri, nil
}

// Open is Connect for a gateway's driver: with its client certificate, and the
// server certificate it trusts, which is the first one it sees.
func Open(ctx context.Context, db *sql.DB, gatewayID int, cfg *Config) (*Client, error) {
	return open(ctx, db, gatewayID, cfg, TrustOnFirstUse(db, gatewayID))
}

// Look is Open for who only looks (the browse, the connection test): it goes
// through the same checks, so that what works in one works in the other, but
// the server it finds does not become the one the gateway trusts.
func Look(ctx context.Context, db *sql.DB, gatewayID int, cfg *Config) (*Client, error) {
	return open(ctx, db, gatewayID, cfg, func(thumbprint string) error { return checkTrusted(db, gatewayID, thumbprint) })
}

func open(ctx context.Context, db *sql.DB, gatewayID int, cfg *Config, trust func(thumbprint string) error) (*Client, error) {
	if cfg.NeedsIdentity() && cfg.CertFile == "" {
		var err error
		cfg.Identity, cfg.ApplicationURI, err = LoadOrCreateIdentity(ctx, db, gatewayID, []string{EndpointHost(cfg.Endpoint), "localhost"})
		if err != nil {
			return nil, fmt.Errorf("the gateway's client certificate: %w", err)
		}
	}
	cfg.TrustServer = trust
	return Connect(ctx, cfg)
}

// TrustOnFirstUse is a TrustServer for a gateway: the first server
// certificate it sees is stored (opcua_server_trust) and trusted; a
// different one later is refused until an administrator resets the trust
// (ResetServerTrust), which is what a renewed server certificate needs.
func TrustOnFirstUse(db *sql.DB, gatewayID int) func(thumbprint string) error {
	return func(thumbprint string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := db.ExecContext(ctx, `
			INSERT INTO opcua_server_trust (gateway_id, thumbprint) VALUES ($1, $2)
			ON CONFLICT (gateway_id) DO NOTHING`, gatewayID, thumbprint); err != nil {
			return fmt.Errorf("storing the server certificate: %w", err)
		}
		return checkTrusted(db, gatewayID, thumbprint)
	}
}

// checkTrusted refuses a server certificate that is not the one the gateway
// trusts, when it trusts one already.
func checkTrusted(db *sql.DB, gatewayID int, thumbprint string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	trusted, _, err := TrustedServer(ctx, db, gatewayID)
	if err != nil {
		return fmt.Errorf("reading the trusted server certificate: %w", err)
	}
	if trusted != "" && trusted != thumbprint {
		return fmt.Errorf("%w: it is now %s, the gateway trusted %s — if the server's certificate was "+
			"renewed, reset the trust (gateway > OPC UA security, or openedge gateways opcua-trust-reset)",
			ErrServerCertificate, thumbprint, trusted)
	}
	return nil
}

// TrustedServer is the server certificate a gateway trusts, "" when none yet.
func TrustedServer(ctx context.Context, db *sql.DB, gatewayID int) (string, time.Time, error) {
	var thumb string
	var since time.Time
	err := db.QueryRowContext(ctx, `SELECT thumbprint, trusted_at FROM opcua_server_trust WHERE gateway_id = $1`,
		gatewayID).Scan(&thumb, &since)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, nil
	}
	return thumb, since, err
}

// ResetServerTrust forgets a gateway's trusted server certificate: the next
// connection trusts the one the server then presents.
func ResetServerTrust(ctx context.Context, db *sql.DB, gatewayID int) error {
	_, err := db.ExecContext(ctx, `DELETE FROM opcua_server_trust WHERE gateway_id = $1`, gatewayID)
	return err
}
