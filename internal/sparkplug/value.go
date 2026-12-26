package sparkplug

import (
	"math"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// valueTypes are the platform's names of the Sparkplug types that hold one
// value.
var valueTypes = map[MetricDataType]string{
	DataTypeInt8: "INT", DataTypeInt16: "INT", DataTypeInt32: "DINT", DataTypeInt64: "LINT",
	DataTypeUInt8: "UINT", DataTypeUInt16: "UINT", DataTypeUInt32: "UDINT", DataTypeUInt64: "ULINT", DataTypeDateTime: "ULINT",
	DataTypeFloat: "REAL", DataTypeDouble: "LREAL", DataTypeBoolean: "BOOL", DataTypeString: "STRING", DataTypeText: "STRING",
}

// appendValue writes a metric's value in the field its type calls for. A
// value the type cannot hold is null, never another number.
func appendValue(data []byte, t MetricDataType, value interface{}) []byte {
	varint := func(field protowire.Number, v uint64) []byte {
		return protowire.AppendVarint(protowire.AppendTag(data, field, protowire.VarintType), v)
	}
	if b, ok := value.([]byte); ok && t == DataTypeBytes {
		return protowire.AppendBytes(protowire.AppendTag(data, metricBytesValueField, protowire.BytesType), b)
	}
	dt, _ := models.ParseDataType(valueTypes[t])
	v, err := models.Coerce(value, dt)
	if err != nil {
		return varint(metricIsNullField, 1)
	}
	switch v := v.(type) {
	case bool:
		return varint(metricBooleanValueField, protowire.EncodeBool(v))
	case int64:
		if dt.Bits < 64 {
			return varint(metricIntValueField, uint64(uint32(v))) // two's complement
		}
		return varint(metricLongValueField, uint64(v))
	case uint64:
		return varint(metricLongValueField, v)
	case float64:
		if dt.Bits < 64 {
			return protowire.AppendFixed32(protowire.AppendTag(data, metricFloatValueField, protowire.Fixed32Type), math.Float32bits(float32(v)))
		}
		return protowire.AppendFixed64(protowire.AppendTag(data, metricDoubleValueField, protowire.Fixed64Type), math.Float64bits(v))
	case string:
		return protowire.AppendString(protowire.AppendTag(data, metricStringValueField, protowire.BytesType), v)
	}
	return data
}

// signed reads a whole number as its type says: the wire has one field for
// the types of 32 bits and less, with and without a sign, and one for those
// of 64. A metric without its type is taken as signed (Metric.Typed).
func signed(t MetricDataType, v interface{}) interface{} {
	switch n := v.(type) {
	case int32:
		switch t {
		case DataTypeInt8:
			return int32(int8(n))
		case DataTypeInt16:
			return int32(int16(n))
		case DataTypeUInt8, DataTypeUInt16, DataTypeUInt32:
			return int64(uint32(n))
		}
	case int64:
		if t == DataTypeUInt64 || t == DataTypeDateTime {
			return uint64(n)
		}
	}
	return v
}

// TypeMatters says whether a value of type t reads otherwise without its type.
func TypeMatters(t MetricDataType) bool {
	switch t {
	case DataTypeInt8, DataTypeInt16, DataTypeUInt8, DataTypeUInt16, DataTypeUInt32, DataTypeUInt64, DataTypeDateTime:
		return true
	}
	return false
}

// Typed gives a decoded metric the type its birth declared, when it came
// without: only a birth has to say it.
func (m *Metric) Typed(t MetricDataType) {
	if m.DataType == 0 {
		m.DataType, m.Value = t, signed(t, m.Value)
	}
}
