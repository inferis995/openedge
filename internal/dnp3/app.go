package dnp3

import (
	"encoding/binary"
	"fmt"
	"math"
	"time"
)

// Application layer (clause 4): a request is AC FC objects, a response AC
// FC IIN(2) objects. AC: FIR 0x80, FIN 0x40, CON 0x20, UNS 0x10, SEQ 0-15.

// Application control bits.
const (
	AppFIR = 0x80
	AppFIN = 0x40
	AppCON = 0x20
	AppUNS = 0x10
)

// Function codes.
const (
	FcConfirm           = 0
	FcRead              = 1
	FcWrite             = 2
	FcSelect            = 3
	FcOperate           = 4
	FcDirectOperate     = 5
	FcEnableUnsolicited = 20
	FcDisableUnsolicit  = 21
	FcDelayMeasure      = 23
	FcRecordCurrentTime = 24
	FcResponse          = 129
	FcUnsolicited       = 130
)

// Qualifiers (object prefix and range specifier).
const (
	Qual8Range   = 0x00 // 1-octet start and stop
	Qual16Range  = 0x01 // 2-octet start and stop
	QualAll      = 0x06 // all objects, no range
	Qual8Count   = 0x07 // 1-octet count
	Qual16Count  = 0x08 // 2-octet count
	Qual8Index8  = 0x17 // 1-octet count, 1-octet index before each object
	Qual16Idx16  = 0x28 // 2-octet count, 2-octet index before each object
	Qual32Idx32  = 0x39 // 4-octet count, 4-octet index
	Qual32Range  = 0x02
	Qual32Count  = 0x09
	Qual8Index16 = 0x18 // not used in practice; parsed for robustness
)

// IIN bits (clause 4.2.2.7): the first octet in the low byte.
const (
	IINAllStations    = 0x0001
	IINClass1         = 0x0002
	IINClass2         = 0x0004
	IINClass3         = 0x0008
	IINNeedTime       = 0x0010
	IINLocalControl   = 0x0020
	IINDeviceTrouble  = 0x0040
	IINDeviceRestart  = 0x0080
	IINNoFuncSupport  = 0x0100
	IINObjectUnknown  = 0x0200
	IINParameterError = 0x0400
	IINEventOverflow  = 0x0800
	IINAlreadyExec    = 0x1000
	IINConfigCorrupt  = 0x2000
)

// Flags of a point (clause 11 tables): the low bits are common.
const (
	FlagOnline        = 0x01
	FlagRestart       = 0x02
	FlagCommLost      = 0x04
	FlagRemoteForced  = 0x08
	FlagLocalForced   = 0x10
	FlagChatterOrOver = 0x20 // binary: chatter filter; counter: rollover; analog: over range
	FlagDiscOrRefErr  = 0x40 // counter: discontinuity; analog: reference error
	FlagState         = 0x80 // binary input/output state
)

// Header is an application header.
type Header struct {
	Control  byte
	Function byte
	IIN      uint16 // responses only
}

// Seq is the header's sequence number.
func (h Header) Seq() byte { return h.Control & 0x0f }

// ParseResponse splits a response fragment into its header and objects.
func ParseResponse(b []byte) (Header, []byte, error) {
	if len(b) < 4 {
		return Header{}, nil, fmt.Errorf("response of %d octets", len(b))
	}
	h := Header{Control: b[0], Function: b[1], IIN: uint16(b[2]) | uint16(b[3])<<8}
	if h.Function != FcResponse && h.Function != FcUnsolicited {
		return h, nil, fmt.Errorf("function %d is not a response", h.Function)
	}
	return h, b[4:], nil
}

// PointType is what a tag reads: the static group of a point type.
type PointType byte

// Point types, by static group.
const (
	BinaryInput    PointType = 1
	DoubleBitInput PointType = 3
	BinaryOutput   PointType = 10
	Counter        PointType = 20
	FrozenCounter  PointType = 21
	AnalogInput    PointType = 30
	AnalogOutput   PointType = 40
)

