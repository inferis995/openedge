package opcua

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/uacp"
)

// Config is how a gateway connects to its server.
type Config struct {
	Endpoint string // opc.tcp://192.168.1.10:4840
	// Poll reads the values at the tags' rate, instead of having the server say
	// when they change.
	Poll bool
	// Timeout is how long an answer can take.
	Timeout time.Duration
	// SecurityMode: None, Sign, SignAndEncrypt or Auto (the most secure the
	// server offers). SecurityPolicy: e.g. Basic256Sha256,
	// Aes128_Sha256_RsaOaep; "" or Auto for the most secure with that mode.
	SecurityMode   string
	SecurityPolicy string
	AuthMode       string // Anonymous, Username, Certificate
	Username       string
	Password       string
	// Cert and Key are a client certificate the administrator supplies, in PEM.
	// Otherwise Identity, the one the driver keeps for its gateway, is used.
	Cert     string
	Key      string
	Identity *Identity
	// ApplicationURI must match the URI in the certificate.
	ApplicationURI string
	// The server's certificate, for a signed or encrypted channel:
	// ServerThumbprint pins it (SHA-1, as servers show it); otherwise
	// TrustServer, when set, decides (the driver trusts the first one it
	// sees and refuses a different one later). See CheckServerCertificate.
	ServerThumbprint string
	TrustServer      func(thumbprint string) error
	// SessionName is how the server's diagnostics call this client.
	SessionName string
	// Dialer opens the TCP connections; nil is an ordinary one.
	Dialer *net.Dialer
}

var policies = []string{"Auto", "None", "Basic256Sha256", "Aes128_Sha256_RsaOaep", "Aes256_Sha256_RsaPss", "Basic256", "Basic128Rsa15"}

// ParseConfig reads a gateway's connection_config: the same for the driver and
// for the API's browse and test, so all of them connect the same way.
func ParseConfig(m map[string]interface{}) (Config, error) {
	str := func(k string) string {
		v, _ := m[k].(string)
		return strings.TrimSpace(v)
	}
	c := Config{
		SecurityMode: orDefault(str("security_mode"), ModeNone), SecurityPolicy: orDefault(str("security_policy"), "Auto"),
		AuthMode: orDefault(str("auth_mode"), "Anonymous"), Username: str("username"),
		Cert: str("tls_cert"), Key: str("tls_private_key"), ServerThumbprint: str("server_thumbprint"), Timeout: 5 * time.Second,
	}
	c.Password, _ = m["password"].(string)
	var err error
	if c.Endpoint, err = parseEndpoint(str("endpoint")); err != nil {
		return c, err
	}
	switch mode := str("mode"); mode {
	case "", "subscribe":
	case "poll":
		c.Poll = true
	default:
		return c, fmt.Errorf("mode must be subscribe or poll, not %q", mode)
	}
	if _, err := securityMode(c.SecurityMode); err != nil {
		return c, fmt.Errorf("security_mode must be None, Sign, SignAndEncrypt or Auto, not %q", c.SecurityMode)
	}
	if !slices.Contains(policies, c.SecurityPolicy) {
		return c, fmt.Errorf("security_policy must be one of %s, not %q", strings.Join(policies, ", "), c.SecurityPolicy)
	}
	switch c.AuthMode {
	case "Anonymous":
	case "Username":
		if c.Username == "" {
			return c, fmt.Errorf("auth_mode Username needs a username")
		}
	case "Certificate":
	default:
		return c, fmt.Errorf("auth_mode must be Anonymous, Username or Certificate, not %q", c.AuthMode)
	}
	if err := c.checkCertificate(); err != nil {
		return c, err
	}
	if t := normalizeThumbprint(c.ServerThumbprint); t != "" && (len(t) != 40 || strings.Trim(t, "0123456789ABCDEF") != "") {
		return c, fmt.Errorf("server_thumbprint must be the 40 hexadecimal digits of the server certificate's SHA-1 thumbprint, not %q", c.ServerThumbprint)
	}
	if v := m["timeout_ms"]; v != nil && v != "" {
		n, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(v)))
		if err != nil || n < 100 || n > 60000 {
			return c, fmt.Errorf("timeout_ms must be a number from 100 to 60000, not %v", v)
		}
		c.Timeout = time.Duration(n) * time.Millisecond
	}
	return c, nil
}

func (c *Config) checkCertificate() error {
	switch {
	case c.Cert == "" && c.Key == "":
		return nil
	case c.Cert == "" || c.Key == "":
		return errors.New("a client certificate of your own needs both tls_cert and tls_private_key")
	}
	if _, err := ParseIdentityPEM([]byte(c.Cert), []byte(c.Key)); err != nil {
		return fmt.Errorf("tls_cert and tls_private_key: %w", err)
	}
	return nil
}

func parseEndpoint(s string) (string, error) {
	const example = "opc.tcp://192.168.1.10:4840"
	if s == "" {
		return "", fmt.Errorf("the server's address is missing (endpoint), as %s", example)
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "opc.tcp" || u.Hostname() == "" {
		return "", fmt.Errorf("endpoint must be the server's address as %s, not %q", example, s)
	}
	if u.User != nil {
		return "", fmt.Errorf("endpoint is only the server's address, as %s: the user and the password have their own fields", example)
	}
	if p := u.Port(); p == "" {
		u.Host = net.JoinHostPort(u.Hostname(), "4840")
	} else if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("endpoint: the port must be a number from 1 to 65535, not %s", p)
	}
	return u.String(), nil
}

// NeedsIdentity reports whether a configuration needs a client certificate.
// Auto may pick a secure endpoint, so it does too.
func (cfg *Config) NeedsIdentity() bool {
	return (cfg.SecurityMode != "" && cfg.SecurityMode != ModeNone) || cfg.AuthMode == "Certificate"
}

// EndpointHost is the host of an opc.tcp:// endpoint, for the certificate.
func EndpointHost(endpoint string) string {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// dialOptions are the options every connection of the client is made with.
func (cfg *Config) dialOptions() []opcua.Option {
	if cfg.Dialer == nil {
		return nil
	}
	return []opcua.Option{opcua.Dialer(&uacp.Dialer{Dialer: cfg.Dialer, ClientACK: uacp.DefaultClientACK})}
}
