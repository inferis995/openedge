package dnp3

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// PointRef is a tag's address: "group/index[:option][>command index]".
//
//	1/0               binary input 0
//	3/2               double-bit input 2
//	10/4              binary output 4: its state is read, a write commands it
//	12/7              the command of output 7, whose state nobody reads
//	20/0, 21/0        counter, frozen counter
//	30/5              analog input 5
//	40/1:float        analog output 1; a write sends a short float (g41v3)
//	41/3:int16        the set point of output 3, that nobody reads (g41v2)
//	110/0             octet string 0
//	1/0:trip_close>0  the breaker at binary input 0, commanded at output 0
//
// The option is how it is commanded. A binary output: latch (the default:
// LATCH_ON, LATCH_OFF), pulse (PULSE_ON, PULSE_OFF) or trip_close (CLOSE,
// TRIP). An analog output: int32, int16, float or double; without one, the type
// of the tag decides.
type PointRef struct {
	Type   PointType // what the tag reads; 0 for a point that is only commanded
	Index  uint16
	Option string
	// CommandGroup is what a write sends: 12 (a control relay output block) or
	// 41 (an analog output block), at CommandIndex; 0 when it sends nothing.
	CommandGroup byte
	CommandIndex uint16
}

// PointType is what a point is: the group its present value is read with.
type PointType byte

// The point types.
const (
	BinaryInput    PointType = 1
	DoubleBitInput PointType = 3
	BinaryOutput   PointType = 10
	Counter        PointType = 20
	FrozenCounter  PointType = 21
	AnalogInput    PointType = 30
	AnalogOutput   PointType = 40
	OctetString    PointType = 110
)

// kind is what there is to know of a point type.
type kind struct {
	event    byte // the group of its changes
	name     string
	short    string // in the list of the points
	command  byte   // the group of the command that goes with it, 0 for none
	holds    func(models.DataType) bool
	want     string
	dataType string // of a tag nobody chose one for
}

var (
	state  = func(dt models.DataType) bool { return dt.Kind != models.KindString }
	number = func(dt models.DataType) bool { return dt.Numeric() }
	total  = func(dt models.DataType) bool {
		return dt.Kind == models.KindUnsigned && dt.Bits >= 32 || dt.Numeric() && dt.Bits == 64 || dt.Kind == models.KindFloat
	}
	words = func(dt models.DataType) bool { return dt.Kind == models.KindString }
)

const (
	wantState  = "BOOL, or a number to have its code"
	wantNumber = "a number: REAL, or an integer type"
	wantTotal  = "UDINT (it goes up to 4294967295), LINT, ULINT, REAL or LREAL"
)

var kinds = map[PointType]kind{
	BinaryInput:    {2, "binary input", "bi", 12, state, wantState, "BOOL"},
	DoubleBitInput: {4, "double-bit input", "dbi", 12, state, wantState, "INT"},
	BinaryOutput:   {11, "binary output", "bo", 12, state, wantState, "BOOL"},
	Counter:        {22, "counter", "counter", 0, total, wantTotal, "UDINT"},
	FrozenCounter:  {23, "frozen counter", "frozen_counter", 0, total, wantTotal, "UDINT"},
	AnalogInput:    {32, "analog input", "ai", 41, number, wantNumber, "REAL"},
	AnalogOutput:   {42, "analog output", "ao", 41, number, wantNumber, "REAL"},
	OctetString:    {111, "octet string", "string", 0, words, "STRING", "STRING"},
}

// Types are all the point types.
var Types = []PointType{BinaryInput, DoubleBitInput, BinaryOutput, Counter, FrozenCounter, AnalogInput, AnalogOutput, OctetString}

func (p PointType) String() string { return kinds[p].name }

// Short is the name of the type in the list of the points.
func (p PointType) Short() string { return kinds[p].short }

// DataType is the data type a tag of the type has when nobody chose one.
func (p PointType) DataType() string { return kinds[p].dataType }

// groups is the point type each group is of, 0 for the ones not read.
var groups = func() (g [256]PointType) {
	for t, k := range kinds {
		g[t], g[k.event] = t, t
	}
	return g
}()

// options are how each command can be sent, the default first.
var options = map[byte][]string{12: {"latch", "pulse", "trip_close"}, 41: {"int32", "int16", "float", "double"}}

