package bacnet

import (
	"fmt"
	"strconv"
	"strings"
)

// Object types the driver names most often.
const (
	ObjectAnalogInput       = 0
	ObjectAnalogOutput      = 1
	ObjectAnalogValue       = 2
	ObjectBinaryInput       = 3
	ObjectBinaryOutput      = 4
	ObjectBinaryValue       = 5
	ObjectDevice            = 8
	ObjectMultiStateInput   = 13
	ObjectMultiStateOutput  = 14
	ObjectMultiStateValue   = 19
	ObjectAccumulator       = 23
	ObjectIntegerValue      = 45
	ObjectLargeAnalogValue  = 46
	ObjectPositiveIntValue  = 48
	ObjectCharacterString   = 40
	ObjectLifeSafetyPoint   = 21
	ObjectLifeSafetyZone    = 22
	ObjectNotificationClass = 15
	ObjectLoop              = 12
	ObjectPulseConverter    = 24
)

// Property identifiers the driver uses.
const (
	PropDescription         = 28
	PropEventState          = 36
	PropMaxAPDULength       = 62
	PropModelName           = 70
	PropObjectIdentifier    = 75
	PropObjectList          = 76
	PropObjectName          = 77
	PropObjectType          = 79
	PropOutOfService        = 81
	PropPresentValue        = 85
	PropPriorityArray       = 87
	PropRelinquishDefault   = 104
	PropReliability         = 103
	PropSegmentation        = 107
	PropStateText           = 110
	PropStatusFlags         = 111
	PropUnits               = 117
	PropVendorIdentifier    = 120
	PropVendorName          = 121
	PropActiveText          = 4
	PropInactiveText        = 46
	PropNumberOfStates      = 74
	PropFirmwareRevision    = 44
	PropApplicationSoftware = 12
	PropLocation            = 58
	PropSerialNumber        = 372
	PropDeviceType          = 31
	PropLocalDate           = 56
	PropLocalTime           = 57
)

// Short names in use on building sites (and in Siemens Desigo point lists).
var objectTypeAbbrev = map[string]uint16{
	"AI": ObjectAnalogInput, "AO": ObjectAnalogOutput, "AV": ObjectAnalogValue,
	"BI": ObjectBinaryInput, "BO": ObjectBinaryOutput, "BV": ObjectBinaryValue,
	"MI": ObjectMultiStateInput, "MO": ObjectMultiStateOutput, "MV": ObjectMultiStateValue,
	"MSI": ObjectMultiStateInput, "MSO": ObjectMultiStateOutput, "MSV": ObjectMultiStateValue,
	"DEV": ObjectDevice, "ACC": ObjectAccumulator, "IV": ObjectIntegerValue,
	"LAV": ObjectLargeAnalogValue, "PIV": ObjectPositiveIntValue, "CSV": ObjectCharacterString,
	"LSP": ObjectLifeSafetyPoint, "LSZ": ObjectLifeSafetyZone, "NC": ObjectNotificationClass,
}

var (
	objectTypeByName = reverse(objectTypeNames)
	propertyByName   = reverse(propertyNames)
)

func reverse(m map[uint32]string) map[string]uint32 {
	r := make(map[string]uint32, len(m))
	for k, v := range m {
		r[v] = k
	}
	return r
}

// ObjectTypeName is the standard name of an object type ("analog-input"), or
// "type-N" for a proprietary one.
func ObjectTypeName(t uint16) string {
	if n, ok := objectTypeNames[uint32(t)]; ok {
		return n
	}
	return fmt.Sprintf("type-%d", t)
}

// ObjectTypeAbbrev is the short name of an object type ("AI"), or its full
// name when it has none.
func ObjectTypeAbbrev(t uint16) string {
	if a, ok := preferredAbbrev[t]; ok {
		return a
	}
	return ObjectTypeName(t)
}

// preferredAbbrev is the one short name written for each type.
var preferredAbbrev = map[uint16]string{
	ObjectAnalogInput: "AI", ObjectAnalogOutput: "AO", ObjectAnalogValue: "AV",
	ObjectBinaryInput: "BI", ObjectBinaryOutput: "BO", ObjectBinaryValue: "BV",
	ObjectMultiStateInput: "MSI", ObjectMultiStateOutput: "MSO", ObjectMultiStateValue: "MSV",
	ObjectDevice: "DEV", ObjectAccumulator: "ACC", ObjectIntegerValue: "IV",
	ObjectLargeAnalogValue: "LAV", ObjectPositiveIntValue: "PIV", ObjectCharacterString: "CSV",
	ObjectLifeSafetyPoint: "LSP", ObjectLifeSafetyZone: "LSZ", ObjectNotificationClass: "NC",
}

