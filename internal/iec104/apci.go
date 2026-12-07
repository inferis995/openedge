package iec104

import (
	"errors"
	"fmt"
	"io"
)

// APCI (IEC 60870-5-104, 5.1): every APDU starts 0x68, a length (4-253:
// the four control octets and the ASDU), and four control octets that make
// it an I-format (numbered information transfer), S-format (numbered
// supervisory: acknowledges I-frames) or U-format (unnumbered control:
// STARTDT, STOPDT, TESTFR) frame.

const (
	startByte = 0x68
	// MaxAPDU is the largest APDU length octet: 253, so 255 bytes on the wire.
	MaxAPDU = 253
	// MaxASDU is the largest ASDU an I-frame carries.
	MaxASDU = MaxAPDU - 4
)

// FrameKind is the APCI format.
type FrameKind int

// The three formats.
const (
	FrameI FrameKind = iota
	FrameS
	FrameU
)

func (k FrameKind) String() string {
	switch k {
	case FrameI:
		return "I"
	case FrameS:
		return "S"
	}
	return "U"
}

// U-format functions (the first control octet, bits 2-7).
const (
	UStartDTAct byte = 0x07
	UStartDTCon byte = 0x0b
	UStopDTAct  byte = 0x13
	UStopDTCon  byte = 0x23
	UTestFRAct  byte = 0x43
	UTestFRCon  byte = 0x83
)

// UName names a U-format function.
func UName(fn byte) string {
	switch fn {
	case UStartDTAct:
		return "STARTDT act"
	case UStartDTCon:
		return "STARTDT con"
	case UStopDTAct:
		return "STOPDT act"
	case UStopDTCon:
		return "STOPDT con"
	case UTestFRAct:
		return "TESTFR act"
	case UTestFRCon:
		return "TESTFR con"
	}
	return fmt.Sprintf("U 0x%02x", fn)
}

// APCI is a frame's control information.
type APCI struct {
	Kind FrameKind
	// SendSeq is N(S) of an I-frame, RecvSeq N(R) of an I- or S-frame:
	// 15-bit sequence numbers.
	SendSeq, RecvSeq uint16
	// UFunc is a U-frame's function.
	UFunc byte
}

func (a APCI) String() string {
	switch a.Kind {
	case FrameI:
		return fmt.Sprintf("I(S=%d,R=%d)", a.SendSeq, a.RecvSeq)
	case FrameS:
		return fmt.Sprintf("S(R=%d)", a.RecvSeq)
	}
	return UName(a.UFunc)
}

// seqMask keeps a sequence number in 15 bits.
const seqMask = 0x7fff

// EncodeI frames an ASDU as an I-format APDU.
func EncodeI(sendSeq, recvSeq uint16, asdu []byte) ([]byte, error) {
	if len(asdu) > MaxASDU {
		return nil, fmt.Errorf("ASDU of %d bytes: at most %d", len(asdu), MaxASDU)
	}
	b := make([]byte, 6, 6+len(asdu))
	b[0], b[1] = startByte, byte(4+len(asdu))
	s, r := (sendSeq&seqMask)<<1, (recvSeq&seqMask)<<1
	b[2], b[3], b[4], b[5] = byte(s), byte(s>>8), byte(r), byte(r>>8)
	return append(b, asdu...), nil
}

// EncodeS is an S-format APDU acknowledging up to recvSeq.
func EncodeS(recvSeq uint16) []byte {
	r := (recvSeq & seqMask) << 1
	return []byte{startByte, 4, 0x01, 0x00, byte(r), byte(r >> 8)}
}

// EncodeU is a U-format APDU.
func EncodeU(fn byte) []byte {
	return []byte{startByte, 4, fn, 0x00, 0x00, 0x00}
}

// ParseAPDU reads one whole APDU: its control information and, for an
// I-frame, the ASDU.
func ParseAPDU(b []byte) (APCI, []byte, error) {
	if len(b) < 6 {
		return APCI{}, nil, fmt.Errorf("APDU of %d bytes: at least 6", len(b))
	}
	if b[0] != startByte {
		return APCI{}, nil, fmt.Errorf("APDU starts 0x%02x, not 0x68", b[0])
	}
	n := int(b[1])
	if n < 4 || n > MaxAPDU || len(b) != n+2 {
		return APCI{}, nil, fmt.Errorf("APDU length %d for %d bytes", n, len(b))
	}
	c := b[2:6]
	switch {
	case c[0]&0x01 == 0:
		a := APCI{Kind: FrameI,
			SendSeq: (uint16(c[0]) | uint16(c[1])<<8) >> 1,
			RecvSeq: (uint16(c[2]) | uint16(c[3])<<8) >> 1}
		if n == 4 {
			return a, nil, errors.New("an I-frame without an ASDU")
		}
		return a, b[6:], nil
	case c[0]&0x03 == 0x01:
		if n != 4 {
			return APCI{}, nil, fmt.Errorf("an S-frame of length %d", n)
		}
		return APCI{Kind: FrameS, RecvSeq: (uint16(c[2]) | uint16(c[3])<<8) >> 1}, nil, nil
	default:
		if n != 4 {
			return APCI{}, nil, fmt.Errorf("a U-frame of length %d", n)
		}
		switch c[0] {
		case UStartDTAct, UStartDTCon, UStopDTAct, UStopDTCon, UTestFRAct, UTestFRCon:
		default:
			return APCI{}, nil, fmt.Errorf("unknown U-frame function 0x%02x", c[0])
		}
		return APCI{Kind: FrameU, UFunc: c[0]}, nil, nil
	}
}

// ReadAPDU reads the next APDU off a stream.
func ReadAPDU(r io.Reader) (APCI, []byte, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return APCI{}, nil, err
	}
	if hdr[0] != startByte {
		return APCI{}, nil, fmt.Errorf("APDU starts 0x%02x, not 0x68", hdr[0])
	}
	n := int(hdr[1])
	if n < 4 || n > MaxAPDU {
		return APCI{}, nil, fmt.Errorf("APDU length %d", n)
	}
	b := make([]byte, n+2)
	b[0], b[1] = hdr[0], hdr[1]
	if _, err := io.ReadFull(r, b[2:]); err != nil {
		return APCI{}, nil, err
	}
	return ParseAPDU(b)
}

// seqDiff is how many frames lie between acknowledged a and sent b, modulo
// 2^15.
func seqDiff(b, a uint16) int {
	return int((b - a) & seqMask)
}
