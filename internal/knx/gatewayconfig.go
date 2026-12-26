package knx

import (
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
)

// GatewayConfig is a KNX gateway's connection_config (docs/modules/BUILDINGS.md).
type GatewayConfig struct {
	Config
	// ReadOnStart: every address is asked for its value when the bus is
	// reached.
	ReadOnStart   bool
	WritesEnabled bool
	// Monitor records the group addresses seen on the bus.
	Monitor bool
}

// ParseGatewayConfig reads and checks a KNX gateway's connection_config.
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	settings := map[string]interface{}{
		"mode": "tunnel", "individual_address": "15.15.250", "multicast_group": "224.0.23.12", "read_on_start": true, "monitor": true,
	}
	for k, v := range m {
		if v != nil && v != "" {
			settings[k] = v
		}
	}
	r := connconfig.Reader{Map: settings}
	text := func(key string) string { return strings.TrimSpace(r.Text(key)) }
	c := GatewayConfig{ReadOnStart: r.Flag("read_on_start"), WritesEnabled: r.Flag("writes_enabled"), Monitor: r.Flag("monitor")}
	c.Address, c.RouteBack = r.Address(3671), r.Flag("route_back")
	// The specification allows a client that routes 50 telegrams a second; the
	// bus itself carries about 40.
	c.Telegrams = float64(r.Number("telegrams_per_s", 20, 1, 50))
	mode, local, group := text("mode"), text("local_ip"), text("multicast_group")
	own, ownErr := ParseIndividualAddress(text("individual_address"))
	c.Individual, c.Multicast = own, net.JoinHostPort(group, "3671")
	c.Routing = mode == "routing"
	if local != "" {
		c.Local = net.ParseIP(local).To4()
	}
	switch {
	case r.Err != nil:
		return c, r.Err
	case mode != "tunnel" && mode != "routing":
		return c, fmt.Errorf("mode must be tunnel (a KNX IP interface) or routing (KNX IP routers), not %q", mode)
	case mode == "tunnel" && c.Address == "":
		return c, errors.New("the address of the KNX IP interface is missing (host)")
	case local != "" && c.Local == nil:
		return c, fmt.Errorf("local_ip must be an IPv4 address of this machine, not %q", local)
	case ownErr != nil:
		return c, fmt.Errorf("individual_address: %w", ownErr)
	case net.ParseIP(group).To4() == nil || !net.ParseIP(group).IsMulticast():
		return c, fmt.Errorf("multicast_group must be a multicast address, as 224.0.23.12, not %q", group)
	}
	return c, nil
}