// ParsePointRef reads a tag's address.
func ParsePointRef(code string) (PointRef, error) {
	var r PointRef
	s, command, commanded := strings.Cut(strings.TrimSpace(code), ">")
	s, option, _ := strings.Cut(s, ":")
	r.Option = strings.ToLower(strings.TrimSpace(option))
	group, index, ok := strings.Cut(s, "/")
	if !ok {
		return r, fmt.Errorf("%q: an address is group/index, as in 1/0 or 30/5", code)
	}
	g, err := strconv.ParseUint(strings.TrimSpace(group), 10, 8)
	t := PointType(g)
	if _, known := kinds[t]; err != nil || !known && g != 12 && g != 41 {
		return r, fmt.Errorf("%q: the group, before the /, is 1 (binary input), 3 (double-bit input), 10 (binary output), 20 (counter), "+
			"21 (frozen counter), 30 (analog input), 40 (analog output), 110 (octet string), or for a command 12 or 41", code)
	}
	if r.Index, err = parseIndex(index); err != nil {
		return r, fmt.Errorf("%q: the index, after the /, is a number from 0 to 65535", code)
	}
	if g == 12 || g == 41 {
		r.CommandGroup, r.CommandIndex = byte(g), r.Index
		if commanded {
			return r, fmt.Errorf("%q: %d/%d is a command already: leave out what follows the >", code, g, r.Index)
		}
	} else {
		r.Type = t
	}
	if t == BinaryOutput || t == AnalogOutput {
		r.CommandGroup, r.CommandIndex = kinds[t].command, r.Index
	}
	if commanded {
		if err := r.commandedAt(command); err != nil {
			return r, fmt.Errorf("%q: %w", code, err)
		}
	}
	if o := options[r.CommandGroup]; r.Option != "" && !slices.Contains(o, r.Option) {
		if o == nil {
			return r, fmt.Errorf("%q: the option %q is for a command, and this takes none", code, r.Option)
		}
		return r, fmt.Errorf("%q: the option of the command is %s, not %q", code, strings.Join(o, ", "), r.Option)
	}
	return r, nil
}

func parseIndex(s string) (uint16, error) {
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 16)
	return uint16(n), err
}

// commandedAt reads what follows the >: an index, or group/index.
func (r *PointRef) commandedAt(s string) error {
	r.CommandGroup = kinds[r.Type].command
	if r.CommandGroup == 0 {
		return fmt.Errorf("a %s takes no command", r.Type)
	}
	if group, index, ok := strings.Cut(s, "/"); ok {
		if strings.TrimSpace(group) != strconv.Itoa(int(r.CommandGroup)) {
			return fmt.Errorf("a %s is commanded with group %d, not %s", r.Type, r.CommandGroup, group)
		}
		s = index
	}
	var err error
	if r.CommandIndex, err = parseIndex(s); err != nil {
		return errors.New("after > goes the index the command is sent to, 0 to 65535, as in 1/0>12/0")
	}
	return nil
}

// CheckAddress says what is wrong with a tag's address, or with its type for
// that address, or nil.
func CheckAddress(address string, dt models.DataType) error {
	r, err := ParsePointRef(address)
	if err != nil {
		return err
	}
	return r.Check(dt)
}

// Check says whether a tag of a type can hold the point.
func (r PointRef) Check(dt models.DataType) error {
	k, ok := kinds[r.Type]
	switch {
	case ok:
	case r.CommandGroup == 12:
		k = kind{name: "binary output command", holds: state, want: wantState}
	default:
		k = kind{name: "analog output command", holds: number, want: wantNumber}
	}
	if !k.holds(dt) {
		return fmt.Errorf("%s is a %s: its tag is %s, not %s", r.Code(), k.name, k.want, dt.Name)
	}
	return nil
}

// Code writes the address back.
func (r PointRef) Code() string {
	group, index := byte(r.Type), r.Index
	if r.IsCommand() {
		group = r.CommandGroup
	}
	s := fmt.Sprintf("%d/%d", group, index)
	if r.Option != "" {
		s += ":" + r.Option
	}
	itself := r.IsCommand() || (r.Type == BinaryOutput || r.Type == AnalogOutput) && r.CommandIndex == r.Index
	if r.Writable() && !itself {
		s += fmt.Sprintf(">%d/%d", r.CommandGroup, r.CommandIndex)
	}
	return s
}

// Key is the point a measurement updates.
func (r PointRef) Key() uint32 { return pointKey(r.Type, r.Index) }

func pointKey(t PointType, index uint16) uint32 { return uint32(t)<<16 | uint32(index) }

// IsCommand says that the point is only commanded: nobody reads it.
func (r PointRef) IsCommand() bool { return r.Type == 0 }

// Writable says that a write has an output to go to.
func (r PointRef) Writable() bool { return r.CommandGroup != 0 }

// DataType is the data type the tag has when nobody chose one.
func (r PointRef) DataType() string {
	switch {
	case !r.IsCommand():
		return r.Type.DataType()
	case r.CommandGroup == 12:
		return "BOOL"
	}
	return "REAL"
}

// Command is the object a write of a value sends. pulseMs is how long a pulse
// lasts.
func (r PointRef) Command(v interface{}, dt models.DataType, pulseMs uint32) (Command, error) {
	c := Command{Group: r.CommandGroup, Variation: 1, Index: r.CommandIndex}
	if !r.Writable() {
		return c, fmt.Errorf("a %s takes no command: say which output commands it, as in %s>0", r.Type, r.Code())
	}
	f, ok := models.Number(v)
	if !ok {
		return c, fmt.Errorf("%v is not a value to command", v)
	}
	if r.CommandGroup == 41 {
		var err error
		c.Variation = r.analogVariation(dt)
		c.Object, err = analogBlock(c.Variation, f)
		return c, err
	}
	// A tag that has the code of a double-bit input is commanded with it.
	off, on := 0.0, 1.0
	if r.Type == DoubleBitInput && dt.Kind != models.KindBool {
		off, on = 1, 2
	}
	if f != off && f != on {
		return c, fmt.Errorf("the command is %v (off, trip) or %v (on, close), not %v", off, on, v)
	}
	c.Object = relayBlock(cmp.Or(r.Option, "latch"), f == on, pulseMs)
	return c, nil
}

