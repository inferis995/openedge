// Package snmp is what driver-snmp and core-api share about SNMP agents
// (UPS, PDUs, switches, electrical panels): a gateway's settings, tag codes,
// the MIB objects the driver knows by name, the trap rules that make alarms,
// and the client (gosnmp underneath).
package snmp

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"
)

// GatewayConfig is an SNMP gateway's connection_config. One gateway is one
// agent:
//
//	host, port       the agent (port 161)
//	version          1, 2c (default) or 3
//	community        v1/v2c read community (default "public")
//	write_community  v1/v2c community for SET (default: community)
//	username         v3 user
//	security_level   v3: noAuthNoPriv, authNoPriv, authPriv (default: from the keys given)
//	auth_protocol    v3: MD5, SHA (default), SHA224, SHA256, SHA384, SHA512
//	auth_passphrase  v3
//	priv_protocol    v3: DES, AES (default), AES192, AES256, AES192C, AES256C
//	priv_passphrase  v3
//	context_name     v3 context (optional)
//	timeout_ms       per request (default 2000), retries (default 1)
//	max_oids         OIDs in one GET (default 30)
//	max_repetitions  GETBULK repetitions in a walk (default 20)
//	writes_enabled   SET allowed (default false)
//	trap_port        receive traps and informs on this UDP port (0 = off;
//	                 1024-65535: the driver runs as a user); the driver then
//	                 runs on the host network
//	trap_community   v1/v2c community a trap must carry (default: community)
//	trap_sources     addresses traps are taken from (default: host only)
//	trap_alarms      extra trap rules (see TrapRule), besides the standard ones
//	standard_traps   the built-in rules (default true)
type GatewayConfig struct {
	Host           string
	Port           int
	Version        gosnmp.SnmpVersion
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
	TrapPort       int
	TrapCommunity  string
	TrapSources    []string
	TrapRules      []TrapRule
}

// VersionName is the version as people write it: "1", "2c", "3".
func (g *GatewayConfig) VersionName() string {
	switch g.Version {
	case gosnmp.Version1:
		return "1"
	case gosnmp.Version3:
		return "3"
	}
	return "2c"
}

func cfgStr(m map[string]interface{}, k string) string {
	switch v := m[k].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func cfgNum(m map[string]interface{}, k string) (float64, bool) {
	switch v := m[k].(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil && strings.TrimSpace(v) != ""
	}
	return 0, false
}

func cfgFlag(m map[string]interface{}, k string, def bool) bool {
	switch v := m[k].(type) {
	case bool:
		return v
	case string:
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	case float64:
		return v != 0
	}
	return def
}

var authProtocols = map[string]gosnmp.SnmpV3AuthProtocol{
	"MD5": gosnmp.MD5, "SHA": gosnmp.SHA, "SHA1": gosnmp.SHA, "SHA224": gosnmp.SHA224, "SHA256": gosnmp.SHA256,
	"SHA384": gosnmp.SHA384, "SHA512": gosnmp.SHA512,
}

var privProtocols = map[string]gosnmp.SnmpV3PrivProtocol{
	"DES": gosnmp.DES, "AES": gosnmp.AES, "AES128": gosnmp.AES, "AES192": gosnmp.AES192, "AES256": gosnmp.AES256,
	"AES192C": gosnmp.AES192C, "AES256C": gosnmp.AES256C,
}

// cfgRange reads an optional whole number within [lo, hi] into dst.
func cfgRange(m map[string]interface{}, k string, lo, hi float64, dst func(float64)) error {
	v, ok := cfgNum(m, k)
	if !ok {
		return nil
	}
	if v < lo || v > hi || v != float64(int64(v)) {
		return fmt.Errorf("%s %v: %v-%v", k, v, lo, hi)
	}
	dst(v)
	return nil
}

// ParseGatewayConfig reads and checks an SNMP gateway's settings.
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	c := GatewayConfig{Port: 161, Version: gosnmp.Version2c, Community: "public", Timeout: 2 * time.Second,
		Retries: 1, MaxOids: 30, MaxRepetitions: 20, AuthProtocol: gosnmp.SHA, PrivProtocol: gosnmp.AES}
	for _, step := range []func(map[string]interface{}) error{c.parseAgent, c.parseVersion, c.parseTiming, c.parseTraps} {
		if err := step(m); err != nil {
			return c, err
		}
	}
	c.WritesEnabled = cfgFlag(m, "writes_enabled", false)
	return c, nil
}

