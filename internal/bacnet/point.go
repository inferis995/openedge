package bacnet

import (
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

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
	malformed := fmt.Errorf("BACnet point %q: write it as device/type:instance, for example 1001/AI:3, with /property after it for one that is not the present value", code)
	parts := strings.Split(strings.TrimSpace(code), "/")
	if len(parts) > 3 || parts[0] == "" {
		return ref, malformed
	}
	if !strings.Contains(parts[0], ":") {
		dev, err := strconv.ParseUint(strings.TrimSpace(parts[0]), 10, 32)
		if err != nil || dev >= MaxInstance {
			return ref, fmt.Errorf("BACnet point %q: device %q is not an instance number (0 to %d)", code, parts[0], MaxInstance-1)
		}
		ref.Device = uint32(dev)
		parts = parts[1:]
	}
	if len(parts) == 0 || len(parts) > 2 {
		return ref, malformed
	}
	typ, inst, ok := strings.Cut(parts[0], ":")
	if !ok {
		return ref, malformed
	}
	t, err := ParseObjectType(typ)
	if err != nil {
		return ref, fmt.Errorf("BACnet point %q: %w", code, err)
	}
	n, err := strconv.ParseUint(strings.TrimSpace(inst), 10, 32)
	if err != nil || n >= MaxInstance {
		return ref, fmt.Errorf("BACnet point %q: instance %q is not a number from 0 to %d", code, inst, MaxInstance-1)
	}
	ref.Object = ObjectID{Type: t, Instance: uint32(n)}
	if len(parts) == 2 {
		prop := parts[1]
		if i := strings.IndexByte(prop, '['); i >= 0 && strings.HasSuffix(prop, "]") {
			idx, err := strconv.ParseUint(prop[i+1:len(prop)-1], 10, 32)
			if err != nil {
				return ref, fmt.Errorf("BACnet point %q: the index of an array is a number, as in state-text[1]", code)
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
		ObjectIntegerValue, ObjectLifeSafetyPoint, ObjectLifeSafetyZone:
		return "DINT"
	case ObjectPositiveIntValue, ObjectAccumulator:
		return "UDINT"
	case ObjectLargeAnalogValue:
		return "LREAL"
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
		ObjectPulseConverter, ObjectLoop:
		return true
	}
	return false
}

// arrays are the properties read one element at a time.
var arrays = []uint32{PropPriorityArray, PropStateText, PropObjectList, 130 /* event-time-stamps */, 351 /* event-message-texts */, propPropertyList}

// texts are the properties that hold text, or what is best read as one.
var texts = []uint32{PropObjectName, PropDescription, PropDeviceType, PropActiveText, PropInactiveText, PropStateText, PropVendorName,
	PropModelName, PropFirmwareRevision, PropApplicationSoftware, PropLocation, PropSerialNumber, PropStatusFlags, PropLocalDate,
	PropLocalTime, PropObjectIdentifier, PropObjectList, 168 /* profile-name */, 351 /* event-message-texts */}

// CheckAddress checks a tag's address against its type, for whoever is
// configuring it.
func CheckAddress(address string, dt models.DataType) error {
	ref, err := ParsePointRef(address)
	if err != nil {
		return err
	}
	return ref.Check(dt)
}

// Check says why a tag of a type cannot read this property, or nil. What the
// standard does not say (a proprietary object or property) is not judged.
func (r PointRef) Check(dt models.DataType) error {
	name, isArray := PropertyName(r.Property), slices.Contains(arrays, r.Property)
	number := dt.Kind != models.KindString
	switch {
	case r.Property == PropPresentValue:
		if r.Index != nil {
			return fmt.Errorf("%s is one value: write it without [%d]", name, *r.Index)
		}
		return checkPresentValue(r.Object.Type, dt)
	case isArray && r.Index == nil:
		return fmt.Errorf("%s is a list: name one of its elements, as %s[1]", name, name)
	case isArray && *r.Index == 0:
		if !dt.Numeric() {
			return fmt.Errorf("%s[0] is how many elements there are: make the tag a DINT", name)
		}
	case slices.Contains(texts, r.Property) && number:
		return fmt.Errorf("%s is a text: make the tag a STRING", name)
	case r.Property == PropOutOfService && !dt.Integer() && dt.Kind != models.KindBool:
		return fmt.Errorf("%s is true or false: make the tag a BOOL", name)
	}
	return nil
}

func checkPresentValue(object uint16, dt models.DataType) error {
	what, ok := "", true
	switch object {
	case ObjectBinaryInput, ObjectBinaryOutput, ObjectBinaryValue:
		what, ok = "on or off", dt.Kind == models.KindBool || dt.Integer()
	case ObjectMultiStateInput, ObjectMultiStateOutput, ObjectMultiStateValue, ObjectLifeSafetyPoint, ObjectLifeSafetyZone:
		what, ok = "the number of a state", dt.Integer()
	case ObjectAnalogInput, ObjectAnalogOutput, ObjectAnalogValue, ObjectLargeAnalogValue, ObjectLoop, ObjectPulseConverter,
		ObjectIntegerValue, ObjectPositiveIntValue, ObjectAccumulator:
		what, ok = "a number", dt.Numeric()
	case ObjectCharacterString:
		what, ok = "a text", dt.Kind == models.KindString
	}
	if !ok {
		return fmt.Errorf("the present value of %s is %s, not a %s: make the tag a %s", ObjectTypeName(object), what, dt.Name, DataTypeFor(object))
	}
	return nil
}

// Plain is a decoded value as the rest of the platform knows it: a number, a
// bool or a text; nil for NULL, which is no value.
func Plain(v interface{}) (interface{}, error) {
	switch x := v.(type) {
	case nil, bool, uint64, int64, float32, float64, string:
		return x, nil
	case Enumerated:
		return uint64(x), nil
	case ObjectID:
		return fmt.Sprintf("%s:%d", ObjectTypeAbbrev(x.Type), x.Instance), nil
	case BitString:
		return x.String(), nil
	case Date:
		return fmt.Sprintf("%s-%s-%s", wild(x.Year, 4), wild(x.Month, 2), wild(x.Day, 2)), nil
	case Time:
		return fmt.Sprintf("%s:%s:%s", wild(x.Hour, 2), wild(x.Minute, 2), wild(x.Second, 2)), nil
	case []byte:
		return hex.EncodeToString(x), nil
	case []interface{}:
		return nil, fmt.Errorf("it is a list of %d values: name one of them, as [1] after the property", len(x))
	}
	return nil, fmt.Errorf("a %T is not a value a tag can hold", v)
}

// wild is a field of a date or time, * when it says "any".
func wild(n, width int) string {
	if n == 255 {
		return "*"
	}
	return fmt.Sprintf("%0*d", width, n)
}

// String is the bits as 0 and 1, the first first.
func (b BitString) String() string {
	out := make([]byte, len(b))
	for i, on := range b {
		out[i] = '0'
		if on {
			out[i] = '1'
		}
	}
	return string(out)
}

// StatusFlags are what an object says of its present value.
type StatusFlags struct{ InAlarm, Fault, Overridden, OutOfService bool }

// StatusFlagsOf reads the status-flags property; all false when it is not
// one.
func StatusFlagsOf(v interface{}) StatusFlags {
	b, _ := v.(BitString)
	bit := func(i int) bool { return i < len(b) && b[i] }
	return StatusFlags{InAlarm: bit(0), Fault: bit(1), Overridden: bit(2), OutOfService: bit(3)}
}

// Reliabilities the driver tells apart.
const (
	ReliabilityNone          = 0  // no fault detected
	ReliabilityShortedLoop   = 5  // 1 to 5 are of the sensor and its wiring
	ReliabilityCommunication = 12 // the device has lost the one it reads from
)

var reliabilityNames = map[uint32]string{
	1: "no sensor", 2: "over range", 3: "under range", 4: "open loop", 5: "shorted loop", 6: "no output",
	7: "unreliable", 8: "process error", 9: "multi-state fault", 10: "configuration error", 12: "communication failure",
	13: "member fault", 14: "monitored object fault", 15: "tripped", 16: "lamp failure", 17: "activation failure",
	22: "proprietary command failure", 23: "faults listed", 24: "referenced object fault", 25: "state out of range",
}

// ReliabilityName is why an object is in fault, in words.
func ReliabilityName(r uint32) string {
	if n, ok := reliabilityNames[r]; ok {
		return n
	}
	return fmt.Sprintf("reliability %d", r)
}
