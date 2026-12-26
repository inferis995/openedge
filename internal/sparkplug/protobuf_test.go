package sparkplug

import (
	"fmt"
	"math"
	"reflect"
	"testing"
)

func TestEncodeDecodePayload(t *testing.T) {
	// Create a test payload
	payload := &Payload{
		Timestamp: 1234567890000,
		Seq:       42,
		UUID:      "test-uuid-123",
		Metrics: []Metric{
			{
				Name:      "temperature",
				DataType:  DataTypeFloat,
				Timestamp: 1234567890000,
				Quality:   QualityGood,
				Value:     float32(23.5),
			},
			{
				Name:      "pressure",
				DataType:  DataTypeInt32,
				Timestamp: 1234567890000,
				Quality:   QualityGood,
				Value:     int32(100),
			},
			{
				Name:      "running",
				DataType:  DataTypeBoolean,
				Timestamp: 1234567890000,
				Quality:   QualityGood,
				Value:     true,
			},
			{
				Name:      "status",
				DataType:  DataTypeString,
				Timestamp: 1234567890000,
				Quality:   QualityUncert,
				Value:     "OK",
			},
		},
	}

	// Encode to Protobuf
	encoded, err := EncodePayload(payload)
	if err != nil {
		t.Fatalf("EncodePayload failed: %v", err)
	}

	t.Logf("Encoded payload size: %d bytes", len(encoded))

	// Decode back
	decoded, err := DecodePayloadProtobuf(encoded)
	if err != nil {
		t.Fatalf("DecodePayloadProtobuf failed: %v", err)
	}

	// Verify fields
	if decoded.Timestamp != payload.Timestamp {
		t.Errorf("Timestamp mismatch: got %d, want %d", decoded.Timestamp, payload.Timestamp)
	}

	if decoded.Seq != payload.Seq {
		t.Errorf("Seq mismatch: got %d, want %d", decoded.Seq, payload.Seq)
	}

	if decoded.UUID != payload.UUID {
		t.Errorf("UUID mismatch: got %s, want %s", decoded.UUID, payload.UUID)
	}

	if len(decoded.Metrics) != len(payload.Metrics) {
		t.Fatalf("Metrics count mismatch: got %d, want %d", len(decoded.Metrics), len(payload.Metrics))
	}

	// Verify each metric
	for i, m := range decoded.Metrics {
		orig := payload.Metrics[i]
		if m.Name != orig.Name {
			t.Errorf("Metric %d: Name mismatch: got %s, want %s", i, m.Name, orig.Name)
		}
		if m.DataType != orig.DataType {
			t.Errorf("Metric %d: DataType mismatch: got %d, want %d", i, m.DataType, orig.DataType)
		}
		if m.Quality != orig.Quality {
			t.Errorf("Metric %d: Quality mismatch: got %d, want %d", i, m.Quality, orig.Quality)
		}
		t.Logf("Metric %d: Name=%s, Type=%d, Value=%v, Quality=%d", i, m.Name, m.DataType, m.Value, m.Quality)
	}
}

// What a host reads is what was sent, whatever Go type it came in; a value
// the metric's type cannot hold is null, not another number.
func TestAMetricsValueComesBackAsItWasSent(t *testing.T) {
	for _, c := range []struct {
		typ      MetricDataType
		in, want interface{}
	}{
		{DataTypeBoolean, true, true},
		{DataTypeBoolean, int64(0), false},
		{DataTypeBoolean, "true", true},
		{DataTypeInt16, int64(-5), int32(-5)},
		{DataTypeInt32, 12345.0, int32(12345)},
		{DataTypeInt64, int64(math.MinInt64), int64(math.MinInt64)},
		{DataTypeUInt32, uint32(4294967295), int64(4294967295)},
		{DataTypeUInt64, uint64(math.MaxUint64), uint64(math.MaxUint64)},
		{DataTypeFloat, 23.5, float32(23.5)},
		{DataTypeDouble, 3.14159265358979, 3.14159265358979},
		{DataTypeString, "hello world", "hello world"},
		{DataTypeBytes, []byte{1, 2}, []byte{1, 2}},
		{DataTypeInt16, 40000.0, nil},
		{DataTypeFloat, math.NaN(), nil},
		{DataTypeInt32, "text", nil},
	} {
		encoded, err := EncodePayload(&Payload{Metrics: []Metric{{Name: "m", DataType: c.typ, Quality: QualityGood, Value: c.in}}})
		if err != nil {
			t.Fatal(err)
		}
		p, err := DecodePayloadProtobuf(encoded)
		if err != nil || len(p.Metrics) != 1 {
			t.Fatalf("%v: %v %v", c, p, err)
		}
		if m := p.Metrics[0]; !reflect.DeepEqual(m.Value, c.want) || m.IsNull != (c.want == nil) {
			t.Errorf("type %d, %v (%T): read back as %v (%T), null %v", c.typ, c.in, c.in, m.Value, m.Value, m.IsNull)
		}
	}
	// A host may send a negative Int16 as sixteen bits.
	if v := signed(DataTypeInt16, int32(65531)); v != int32(-5) {
		t.Errorf("an Int16 of 65531 is read as %v", v)
	}
}