func (c *GatewayConfig) parseAgent(m map[string]interface{}) error {
	for _, k := range []string{"host", "ip", "ip_address"} { // "ip": the field every IP driver has
		if c.Host = cfgStr(m, k); c.Host != "" {
			break
		}
	}
	if c.Host == "" || strings.ContainsAny(c.Host, " /") {
		return fmt.Errorf("host is required: the agent's address")
	}
	return cfgRange(m, "port", 1, 65535, func(v float64) { c.Port = int(v) })
}

func (c *GatewayConfig) parseVersion(m map[string]interface{}) error {
	switch strings.TrimPrefix(strings.ToLower(cfgStr(m, "version")), "v") {
	case "", "2", "2c":
	case "1":
		c.Version = gosnmp.Version1
	case "3":
		c.Version = gosnmp.Version3
	default:
		return fmt.Errorf("version %q: 1, 2c or 3", cfgStr(m, "version"))
	}
	if s := cfgStr(m, "community"); s != "" {
		c.Community = s
	}
	c.WriteCommunity = cfgStr(m, "write_community")
	if c.WriteCommunity == "" {
		c.WriteCommunity = c.Community
	}
	if c.Version == gosnmp.Version3 {
		return c.parseV3(m)
	}
	return nil
}

func (c *GatewayConfig) parseTiming(m map[string]interface{}) error {
	if err := cfgRange(m, "timeout_ms", 100, 30000, func(v float64) { c.Timeout = time.Duration(v) * time.Millisecond }); err != nil {
		return err
	}
	if err := cfgRange(m, "retries", 0, 5, func(v float64) { c.Retries = int(v) }); err != nil {
		return err
	}
	if err := cfgRange(m, "max_oids", 1, 100, func(v float64) { c.MaxOids = int(v) }); err != nil {
		return err
	}
	return cfgRange(m, "max_repetitions", 1, 100, func(v float64) { c.MaxRepetitions = uint32(v) })
}

func (c *GatewayConfig) parseTraps(m map[string]interface{}) error {
	if v, ok := cfgNum(m, "trap_port"); ok && v != 0 {
		if v < 1024 || v > 65535 || v != float64(int(v)) {
			return fmt.Errorf("trap_port %v: 1024-65535 (the driver does not run as root: point the devices at e.g. 1162)", v)
		}
		c.TrapPort = int(v)
	}
	c.TrapCommunity = cfgStr(m, "trap_community")
	if c.TrapCommunity == "" {
		c.TrapCommunity = c.Community
	}
	c.TrapSources = cfgList(m["trap_sources"])
	if len(c.TrapSources) == 0 {
		c.TrapSources = []string{c.Host}
	}
	if cfgFlag(m, "standard_traps", true) {
		c.TrapRules = append(c.TrapRules, StandardTrapRules()...)
	}
	extra, err := parseTrapRules(m["trap_alarms"])
	if err != nil {
		return err
	}
	c.TrapRules = append(extra, c.TrapRules...) // the gateway's own come first
	return nil
}

