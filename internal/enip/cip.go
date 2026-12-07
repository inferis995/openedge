package enip

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Type is a CIP data type code (CIP Vol 1 C-6.1, 1756-PM020).
type Type uint16

// The types the driver reads and writes.
const (
	TypeBOOL        Type = 0xC1
	TypeSINT        Type = 0xC2
	TypeINT         Type = 0xC3
	TypeDINT        Type = 0xC4
	TypeLINT        Type = 0xC5
	TypeUSINT       Type = 0xC6
	TypeUINT        Type = 0xC7
	TypeUDINT       Type = 0xC8
	TypeULINT       Type = 0xC9
	TypeREAL        Type = 0xCA
	TypeLREAL       Type = 0xCB
	TypeCIPString   Type = 0xD0 // UINT length, characters
	TypeBYTE        Type = 0xD1
	TypeWORD        Type = 0xD2
	TypeDWORD       Type = 0xD3
	TypeLWORD       Type = 0xD4
	TypeShortString Type = 0xDA // USINT length, characters
	// TypeSTRING is the Logix STRING structure (DINT LEN, SINT DATA[82]),
	// read as type 0x02A0 with the structure handle 0x0FCE.
	TypeSTRING Type = 0x0FCE
	// typeStruct is the abbreviated structure type of a Read Tag answer.
	typeStruct Type = 0x02A0
)

// LogixStringHandle is the structure handle of the predefined STRING.
const LogixStringHandle = 0x0FCE

var typeNames = map[Type]string{
	TypeBOOL: "BOOL", TypeSINT: "SINT", TypeINT: "INT", TypeDINT: "DINT", TypeLINT: "LINT", TypeUSINT: "USINT",
	TypeUINT: "UINT", TypeUDINT: "UDINT", TypeULINT: "ULINT", TypeREAL: "REAL", TypeLREAL: "LREAL",
	TypeCIPString: "CIP_STRING", TypeBYTE: "BYTE", TypeWORD: "WORD", TypeDWORD: "DWORD", TypeLWORD: "LWORD",
	TypeShortString: "SHORT_STRING", TypeSTRING: "STRING",
}

var typeByName = func() map[string]Type {
	m := map[string]Type{}
	for t, n := range typeNames {
		m[n] = t
	}
	m["SSTRING"] = TypeShortString
	return m
}()

// TypeByName finds a type by its name ("DINT", "SHORT_STRING").
func TypeByName(n string) (Type, bool) {
	t, ok := typeByName[n]
	return t, ok
}

func (t Type) String() string {
	if n, ok := typeNames[t]; ok {
		return n
	}
	return fmt.Sprintf("0x%04X", uint16(t))
}

// Size is the bytes of one value of an atomic type, 0 for a string.
func (t Type) Size() int {
	switch t {
	case TypeBOOL, TypeSINT, TypeUSINT, TypeBYTE:
		return 1
	case TypeINT, TypeUINT, TypeWORD:
		return 2
	case TypeDINT, TypeUDINT, TypeREAL, TypeDWORD:
		return 4
	case TypeLINT, TypeULINT, TypeLREAL, TypeLWORD:
		return 8
	}
	return 0
}

// IsString says whether the type is text.
func (t Type) IsString() bool {
	return t == TypeSTRING || t == TypeCIPString || t == TypeShortString
}

// TypeForDataType is the CIP type a tag of an OpenEdge data type reads
// when its code names none.
func TypeForDataType(dataType string) Type {
	switch strings.ToUpper(dataType) {
	case "BOOL":
		return TypeBOOL
	case "INT":
		return TypeINT
	case "DINT":
		return TypeDINT
	case "STRING":
		return TypeSTRING
	}
	return TypeREAL
}

// DataTypeFor is the OpenEdge data type that holds a CIP type.
func DataTypeFor(t Type) string {
	switch t {
	case TypeBOOL:
		return "BOOL"
	case TypeSINT, TypeINT, TypeUSINT, TypeBYTE:
		return "INT"
	case TypeDINT, TypeUINT, TypeWORD:
		return "DINT"
	case TypeSTRING, TypeCIPString, TypeShortString:
		return "STRING"
	}
	return "REAL"
}

// CIP services.
const (
	SvcGetAttributeSingle = 0x0E
	SvcSetAttributeSingle = 0x10
	SvcMultipleService    = 0x0A
	SvcReadTag            = 0x4C
	SvcWriteTag           = 0x4D
	SvcReadModifyWrite    = 0x4E
)

// StatusError is a CIP general status other than success.
type StatusError struct {
	Status   byte
	Extended []uint16
}

