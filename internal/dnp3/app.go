package dnp3

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// Application layer (IEEE 1815-2012 clause 4): a request is AC FC objects, a
// response AC FC IIN(2) objects. AC: FIR, FIN, CON, UNS, and the sequence 0-15.

// Application control bits.
const (
	AppFIR = 0x80
	AppFIN = 0x40
	AppCON = 0x20
	AppUNS = 0x10
	appSeq = 0x0f
)

// Function codes.
const (
	FcConfirm            = 0
	FcRead               = 1
	FcWrite              = 2
	FcSelect             = 3
	FcOperate            = 4
	FcDirectOperate      = 5
	FcEnableUnsolicited  = 20
	FcDisableUnsolicited = 21
	FcDelayMeasure       = 23
	FcRecordCurrentTime  = 24
	FcResponse           = 129
	FcUnsolicited        = 130
)

// Qualifiers of the requests: the octet that says how the objects are
// numbered.
const (
	qual16Range = 0x01 // two-octet start and stop
	qualAll     = 0x06 // every object
	qual8Count  = 0x07 // one-octet count
	qual16Index = 0x28 // two-octet count, two-octet index before each object
	qual8Range  = 0x00 // one-octet start and stop
)

// IIN are the internal indications of a response, the first octet in the low
// byte.
type IIN uint16

// The internal indications (clause 4.2.2.7).
const (
	IINEvents         IIN = 0x000e // of class 1, 2 or 3
	IINNeedTime       IIN = 0x0010
	IINLocalControl   IIN = 0x0020
	IINDeviceTrouble  IIN = 0x0040
	IINDeviceRestart  IIN = 0x0080
	IINNoFuncSupport  IIN = 0x0100
	IINObjectUnknown  IIN = 0x0200
	IINParameterError IIN = 0x0400
	IINEventOverflow  IIN = 0x0800
	IINAlreadyExec    IIN = 0x1000
	IINConfigCorrupt  IIN = 0x2000
)

// Refused says why the outstation did not do what it was asked, or nil.
func (i IIN) Refused() error {
	switch {
	case i&IINNoFuncSupport != 0:
		return errors.New("the outstation does not know this function (NO_FUNC_CODE_SUPPORT)")
	case i&IINObjectUnknown != 0:
		return errors.New("the outstation has no such object (OBJECT_UNKNOWN)")
	case i&IINParameterError != 0:
		return errors.New("the outstation says that the request is wrong (PARAMETER_ERROR)")
	case i&IINAlreadyExec != 0:
		return errors.New("the outstation is still doing it (ALREADY_EXECUTING)")
	}
	return nil
}

// Notice is what people should know of the state of the outstation.
func (i IIN) Notice() string {
	var s []string
	for _, b := range []struct {
		bit  IIN
		what string
	}{
		{IINDeviceTrouble, "the outstation reports a fault of its own (DEVICE_TROUBLE)"},
		{IINConfigCorrupt, "the configuration of the outstation is corrupt (CONFIG_CORRUPT)"},
		{IINLocalControl, "outputs of the outstation are in local: their commands are not carried out (LOCAL_CONTROL)"},
		{IINEventOverflow, "the outstation has lost events: more came than it can keep (EVENT_BUFFER_OVERFLOW)"},
	} {
		if i&b.bit != 0 {
			s = append(s, b.what)
		}
	}
	return strings.Join(s, "; ")
}

// Flags of a point (clause 11): the first five are common to all.
const (
	FlagOnline       = 0x01
	FlagRestart      = 0x02
	FlagCommLost     = 0x04
	FlagRemoteForced = 0x08
	FlagLocalForced  = 0x10
	FlagBit5         = 0x20 // input: chatter filter; counter: rollover; analog: over range
	FlagBit6         = 0x40 // counter: discontinuity; analog: reference error
)

// Header is an application header.
type Header struct {
	Control  byte
	Function byte
	IIN      IIN
}

// Seq is the header's sequence number.
func (h Header) Seq() byte { return h.Control & appSeq }