func TestQualityConversion(t *testing.T) {
	// Test that quality is encoded and decoded correctly
	payload := &Payload{
		Timestamp: 1234567890000,
		Seq:       1,
		Metrics: []Metric{
			{
				Name:      "good_metric",
				DataType:  DataTypeInt32,
				Timestamp: 1234567890000,
				Quality:   QualityGood, // 192
				Value:     int32(100),
			},
			{
				Name:      "uncertain_metric",
				DataType:  DataTypeInt32,
				Timestamp: 1234567890000,
				Quality:   QualityUncert, // 64
				Value:     int32(200),
			},
			{
				Name:      "bad_metric",
				DataType:  DataTypeInt32,
				Timestamp: 1234567890000,
				Quality:   QualityBad, // 0
				Value:     int32(300),
			},
		},
	}

	encoded, err := EncodePayload(payload)
	if err != nil {
		t.Fatalf("EncodePayload failed: %v", err)
	}

	decoded, err := DecodePayloadProtobuf(encoded)
	if err != nil {
		t.Fatalf("DecodePayloadProtobuf failed: %v", err)
	}

	// Check quality values
	expected := []int32{QualityGood, QualityUncert, QualityBad}
	for i, m := range decoded.Metrics {
		if m.Quality != expected[i] {
			t.Errorf("Metric %d: Quality mismatch: got %d, want %d", i, m.Quality, expected[i])
		}
		t.Logf("Metric %d: Quality=%d", i, m.Quality)
	}
}

// A value its type cannot hold is sent as no value: wrapped around, a tank at
// 70000 l would be at 4464 for whoever receives it.
func TestAValueThatDoesNotFitIsNull(t *testing.T) {
	for _, c := range []struct {
		dt    MetricDataType
		value interface{}
		want  interface{} // nil: no value
	}{
		{DataTypeInt32, int64(1) << 31, nil},
		{DataTypeInt32, float64(-1<<31) - 1, nil},
		{DataTypeInt32, uint32(math.MaxUint32), nil},
		{DataTypeInt32, uint64(math.MaxUint64), nil},
		{DataTypeInt32, math.NaN(), nil},
		{DataTypeInt32, int64(math.MinInt32), int32(math.MinInt32)},
		{DataTypeInt32, uint16(65535), int32(65535)},
		{DataTypeInt32, -3.7, int32(-4)},
		{DataTypeUInt32, -1, nil},
		{DataTypeUInt32, float64(1 << 32), nil},
		{DataTypeUInt32, int64(math.MaxUint32), uint32(math.MaxUint32)},
		{DataTypeInt64, uint64(1) << 63, nil},
		{DataTypeInt64, math.Ldexp(1, 63), nil},
		{DataTypeInt64, int64(math.MinInt64), int64(math.MinInt64)},
		{DataTypeUInt64, int8(-1), nil},
		{DataTypeUInt64, math.Inf(1), nil},
		{DataTypeInt32, nil, nil},
	} {
		raw, err := EncodePayload(&Payload{Metrics: []Metric{{Name: "m", DataType: c.dt, Value: c.value}}})
		if err != nil {
			t.Fatal(err)
		}
		p, err := DecodePayloadProtobuf(raw)
		if err != nil {
			t.Fatal(err)
		}
		if m := p.Metrics[0]; m.IsNull != (c.want == nil) || c.want != nil && fmt.Sprint(m.Value) != fmt.Sprint(c.want) {
			t.Errorf("%v as type %d: value %v, null %v; want %v", c.value, c.dt, m.Value, m.IsNull, c.want)
		}
	}
}
