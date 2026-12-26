package tagaddr

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/dnp3"
	"github.com/ralph/industrial-edge-middleware/internal/iec104"
	"github.com/ralph/industrial-edge-middleware/internal/knx"
	"github.com/ralph/industrial-edge-middleware/internal/modbus"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/s7"
	"github.com/ralph/industrial-edge-middleware/internal/snmp"
)

// ErrNotWritten: no write reaches the point.
var ErrNotWritten = errors.New("the point is not written")

// CheckWrite says why the point at an address takes no writes, or nil: who
// writes to it is told, instead of being answered "sent" for a command that no
// device receives. connection is the gateway's connection_config.
//
// On a building's network and on a telecontrol station a command moves
// equipment that others command too: there the gateway writes only after
// somebody switched writes_enabled on.
func (g Gateway) CheckWrite(address string, connection map[string]interface{}) error {
	if why := g.readOnly(address); why != "" {
		return fmt.Errorf("%w (%s): %s", ErrNotWritten, g.Driver, why)
	}
	switch strings.ToUpper(g.Driver) {
	case "BACNET_IP", "KNX_IP", "SNMP", "ETHERNET_IP", "IEC_104", "DNP3":
		if on, _ := connection["writes_enabled"].(bool); !on {
			return fmt.Errorf("%w (%s): commands are off for this gateway (writes_enabled)", ErrNotWritten, g.Driver)
		}
	}
	return nil
}

// readOnly says why nobody can write to an address, whatever the settings of
// its gateway, or "".
func (g Gateway) readOnly(address string) string {
	switch driver := strings.ToUpper(g.Driver); driver {
	case "S7":
		a, err := s7.ParseAddress(address)
		return because(err, a.ReadOnly)
	case "MODBUS_TCP":
		a, err := modbus.ParseAddress(address, g.ZeroBased)
		return because(err, a.ReadOnly)
	case "BACNET_IP":
		ref, err := bacnet.ParsePointRef(address)
		return because(err, func() string {
			if ref.Property != bacnet.PropPresentValue || ref.Index != nil {
				return "only a present value is commanded, not " + bacnet.PropertyName(ref.Property)
			}
			if !bacnet.IsCommandable(ref.Object.Type) {
				return bacnet.ObjectTypeName(ref.Object.Type) + " points are not commanded (only outputs and values; never inputs or life safety)"
			}
			return ""
		})
	case "KNX_IP":
		_, err := knx.ParsePointRef(address)
		return because(err, nil)
	case "SNMP":
		ref, err := snmp.ParsePointRef(address)
		return because(err, func() string {
			if ref.Trap != "" {
				return address + " is a trap alarm's state, kept by the driver"
			}
			return ""
		})
	case "IEC_104":
		ref, err := iec104.ParsePointRef(address)
		return because(err, func() string { return because(ref.Commandable(), nil) })
	case "DNP3":
		ref, err := dnp3.ParsePointRef(address)
		return because(err, func() string {
			if !ref.Writable() {
				return fmt.Sprintf("%s is an input: give it an output (e.g. %s>12/0)", address, address)
			}
			return ""
		})
	case "OPC_UA", "MQTT", "REDIS", "ETHERNET_IP":
		return "" // the server, the subscriber or the controller decides
	case "LORAWAN":
		return "send a downlink to the device instead"
	case "MBUS", "WMBUS":
		return "meters are read, not commanded"
	case models.CalculatedDriver:
		return "a calculated tag is computed from its expression, not written"
	default:
		return "its driver does not write"
	}
}

func because(err error, why func() string) string {
	switch {
	case err != nil:
		return err.Error()
	case why == nil:
		return ""
	}
	return why()
}