// ParseResponse splits a response fragment into its header and objects.
func ParseResponse(b []byte) (Header, []byte, error) {
	if len(b) < 4 {
		return Header{}, nil, fmt.Errorf("a response of %d octets", len(b))
	}
	h := Header{Control: b[0], Function: b[1], IIN: IIN(binary.LittleEndian.Uint16(b[2:]))}
	if h.Function != FcResponse && h.Function != FcUnsolicited {
		return h, nil, fmt.Errorf("function %d is not a response", h.Function)
	}
	return h, b[4:], nil
}

// Measurement is one point as the outstation sent it.
type Measurement struct {
	Type  PointType
	Index uint16
	Value float64
	Text  string // of an octet string
	Flags byte   // ONLINE for the variations that carry none: they are for points with nothing to say
	Time  time.Time
	Event bool // a change it recorded, not the present value
	Group byte
	Var   byte

	short bool // sent as a short float
}

// Key is the point a measurement is of.
func (m *Measurement) Key() uint32 { return pointKey(m.Type, m.Index) }

// value is how a number travels.
type value struct {
	size  int
	read  func([]byte) float64
	short bool // a short float
}

var (
	inFlags = value{} // a state is in the flags
	i32     = value{4, func(b []byte) float64 { return float64(int32(binary.LittleEndian.Uint32(b))) }, false}
	i16     = value{2, func(b []byte) float64 { return float64(int16(binary.LittleEndian.Uint16(b))) }, false}
	u32     = value{4, func(b []byte) float64 { return float64(binary.LittleEndian.Uint32(b)) }, false}
	u16     = value{2, func(b []byte) float64 { return float64(binary.LittleEndian.Uint16(b)) }, false}
	f32     = value{4, func(b []byte) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(b))) }, true}
	f64     = value{8, func(b []byte) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(b)) }, false}
)

// layout is what an object is made of, in this order.
type layout struct {
	flags int
	value value
	time  int // 6 octets, or 2 for one relative to the common time
}

func (l layout) size() int { return l.flags + l.value.size + l.time }

// layouts are the objects that carry a point (Annex A), by group and
// variation. The packed ones, and the ones of any length, are not here.
var layouts = func() map[[2]byte]layout {
	m := map[[2]byte]layout{
		{1, 2}: {1, inFlags, 0}, {3, 2}: {1, inFlags, 0}, {10, 2}: {1, inFlags, 0},
		{20, 1}: {1, u32, 0}, {20, 2}: {1, u16, 0}, {20, 5}: {0, u32, 0}, {20, 6}: {0, u16, 0},
		{21, 1}: {1, u32, 0}, {21, 2}: {1, u16, 0}, {21, 5}: {1, u32, 6}, {21, 6}: {1, u16, 6}, {21, 9}: {0, u32, 0}, {21, 10}: {0, u16, 0},
		{30, 1}: {1, i32, 0}, {30, 2}: {1, i16, 0}, {30, 3}: {0, i32, 0}, {30, 4}: {0, i16, 0}, {30, 5}: {1, f32, 0}, {30, 6}: {1, f64, 0},
		{40, 1}: {1, i32, 0}, {40, 2}: {1, i16, 0}, {40, 3}: {1, f32, 0}, {40, 4}: {1, f64, 0},
	}
	for _, g := range []byte{2, 4, 11} {
		m[[2]byte{g, 1}], m[[2]byte{g, 2}] = layout{1, inFlags, 0}, layout{1, inFlags, 6}
	}
	m[[2]byte{2, 3}], m[[2]byte{4, 3}] = layout{1, inFlags, 2}, layout{1, inFlags, 2}
	for _, g := range []byte{22, 23} {
		m[[2]byte{g, 1}], m[[2]byte{g, 2}] = layout{1, u32, 0}, layout{1, u16, 0}
		m[[2]byte{g, 5}], m[[2]byte{g, 6}] = layout{1, u32, 6}, layout{1, u16, 6}
	}
	for _, g := range []byte{32, 42} {
		m[[2]byte{g, 1}], m[[2]byte{g, 2}], m[[2]byte{g, 5}], m[[2]byte{g, 6}] = layout{1, i32, 0}, layout{1, i16, 0}, layout{1, f32, 0}, layout{1, f64, 0}
		m[[2]byte{g, 3}], m[[2]byte{g, 4}], m[[2]byte{g, 7}], m[[2]byte{g, 8}] = layout{1, i32, 6}, layout{1, i16, 6}, layout{1, f32, 6}, layout{1, f64, 6}
	}
	return m
}()

