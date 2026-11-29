package opcua

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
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
		gatewayID, uri, string(id.CertPEM()), string(id.KeyPEM()), id.Thumbprint()); err != nil {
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
	id, err := ParseIdentityPEM([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		return nil, "", err
	}
	return id, uri, nil
}

// ConfigFromConnection reads an OPC UA gateway's connection_config: the same
// for the driver and for the API's browse, so both connect the same way.
func ConfigFromConnection(cc map[string]interface{}) Config {
	str := func(k string) string {
		v, _ := cc[k].(string)
		return strings.TrimSpace(v)
	}
	cfg := Config{
		Endpoint:       str("endpoint"),
		SecurityMode:   str("security_mode"),
		SecurityPolicy: str("security_policy"),
		AuthMode:       str("auth_mode"),
		Username:       str("username"),
		Password:       str("password"),
		CertFile:       str("cert_file"),
		KeyFile:        str("key_file"),
		Timeout:        10 * time.Second,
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
