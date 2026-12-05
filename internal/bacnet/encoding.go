// Package bacnet is a BACnet/IP client (ASHRAE 135, Annex J): the part a
// supervisor needs to find devices on a building network and read them.
//
// What it does: Who-Is / I-Am discovery (broadcast, directed, or through a
// BBMD as a foreign device), ReadProperty and ReadPropertyMultiple, segmented
// responses, devices behind BACnet routers (DNET/DADR), and change-of-value
// subscriptions. What it does not do: act as a server for anything but the
// replies a client owes (it answers no Who-Is), or write.
package bacnet

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"unicode/utf16"
)

// Application tag numbers (clause 20.2.1.4).
const (
	TagNull            = 0
	TagBoolean         = 1
	TagUnsigned        = 2
	TagSigned          = 3
	TagReal            = 4
	TagDouble          = 5
	TagOctetString     = 6
	TagCharacterString = 7
	TagBitString       = 8
	TagEnumerated      = 9
	TagDate            = 10
	TagTime            = 11
	TagObjectID        = 12
)

// ErrMalformed is returned for a PDU that does not decode.
var ErrMalformed = errors.New("bacnet: malformed PDU")

// ObjectID is a BACnet object identifier: a 10-bit type and a 22-bit instance.
type ObjectID struct {
	Type     uint16
	Instance uint32
}

// MaxInstance is the largest instance number, and the "any device" wildcard
// in a device object identifier.
const MaxInstance = 0x3FFFFF

func (o ObjectID) encode() uint32 { return uint32(o.Type)<<22 | o.Instance&MaxInstance }

func decodeObjectID(v uint32) ObjectID {
	return ObjectID{Type: uint16(v >> 22), Instance: v & MaxInstance}
}

func (o ObjectID) String() string { return fmt.Sprintf("%s:%d", ObjectTypeName(o.Type), o.Instance) }

// BitString is a decoded BACnet bit string: bit 0 first.
type BitString []bool

// Date is a BACnet date; 255 in a field means "any".
type Date struct{ Year, Month, Day, Weekday int }

// Time is a BACnet time of day; 255 in a field means "any".
type Time struct{ Hour, Minute, Second, Hundredths int }

// Enumerated is a decoded ENUMERATED value, kept apart from Unsigned so a
// state (an enumeration) is not mistaken for a count.
type Enumerated uint32

// ---------------------------------------------------------------------------
// Encoding
// ---------------------------------------------------------------------------

type encoder struct{ b []byte }

func (e *encoder) bytes(p ...byte) { e.b = append(e.b, p...) }

// tag writes a tag header: number, class, length.
func (e *encoder) tag(num uint8, context bool, length uint32) {
	h := byte(0)
	if context {
		h |= 0x08
	}
	var ext []byte
	if num < 15 {
		h |= num << 4
	} else {
		h |= 0xF0
		ext = append(ext, num)
	}
	switch {
	case length <= 4:
		h |= byte(length)
	case length <= 253:
		h |= 5
		ext = append(ext, byte(length))
	case length <= 65535:
		h |= 5
		ext = append(ext, 254, byte(length>>8), byte(length))
	default:
		h |= 5
		ext = append(ext, 255, byte(length>>24), byte(length>>16), byte(length>>8), byte(length))
	}
	e.b = append(e.b, h)
	e.b = append(e.b, ext...)
}

func (e *encoder) opening(num uint8) {
	if num < 15 {
		e.bytes(num<<4 | 0x0E)
	} else {
		e.bytes(0xFE, num)
	}
}

func (e *encoder) closing(num uint8) {
	if num < 15 {
		e.bytes(num<<4 | 0x0F)
	} else {
		e.bytes(0xFF, num)
	}
}

// unsignedBytes is the shortest big-endian form of v (at least one byte).
func unsignedBytes(v uint32) []byte {
	switch {
	case v < 1<<8:
		return []byte{byte(v)}
	case v < 1<<16:
		return []byte{byte(v >> 8), byte(v)}
	case v < 1<<24:
		return []byte{byte(v >> 16), byte(v >> 8), byte(v)}
	}
	return []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
}

func (e *encoder) appUnsigned(v uint32) {
	p := unsignedBytes(v)
	e.tag(TagUnsigned, false, uint32(len(p)))
	e.bytes(p...)
}

func (e *encoder) appEnumerated(v uint32) {
	p := unsignedBytes(v)
	e.tag(TagEnumerated, false, uint32(len(p)))
	e.bytes(p...)
}

func (e *encoder) appObjectID(o ObjectID) {
	e.tag(TagObjectID, false, 4)
	e.b = binary.BigEndian.AppendUint32(e.b, o.encode())
}

func (e *encoder) ctxUnsigned(num uint8, v uint32) {
	p := unsignedBytes(v)
	e.tag(num, true, uint32(len(p)))
	e.bytes(p...)
}

func (e *encoder) ctxObjectID(num uint8, o ObjectID) {
	e.tag(num, true, 4)
	e.b = binary.BigEndian.AppendUint32(e.b, o.encode())
}

