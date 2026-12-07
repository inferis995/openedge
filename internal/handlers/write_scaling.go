package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/calc"
	"github.com/ralph/industrial-edge-middleware/internal/dnp3"
	"github.com/ralph/industrial-edge-middleware/internal/enip"
	"github.com/ralph/industrial-edge-middleware/internal/iec104"
	"github.com/ralph/industrial-edge-middleware/internal/knx"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
	"github.com/ralph/industrial-edge-middleware/internal/snmp"
)

// There are three ways to command an output in this product — the tag write
// endpoint behind the synoptic buttons, a recipe load, and the i3X property
// write — and all three published the caller's number straight to the driver.
//
// Meanwhile the read path converts: scaling.Apply runs on every incoming value
// and its result replaces the raw one for Redis, the WebSocket feed, the
// historian and the tag shadow. So the product speaks engineering units in
// every direction except the one that moves the plant.
//
// Keeping the conversion in one function is the point. Three copies would drift,
// and the copy that drifts is the one nobody notices until a valve opens
// further than somebody asked.

// tagScalingConfig loads a tag's engineering-unit conversion.
//
// Read from the database rather than from the cache core-api keeps for the read
// path: that cache lives in package main and refreshes on a timer, and a
// setpoint written seconds after an engineer edits the range must use the new
// range, not whichever one the cache last happened to see.
func tagScalingConfig(ctx context.Context, db *sql.DB, tagID int) (scaling.Config, string, error) {
	var cfg scaling.Config
	var dataType string
	err := db.QueryRowContext(ctx, `
		SELECT scaling_enabled, scaling_raw_min, scaling_raw_max,
		       scaling_eu_min, scaling_eu_max, scaling_clamp, invert, data_type
		FROM tags WHERE id = $1`, tagID).
		Scan(&cfg.Enabled, &cfg.RawMin, &cfg.RawMax,
			&cfg.EuMin, &cfg.EuMax, &cfg.Clamp, &cfg.Invert, &dataType)
	return cfg, dataType, err
}

// ErrScalingUnknown reports that a tag's conversion could not be read, so
// whether the value needs converting is unknown.
var ErrScalingUnknown = errors.New("cannot determine the tag's engineering-unit scaling")

// toDeviceValue converts an engineering-unit value to what the device expects.
//
// Returns the value unchanged when the tag is unscaled, so a plant working in
// raw counts is unaffected. A value outside the configured engineering range is
// refused rather than clamped: silently turning an operator's 500 into 100
// reports success and leaves them believing the plant is at 500.
//
// A failed lookup is also refused, and that is worth stating because the
// tempting alternative is to shrug and send the value through. Doing so would
// command a physical output with a number that may or may not have needed
// converting — which is the defect this function exists to prevent, arriving by
// way of an error path instead. By the time this runs the caller has already
// read the same tag row successfully, so a failure here is anomalous and worth
// stopping for.
func toDeviceValue(ctx context.Context, db *sql.DB, tagID int, value interface{}) (interface{}, error) {
	cfg, dataType, err := tagScalingConfig(ctx, db, tagID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrScalingUnknown, err)
	}
	raw := value
	if cfg.Enabled {
		if raw, err = scaling.Reverse(value, cfg); err != nil {
			return nil, err
		}
		raw = roundScaledInteger(raw, dataType)
	}
	// The raw value the device gets, checked against the tag's type: the
	// drivers' casts wrap and truncate where this refuses with a reason.
	return models.NormalizeWriteValue(raw, dataType)
}

// roundScaledInteger rounds the raw value of a scaled integer tag: 50 bar on
// a 0..27648 range is 13824.0 or 13824.3, and the register holds a whole
// number either way. An unscaled integer tag is not rounded — a fraction
// typed for it is the operator's to correct, and NormalizeWriteValue says so.
func roundScaledInteger(raw interface{}, dataType string) interface{} {
	f, ok := raw.(float64)
	if !ok {
		return raw
	}
	switch dataType {
	case "INT", "DINT":
		return math.Round(f)
	}
	return raw
}

// ToDeviceValue is toDeviceValue for callers outside this package: the write
// path core-api serves on sys/write/#. That path published the caller's number
// straight to the driver, which is the defect toDeviceValue exists to prevent,
// on the one route to a PLC that had been left out.
func ToDeviceValue(ctx context.Context, db *sql.DB, tagID int, value interface{}) (interface{}, error) {
	return toDeviceValue(ctx, db, tagID, value)
}

// ErrDriverCannotWrite: the tag's gateway runs a driver that executes no
// write command.
var ErrDriverCannotWrite = errors.New("this gateway's driver does not write values")

