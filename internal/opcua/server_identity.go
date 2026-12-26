package opcua

import (
	"context"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
)

// The other side: OpenEdge as an OPC UA server (internal/opcuaserver,
// docs/modules/PROTOCOL_SERVERS.md). Each organization's endpoint has its
// own application instance certificate, kept like the gateways' client
// certificates (opcua_server_identities, the key sealed with
// ENCRYPTION_KEY), and its own trust list of client certificates
// (opcua_server_client_certs).

// ServerApplicationURI is the application URI of an organization's server.
func ServerApplicationURI(orgID int) string {
	return "urn:openedge:org-" + strconv.Itoa(orgID) + ":opcua-server"
}

// GenerateServerIdentity makes a server's application instance certificate.
func GenerateServerIdentity(appURI string, hosts []string) (*Identity, error) {
	return generateIdentity(appURI, hosts, "OpenEdge OPC UA server")
}

// LoadOrCreateServerIdentity returns the organization's server certificate,
// making and storing one the first time; hosts go into it.
func LoadOrCreateServerIdentity(ctx context.Context, db *sql.DB, orgID int, hosts []string) (*Identity, error) {
	id, err := LoadServerIdentity(ctx, db, orgID)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	uri := ServerApplicationURI(orgID)
	id, err = GenerateServerIdentity(uri, hosts)
	if err != nil {
		return nil, err
	}
	key, err := crypto.Seal(string(id.KeyPEM()))
	if err != nil {
		return nil, fmt.Errorf("the server certificate's key: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO opcua_server_identities (org_id, application_uri, cert_pem, key_pem, thumbprint)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (org_id) DO NOTHING`,
		orgID, uri, string(id.CertPEM()), key, id.Thumbprint()); err != nil {
		return nil, fmt.Errorf("storing the server certificate: %w", err)
	}
	return LoadServerIdentity(ctx, db, orgID)
}

// LoadServerIdentity reads the organization's server certificate;
// sql.ErrNoRows when it has none yet.
func LoadServerIdentity(ctx context.Context, db *sql.DB, orgID int) (*Identity, error) {
	var certPEM, keyPEM string
	if err := db.QueryRowContext(ctx, `SELECT cert_pem, key_pem FROM opcua_server_identities WHERE org_id = $1`,
		orgID).Scan(&certPEM, &keyPEM); err != nil {
		return nil, err
	}
	plain, err := crypto.Open(keyPEM)
	if err != nil {
		return nil, fmt.Errorf("the key of the OPC UA server's certificate cannot be read, have a new one made: %w", err)
	}
	return ParseIdentityPEM([]byte(certPEM), []byte(plain))
}

// ServerCertificate is the organization's server certificate in PEM and its
// thumbprint, for the clients' administrators; "" when none was made yet.
func ServerCertificate(ctx context.Context, db *sql.DB, orgID int) (certPEM, thumbprint string, err error) {
	err = db.QueryRowContext(ctx, `SELECT cert_pem, thumbprint FROM opcua_server_identities WHERE org_id = $1`,
		orgID).Scan(&certPEM, &thumbprint)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return certPEM, thumbprint, err
}

// ResetServerIdentity forgets the organization's server certificate: the
// next start makes a new one (new host names, a key to replace). Every
// client must trust the new one.
func ResetServerIdentity(ctx context.Context, db *sql.DB, orgID int) error {
	_, err := db.ExecContext(ctx, `DELETE FROM opcua_server_identities WHERE org_id = $1`, orgID)
	return err
}

// ErrClientUntrusted: the client's certificate is not on the trust list.
var ErrClientUntrusted = errors.New("OPC UA client certificate not trusted")

// CheckClientCertificate decides on a certificate a client presented to the
// organization's server: trusted passes; rejected, or one never seen, is
// refused, and one never seen is kept as pending for an administrator.
func CheckClientCertificate(ctx context.Context, db *sql.DB, orgID int, der []byte) error {
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrClientUntrusted, err)
	}
	now := time.Now()
	if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
		return fmt.Errorf("%w: certificate outside its validity", ErrClientUntrusted)
	}
	tp := CertThumbprint(der)
	var status string
	err = db.QueryRowContext(ctx, `
		INSERT INTO opcua_server_client_certs (org_id, thumbprint, cert_pem, subject)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (org_id, thumbprint) DO UPDATE SET last_seen = NOW()
		RETURNING status`,
		orgID, tp, string((&Identity{CertDER: der}).CertPEM()), cert.Subject.String()).Scan(&status)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrClientUntrusted, err)
	}
	if status != "trusted" {
		return fmt.Errorf("%w: %s is %s", ErrClientUntrusted, tp, status)
	}
	return nil
}