func (e *encoder) ctxBoolean(num uint8, v bool) {
	e.tag(num, true, 1)
	if v {
		e.bytes(1)
	} else {
		e.bytes(0)
	}
}

// ---------------------------------------------------------------------------
// Decoding
// ---------------------------------------------------------------------------

// tagHeader is a decoded tag: Opening/Closing are the constructed-data
// delimiters; for an application BOOLEAN the value is in Length.
type tagHeader struct {
	Number  uint8
	Context bool
	Opening bool
	Closing bool
	Length  uint32
}

type decoder struct {
	b   []byte
	pos int
}

func (d *decoder) done() bool { return d.pos >= len(d.b) }

func (d *decoder) byte() (byte, error) {
	if d.pos >= len(d.b) {
		return 0, ErrMalformed
	}
	c := d.b[d.pos]
	d.pos++
	return c, nil
}

func (d *decoder) take(n uint32) ([]byte, error) {
	if uint64(d.pos)+uint64(n) > uint64(len(d.b)) {
		return nil, ErrMalformed
	}
	p := d.b[d.pos : d.pos+int(n)]
	d.pos += int(n)
	return p, nil
}

// peek decodes the next tag header without consuming it.
func (d *decoder) peek() (tagHeader, error) {
	save := d.pos
	h, err := d.header()
	d.pos = save
	return h, err
}

func (d *decoder) header() (tagHeader, error) {
	c, err := d.byte()
	if err != nil {
		return tagHeader{}, err
	}
	h := tagHeader{Number: c >> 4, Context: c&0x08 != 0}
	if h.Number == 15 {
		n, err := d.byte()
		if err != nil {
			return h, err
		}
		h.Number = n
	}
	lvt := c & 0x07
	switch {
	case lvt == 6 && h.Context:
		h.Opening = true
	case lvt == 7 && h.Context:
		h.Closing = true
	case lvt == 5:
		n, err := d.byte()
		if err != nil {
			return h, err
		}
		switch n {
		case 254:
			p, err := d.take(2)
			if err != nil {
				return h, err
			}
			h.Length = uint32(binary.BigEndian.Uint16(p))
		case 255:
			p, err := d.take(4)
			if err != nil {
				return h, err
			}
			h.Length = binary.BigEndian.Uint32(p)
		default:
			h.Length = uint32(n)
		}
	default:
		h.Length = uint32(lvt)
	}
	return h, nil
}

func beUint(p []byte) uint32 {
	var v uint32
	for _, c := range p {
		v = v<<8 | uint32(c)
	}
	return v
}

// expectContext reads a context tag with the given number and returns its
// content.
func (d *decoder) expectContext(num uint8) ([]byte, error) {
	h, err := d.header()
	if err != nil {
		return nil, err
	}
	if !h.Context || h.Opening || h.Closing || h.Number != num {
		return nil, fmt.Errorf("%w: expected context tag %d", ErrMalformed, num)
	}
	return d.take(h.Length)
}

func (d *decoder) expectOpening(num uint8) error {
	h, err := d.header()
	if err != nil {
		return err
	}
	if !h.Opening || h.Number != num {
		return fmt.Errorf("%w: expected opening tag %d", ErrMalformed, num)
	}
	return nil
}

func (d *decoder) expectClosing(num uint8) error {
	h, err := d.header()
	if err != nil {
		return err
	}
	if !h.Closing || h.Number != num {
		return fmt.Errorf("%w: expected closing tag %d", ErrMalformed, num)
	}
	return nil
}

// isContext reports whether the next tag is the context tag num (primitive,
// opening or closing as asked).
func (d *decoder) isContext(num uint8, opening, closing bool) bool {
	h, err := d.peek()
	return err == nil && h.Context && h.Number == num && h.Opening == opening && h.Closing == closing
}

// appValue decodes one application-tagged value.
func (d *decoder) appValue() (interface{}, error) {
	h, err := d.header()
	if err != nil {
		return nil, err
	}
	if h.Context || h.Opening || h.Closing {
		return nil, fmt.Errorf("%w: expected an application tag", ErrMalformed)
	}
	if h.Number == TagBoolean {
		return h.Length != 0, nil
	}
	p, err := d.take(h.Length)
	if err != nil {
		return nil, err
	}
	return decodeApp(h.Number, p)
}

func decodeApp(tag uint8, p []byte) (interface{}, error) {
	switch tag {
	case TagNull:
		return nil, nil
	case TagUnsigned, TagSigned, TagReal, TagDouble, TagEnumerated:
		return decodeNumber(tag, p)
	case TagOctetString:
		return append([]byte(nil), p...), nil
	case TagCharacterString:
		return decodeCharString(p)
	case TagBitString:
		return decodeBitString(p)
	case TagDate:
		if len(p) != 4 {
			return nil, ErrMalformed
		}
		y := int(p[0])
		if y != 255 {
			y += 1900
		}
		return Date{Year: y, Month: int(p[1]), Day: int(p[2]), Weekday: int(p[3])}, nil
	case TagTime:
		if len(p) != 4 {
			return nil, ErrMalformed
		}
		return Time{Hour: int(p[0]), Minute: int(p[1]), Second: int(p[2]), Hundredths: int(p[3])}, nil
	case TagObjectID:
		if len(p) != 4 {
			return nil, ErrMalformed
		}
		return decodeObjectID(binary.BigEndian.Uint32(p)), nil
	}
	// Reserved application tags: keep the bytes.
	return append([]byte(nil), p...), nil
}