// cfgList reads a list of strings, or a comma-separated string.
func cfgList(v interface{}) []string {
	var raw []string
	switch x := v.(type) {
	case []interface{}:
		for _, s := range x {
			if str, ok := s.(string); ok {
				raw = append(raw, str)
			}
		}
	case string:
		raw = strings.Split(x, ",")
	}
	var out []string
	for _, s := range raw {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (c *GatewayConfig) parseV3(m map[string]interface{}) error {
	c.Username = cfgStr(m, "username")
	if c.Username == "" {
		return fmt.Errorf("username is required with version 3")
	}
	c.AuthPassphrase = cfgStr(m, "auth_passphrase")
	c.PrivPassphrase = cfgStr(m, "priv_passphrase")
	c.ContextName = cfgStr(m, "context_name")
	if p := strings.ToUpper(strings.ReplaceAll(cfgStr(m, "auth_protocol"), "-", "")); p != "" {
		ap, ok := authProtocols[p]
		if !ok {
			return fmt.Errorf("auth_protocol %q: MD5, SHA, SHA224, SHA256, SHA384 or SHA512", p)
		}
		c.AuthProtocol = ap
	}
	if p := strings.ToUpper(strings.ReplaceAll(cfgStr(m, "priv_protocol"), "-", "")); p != "" {
		pp, ok := privProtocols[p]
		if !ok {
			return fmt.Errorf("priv_protocol %q: DES, AES, AES192, AES256, AES192C or AES256C", p)
		}
		c.PrivProtocol = pp
	}
	level := strings.ToLower(cfgStr(m, "security_level"))
	if level == "" {
		switch {
		case c.PrivPassphrase != "":
			level = "authpriv"
		case c.AuthPassphrase != "":
			level = "authnopriv"
		default:
			level = "noauthnopriv"
		}
	}
	switch level {
	case "noauthnopriv":
		c.SecurityLevel = gosnmp.NoAuthNoPriv
	case "authnopriv":
		c.SecurityLevel = gosnmp.AuthNoPriv
	case "authpriv":
		c.SecurityLevel = gosnmp.AuthPriv
	default:
		return fmt.Errorf("security_level %q: noAuthNoPriv, authNoPriv or authPriv", level)
	}
	if c.SecurityLevel != gosnmp.NoAuthNoPriv && len(c.AuthPassphrase) < 8 {
		return fmt.Errorf("auth_passphrase: at least 8 characters for %s", level)
	}
	if c.SecurityLevel == gosnmp.AuthPriv && len(c.PrivPassphrase) < 8 {
		return fmt.Errorf("priv_passphrase: at least 8 characters for authPriv")
	}
	return nil
}

// Address is the agent's host:port.
func (c *GatewayConfig) Address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// UsmParameters are the v3 user's security parameters.
func (c *GatewayConfig) UsmParameters() *gosnmp.UsmSecurityParameters {
	sp := &gosnmp.UsmSecurityParameters{UserName: c.Username}
	if c.SecurityLevel != gosnmp.NoAuthNoPriv {
		sp.AuthenticationProtocol = c.AuthProtocol
		sp.AuthenticationPassphrase = c.AuthPassphrase
	} else {
		sp.AuthenticationProtocol = gosnmp.NoAuth
	}
	if c.SecurityLevel == gosnmp.AuthPriv {
		sp.PrivacyProtocol = c.PrivProtocol
		sp.PrivacyPassphrase = c.PrivPassphrase
	} else {
		sp.PrivacyProtocol = gosnmp.NoPriv
	}
	return sp
}

// TrapSourceAllowed says whether a trap from this address is taken.
func (c *GatewayConfig) TrapSourceAllowed(ip net.IP) bool {
	for _, s := range c.TrapSources {
		if s == "*" || s == "any" {
			return true
		}
		if _, n, err := net.ParseCIDR(s); err == nil {
			if n.Contains(ip) {
				return true
			}
			continue
		}
		if a := net.ParseIP(s); a != nil {
			if a.Equal(ip) {
				return true
			}
			continue
		}
		// A name: resolved now (a device that moves is found again at the
		// next trap).
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, s)
		cancel()
		if err == nil {
			for _, a := range addrs {
				if a.IP.Equal(ip) {
					return true
				}
			}
		}
	}
	return false
}
