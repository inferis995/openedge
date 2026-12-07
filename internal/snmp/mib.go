package snmp

import (
	"math"
	"strings"
)

// The MIB objects the driver knows by name: what a walk finds is shown and
// imported with a name, a unit and the factor the MIB's unit needs. Only
// the standard MIBs of the presets (no MIB files are loaded): SNMPv2-MIB
// system, IF-MIB ifTable, UPS-MIB (RFC 1628), ENTITY-SENSOR-MIB (RFC 3433).

// Object is a known object (a scalar's OID without .0, or a table column).
type Object struct {
	Name     string
	Unit     string
	Factor   float64
	DataType string // the tag type: REAL, INT, DINT, BOOL, STRING
	Import   bool   // part of the preset's "import everything useful"
	Column   bool   // a table column: instances are rows
}

// Preset is a set of subtrees a discovery walks.
type Preset struct {
	Key   string
	Name  string
	Roots []string
}

// Presets are the walks a discovery can ask for.
var Presets = []Preset{
	{Key: "system", Name: "System (SNMPv2-MIB)", Roots: []string{".1.3.6.1.2.1.1"}},
	{Key: "interfaces", Name: "Interfaces (IF-MIB ifTable)", Roots: []string{".1.3.6.1.2.1.2.2"}},
	{Key: "ups", Name: "UPS (UPS-MIB, RFC 1628)", Roots: []string{".1.3.6.1.2.1.33.1"}},
	{Key: "entity_sensor", Name: "Sensors (ENTITY-SENSOR-MIB)", Roots: []string{".1.3.6.1.2.1.99.1.1", ".1.3.6.1.2.1.47.1.1.1.1.7"}},
}

// PresetByKey finds a preset.
func PresetByKey(k string) (Preset, bool) {
	for _, p := range Presets {
		if p.Key == k {
			return p, true
		}
	}
	return Preset{}, false
}

const (
	upsMIB      = ".1.3.6.1.2.1.33"
	ifEntry     = ".1.3.6.1.2.1.2.2.1"
	entSensor   = ".1.3.6.1.2.1.99.1.1.1"
	entPhysName = ".1.3.6.1.2.1.47.1.1.1.1.7"
)

func obj(name, unit string, factor float64, dt string, imp, col bool) Object {
	return Object{Name: name, Unit: unit, Factor: factor, DataType: dt, Import: imp, Column: col}
}

