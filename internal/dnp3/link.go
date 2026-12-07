package dnp3

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Data link layer (IEEE 1815-2012 clause 9, FT3 frame format):
//
//	0x05 0x64 LEN CTRL DEST(2) SRC(2) CRC(2)   the header block
//	up to 16 octets of user data, CRC(2)       repeated
//
// LEN counts CTRL, DEST, SRC and the user data (5-255), not the CRCs.

// crcTable is CRC-16/DNP: polynomial 0x3D65, reflected (0xA6BC), initial
// value 0, the result complemented and sent least significant octet first.
var crcTable = func() [256]uint16 {
	var t [256]uint16
	for i := range t {
		c := uint16(i)
		for j := 0; j < 8; j++ {
			if c&1 != 0 {
				c = c>>1 ^ 0xA6BC
			} else {
				c >>= 1
			}
		}
		t[i] = c
	}
	return t
}()

// CRC computes the DNP3 CRC of b.
func CRC(b []byte) uint16 {
	var c uint16
	for _, x := range b {
		c = c>>8 ^ crcTable[byte(c)^x]
	}
	return ^c
}

// Link control octet.
const (
	CtrlDIR = 0x80 // set in frames from the master
	CtrlPRM = 0x40 // primary (initiating) frame
	CtrlFCB = 0x20
	CtrlFCV = 0x10 // FCB valid (primary); DFC (secondary)
)

// Link function codes.
const (
	// Primary.
	LinkResetLinkStates   = 0x0
	LinkTestLinkStates    = 0x2
	LinkConfirmedUserData = 0x3
	LinkUnconfirmedData   = 0x4
	LinkRequestLinkStatus = 0x9
	// Secondary.
	LinkAck           = 0x0
	LinkNack          = 0x1
	LinkStatus        = 0xB
	LinkNotSupported  = 0xF
	maxLinkUserData   = 250
	linkHeaderLen     = 10
	linkBlock         = 16
	linkStart0, start = 0x05, 0x64
)

// Frame is one link frame.
type Frame struct {
	Ctrl     byte
	Dest     uint16
	Src      uint16
	UserData []byte
}

// Func is the frame's function code.
func (f *Frame) Func() byte { return f.Ctrl & 0x0f }

// Primary says the frame initiates a transaction.
func (f *Frame) Primary() bool { return f.Ctrl&CtrlPRM != 0 }

// EncodeFrame writes a link frame with its CRCs.
func EncodeFrame(f *Frame) ([]byte, error) {
	if len(f.UserData) > maxLinkUserData {
		return nil, fmt.Errorf("link frame with %d octets of user data: at most %d", len(f.UserData), maxLinkUserData)
	}
	h := []byte{linkStart0, start, byte(5 + len(f.UserData)), f.Ctrl, 0, 0, 0, 0}
	binary.LittleEndian.PutUint16(h[4:], f.Dest)
	binary.LittleEndian.PutUint16(h[6:], f.Src)
	out := binary.LittleEndian.AppendUint16(h, CRC(h))
	for d := f.UserData; len(d) > 0; {
		n := min(len(d), linkBlock)
		out = append(out, d[:n]...)
		out = binary.LittleEndian.AppendUint16(out, CRC(d[:n]))
		d = d[n:]
	}
	return out, nil
}

// ErrCRC is a frame whose CRC does not match.
var ErrCRC = errors.New("DNP3 link frame CRC mismatch")

// ReadFrame reads the next link frame off a stream, checking every CRC.
// Octets before a start sequence are skipped.
func ReadFrame(r io.Reader) (*Frame, error) {
	var b [1]byte
	// Find 0x05 0x64.
	prev := byte(0)
	for {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return nil, err
		}
		if prev == linkStart0 && b[0] == start {
			break
		}
		prev = b[0]
	}
	h := make([]byte, linkHeaderLen)
	h[0], h[1] = linkStart0, start
	if _, err := io.ReadFull(r, h[2:]); err != nil {
		return nil, err
	}
	if CRC(h[:8]) != binary.LittleEndian.Uint16(h[8:]) {
		return nil, fmt.Errorf("header: %w", ErrCRC)
	}
	n := int(h[2])
	if n < 5 {
		return nil, fmt.Errorf("link frame length %d", n)
	}
	f := &Frame{Ctrl: h[3], Dest: binary.LittleEndian.Uint16(h[4:]), Src: binary.LittleEndian.Uint16(h[6:])}
	data := n - 5
	for data > 0 {
		k := min(data, linkBlock)
		blk := make([]byte, k+2)
		if _, err := io.ReadFull(r, blk); err != nil {
			return nil, err
		}
		if CRC(blk[:k]) != binary.LittleEndian.Uint16(blk[k:]) {
			return nil, fmt.Errorf("data block: %w", ErrCRC)
		}
		f.UserData = append(f.UserData, blk[:k]...)
		data -= k
	}
	return f, nil
}

// DecodeFrame reads one frame from a byte slice (it must hold exactly one).
func DecodeFrame(b []byte) (*Frame, error) {
	r := &sliceReader{b: b}
	f, err := ReadFrame(r)
	if err == nil && len(r.b) > 0 {
		err = fmt.Errorf("%d octets after the frame", len(r.b))
	}
	return f, err
}

type sliceReader struct{ b []byte }

func (s *sliceReader) Read(p []byte) (int, error) {
	if len(s.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p, s.b)
	s.b = s.b[n:]
	return n, nil
}

// ---------------------------------------------------------------------------
// Transport function (clause 8): one octet before each segment.
// ---------------------------------------------------------------------------

// Transport header bits.
const (
	TransportFIN = 0x80
	TransportFIR = 0x40
	maxSegment   = maxLinkUserData - 1
)

// Segment splits an application fragment into transport segments starting
// at sequence seq; it returns them and the next sequence.
func Segment(fragment []byte, seq byte) ([][]byte, byte) {
	var out [][]byte
	first := true
	for {
		n := min(len(fragment), maxSegment)
		h := seq & 0x3f
		if first {
			h |= TransportFIR
		}
		if n == len(fragment) {
			h |= TransportFIN
		}
		seg := append([]byte{h}, fragment[:n]...)
		out = append(out, seg)
		seq = (seq + 1) & 0x3f
		fragment = fragment[n:]
		first = false
		if len(fragment) == 0 {
			return out, seq
		}
	}
}

// Reassembler puts segments back into a fragment.
type Reassembler struct {
	buf     []byte
	next    byte
	running bool
}

// Add takes one segment; it returns the fragment when the segment was the
// last one (FIN). A segment out of sequence drops what was gathered.
func (r *Reassembler) Add(seg []byte) ([]byte, error) {
	if len(seg) < 1 {
		return nil, errors.New("empty transport segment")
	}
	h, data := seg[0], seg[1:]
	seq := h & 0x3f
	if h&TransportFIR != 0 {
		r.buf, r.running = append(r.buf[:0], data...), true
	} else {
		if !r.running || seq != r.next {
			r.running, r.buf = false, r.buf[:0]
			return nil, fmt.Errorf("transport segment %d out of sequence (expected %d)", seq, r.next)
		}
		r.buf = append(r.buf, data...)
	}
	r.next = (seq + 1) & 0x3f
	if len(r.buf) > 65536 {
		r.running, r.buf = false, r.buf[:0]
		return nil, errors.New("fragment over 64 KiB")
	}
	if h&TransportFIN != 0 {
		r.running = false
		out := append([]byte(nil), r.buf...)
		r.buf = r.buf[:0]
		return out, nil
	}
	return nil, nil
}
