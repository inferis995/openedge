// Package snmp speaks SNMP v1, v2c and v3 with an agent (a UPS, a PDU, a
// switch, a panel): it reads and writes its objects, walks its tables, and
// makes alarms of the traps it sends.
package snmp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
)

// GatewayConfig is how to reach an agent, and which of its traps to take.
type GatewayConfig struct {
	Host    string
	Port    int
	Version gosnmp.SnmpVersion
	// The communities are of v1 and v2c, the user of v3.
	Community      string
	WriteCommunity string
	Username       string
	SecurityLevel  gosnmp.SnmpV3MsgFlags
	AuthProtocol   gosnmp.SnmpV3AuthProtocol
	AuthPassphrase string
	PrivProtocol   gosnmp.SnmpV3PrivProtocol
	PrivPassphrase string
	ContextName    string

	Timeout        time.Duration
	Retries        int
	MaxOids        int
	MaxRepetitions uint32
	WritesEnabled  bool

	// TrapPort is 0 when no trap is received.
	TrapPort int
	// TrapCommunity is what a v1 or v2c trap must carry, "" when none is taken.
	TrapCommunity string
	TrapSources   []string
	TrapRules     []TrapRule
}

var (
	authProtocols = map[string]gosnmp.SnmpV3AuthProtocol{"": gosnmp.SHA, "MD5": gosnmp.MD5, "SHA": gosnmp.SHA, "SHA1": gosnmp.SHA,
		"SHA224": gosnmp.SHA224, "SHA256": gosnmp.SHA256, "SHA384": gosnmp.SHA384, "SHA512": gosnmp.SHA512}
	privProtocols = map[string]gosnmp.SnmpV3PrivProtocol{"": gosnmp.AES, "DES": gosnmp.DES, "AES": gosnmp.AES, "AES128": gosnmp.AES,
		"AES192": gosnmp.AES192, "AES256": gosnmp.AES256, "AES192C": gosnmp.AES192C, "AES256C": gosnmp.AES256C}
	levels = map[string]gosnmp.SnmpV3MsgFlags{"noauthnopriv": gosnmp.NoAuthNoPriv, "authnopriv": gosnmp.AuthNoPriv, "authpriv": gosnmp.AuthPriv}
)

// ParseGatewayConfig reads a gateway's connection_config.
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	r := connconfig.Reader{Map: m}
	text := func(key string) string { return strings.TrimSpace(r.Text(key)) }
	c := GatewayConfig{Host: text("host"), Port: r.Number("port", 161, 1, 65535), Version: gosnmp.Version2c,
		Timeout: time.Duration(r.Number("timeout_ms", 2000, 100, 30000)) * time.Millisecond, Retries: r.Number("retries", 1, 0, 5),
		MaxOids: r.Number("max_oids", 30, 1, 100), MaxRepetitions: uint32(r.Number("max_repetitions", 20, 1, 100)),
		WritesEnabled: r.Flag("writes_enabled"), TrapPort: r.Number("trap_port", 0, 0, 65535), TrapCommunity: text("trap_community")}
	if r.Err != nil {
		return c, r.Err
	}
	if c.Host == "" || strings.ContainsAny(c.Host, " /") {
		return c, errors.New("the agent's address is missing (host), as 192.168.1.40")
	}
	var err error
	if v := m["version"]; v != nil && v != "" {
		c.Version, err = parseVersion(fmt.Sprint(v))
	}
	if err != nil {
		return c, err
	}
	if c.Version == gosnmp.Version3 {
		err = c.parseUser(m)
	} else {
		c.Community = first(text("community"), "public")
		c.WriteCommunity = first(text("write_community"), c.Community)
		c.TrapCommunity = first(c.TrapCommunity, c.Community)
	}
	if err = errors.Join(err, r.Err); err != nil {
		return c, err
	}
	err = c.parseTraps(m)
	return c, err
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func parseVersion(s string) (gosnmp.SnmpVersion, error) {
	switch strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "v") {
	case "1":
		return gosnmp.Version1, nil
	case "2", "2c":
		return gosnmp.Version2c, nil
	case "3":
		return gosnmp.Version3, nil
	}
	return 0, fmt.Errorf("version is 1, 2c or 3, not %q", s)
}

