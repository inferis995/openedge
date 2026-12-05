package opcua

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
)

// The client certificate a gateway presents to its OPC UA server is kept in
// the database (opcua_client_identities, see internal/db), one per gateway:
// a driver runs in a container with no volume, and a certificate regenerated
// on every start is one the server's administrator must trust again each
// time. The key is stored like the gateway's other connection secrets.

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
	// ON CONFLICT: the driver and the API may create it at the same moment;
	// whoever stored first wins and both read that one back.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO opcua_client_identities (gateway_id, application_uri, cert_pem, key_pem, thumbprint)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (gateway_id) DO NOTHING`,
		gatewayID, uri, string(id.CertPEM()), sealKey(id.KeyPEM()), id.Thumbprint()); err != nil {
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
	plain, sealed, err := openKey(keyPEM)
	if err != nil {
		return nil, "", err
	}
	id, err := ParseIdentityPEM([]byte(certPEM), plain)
	if err != nil {
		return nil, "", err
	}
	// A key stored before ENCRYPTION_KEY was set is sealed now.
	if !sealed && crypto.KeyConfigured() {
		if _, uerr := db.ExecContext(ctx, `UPDATE opcua_client_identities SET key_pem = $2 WHERE gateway_id = $1`,
			gatewayID, sealKey(plain)); uerr != nil {
			log.Printf("[OPC-UA] gateway %d: could not encrypt the stored client key: %v", gatewayID, uerr)
		}
	}
	return id, uri, nil
}

// The client key is kept encrypted with ENCRYPTION_KEY (AES-256-GCM,
// internal/crypto) when one is configured, as "enc:" + ciphertext; without
// one it stays in PEM, as the gateways' other connection secrets do.
const sealedPrefix = "enc:"

func sealKey(keyPEM []byte) string {
	if !crypto.KeyConfigured() {
		return string(keyPEM)
	}
	enc, err := crypto.Encrypt(string(keyPEM))
	if err != nil {
		log.Printf("[OPC-UA] could not encrypt the client key, storing it in PEM: %v", err)
		return string(keyPEM)
	}
	return sealedPrefix + enc
}

// openKey reads a stored key: decrypted when sealed (and says so).
func openKey(stored string) ([]byte, bool, error) {
	if !strings.HasPrefix(stored, sealedPrefix) {
		return []byte(stored), false, nil
	}
	ciphertext := strings.TrimPrefix(stored, sealedPrefix)
	plain, err := crypto.Decrypt(ciphertext)
	// Decrypt falls open, returning its input, for legacy plaintext settings;
	// a value with the prefix was encrypted, so getting it back is a failure.
	if err == nil && plain == ciphertext {
		err = errors.New("wrong or missing key")
	}
	if err != nil {
		return nil, true, fmt.Errorf("the OPC UA client key is encrypted and cannot be read "+
			"(is this process given the same ENCRYPTION_KEY?): %w", err)
	}
	return []byte(plain), true, nil
}

// ConfigFromConnection reads an OPC UA gateway's connection_config: the same
// for the driver and for the API's browse, so both connect the same way.
func ConfigFromConnection(cc map[string]interface{}) Config {
	str := func(k string) string {
		v, _ := cc[k].(string)
		return strings.TrimSpace(v)
	}
	cfg := Config{
		ServerThumbprint: str("server_thumbprint"),
		Endpoint:         str("endpoint"),
		SecurityMode:     str("security_mode"),
		SecurityPolicy:   str("security_policy"),
		AuthMode:         str("auth_mode"),
		Username:         str("username"),
		Password:         str("password"),
		CertFile:         str("cert_file"),
		KeyFile:          str("key_file"),
		Timeout:          10 * time.Second,
	}
	if cfg.AuthMode == "" {
		cfg.AuthMode = "Anonymous"
	}
	if cfg.SecurityMode == "" {
		cfg.SecurityMode = ModeNone
	}
	return cfg
}

// NeedsIdentity reports whether a configuration needs a client certificate.
// Auto may pick a secure endpoint, so it does too.
func (cfg *Config) NeedsIdentity() bool {
	return (cfg.SecurityMode != "" && cfg.SecurityMode != ModeNone) || cfg.AuthMode == "Certificate"
}

// EndpointHost is the host of an opc.tcp:// endpoint, for the certificate.
func EndpointHost(endpoint string) string {
	h := strings.TrimPrefix(endpoint, "opc.tcp://")
	if i := strings.IndexAny(h, ":/"); i >= 0 {
		h = h[:i]
	}
	return h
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
		var trusted string
		if err := db.QueryRowContext(ctx, `SELECT thumbprint FROM opcua_server_trust WHERE gateway_id = $1`,
			gatewayID).Scan(&trusted); err != nil {
			return fmt.Errorf("reading the trusted server certificate: %w", err)
		}
		if trusted != thumbprint {
			return fmt.Errorf("%w: it is now %s, the gateway trusted %s — if the server's certificate was "+
				"renewed, reset the trust (gateway > OPC UA security, or openedge gateways opcua-trust-reset)",
				ErrServerCertificate, thumbprint, trusted)
		}
		return nil
	}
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
