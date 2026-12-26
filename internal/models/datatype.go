package models

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Kind is the family a data type belongs to.
type Kind int

// The families of data types.
const (
	KindBool Kind = iota
	KindSigned
	KindUnsigned
	KindFloat
	KindString
)

// DataType is one type a tag can have: what the device holds, before the
// conversion to engineering units.
type DataType struct {
	// Name is the one the platform stores: the IEC 61131-3 name.
	Name string
	Kind Kind
	// Bits the device uses for it (0 for STRING).
	Bits int
	// Min and Max are the values it can hold (numbers only). For LINT and
	// ULINT they are the exact limits rounded to a float64.
	Min, Max float64
}

// Registers is how many 16-bit words a value takes.
func (d DataType) Registers() int {
	if d.Bits <= 16 {
		return 1
	}
	return d.Bits / 16
}

// Integer says whether the type holds whole numbers only.
func (d DataType) Integer() bool { return d.Kind == KindSigned || d.Kind == KindUnsigned }

// Numeric says whether the type holds a number (BOOL is not one).
func (d DataType) Numeric() bool { return d.Integer() || d.Kind == KindFloat }

// The types, in the order a list shows them. This is the one list: the API's
// validation, the CHECK of the tags table, the spreadsheet import, the
// drivers' decoding, the write checks and the Sparkplug type all come from
// it. There used to be five, and each accepted something different.
var dataTypes = []DataType{
	{Name: "BOOL", Kind: KindBool, Bits: 1},
	{Name: "INT", Kind: KindSigned, Bits: 16, Min: math.MinInt16, Max: math.MaxInt16},
	{Name: "UINT", Kind: KindUnsigned, Bits: 16, Max: math.MaxUint16},
	{Name: "DINT", Kind: KindSigned, Bits: 32, Min: math.MinInt32, Max: math.MaxInt32},
	{Name: "UDINT", Kind: KindUnsigned, Bits: 32, Max: math.MaxUint32},
	{Name: "LINT", Kind: KindSigned, Bits: 64, Min: math.MinInt64, Max: math.MaxInt64},
	{Name: "ULINT", Kind: KindUnsigned, Bits: 64, Max: math.MaxUint64},
	{Name: "REAL", Kind: KindFloat, Bits: 32, Min: -math.MaxFloat32, Max: math.MaxFloat32},
	{Name: "LREAL", Kind: KindFloat, Bits: 64, Min: -math.MaxFloat64, Max: math.MaxFloat64},
	{Name: "STRING", Kind: KindString},
}

// Other names for the same types, as other products and people write them.
var dataTypeAliases = map[string]string{
	"BOOLEAN": "BOOL", "BIT": "BOOL",
	"INT16": "INT", "SHORT": "INT", "SINT16": "INT",
	"UINT16": "UINT", "WORD": "UINT", "USHORT": "UINT",
	"INT32": "DINT", "LONG": "DINT",
	"UINT32": "UDINT", "DWORD": "UDINT", "ULONG": "UDINT",
	"INT64": "LINT", "UINT64": "ULINT", "LWORD": "ULINT",
	"FLOAT": "REAL", "FLOAT32": "REAL", "SINGLE": "REAL",
	"DOUBLE": "LREAL", "FLOAT64": "LREAL",
	"TEXT": "STRING", "CHAR": "STRING",
}

var dataTypeByName = func() map[string]DataType {
	m := make(map[string]DataType, len(dataTypes)+len(dataTypeAliases))
	for _, d := range dataTypes {
		m[d.Name] = d
	}
	for a, n := range dataTypeAliases {
		m[a] = m[n]
	}
	return m
}()

// ParseDataType reads a type's name, in any case, or one of its aliases.
func ParseDataType(name string) (DataType, bool) {
	if d, ok := dataTypeByName[name]; ok {
		return d, true
	}
	d, ok := dataTypeByName[strings.ToUpper(strings.TrimSpace(name))]
	return d, ok
}