// Known are the objects known by name, by OID.
var Known = map[string]Object{
	// SNMPv2-MIB system
	".1.3.6.1.2.1.1.1": obj("sysDescr", "", 1, "STRING", false, false),
	".1.3.6.1.2.1.1.2": obj("sysObjectID", "", 1, "STRING", false, false),
	".1.3.6.1.2.1.1.3": obj("sysUpTime", "s", 0.01, "REAL", true, false),
	".1.3.6.1.2.1.1.4": obj("sysContact", "", 1, "STRING", false, false),
	".1.3.6.1.2.1.1.5": obj("sysName", "", 1, "STRING", false, false),
	".1.3.6.1.2.1.1.6": obj("sysLocation", "", 1, "STRING", false, false),
	// IF-MIB ifTable
	ifEntry + ".1":  obj("ifIndex", "", 1, "DINT", false, true),
	ifEntry + ".2":  obj("ifDescr", "", 1, "STRING", false, true),
	ifEntry + ".3":  obj("ifType", "", 1, "INT", false, true),
	ifEntry + ".4":  obj("ifMtu", "B", 1, "DINT", false, true),
	ifEntry + ".5":  obj("ifSpeed", "bit/s", 1, "REAL", false, true),
	ifEntry + ".6":  obj("ifPhysAddress", "", 1, "STRING", false, true),
	ifEntry + ".7":  obj("ifAdminStatus", "", 1, "BOOL", false, true),
	ifEntry + ".8":  obj("ifOperStatus", "", 1, "BOOL", true, true),
	ifEntry + ".9":  obj("ifLastChange", "s", 0.01, "REAL", false, true),
	ifEntry + ".10": obj("ifInOctets", "B", 1, "REAL", true, true),
	ifEntry + ".11": obj("ifInUcastPkts", "", 1, "REAL", false, true),
	ifEntry + ".13": obj("ifInDiscards", "", 1, "REAL", false, true),
	ifEntry + ".14": obj("ifInErrors", "", 1, "REAL", true, true),
	ifEntry + ".16": obj("ifOutOctets", "B", 1, "REAL", true, true),
	ifEntry + ".17": obj("ifOutUcastPkts", "", 1, "REAL", false, true),
	ifEntry + ".19": obj("ifOutDiscards", "", 1, "REAL", false, true),
	ifEntry + ".20": obj("ifOutErrors", "", 1, "REAL", true, true),
	// UPS-MIB upsIdent
	upsMIB + ".1.1.1": obj("upsIdentManufacturer", "", 1, "STRING", false, false),
	upsMIB + ".1.1.2": obj("upsIdentModel", "", 1, "STRING", false, false),
	upsMIB + ".1.1.3": obj("upsIdentUPSSoftwareVersion", "", 1, "STRING", false, false),
	upsMIB + ".1.1.4": obj("upsIdentAgentSoftwareVersion", "", 1, "STRING", false, false),
	upsMIB + ".1.1.5": obj("upsIdentName", "", 1, "STRING", false, false),
	upsMIB + ".1.1.6": obj("upsIdentAttachedDevices", "", 1, "STRING", false, false),
	// upsBattery
	upsMIB + ".1.2.1": obj("upsBatteryStatus", "", 1, "INT", true, false),
	upsMIB + ".1.2.2": obj("upsSecondsOnBattery", "s", 1, "DINT", true, false),
	upsMIB + ".1.2.3": obj("upsEstimatedMinutesRemaining", "min", 1, "DINT", true, false),
	upsMIB + ".1.2.4": obj("upsEstimatedChargeRemaining", "%", 1, "REAL", true, false),
	upsMIB + ".1.2.5": obj("upsBatteryVoltage", "V", 0.1, "REAL", true, false),
	upsMIB + ".1.2.6": obj("upsBatteryCurrent", "A", 0.1, "REAL", true, false),
	upsMIB + ".1.2.7": obj("upsBatteryTemperature", "°C", 1, "REAL", true, false),
	// upsInput
	upsMIB + ".1.3.1":     obj("upsInputLineBads", "", 1, "DINT", true, false),
	upsMIB + ".1.3.2":     obj("upsInputNumLines", "", 1, "INT", false, false),
	upsMIB + ".1.3.3.1.2": obj("upsInputFrequency", "Hz", 0.1, "REAL", true, true),
	upsMIB + ".1.3.3.1.3": obj("upsInputVoltage", "V", 1, "REAL", true, true),
	upsMIB + ".1.3.3.1.4": obj("upsInputCurrent", "A", 0.1, "REAL", true, true),
	upsMIB + ".1.3.3.1.5": obj("upsInputTruePower", "W", 1, "REAL", true, true),
	// upsOutput
	upsMIB + ".1.4.1":     obj("upsOutputSource", "", 1, "INT", true, false),
	upsMIB + ".1.4.2":     obj("upsOutputFrequency", "Hz", 0.1, "REAL", true, false),
	upsMIB + ".1.4.3":     obj("upsOutputNumLines", "", 1, "INT", false, false),
	upsMIB + ".1.4.4.1.2": obj("upsOutputVoltage", "V", 1, "REAL", true, true),
	upsMIB + ".1.4.4.1.3": obj("upsOutputCurrent", "A", 0.1, "REAL", true, true),
	upsMIB + ".1.4.4.1.4": obj("upsOutputPower", "W", 1, "REAL", true, true),
	upsMIB + ".1.4.4.1.5": obj("upsOutputPercentLoad", "%", 1, "REAL", true, true),
	// upsBypass
	upsMIB + ".1.5.1":     obj("upsBypassFrequency", "Hz", 0.1, "REAL", false, false),
	upsMIB + ".1.5.2":     obj("upsBypassNumLines", "", 1, "INT", false, false),
	upsMIB + ".1.5.3.1.2": obj("upsBypassVoltage", "V", 1, "REAL", false, true),
	upsMIB + ".1.5.3.1.3": obj("upsBypassCurrent", "A", 0.1, "REAL", false, true),
	upsMIB + ".1.5.3.1.4": obj("upsBypassPower", "W", 1, "REAL", false, true),
	// upsAlarm
	upsMIB + ".1.6.1":     obj("upsAlarmsPresent", "", 1, "INT", true, false),
	upsMIB + ".1.6.2.1.2": obj("upsAlarmDescr", "", 1, "STRING", false, true),
	upsMIB + ".1.6.2.1.3": obj("upsAlarmTime", "", 1, "DINT", false, true),
	// upsConfig
	upsMIB + ".1.9.1": obj("upsConfigInputVoltage", "V", 1, "REAL", false, false),
	upsMIB + ".1.9.2": obj("upsConfigInputFreq", "Hz", 0.1, "REAL", false, false),
	upsMIB + ".1.9.3": obj("upsConfigOutputVoltage", "V", 1, "REAL", false, false),
	upsMIB + ".1.9.4": obj("upsConfigOutputFreq", "Hz", 0.1, "REAL", false, false),
	upsMIB + ".1.9.5": obj("upsConfigOutputVA", "VA", 1, "REAL", false, false),
	upsMIB + ".1.9.6": obj("upsConfigOutputPower", "W", 1, "REAL", false, false),
	upsMIB + ".1.9.7": obj("upsConfigLowBattTime", "min", 1, "DINT", false, false),
	// ENTITY-SENSOR-MIB entPhySensorTable
	entSensor + ".1": obj("entPhySensorType", "", 1, "INT", false, true),
	entSensor + ".2": obj("entPhySensorScale", "", 1, "INT", false, true),
	entSensor + ".3": obj("entPhySensorPrecision", "", 1, "INT", false, true),
	entSensor + ".4": obj("entPhySensorValue", "", 1, "REAL", true, true),
	entSensor + ".5": obj("entPhySensorOperStatus", "", 1, "INT", false, true),
	entPhysName:      obj("entPhysicalName", "", 1, "STRING", false, true),
}