func (r PointRef) analogVariation(dt models.DataType) byte {
	switch {
	case r.Option != "":
		return byte(slices.Index(options[41], r.Option) + 1)
	case dt.Name == "LREAL":
		return 4
	case dt.Kind == models.KindFloat:
		return 3
	}
	return 1
}

// Judge is what the outstation says of a value beside the value: the quality
// it deserves, the reason of the platform for it, and why in words.
//
//nolint:gocyclo // one flag after the other
func Judge(m *Measurement) (quality int, reason, message string) {
	counter := m.Type == Counter || m.Type == FrozenCounter
	analog := m.Type == AnalogInput || m.Type == AnalogOutput
	input := m.Type == BinaryInput || m.Type == DoubleBitInput
	has := func(flag byte) bool { return m.Flags&flag != 0 }
	switch {
	case has(FlagCommLost):
		return models.QualityBad, models.ReasonComm, "the outstation has lost the device the value comes from (COMM_LOST)"
	case !has(FlagOnline) && has(FlagRestart):
		return models.QualityBad, models.ReasonNoData, "the outstation has restarted and has not read the point yet (RESTART)"
	case !has(FlagOnline):
		return models.QualityBad, models.ReasonDevice, "the outstation says that the point is off line (ONLINE is not set)"
	case m.Type == DoubleBitInput && m.Value == 0:
		return models.QualityUncertain, models.ReasonDevice, "intermediate: neither off nor on"
	case m.Type == DoubleBitInput && m.Value == 3:
		return models.QualityUncertain, models.ReasonDevice, "indeterminate: off and on together"
	case has(FlagRemoteForced):
		return models.QualityUncertain, models.ReasonManual, "the value was forced by a device behind the outstation (REMOTE_FORCED)"
	case has(FlagLocalForced):
		return models.QualityUncertain, models.ReasonManual, "the value was forced at the outstation (LOCAL_FORCED)"
	case has(FlagRestart):
		return models.QualityUncertain, models.ReasonStale, "the outstation has restarted and has not updated the point yet (RESTART)"
	case input && has(FlagBit5):
		return models.QualityUncertain, models.ReasonDevice, "the input changes too often and is filtered (CHATTER_FILTER)"
	case analog && has(FlagBit5):
		return models.QualityUncertain, models.ReasonRange, "the value is beyond what the outstation can measure or send (OVER_RANGE)"
	case analog && has(FlagBit6):
		return models.QualityUncertain, models.ReasonSensor, "the reference of the measurement is not right (REFERENCE_ERR)"
	case counter && has(FlagBit5):
		return models.QualityUncertain, models.ReasonRange, "the counter went past its end since the last reading (ROLLOVER)"
	case counter && has(FlagBit6):
		return models.QualityUncertain, models.ReasonDevice, "the counter cannot be compared with the reading before (DISCONTINUITY)"
	}
	return models.QualityGood, "", ""
}

// FlagNames spells the flags out, for the list of the points.
func FlagNames(m *Measurement) string {
	names := []string{"ONLINE", "RESTART", "COMM_LOST", "REMOTE_FORCED", "LOCAL_FORCED", "", ""}
	switch m.Type {
	case BinaryInput, DoubleBitInput:
		names[5] = "CHATTER_FILTER"
	case Counter, FrozenCounter:
		names[5], names[6] = "ROLLOVER", "DISCONTINUITY"
	case AnalogInput, AnalogOutput:
		names[5], names[6] = "OVER_RANGE", "REFERENCE_ERR"
	}
	var f []string
	for i, n := range names {
		if n != "" && m.Flags&(1<<i) != 0 {
			f = append(f, n)
		}
	}
	return strings.Join(f, ",")
}

// TagValue is the value a tag of a type has for a measurement: a double-bit
// input is true when it is on, a short float has the digits it was sent with.
func TagValue(m *Measurement, dt models.DataType) (interface{}, error) {
	switch {
	case m.Type == OctetString:
		return m.Text, nil
	case m.Type == DoubleBitInput && dt.Kind == models.KindBool:
		if m.Value == 0 || m.Value == 3 {
			_, _, why := Judge(&Measurement{Type: m.Type, Value: m.Value, Flags: FlagOnline})
			return nil, fmt.Errorf("%s (a tag of type INT has the code: 0 to 3)", why)
		}
		return m.Value == 2, nil
	case m.short:
		return float32(m.Value), nil
	}
	return m.Value, nil
}
