// Package inventory builds the list of what is actually installed: every
// gateway, how it is reached, what it speaks, and when it was last heard from.
//
// It is the document a customer asks for at handover and an auditor asks for
// under NIS2. Nothing here interrogates a device: it is assembled from what the
// platform already knows, so it is always current.
package inventory

import (
	"fmt"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/modbus"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/s7"
	"github.com/ralph/industrial-edge-middleware/internal/tagaddr"
)

// Endpoint renders, in one line, where a gateway's device is and how it is
// reached.
//
// The line ends up in an exported file and on a printed page handed to somebody
// outside the company, and connection_config holds passwords: only the address
// and a few named settings are written, never the configuration.
func Endpoint(driverType string, config map[string]interface{}) string {
	if on, _ := config["simulation"].(bool); on {
		return "simulato, nessun dispositivo"
	}
	where := device(driverType, models.DeviceConnection(config, false))
	if _, pair := config["backup"].(map[string]interface{}); pair {
		where += "; riserva: " + device(driverType, models.DeviceConnection(config, true))
	}
	return where
}

func device(driverType string, c map[string]interface{}) string {
	place, err := tagaddr.Locate(driverType, c)
	switch {
	case err != nil:
		return "collegamento non configurato"
	case place == tagaddr.Place{}:
		return "–" // calculated tags, or a driver this does not know
	}
	where := place.Address
	switch strings.ToUpper(driverType) {
	case "MODBUS_TCP":
		cfg, _ := modbus.ParseConfig(c)
		switch {
		case place.Network == "serial":
			where += fmt.Sprintf(" (%d baud, parità %s)", cfg.Baud, cfg.Parity)
		case cfg.RTU:
			where += " (RTU over TCP)"
		}
		return fmt.Sprintf("%s, slave %d", where, cfg.Unit)
	case "S7":
		cfg, _ := s7.ParseConfig(c)
		return fmt.Sprintf("%s, rack %d slot %d", where, cfg.Rack, cfg.Slot)
	case "MQTT", "LORAWAN":
		if where == "" {
			return "broker interno OpenEdge"
		}
		if on, _ := c["tls"].(bool); on {
			return "mqtts://" + where
		}
		return "mqtt://" + where
	case "OPC_UA":
		return "opc.tcp://" + where
	}
	if where == "" {
		return "tutta la rete"
	}
	return where
}