// sizes are the octets of the objects that carry no point that is read: an
// outstation can send them among the others, and they are passed over.
var sizes = map[[2]byte]int{
	{12, 1}: 11, {12, 2}: 11, {13, 1}: 1, {13, 2}: 7,
	{20, 3}: 5, {20, 4}: 3, {20, 7}: 4, {20, 8}: 2, {21, 3}: 5, {21, 4}: 3, {21, 7}: 11, {21, 8}: 9, {21, 11}: 4, {21, 12}: 2,
	{22, 3}: 5, {22, 4}: 3, {22, 7}: 11, {22, 8}: 9, {23, 3}: 5, {23, 4}: 3, {23, 7}: 11, {23, 8}: 9,
	{31, 1}: 5, {31, 2}: 3, {31, 3}: 11, {31, 4}: 9, {31, 5}: 4, {31, 6}: 2, {31, 7}: 5, {31, 8}: 9,
	{33, 1}: 5, {33, 2}: 3, {33, 3}: 11, {33, 4}: 9, {33, 5}: 5, {33, 6}: 9, {33, 7}: 11, {33, 8}: 15,
	{34, 1}: 2, {34, 2}: 4, {34, 3}: 4, {41, 1}: 5, {41, 2}: 3, {41, 3}: 5, {41, 4}: 9,
	{43, 1}: 5, {43, 2}: 3, {43, 3}: 11, {43, 4}: 9, {43, 5}: 5, {43, 6}: 9, {43, 7}: 11, {43, 8}: 15,
	{50, 1}: 6, {50, 2}: 10, {50, 3}: 6, {50, 4}: 11, {51, 1}: 6, {51, 2}: 6, {52, 1}: 2, {52, 2}: 2,
	{101, 1}: 2, {101, 2}: 4, {101, 3}: 8, {102, 1}: 1, {121, 1}: 7, {122, 1}: 7, {122, 2}: 13,
}

// sizeOf is how many octets an object takes, 0 when that is not known.
func sizeOf(group, variation byte) int {
	k := [2]byte{group, variation}
	if l, ok := layouts[k]; ok {
		return l.size()
	}
	if group >= 110 && group <= 113 { // octet strings: the variation is the length
		return int(variation)
	}
	return sizes[k]
}

// packed is how many bits a point takes where several share an octet, 0 for
// the objects that have octets of their own.
func packed(group, variation byte) int {
	switch {
	case variation != 1:
	case group == 1, group == 10, group == 80:
		return 1
	case group == 3:
		return 2
	}
	return 0
}

// object is one object of a response. A packed one has its state in an octet.
type object struct {
	group, variation byte
	index            uint32
	data             []byte
}

// objects walks through the objects of a fragment. The error says why the rest
// cannot be read: what came before it was taken.
func objects(b []byte, take func(o *object)) error {
	for len(b) > 0 {
		var err error
		if b, err = objectsOf(b, take); err != nil {
			return err
		}
	}
	return nil
}

// littleEndian takes a number of so many octets.
func littleEndian(b []byte, size int) (n uint32, rest []byte, err error) {
	if len(b) < size {
		return 0, nil, errors.New("cut in its header")
	}
	for i := range size {
		n |= uint32(b[i]) << (8 * i)
	}
	return n, b[size:], nil
}

