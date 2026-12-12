package opcua

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // the OPC UA thumbprint is defined as SHA-1
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"
)

// Security of the connection to an OPC UA server.
//
// The configuration had SecurityMode and SecurityPolicy, but nothing set them
// and nothing read them into the session: every connection was None/None, a
// username was sent without the token's PolicyID (most servers refuse that),
// and "Certificate" authentication logged in anonymously. A server that
// requires signing, encryption or a user could not be reached at all.

// Security modes the configuration accepts. Auto picks the most secure
// endpoint the server offers for the chosen authentication.
const (
	ModeNone           = "None"
	ModeSign           = "Sign"
	ModeSignAndEncrypt = "SignAndEncrypt"
	ModeAuto           = "Auto"
)

// Identity is the client's application instance certificate: what a server
// is told to trust. It signs and encrypts the secure channel, and is the user
// identity in Certificate authentication.
type Identity struct {
	CertDER []byte
	Key     *rsa.PrivateKey
}

// Thumbprint is the certificate's SHA-1 thumbprint, as OPC UA servers show it
// in their trust lists.
func (id *Identity) Thumbprint() string {
	if id == nil || len(id.CertDER) == 0 {
		return ""
	}
	sum := sha1.Sum(id.CertDER) //nolint:gosec // see the import
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// CertPEM is the certificate in PEM, to import into the server's trust list.
func (id *Identity) CertPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: id.CertDER})
}

// KeyPEM is the private key in PEM (PKCS#1).
func (id *Identity) KeyPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(id.Key)})
}

// ApplicationURI is the URI an identity's certificate carries; the client
// announces the same one in its session, as the specification requires.
func ApplicationURI(name string) string {
	return "urn:openedge:" + strings.ReplaceAll(strings.TrimSpace(name), " ", "-") + ":opcua-client"
}

// GenerateIdentity makes a self-signed application instance certificate
// valid for ten years: RSA 2048, the application URI and host names in the
// subject alternative name, the key usages OPC UA requires.
func GenerateIdentity(appURI string, hosts []string) (*Identity, error) {
	return generateIdentity(appURI, hosts, "OpenEdge OPC UA client")
}

func generateIdentity(appURI string, hosts []string, commonName string) (*Identity, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	uri, err := url.Parse(appURI)
	if err != nil {
		return nil, err
	}
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: commonName, Organization: []string{"OpenEdge"}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageContentCommitment |
			x509.KeyUsageKeyEncipherment | x509.KeyUsageDataEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		URIs:                  []*url.URL{uri},
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else if h != "" {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	return &Identity{CertDER: der, Key: key}, nil
}

// ParseIdentityPEM reads a certificate and an RSA key in PEM (key PKCS#1 or
// PKCS#8).
func ParseIdentityPEM(certPEM, keyPEM []byte) (*Identity, error) {
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("client certificate: %w", err)
	}
	key, ok := pair.PrivateKey.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("client certificate: the key must be RSA")
	}
	return &Identity{CertDER: pair.Certificate[0], Key: key}, nil
}

// LoadIdentityFiles reads an identity from PEM files.
func LoadIdentityFiles(certFile, keyFile string) (*Identity, error) {
	certPEM, err := os.ReadFile(certFile) //nolint:gosec // a path the administrator configured
	if err != nil {
		return nil, err
	}
	keyPEM, err := os.ReadFile(keyFile) //nolint:gosec // a path the administrator configured
	if err != nil {
		return nil, err
	}
	return ParseIdentityPEM(certPEM, keyPEM)
}

// tokenType is the user identity token for an authentication mode.
func tokenType(authMode string) ua.UserTokenType {
	switch authMode {
	case "Username":
		return ua.UserTokenTypeUserName
	case "Certificate":
		return ua.UserTokenTypeCertificate
	}
	return ua.UserTokenTypeAnonymous
}

// offersToken reports whether an endpoint accepts that kind of user.
func offersToken(ep *ua.EndpointDescription, t ua.UserTokenType) bool {
	for _, tok := range ep.UserIdentityTokens {
		if tok.TokenType == t {
			return true
		}
	}
	return false
}

// securityMode reads a configured mode; "" is None.
func securityMode(mode string) (ua.MessageSecurityMode, error) {
	switch mode {
	case "", ModeNone:
		return ua.MessageSecurityModeNone, nil
	case ModeSign:
		return ua.MessageSecurityModeSign, nil
	case ModeSignAndEncrypt:
		return ua.MessageSecurityModeSignAndEncrypt, nil
	case ModeAuto:
		return ua.MessageSecurityModeInvalid, nil
	}
	return ua.MessageSecurityModeInvalid, fmt.Errorf("unknown security mode %q (None, Sign, SignAndEncrypt, Auto)", mode)
}