var statusText = map[byte]string{
	0x01: "connection failure", 0x02: "resource unavailable", 0x03: "invalid parameter value",
	0x04: "path segment error (no such tag or member)", 0x05: "path destination unknown (no such tag or object)",
	0x06: "partial transfer", 0x08: "service not supported", 0x09: "invalid attribute value",
	0x0C: "object state conflict", 0x0E: "attribute not settable", 0x0F: "privilege violation",
	0x10: "device state conflict", 0x13: "not enough data", 0x14: "attribute not supported",
	0x15: "too much data", 0x16: "object does not exist", 0x1E: "embedded service error",
	0x1F: "vendor specific error", 0x20: "invalid parameter", 0x26: "path size invalid",
}

func (e *StatusError) Error() string {
	s := statusText[e.Status]
	if s == "" {
		s = "error"
	}
	if e.Status == 0xFF && len(e.Extended) > 0 {
		switch e.Extended[0] {
		case 0x2107:
			return "CIP status 0xFF/0x2107: the type written does not match the tag's"
		case 0x2104:
			return "CIP status 0xFF/0x2104: index out of the array"
		}
	}
	return fmt.Sprintf("CIP status 0x%02X: %s", e.Status, s)
}

// IsStatus says whether err is a CIP status error with this status.
func IsStatus(err error, status byte) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Status == status
}

// Reply is one service's answer: its general status and data.
type Reply struct {
	Service byte
	Status  byte
	Ext     []uint16
	Data    []byte
}

// Err is the reply's status as an error (nil on success).
func (r *Reply) Err() error {
	if r.Status == 0 || r.Status == 0x06 {
		return nil
	}
	return &StatusError{Status: r.Status, Extended: r.Ext}
}

// ParseReply reads a message router reply (service|0x80, reserved, status,
// extended status size, extended status, data).
func ParseReply(b []byte) (Reply, error) {
	if len(b) < 4 {
		return Reply{}, fmt.Errorf("enip: a reply of %d bytes", len(b))
	}
	r := Reply{Service: b[0] &^ 0x80, Status: b[2]}
	n := int(b[3])
	if len(b) < 4+2*n {
		return Reply{}, fmt.Errorf("enip: extended status cut short")
	}
	for i := 0; i < n; i++ {
		r.Ext = append(r.Ext, binary.LittleEndian.Uint16(b[4+2*i:]))
	}
	r.Data = b[4+2*n:]
	return r, nil
}

// Request is one service request: service, path, data.
type Request struct {
	Service byte
	Path    []byte
	Data    []byte
}

// Bytes encodes the request as the message router takes it.
func (q *Request) Bytes() []byte {
	b := []byte{q.Service, byte(len(q.Path) / 2)}
	b = append(b, q.Path...)
	return append(b, q.Data...)
}

// MultipleServicePath is the message router (class 2, instance 1).
var MultipleServicePath = []byte{0x20, 0x02, 0x24, 0x01}

// MultipleServiceData packs requests for a Multiple Service Packet: the
// count, the offsets from the count, the requests.
func MultipleServiceData(reqs []Request) []byte {
	n := len(reqs)
	b := binary.LittleEndian.AppendUint16(nil, uint16(n))
	offset := 2 + 2*n
	bodies := make([][]byte, n)
	for i := range reqs {
		bodies[i] = reqs[i].Bytes()
		b = binary.LittleEndian.AppendUint16(b, uint16(offset))
		offset += len(bodies[i])
	}
	for _, body := range bodies {
		b = append(b, body...)
	}
	return b
}

// ParseMultipleService reads the data of a Multiple Service Packet's reply
// into each service's reply.
func ParseMultipleService(data []byte, want int) ([]Reply, error) {
	if len(data) < 2 {
		return nil, fmt.Errorf("enip: multiple service reply of %d bytes", len(data))
	}
	n := int(binary.LittleEndian.Uint16(data))
	if n != want {
		return nil, fmt.Errorf("enip: %d replies to %d requests", n, want)
	}
	if len(data) < 2+2*n {
		return nil, fmt.Errorf("enip: multiple service offsets cut short")
	}
	out := make([]Reply, n)
	for i := 0; i < n; i++ {
		start := int(binary.LittleEndian.Uint16(data[2+2*i:]))
		end := len(data)
		if i+1 < n {
			end = int(binary.LittleEndian.Uint16(data[2+2*(i+1):]))
		}
		if start > end || end > len(data) {
			return nil, fmt.Errorf("enip: multiple service offset %d out of the reply", start)
		}
		r, err := ParseReply(data[start:end])
		if err != nil {
			return nil, err
		}
		out[i] = r
	}
	return out, nil
}

// ReadTagRequest asks for one element.
func ReadTagRequest(path []byte) Request {
	return Request{Service: SvcReadTag, Path: path, Data: []byte{1, 0}}
}