// UPSAlarms are the well-known alarms of UPS-MIB (upsWellKnownAlarms), by
// the last number of their OID, with the severity an operator expects.
var UPSAlarms = map[string]struct{ Name, Severity string }{
	"1": {"upsAlarmBatteryBad", "warning"}, "2": {"upsAlarmOnBattery", "warning"},
	"3": {"upsAlarmLowBattery", "critical"}, "4": {"upsAlarmDepletedBattery", "critical"},
	"5": {"upsAlarmTempBad", "warning"}, "6": {"upsAlarmInputBad", "warning"},
	"7": {"upsAlarmOutputBad", "critical"}, "8": {"upsAlarmOutputOverload", "critical"},
	"9": {"upsAlarmOnBypass", "warning"}, "10": {"upsAlarmBypassBad", "warning"},
	"11": {"upsAlarmOutputOffAsRequested", "info"}, "12": {"upsAlarmUpsOffAsRequested", "info"},
	"13": {"upsAlarmChargerFailed", "warning"}, "14": {"upsAlarmUpsOutputOff", "critical"},
	"15": {"upsAlarmUpsSystemOff", "critical"}, "16": {"upsAlarmFanFailure", "warning"},
	"17": {"upsAlarmFuseFailure", "critical"}, "18": {"upsAlarmGeneralFault", "critical"},
	"19": {"upsAlarmDiagnosticTestFailed", "warning"}, "20": {"upsAlarmCommunicationsLost", "warning"},
	"21": {"upsAlarmAwaitingPower", "warning"}, "22": {"upsAlarmShutdownPending", "critical"},
	"23": {"upsAlarmShutdownImminent", "critical"}, "24": {"upsAlarmTestInProgress", "info"},
}

const upsWellKnownAlarms = upsMIB + ".1.6.3."

// Lookup finds the known object an instance OID belongs to: its object and
// the instance suffix ("" for a scalar's .0, "1" for row 1).
func Lookup(oid string) (Object, string, bool) {
	for p := oid; ; {
		i := strings.LastIndexByte(p, '.')
		if i <= 0 {
			return Object{}, "", false
		}
		p = p[:i]
		if o, ok := Known[p]; ok {
			suffix := strings.TrimPrefix(oid[len(p):], ".")
			if !o.Column && suffix == "0" {
				suffix = ""
			}
			return o, suffix, true
		}
	}
}

// NameOf names an instance OID: "upsOutputVoltage.1", "sysUpTime.0", or ""
// when unknown.
func NameOf(oid string) string {
	o, suffix, ok := Lookup(oid)
	if !ok {
		return ""
	}
	if suffix == "" {
		return o.Name + ".0"
	}
	return o.Name + "." + suffix
}

// SensorFactor and SensorUnit read ENTITY-SENSOR-MIB's columns for a row:
// value × 10^(3·(scale−9)) / 10^precision, in the unit of its type.
func SensorFactor(scale, precision int) float64 {
	if scale < 1 || scale > 17 {
		scale = 9 // units
	}
	if precision < -8 || precision > 9 {
		precision = 0
	}
	return math.Pow(10, float64(3*(scale-9)-precision))
}

// SensorUnit is the unit of an entPhySensorType.
func SensorUnit(sensorType int) (unit, dataType string) {
	switch sensorType {
	case 3, 4:
		return "V", "REAL"
	case 5:
		return "A", "REAL"
	case 6:
		return "W", "REAL"
	case 7:
		return "Hz", "REAL"
	case 8:
		return "°C", "REAL"
	case 9:
		return "%RH", "REAL"
	case 10:
		return "rpm", "REAL"
	case 11:
		return "m³/min", "REAL"
	case 12:
		return "", "BOOL"
	}
	return "", "REAL"
}