// chooseEndpoint picks the server endpoint to use: the one with the
// configured mode and policy (policy "" or "Auto": the most secure with that
// mode), or with Auto the most secure endpoint overall. It must accept the
// authentication in use.
func chooseEndpoint(endpoints []*ua.EndpointDescription, mode, policy, authMode string) (*ua.EndpointDescription, error) {
	m, err := securityMode(mode)
	if err != nil {
		return nil, err
	}
	want := tokenType(authMode)
	if policy == "Auto" {
		policy = ""
	}
	if m == ua.MessageSecurityModeNone {
		policy = "None"
	}
	wantPolicy := ""
	if policy != "" {
		wantPolicy = ua.FormatSecurityPolicyURI(policy)
	}
	var best *ua.EndpointDescription
	for _, ep := range endpoints {
		if m != ua.MessageSecurityModeInvalid && ep.SecurityMode != m {
			continue
		}
		if wantPolicy != "" && ep.SecurityPolicyURI != wantPolicy {
			continue
		}
		if !offersToken(ep, want) {
			continue
		}
		if best == nil || ep.SecurityLevel > best.SecurityLevel {
			best = ep
		}
	}
	if best == nil {
		var offered []string
		for _, ep := range endpoints {
			offered = append(offered, fmt.Sprintf("%s/%s", ep.SecurityMode, strings.TrimPrefix(ep.SecurityPolicyURI, "http://opcfoundation.org/UA/SecurityPolicy#")))
		}
		return nil, fmt.Errorf("the server offers no endpoint with security %s/%s accepting %s login (it offers: %s)",
			orDefault(mode, ModeNone), orDefault(policy, "any"), orDefault(authMode, "Anonymous"), strings.Join(offered, ", "))
	}
	return best, nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// sessionOptions are the client options for the chosen endpoint: the
// identity (needed for a signed or encrypted channel and for certificate
// login), the user, and the endpoint's security with the token's PolicyID.
func sessionOptions(cfg *Config, ep *ua.EndpointDescription) ([]opcua.Option, error) {
	opts := []opcua.Option{opcua.RequestTimeout(cfg.Timeout)}
	t := tokenType(cfg.AuthMode)
	needIdentity := ep.SecurityMode != ua.MessageSecurityModeNone || t == ua.UserTokenTypeCertificate
	if needIdentity {
		if cfg.Identity == nil {
			return nil, fmt.Errorf("security %s needs a client certificate, and none is configured", ep.SecurityMode)
		}
		opts = append(opts,
			opcua.Certificate(cfg.Identity.CertDER),
			opcua.PrivateKey(cfg.Identity.Key),
		)
		if cfg.ApplicationURI != "" {
			opts = append(opts, opcua.ApplicationURI(cfg.ApplicationURI))
		}
	}
	switch t {
	case ua.UserTokenTypeUserName:
		opts = append(opts, opcua.AuthUsername(cfg.Username, cfg.Password))
	case ua.UserTokenTypeCertificate:
		opts = append(opts, opcua.AuthCertificate(cfg.Identity.CertDER), opcua.AuthPrivateKey(cfg.Identity.Key))
	default:
		opts = append(opts, opcua.AuthAnonymous())
	}
	// After the user: it fills in the token's PolicyID from the endpoint.
	opts = append(opts, opcua.SecurityFromEndpoint(ep, t))
	return opts, nil
}

// ErrServerCertificate: the server presented a certificate other than the
// one this gateway trusts.
var ErrServerCertificate = errors.New("OPC UA server certificate not trusted")

// CertThumbprint is a DER certificate's SHA-1 thumbprint in upper-case hex.
func CertThumbprint(der []byte) string {
	if len(der) == 0 {
		return ""
	}
	sum := sha1.Sum(der) //nolint:gosec // the OPC UA thumbprint is defined as SHA-1
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// normalizeThumbprint drops separators and case: "ab:cd ef" is "ABCDEF".
func normalizeThumbprint(s string) string {
	return strings.ToUpper(strings.NewReplacer(":", "", " ", "", "-", "").Replace(strings.TrimSpace(s)))
}

// CheckServerCertificate refuses a signed or encrypted channel to a server
// whose certificate is not the trusted one.
//
// The endpoint list — server certificate included — comes from an
// unauthenticated GetEndpoints call, and the channel is then secured with
// whatever certificate it named: a machine answering in the server's place
// with its own certificate would get an encrypted session and the
// gateway's password. A pinned thumbprint (ServerThumbprint), or the one
// trusted on first use (TrustServer), closes that. None/None has nothing to
// pin.
func CheckServerCertificate(cfg *Config, ep *ua.EndpointDescription) error {
	if ep.SecurityMode == ua.MessageSecurityModeNone {
		return nil
	}
	got := CertThumbprint(ep.ServerCertificate)
	if got == "" {
		return fmt.Errorf("%w: the endpoint carries no certificate", ErrServerCertificate)
	}
	if want := normalizeThumbprint(cfg.ServerThumbprint); want != "" {
		if want != got {
			return fmt.Errorf("%w: it is %s, the gateway expects %s", ErrServerCertificate, got, want)
		}
		return nil
	}
	if cfg.TrustServer != nil {
		return cfg.TrustServer(got)
	}
	return nil
}