// ShownType is the type of a tag's values as the platform shows them: the
// device's own, or an LREAL for what is converted to engineering units.
func ShownType(dataType string, scaled bool) DataType {
	d, ok := ParseDataType(dataType)
	if !ok || (scaled && d.Numeric()) {
		d, _ = ParseDataType("LREAL")
	}
	return d
}

// ShownTypeSQL is ShownType's name in a query, for the tags table as t.
const ShownTypeSQL = `CASE WHEN t.scaling_enabled AND t.data_type NOT IN ('BOOL', 'STRING') THEN 'LREAL' ELSE t.data_type END`

// DataTypeNames is every type's name.
func DataTypeNames() []string {
	out := make([]string, len(dataTypes))
	for i, d := range dataTypes {
		out[i] = d.Name
	}
	return out
}

// NumericDataTypeNames is every type whose values can be averaged, trended
// and forecast; withBool adds BOOL, whose values are read as 1 and 0.
func NumericDataTypeNames(withBool bool) []string {
	var out []string
	for _, d := range dataTypes {
		if d.Numeric() || (withBool && d.Kind == KindBool) {
			out = append(out, d.Name)
		}
	}
	return out
}

// SQLList is a list of names as the inside of a SQL IN (…). For names of
// this package only: they need no escaping.
func SQLList(names []string) string { return "'" + strings.Join(names, "', '") + "'" }

// NotANumberError is a reading that says it is not one: NaN or infinity.
// Drives and analysers send it on purpose, for "the sensor is broken".
type NotANumberError struct{ Value float64 }

func (e NotANumberError) Error() string {
	return fmt.Sprintf("the device sent %v: not a number", e.Value)
}

// Coerce turns a value read from a device into the type of its tag: a bool
// for BOOL, an int64 for whole numbers (a uint64 for ULINT), a finite
// float64 for REAL and LREAL, a string for STRING.
//
// It is the one conversion of the read path. Before it each driver had its
// own, and the same reading was published as true, 1 or "1" depending on the
// protocol it came through. A value that does not fit is an error, never
// a number close to it: 100000 in an INT tag is a wrong type, not -31072. A
// fraction in a whole-number tag is rounded.
//
//nolint:gocyclo // one kind of value after the other
func Coerce(value interface{}, dt DataType) (interface{}, error) {
	if value == nil {
		return nil, fmt.Errorf("no value")
	}
	switch dt.Kind {
	case KindBool:
		switch v := value.(type) {
		case bool:
			return v, nil
		case string:
			return ParseBoolText(v)
		}
		if f, ok := asFloat(value); ok {
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return nil, NotANumberError{f}
			}
			return f != 0, nil
		}
	case KindString:
		switch v := value.(type) {
		case string:
			return v, nil
		case []byte:
			return string(v), nil
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64), nil
		case float32:
			return strconv.FormatFloat(float64(v), 'f', -1, 32), nil
		}
		if _, ok := asFloat(value); ok {
			return fmt.Sprint(value), nil
		}
	case KindFloat:
		f, ok := asFloat(value)
		if !ok {
			break
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, NotANumberError{f}
		}
		if dt.Bits == 32 && math.Abs(f) > math.MaxFloat32 {
			return nil, fmt.Errorf("%v does not fit a %s", value, dt.Name)
		}
		return f, nil
	case KindSigned, KindUnsigned:
		return coerceInteger(value, dt)
	}
	return nil, fmt.Errorf("%s is not a %s: change the tag's data type", describe(value), dt.Name)
}