func (p PointType) String() string {
	switch p {
	case BinaryInput:
		return "binary input"
	case DoubleBitInput:
		return "double-bit input"
	case BinaryOutput:
		return "binary output"
	case Counter:
		return "counter"
	case FrozenCounter:
		return "frozen counter"
	case AnalogInput:
		return "analog input"
	case AnalogOutput:
		return "analog output"
	}
	return fmt.Sprintf("group %d", byte(p))
}

// PointTypeOf maps a group (static or event) to its point type.
func PointTypeOf(group byte) (PointType, bool) {
	switch group {
	case 1, 2:
		return BinaryInput, true
	case 3, 4:
		return DoubleBitInput, true
	case 10, 11:
		return BinaryOutput, true
	case 20, 22:
		return Counter, true
	case 21, 23:
		return FrozenCounter, true
	case 30, 32:
		return AnalogInput, true
	case 40, 42:
		return AnalogOutput, true
	}
	return 0, false
}

// Measurement is one point's value as received.
type Measurement struct {
	Type    PointType
	Index   uint32
	Value   float64
	Flags   byte
	HasFlag bool // the variation carried flags (packed ones do not)
	// Time is the event's time (absolute, or CTO plus a relative time),
	// zero when the variation has none.
	Time  time.Time
	Event bool // from an event group
	Group byte
	Var   byte
}

// ObjectHeader is one object header with what it carried.
type ObjectHeader struct {
	Group, Variation, Qualifier byte
	Start, Stop                 uint32 // for range qualifiers
	Count                       int
}

// ParseObjects walks a response's objects. It returns every measurement
// it can read and the headers seen; an object it cannot size stops the walk
// with an error (what was read before it is kept).
func ParseObjects(b []byte) ([]Measurement, []ObjectHeader, error) {
	var out []Measurement
	var cto time.Time
	headers, err := walkObjects(b, func(oh *ObjectHeader, idx uint32, obj []byte, packed int) {
		if packed > 0 {
			if pt, ok := PointTypeOf(oh.Group); ok {
				out = append(out, Measurement{Type: pt, Index: idx, Value: float64(packed - 1), Flags: FlagOnline,
					Group: oh.Group, Var: oh.Variation})
			}
			return
		}
		if oh.Group == 51 { // common time of occurrence
			cto = time48(obj)
			return
		}
		if m, ok := decodeObject(oh.Group, oh.Variation, obj, cto); ok {
			m.Index = idx
			out = append(out, m)
		}
	})
	return out, headers, err
}

// Echo is a command object echoed back in a response: its index and status.
type Echo struct {
	Group, Variation byte
	Index            uint32
	Status           byte
	Object           []byte
}

// ParseEchoes reads the CROBs (g12v1) and analog output blocks (g41) a
// SELECT, OPERATE or DIRECT OPERATE response echoes.
func ParseEchoes(b []byte) ([]Echo, error) {
	var out []Echo
	_, err := walkObjects(b, func(oh *ObjectHeader, idx uint32, obj []byte, packed int) {
		if packed == 0 && (oh.Group == 12 || oh.Group == 41) && len(obj) > 0 {
			out = append(out, Echo{Group: oh.Group, Variation: oh.Variation, Index: idx, Status: obj[len(obj)-1],
				Object: append([]byte(nil), obj...)})
		}
	})
	return out, err
}