// gatewayAcceptsWrites refuses a write to a gateway whose driver would never
// execute it, so the caller hears so instead of "Write command sent". code is
// the tag's: on a BACnet gateway it decides whether the point may be
// commanded at all.
func gatewayAcceptsWrites(ctx context.Context, db *sql.DB, gatewayID int, code string) error {
	var driverType string
	var raw []byte
	if err := db.QueryRowContext(ctx, `SELECT driver_type, connection_config FROM gateways WHERE id = $1`, gatewayID).Scan(&driverType, &raw); err != nil {
		return fmt.Errorf("%w: %v", ErrScalingUnknown, err)
	}
	if strings.EqualFold(driverType, "BACNET_IP") {
		return bacnetPointCommandable(raw, code)
	}
	if strings.EqualFold(driverType, "KNX_IP") {
		return knxPointCommandable(raw, code)
	}
	if strings.EqualFold(driverType, "SNMP") {
		return snmpPointWritable(raw, code)
	}
	if strings.EqualFold(driverType, "ETHERNET_IP") {
		return enipPointWritable(raw, code)
	}
	if strings.EqualFold(driverType, "IEC_104") {
		return iec104PointCommandable(raw, code)
	}
	if strings.EqualFold(driverType, "DNP3") {
		return dnp3PointCommandable(raw, code)
	}
	if !models.DriverWrites(driverType) {
		if strings.EqualFold(driverType, "LORAWAN") {
			return fmt.Errorf("%w (%s): send a downlink to the device instead", ErrDriverCannotWrite, driverType)
		}
		if strings.EqualFold(driverType, "MBUS") || strings.EqualFold(driverType, "WMBUS") {
			return fmt.Errorf("%w (%s): meters are read, not commanded", ErrDriverCannotWrite, driverType)
		}
		if strings.EqualFold(driverType, calc.DriverType) {
			return fmt.Errorf("%w (%s): a calculated tag is computed from its expression, not written", ErrDriverCannotWrite, driverType)
		}
		return fmt.Errorf("%w (%s)", ErrDriverCannotWrite, driverType)
	}
	return nil
}

// bacnetPointCommandable: a BACnet gateway commands only when its
// connection_config says writes_enabled, and only the present value of an
// output or a value object. Inputs are the field's; life-safety points (fire
// zones and detectors) are never commanded from a supervisor.
func bacnetPointCommandable(rawConfig []byte, code string) error {
	var m map[string]interface{}
	if err := json.Unmarshal(rawConfig, &m); err != nil {
		return fmt.Errorf("%w: connection_config: %v", ErrScalingUnknown, err)
	}
	cfg, err := bacnet.ParseGatewayConfig(m)
	if err != nil {
		return fmt.Errorf("%w (BACNET_IP): %v", ErrDriverCannotWrite, err)
	}
	if !cfg.WritesEnabled {
		return fmt.Errorf("%w (BACNET_IP): commands are off for this gateway (writes_enabled)", ErrDriverCannotWrite)
	}
	ref, err := bacnet.ParsePointRef(code)
	if err != nil {
		return fmt.Errorf("%w (BACNET_IP): %v", ErrDriverCannotWrite, err)
	}
	if ref.Property != bacnet.PropPresentValue || ref.Index != nil {
		return fmt.Errorf("%w (BACNET_IP): only a present value is commanded, not %s", ErrDriverCannotWrite, bacnet.PropertyName(ref.Property))
	}
	if !bacnet.IsCommandable(ref.Object.Type) {
		return fmt.Errorf("%w (BACNET_IP): %s points are not commanded (only outputs and values; never inputs or life safety)",
			ErrDriverCannotWrite, bacnet.ObjectTypeName(ref.Object.Type))
	}
	return nil
}

// knxPointCommandable: a KNX gateway commands only when its
// connection_config says writes_enabled, and only a tag whose code names a
// group address and a datapoint type the driver encodes.
func knxPointCommandable(rawConfig []byte, code string) error {
	var m map[string]interface{}
	if err := json.Unmarshal(rawConfig, &m); err != nil {
		return fmt.Errorf("%w: connection_config: %v", ErrScalingUnknown, err)
	}
	cfg, err := knx.ParseGatewayConfig(m)
	if err != nil {
		return fmt.Errorf("%w (KNX_IP): %v", ErrDriverCannotWrite, err)
	}
	if !cfg.WritesEnabled {
		return fmt.Errorf("%w (KNX_IP): commands are off for this gateway (writes_enabled)", ErrDriverCannotWrite)
	}
	if _, err := knx.ParsePointRef(code); err != nil {
		return fmt.Errorf("%w (KNX_IP): %v", ErrDriverCannotWrite, err)
	}
	return nil
}

