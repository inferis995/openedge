package models

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// NormalizeWriteValue checks a value about to be written to a tag of the
// given data type and returns it in the form every driver reads: a bool for
// BOOL, a whole number in range for the integer types (a float64, or an int64
// or uint64 when a float64 cannot hold it exactly), a finite float64 for REAL
// and LREAL, a string for STRING.
//
// It runs in core-api after the engineering-unit conversion, so the value
// checked is the raw one the device will get, and again in the driver. The
// drivers convert with plain Go casts, which wrap and truncate: 40000 to an
// INT became -25536, 3.7 became 3, and a JSON null switched a coil off.
// Refusing here gives the operator the reason instead of a plant doing
// something else.
func NormalizeWriteValue(value interface{}, dataType string) (interface{}, error) {
	if value == nil {
		return nil, fmt.Errorf("no value to write")
	}
	dt, ok := ParseDataType(dataType)
	if !ok {
		return nil, fmt.Errorf("unknown data type %q", dataType)
	}
	switch dt.Kind {
	case KindBool:
		switch v := value.(type) {
		case bool:
			return v, nil
		case string:
			if b, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
				return b, nil
			}
		default:
			if f, isNumber := Number(value); isNumber && (f == 0 || f == 1) {
				return f == 1, nil
			}
		}
		return nil, fmt.Errorf("%v is not a boolean (true/false, 1/0)", value)
	case KindString:
		return Coerce(value, dt)
	case KindFloat:
		f, isNumber := Number(value)
		if !isNumber || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("%v is not a number", value)
		}
		if math.Abs(f) > dt.Max {
			return nil, fmt.Errorf("%v is out of range for %s", value, dt.Name)
		}
		return f, nil
	}
	f, ok := Number(value)
	if !ok {
		return nil, fmt.Errorf("%v is not a number", value)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
		return nil, fmt.Errorf("%v is not a whole number, as %s requires", value, dt.Name)
	}
	n, err := coerceInteger(value, dt)
	if err != nil {
		return nil, fmt.Errorf("%v is out of range for %s (%.0f..%.0f)", value, dt.Name, dt.Min, dt.Max)
	}
	const exact = 1 << 53
	if math.Abs(f) < exact {
		return f, nil
	}
	return n, nil
}

// SameValue reports whether the value read back from a device after a write
// is the one written: equal for BOOL, STRING and the integer types, within
// float32 precision for REAL and float64 precision for LREAL. Either side may
// be a bool, a Go number of any width or a numeric string, as the drivers
// read them.
func SameValue(written, read interface{}, dataType string) bool {
	dt, ok := ParseDataType(dataType)
	if !ok {
		return false
	}
	switch dt.Kind {
	case KindBool:
		w, ok1 := asBool(written)
		r, ok2 := asBool(read)
		return ok1 && ok2 && w == r
	case KindString:
		w, err1 := Coerce(written, dt)
		r, err2 := Coerce(read, dt)
		return err1 == nil && err2 == nil && w == r
	case KindFloat:
		w, ok1 := Number(written)
		r, ok2 := Number(read)
		if !ok1 || !ok2 {
			return false
		}
		diff, tol := math.Abs(w-r), 1e-6
		if dt.Bits == 64 {
			tol = 1e-12
		}
		return diff <= math.Abs(w)*tol || (dt.Bits == 32 && float32(w) == float32(r))
	}
	w, err1 := coerceInteger(written, dt)
	r, err2 := coerceInteger(read, dt)
	return err1 == nil && err2 == nil && w == r
}

func asBool(v interface{}) (bool, bool) {
	if b, ok := v.(bool); ok {
		return b, true
	}
	if f, ok := Number(v); ok {
		return f != 0, true
	}
	return false, false
}