func (c *GatewayConfig) parseUser(m map[string]interface{}) error {
	r := connconfig.Reader{Map: m}
	protocol := func(key string) string {
		return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(r.Text(key)), "-", ""))
	}
	c.Username, c.ContextName = strings.TrimSpace(r.Text("username")), strings.TrimSpace(r.Text("context_name"))
	c.AuthPassphrase, c.PrivPassphrase = r.Text("auth_passphrase"), r.Text("priv_passphrase")
	var okAuth, okPriv, okLevel bool
	c.AuthProtocol, okAuth = authProtocols[protocol("auth_protocol")]
	c.PrivProtocol, okPriv = privProtocols[protocol("priv_protocol")]
	level := strings.TrimSpace(r.Text("security_level"))
	if level == "" { // as much as the keys given allow
		level = "noAuthNoPriv"
		if c.AuthPassphrase != "" {
			level = "authNoPriv"
		}
		if c.PrivPassphrase != "" {
			level = "authPriv"
		}
	}
	c.SecurityLevel, okLevel = levels[strings.ToLower(level)]
	switch {
	case r.Err != nil:
		return r.Err
	case c.Username == "":
		return errors.New("username is missing: SNMP version 3 has users, not communities")
	case !okAuth:
		return fmt.Errorf("auth_protocol is MD5, SHA, SHA224, SHA256, SHA384 or SHA512, not %q", r.Text("auth_protocol"))
	case !okPriv:
		return fmt.Errorf("priv_protocol is DES, AES, AES192, AES256, AES192C or AES256C, not %q", r.Text("priv_protocol"))
	case !okLevel:
		return fmt.Errorf("security_level is noAuthNoPriv, authNoPriv or authPriv, not %q", level)
	case c.SecurityLevel != gosnmp.NoAuthNoPriv && len(c.AuthPassphrase) < 8:
		return fmt.Errorf("auth_passphrase has at least 8 characters with security_level %s", level)
	case c.SecurityLevel == gosnmp.AuthPriv && len(c.PrivPassphrase) < 8:
		return fmt.Errorf("priv_passphrase has at least 8 characters with security_level %s", level)
	}
	return nil
}

func (c *GatewayConfig) parseTraps(m map[string]interface{}) error {
	if c.TrapPort != 0 && c.TrapPort < 1024 {
		return fmt.Errorf("trap_port %d is reserved to the system: use 1162, and send the device's traps there", c.TrapPort)
	}
	switch v := m["trap_sources"].(type) {
	case nil:
	case string:
		c.TrapSources = strings.Split(v, ",")
	case []interface{}:
		for _, s := range v {
			c.TrapSources = append(c.TrapSources, fmt.Sprint(s))
		}
	default:
		return errors.New(`trap_sources is a list of addresses, as ["192.168.1.40", "10.1.0.0/16"]`)
	}
	for i, s := range c.TrapSources {
		c.TrapSources[i] = strings.TrimSpace(s)
	}
	c.TrapSources = slices.DeleteFunc(c.TrapSources, func(s string) bool { return s == "" })
	for _, s := range c.TrapSources {
		if _, err := netip.ParsePrefix(s); strings.ContainsAny(s, "/ ") && err != nil {
			return fmt.Errorf("trap_sources: %q is not an address, a network (10.1.0.0/16) or a name", s)
		}
	}
	if len(c.TrapSources) == 0 {
		c.TrapSources = []string{c.Host}
	}
	rules, err := parseTrapRules(m["trap_alarms"])
	if err != nil {
		return err
	}
	r := connconfig.Reader{Map: m}
	c.TrapRules = rules // the gateway's own come first
	if m["standard_traps"] == nil || r.Flag("standard_traps") {
		c.TrapRules = append(c.TrapRules, standardTrapRules...)
	}
	return r.Err
}

// Address is host:port.
func (c *GatewayConfig) Address() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }

// user is the v3 user, as the library wants it.
func (c *GatewayConfig) user() *gosnmp.UsmSecurityParameters {
	u := &gosnmp.UsmSecurityParameters{UserName: c.Username, AuthenticationProtocol: gosnmp.NoAuth, PrivacyProtocol: gosnmp.NoPriv}
	if c.SecurityLevel != gosnmp.NoAuthNoPriv {
		u.AuthenticationProtocol, u.AuthenticationPassphrase = c.AuthProtocol, c.AuthPassphrase
	}
	if c.SecurityLevel == gosnmp.AuthPriv {
		u.PrivacyProtocol, u.PrivacyPassphrase = c.PrivProtocol, c.PrivPassphrase
	}
	return u
}

// ResolveSources are the networks the traps are taken from. What it could
// resolve is there with the error too.
func (c *GatewayConfig) ResolveSources(ctx context.Context) ([]netip.Prefix, error) {
	var out []netip.Prefix
	var failed error
	add := func(a netip.Addr) { a = a.Unmap(); out = append(out, netip.PrefixFrom(a, a.BitLen())) }
	for _, s := range c.TrapSources {
		if s == "*" || s == "any" {
			return []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")}, nil
		}
		if n, err := netip.ParsePrefix(s); err == nil {
			out = append(out, n)
			continue
		}
		if a, err := netip.ParseAddr(s); err == nil {
			add(a)
			continue
		}
		found, err := net.DefaultResolver.LookupNetIP(ctx, "ip", s)
		failed = errors.Join(failed, err)
		for _, a := range found {
			add(a)
		}
	}
	return out, failed
}
