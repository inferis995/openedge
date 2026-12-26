package modbus

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Item is one value to read or write.
type Item struct {
	Address
	Type models.DataType
	// Order is the tag's byte order, "" for the gateway's.
	Order string
}

func (it *Item) registers() int { return it.Address.registers(it.Type) }

// decode makes a value of what a request read, from the item's place on: two
// bytes for each register, or one, 0 or 1, for each bit.
func (it *Item) decode(raw []byte, order string) interface{} {
	if it.Table.bits() {
		return raw[0] != 0
	}
	if it.Type.Kind == models.KindBool {
		return binary.BigEndian.Uint16(raw)>>it.Part&1 != 0
	}
	b := arrange(raw[:2*it.registers()], it.Type, order)
	if it.Type.Kind == models.KindString {
		return text(b[:it.Part])
	}
	var u uint64
	switch len(b) {
	case 2:
		u = uint64(binary.BigEndian.Uint16(b))
	case 4:
		u = uint64(binary.BigEndian.Uint32(b))
	default:
		u = binary.BigEndian.Uint64(b)
	}
	switch it.Type.Name {
	case "INT":
		return int16(u)
	case "DINT":
		return int32(u)
	case "LINT":
		return int64(u)
	case "REAL":
		return math.Float32frombits(uint32(u))
	case "LREAL":
		return math.Float64frombits(u)
	}
	return u
}

// encode is the inverse, for everything but a bit.
func (it *Item) encode(value interface{}, order string) ([]byte, error) {
	v, err := models.Coerce(value, it.Type)
	if err != nil {
		return nil, err
	}
	b := make([]byte, 2*it.registers())
	var u uint64
	switch v := v.(type) {
	case string:
		if len(v) > it.Part {
			return nil, fmt.Errorf("the text is %d characters long, and the tag holds %d", len(v), it.Part)
		}
		copy(b, v)
	case int64:
		u = uint64(v)
	case uint64:
		u = v
	case float64:
		if u = math.Float64bits(v); it.Type.Bits == 32 {
			u = uint64(math.Float32bits(float32(v)))
		}
	}
	if it.Type.Kind != models.KindString {
		for i := range b {
			b[i] = byte(u >> (8 * (len(b) - 1 - i)))
		}
	}
	return arrange(b, it.Type, order), nil
}

// arrange puts the bytes in the order of the device, or back from it: it is
// its own inverse. A device that sends numbers of two registers in another
// order sends those of one as the others do, the most significant byte first.
func arrange(raw []byte, dt models.DataType, order string) []byte {
	b := append([]byte(nil), raw...)
	isText := dt.Kind == models.KindString
	if len(b) == 2 && !isText {
		return b
	}
	if order == "BADC" || order == "DCBA" {
		for i := 0; i+1 < len(b); i += 2 {
			b[i], b[i+1] = b[i+1], b[i]
		}
	}
	// The registers of a text are in the order they are read in, whatever
	// that of the numbers.
	if (order == "CDAB" || order == "DCBA") && !isText {
		for i, j := 0, len(b)-2; i < j; i, j = i+2, j-2 {
			b[i], b[i+1], b[j], b[j+1] = b[j], b[j+1], b[i], b[i+1]
		}
	}
	return b
}

// text reads characters up to the first zero. What is not UTF-8 is Latin-1,
// which every sequence of bytes is.
func text(b []byte) string {
	s, _, _ := strings.Cut(string(b), "\x00")
	if !utf8.ValidString(s) {
		r := make([]rune, len(s))
		for i := range r {
			r[i] = rune(s[i])
		}
		s = string(r)
	}
	return strings.TrimRight(s, " ")
}