// DecodeReadTag reads a Read Tag answer: the type, then the value.
func DecodeReadTag(data []byte) (interface{}, Type, error) {
	if len(data) < 2 {
		return nil, 0, fmt.Errorf("enip: Read Tag answer of %d bytes", len(data))
	}
	t := Type(binary.LittleEndian.Uint16(data))
	data = data[2:]
	if t == typeStruct {
		if len(data) < 2 {
			return nil, 0, fmt.Errorf("enip: structure without a handle")
		}
		handle := binary.LittleEndian.Uint16(data)
		data = data[2:]
		if handle != LogixStringHandle {
			return nil, Type(handle), fmt.Errorf("a structure (handle 0x%04X): read one of its members", handle)
		}
		t = TypeSTRING
	}
	v, err := DecodeValue(t, data)
	return v, t, err
}

// DecodeValue reads one value of a type.
func DecodeValue(t Type, b []byte) (interface{}, error) {
	if n := t.Size(); n > 0 && len(b) < n {
		return nil, fmt.Errorf("enip: %s needs %d bytes, got %d", t, n, len(b))
	}
	switch t {
	case TypeBOOL:
		return b[0] != 0, nil
	case TypeSINT:
		return float64(int8(b[0])), nil
	case TypeUSINT, TypeBYTE:
		return float64(b[0]), nil
	case TypeINT:
		return float64(int16(binary.LittleEndian.Uint16(b))), nil
	case TypeUINT, TypeWORD:
		return float64(binary.LittleEndian.Uint16(b)), nil
	case TypeDINT:
		return float64(int32(binary.LittleEndian.Uint32(b))), nil
	case TypeUDINT, TypeDWORD:
		return float64(binary.LittleEndian.Uint32(b)), nil
	case TypeLINT:
		return float64(int64(binary.LittleEndian.Uint64(b))), nil
	case TypeULINT, TypeLWORD:
		return float64(binary.LittleEndian.Uint64(b)), nil
	case TypeREAL:
		return roundFloat32(math.Float32frombits(binary.LittleEndian.Uint32(b))), nil
	case TypeLREAL:
		return math.Float64frombits(binary.LittleEndian.Uint64(b)), nil
	case TypeSTRING, TypeCIPString, TypeShortString:
		return decodeString(t, b)
	}
	return nil, fmt.Errorf("enip: type %s is not read", t)
}

func decodeString(t Type, b []byte) (interface{}, error) {
	switch t {
	case TypeSTRING:
		if len(b) < 4 {
			return nil, fmt.Errorf("enip: STRING cut short")
		}
		n := int(int32(binary.LittleEndian.Uint32(b)))
		if n < 0 || n > len(b)-4 {
			return nil, fmt.Errorf("enip: STRING of length %d in %d bytes", n, len(b)-4)
		}
		return string(b[4 : 4+n]), nil
	case TypeCIPString:
		if len(b) < 2 {
			return nil, fmt.Errorf("enip: STRING cut short")
		}
		n := int(binary.LittleEndian.Uint16(b))
		if n > len(b)-2 {
			return nil, fmt.Errorf("enip: STRING of length %d in %d bytes", n, len(b)-2)
		}
		return string(b[2 : 2+n]), nil
	}
	if len(b) < 1 || int(b[0]) > len(b)-1 {
		return nil, fmt.Errorf("enip: SHORT_STRING cut short")
	}
	return string(b[1 : 1+int(b[0])]), nil
}

// roundFloat32 is a REAL as people wrote it: 12.3 rather than
// 12.300000190734863.
func roundFloat32(f float32) float64 {
	v, err := strconv.ParseFloat(strconv.FormatFloat(float64(f), 'g', -1, 32), 64)
	if err != nil {
		return float64(f)
	}
	return v
}

// EncodeValue encodes a value as a type (what Write Tag and
// Set_Attribute_Single send).
func EncodeValue(t Type, v interface{}) ([]byte, error) {
	if t.IsString() {
		return encodeString(t, v)
	}
	f, err := toFloat(v)
	if err != nil {
		return nil, err
	}
	if t == TypeREAL || t == TypeLREAL {
		if t == TypeREAL {
			if math.Abs(f) > math.MaxFloat32 {
				return nil, fmt.Errorf("%v is out of a REAL's range", v)
			}
			return binary.LittleEndian.AppendUint32(nil, math.Float32bits(float32(f))), nil
		}
		return binary.LittleEndian.AppendUint64(nil, math.Float64bits(f)), nil
	}
	if f != math.Trunc(f) {
		return nil, fmt.Errorf("%v is not a whole number for a %s", v, t)
	}
	lo, hi := typeRange(t)
	if f < lo || f > hi {
		return nil, fmt.Errorf("%v is out of a %s's range", v, t)
	}
	switch t.Size() {
	case 1:
		if t == TypeBOOL && f != 0 {
			return []byte{0xFF}, nil
		}
		return []byte{byte(int64(f))}, nil
	case 2:
		return binary.LittleEndian.AppendUint16(nil, uint16(int64(f))), nil
	case 4:
		return binary.LittleEndian.AppendUint32(nil, uint32(int64(f))), nil
	case 8:
		if f >= 0 {
			return binary.LittleEndian.AppendUint64(nil, uint64(f)), nil
		}
		return binary.LittleEndian.AppendUint64(nil, uint64(int64(f))), nil
	}
	return nil, fmt.Errorf("type %s is not written", t)
}