// which reads the low half of a qualifier: which objects follow, or how many.
func which(qualifier byte, b []byte) (first uint32, count uint64, rest []byte, err error) {
	switch size := 1 << (qualifier & 3); qualifier & 0x0f {
	case 0, 1, 2:
		var last uint32
		if first, b, err = littleEndian(b, size); err == nil {
			last, b, err = littleEndian(b, size)
		}
		if err == nil && last < first {
			err = fmt.Errorf("the range is from %d to %d", first, last)
		}
		return first, uint64(last) - uint64(first) + 1, b, err
	case 6:
		return 0, 0, b, nil
	case 7, 11:
		first, b, err = littleEndian(b, 1)
	case 8:
		first, b, err = littleEndian(b, 2)
	case 9:
		first, b, err = littleEndian(b, 4)
	default:
		err = fmt.Errorf("the qualifier 0x%02x is not known", qualifier)
	}
	return 0, uint64(first), b, err
}

// objectsOf takes the objects of one header, and returns what follows them.
func objectsOf(b []byte, take func(o *object)) (rest []byte, err error) {
	if len(b) < 3 {
		return nil, fmt.Errorf("an object header of %d octets", len(b))
	}
	o := object{group: b[0], variation: b[1]}
	qualifier := b[2]
	fail := func(err error) ([]byte, error) { return nil, fmt.Errorf("g%dv%d: %w", o.group, o.variation, err) }
	first, count, b, err := which(qualifier, b[3:])
	if err != nil {
		return fail(err)
	}
	// The high half of the qualifier: what is written before each object, that
	// is nothing, its index, or its size.
	prefix := int(qualifier >> 4 & 7)
	if prefix == 7 {
		return fail(fmt.Errorf("the qualifier 0x%02x is not known", qualifier))
	}
	if bits := packed(o.group, o.variation); bits > 0 {
		n := (count*uint64(bits) + 7) / 8
		if prefix != 0 || n > uint64(len(b)) {
			return fail(fmt.Errorf("%d points in %d octets", count, len(b)))
		}
		for i := range int(count) {
			bit := i * bits
			state := o
			state.index, state.data = first+uint32(i), []byte{b[bit/8] >> (bit % 8) & (1<<bits - 1)}
			take(&state)
		}
		return b[n:], nil
	}
	known := sizeOf(o.group, o.variation)
	size := known
	if size == 0 && prefix < 4 && count > 0 {
		return fail(errors.New("this object is not known"))
	}
	for i := uint32(0); uint64(i) < count; i++ {
		this := o
		this.index = first + i
		if prefix > 0 {
			var n uint32
			if n, b, err = littleEndian(b, 1<<((prefix-1)%3)); err != nil {
				return fail(fmt.Errorf("cut after %d objects of %d", i, count))
			}
			if prefix < 4 {
				this.index = n
			} else {
				size = int(n)
			}
		}
		if len(b) < size {
			return fail(fmt.Errorf("cut after %d objects of %d", i, count))
		}
		this.data, b = b[:size], b[size:]
		if known > 0 && known == size {
			take(&this)
		}
	}
	return b, nil
}

// ParseObjects reads the points in the objects of a response. The error says
// why the rest cannot be read: what came before it is returned.
func ParseObjects(b []byte) ([]Measurement, error) {
	var out []Measurement
	var common time.Time
	err := objects(b, func(o *object) {
		if o.group == 51 {
			// The second variation says that the clock was never set: the
			// times after it are worth nothing.
			if common = time48(o.data); o.variation == 2 {
				common = time.Time{}
			}
			return
		}
		if m, ok := measure(o, common); ok {
			out = append(out, m)
		}
	})
	return out, err
}