// walkObjects calls fn for every object: obj is its octets, or, for a
// packed variation, packed is its value plus one.
//
//nolint:gocyclo // the qualifiers of IEEE 1815 table 4-6, one case each
func walkObjects(b []byte, fn func(oh *ObjectHeader, idx uint32, obj []byte, packed int)) ([]ObjectHeader, error) {
	var headers []ObjectHeader
	for len(b) > 0 {
		if len(b) < 3 {
			return headers, fmt.Errorf("object header of %d octets", len(b))
		}
		oh := ObjectHeader{Group: b[0], Variation: b[1], Qualifier: b[2]}
		b = b[3:]
		var indexes []uint32
		prefix := 0
		switch oh.Qualifier {
		case Qual8Range, Qual16Range, Qual32Range:
			w := map[byte]int{Qual8Range: 1, Qual16Range: 2, Qual32Range: 4}[oh.Qualifier]
			if len(b) < 2*w {
				return headers, fmt.Errorf("g%dv%d: short range", oh.Group, oh.Variation)
			}
			oh.Start, oh.Stop = readUint(b, w), readUint(b[w:], w)
			b = b[2*w:]
			if oh.Stop < oh.Start || oh.Stop-oh.Start > 65535 {
				return headers, fmt.Errorf("g%dv%d: range %d-%d", oh.Group, oh.Variation, oh.Start, oh.Stop)
			}
			oh.Count = int(oh.Stop-oh.Start) + 1
			for i := oh.Start; i <= oh.Stop; i++ {
				indexes = append(indexes, i)
			}
		case QualAll:
		case Qual8Count, Qual16Count, Qual32Count, Qual8Index8, Qual16Idx16, Qual32Idx32:
			w := map[byte]int{Qual8Count: 1, Qual16Count: 2, Qual32Count: 4, Qual8Index8: 1, Qual16Idx16: 2, Qual32Idx32: 4}[oh.Qualifier]
			if len(b) < w {
				return headers, fmt.Errorf("g%dv%d: short count", oh.Group, oh.Variation)
			}
			oh.Count = int(readUint(b, w))
			b = b[w:]
			if oh.Qualifier == Qual8Index8 || oh.Qualifier == Qual16Idx16 || oh.Qualifier == Qual32Idx32 {
				prefix = w
			}
		default:
			return headers, fmt.Errorf("g%dv%d: qualifier 0x%02x", oh.Group, oh.Variation, oh.Qualifier)
		}
		headers = append(headers, oh)
		if oh.Qualifier == QualAll {
			continue
		}
		if bits := packedBits(oh.Group, oh.Variation); bits > 0 {
			if prefix != 0 || indexes == nil {
				return headers, fmt.Errorf("g%dv%d: packed objects need a range", oh.Group, oh.Variation)
			}
			n := (oh.Count*bits + 7) / 8
			if len(b) < n {
				return headers, fmt.Errorf("g%dv%d: %d octets for %d points", oh.Group, oh.Variation, len(b), oh.Count)
			}
			for i, idx := range indexes {
				bit := i * bits
				v := (b[bit/8] >> (bit % 8)) & byte(1<<bits-1)
				fn(&oh, idx, nil, int(v)+1)
			}
			b = b[n:]
			continue
		}
		size, ok := objectSize(oh.Group, oh.Variation)
		if !ok {
			return headers, fmt.Errorf("g%dv%d: not understood", oh.Group, oh.Variation)
		}
		for i := 0; i < oh.Count; i++ {
			var idx uint32
			if prefix > 0 {
				if len(b) < prefix {
					return headers, fmt.Errorf("g%dv%d: short index", oh.Group, oh.Variation)
				}
				idx = readUint(b, prefix)
				b = b[prefix:]
			} else if indexes != nil {
				idx = indexes[i]
			}
			if len(b) < size {
				return headers, fmt.Errorf("g%dv%d: object of %d octets, %d left", oh.Group, oh.Variation, size, len(b))
			}
			fn(&oh, idx, b[:size], 0)
			b = b[size:]
		}
	}
	return headers, nil
}

func readUint(b []byte, w int) uint32 {
	switch w {
	case 1:
		return uint32(b[0])
	case 2:
		return uint32(binary.LittleEndian.Uint16(b))
	}
	return binary.LittleEndian.Uint32(b)
}

// packedBits is the width of a packed variation's points.
func packedBits(g, v byte) int {
	switch {
	case (g == 1 || g == 10) && v == 1:
		return 1
	case g == 3 && v == 1:
		return 2
	case g == 80 && v == 1:
		return 1
	}
	return 0
}