// encodeString encodes text as a STRING, SHORT_STRING or CIP STRING.
func encodeString(t Type, v interface{}) ([]byte, error) {
	s := fmt.Sprint(v)
	if f, ok := v.(float64); ok {
		s = strconv.FormatFloat(f, 'f', -1, 64)
	}
	switch t {
	case TypeSTRING:
		if len(s) > 82 {
			return nil, fmt.Errorf("a STRING holds 82 characters, not %d", len(s))
		}
		b := binary.LittleEndian.AppendUint32(nil, uint32(len(s)))
		b = append(b, s...)
		return append(b, make([]byte, 82-len(s))...), nil
	case TypeShortString:
		if len(s) > 255 {
			return nil, fmt.Errorf("a SHORT_STRING holds 255 characters")
		}
		return append([]byte{byte(len(s))}, s...), nil
	default:
		if len(s) > 0xFFFF {
			return nil, fmt.Errorf("text too long")
		}
		b := append(binary.LittleEndian.AppendUint16(nil, uint16(len(s))), s...)
		if len(s)%2 == 1 {
			b = append(b, 0) // a Write Tag's data is in 16-bit words
		}
		return b, nil
	}
}

func typeRange(t Type) (float64, float64) {
	switch t {
	case TypeBOOL:
		return 0, 1
	case TypeSINT:
		return math.MinInt8, math.MaxInt8
	case TypeUSINT, TypeBYTE:
		return 0, math.MaxUint8
	case TypeINT:
		return math.MinInt16, math.MaxInt16
	case TypeUINT, TypeWORD:
		return 0, math.MaxUint16
	case TypeDINT:
		return math.MinInt32, math.MaxInt32
	case TypeUDINT, TypeDWORD:
		return 0, math.MaxUint32
	case TypeLINT:
		return math.MinInt64, math.MaxInt64
	}
	return 0, math.MaxUint64
}

func toFloat(v interface{}) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case int:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return 0, fmt.Errorf("%q is not a number", x)
		}
		return f, nil
	}
	return 0, fmt.Errorf("%v is not a number", v)
}

// WriteTagRequest writes one element of the type the controller has.
func WriteTagRequest(path []byte, t Type, v interface{}) (Request, error) {
	val, err := EncodeValue(t, v)
	if err != nil {
		return Request{}, err
	}
	var data []byte
	if t == TypeSTRING {
		data = binary.LittleEndian.AppendUint16(nil, uint16(typeStruct))
		data = binary.LittleEndian.AppendUint16(data, LogixStringHandle)
	} else {
		data = binary.LittleEndian.AppendUint16(nil, uint16(t))
	}
	data = binary.LittleEndian.AppendUint16(data, 1)
	return Request{Service: SvcWriteTag, Path: path, Data: append(data, val...)}, nil
}

// BitWriteRequest sets or clears one bit of an integer tag of the given
// size (1, 2, 4 or 8 bytes) with Read-Modify-Write: the other bits are not
// touched, whatever the program does with them meanwhile.
func BitWriteRequest(path []byte, size, bit int, on bool) (Request, error) {
	if size != 1 && size != 2 && size != 4 && size != 8 || bit < 0 || bit >= size*8 {
		return Request{}, fmt.Errorf("bit %d of a %d-byte integer", bit, size)
	}
	or := make([]byte, size)
	and := make([]byte, size)
	for i := range and {
		and[i] = 0xFF
	}
	if on {
		or[bit/8] |= 1 << (bit % 8)
	} else {
		and[bit/8] &^= 1 << (bit % 8)
	}
	data := binary.LittleEndian.AppendUint16(nil, uint16(size))
	data = append(data, or...)
	data = append(data, and...)
	return Request{Service: SvcReadModifyWrite, Path: path, Data: data}, nil
}

// Bit reads bit n of an integer value.
func Bit(v interface{}, n int) (bool, error) {
	f, ok := v.(float64)
	if !ok || n < 0 || n > 63 {
		return false, fmt.Errorf("bit %d of a %T", n, v)
	}
	if f < 0 {
		return uint64(int64(f))>>uint(n)&1 == 1, nil
	}
	return uint64(f)>>uint(n)&1 == 1, nil
}
