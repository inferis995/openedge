package knx

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// GatewayConfig is a KNX_IP gateway's connection_config:
//
//	mode               tunnel (default) or routing
//	gateway_ip         the KNX IP interface (tunnel), port gateway_port (3671)
//	local_ip           the address to send from (routing: the interface to join on)
//	route_back         the interface answers where the request came from (NAT)
//	individual_address the address sent from when routing (default 15.15.250)
//	multicast_group    routing group (default 224.0.23.12)
//	telegrams_per_s    at most this many telegrams sent a second (default 20)
//	read_on_start      ask every tag's value when connected (default true)
//	writes_enabled     commands allowed (default false)
//	monitor            record the group addresses seen on the bus (default true)
type GatewayConfig struct {
	Mode          string
	Gateway       string
	LocalAddr     string
	RouteBack     bool
	Individual    IndividualAddress
	Multicast     string
	TelegramsPerS float64
	ReadOnStart   bool
	WritesEnabled bool
	Monitor       bool
}

func cfgStr(m map[string]interface{}, k string) string {
	if v, ok := m[k].(string); ok {
		return strings.TrimSpace(v)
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

// ParseGatewayConfig reads and checks a KNX_IP gateway's settings.
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	c := GatewayConfig{Mode: "tunnel", Multicast: "224.0.23.12:3671", TelegramsPerS: 20, ReadOnStart: true, Monitor: true}
	if mode := strings.ToLower(cfgStr(m, "mode")); mode != "" {
		if mode != "tunnel" && mode != "routing" {
			return c, fmt.Errorf("mode %q: tunnel or routing", mode)
		}
		c.Mode = mode
	}
	port := 3671
	if v, ok := cfgNum(m, "gateway_port"); ok {
		if v < 1 || v > 65535 || v != float64(int(v)) {
			return c, fmt.Errorf("gateway_port %v: 1-65535", v)
		}
		port = int(v)
	}
	if ip := cfgStr(m, "gateway_ip"); ip != "" {
		if strings.ContainsAny(ip, " /:") {
			return c, fmt.Errorf("gateway_ip %q is not an address", ip)
		}
		c.Gateway = net.JoinHostPort(ip, strconv.Itoa(port))
	} else if c.Mode == "tunnel" {
		return c, fmt.Errorf("gateway_ip is required in tunnel mode (the KNX IP interface's address)")
	}
	if ip := cfgStr(m, "local_ip"); ip != "" {
		if net.ParseIP(ip) == nil {
			return c, fmt.Errorf("local_ip %q is not an IP address", ip)
		}
		c.LocalAddr = ip
	}
	c.RouteBack = cfgFlag(m, "route_back", false)
	err := parseOptions(m, &c)
	return c, err
}

// parseOptions reads the settings past the interface's address.
func parseOptions(m map[string]interface{}, c *GatewayConfig) error {
	c.Individual = 0xFFFA // 15.15.250
	if s := cfgStr(m, "individual_address"); s != "" {
		a, err := ParseIndividualAddress(s)
		if err != nil {
			return err
		}
		c.Individual = a
	}
	if g := cfgStr(m, "multicast_group"); g != "" {
		ip := net.ParseIP(g)
		if ip == nil || !ip.IsMulticast() {
			return fmt.Errorf("multicast_group %q is not a multicast address", g)
		}
		c.Multicast = net.JoinHostPort(g, "3671")
	}
	if v, ok := cfgNum(m, "telegrams_per_s"); ok {
		if v < 1 || v > 100 {
			return fmt.Errorf("telegrams_per_s %v: 1-100", v)
		}
		c.TelegramsPerS = v
	}
	c.ReadOnStart = cfgFlag(m, "read_on_start", true)
	c.WritesEnabled = cfgFlag(m, "writes_enabled", false)
	c.Monitor = cfgFlag(m, "monitor", true)
	return nil
}

// ClientConfig is the client's configuration for these settings.
func (g *GatewayConfig) ClientConfig() Config {
	return Config{
		Mode: g.Mode, Gateway: g.Gateway, LocalAddr: g.LocalAddr, RouteBack: g.RouteBack,
		Multicast: g.Multicast, Individual: g.Individual, Timeout: 2 * time.Second,
		MinGap: time.Duration(float64(time.Second) / g.TelegramsPerS),
	}
}
