// Package enip is what driver-enip and core-api share about EtherNet/IP
// (CIP): a gateway's settings, tag codes (Logix symbolic names and generic
// CIP attributes), the CIP services the driver speaks (Read Tag, Write Tag,
// Read-Modify-Write, Multiple Service Packet, Get/Set_Attribute_Single),
// their encoding and decoding, and the client. The session, the Forward
// Open (connected messaging) and the controller's tag list come from
// gologix; the services above are encoded here, so every type the driver
// reads is decoded the same way whatever the controller.
package enip

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// GatewayConfig is an ETHERNET_IP gateway's connection_config:
//
//	host, port      the controller or the adapter (44818)
//	path            the route to the CPU, "1,0" (backplane, slot 0) by
//	                default; "" for a device that is not in a chassis
//	                (CompactLogix 5380 integrated port, Micro800, a drive)
//	slot            shorthand for path "1,<slot>"
//	timeout_ms      per request (default 3000)
//	writes_enabled  writes allowed (default false)
type GatewayConfig struct {
	Host          string
	Port          int
	Path          string
	Timeout       time.Duration
	WritesEnabled bool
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

var pathRE = regexp.MustCompile(`^\s*(\d{1,3}\s*,\s*(\d{1,3}|[0-9.]+)\s*)(,\s*\d{1,3}\s*,\s*(\d{1,3}|[0-9.]+)\s*)*$`)

// ParseGatewayConfig reads and checks an ETHERNET_IP gateway's settings.
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	c := GatewayConfig{Port: 44818, Path: "1,0", Timeout: 3 * time.Second}
	c.Host = cfgStr(m, "host")
	if c.Host == "" {
		c.Host = cfgStr(m, "ip")
	}
	if c.Host == "" {
		c.Host = cfgStr(m, "ip_address")
	}
	if c.Host == "" || strings.ContainsAny(c.Host, " /") {
		return c, fmt.Errorf("host is required: the controller's address")
	}
	if v, ok := cfgNum(m, "port"); ok {
		if v < 1 || v > 65535 || v != float64(int(v)) {
			return c, fmt.Errorf("port %v: 1-65535", v)
		}
		c.Port = int(v)
	}
	if _, ok := m["path"]; ok {
		c.Path = cfgStr(m, "path")
		if c.Path != "" && !pathRE.MatchString(c.Path) {
			return c, fmt.Errorf("path %q: port,link pairs, e.g. 1,0 (backplane, slot 0), or empty", c.Path)
		}
	} else if v, ok := cfgNum(m, "slot"); ok {
		if v < 0 || v > 31 || v != float64(int(v)) {
			return c, fmt.Errorf("slot %v: 0-31", v)
		}
		c.Path = fmt.Sprintf("1,%d", int(v))
	}
	if v, ok := cfgNum(m, "timeout_ms"); ok {
		if v < 200 || v > 60000 {
			return c, fmt.Errorf("timeout_ms %v: 200-60000", v)
		}
		c.Timeout = time.Duration(v) * time.Millisecond
	}
	c.WritesEnabled = cfgFlag(m, "writes_enabled", false)
	return c, nil
}

// Address is host:port.
func (c *GatewayConfig) Address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}
