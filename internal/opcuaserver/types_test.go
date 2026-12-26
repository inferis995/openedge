package opcuaserver

import (
	"math"
	"testing"

	"github.com/gopcua/opcua/ua"
)

func TestValuesInTheirType(t *testing.T) {
	for _, c := range []struct {
		typ      string
		in, want interface{}
	}{
		{"INT", -5.0, int16(-5)}, {"UINT", 65535.0, uint16(65535)}, {"DINT", -70000.0, int32(-70000)},
		{"UDINT", 4e9, uint32(4000000000)}, {"LINT", int64(math.MaxInt64), int64(math.MaxInt64)}, {"ULINT", uint64(math.MaxUint64), uint64(math.MaxUint64)},
		{"REAL", 1.5, 1.5}, {"LREAL", 1e300, 1e300}, {"BOOL", 1.0, true}, {"STRING", "on", "on"},
		{"INT", 70000.0, nil}, {"UINT", -1.0, nil}, {"REAL", math.NaN(), nil}, {"DINT", "abc", nil},
	} {
		got, err := convert(c.typ, c.in)
		if (err != nil) != (c.want == nil) || got != c.want {
			t.Errorf("%v as %s: %v (%T), %v", c.in, c.typ, got, got, err)
			continue
		}
		if err == nil {
			if _, err := ua.NewVariant(got); err != nil {
				t.Errorf("%s: %v", c.typ, err)
			}
		}
	}
	if dv := dataValue("INT", Value{V: 70000.0, OK: true}); dv.Status == ua.StatusGood {
		t.Error("a value that does not fit is good")
	}
}

func TestWrittenValues(t *testing.T) {
	for _, c := range []struct {
		typ  string
		in   interface{}
		want ua.StatusCode
	}{
		{"INT", int32(12), ua.StatusOK}, {"INT", 12.5, ua.StatusBadOutOfRange}, {"INT", int32(70000), ua.StatusBadOutOfRange},
		{"UINT", int16(-1), ua.StatusBadOutOfRange}, {"ULINT", uint64(math.MaxUint64), ua.StatusOK}, {"LINT", uint64(math.MaxUint64), ua.StatusBadOutOfRange},
		{"REAL", float32(2.5), ua.StatusOK}, {"REAL", math.NaN(), ua.StatusBadTypeMismatch}, {"REAL", true, ua.StatusBadTypeMismatch},
		{"BOOL", true, ua.StatusOK}, {"BOOL", int16(1), ua.StatusBadTypeMismatch}, {"STRING", "x", ua.StatusOK}, {"REAL", "2", ua.StatusBadTypeMismatch},
	} {
		if _, got := writeValue(&Point{DataType: c.typ}, ua.MustVariant(c.in)); got != c.want {
			t.Errorf("%v on a %s: %v, want %v", c.in, c.typ, got, c.want)
		}
	}
}