//nolint:gocyclo // one kind of number after the other
func coerceInteger(value interface{}, dt DataType) (interface{}, error) {
	noFit := func() error { return fmt.Errorf("%v does not fit a %s", value, dt.Name) }
	// Whole numbers first, without passing through a float64: beyond 2^53
	// that loses the last digits, which is where a meter's reading moves.
	if s, ok := value.(string); ok {
		s = strings.TrimSpace(s)
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			value = n
		} else if u, err := strconv.ParseUint(s, 10, 64); err == nil {
			value = u
		}
	}
	if u, ok := asUint(value); ok && u > math.MaxInt64 {
		if dt.Name == "ULINT" {
			return u, nil
		}
		return nil, noFit()
	}
	if n, ok := asInt(value); ok {
		if dt.Kind == KindUnsigned {
			if n < 0 || (dt.Bits < 64 && n >= 1<<dt.Bits) {
				return nil, noFit()
			}
			if dt.Name == "ULINT" {
				return uint64(n), nil
			}
			return n, nil
		}
		if dt.Bits < 64 && (n < -(1<<(dt.Bits-1)) || n >= 1<<(dt.Bits-1)) {
			return nil, noFit()
		}
		return n, nil
	}
	f, ok := asFloat(value)
	if !ok {
		return nil, fmt.Errorf("%s is not a %s: change the tag's data type", describe(value), dt.Name)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil, NotANumberError{f}
	}
	f = math.Round(f)
	switch {
	case dt.Bits == 64 && dt.Kind == KindSigned && (f < math.MinInt64 || f >= math.MaxInt64):
		return nil, noFit()
	case dt.Bits == 64 && dt.Kind == KindUnsigned && (f < 0 || f >= math.MaxUint64):
		return nil, noFit()
	case dt.Bits < 64 && (f < dt.Min || f > dt.Max):
		return nil, noFit()
	case dt.Name == "ULINT":
		return uint64(f), nil
	}
	return int64(f), nil
}

// ParseBoolText reads the text a device uses for a two-state signal.
//
// Anything outside the vocabulary is refused rather than answered. Returning
// false for an unrecognized word reports a valve as shut, a pump as stopped, a
// guard as closed. None of those look like an error; they look like the plant.
func ParseBoolText(raw string) (bool, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "true", "1", "on", "yes", "t", "y":
		return true, nil
	case "false", "0", "off", "no", "f", "n":
		return false, nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return f != 0, nil
	}
	return false, fmt.Errorf("%q is not a recognizable true or false", raw)
}

func describe(v interface{}) string {
	switch x := v.(type) {
	case string:
		if len(x) > 40 {
			x = x[:40] + "…"
		}
		return strconv.Quote(x)
	case nil:
		return "nothing"
	}
	if _, ok := asFloat(v); ok {
		return fmt.Sprint(v)
	}
	return fmt.Sprintf("a %T", v)
}

// Number reads any Go number, a bool (1 and 0) or a numeric string as a
// float64.
func Number(v interface{}) (float64, bool) { return asFloat(v) }

func asInt(v interface{}) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int8:
		return int64(n), true
	case int16:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case bool:
		if n {
			return 1, true
		}
		return 0, true
	}
	if u, ok := asUint(v); ok && u <= math.MaxInt64 {
		return int64(u), true
	}
	return 0, false
}

func asUint(v interface{}) (uint64, bool) {
	switch n := v.(type) {
	case uint:
		return uint64(n), true
	case uint8:
		return uint64(n), true
	case uint16:
		return uint64(n), true
	case uint32:
		return uint64(n), true
	case uint64:
		return n, true
	}
	return 0, false
}

func asFloat(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return shortest(n), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	}
	if i, ok := asInt(v); ok {
		return float64(i), true
	}
	if u, ok := asUint(v); ok {
		return float64(u), true
	}
	return 0, false
}

// shortest widens a float32 to the float64 with the same shortest decimal
// form: a controller's 21.3 is 21.3 on every screen and in the history, not
// 21.299999237060547.
func shortest(f float32) float64 {
	w := float64(f)
	if w == math.Trunc(w) || math.IsNaN(w) || math.IsInf(w, 0) {
		return w
	}
	if d, err := strconv.ParseFloat(strconv.FormatFloat(w, 'g', -1, 32), 64); err == nil {
		return d
	}
	return w
}