// objectSizes are the octets of one object of each group and variation
// read (packed variations aside).
var objectSizes = map[[2]byte]int{
	{1, 2}: 1, {2, 1}: 1, {2, 2}: 7, {2, 3}: 3, {3, 2}: 1, {4, 1}: 1, {4, 2}: 7, {4, 3}: 3,
	{10, 2}: 1, {11, 1}: 1, {11, 2}: 7, {12, 1}: 11,
	{20, 1}: 5, {20, 2}: 3, {20, 5}: 4, {20, 6}: 2,
	{21, 1}: 5, {21, 2}: 3, {21, 5}: 11, {21, 6}: 9, {21, 9}: 4, {21, 10}: 2,
	{22, 1}: 5, {22, 2}: 3, {22, 5}: 11, {22, 6}: 9,
	{23, 1}: 5, {23, 2}: 3, {23, 5}: 11, {23, 6}: 9,
	{30, 1}: 5, {30, 2}: 3, {30, 3}: 4, {30, 4}: 2, {30, 5}: 5, {30, 6}: 9,
	{32, 1}: 5, {32, 2}: 3, {32, 3}: 11, {32, 4}: 9, {32, 5}: 5, {32, 6}: 9, {32, 7}: 11, {32, 8}: 15,
	{42, 1}: 5, {42, 2}: 3, {42, 3}: 11, {42, 4}: 9, {42, 5}: 5, {42, 6}: 9, {42, 7}: 11, {42, 8}: 15,
	{40, 1}: 5, {40, 2}: 3, {40, 3}: 5, {40, 4}: 9,
	{41, 1}: 5, {41, 2}: 3, {41, 3}: 5, {41, 4}: 9,
	{50, 1}: 6, {50, 3}: 6, {51, 1}: 6, {51, 2}: 6, {52, 1}: 2, {52, 2}: 2,
}

// objectSize is the octets of one object of g/v.
func objectSize(g, v byte) (int, bool) {
	n, ok := objectSizes[[2]byte{g, v}]
	return n, ok
}

// time48 reads a DNP3 absolute time: milliseconds since 1970-01-01 UTC in
// six octets.
func time48(b []byte) time.Time {
	ms := uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16 | uint64(b[3])<<24 | uint64(b[4])<<32 | uint64(b[5])<<40
	return time.UnixMilli(int64(ms)).UTC()
}

// putTime48 writes t as a DNP3 absolute time.
func putTime48(t time.Time) []byte {
	ms := uint64(t.UnixMilli())
	return []byte{byte(ms), byte(ms >> 8), byte(ms >> 16), byte(ms >> 24), byte(ms >> 32), byte(ms >> 40)}
}

func i32(b []byte) float64 { return float64(int32(binary.LittleEndian.Uint32(b))) }
func i16(b []byte) float64 { return float64(int16(binary.LittleEndian.Uint16(b))) }
func u32(b []byte) float64 { return float64(binary.LittleEndian.Uint32(b)) }
func u16(b []byte) float64 { return float64(binary.LittleEndian.Uint16(b)) }
func f32(b []byte) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(b))) }
func f64(b []byte) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(b)) }