// snmpPointWritable: an SNMP gateway SETs only when its connection_config
// says writes_enabled, and only an object (a trap alarm's state is the
// driver's).
func snmpPointWritable(rawConfig []byte, code string) error {
	var m map[string]interface{}
	if err := json.Unmarshal(rawConfig, &m); err != nil {
		return fmt.Errorf("%w: connection_config: %v", ErrScalingUnknown, err)
	}
	cfg, err := snmp.ParseGatewayConfig(m)
	if err != nil {
		return fmt.Errorf("%w (SNMP): %v", ErrDriverCannotWrite, err)
	}
	if !cfg.WritesEnabled {
		return fmt.Errorf("%w (SNMP): SET is off for this gateway (writes_enabled)", ErrDriverCannotWrite)
	}
	ref, err := snmp.ParsePointRef(code)
	if err != nil {
		return fmt.Errorf("%w (SNMP): %v", ErrDriverCannotWrite, err)
	}
	if ref.Trap != "" {
		return fmt.Errorf("%w (SNMP): %s is a trap alarm's state, kept by the driver", ErrDriverCannotWrite, code)
	}
	return nil
}

// enipPointWritable: an EtherNet/IP gateway writes only when its
// connection_config says writes_enabled.
func enipPointWritable(rawConfig []byte, code string) error {
	var m map[string]interface{}
	if err := json.Unmarshal(rawConfig, &m); err != nil {
		return fmt.Errorf("%w: connection_config: %v", ErrScalingUnknown, err)
	}
	cfg, err := enip.ParseGatewayConfig(m)
	if err != nil {
		return fmt.Errorf("%w (ETHERNET_IP): %v", ErrDriverCannotWrite, err)
	}
	if !cfg.WritesEnabled {
		return fmt.Errorf("%w (ETHERNET_IP): writes are off for this gateway (writes_enabled)", ErrDriverCannotWrite)
	}
	if _, err := enip.ParsePointRef(code); err != nil {
		return fmt.Errorf("%w (ETHERNET_IP): %v", ErrDriverCannotWrite, err)
	}
	return nil
}

// iec104PointCommandable: an IEC 104 gateway sends commands only when its
// connection_config says writes_enabled, and only to a point that has one
// (an integrated total has none).
func iec104PointCommandable(rawConfig []byte, code string) error {
	var m map[string]interface{}
	if err := json.Unmarshal(rawConfig, &m); err != nil {
		return fmt.Errorf("%w: connection_config: %v", ErrScalingUnknown, err)
	}
	cfg, err := iec104.ParseGatewayConfig(m)
	if err != nil {
		return fmt.Errorf("%w (IEC_104): %v", ErrDriverCannotWrite, err)
	}
	if !cfg.WritesEnabled {
		return fmt.Errorf("%w (IEC_104): commands are off for this gateway (writes_enabled)", ErrDriverCannotWrite)
	}
	ref, err := iec104.ParsePointRef(code)
	if err != nil {
		return fmt.Errorf("%w (IEC_104): %v", ErrDriverCannotWrite, err)
	}
	if ref.Kind == "it" {
		return fmt.Errorf("%w (IEC_104): %s is an integrated total: it takes no command", ErrDriverCannotWrite, code)
	}
	return nil
}

// dnp3PointCommandable: a DNP3 gateway sends commands only when its
// connection_config says writes_enabled, and only to a point with an
// output (a binary or analog output, or an input given one with >).
func dnp3PointCommandable(rawConfig []byte, code string) error {
	var m map[string]interface{}
	if err := json.Unmarshal(rawConfig, &m); err != nil {
		return fmt.Errorf("%w: connection_config: %v", ErrScalingUnknown, err)
	}
	cfg, err := dnp3.ParseGatewayConfig(m)
	if err != nil {
		return fmt.Errorf("%w (DNP3): %v", ErrDriverCannotWrite, err)
	}
	if !cfg.WritesEnabled {
		return fmt.Errorf("%w (DNP3): commands are off for this gateway (writes_enabled)", ErrDriverCannotWrite)
	}
	ref, err := dnp3.ParsePointRef(code)
	if err != nil {
		return fmt.Errorf("%w (DNP3): %v", ErrDriverCannotWrite, err)
	}
	if !ref.Writable() {
		return fmt.Errorf("%w (DNP3): %s is an input: give it an output (e.g. %s>12/0)", ErrDriverCannotWrite, code, code)
	}
	return nil
}

// GatewayAcceptsWrites is gatewayAcceptsWrites for core-api's sys/write path.
func GatewayAcceptsWrites(ctx context.Context, db *sql.DB, gatewayID int, code string) error {
	return gatewayAcceptsWrites(ctx, db, gatewayID, code)
}
