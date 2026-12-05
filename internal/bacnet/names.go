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
	"kilojoules": "kJ", "megajoules": "MJ", "degrees-angular": "°",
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

// PointRef is what a tag reads: a property of an object in a device.
type PointRef struct {
	Device   uint32 // device instance; MaxInstance+1 when the tag does not say
	Object   ObjectID
	Property uint32
	Index    *uint32 // array index, when the property is an array
}

// NoDevice marks a PointRef that names no device.
const NoDevice = MaxInstance + 1

// ParsePointRef reads a tag code:
//
//	[<device>/]<object-type>:<instance>[/<property>[[<index>]]]
//
// for example "1001/AI:3", "1001/analog-value:12/present-value" or
// "BV:7". The property defaults to present-value. Without a device the
// gateway's default device applies.
func ParsePointRef(code string) (PointRef, error) {
	ref := PointRef{Device: NoDevice, Property: PropPresentValue}
	parts := strings.Split(strings.TrimSpace(code), "/")
	if len(parts) > 3 || parts[0] == "" {
		return ref, fmt.Errorf("BACnet point %q: expected [device/]type:instance[/property]", code)
	}
	if !strings.Contains(parts[0], ":") {
		dev, err := strconv.ParseUint(strings.TrimSpace(parts[0]), 10, 32)
		if err != nil || dev > MaxInstance-1 {
			return ref, fmt.Errorf("BACnet point %q: device %q is not an instance number", code, parts[0])
		}
		ref.Device = uint32(dev)
		parts = parts[1:]
	}
	if len(parts) == 0 || len(parts) > 2 {
		return ref, fmt.Errorf("BACnet point %q: expected [device/]type:instance[/property]", code)
	}
	typ, inst, ok := strings.Cut(parts[0], ":")
	if !ok {
		return ref, fmt.Errorf("BACnet point %q: object %q has no instance (type:instance)", code, parts[0])
	}
	t, err := ParseObjectType(typ)
	if err != nil {
		return ref, fmt.Errorf("BACnet point %q: %w", code, err)
	}
	n, err := strconv.ParseUint(strings.TrimSpace(inst), 10, 32)
	if err != nil || n > MaxInstance {
		return ref, fmt.Errorf("BACnet point %q: instance %q out of range", code, inst)
	}
	ref.Object = ObjectID{Type: t, Instance: uint32(n)}
	if len(parts) == 2 {
		prop := parts[1]
		if i := strings.IndexByte(prop, '['); i >= 0 && strings.HasSuffix(prop, "]") {
			idx, err := strconv.ParseUint(prop[i+1:len(prop)-1], 10, 32)
			if err != nil {
				return ref, fmt.Errorf("BACnet point %q: bad array index", code)
			}
			v := uint32(idx)
			ref.Index = &v
			prop = prop[:i]
		}
		p, err := ParseProperty(prop)
		if err != nil {
			return ref, fmt.Errorf("BACnet point %q: %w", code, err)
		}
		ref.Property = p
	}
	return ref, nil
}

// Code is the canonical tag code for a point: "1001/AI:3", with the property
// only when it is not present-value.
func (r PointRef) Code() string {
	s := fmt.Sprintf("%s:%d", ObjectTypeAbbrev(r.Object.Type), r.Object.Instance)
	if r.Device != NoDevice {
		s = fmt.Sprintf("%d/%s", r.Device, s)
	}
	if r.Property != PropPresentValue || r.Index != nil {
		s += "/" + PropertyName(r.Property)
		if r.Index != nil {
			s += fmt.Sprintf("[%d]", *r.Index)
		}
	}
	return s
}

// DataTypeFor is the OpenEdge data type for an object's present-value.
func DataTypeFor(t uint16) string {
	switch t {
	case ObjectBinaryInput, ObjectBinaryOutput, ObjectBinaryValue:
		return "BOOL"
	case ObjectMultiStateInput, ObjectMultiStateOutput, ObjectMultiStateValue,
		ObjectIntegerValue, ObjectPositiveIntValue, ObjectLifeSafetyPoint, ObjectLifeSafetyZone:
		return "DINT"
	case ObjectCharacterString:
		return "STRING"
	}
	return "REAL"
}

// HasPresentValue reports whether points of this type are worth importing as
// tags: the objects that carry a measured or commanded value.
func HasPresentValue(t uint16) bool {
	switch t {
	case ObjectAnalogInput, ObjectAnalogOutput, ObjectAnalogValue,
		ObjectBinaryInput, ObjectBinaryOutput, ObjectBinaryValue,
		ObjectMultiStateInput, ObjectMultiStateOutput, ObjectMultiStateValue,
		ObjectAccumulator, ObjectIntegerValue, ObjectLargeAnalogValue, ObjectPositiveIntValue,
		ObjectCharacterString, ObjectLifeSafetyPoint, ObjectLifeSafetyZone,
		24 /* pulse-converter */, 12 /* loop */ :
		return true
	}
	return false
}