// PropertyName is the standard name of a property ("present-value").
func PropertyName(p uint32) string {
	if n, ok := propertyNames[p]; ok {
		return n
	}
	return fmt.Sprintf("property-%d", p)
}

// UnitName is the standard name of an engineering unit ("degrees-celsius").
func UnitName(u uint32) string {
	if n, ok := unitNames[u]; ok {
		return n
	}
	return fmt.Sprintf("units-%d", u)
}

// unitSymbols are the units people expect to read on a display.
var unitSymbols = map[string]string{
	"degrees-celsius": "°C", "degrees-fahrenheit": "°F", "degrees-kelvin": "K",
	"delta-degrees-kelvin": "K", "percent": "%", "percent-relative-humidity": "%RH",
	"volts": "V", "millivolts": "mV", "kilovolts": "kV", "amperes": "A", "milliamperes": "mA",
	"watts": "W", "kilowatts": "kW", "megawatts": "MW", "watt-hours": "Wh",
	"kilowatt-hours": "kWh", "megawatt-hours": "MWh", "volt-amperes": "VA",
	"kilovolt-amperes": "kVA", "volt-amperes-reactive": "var", "kilovolt-amperes-reactive": "kvar",
	"hertz": "Hz", "pascals": "Pa", "kilopascals": "kPa", "hectopascals": "hPa", "bars": "bar",
	"millibars": "mbar", "cubic-meters-per-hour": "m³/h", "cubic-meters-per-second": "m³/s",
	"liters-per-second": "l/s", "liters-per-minute": "l/min", "liters-per-hour": "l/h",
	"cubic-meters": "m³", "liters": "l", "meters-per-second": "m/s", "revolutions-per-minute": "rpm",
	"seconds": "s", "minutes": "min", "hours": "h", "days": "d", "parts-per-million": "ppm",
	"luxes": "lx", "kilograms": "kg", "meters": "m", "millimeters": "mm", "power-factor": "cos φ",
	"pounds-force-per-square-inch": "psi", "pounds-force-per-square-inch-gauge": "psig", "pounds-force-per-square-inch-absolute": "psia",
	"grams-of-water-per-kilogram-dry-air": "g/kg", "grains-of-water-per-pound-dry-air": "gr/lb",
	"watts-per-square-meter-per-kelvin": "W/m²K", "coefficient-of-performance-seasonal": "SCOP",
	"thousand-standard-cubic-feet-per-day": "MSCFD", "million-standard-cubic-feet-per-day": "MMSCFD",
	"million-standard-cubic-feet-per-minute": "MMSCFM",
	"kilojoules":                             "kJ", "megajoules": "MJ", "degrees-angular": "°",
}

// UnitSymbol is the display symbol for a unit, its name when it has none, or
// "" for no-units.
func UnitSymbol(u uint32) string {
	n := UnitName(u)
	if n == "no-units" {
		return ""
	}
	if s, ok := unitSymbols[n]; ok {
		return s
	}
	return n
}

// ParseObjectType reads an object type: a standard name ("analog-input"), a
// camel-case one ("analogInput"), a short one ("AI") or a number.
func ParseObjectType(s string) (uint16, error) {
	s = strings.TrimSpace(s)
	if t, ok := objectTypeAbbrev[strings.ToUpper(s)]; ok {
		return t, nil
	}
	if t, ok := objectTypeByName[kebab(s)]; ok {
		return uint16(t), nil
	}
	if n, err := strconv.ParseUint(s, 10, 16); err == nil && n < 1024 {
		return uint16(n), nil
	}
	return 0, fmt.Errorf("unknown BACnet object type %q", s)
}

// ParseProperty reads a property identifier: a name or a number.
func ParseProperty(s string) (uint32, error) {
	s = strings.TrimSpace(s)
	if p, ok := propertyByName[kebab(s)]; ok {
		return p, nil
	}
	if n, err := strconv.ParseUint(s, 10, 32); err == nil && n <= MaxInstance {
		return uint32(n), nil
	}
	return 0, fmt.Errorf("unknown BACnet property %q", s)
}

// kebab turns "analogInput", "Analog Input" or "analog_input" into
// "analog-input".
func kebab(s string) string {
	var b strings.Builder
	for i, r := range s {
		switch {
		case r == '_' || r == ' ':
			b.WriteByte('-')
		case r >= 'A' && r <= 'Z':
			if i > 0 && s[i-1] >= 'a' && s[i-1] <= 'z' {
				b.WriteByte('-')
			}
			b.WriteRune(r + 'a' - 'A')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
