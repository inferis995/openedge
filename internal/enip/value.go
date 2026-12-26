package enip

import (
	"encoding/binary"
	"fmt"
	"math"
	"strconv"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Type is a CIP data type, as a controller names it on the wire.
type Type uint16

// The types that can be read and written.
const (
	TypeBOOL  Type = 0xC1
	TypeSINT  Type = 0xC2
	TypeINT   Type = 0xC3
	TypeDINT  Type = 0xC4
	TypeLINT  Type = 0xC5
	TypeUSINT Type = 0xC6
	TypeUINT  Type = 0xC7
	TypeUDINT Type = 0xC8
	TypeULINT Type = 0xC9
	TypeREAL  Type = 0xCA
	TypeLREAL Type = 0xCB
	TypeBYTE  Type = 0xD1
	TypeWORD  Type = 0xD2
	TypeDWORD Type = 0xD3
	TypeLWORD Type = 0xD4
	// TypeCIPString is a 16-bit length and the characters, TypeShortString an
	// 8-bit length and the characters.
	TypeCIPString   Type = 0xD0
	TypeShortString Type = 0xDA
	// TypeSTRING is the STRING of a Logix controller, and the string types
	// defined like it: a structure with the length and the characters. On the
	// wire it is a structure, known by its handle: this is the predefined one's.
	TypeSTRING Type = 0x0FCE

	typeStruct Type = 0x02A0
)

type typeInfo struct {
	name  string
	size  int // 0 for text
	holds models.DataType
	// as is the platform's type it is imported as.
	as string
}

var types = func() map[Type]typeInfo {
	m := map[Type]typeInfo{
		TypeSINT:        {"SINT", 1, models.DataType{Name: "SINT", Kind: models.KindSigned, Bits: 8, Min: math.MinInt8, Max: math.MaxInt8}, "INT"},
		TypeUSINT:       {"USINT", 1, models.DataType{Name: "USINT", Kind: models.KindUnsigned, Bits: 8, Max: math.MaxUint8}, "INT"},
		TypeBYTE:        {"BYTE", 1, models.DataType{Name: "BYTE", Kind: models.KindUnsigned, Bits: 8, Max: math.MaxUint8}, "INT"},
		TypeBOOL:        {name: "BOOL", size: 1},
		TypeINT:         {name: "INT", size: 2},
		TypeUINT:        {name: "UINT", size: 2},
		TypeWORD:        {name: "WORD", size: 2, as: "UINT"},
		TypeDINT:        {name: "DINT", size: 4},
		TypeUDINT:       {name: "UDINT", size: 4},
		TypeDWORD:       {name: "DWORD", size: 4, as: "UDINT"},
		TypeREAL:        {name: "REAL", size: 4},
		TypeLINT:        {name: "LINT", size: 8},
		TypeULINT:       {name: "ULINT", size: 8},
		TypeLWORD:       {name: "LWORD", size: 8, as: "ULINT"},
		TypeLREAL:       {name: "LREAL", size: 8},
		TypeSTRING:      {name: "STRING"},
		TypeCIPString:   {name: "CIP_STRING", as: "STRING"},
		TypeShortString: {name: "SHORT_STRING", as: "STRING"},
	}
	for t, i := range m {
		if i.as == "" {
			i.as = i.name
		}
		if i.holds.Bits == 0 {
			i.holds, _ = models.ParseDataType(i.as)
		}
		m[t] = i
	}
	return m
}()

var typeByName = func() map[string]Type {
	m := map[string]Type{"SSTRING": TypeShortString}
	for t, i := range types {
		m[i.name] = t
	}
	return m
}()

// TypeByName finds a type by its name ("DINT", "SHORT_STRING").
func TypeByName(n string) (Type, bool) {
	t, ok := typeByName[n]
	return t, ok
}

func (t Type) String() string {
	if i, ok := types[t]; ok {
		return i.name
	}
	return fmt.Sprintf("type 0x%04X", uint16(t))
}

// Size is the bytes of a value, 0 for text.
func (t Type) Size() int { return types[t].size }

func (t Type) isText() bool { return types[t].holds.Kind == models.KindString }

func (t Type) holds() models.DataType { return types[t].holds }

// TypeForDataType is the CIP type of an attribute whose address does not name
// one.
func TypeForDataType(dataType string) Type {
	if dataType == "STRING" {
		return TypeShortString
	}
	return typeByName[dataType]
}

// DataTypeFor is the platform's type that holds a CIP type.
func DataTypeFor(t Type) string { return types[t].as }

// decode reads one value, exactly as it is: a whole number never passes
// through a float.
func decode(t Type, b []byte) (interface{}, error) {
	i, ok := types[t]
	if !ok {
		return nil, mismatchf("the controller's tag is of a type that cannot be read (%s)", t)
	}
	if t.isText() {
		return decodeText(t, b)
	}
	if len(b) < i.size {
		return nil, fmt.Errorf("the device sends %d bytes for a %s", len(b), t)
	}
	var u uint64
	switch i.size {
	case 1:
		u = uint64(b[0])
	case 2:
		u = uint64(binary.LittleEndian.Uint16(b))
	case 4:
		u = uint64(binary.LittleEndian.Uint32(b))
	case 8:
		u = binary.LittleEndian.Uint64(b)
	}
	switch i.holds.Kind {
	case models.KindBool:
		return u != 0, nil
	case models.KindSigned:
		shift := 64 - 8*i.size
		return int64(u<<shift) >> shift, nil
	case models.KindFloat:
		if i.size == 4 {
			return math.Float32frombits(uint32(u)), nil
		}
		return math.Float64frombits(u), nil
	}
	return u, nil
}

func decodeText(t Type, b []byte) (interface{}, error) {
	head := textHead(t)
	if len(b) < head {
		return nil, fmt.Errorf("the device sends a text of %d bytes", len(b))
	}
	var n int
	switch t {
	case TypeShortString:
		n = int(b[0])
	case TypeCIPString:
		n = int(binary.LittleEndian.Uint16(b))
	default:
		n = int(int32(binary.LittleEndian.Uint32(b)))
	}
	if b = b[head:]; n < 0 || n > len(b) {
		return nil, fmt.Errorf("the text says it is %d characters long and has room for %d", n, len(b))
	}
	text := make([]rune, n)
	for i := range text {
		text[i] = rune(b[i])
	}
	return string(text), nil
}

// textHead is the bytes of a text's length.
func textHead(t Type) int {
	return map[Type]int{TypeShortString: 1, TypeCIPString: 2, TypeSTRING: 4}[t]
}

// bit is bit n of a whole number.
func bit(v interface{}, t Type, n int) (bool, error) {
	k := t.holds().Kind
	if (k != models.KindSigned && k != models.KindUnsigned) || n >= 8*t.Size() {
		return false, mismatchf("the controller's tag is a %s: it has no bit %d", t, n)
	}
	if i, ok := v.(int64); ok {
		return i>>n&1 == 1, nil
	}
	return v.(uint64)>>n&1 == 1, nil
}

// encode writes a value in the type the device has, and refuses one that type
// does not hold as it is.
func encode(t Type, v interface{}) ([]byte, error) {
	i, ok := types[t]
	switch {
	case !ok:
		return nil, mismatchf("the controller's tag is of a type that cannot be written (%s)", t)
	case t.isText():
		return latin1(v)
	}
	x, err := models.Coerce(v, i.holds)
	if err == nil && !same(v, x, i.holds) {
		err = fmt.Errorf("%v does not fit a %s", v, t)
	}
	if err != nil {
		return nil, fmt.Errorf("the device's value is a %s: %w", t, err)
	}
	var u uint64
	switch n := x.(type) {
	case bool:
		if n {
			u = 1
		}
	case int64:
		u = uint64(n)
	case uint64:
		u = n
	case float64:
		u = math.Float64bits(n)
		if i.size == 4 {
			u = uint64(math.Float32bits(float32(n)))
		}
	}
	return binary.LittleEndian.AppendUint64(nil, u)[:i.size], nil
}

// same says whether a value is still itself in the device's type: 12.7 in a
// DINT, 5 in a BOOL and 16777217 in a REAL are not.
func same(v, x interface{}, dt models.DataType) bool {
	if dt.Name == "REAL" {
		x = float32(x.(float64))
	}
	if _, ok := v.(float64); ok && dt.Kind == models.KindFloat {
		return models.SameValue(v, x, dt.Name)
	}
	a, isNumber := models.Number(v)
	b, _ := models.Number(x)
	return !isNumber || a == b
}

// latin1 is a text in the characters a controller has, one byte each.
func latin1(v interface{}) ([]byte, error) {
	s := fmt.Sprint(v)
	if f, ok := v.(float64); ok {
		s = strconv.FormatFloat(f, 'f', -1, 64)
	}
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xFF {
			return nil, fmt.Errorf("the character %q does not exist in a controller's text", r)
		}
		b = append(b, byte(r))
	}
	return b, nil
}