// measure reads an object that carries a point.
func measure(o *object, common time.Time) (Measurement, bool) {
	t := groups[o.group]
	if t == 0 || o.index > math.MaxUint16 {
		return Measurement{}, false
	}
	m := Measurement{Type: t, Index: uint16(o.index), Flags: FlagOnline, Event: o.group != byte(t), Group: o.group, Var: o.variation}
	if t == OctetString {
		m.Text = strings.ToValidUTF8(strings.TrimRight(string(o.data), "\x00"), "?")
		return m, true
	}
	if packed(o.group, o.variation) > 0 {
		m.Value = float64(o.data[0])
		return m, true
	}
	l, ok := layouts[[2]byte{o.group, o.variation}]
	if !ok {
		return m, false
	}
	if l.flags > 0 {
		m.Flags = o.data[0]
	}
	data := o.data[l.flags:]
	switch {
	case l.value.read != nil:
		m.Value, m.short = l.value.read(data), l.value.short
	case t == DoubleBitInput:
		m.Value = float64(m.Flags >> 6)
		m.Flags &= 0x3f
	default:
		m.Value = float64(m.Flags >> 7)
		m.Flags &= 0x7f
	}
	switch data = data[l.value.size:]; {
	case l.time == 6:
		m.Time = time48(data)
	case l.time == 2 && !common.IsZero():
		m.Time = common.Add(time.Duration(binary.LittleEndian.Uint16(data)) * time.Millisecond)
	}
	return m, true
}

// time48 reads a DNP3 time: the milliseconds since 1970, in UTC. Its six octets
// go beyond the year 9999, where a time has no JSON: that is no time at all.
func time48(b []byte) time.Time {
	t := time.UnixMilli(int64(binary.LittleEndian.Uint32(b)) | int64(binary.LittleEndian.Uint16(b[4:]))<<32).UTC()
	if t.Year() >= 9999 { // in another zone the last day of that year is of the next
		return time.Time{}
	}
	return t
}

func putTime48(t time.Time) []byte {
	return binary.LittleEndian.AppendUint64(nil, uint64(t.UnixMilli()))[:6]
}

// ---------------------------------------------------------------------------
// Requests
// ---------------------------------------------------------------------------

// Item is something to read: a group, all of it or one index.
type Item struct {
	group, variation byte
	one              bool
	index            uint16
}

// Events are the events of the three classes; Integrity is them and then the
// present values, that so are never older than an event read before them.
var (
	Events    = []Item{{group: 60, variation: 2}, {group: 60, variation: 3}, {group: 60, variation: 4}}
	Integrity = []Item{Events[0], Events[1], Events[2], {group: 60, variation: 1}}
)

// All are the present values of all the points of a type.
func All(t PointType) Item { return Item{group: byte(t)} }

// One is the present value of one point.
func One(t PointType, index uint16) Item { return Item{group: byte(t), one: true, index: index} }

func headers(items []Item) []byte {
	var b []byte
	for _, i := range items {
		if !i.one {
			b = append(b, i.group, i.variation, qualAll)
			continue
		}
		b = append(b, i.group, i.variation, qual16Range)
		b = binary.LittleEndian.AppendUint16(b, i.index)
		b = binary.LittleEndian.AppendUint16(b, i.index)
	}
	return b
}

// timeObject is a g50 object: a time to write.
func timeObject(variation byte, t time.Time) []byte {
	return append([]byte{50, variation, qual8Count, 1}, putTime48(t)...)
}

// restartOff clears the DEVICE_RESTART indication (g80v1, index 7).
var restartOff = []byte{80, 1, qual8Range, 7, 7, 0}

// Command is what a write sends to an output: a control relay output block
// (g12v1) or an analog output block (g41), its status last.
type Command struct {
	Group, Variation byte
	Index            uint16
	Object           []byte
}

func (c *Command) header() []byte {
	b := binary.LittleEndian.AppendUint16([]byte{c.Group, c.Variation, qual16Index, 1, 0}, c.Index)
	return append(b, c.Object...)
}

// Control codes of a relay output block: the operation, and for a breaker which
// of its two coils.
const (
	pulseOn  = 0x01
	pulseOff = 0x02
	latchOn  = 0x03
	latchOff = 0x04
	tccClose = 0x40
	tccTrip  = 0x80
)

