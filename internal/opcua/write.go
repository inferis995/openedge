package opcua

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"reflect"
	"time"

	"github.com/gopcua/opcua/ua"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Write writes a value to a point, in the type its node has on the server, and
// reads it back: the answer has the value as it was given when the node holds
// it, and otherwise what the node holds.
func (c *Client) Write(ctx context.Context, p Point, value interface{}) (Value, error) {
	if p.wrong != nil {
		return Value{}, p.wrong
	}
	t, err := c.typeOf(ctx, p)
	if err != nil {
		return Value{}, err
	}
	content, err := toType(value, t)
	if err != nil {
		return Value{}, err
	}
	wanted, err := scalar(content)
	if err != nil {
		return Value{}, err
	}
	if p.element {
		content = listOf(content)
	}
	variant, err := ua.NewVariant(content)
	if err != nil {
		return Value{}, err
	}
	// Only the value: many servers refuse a write that sets the time or the
	// status too.
	resp, err := call[*ua.WriteResponse](ctx, c, &ua.WriteRequest{NodesToWrite: []*ua.WriteValue{{
		NodeID: p.node, AttributeID: ua.AttributeIDValue, IndexRange: p.indexRange(),
		Value: &ua.DataValue{EncodingMask: ua.DataValueValue, Value: variant}}}})
	if err != nil {
		return Value{}, err
	}
	if len(resp.Results) != 1 {
		return Value{}, fmt.Errorf("the server answered with %d results to one write", len(resp.Results))
	}
	if isBad(resp.Results[0]) {
		if codeOf(resp.Results[0]) == ua.StatusBadTypeMismatch {
			c.mu.Lock()
			delete(c.types, p.String())
			c.mu.Unlock()
		}
		return Value{}, fmt.Errorf("the server refuses the write: %w", statusError(codeOf(resp.Results[0])))
	}
	// A server in front of other devices can accept a value before the device
	// has it.
	for wait := 50 * time.Millisecond; ; wait *= 2 {
		back, err := c.Read(ctx, []Point{p}, 0)
		if err != nil {
			return Value{Err: err}, nil //nolint:nilerr // it was written: that it could not be read is in the answer
		}
		if back[0].Err == nil && back[0].Value == wanted {
			back[0].Value = value
		} else if back[0].Err == nil && wait < 500*time.Millisecond {
			select {
			case <-time.After(wait):
				continue
			case <-ctx.Done():
			}
		}
		return back[0], nil
	}
}

// typeOf is the built-in type of what is written to a point. Asked once: a node
// keeps it.
func (c *Client) typeOf(ctx context.Context, p Point) (ua.TypeID, error) {
	c.mu.Lock()
	t, known := c.types[p.String()]
	c.mu.Unlock()
	if known {
		return t, nil
	}
	v, err := c.read(ctx, []*ua.ReadValueID{{NodeID: p.node, AttributeID: ua.AttributeIDDataType}, p.read()}, 0)
	if err != nil {
		return 0, err
	}
	if isBad(v[0].Status) {
		return 0, fmt.Errorf("the type of the node cannot be read: %w", statusError(codeOf(v[0].Status)))
	}
	if now := v[1].Value; now != nil && now.Type() != ua.TypeIDNull {
		if _, err := p.pick(now); err != nil {
			return 0, err
		}
		// A server that gave the whole array for one element would take the one
		// element for the whole array.
		if p.element && (!now.Has(ua.VariantArrayValues) || now.ArrayLength() > 1) {
			return 0, errors.New("the server does not let a single element of this array be written")
		}
	}
	declared := nodeIn(v[0].Value)
	switch {
	case declared != nil && declared.Namespace() == 0 && builtIn[declared.IntID()] != nil:
		t = ua.TypeID(declared.IntID()) //nolint:gosec // one of the few in builtIn
	case v[1].Value != nil && v[1].Value.Type() != ua.TypeIDNull:
		// An enumeration, a type of the vendor or a loose one (Number): it is
		// written as it is read.
		t = v[1].Value.Type()
	default:
		return 0, fmt.Errorf("the node declares the type %s and has no value yet: what to write is not known", declared)
	}
	c.mu.Lock()
	c.types[p.String()] = t
	c.mu.Unlock()
	return t, nil
}

// builtIn are the types a value can be written in, each with how Go calls it.
var builtIn = map[uint32]interface{}{
	uint32(ua.TypeIDBoolean): false, uint32(ua.TypeIDSByte): int8(0), uint32(ua.TypeIDByte): uint8(0), uint32(ua.TypeIDInt16): int16(0),
	uint32(ua.TypeIDUint16): uint16(0), uint32(ua.TypeIDInt32): int32(0), uint32(ua.TypeIDUint32): uint32(0), uint32(ua.TypeIDInt64): int64(0),
	uint32(ua.TypeIDUint64): uint64(0), uint32(ua.TypeIDFloat): float32(0), uint32(ua.TypeIDDouble): float64(0), uint32(ua.TypeIDString): "",
	uint32(ua.TypeIDDateTime): time.Time{}, uint32(ua.TypeIDGUID): &ua.GUID{}, uint32(ua.TypeIDByteString): []byte{},
	uint32(ua.TypeIDLocalizedText): &ua.LocalizedText{},
}

