package bacnet

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

const serviceWriteProperty = 15

// Command priorities (clause 19.2.1). 1–6 belong to life safety, critical
// equipment and minimum on/off times; a supervisor commands from 8 (manual
// operator) down to 16.
const (
	MinSupervisorPriority = 8
	MaxPriority           = 16
)

// IsCommandable reports whether a supervisor may command this kind of
// object: outputs and values. Inputs are the field's, and life-safety objects
// (fire detection zones and points) are never commanded from here.
func IsCommandable(t uint16) bool {
	switch t {
	case ObjectAnalogOutput, ObjectAnalogValue, ObjectBinaryOutput, ObjectBinaryValue,
		ObjectMultiStateOutput, ObjectMultiStateValue, ObjectIntegerValue,
		ObjectPositiveIntValue, ObjectLargeAnalogValue, ObjectCharacterString:
		return true
	}
	return false
}

// PresentValueFor converts a value as OpenEdge holds it (a number, a bool or a
// text) into the type the object's present-value has: REAL for analog,
// ENUMERATED inactive/active for binary, Unsigned state number (from 1) for
// multi-state.
func PresentValueFor(t uint16, v interface{}) (interface{}, error) {
	if t == ObjectCharacterString {
		if s, ok := v.(string); ok {
			return s, nil
		}
		return nil, fmt.Errorf("a character-string point takes a text, not %v", v)
	}
	f, err := commandNumber(v)
	if err != nil {
		return nil, err
	}
	switch t {
	case ObjectAnalogOutput, ObjectAnalogValue:
		if math.Abs(f) > math.MaxFloat32 {
			return nil, fmt.Errorf("%v does not fit a REAL", f)
		}
		return float32(f), nil
	case ObjectLargeAnalogValue:
		return f, nil
	case ObjectBinaryOutput, ObjectBinaryValue:
		switch f {
		case 0:
			return Enumerated(0), nil
		case 1:
			return Enumerated(1), nil
		}
		return nil, fmt.Errorf("a binary point takes 0 or 1, not %v", f)
	case ObjectMultiStateOutput, ObjectMultiStateValue, ObjectPositiveIntValue:
		if f != math.Trunc(f) || f < 0 || f > math.MaxUint32 {
			return nil, fmt.Errorf("%v is not a state number", f)
		}
		if f == 0 && t != ObjectPositiveIntValue {
			return nil, fmt.Errorf("multi-state values start at 1")
		}
		return uint64(f), nil
	case ObjectIntegerValue:
		if f != math.Trunc(f) || f < math.MinInt32 || f > math.MaxInt32 {
			return nil, fmt.Errorf("%v is not a 32-bit integer", f)
		}
		return int64(f), nil
	}
	return nil, fmt.Errorf("%s points cannot be commanded", ObjectTypeName(t))
}

// commandNumber reads a commanded value as a finite number.
func commandNumber(v interface{}) (float64, error) {
	f, ok := models.Number(v)
	if _, text := v.(string); text || !ok {
		return 0, fmt.Errorf("a %T cannot be written to a BACnet point that holds a number", v)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%v is not a number a point can hold", f)
	}
	return f, nil
}

// appValue encodes one application-tagged value: nil (NULL, a release),
// bool, Enumerated, uint64, int64, float32, float64 or string.
func (e *encoder) appValue(v interface{}) error {
	switch x := v.(type) {
	case nil:
		e.bytes(0x00)
	case bool:
		if x {
			e.bytes(0x11)
		} else {
			e.bytes(0x10)
		}
	case Enumerated:
		e.appEnumerated(uint32(x))
	case uint64:
		if x > math.MaxUint32 {
			return fmt.Errorf("unsigned %d too large", x)
		}
		e.appUnsigned(uint32(x))
	case int64:
		p := signedBytes(x)
		e.tag(TagSigned, false, uint32(len(p)))
		e.bytes(p...)
	case float32:
		e.tag(TagReal, false, 4)
		e.b = binary.BigEndian.AppendUint32(e.b, math.Float32bits(x))
	case float64:
		e.tag(TagDouble, false, 8)
		e.b = binary.BigEndian.AppendUint64(e.b, math.Float64bits(x))
	case string:
		e.tag(TagCharacterString, false, uint32(len(x)+1))
		e.bytes(0)
		e.bytes([]byte(x)...)
	default:
		return fmt.Errorf("cannot encode a %T", v)
	}
	return nil
}

// signedBytes is the shortest two's complement form of v.
func signedBytes(v int64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(v))
	i := 0
	for i < 7 && (b[i] == 0x00 && b[i+1]&0x80 == 0 || b[i] == 0xFF && b[i+1]&0x80 != 0) {
		i++
	}
	return b[i:]
}

// WriteProperty writes a property. With priority 1–16 the write is a command
// in that slot of the object's priority array; value nil there relinquishes
// the slot (the object falls back to the next lower priority, or its
// relinquish default). Priority 0 writes without one.
func (c *Client) WriteProperty(ctx context.Context, dst Address, obj ObjectID, prop uint32, index *uint32, value interface{}, priority uint8) error {
	params, err := writeParams(obj, prop, index, value, priority)
	if err != nil {
		return err
	}
	_, err = c.request(ctx, dst, serviceWriteProperty, params)
	return err
}

func writeParams(obj ObjectID, prop uint32, index *uint32, value interface{}, priority uint8) ([]byte, error) {
	if priority > MaxPriority {
		return nil, fmt.Errorf("priority %d out of range 1-16", priority)
	}
	e := &encoder{}
	e.ctxObjectID(0, obj)
	e.ctxUnsigned(1, prop)
	if index != nil {
		e.ctxUnsigned(2, *index)
	}
	e.opening(3)
	if err := e.appValue(value); err != nil {
		return nil, err
	}
	e.closing(3)
	if priority > 0 {
		e.ctxUnsigned(4, uint32(priority))
	}
	return e.b, nil
}
