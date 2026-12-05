// Package mbus speaks wired M-Bus (EN 13757-3): the bus that heat, water,
// gas and electricity meters share in a building, read through a level
// converter (serial, or serial-over-TCP). A meter answers REQ_UD2 with a
// variable data structure: its identity and a list of records (energy,
// volume, power, flow, temperatures, each with its unit), decoded here.
package mbus

import (
	"errors"
	"fmt"
)

// ErrMalformed is a frame or a record that does not decode.
var ErrMalformed = errors.New("mbus: malformed")

// Control fields and addresses.
const (
	ack           = 0xE5
	cSndNKE       = 0x40
	cReqUD2       = 0x5B // FCB 0; 0x7B with FCB set
	cSndUD        = 0x73 // SND_UD, FCB set (as pyMeterBus; 0x53 is the same request)
	ciSelect      = 0x52
	AddrSecondary = 0xFD // the meter selected by secondary address
	AddrBroadcast = 0xFF
	MaxPrimary    = 250
)

// ShortFrame is 10 C A CS 16.
func ShortFrame(c, a byte) []byte {
	return []byte{0x10, c, a, c + a, 0x16}
}

// SndNKE resets the meter's link layer (and its FCB).
func SndNKE(addr byte) []byte { return ShortFrame(cSndNKE, addr) }

// ReqUD2 asks the meter's data; fcb alternates between requests for the
// next telegram of a multi-telegram answer.
func ReqUD2(addr byte, fcb bool) []byte {
	c := byte(cReqUD2)
	if fcb {
		c |= 0x20
	}
	return ShortFrame(c, addr)
}

// LongFrame is 68 L L 68 C A CI data CS 16.
func LongFrame(c, a, ci byte, data []byte) []byte {
	body := append([]byte{c, a, ci}, data...)
	f := []byte{0x68, byte(len(body)), byte(len(body)), 0x68}
	f = append(f, body...)
	var cs byte
	for _, b := range body {
		cs += b
	}
	return append(f, cs, 0x16)
}

// SelectSecondary selects the meter whose identity matches: id is eight
// digits, 'F' (or '*') for any; manufacturer, version and medium 0xFFFF,
// 0xFF, 0xFF for any.
func SelectSecondary(id string, manufacturer uint16, version, medium byte) ([]byte, error) {
	if len(id) != 8 {
		return nil, fmt.Errorf("secondary address %q: eight digits, F for any", id)
	}
	var bcd [4]byte
	for i := 0; i < 8; i++ {
		ch := id[i]
		var n byte
		switch {
		case ch >= '0' && ch <= '9':
			n = ch - '0'
		case ch == 'F' || ch == 'f' || ch == '*':
			n = 0x0F
		default:
			return nil, fmt.Errorf("secondary address %q: eight digits, F for any", id)
		}
		// Most significant digit first in the text, least significant byte
		// first on the wire.
		pos := 3 - i/2
		if i%2 == 0 {
			bcd[pos] |= n << 4
		} else {
			bcd[pos] |= n
		}
	}
	data := append(bcd[:], byte(manufacturer), byte(manufacturer>>8), version, medium)
	return LongFrame(cSndUD, AddrSecondary, ciSelect, data), nil
}

// Frame is a decoded response: a single character ACK, or a long frame.
type Frame struct {
	Ack     bool
	C, A    byte
	CI      byte
	Data    []byte // after CI
	Length  int    // bytes taken from the input
	Control byte
}

// ParseFrame reads one frame at the start of b. It returns io-style
// errNeedMore when b holds only part of one.
func ParseFrame(b []byte) (Frame, error) {
	if len(b) == 0 {
		return Frame{}, errNeedMore
	}
	switch b[0] {
	case ack:
		return Frame{Ack: true, Length: 1}, nil
	case 0x68:
		if len(b) < 4 {
			return Frame{}, errNeedMore
		}
		l := int(b[1])
		if b[2] != b[1] || b[3] != 0x68 || l < 3 {
			return Frame{}, fmt.Errorf("%w: long frame header % x", ErrMalformed, b[:4])
		}
		if len(b) < 4+l+2 {
			return Frame{}, errNeedMore
		}
		body := b[4 : 4+l]
		var cs byte
		for _, x := range body {
			cs += x
		}
		if b[4+l] != cs || b[5+l] != 0x16 {
			return Frame{}, fmt.Errorf("%w: checksum or stop byte", ErrMalformed)
		}
		return Frame{C: body[0], A: body[1], CI: body[2], Data: append([]byte(nil), body[3:]...), Length: 6 + l}, nil
	}
	return Frame{}, fmt.Errorf("%w: unexpected byte 0x%02x", ErrMalformed, b[0])
}

var errNeedMore = errors.New("mbus: incomplete frame")
