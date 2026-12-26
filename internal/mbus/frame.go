// Package mbus speaks wired M-Bus (EN 13757-2 and -3): the bus that heat,
// water, gas and electricity meters share in a building, read through a level
// converter. A meter answers a request with its identity and a list of records
// (energy, volume, power, flow, temperatures), each with its unit; wireless
// meters send the same records (internal/wmbus).
package mbus

import (
	"errors"
	"fmt"
	"strings"
)

// The control fields and the addresses.
const (
	ack           = 0xE5
	cSndNKE       = 0x40
	cReqUD2       = 0x5B
	cSndUD        = 0x73
	fcb           = 0x20 // the bit that alternates, so that a meter tells a new request from a repeated one
	ciSelect      = 0x52
	addrSecondary = 0xFD // the meter selected by its secondary address
	MaxPrimary    = 250
)

func shortFrame(c, a byte) []byte { return []byte{0x10, c, a, c + a, 0x16} }

func longFrame(c, a, ci byte, data []byte) []byte {
	body := append([]byte{c, a, ci}, data...)
	f := append([]byte{0x68, byte(len(body)), byte(len(body)), 0x68}, body...)
	return append(f, checksum(body), 0x16)
}

func checksum(b []byte) (cs byte) {
	for _, x := range b {
		cs += x
	}
	return cs
}

// selectFrame selects the meters whose identification number is id: eight
// digits, F for any. Manufacturer, version and medium are left open.
func selectFrame(id string) ([]byte, error) {
	bad := fmt.Errorf("secondary address %q: write the eight digits on the meter, e.g. 12345678", id)
	if len(id) != 8 {
		return nil, bad
	}
	data := []byte{0, 0, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF}
	for i := range 8 {
		n := strings.IndexByte("0123456789", id[i])
		if id[i] == 'F' {
			n = 0x0F
		}
		if n < 0 {
			return nil, bad
		}
		data[3-i/2] |= byte(n) << (4 * (1 - i%2)) // the last two digits first
	}
	return longFrame(cSndUD, addrSecondary, ciSelect, data), nil
}

// frame is an answer: the single character of an acknowledgement, or a long
// frame.
type frame struct {
	ack      bool
	c, a, ci byte
	data     []byte
}

// parseFrame reads the answer b holds: errNeedMore when it is not all there.
func parseFrame(b []byte) (frame, error) {
	switch {
	case len(b) == 0:
		return frame{}, errNeedMore
	case b[0] == ack && len(b) == 1:
		return frame{ack: true}, nil
	case b[0] != 0x68:
		return frame{}, ErrGarbled
	case len(b) < 4:
		return frame{}, errNeedMore
	}
	end := 4 + int(b[1])
	switch {
	case b[2] != b[1] || b[3] != 0x68 || b[1] < 3 || len(b) > end+2:
		return frame{}, ErrGarbled
	case len(b) < end+2:
		return frame{}, errNeedMore
	case b[end] != checksum(b[4:end]) || b[end+1] != 0x16:
		return frame{}, ErrGarbled
	}
	return frame{c: b[4], a: b[5], ci: b[6], data: b[7:end]}, nil
}

var errNeedMore = errors.New("incomplete frame")