// decodeNumber decodes the numeric application types.
func decodeNumber(tag uint8, p []byte) (interface{}, error) {
	switch tag {
	case TagUnsigned:
		if len(p) == 0 || len(p) > 8 {
			return nil, ErrMalformed
		}
		var v uint64
		for _, c := range p {
			v = v<<8 | uint64(c)
		}
		return v, nil
	case TagSigned:
		if len(p) == 0 || len(p) > 8 {
			return nil, ErrMalformed
		}
		v := int64(int8(p[0]))
		for _, c := range p[1:] {
			v = v<<8 | int64(c)
		}
		return v, nil
	case TagReal:
		if len(p) != 4 {
			return nil, ErrMalformed
		}
		return math.Float32frombits(binary.BigEndian.Uint32(p)), nil
	case TagDouble:
		if len(p) != 8 {
			return nil, ErrMalformed
		}
		return math.Float64frombits(binary.BigEndian.Uint64(p)), nil
	}
	if len(p) > 4 { // enumerated
		return nil, ErrMalformed
	}
	return Enumerated(beUint(p)), nil
}

func decodeBitString(p []byte) (BitString, error) {
	if len(p) == 0 {
		return BitString{}, nil
	}
	unused := int(p[0])
	n := (len(p)-1)*8 - unused
	if n < 0 || unused > 7 {
		return nil, ErrMalformed
	}
	bits := make(BitString, n)
	for i := 0; i < n; i++ {
		bits[i] = p[1+i/8]&(0x80>>(i%8)) != 0
	}
	return bits, nil
}

// decodeCharString decodes a CharacterString: UTF-8, UCS-2, UCS-4 or
// ISO 8859-1. A DBCS or JIS string is returned as its raw bytes in hex,
// rather than as mojibake.
func decodeCharString(p []byte) (string, error) {
	if len(p) == 0 {
		return "", ErrMalformed
	}
	s := p[1:]
	switch p[0] {
	case 0: // ISO 10646 UTF-8 (formerly ANSI X3.4)
		return string(s), nil
	case 4: // UCS-2
		if len(s)%2 != 0 {
			return "", ErrMalformed
		}
		u := make([]uint16, len(s)/2)
		for i := range u {
			u[i] = binary.BigEndian.Uint16(s[2*i:])
		}
		return string(utf16.Decode(u)), nil
	case 3: // UCS-4
		if len(s)%4 != 0 {
			return "", ErrMalformed
		}
		r := make([]rune, len(s)/4)
		for i := range r {
			r[i] = rune(binary.BigEndian.Uint32(s[4*i:]))
		}
		return string(r), nil
	case 5: // ISO 8859-1
		r := make([]rune, len(s))
		for i, c := range s {
			r[i] = rune(c)
		}
		return string(r), nil
	}
	return fmt.Sprintf("%x", s), nil
}

// valuesUntilClosing decodes the application values up to the closing tag
// num, consuming it. One value is returned as itself, several as a slice.
// A constructed value (a context-tagged structure, as in a priority array
// or a log record) is skipped and represented by its raw bytes.
func (d *decoder) valuesUntilClosing(num uint8) (interface{}, error) {
	var vals []interface{}
	for {
		h, err := d.peek()
		if err != nil {
			return nil, err
		}
		if h.Closing && h.Number == num {
			_, _ = d.header()
			break
		}
		if h.Context {
			raw, serr := d.skipElement()
			if serr != nil {
				return nil, serr
			}
			vals = append(vals, raw)
			continue
		}
		v, err := d.appValue()
		if err != nil {
			return nil, err
		}
		vals = append(vals, v)
	}
	if len(vals) == 1 {
		return vals[0], nil
	}
	return vals, nil
}

// skipElement consumes one element, primitive or constructed (with what it
// encloses), and returns its encoded bytes.
func (d *decoder) skipElement() ([]byte, error) {
	start := d.pos
	h, err := d.header()
	if err != nil {
		return nil, err
	}
	switch {
	case h.Closing:
		return nil, fmt.Errorf("%w: unexpected closing tag", ErrMalformed)
	case h.Opening:
		for {
			n, err := d.peek()
			if err != nil {
				return nil, err
			}
			if n.Closing && n.Number == h.Number {
				_, _ = d.header()
				break
			}
			if _, err := d.skipElement(); err != nil {
				return nil, err
			}
		}
	case !h.Context && h.Number == TagBoolean:
		// value in the header
	default:
		if _, err := d.take(h.Length); err != nil {
			return nil, err
		}
	}
	return append([]byte(nil), d.b[start:d.pos]...), nil
}
