package main

import (
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// A BACnet/IP driver finds devices by broadcast on the building network, and
// devices answer a broadcast Who-Is with a broadcast I-Am to UDP 47808. On
// the manager's Docker network neither reaches the driver: its container
// sees only the bridge. So by default a BACnet gateway's container shares
// the host's network, and reaches the database and the broker through the
// ports the stack publishes on the host's loopback (HOST_NET_* below).
//
// "network_mode": "bridge" in the gateway's connection_config keeps it on
// the manager's network: enough when every device is reached by address or
// through a BBMD (foreign device registration), and nothing is broadcast.

// A KNX gateway shares the host's network for the same reason: routing is
// multicast on the building network, and a tunnel's interface answers the
// address the driver sends from, which on the bridge is the container's.
//
// usesHostNetwork reports whether a gateway's driver runs on the host network.
//
// An SNMP gateway that receives traps (trap_port) shares it too: the
// devices send their traps to the box's address, which on the bridge
// reaches nothing.
func usesHostNetwork(g *models.Gateway) bool {
	switch g.DriverType {
	case "BACNET_IP", "KNX_IP":
	case "SNMP":
		if p, ok := g.ConnectionConfig["trap_port"].(float64); !ok || p <= 0 {
			return false
		}
	default:
		return false
	}
	mode, _ := g.ConnectionConfig["network_mode"].(string)
	return !strings.EqualFold(strings.TrimSpace(mode), "bridge")
}

// hostNetworkEndpoints are where a host-network driver finds the database and
// the broker: by default the ports docker-compose.yml publishes on 127.0.0.1.
func hostNetworkEndpoints() (dbHost, dbPort, mqttHost, mqttPort string) {
	return getEnv("HOST_NET_DB_HOST", "127.0.0.1"), getEnv("HOST_NET_DB_PORT", "5432"),
		getEnv("HOST_NET_MQTT_HOST", "127.0.0.1"), getEnv("HOST_NET_MQTT_PORT", "18830")
}

// serialDevice is the serial port a gateway's driver needs in its container
// (an M-Bus level converter on USB, /dev/ttyUSB0; a wireless M-Bus stick,
// serial unless it says tcp; Modbus RTU), or "".
func serialDevice(g *models.Gateway) string {
	setting := func(keys ...string) string {
		for _, k := range keys {
			if v, _ := g.ConnectionConfig[k].(string); strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}
	t := strings.ToLower(setting("transport"))
	dev := setting("device")
	switch g.DriverType {
	case "MBUS":
		if t != "serial" {
			return ""
		}
	case "WMBUS":
		if t != "" && t != "serial" {
			return ""
		}
	case "MODBUS_TCP":
		// The names internal/modbus takes them by.
		if strings.ToLower(setting("transport", "mode")) != "rtu" {
			return ""
		}
		dev = setting("device", "serial_port", "port_name")
	default:
		return ""
	}
	if !strings.HasPrefix(dev, "/dev/") || strings.Contains(dev, "..") {
		return ""
	}
	return dev
}