// decodeObject reads one object of a measurement group.
//
//nolint:gocyclo // the object layouts of IEEE 1815 Annex A, one case each
func decodeObject(g, v byte, o []byte, cto time.Time) (Measurement, bool) {
	pt, ok := PointTypeOf(g)
	if !ok {
		return Measurement{}, false
	}
	m := Measurement{Type: pt, Group: g, Var: v, Event: g == 2 || g == 4 || g == 11 || g == 22 || g == 23 || g == 32 || g == 42}
	flags := func() { m.Flags, m.HasFlag = o[0], true }
	rel := func(b []byte) {
		if !cto.IsZero() {
			m.Time = cto.Add(time.Duration(binary.LittleEndian.Uint16(b)) * time.Millisecond)
		}
	}
	switch g {
	case 1, 2, 10, 11:
		flags()
		m.Value = float64(o[0] >> 7)
		switch {
		case (g == 2 || g == 11) && v == 2:
			m.Time = time48(o[1:])
		case g == 2 && v == 3:
			rel(o[1:])
		}
	case 3, 4:
		flags()
		m.Value = float64(o[0] >> 6)
		switch {
		case g == 4 && v == 2:
			m.Time = time48(o[1:])
		case g == 4 && v == 3:
			rel(o[1:])
		}
	case 20, 21, 22, 23:
		if g == 20 && (v == 5 || v == 6) { // static counters without flags
			m.Flags = FlagOnline
			if v == 5 {
				m.Value = u32(o)
			} else {
				m.Value = u16(o)
			}
			break
		}
		switch v {
		case 1, 5:
			flags()
			m.Value = u32(o[1:])
			if v == 5 {
				m.Time = time48(o[5:])
			}
		case 2, 6:
			flags()
			m.Value = u16(o[1:])
			if v == 6 {
				m.Time = time48(o[3:])
			}
		case 9:
			m.Value, m.Flags = u32(o), FlagOnline
		case 10:
			m.Value, m.Flags = u16(o), FlagOnline
		}
	case 30:
		switch v {
		case 1:
			flags()
			m.Value = i32(o[1:])
		case 2:
			flags()
			m.Value = i16(o[1:])
		case 3:
			m.Value, m.Flags = i32(o), FlagOnline
		case 4:
			m.Value, m.Flags = i16(o), FlagOnline
		case 5:
			flags()
			m.Value = f32(o[1:])
		case 6:
			flags()
			m.Value = f64(o[1:])
		}
	case 32, 42:
		flags()
		switch v {
		case 1, 3:
			m.Value = i32(o[1:])
			if v == 3 {
				m.Time = time48(o[5:])
			}
		case 2, 4:
			m.Value = i16(o[1:])
			if v == 4 {
				m.Time = time48(o[3:])
			}
		case 5, 7:
			m.Value = f32(o[1:])
			if v == 7 {
				m.Time = time48(o[5:])
			}
		case 6, 8:
			m.Value = f64(o[1:])
			if v == 8 {
				m.Time = time48(o[9:])
			}
		}
	case 40:
		flags()
		switch v {
		case 1:
			m.Value = i32(o[1:])
		case 2:
			m.Value = i16(o[1:])
		case 3:
			m.Value = f32(o[1:])
		case 4:
			m.Value = f64(o[1:])
		}
	default:
		return Measurement{}, false
	}
	return m, true
}

// ---------------------------------------------------------------------------
// Requests
// ---------------------------------------------------------------------------

// Request builds a request fragment.
type Request struct {
	Function byte
	Seq      byte
	UNS      bool // a confirmation of an unsolicited response
	body     []byte
}

// Bytes is the fragment.
func (r *Request) Bytes() []byte {
	ac := byte(AppFIR|AppFIN) | r.Seq&0x0f
	if r.UNS {
		ac |= AppUNS
	}
	return append([]byte{ac, r.Function}, r.body...)
}

// AllObjects adds g/v with qualifier 0x06.
func (r *Request) AllObjects(g, v byte) *Request {
	r.body = append(r.body, g, v, QualAll)
	return r
}

// Range8 adds g/v start-stop (one-octet range) followed by data.
func (r *Request) Range8(g, v, start, stop byte, data []byte) *Request {
	r.body = append(r.body, g, v, Qual8Range, start, stop)
	r.body = append(r.body, data...)
	return r
}

// Count8 adds g/v with a one-octet count of 1 and one object.
func (r *Request) Count8(g, v byte, obj []byte) *Request {
	r.body = append(r.body, g, v, Qual8Count, 1)
	r.body = append(r.body, obj...)
	return r
}

// Indexed16 adds one object prefixed by a two-octet index (qualifier 0x28).
func (r *Request) Indexed16(g, v byte, index uint16, obj []byte) *Request {
	r.body = append(r.body, g, v, Qual16Idx16, 1, 0, byte(index), byte(index>>8))
	r.body = append(r.body, obj...)
	return r
}

