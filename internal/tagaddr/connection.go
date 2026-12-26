package tagaddr

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
	"github.com/ralph/industrial-edge-middleware/internal/dnp3"
	"github.com/ralph/industrial-edge-middleware/internal/enip"
	"github.com/ralph/industrial-edge-middleware/internal/iec104"
	"github.com/ralph/industrial-edge-middleware/internal/knx"
	"github.com/ralph/industrial-edge-middleware/internal/lorawan"
	"github.com/ralph/industrial-edge-middleware/internal/mbus"
	"github.com/ralph/industrial-edge-middleware/internal/modbus"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqttsource"
	"github.com/ralph/industrial-edge-middleware/internal/opcua"
	"github.com/ralph/industrial-edge-middleware/internal/rediskey"
	"github.com/ralph/industrial-edge-middleware/internal/s7"
	"github.com/ralph/industrial-edge-middleware/internal/snmp"
	"github.com/ralph/industrial-edge-middleware/internal/wmbus"
)

// Place is where a gateway's device is.
type Place struct {
	Network string // tcp, udp or serial
	// Address is host:port, or the serial port. "": the device has none of its
	// own (it publishes on the platform's broker, or it is a whole network).
	Address string
}

// CheckConnection says what is wrong with a gateway's connection_config, or
// nil: what its driver would refuse, told to the person who saves it instead
// of to the driver's log.
func CheckConnection(driver string, connection map[string]interface{}) error {
	if err := checkNames(driver, connection); err != nil {
		return err
	}
	r := connconfig.Reader{Map: connection}
	r.Number("stale_after_s", 0, 0, 30*24*3600)
	if r.Flag("simulation") {
		return r.Err // no device is there to be reached
	}
	if r.Err != nil {
		return r.Err
	}
	if _, err := Locate(driver, models.DeviceConnection(connection, false)); err != nil {
		return err
	}
	if raw, ok := connection["backup"]; ok && raw != nil {
		second, ok := raw.(map[string]interface{})
		if !ok {
			return errors.New(`backup is the settings that differ on the second device, as {"host": "10.0.0.2"}`)
		}
		if err := checkNames(driver, second); err != nil {
			return fmt.Errorf("backup: %w", err)
		}
		if _, err := Locate(driver, models.DeviceConnection(connection, true)); err != nil {
			return fmt.Errorf("backup: %w", err)
		}
	}
	return nil
}

// Locate reads a gateway's connection as its driver does, and says where the
// device is.
//
//nolint:gocyclo // one driver after the other
func Locate(driver string, c map[string]interface{}) (Place, error) {
	tcp := func(host string, port int, err error) (Place, error) {
		return Place{"tcp", net.JoinHostPort(host, strconv.Itoa(port))}, err
	}
	switch strings.ToUpper(driver) {
	case "S7":
		cfg, err := s7.ParseConfig(c)
		return tcp(cfg.Host, cfg.Port, err)
	case "MODBUS_TCP":
		cfg, err := modbus.ParseConfig(c)
		if cfg.Device != "" {
			return Place{"serial", cfg.Device}, err
		}
		return tcp(cfg.Host, cfg.Port, err)
	case "OPC_UA":
		cfg, err := opcua.ParseConfig(c)
		at := cfg.Endpoint
		if u, perr := url.Parse(cfg.Endpoint); perr == nil {
			at = u.Host
		}
		return Place{"tcp", at}, err
	case "MQTT":
		cfg, err := mqttsource.ParseConfig(c, 0)
		if host, _ := c["host"].(string); strings.TrimSpace(host) == "" {
			cfg.Addr = "" // the platform's own broker
		}
		return Place{"tcp", cfg.Addr}, err
	case "REDIS":
		cfg, err := rediskey.ParseConfig(c)
		if err != nil {
			return Place{}, err
		}
		return Place{"tcp", cfg.Addr}, nil
	case "LORAWAN":
		cfg, err := lorawan.ParseConfig(c)
		if err != nil {
			return Place{}, err
		}
		return Place{"tcp", cfg.Address}, nil
	case "BACNET_IP":
		_, err := bacnet.ParseGatewayConfig(c)
		return Place{"udp", ""}, err
	case "KNX_IP":
		cfg, err := knx.ParseGatewayConfig(c)
		return Place{"udp", cfg.Address}, err
	case "MBUS":
		cfg, err := mbus.ParseGatewayConfig(c)
		if cfg.Device != "" {
			return Place{"serial", cfg.Device}, err
		}
		return tcp(cfg.Host, cfg.Port, err)
	case "WMBUS":
		cfg, err := wmbus.ParseGatewayConfig(c)
		if cfg.Device != "" {
			return Place{"serial", cfg.Device}, err
		}
		return tcp(cfg.Host, cfg.Port, err)
	case "SNMP":
		cfg, err := snmp.ParseGatewayConfig(c)
		return Place{"udp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))}, err
	case "ETHERNET_IP":
		cfg, err := enip.ParseGatewayConfig(c)
		return tcp(cfg.Host, cfg.Port, err)
	case "IEC_104":
		cfg, err := iec104.ParseGatewayConfig(c)
		if err != nil {
			return Place{}, err
		}
		return Place{"tcp", cfg.Addresses[0]}, nil
	case "DNP3":
		cfg, err := dnp3.ParseGatewayConfig(c)
		if err != nil {
			return Place{}, err
		}
		return Place{"tcp", cfg.Address}, nil
	}
	return Place{}, nil
}