// relayCodes are the control codes of each option, for off and for on.
var relayCodes = map[string][2]byte{
	"latch": {latchOff, latchOn}, "pulse": {pulseOff, pulseOn}, "trip_close": {pulseOn | tccTrip, pulseOn | tccClose},
}

// relayBlock is a control relay output block: code, count, on and off times in
// milliseconds, status.
func relayBlock(option string, on bool, pulseMs uint32) []byte {
	code := relayCodes[option][0]
	if on {
		code = relayCodes[option][1]
	}
	if option == "latch" {
		pulseMs = 0
	}
	b := binary.LittleEndian.AppendUint32([]byte{code, 1}, pulseMs)
	return append(b, 0, 0, 0, 0, 0)
}

// analogBlock is an analog output block of a variation: 1 a 32-bit integer, 2 a
// 16-bit one, 3 a short float, 4 a double.
func analogBlock(variation byte, v float64) ([]byte, error) {
	var b []byte
	switch variation {
	case 1:
		n := math.Round(v)
		if n != v || n < math.MinInt32 || n > math.MaxInt32 {
			return nil, fmt.Errorf("%v is not a whole number from -2147483648 to 2147483647, that the output is sent (the option float or double sends any other)", v)
		}
		b = binary.LittleEndian.AppendUint32(nil, uint32(int32(n)))
	case 2:
		n := math.Round(v)
		if n != v || n < math.MinInt16 || n > math.MaxInt16 {
			return nil, fmt.Errorf("%v is not a whole number from -32768 to 32767, that the option int16 sends", v)
		}
		b = binary.LittleEndian.AppendUint16(nil, uint16(int16(n)))
	case 3:
		if math.Abs(v) > math.MaxFloat32 {
			return nil, fmt.Errorf("%v does not fit a short float: the option double sends it", v)
		}
		b = binary.LittleEndian.AppendUint32(nil, math.Float32bits(float32(v)))
	default:
		b = binary.LittleEndian.AppendUint64(nil, math.Float64bits(v))
	}
	return append(b, 0), nil
}

// StatusError is the outstation that does not carry a command out.
type StatusError byte

// statuses are the control status codes (table 11-36).
var statuses = map[StatusError][2]string{
	1:   {"TIMEOUT", "the operate came too late after the select"},
	2:   {"NO_SELECT", "it wants a select before the operate"},
	3:   {"FORMAT_ERROR", "the request is not made as it wants"},
	4:   {"NOT_SUPPORTED", "this output does not take this operation"},
	5:   {"ALREADY_ACTIVE", "the output is already doing something, or its queue is full"},
	6:   {"HARDWARE_ERROR", "the hardware of the output has a fault"},
	7:   {"LOCAL", "its selector is on local"},
	8:   {"TOO_MANY_OPS", "too many operations in one request"},
	9:   {"NOT_AUTHORIZED", "it does not take commands from this master"},
	10:  {"AUTOMATION_INHIBIT", "its own automation holds the output"},
	11:  {"PROCESSING_LIMITED", "it has too much to do"},
	12:  {"OUT_OF_RANGE", "the value is outside what the output takes"},
	13:  {"DOWNSTREAM_LOCAL", "a device behind it is on local"},
	14:  {"ALREADY_COMPLETE", "the output is already as it was asked to be"},
	15:  {"BLOCKED", "an interlock holds the output"},
	16:  {"CANCELLED", "the operation was cancelled"}, //nolint:misspell // the standard's name
	17:  {"BLOCKED_OTHER_MASTER", "another master holds the output"},
	18:  {"DOWNSTREAM_FAIL", "a device behind it does not answer"},
	126: {"NON_PARTICIPATING", "the output does not take part in commands"},
	127: {"UNDEFINED", "it does not say why"},
}

func (e StatusError) Error() string {
	s, ok := statuses[e]
	if !ok {
		return fmt.Sprintf("the outstation refuses the command with status %d", byte(e))
	}
	return fmt.Sprintf("the outstation refuses the command: %s (%s)", s[1], s[0])
}