// CROB control codes (table 11-37): the operation type in bits 0-3, the
// trip-close code in bits 6-7.
const (
	OpPulseOn  = 0x01
	OpPulseOff = 0x02
	OpLatchOn  = 0x03
	OpLatchOff = 0x04
	TccClose   = 0x40
	TccTrip    = 0x80
)

// CROB is a Control Relay Output Block (g12v1).
type CROB struct {
	Code   byte
	Count  byte
	OnMs   uint32
	OffMs  uint32
	Status byte
}

// Bytes encodes the CROB.
func (c *CROB) Bytes() []byte {
	b := []byte{c.Code, c.Count}
	b = binary.LittleEndian.AppendUint32(b, c.OnMs)
	b = binary.LittleEndian.AppendUint32(b, c.OffMs)
	return append(b, c.Status)
}

// AnalogCommand encodes an analog output block (g41) of variation v:
// 1 int32, 2 int16, 3 float32, 4 float64, followed by the status.
func AnalogCommand(v byte, value float64) ([]byte, error) {
	switch v {
	case 1:
		if value != math.Trunc(value) || value < math.MinInt32 || value > math.MaxInt32 {
			return nil, fmt.Errorf("%v does not fit a 32-bit integer output", value)
		}
		return append(binary.LittleEndian.AppendUint32(nil, uint32(int32(value))), 0), nil
	case 2:
		if value != math.Trunc(value) || value < math.MinInt16 || value > math.MaxInt16 {
			return nil, fmt.Errorf("%v does not fit a 16-bit integer output", value)
		}
		return append(binary.LittleEndian.AppendUint16(nil, uint16(int16(value))), 0), nil
	case 3:
		if math.Abs(value) > math.MaxFloat32 || math.IsNaN(value) {
			return nil, fmt.Errorf("%v does not fit a single-precision output", value)
		}
		return append(binary.LittleEndian.AppendUint32(nil, math.Float32bits(float32(value))), 0), nil
	case 4:
		return append(binary.LittleEndian.AppendUint64(nil, math.Float64bits(value)), 0), nil
	}
	return nil, fmt.Errorf("g41v%d is not an analog output block", v)
}

// CommandStatus names a control status code (table 11-36).
func CommandStatus(code byte) string {
	names := []string{"SUCCESS", "TIMEOUT", "NO_SELECT", "FORMAT_ERROR", "NOT_SUPPORTED", "ALREADY_ACTIVE",
		"HARDWARE_ERROR", "LOCAL", "TOO_MANY_OPS", "NOT_AUTHORIZED", "AUTOMATION_INHIBIT", "PROCESSING_LIMITED",
		"OUT_OF_RANGE", "DOWNSTREAM_LOCAL", "ALREADY_COMPLETE", "BLOCKED", "CANCELLED", "BLOCKED_OTHER_MASTER", //nolint:misspell // the standard's name
		"DOWNSTREAM_FAIL"}
	c := code & 0x7f
	if int(c) < len(names) {
		return names[c]
	}
	return fmt.Sprintf("status %d", c)
}

// IINString spells out the IIN bits that matter.
func IINString(iin uint16) string {
	var s []string
	for _, b := range []struct {
		bit  uint16
		name string
	}{{IINDeviceRestart, "DEVICE_RESTART"}, {IINNeedTime, "NEED_TIME"}, {IINDeviceTrouble, "DEVICE_TROUBLE"},
		{IINLocalControl, "LOCAL_CONTROL"}, {IINEventOverflow, "EVENT_BUFFER_OVERFLOW"}, {IINNoFuncSupport, "NO_FUNC_CODE_SUPPORT"},
		{IINObjectUnknown, "OBJECT_UNKNOWN"}, {IINParameterError, "PARAMETER_ERROR"}, {IINAlreadyExec, "ALREADY_EXECUTING"},
		{IINConfigCorrupt, "CONFIG_CORRUPT"}} {
		if iin&b.bit != 0 {
			s = append(s, b.name)
		}
	}
	if len(s) == 0 {
		return "-"
	}
	out := s[0]
	for _, x := range s[1:] {
		out += "," + x
	}
	return out
}