// integers are the limits of the whole numbers of OPC UA. The names are the
// ones an error shows; ULINT is the platform's, whose limit is not one of an
// int64.
var integers = map[ua.TypeID]models.DataType{
	ua.TypeIDSByte:  {Name: "SByte", Kind: models.KindSigned, Bits: 8, Min: math.MinInt8, Max: math.MaxInt8},
	ua.TypeIDByte:   {Name: "Byte", Kind: models.KindUnsigned, Bits: 8, Max: math.MaxUint8},
	ua.TypeIDInt16:  {Name: "Int16", Kind: models.KindSigned, Bits: 16, Min: math.MinInt16, Max: math.MaxInt16},
	ua.TypeIDUint16: {Name: "UInt16", Kind: models.KindUnsigned, Bits: 16, Max: math.MaxUint16},
	ua.TypeIDInt32:  {Name: "Int32", Kind: models.KindSigned, Bits: 32, Min: math.MinInt32, Max: math.MaxInt32},
	ua.TypeIDUint32: {Name: "UInt32", Kind: models.KindUnsigned, Bits: 32, Max: math.MaxUint32},
	ua.TypeIDInt64:  {Name: "Int64", Kind: models.KindSigned, Bits: 64, Min: math.MinInt64, Max: math.MaxInt64},
	ua.TypeIDUint64: {Name: "ULINT", Kind: models.KindUnsigned, Bits: 64, Max: math.MaxUint64},
}

// toType converts a value to a node's type, or says why it does not fit: a
// value that is not the one asked for is never written.
func toType(value interface{}, t ua.TypeID) (interface{}, error) { //nolint:gocyclo // a case for each type
	number, isNumber := models.Number(value)
	text, isText := value.(string)
	if dt, ok := integers[t]; ok {
		if isNumber && number != math.Trunc(number) {
			return nil, fmt.Errorf("the node holds whole numbers (%s): %v is not one", dt.Name, value)
		}
		n, err := models.Coerce(value, dt)
		if err != nil {
			return nil, err
		}
		return reflect.ValueOf(n).Convert(reflect.TypeOf(builtIn[uint32(t)])).Interface(), nil
	}
	switch t {
	case ua.TypeIDBoolean:
		if !isNumber || (number != 0 && number != 1) {
			return nil, fmt.Errorf("the node is a Boolean: %v is neither true nor false", value)
		}
		return number == 1, nil
	case ua.TypeIDFloat:
		f, err := models.Coerce(value, models.DataType{Name: "Float", Kind: models.KindFloat, Bits: 32})
		if err != nil {
			return nil, err
		}
		return float32(f.(float64)), nil
	case ua.TypeIDDouble:
		return models.Coerce(value, models.DataType{Name: "Double", Kind: models.KindFloat, Bits: 64})
	case ua.TypeIDString:
		return models.Coerce(value, models.DataType{Name: "String", Kind: models.KindString})
	case ua.TypeIDLocalizedText:
		s, err := models.Coerce(value, models.DataType{Name: "LocalizedText", Kind: models.KindString})
		if err != nil {
			return nil, err
		}
		return ua.NewLocalizedText(s.(string)), nil
	case ua.TypeIDDateTime:
		at, err := time.Parse(time.RFC3339Nano, text)
		if err != nil {
			return nil, fmt.Errorf("the node is a DateTime: write it as 2026-01-31T08:30:00Z, not %v", value)
		}
		// The protocol counts tenths of a microsecond.
		return at.UTC().Truncate(100 * time.Nanosecond), nil
	case ua.TypeIDGUID:
		if g := ua.NewGUID(text); isText && g != nil {
			return g, nil
		}
		return nil, fmt.Errorf("the node is a Guid: write it as 09087e75-8e5e-499b-954f-f2a9603db28a, not %v", value)
	case ua.TypeIDByteString:
		raw, err := hex.DecodeString(text)
		if err != nil || !isText {
			return nil, fmt.Errorf("the node is a ByteString: write its bytes in hexadecimal, not %v", value)
		}
		return raw, nil
	}
	return nil, fmt.Errorf("a node of type %s cannot be written", t)
}

// listOf is the array of one element that a write with an index carries.
func listOf(v interface{}) interface{} {
	if b, ok := v.(uint8); ok {
		return ua.ByteArray{b}
	}
	list := reflect.MakeSlice(reflect.SliceOf(reflect.TypeOf(v)), 1, 1)
	list.Index(0).Set(reflect.ValueOf(v))
	return list.Interface()
}
