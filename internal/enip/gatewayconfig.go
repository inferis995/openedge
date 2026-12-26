// Package enip speaks EtherNet/IP (CIP) with controllers and devices: the
// tags of a Rockwell Logix or Micro800 controller by name, the attributes of
// any CIP device by number.
package enip

import (
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
)

// GatewayConfig is how to reach a controller.
type GatewayConfig struct {
	Host string
	Port int
	// Path is the way from the network port to the CPU, as port,link pairs:
	// "1,0" is the backplane, slot 0. Empty for a device that is not in a
	// chassis.
	Path          string
	Timeout       time.Duration
	WritesEnabled bool

	route []byte
}

// ParseGatewayConfig reads a gateway's connection_config.
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	r := connconfig.Reader{Map: m}
	c := GatewayConfig{Host: strings.TrimSpace(r.Text("host")), Port: r.Number("port", 44818, 1, 65535), Path: "1,0",
		Timeout: time.Duration(r.Number("timeout_ms", 3000, 200, 60000)) * time.Millisecond, WritesEnabled: r.Flag("writes_enabled")}
	if m["path"] != nil {
		c.Path = strings.ReplaceAll(r.Text("path"), " ", "")
	}
	if slot := r.Number("slot", -1, 0, 31); slot >= 0 {
		c.Path = "1," + strconv.Itoa(slot)
	}
	if r.Err != nil {
		return c, r.Err
	}
	if c.Host == "" || strings.ContainsAny(c.Host, " /") {
		return c, fmt.Errorf("the controller's address is missing (host), as 192.168.1.50")
	}
	var err error
	c.route, err = parseRoute(c.Path)
	return c, err
}

// parseRoute writes a path as CIP port segments: 1,0 is the backplane, slot 0;
// 2,192.168.1.9 goes on from a module's network port to an address.
func parseRoute(path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	bad := fmt.Errorf(`path %q is not a way to a controller: write it as port,link pairs, "1,0" for the CPU in slot 0, or leave it empty for a device that is not in a chassis`, path)
	parts := strings.Split(path, ",")
	if len(parts)%2 != 0 {
		return nil, bad
	}
	var b []byte
	for i := 0; i < len(parts); i += 2 {
		port, err := strconv.ParseUint(parts[i], 10, 16)
		if err != nil || port == 0 {
			return nil, bad
		}
		link := parts[i+1]
		n, err := strconv.ParseUint(link, 10, 8)
		named := err != nil
		if named && net.ParseIP(link) == nil {
			return nil, bad
		}
		head := byte(0x0F) // the number of the port follows
		if port <= 14 {
			head = byte(port)
		}
		if named {
			head |= 0x10
		}
		b = append(b, head)
		if named {
			b = append(b, byte(len(link)))
		}
		if port > 14 {
			b = binary.LittleEndian.AppendUint16(b, uint16(port))
		}
		if named {
			b = append(b, link...)
		} else {
			b = append(b, byte(n))
		}
		if len(b)%2 == 1 {
			b = append(b, 0)
		}
	}
	return b, nil
}

// Address is host:port.
func (c *GatewayConfig) Address() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }
