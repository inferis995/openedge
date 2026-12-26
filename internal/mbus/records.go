package mbus

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// Record is one data record of a telegram: a quantity with its unit, and which
// value of it this is (instantaneous, maximum, minimum, during an error;
// storage, tariff, subunit).
type Record struct {
	Index int `json:"index"`
	// Key is the header of the record, DIF, DIFE, VIF and VIFE in hexadecimal,
	// as the meter's data sheet has it: "0413". It names the record in a tag's
	// address wherever it stands in the telegram.
	Key         string `json:"key"`
	Quantity    string `json:"quantity"` // energy, volume, power, flow_temperature, …
	Description string `json:"description"`
	Unit        string `json:"unit"`
	// Value is an int64 or a uint64 when it is whole, a float64, a string for
	// a date, a text or an identification, nil when the record has none.
	Value    interface{} `json:"value"`
	Error    string      `json:"error,omitempty"` // why there is no value
	Function string      `json:"function"`
	Storage  uint64      `json:"storage"`
	Tariff   uint64      `json:"tariff"`
	Subunit  uint64      `json:"subunit"`
	DataType string      `json:"data_type"` // the tag type that holds it whole

	moment moment
}

// NotANumber is the Error of a record whose value is not a number: what the
// meter measures with is broken.
const NotANumber = "the value is not a number"

// CutShort is the Error of a record the telegram has only the beginning of.
const CutShort = "the telegram ends in the middle of the record"

var functions = []string{"instantaneous", "maximum", "minimum", "error"}

// ErrorState is the function of a record measured while the meter had an
// error.
const ErrorState = "error"

// ParseRecords decodes the data records of an application layer: what follows
// the header, in a wired telegram as in a wireless one. A record that does not
// decode has its Error and its place, and the others are read; more says that
// the meter has another telegram to give.
func ParseRecords(b []byte) (records []Record, more bool) {
	for len(b) > 0 {
		dif := b[0]
		switch {
		case dif == 0x2F: // filler
			b = b[1:]
			continue
		case dif == 0x1F:
			return records, true
		case dif&0x0F == 0x0F: // from here on the data is the manufacturer's own
			return records, false
		}
		r, n := parseRecord(b)
		r.Index = len(records)
		records = append(records, r)
		if r.Error == CutShort {
			return records, false
		}
		b = b[n:]
	}
	return records, false
}

// cursor reads bytes, and remembers that there were not enough.
type cursor struct {
	b   []byte
	at  int
	cut bool
}

func (c *cursor) next() byte {
	if d := c.take(1); d != nil {
		return d[0]
	}
	return 0
}

func (c *cursor) take(n int) []byte {
	if c.at+n > len(c.b) {
		c.cut, c.at = true, len(c.b)
		return nil
	}
	c.at += n
	return c.b[c.at-n : c.at]
}

func parseRecord(b []byte) (r Record, n int) {
	c := &cursor{b: b}
	field, v := r.header(c)
	r.read(c, field, &v)
	switch {
	case c.cut:
		r.Value, r.Error = nil, CutShort
	case v.missing != "":
		r.Value, r.Error = nil, "the meter answers: "+v.missing
	}
	return r, c.at
}

// header reads the header of a record: which value of what it is, and how the
// data that follows is coded.
func (r *Record) header(c *cursor) (field byte, v vib) {
	dif := c.next()
	r.Function, r.Storage = functions[dif>>4&3], uint64(dif>>6&1)
	for i, ext := 0, dif&0x80 != 0; ext && i < 10; i++ {
		e := c.next()
		r.Storage |= uint64(e&0x0F) << (1 + 4*i)
		r.Tariff |= uint64(e>>4&3) << (2 * i)
		r.Subunit |= uint64(e>>6&1) << i
		ext = e&0x80 != 0
	}
	v = parseVIB(c)
	r.Key = strings.ToUpper(hex.EncodeToString(c.b[:c.at]))
	r.Quantity, r.Description, r.Unit, r.DataType = v.quantity, v.description, v.unit, "REAL"
	return dif & 0x0F, v
}

func parseVIB(c *cursor) vib {
	var v vib
	vif := c.next()
	own := vif&0x7F == 0x7F
	switch {
	case vif == 0xFD:
		vif = c.next()
		v = find(extended, vif&0x7F, "VIF FD")
	case vif == 0xFB:
		vif = c.next()
		v = find(large, vif&0x7F, "VIF FB")
	case vif&0x7F == 0x7C: // the unit in letters
		s := latin1(c.take(int(c.next())))
		v = vib{quantity: "custom", description: s, unit: s}
	default:
		v = find(primary, vif&0x7F, "VIF")
	}
	for ext := vif&0x80 != 0; ext; {
		e := c.next()
		ext = e&0x80 != 0
		switch {
		case own || e&0x7F == 0x7F:
			own = true
		case e == 0xFC:
			e = c.next()
			ext = e&0x80 != 0
			if p := phases[e&0x7F]; p != "" {
				v.note(p)
			} else {
				v.note(fmt.Sprintf("VIFE FC %02X", e&0x7F))
			}
		default:
			v.extend(e & 0x7F)
		}
	}
	if own { // only the manufacturer knows what the bytes from here on mean, and the number
		v = vib{quantity: "manufacturer", description: "Manufacturer specific"}
	}
	return v
}

// sizes are the bytes of each data field; the variable one says its own.
var sizes = [16]int{0, 1, 2, 3, 4, 4, 6, 8, 0, 1, 2, 3, 4, 0, 6, 0}

// read reads the data field: the DIF's low half says how it is coded.
func (r *Record) read(c *cursor, field byte, v *vib) {
	if field == 0x0D {
		r.readVariable(c, v)
		return
	}
	d := c.take(sizes[field])
	if len(d) == 0 { // no data, or a selection
		return
	}
	if v.moment {
		r.when(d)
		return
	}
	switch field {
	case 0x05:
		f := math.Float32frombits(binary.LittleEndian.Uint32(d))
		if f != f || math.IsInf(float64(f), 0) {
			r.Error = NotANumber
			return
		}
		r.number(strconv.FormatFloat(float64(f), 'e', -1, 32), v)
	case 0x09, 0x0A, 0x0B, 0x0C, 0x0E:
		r.bcd(d, false, v)
	default:
		r.integer(d, v)
	}
	r.DataType = holds(field, v)
}

// holds is the smallest usual tag type that keeps every digit of a data field.
func holds(field byte, v *vib) string {
	whole := v.exp >= 0 && v.div == 0
	switch {
	case v.digits:
		return "STRING"
	case field == 0x07 && whole && v.unsigned:
		return "ULINT"
	case field == 0x07 && whole:
		return "LINT"
	case field == 0x04, field == 0x06, field == 0x07, field == 0x0C, field == 0x0E:
		return "LREAL"
	}
	return "REAL"
}

// readVariable reads a data field that begins with its length (LVAR), which
// says how it is coded too.
func (r *Record) readVariable(c *cursor, v *vib) {
	switch l := int(c.next()); {
	case v.moment && l >= 0xE0 && l <= 0xEF:
		r.when(c.take(l - 0xE0))
	case l <= 0xBF:
		r.text(latin1(c.take(l)))
	case l >= 0xC0 && l <= 0xC9:
		r.bcd(c.take(l-0xC0), false, v)
	case l >= 0xD0 && l <= 0xD9:
		r.bcd(c.take(l-0xD0), true, v)
	case l >= 0xE0 && l <= 0xEF:
		r.integer(c.take(l-0xE0), v)
	case l >= 0xF0 && l <= 0xF4:
		r.integer(c.take(4*(l-0xEC)), v)
	case l == 0xF5:
		r.integer(c.take(48), v)
	case l == 0xF6:
		r.integer(c.take(64), v)
	default: // the length of a reserved code is not known, nor where the next record starts
		c.cut = true
	}
	if _, isText := r.Value.(string); !isText {
		r.DataType = "LREAL"
	}
}

func (r *Record) when(d []byte) {
	r.moment, r.Error = parseMoment(d)
	r.text(r.moment.text)
}

func (r *Record) text(s string) {
	r.DataType = "STRING"
	if r.Error == "" {
		r.Value = s
	}
}

// latin1 is a text of the meter, last letter first, without the characters
// that are not letters.
func latin1(d []byte) string {
	var s strings.Builder
	for _, b := range slices.Backward(d) {
		if b >= 0x20 && b != 0x7F && (b < 0x80 || b >= 0xA0) {
			s.WriteRune(rune(b))
		}
	}
	return strings.TrimSpace(s.String())
}

// bcd reads a number in decimal digits. An F in front is a minus; any other
// digit beyond 9 is a code the meter shows in place of the value.
func (r *Record) bcd(d []byte, negative bool, v *vib) {
	b := slices.Clone(d)
	slices.Reverse(b)
	s := strings.ToUpper(hex.EncodeToString(b))
	digits := s
	if len(s) > 0 && s[0] == 'F' && !negative {
		digits, negative = s[1:], true
	}
	switch {
	case digits == "":
		return
	case strings.ContainsAny(digits, "ABCDEF"):
		r.Error = fmt.Sprintf("the meter shows %s in place of the value", s)
	case v.digits:
		r.text(digits)
	case negative:
		r.number("-"+digits, v)
	default:
		r.number(digits, v)
	}
}

func (r *Record) integer(d []byte, v *vib) {
	if len(d) == 0 {
		return
	}
	if len(d) > 8 {
		r.text(strings.ToUpper(hex.EncodeToString(d)))
		return
	}
	var u uint64
	for _, b := range slices.Backward(d) {
		u = u<<8 | uint64(b)
	}
	shift := 64 - 8*len(d)
	switch {
	case v.digits:
		r.text(strconv.FormatUint(u, 10))
	case v.unsigned:
		r.number(strconv.FormatUint(u, 10), v)
	case u<<shift == 1<<63: // the most negative number stands for no value
		r.Error = "the meter marks the value as not valid"
	default:
		r.number(strconv.FormatInt(int64(u<<shift)>>shift, 10), v)
	}
}

// number brings a number, written in decimal, to the unit of the record. It is
// worked out exactly: 987654 thousandths are 987.654, and the last digit of a
// counter of 64 bits stays.
func (r *Record) number(decimal string, v *vib) {
	x, ok := new(big.Rat).SetString(decimal)
	scale, ok2 := new(big.Rat).SetString(fmt.Sprintf("1e%d", v.exp))
	if !ok || !ok2 {
		r.Error = NotANumber
		return
	}
	x.Mul(x, scale)
	x.Mul(x, big.NewRat(max(v.mul, 1), max(v.div, 1)))
	switch n := x.Num(); {
	case x.IsInt() && n.IsInt64():
		r.Value = n.Int64()
	case x.IsInt() && n.IsUint64():
		r.Value = n.Uint64()
	default:
		r.Value, _ = x.Float64()
	}
}
