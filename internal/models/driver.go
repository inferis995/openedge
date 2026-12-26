package models

import (
	"fmt"
	"slices"
	"strings"
)

// driverTypes are the kinds of gateway a person can make: what
// gateways.driver_type may hold, but for the calculated tags' own, which their
// API makes. A new one also goes in the table's CHECK (internal/db) and in
// driver-manager's images.
var driverTypes = []string{"S7", "MODBUS_TCP", "OPC_UA", "ETHERNET_IP", "MQTT", "REDIS", "LORAWAN", "BACNET_IP", "KNX_IP",
	"MBUS", "WMBUS", "SNMP", "IEC_104", "DNP3"}

// DriverTypes lists the kinds of gateway.
func DriverTypes() []string { return slices.Clone(driverTypes) }

// CheckDriverType refuses a kind of gateway that does not exist.
func CheckDriverType(name string) error {
	if slices.Contains(driverTypes, name) {
		return nil
	}
	return fmt.Errorf("driver_type must be one of %s", strings.Join(driverTypes, ", "))
}

// CalculatedDriver is the type of the gateways that hold calculated tags
// (internal/calc): there is no device, and no driver.
const CalculatedDriver = "CALCULATED"
