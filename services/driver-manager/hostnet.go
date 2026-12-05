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
func usesHostNetwork(g *models.Gateway) bool {
	if g.DriverType != "BACNET_IP" && g.DriverType != "KNX_IP" {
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
